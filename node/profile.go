package node

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"thingfabric.dev/go-fabric/cluster/spec"
	"thingfabric.dev/go-fabric/device"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

const (
	clusterDescriptor      uint32 = 0x001D
	clusterBridgedBasicInf uint32 = 0x0039
	attrDeviceTypeList     uint32 = 0x0000
	attrServerList         uint32 = 0x0001
	attrTagList            uint32 = 0x0004
	attrFeatureMap         uint32 = 0xFFFC
	attrClusterRevision    uint32 = 0xFFFD
	attrFirstGlobal        uint32 = 0xFFF8
)

// Selector names one served attribute of one part. PartRole is empty for the
// root endpoint. Field is empty for the whole attribute and otherwise the path
// of the one member of a list or structure attribute a row feeds.
type Selector struct {
	PartRole    string
	ClusterID   uint32
	AttributeID uint32
	Field       string
}

// Value is the encoded value of one attribute. Null states the null value of a
// nullable attribute. An attribute with no Value in a resource's Values is
// unknown.
type Value struct {
	Null  bool
	Value any
}

// partRows is the rows of one part (the root when Role is empty) after the
// admission of the resource's elements.
type partRows struct {
	Role         string
	DeviceTypeID uint32
	Servers      []uint32
	Features     map[uint32]uint32
	HasFeatures  map[uint32]bool
	Declared     map[uint32]map[uint32]any
	Tags         []device.SemanticTag
	// TagNamespace is the namespace of the number that tells the endpoint from
	// the others of its device type; HasOrdinal says that the part has one.
	TagNamespace uint8
	HasOrdinal   bool
	// Numbered are the attributes that list the endpoint numbers of the resource.
	Numbered []Selector
	Dynamic  []dynamicRow
	Missing  []string
	Rows     []string
	Children []*partRows
	// Complete says that the part is there only while every one of its
	// mandatory rows has a value.
	Complete bool
}

// dynamicRow is one attribute whose value can change. Fields holds the member
// rows of an attribute built from its fields and is nil for any other. Absent
// says that no fact states it: its declared value or null stands in.
type dynamicRow struct {
	Selector
	Row    composition.AttributeRow
	Fields []composition.AttributeRow
	Absent bool
}

// fed reports whether an admitted fact states a row.
type fed func(selector Selector, element string) bool

// classify walks the profile for one resource and its admitted elements.
func classify(profile composition.Profile, admitted map[string]struct{}) (*partRows, error) {
	return classifyFed(profile, func(_ Selector, element string) bool {
		_, ok := admitted[element]
		return ok
	}, nothingKnown)
}

func nothingKnown(Selector) (any, bool) { return nil, false }

// classifyFed classifies the rows of the profile. known returns the present
// value of an attribute, from which the features of a cluster can follow.
func classifyFed(profile composition.Profile, admitted fed, known func(Selector) (any, bool)) (*partRows, error) {
	root := &partRows{}
	typeID, servers, err := rootIdentity(profile.Attributes)
	if err != nil {
		return nil, err
	}
	root.DeviceTypeID = typeID
	if err := fill(root, servers, profile.Attributes, admitted, known); err != nil {
		return nil, err
	}
	if root.Children, err = classifyParts(profile.Parts, admitted, known); err != nil {
		return nil, err
	}
	return root, nil
}

// classifyParts leaves out a part that depends on a fact no resource publishes,
// and a Complete part with a mandatory row that has no source.
func classifyParts(parts []composition.PartSpec, admitted fed, known func(Selector) (any, bool)) ([]*partRows, error) {
	var out []*partRows
	for _, part := range parts {
		if part.Each != nil || (part.Optional && !fedPart(part, admitted)) {
			continue
		}
		child, err := classifyPart(part, admitted, known)
		if err != nil {
			return nil, err
		}
		if part.Complete && len(missingOf(child)) > 0 {
			continue
		}
		out = append(out, child)
	}
	return out, nil
}

// fedPart reports whether an admitted fact of the part's own resource feeds one of
// its rows.
func fedPart(part composition.PartSpec, admitted fed) bool {
	return slices.ContainsFunc(part.Attributes, func(row composition.AttributeRow) bool {
		return row.Origin == composition.OriginSemreg && len(row.Via) == 0 && admitted(selectorOf(part.Role, row), row.Element)
	})
}

func classifyPart(part composition.PartSpec, admitted fed, known func(Selector) (any, bool)) (*partRows, error) {
	if part.Count > 1 {
		return nil, fmt.Errorf("part %s is repeated %d times and the profile states no source-backed role for a repeat", part.Role, part.Count)
	}
	node := &partRows{Role: part.Role, DeviceTypeID: part.DeviceTypeID, Complete: part.Complete}
	servers := make([]uint32, 0, len(part.Servers))
	for _, server := range part.Servers {
		servers = append(servers, server.ClusterID)
	}
	if err := fill(node, servers, part.Attributes, admitted, known); err != nil {
		return nil, err
	}
	children, err := classifyParts(part.Children, admitted, known)
	node.Children = children
	return node, err
}

func rootIdentity(rows []composition.AttributeRow) (uint32, []uint32, error) {
	var typeID uint32
	var servers []uint32
	for _, row := range rows {
		if row.ClusterID != clusterDescriptor || row.Origin != composition.OriginDeclared {
			continue
		}
		switch row.AttributeID {
		case attrDeviceTypeList:
			list, ok := row.Declared.([]any)
			if !ok || len(list) == 0 {
				return 0, nil, fmt.Errorf("Descriptor.DeviceTypeList declares no device type")
			}
			entry, ok := list[0].(map[string]any)
			if !ok {
				return 0, nil, fmt.Errorf("Descriptor.DeviceTypeList entry is not a device type")
			}
			id, err := parseID(entry["device_type"])
			if err != nil {
				return 0, nil, fmt.Errorf("Descriptor.DeviceTypeList: %w", err)
			}
			typeID = id
		case attrServerList:
			list, ok := row.Declared.([]any)
			if !ok {
				return 0, nil, fmt.Errorf("Descriptor.ServerList is not a list")
			}
			for _, item := range list {
				id, err := parseID(item)
				if err != nil {
					return 0, nil, fmt.Errorf("Descriptor.ServerList: %w", err)
				}
				servers = append(servers, id)
			}
		}
	}
	if typeID == 0 {
		return 0, nil, fmt.Errorf("profile declares no root device type")
	}
	return typeID, servers, nil
}

func parseID(v any) (uint32, error) {
	switch n := v.(type) {
	case string:
		id, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(n), "0x"), 16, 32)
		if err != nil {
			return 0, fmt.Errorf("identifier %q is not hexadecimal", n)
		}
		return uint32(id), nil
	default:
		return 0, fmt.Errorf("identifier %v is not a string", v)
	}
}

func fill(p *partRows, servers []uint32, rows []composition.AttributeRow, admitted fed, known func(Selector) (any, bool)) error {
	p.Features = map[uint32]uint32{}
	p.HasFeatures = map[uint32]bool{}
	p.Declared = map[uint32]map[uint32]any{}
	clusters := map[uint32]struct{}{}
	for _, id := range servers {
		clusters[id] = struct{}{}
	}
	fields := map[Selector][]composition.AttributeRow{}
	composed := map[Selector]bool{}
	for _, row := range rows {
		selector := Selector{PartRole: p.Role, ClusterID: row.ClusterID, AttributeID: row.AttributeID}
		if row.Field != "" {
			fields[selector] = append(fields[selector], row)
		} else if row.Origin == composition.OriginFields || row.Origin == composition.OriginSides {
			composed[selector] = true
		}
		if row.Origin == composition.OriginFeatures {
			features := featuresOf(p.Role, row, admitted, known)
			p.Features[row.ClusterID], p.HasFeatures[row.ClusterID] = features, true
			if features&row.Require == 0 {
				p.Missing = append(p.Missing, row.ReportName())
			}
		}
	}
	for _, row := range rows {
		if row.ClusterID == clusterDescriptor && row.AttributeID == attrTagList {
			if err := placeTags(p, row); err != nil {
				return err
			}
			continue
		}
		if row.ClusterID == clusterDescriptor || row.ClusterID == clusterBridgedBasicInf {
			continue
		}
		clusters[row.ClusterID] = struct{}{}
		if row.WithFeature != 0 && p.Features[row.ClusterID]&row.WithFeature == 0 {
			continue
		}
		if row.Mandatory || row.Origin != composition.OriginMissing {
			p.Rows = append(p.Rows, row.ReportName())
		}
		selector := Selector{PartRole: p.Role, ClusterID: row.ClusterID, AttributeID: row.AttributeID}
		if composed[selector] {
			if row.Field != "" {
				continue
			}
			if err := placeFields(p, row, fields[selector], admitted); err != nil {
				return err
			}
			continue
		}
		if err := place(p, row, admitted); err != nil {
			return err
		}
	}
	for id := range clusters {
		if id != clusterDescriptor && id != clusterBridgedBasicInf {
			p.Servers = append(p.Servers, id)
		}
	}
	sort.Slice(p.Servers, func(i, j int) bool { return p.Servers[i] < p.Servers[j] })
	sort.Strings(p.Missing)
	return nil
}

// placeTags reads the semantic tags of the part, which its Descriptor serves
// from the moment it is composed. Only a declared value can state them. The
// number of the endpoint among those of its device type is given once all
// endpoints are known.
func placeTags(p *partRows, row composition.AttributeRow) error {
	if row.Origin == composition.OriginOrdinal {
		namespace, err := toUint(row.Declared)
		if err != nil || namespace > math.MaxUint8 {
			return fmt.Errorf("%s declares an invalid tag namespace", row.ReportName())
		}
		p.TagNamespace, p.HasOrdinal = uint8(namespace), true
		return nil
	}
	if row.Origin != composition.OriginDeclared {
		if row.Mandatory {
			p.Missing = append(p.Missing, row.ReportName())
		}
		return nil
	}
	value, err := modelValue(row.ClusterID, row.AttributeID, row.Declared)
	if err != nil {
		return fmt.Errorf("%s: %w", row.ReportName(), err)
	}
	tags, ok := value.(spec.List[device.SemanticTag])
	if !ok {
		return fmt.Errorf("%s: value %T is not a list of semantic tags", row.ReportName(), value)
	}
	p.Tags = tags
	return nil
}

// placeFields places an attribute built from its fields. Its mandatory fields
// need a source each, a fact or a declared value; without one a mandatory
// attribute is missing and an optional one is not served. An optional field
// without a source is left out. A field whose element is not admitted has its
// declared value alone, whatever the resource's facts state.
func placeFields(p *partRows, row composition.AttributeRow, fields []composition.AttributeRow, admitted fed) error {
	if len(fields) == 0 {
		return fmt.Errorf("%s is built from its fields and has no field row", row.ReportName())
	}
	dynamic := dynamicRow{Selector: Selector{PartRole: p.Role, ClusterID: row.ClusterID, AttributeID: row.AttributeID}, Row: row}
	if row.Origin == composition.OriginSides {
		placeSides(p, dynamic, fields, admitted)
		return nil
	}
	var missing []string
	for _, field := range wholeLists(fields) {
		selector := dynamic.Selector
		selector.Field = field.Field
		switch {
		case field.Origin == composition.OriginDeclared,
			field.Origin == composition.OriginSemreg && admitted(selector, field.Element):
			dynamic.Fields = append(dynamic.Fields, field)
		case field.Origin == composition.OriginSemreg && field.Declared != nil:
			field.Origin = composition.OriginDeclared
			dynamic.Fields = append(dynamic.Fields, field)
		case field.Mandatory:
			missing = append(missing, field.ReportName())
		}
	}
	switch {
	case len(missing) == 0 && len(dynamic.Fields) > 0:
		p.Dynamic = append(p.Dynamic, dynamic)
	case row.Absent == composition.AbsentNull:
		dynamic.Fields, dynamic.Absent = nil, true
		p.Dynamic = append(p.Dynamic, dynamic)
	case row.Mandatory && len(missing) == 0:
		p.Missing = append(p.Missing, row.ReportName())
	case row.Mandatory:
		p.Missing = append(p.Missing, missing...)
	}
	return nil
}

// placeSides places an attribute built from one fact for each side the cluster
// has. A side without its fact withholds it.
func placeSides(p *partRows, dynamic dynamicRow, fields []composition.AttributeRow, admitted fed) {
	var missing []string
	for _, field := range fields {
		if field.WithFeature&p.Features[field.ClusterID] == 0 {
			continue
		}
		selector := dynamic.Selector
		selector.Field = field.Field
		if admitted(selector, field.Element) {
			dynamic.Fields = append(dynamic.Fields, field)
		} else {
			missing = append(missing, field.ReportName())
		}
	}
	switch {
	case len(missing) > 0:
		p.Missing = append(p.Missing, missing...)
	case len(dynamic.Fields) == 0:
		// No feature: the FeatureMap row reports it.
	default:
		p.Dynamic = append(p.Dynamic, dynamic)
	}
}

// wholeLists puts one field row, the list itself, in place of the rows that are
// members of a list with one entry per dimension value.
func wholeLists(fields []composition.AttributeRow) []composition.AttributeRow {
	var out []composition.AttributeRow
	seen := map[string]bool{}
	for _, field := range fields {
		if field.Each != "" {
			list, _ := listMember(field)
			if seen[list] {
				continue
			}
			seen[list] = true
			field.Field = list
		}
		out = append(out, field)
	}
	return out
}

func place(p *partRows, row composition.AttributeRow, admitted fed) error {
	if row.AttributeID == attrClusterRevision || (row.AttributeID >= attrFirstGlobal && row.AttributeID < attrFeatureMap) {
		return nil
	}
	switch row.Origin {
	case composition.OriginDeclared:
		if row.Field != "" {
			return nil
		}
		if row.ByFeatures != nil {
			declared, ok := row.ByFeatures[p.Features[row.ClusterID]]
			if !ok {
				return nil
			}
			row.Declared = declared
		}
		if row.AttributeID == attrFeatureMap {
			features, err := toUint(row.Declared)
			if err != nil || features > math.MaxUint32 {
				return fmt.Errorf("%s declares an invalid feature map", row.ReportName())
			}
			p.Features[row.ClusterID], p.HasFeatures[row.ClusterID] = uint32(features), true
			return nil
		}
		var value any // null
		if row.Declared != nil || !row.Nullable {
			var err error
			if value, err = convertRow(row, row.Declared); err != nil {
				return fmt.Errorf("%s: %w", row.ReportName(), err)
			}
		}
		if p.Declared[row.ClusterID] == nil {
			p.Declared[row.ClusterID] = map[uint32]any{}
		}
		p.Declared[row.ClusterID][row.AttributeID] = value
	case composition.OriginSemreg:
		if row.Field != "" {
			return nil
		}
		selector := Selector{PartRole: p.Role, ClusterID: row.ClusterID, AttributeID: row.AttributeID}
		sourced := admitted(selector, row.Element) || (row.Fallback != "" && admitted(selector, row.Fallback))
		switch {
		case sourced, row.Declared != nil, row.Absent == composition.AbsentNull:
			p.Dynamic = append(p.Dynamic, dynamicRow{Selector: selector, Row: row, Absent: !sourced})
		case row.Mandatory:
			p.Missing = append(p.Missing, row.ReportName())
		}
	case composition.OriginFeatures:
	case composition.OriginEndpoints:
		// The numbers are allocated when the endpoint joins the node.
		value, err := modelValue(row.ClusterID, row.AttributeID, []any{})
		if err != nil {
			return fmt.Errorf("%s: %w", row.ReportName(), err)
		}
		if p.Declared[row.ClusterID] == nil {
			p.Declared[row.ClusterID] = map[uint32]any{}
		}
		p.Declared[row.ClusterID][row.AttributeID] = value
		p.Numbered = append(p.Numbered, Selector{PartRole: p.Role, ClusterID: row.ClusterID, AttributeID: row.AttributeID})
	default:
		if row.Mandatory {
			p.Missing = append(p.Missing, row.ReportName())
		}
	}
	return nil
}

func missingOf(p *partRows) []string {
	var out []string
	for _, name := range p.Missing {
		if p.Role != "" {
			name = p.Role + ":" + name
		}
		out = append(out, name)
	}
	for _, child := range p.Children {
		out = append(out, missingOf(child)...)
	}
	return out
}

func rowName(role string, row composition.AttributeRow) string {
	if role == "" {
		return row.ReportName()
	}
	return role + ":" + row.ReportName()
}

// typed is a value that is already in the SDK's Go form.
type typed struct{ value any }

// resolve returns the SDK Go value of one attribute from the values of its
// resource. It reports false when the resource states no usable value for it.
func resolve(row dynamicRow, values map[Selector]Value) (any, bool, error) {
	if row.Absent {
		if row.Row.Declared == nil {
			return nil, false, nil
		}
		v, err := convertRow(row.Row, row.Row.Declared)
		return v, err == nil, err
	}
	if row.Row.Origin == composition.OriginSides {
		return resolveSides(row, values)
	}
	if row.Fields == nil {
		value, ok := values[row.Selector]
		if !ok {
			return nil, false, nil
		}
		if value.Null {
			if !row.Row.Nullable {
				return nil, false, fmt.Errorf("attribute is not nullable")
			}
			return nil, true, nil
		}
		v, err := convertRow(row.Row, value.Value)
		return v, err == nil, err
	}
	var tree any
	for _, field := range row.Fields {
		member := field.Declared
		if field.Origin == composition.OriginSemreg {
			selector := row.Selector
			selector.Field = field.Field
			value, ok := values[selector]
			switch {
			case ok && !value.Null:
				member = value.Value
			case member != nil:
			case field.Nullable:
				member = nil
			case field.Mandatory:
				return nil, false, nil
			default:
				continue
			}
		}
		path, err := parsePath(field.Field)
		if err != nil {
			return nil, false, err
		}
		if tree, err = insert(tree, path, member); err != nil {
			return nil, false, fmt.Errorf("field %s: %w", field.Field, err)
		}
	}
	if tree == nil {
		return nil, false, nil
	}
	v, err := modelValue(row.ClusterID, row.AttributeID, flatten(tree))
	return v, err == nil, err
}

// resolveSides joins the codes of the sides. It reports false while one side has
// no usable value.
func resolveSides(row dynamicRow, values map[Selector]Value) (any, bool, error) {
	code, on := uint64(0), 0
	for _, field := range row.Fields {
		selector := row.Selector
		selector.Field = field.Field
		value, ok := values[selector]
		if !ok || value.Null {
			return nil, false, nil
		}
		side, err := toUint(value.Value)
		if err != nil {
			return nil, false, fmt.Errorf("field %s: %w", field.Field, err)
		}
		if side != 0 {
			code, on = side, on+1
		}
	}
	if on > 1 {
		code = row.Row.Both
	}
	v, err := convertRow(row.Row, code)
	return v, err == nil, err
}

// parsePath splits a field path into member names and list indexes.
func parsePath(path string) ([]any, error) {
	var steps []any
	for _, segment := range strings.Split(path, ".") {
		name, indexes, indexed := strings.Cut(segment, "[")
		if name != "" {
			steps = append(steps, name)
		}
		if !indexed {
			if name == "" {
				return nil, fmt.Errorf("field path %q is malformed", path)
			}
			continue
		}
		index, err := strconv.ParseUint(strings.TrimSuffix(indexes, "]"), 10, 16)
		if err != nil || !strings.HasSuffix(indexes, "]") {
			return nil, fmt.Errorf("field path %q is malformed", path)
		}
		steps = append(steps, int(index))
	}
	return steps, nil
}

type leaf struct{ value any }

func insert(node any, path []any, value any) (any, error) {
	if len(path) == 0 {
		if node != nil {
			return nil, fmt.Errorf("the member is stated twice")
		}
		return leaf{value}, nil
	}
	if node == nil {
		node = map[any]any{}
	}
	members, ok := node.(map[any]any)
	if !ok {
		return nil, fmt.Errorf("the member is a value and a structure")
	}
	for known := range members {
		if _, index := known.(int); index != isIndex(path[0]) {
			return nil, fmt.Errorf("the member is a list and a structure")
		}
	}
	child, err := insert(members[path[0]], path[1:], value)
	if err != nil {
		return nil, err
	}
	members[path[0]] = child
	return members, nil
}

func isIndex(step any) bool { _, ok := step.(int); return ok }

// flatten returns the tree as nested lists and name-keyed maps. The entries of a
// list keep the order of their indexes.
func flatten(node any) any {
	members, ok := node.(map[any]any)
	if !ok {
		return node.(leaf).value
	}
	var indexes []int
	named := map[string]any{}
	for step, child := range members {
		if index, ok := step.(int); ok {
			indexes = append(indexes, index)
		} else {
			named[step.(string)] = flatten(child)
		}
	}
	if len(indexes) == 0 {
		return named
	}
	sort.Ints(indexes)
	list := make([]any, len(indexes))
	for i, index := range indexes {
		list[i] = flatten(members[index])
	}
	return list
}

// modelValue returns the SDK Go value of an attribute from nested lists,
// name-keyed maps and scalars, by the type the SDK's data model gives the
// attribute. A member the type does not define, a mandatory member that is
// absent and a value of another type are refused.
func modelValue(clusterID, attributeID uint32, v any) (any, error) {
	definition := spec.Lookup(clusterID)
	if definition == nil {
		return nil, fmt.Errorf("cluster 0x%04X is not in the SDK's data model", clusterID)
	}
	attribute := definition.Attribute(attributeID)
	if attribute == nil {
		return nil, fmt.Errorf("attribute 0x%04X/0x%04X is not in the SDK's data model", clusterID, attributeID)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	encoded, err := spec.EncodeJSON(spec.AttributeField(attribute), raw)
	if err != nil {
		return nil, err
	}
	decoded, err := spec.DecodeAttribute(definition, attributeID, encoded)
	if err != nil {
		return nil, err
	}
	if list, ok := decoded.([]any); ok {
		return scalarList(attribute.Type.Entry, list)
	}
	return decoded, nil
}

// scalarList gives a list of scalars the element type the SDK writes; it writes
// a list of any other element type as null.
func scalarList(entry *spec.Field, list []any) (any, error) {
	if entry == nil {
		return nil, fmt.Errorf("the list has no entry type in the SDK's data model")
	}
	switch entry.Type.Kind {
	case spec.KindUint, spec.KindEnum, spec.KindBitmap:
		return listOf[uint64](list)
	case spec.KindInt:
		return listOf[int64](list)
	case spec.KindBool:
		return listOf[bool](list)
	case spec.KindString:
		return listOf[string](list)
	}
	return nil, fmt.Errorf("a list of %s has no value conversion", entry.Type.Name)
}

func listOf[T any](list []any) (any, error) {
	out := make([]T, len(list))
	for i, item := range list {
		v, ok := item.(T)
		if !ok {
			return nil, fmt.Errorf("list entry %d is %T", i, item)
		}
		out[i] = v
	}
	return out, nil
}

// convertRow returns the SDK Go value of an attribute from an encoded or
// declared value: by the row's own type for a boolean or an integer, and by the
// SDK's data model for every other type.
func convertRow(row composition.AttributeRow, v any) (any, error) {
	if _, _, integer := integerKind(row.MatterType); integer || row.MatterType == "bool" {
		return convert(row.MatterType, v)
	}
	return modelValue(row.ClusterID, row.AttributeID, v)
}

// convert returns the SDK Go value for a Matter type from an encoded or
// declared value. An integer may arrive as a Go integer or as decimal text. A
// value already in the SDK's form is returned as it is.
func convert(matterType string, v any) (any, error) {
	if sdk, ok := v.(typed); ok {
		return sdk.value, nil
	}
	if matterType == "bool" {
		switch b := v.(type) {
		case bool:
			return b, nil
		case string:
			parsed, err := strconv.ParseBool(b)
			if err != nil {
				return nil, fmt.Errorf("value %q is not a boolean", b)
			}
			return parsed, nil
		}
		return nil, fmt.Errorf("value %v is not a boolean", v)
	}
	bits, signed, ok := integerKind(matterType)
	if !ok {
		return nil, fmt.Errorf("matter type %q has no value conversion", matterType)
	}
	if signed {
		n, err := toInt(v)
		if err != nil {
			return nil, err
		}
		if bits < 64 && (n < -(1<<(bits-1)) || n >= 1<<(bits-1)) {
			return nil, fmt.Errorf("value %d does not fit %s", n, matterType)
		}
		switch bits {
		case 8:
			return int8(n), nil
		case 16:
			return int16(n), nil
		case 32:
			return int32(n), nil
		default:
			return n, nil
		}
	}
	n, err := toUint(v)
	if err != nil {
		return nil, err
	}
	if bits < 64 && n >= 1<<bits {
		return nil, fmt.Errorf("value %d does not fit %s", n, matterType)
	}
	switch bits {
	case 8:
		return uint8(n), nil
	case 16:
		return uint16(n), nil
	case 32:
		return uint32(n), nil
	default:
		return n, nil
	}
}

func integerKind(matterType string) (bits uint, signed, ok bool) {
	switch matterType {
	case "uint8", "enum8", "bitmap8", "percent":
		return 8, false, true
	case "uint16", "enum16", "bitmap16":
		return 16, false, true
	case "uint32", "bitmap32", "epoch-s":
		return 32, false, true
	case "uint64", "bitmap64":
		return 64, false, true
	case "int8":
		return 8, true, true
	case "int16", "temperature":
		return 16, true, true
	case "int32":
		return 32, true, true
	case "int64", "power-mW", "amperage-mA", "voltage-mV", "energy-mWh":
		return 64, true, true
	}
	return 0, false, false
}

func toInt(v any) (int64, error) {
	switch n := v.(type) {
	case int:
		return int64(n), nil
	case int64:
		return n, nil
	case uint64:
		if n > math.MaxInt64 {
			return 0, fmt.Errorf("value %d is outside the signed 64-bit range", n)
		}
		return int64(n), nil
	case float64:
		if n != math.Trunc(n) || math.Abs(n) > 1<<53 {
			return 0, fmt.Errorf("value %v is not an integer", n)
		}
		return int64(n), nil
	case json.Number:
		return strconv.ParseInt(n.String(), 10, 64)
	case string:
		parsed, err := strconv.ParseInt(n, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("value %q is not an integer", n)
		}
		return parsed, nil
	}
	return 0, fmt.Errorf("value %v is not an integer", v)
}

func toUint(v any) (uint64, error) {
	if n, ok := v.(uint64); ok {
		return n, nil
	}
	n, err := toInt(v)
	if err != nil {
		if s, ok := v.(string); ok {
			if u, perr := strconv.ParseUint(s, 10, 64); perr == nil {
				return u, nil
			}
		}
		return 0, err
	}
	if n < 0 {
		return 0, fmt.Errorf("value %d is negative", n)
	}
	return uint64(n), nil
}
