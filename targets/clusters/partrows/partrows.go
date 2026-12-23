// Package partrows builds the typed attribute rows of one mounted cluster of a
// profile part from the cluster table and the requirements of the device type.
// Nothing is invented: a mandatory attribute with no transformed row and no
// value the data model fixes stays missing with the target's reason named.
package partrows

import (
	"fmt"
	"slices"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// UnmappedReason is the target's reason for an element with no transformed row.
const UnmappedReason = "matter.unmapped.v1"

// Requirement is one node of a device type's requirements tree.
type Requirement struct {
	Element     string
	ID          uint32
	Name        string
	Conformance string
	Min         int
	Mounted     bool
	SDKSupplied bool
	Note        string
	Children    []Requirement
}

// Cluster is one cluster mounted at a part. Features are the feature codes the
// device type requires; Attributes are the attribute names it requires beyond
// the unconditional ones. FeatureChoice, when set, is the reason the
// FeatureMap stays missing because a choice between features is left open.
type Cluster struct {
	Table         clusters.Table
	Features      []string
	Attributes    []string
	FeatureChoice string
}

func contains(list []string, item string) bool {
	for _, v := range list {
		if v == item {
			return true
		}
	}
	return false
}

// Mandatory reports whether attribute a is mandatory for this mounting.
func (c Cluster) Mandatory(a clusters.Attribute) bool {
	return a.Mandatory || contains(c.Attributes, a.Name) || contains(c.Features, a.Conformance)
}

func (c Cluster) featureMap() uint32 {
	var bits uint32
	for _, f := range c.Table.Features {
		if contains(c.Features, f.Code) {
			bits |= 1 << f.Bit
		}
	}
	return bits
}

func hex(id uint32) string { return fmt.Sprintf("0x%04X", id) }

func row(part string, c clusters.Table, a clusters.Attribute) composition.AttributeRow {
	return composition.AttributeRow{
		PartKey: part, ClusterID: c.ClusterID, ClusterName: c.Name, AttributeID: a.ID, Name: a.Name,
		MatterType: a.MatterType, Nullable: a.Nullable, Mandatory: true,
		Origin: composition.OriginMissing, Reason: UnmappedReason,
		Detail: "the target has no transformed row; no default or derived value is created",
	}
}

var accuracyFields = []struct{ name, matterType string }{
	{"MeasurementType", "enum16"}, {"Measured", "bool"}, {"MinMeasuredValue", "int64"},
	{"MaxMeasuredValue", "int64"}, {"AccuracyRanges", "list"}, {"RangeMin", "int64"}, {"RangeMax", "int64"},
}

// Rows returns the mandatory attribute rows of the cluster at part.
func (c Cluster) Rows(part string) []composition.AttributeRow {
	var out []composition.AttributeRow
	for _, a := range c.Table.Attributes {
		if !c.Mandatory(a) {
			continue
		}
		r := row(part, c.Table, a)
		switch a.ID {
		case 0xFFFD:
			r.Origin, r.Reason, r.Detail, r.Declared = composition.OriginDeclared, "", "fixed by the data model", int(c.Table.Revision)
		case 0xFFFC:
			if c.FeatureChoice != "" {
				r.Detail = c.FeatureChoice
			} else {
				r.Origin, r.Reason, r.Detail, r.Declared = composition.OriginDeclared, "", "the features the device type requires and no other", int(c.featureMap())
			}
		}
		out = append(out, r)
		if a.Name == "Accuracy" {
			for _, f := range accuracyFields {
				fr := r
				fr.Field, fr.MatterType, fr.Nullable = f.name, f.matterType, false
				out = append(out, fr)
			}
		}
	}
	return out
}

// State returns the rows of the cluster at part with the given sources in place
// of the missing rows of their attributes. A source names its attribute by ID,
// and the members of an attribute built from fields by Field; the cluster table
// gives the rest of its identity. A source of an attribute that is not mandatory
// adds its row. A member is mandatory unless its source says it is nullable.
func (c Cluster) State(part string, sources ...composition.AttributeRow) []composition.AttributeRow {
	stated := map[uint32]bool{}
	for _, source := range sources {
		stated[source.AttributeID] = true
	}
	rows := slices.DeleteFunc(c.Rows(part), func(r composition.AttributeRow) bool { return stated[r.AttributeID] })
	for _, source := range sources {
		at := slices.IndexFunc(c.Table.Attributes, func(a clusters.Attribute) bool { return a.ID == source.AttributeID })
		if at < 0 {
			panic(fmt.Sprintf("partrows: %s has no attribute 0x%04X", c.Table.Name, source.AttributeID))
		}
		a := c.Table.Attributes[at]
		source.PartKey, source.ClusterID, source.ClusterName, source.Name = part, c.Table.ClusterID, c.Table.Name, a.Name
		if source.Field == "" {
			source.MatterType, source.Nullable, source.Mandatory = a.MatterType, a.Nullable, c.Mandatory(a)
		} else {
			source.Mandatory = !source.Nullable
		}
		rows = append(rows, source)
	}
	return rows
}

// Declared is the source of an attribute whose value the target declares.
func Declared(attribute uint32, value any) composition.AttributeRow {
	return composition.AttributeRow{AttributeID: attribute, Origin: composition.OriginDeclared, Declared: value, Detail: "declared by the target"}
}

// Limit is the magnitude of the largest measured value the data model admits.
const Limit int64 = 1 << 62

// Subject is the resource whose facts feed rows: the pack that states them, the
// dimension that names the resource in their keys and, for a resource other than
// that of the profile, the hops that lead to it.
type Subject struct {
	Pack, Version, Dimension string
	Via                      []composition.Hop
}

// Fact is the row of a fact of the subject and of no resource it contains.
func (s Subject) Fact(attribute uint32, element, encoder string) composition.AttributeRow {
	return composition.AttributeRow{
		AttributeID: attribute, Origin: composition.OriginSemreg, PackID: s.Pack, PackVersion: s.Version,
		Element: element, Dimension: s.Dimension, Encoder: encoder, Own: len(s.Via) == 0, Via: s.Via,
	}
}

// Rounded is Fact with a value taken to the nearest step inside bounds.
func (s Subject) Rounded(attribute uint32, element, encoder string, minimum, maximum int64) composition.AttributeRow {
	row := s.Fact(attribute, element, encoder)
	row.Round = &composition.Range{Minimum: minimum, Maximum: maximum}
	return row
}

// Coded is Fact with the Matter value of each symbol.
func (s Subject) Coded(attribute uint32, element string, codes map[string]uint64) composition.AttributeRow {
	row := s.Fact(attribute, element, "symbol_to_enum")
	row.Symbols = Codes(element, codes)
	return row
}

// OrNull makes the attribute null where the fact is not published.
func OrNull(row composition.AttributeRow) composition.AttributeRow {
	row.Absent = composition.AbsentNull
	return row
}

// OrDeclared lets a declared value stand in where the fact is not published.
func OrDeclared(row composition.AttributeRow, value any) composition.AttributeRow {
	row.Declared = value
	return row
}

// Is is the condition that the fact of element of the subject is value: a symbol
// by the last part of its name, or an integer in the unit of the fact.
func (s Subject) Is(element string, value any) composition.Condition {
	if symbol, ok := value.(string); ok {
		value = element + "." + symbol
	}
	return composition.Condition{Fact: s.Fact(0, element, ""), Is: value}
}

// While lets value stand in, before the declared one, where the fact of the row
// is not published and one of the conditions holds.
func While(row composition.AttributeRow, value any, conditions ...composition.Condition) composition.AttributeRow {
	row.While = &composition.While{Value: value, Any: conditions}
	return row
}

// Accuracy names the accuracy facts of a subject: Prefix is the first part of
// their names. The zero value names none.
type Accuracy struct {
	Subject Subject
	Prefix  string
}

// Widest is the declared accuracy of a value whose accuracy no fact states: the
// widest range the data model admits, with an error of up to 100 percent.
func Widest(measurementType uint16, minimum int64) map[string]any {
	return map[string]any{
		"MeasurementType": int(measurementType), "Measured": false, "MinMeasuredValue": minimum, "MaxMeasuredValue": Limit,
		"AccuracyRanges": []any{map[string]any{"RangeMin": minimum, "RangeMax": Limit, "PercentMax": 10000}},
	}
}

// Members returns the member rows of the accuracy of one measurement type, whose
// fields begin with at. symbol names the type in the facts. Only the figures of
// active_power and active_current have an element; every member no fact states
// has the value of Widest.
func (a Accuracy) Members(attribute uint32, at string, measurementType uint16, symbol string, minimum int64) []composition.AttributeRow {
	declared := func(field string, value any) composition.AttributeRow {
		row := Declared(attribute, value)
		row.Field = at + field
		return row
	}
	stated := func(field, element string, row composition.AttributeRow, value any) composition.AttributeRow {
		if a.Prefix == "" {
			return declared(field, value)
		}
		row.Field, row.Element = at+field, a.Prefix+".accuracy."+element
		row.Qualifiers = []composition.Qualifier{{Dimension: a.Prefix + ".dimension.measurement_type", Value: symbol}}
		return OrDeclared(row, value)
	}
	encoder := map[string]string{"active_power": "watt_to_milliwatt", "active_current": "ampere_to_milliampere"}[symbol]
	figure := func(field, element string, value int64) composition.AttributeRow {
		if encoder == "" {
			return declared(field, value)
		}
		return stated(field, element+"_"+symbol, a.Subject.Rounded(attribute, "", encoder, -Limit, Limit), value)
	}
	return []composition.AttributeRow{
		declared("MeasurementType", int(measurementType)),
		stated("Measured", "measured", a.Subject.Fact(attribute, "", "boolean"), false),
		figure("MinMeasuredValue", "measured_minimum", minimum),
		figure("MaxMeasuredValue", "measured_maximum", Limit),
		figure("AccuracyRanges[0].RangeMin", "range_minimum", minimum),
		figure("AccuracyRanges[0].RangeMax", "range_maximum", Limit),
		stated("AccuracyRanges[0].PercentMax", "ratio_maximum", a.Subject.Rounded(attribute, "", "ratio_to_percent100ths", 0, 10000), 10000),
	}
}

// Part is a part of a device type that the profile mounts once, with its
// Descriptor. A tag, if not 0, is its number among the parts of its device type.
func Part(role string, deviceType, revision uint32, tag int, rows []composition.AttributeRow, tables ...clusters.Table) composition.PartSpec {
	servers := []uint32{0x001D}
	for _, table := range tables {
		servers = append(servers, table.ClusterID)
	}
	attributes := Descriptor(role, deviceType, revision, servers, tag != 0, nil)
	if tag != 0 {
		attributes = Tagged(attributes, map[string]any{"MfgCode": nil, "NamespaceId": 7, "Tag": tag})
	}
	return composition.PartSpec{
		Role: role, DeviceTypeID: deviceType, Revision: revision, Count: 1,
		Attributes: append(attributes, rows...), Servers: Servers(tables...),
	}
}

// Codes returns the Matter value of each symbol of an element, given by the last
// part of its name.
func Codes(element string, codes map[string]uint64) map[string]uint64 {
	out := make(map[string]uint64, len(codes))
	for symbol, code := range codes {
		out[element+"."+symbol] = code
	}
	return out
}

// Ordinal is the TagList row of an endpoint that is told apart from the others
// of its device type under one parent by its number.
func Ordinal(part string) composition.AttributeRow {
	return composition.AttributeRow{
		PartKey: part, ClusterID: 0x001D, ClusterName: "Descriptor", AttributeID: 0x0004, Name: "TagList", MatterType: "list",
		Origin: composition.OriginOrdinal, Declared: 7, Detail: "the number of the endpoint, where its device type occurs twice or more",
	}
}

// Tagged returns the Descriptor rows with the tags the target declares.
func Tagged(rows []composition.AttributeRow, tags ...any) []composition.AttributeRow {
	for i := range rows {
		if rows[i].AttributeID == 0x0004 {
			rows[i].Origin, rows[i].Reason, rows[i].Declared, rows[i].Detail = composition.OriginDeclared, "", tags, "declared by the target"
		}
	}
	return rows
}

// Descriptor returns the Descriptor rows of a part. Descriptor is supplied by
// the SDK; these rows are the values the profile fixes for it.
func Descriptor(part string, deviceType uint32, revision uint32, servers []uint32, taglist bool, parts []string) []composition.AttributeRow {
	base := composition.AttributeRow{PartKey: part, ClusterID: 0x001D, ClusterName: "Descriptor", Mandatory: true, Origin: composition.OriginDeclared}
	mk := func(id uint32, name, typ string, declared any, detail string) composition.AttributeRow {
		r := base
		r.AttributeID, r.Name, r.MatterType, r.Declared, r.Detail = id, name, typ, declared, detail
		return r
	}
	serverList := make([]any, len(servers))
	for i, s := range servers {
		serverList[i] = hex(s)
	}
	partList := make([]any, len(parts))
	for i, p := range parts {
		partList[i] = p
	}
	var feature int
	if taglist {
		feature = 1
	}
	out := []composition.AttributeRow{
		mk(0x0000, "DeviceTypeList", "list", []any{map[string]any{"device_type": hex(deviceType), "revision": int(revision)}}, "fixed by the device type"),
		mk(0x0001, "ServerList", "list", serverList, "fixed by the mounted set"),
		mk(0x0002, "ClientList", "list", []any{}, "no client cluster is mounted"),
		mk(0x0003, "PartsList", "list", partList, "part roles of the profile; endpoint numbers are assigned by the node"),
		mk(0xFFFC, "FeatureMap", "bitmap32", feature, "TAGLIST when the device type requires it"),
		mk(0xFFFD, "ClusterRevision", "uint16", 3, "fixed by the data model"),
	}
	if taglist {
		r := mk(0x0004, "TagList", "list", nil, "the device type requires TAGLIST and the target maps no tag; no value is created")
		r.Origin, r.Reason = composition.OriginMissing, UnmappedReason
		out = append(out, r)
	}
	return out
}

// Missing returns the report names of the missing mandatory rows of a part
// list, including the root rows.
func Missing(root []composition.AttributeRow, parts []composition.PartSpec) []string {
	var names []string
	var walk func(rows []composition.AttributeRow)
	walk = func(rows []composition.AttributeRow) {
		for _, r := range rows {
			if r.Origin == composition.OriginMissing {
				names = append(names, r.ReportName())
			}
		}
	}
	walk(root)
	var visit func([]composition.PartSpec)
	visit = func(ps []composition.PartSpec) {
		for _, p := range ps {
			walk(p.Attributes)
			visit(p.Children)
		}
	}
	visit(parts)
	return names
}

// Servers returns the server rows of the mounted clusters.
func Servers(cs ...clusters.Table) []composition.ServerRow {
	out := make([]composition.ServerRow, len(cs))
	for i, t := range cs {
		out[i] = composition.ServerRow{ClusterID: t.ClusterID, Name: t.Name, Revision: uint32(t.Revision)}
	}
	return out
}
