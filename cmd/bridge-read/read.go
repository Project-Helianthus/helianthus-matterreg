package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	descriptordef "thingfabric.dev/go-fabric/cluster/spec/descriptor"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/schema"
)

const (
	deviceTypeRootNode   uint32 = 0x0016
	deviceTypeAggregator uint32 = 0x000E

	// pause separates two reads while a named attribute is on no endpoint yet.
	pause = 500 * time.Millisecond
)

// reader is the joined node.
type reader interface {
	Read(context.Context, client.ReadRequest) (*client.Report, error)
}

type deviceType struct {
	ID   uint32 `json:"id"`
	Name string `json:"name,omitempty"`
}

// endpointRef names one endpoint.
type endpointRef struct {
	Endpoint    uint16       `json:"endpoint"`
	DeviceTypes []deviceType `json:"device_types"`
}

// line is one printed line: one value of one endpoint, or, for a call that
// names no attribute, one endpoint.
type line struct {
	endpointRef
	PartOf      *endpointRef    `json:"part_of,omitempty"`
	Cluster     string          `json:"cluster,omitempty"`
	ClusterID   *uint32         `json:"cluster_id,omitempty"`
	Attribute   string          `json:"attribute,omitempty"`
	AttributeID *uint32         `json:"attribute_id,omitempty"`
	Value       json.RawMessage `json:"value,omitempty"`
}

// endpoint is what the Descriptor of one endpoint states.
type endpoint struct {
	types []deviceType
	parts []uint16
}

func (e endpoint) has(id uint32) bool {
	return slices.ContainsFunc(e.types, func(t deviceType) bool { return t.ID == id })
}

// await reads until the bridge has what the call names, or the time limit ends.
func await(ctx context.Context, node reader, opts options) ([]line, error) {
	var absent error
	for {
		lines, err := read(ctx, node, opts)
		var missing missingError
		switch {
		case err == nil:
			return lines, nil
		case errors.As(err, &missing):
			absent = missing
		case absent != nil && ctx.Err() != nil:
			return nil, fmt.Errorf("%w within %s", absent, opts.timeout)
		default:
			return nil, fmt.Errorf("read the bridge at %s: %w", opts.address, err)
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w within %s", absent, opts.timeout)
		case <-time.After(pause):
		}
	}
}

// missingError is what the bridge does not have yet.
type missingError string

func (e missingError) Error() string { return string(e) }

// read reads the endpoints and the named attributes once.
func read(ctx context.Context, node reader, opts options) ([]line, error) {
	endpoints, err := readEndpoints(ctx, node)
	if err != nil {
		return nil, err
	}
	selected, of := choose(endpoints, opts.deviceType), ""
	if opts.deviceType != nil {
		of = " of device type " + deviceTypeName(*opts.deviceType)
	}
	if len(selected) == 0 {
		return nil, missingError("the bridge has no endpoint" + of)
	}
	if len(opts.attributes) == 0 {
		lines := make([]line, 0, len(selected))
		for _, number := range selected {
			lines = append(lines, lineOf(endpoints, number))
		}
		return lines, nil
	}
	var lines []line
	var missing []string
	for _, a := range opts.attributes {
		values, err := readAttribute(ctx, node, a)
		if err != nil {
			return nil, err
		}
		before := len(lines)
		for _, number := range selected {
			value, ok := values[number]
			if !ok {
				continue
			}
			l := lineOf(endpoints, number)
			l.ClusterID, l.AttributeID = &a.cluster, &a.id
			l.Cluster, _ = schema.ClusterName(a.cluster)
			l.Attribute, _ = schema.AttributeName(a.cluster, a.id)
			if l.Value, err = client.DecodeJSON(client.AttributeField(a.cluster, a.id), value, client.TagBased); err != nil {
				return nil, fmt.Errorf("endpoint %d %s: %w", number, a, err)
			}
			lines = append(lines, l)
		}
		if len(lines) == before {
			missing = append(missing, a.String())
		}
	}
	if len(missing) > 0 {
		return nil, missingError("the bridge has no endpoint" + of + " with " + strings.Join(missing, ", "))
	}
	return lines, nil
}

// readEvery reads the named attributes of every endpoint that has them.
func readEvery(ctx context.Context, node reader, attributes ...attribute) (*client.Report, error) {
	var request client.ReadRequest
	for _, a := range attributes {
		request.Attributes = append(request.Attributes, client.AttributePath{Cluster: a.cluster, Attribute: a.id, HasCluster: true, HasAttribute: true})
	}
	request.IncludeKnownVersions = true
	return node.Read(ctx, request)
}

func readAttribute(ctx context.Context, node reader, a attribute) (map[uint16]client.Value, error) {
	report, err := readEvery(ctx, node, a)
	if err != nil {
		return nil, err
	}
	values := map[uint16]client.Value{}
	for _, data := range report.Attributes {
		values[data.Path.Endpoint] = data.Value
	}
	return values, nil
}

func readEndpoints(ctx context.Context, node reader) (map[uint16]endpoint, error) {
	report, err := readEvery(ctx, node,
		attribute{descriptordef.ClusterID, descriptordef.AttrDeviceTypeList},
		attribute{descriptordef.ClusterID, descriptordef.AttrPartsList})
	if err != nil {
		return nil, err
	}
	endpoints := map[uint16]endpoint{}
	for _, data := range report.Attributes {
		number := data.Path.Endpoint
		if _, ok := endpoints[number]; ok {
			continue
		}
		state, _ := descriptordef.StateFrom(report.Values(number, descriptordef.ClusterID))
		e := endpoint{types: []deviceType{}}
		for _, t := range state.DeviceTypeList {
			id := uint32(t.DeviceType)
			name, _ := schema.DeviceTypeName(schema.DeviceTypeID(id))
			e.types = append(e.types, deviceType{ID: id, Name: name})
		}
		for _, part := range state.PartsList {
			e.parts = append(e.parts, uint16(part))
		}
		endpoints[number] = e
	}
	return endpoints, nil
}

// choose returns the endpoint numbers in order: all of them, or those of the
// device type together with everything below them.
func choose(endpoints map[uint16]endpoint, id *uint32) []uint16 {
	if id == nil {
		return slices.Sorted(maps.Keys(endpoints))
	}
	chosen := map[uint16]bool{}
	var add func(number uint16)
	add = func(number uint16) {
		if _, ok := endpoints[number]; !ok || chosen[number] {
			return
		}
		chosen[number] = true
		for _, part := range endpoints[number].parts {
			add(part)
		}
	}
	for number, e := range endpoints {
		if e.has(*id) {
			add(number)
		}
	}
	return slices.Sorted(maps.Keys(chosen))
}

// lineOf names the endpoint and, for a part of a device, the nearest endpoint
// that holds it. The root node and the Aggregator hold every endpoint and are
// not named.
func lineOf(endpoints map[uint16]endpoint, number uint16) line {
	l := line{endpointRef: endpointRef{Endpoint: number, DeviceTypes: endpoints[number].types}}
	var nearest int
	for _, holder := range slices.Sorted(maps.Keys(endpoints)) {
		e := endpoints[holder]
		if holder == number || e.has(deviceTypeRootNode) || e.has(deviceTypeAggregator) || !slices.Contains(e.parts, number) {
			continue
		}
		if l.PartOf == nil || len(e.parts) < nearest {
			l.PartOf, nearest = &endpointRef{Endpoint: holder, DeviceTypes: e.types}, len(e.parts)
		}
	}
	return l
}

func deviceTypeName(id uint32) string {
	if name, ok := schema.DeviceTypeName(schema.DeviceTypeID(id)); ok {
		return name
	}
	return fmt.Sprintf("0x%04X", id)
}
