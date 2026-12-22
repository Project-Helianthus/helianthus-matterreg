package partrows

import (
	"reflect"
	"testing"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

func table() clusters.Table {
	return clusters.Table{
		ClusterID: 0x1234, Name: "Synthetic", Revision: 7,
		Features: []clusters.Feature{{Bit: 0, Code: "AAA"}, {Bit: 3, Code: "BBB"}},
		Attributes: []clusters.Attribute{
			{ID: 0, Name: "Always", Conformance: "M", Mandatory: true},
			{ID: 1, Name: "WithAAA", Conformance: "AAA"},
			{ID: 2, Name: "WithBBB", Conformance: "BBB"},
			{ID: 3, Name: "Named", Conformance: "O"},
			{ID: 4, Name: "Optional", Conformance: "O"},
			{ID: 5, Name: "Accuracy", Conformance: "M", Mandatory: true},
			{ID: 0xFFFC, Name: "FeatureMap", Conformance: "M", Mandatory: true},
			{ID: 0xFFFD, Name: "ClusterRevision", Conformance: "M", Mandatory: true},
		},
	}
}

func byName(rows []composition.AttributeRow) map[string]composition.AttributeRow {
	out := map[string]composition.AttributeRow{}
	for _, r := range rows {
		out[r.ReportName()] = r
	}
	return out
}

func TestMandatorySelection(t *testing.T) {
	c := Cluster{Table: table(), Features: []string{"BBB"}, Attributes: []string{"Named"}}
	rows := byName(c.Rows("p"))
	for _, name := range []string{"Synthetic.Always", "Synthetic.WithBBB", "Synthetic.Named", "Synthetic.Accuracy", "Synthetic.FeatureMap", "Synthetic.ClusterRevision"} {
		if _, ok := rows[name]; !ok {
			t.Fatalf("%s has no row", name)
		}
	}
	for _, name := range []string{"Synthetic.WithAAA", "Synthetic.Optional"} {
		if _, ok := rows[name]; ok {
			t.Fatalf("%s is not mandatory for this mounting", name)
		}
	}
}

func TestSourcesAndFeatureMap(t *testing.T) {
	c := Cluster{Table: table(), Features: []string{"AAA", "BBB"}}
	rows := byName(c.Rows("p"))
	if r := rows["Synthetic.FeatureMap"]; r.Origin != composition.OriginDeclared || r.Declared != 9 {
		t.Fatalf("feature map %#v", r)
	}
	if r := rows["Synthetic.ClusterRevision"]; r.Origin != composition.OriginDeclared || r.Declared != 7 {
		t.Fatalf("revision %#v", r)
	}
	if r := rows["Synthetic.Always"]; r.Origin != composition.OriginMissing || r.Reason != UnmappedReason || r.Declared != nil || r.PartKey != "p" {
		t.Fatalf("dynamic row %#v", r)
	}
	open := Cluster{Table: table(), Features: []string{"AAA"}, FeatureChoice: "open choice"}
	if r := byName(open.Rows("p"))["Synthetic.FeatureMap"]; r.Origin != composition.OriginMissing || r.Detail != "open choice" || r.Declared != nil {
		t.Fatalf("open feature map %#v", r)
	}
}

func TestAccuracyFields(t *testing.T) {
	var fields []string
	for _, r := range (Cluster{Table: table()}).Rows("p") {
		if r.Name == "Accuracy" && r.Field != "" {
			if r.Origin != composition.OriginMissing {
				t.Fatalf("%s origin %s", r.Field, r.Origin)
			}
			fields = append(fields, r.Field)
		}
	}
	want := []string{"MeasurementType", "Measured", "MinMeasuredValue", "MaxMeasuredValue", "AccuracyRanges", "RangeMin", "RangeMax"}
	if !reflect.DeepEqual(fields, want) {
		t.Fatalf("fields %v", fields)
	}
}

func TestDescriptor(t *testing.T) {
	rows := byName(Descriptor("p", 0x0011, 1, []uint32{0x001D, 0x002F}, true, nil))
	if got := rows["Descriptor.DeviceTypeList"].Declared; !reflect.DeepEqual(got, []any{map[string]any{"device_type": "0x0011", "revision": 1}}) {
		t.Fatalf("device type list %v", got)
	}
	if got := rows["Descriptor.ServerList"].Declared; !reflect.DeepEqual(got, []any{"0x001D", "0x002F"}) {
		t.Fatalf("server list %v", got)
	}
	if rows["Descriptor.FeatureMap"].Declared != 1 {
		t.Fatalf("feature map %v", rows["Descriptor.FeatureMap"].Declared)
	}
	if r := rows["Descriptor.TagList"]; r.Origin != composition.OriginMissing || r.Reason != UnmappedReason {
		t.Fatalf("tag list %#v", r)
	}
	plain := byName(Descriptor("", 0x0017, 1, []uint32{0x001D}, false, []string{"a", "b"}))
	if _, ok := plain["Descriptor.TagList"]; ok {
		t.Fatal("tag list without TAGLIST")
	}
	if plain["Descriptor.FeatureMap"].Declared != 0 || !reflect.DeepEqual(plain["Descriptor.PartsList"].Declared, []any{"a", "b"}) {
		t.Fatalf("plain %#v", plain)
	}
}

// Mutations caught: a missing row kept beside its source, a source without the
// identity of the table, an optional attribute made mandatory, a member that
// is mandatory though its source says it is nullable.
func TestStatePutsTheSourcesInPlaceOfTheMissingRows(t *testing.T) {
	c := Cluster{Table: table(), Features: []string{"AAA"}}
	c.Table.Attributes[4].Nullable, c.Table.Attributes[4].MatterType = true, "int16"
	rows := c.State("p", Declared(0, 5), Declared(4, nil),
		composition.AttributeRow{AttributeID: 1, Origin: composition.OriginFields},
		composition.AttributeRow{AttributeID: 1, Field: "Needed", Origin: composition.OriginSemreg},
		composition.AttributeRow{AttributeID: 1, Field: "Open", Nullable: true, Origin: composition.OriginSemreg})
	if len(rows) != len(c.Rows("p"))+3 {
		t.Fatalf("%d rows", len(rows))
	}
	got := byName(rows)
	if r := got["Synthetic.Always"]; r.Origin != composition.OriginDeclared || r.Declared != 5 || !r.Mandatory || r.PartKey != "p" || r.ClusterID != 0x1234 {
		t.Fatalf("stated row %#v", r)
	}
	if r := got["Synthetic.Optional"]; r.Mandatory || !r.Nullable || r.MatterType != "int16" || r.Name != "Optional" {
		t.Fatalf("optional row %#v", r)
	}
	mandatory := map[string]bool{}
	for _, r := range rows {
		if r.AttributeID == 1 {
			mandatory[r.Field] = r.Mandatory
		}
	}
	if !reflect.DeepEqual(mandatory, map[string]bool{"": true, "Needed": true, "Open": false}) {
		t.Fatalf("members %v", mandatory)
	}
	if r := got["Synthetic.Accuracy"]; r.Origin != composition.OriginMissing {
		t.Fatalf("a row with no source %#v", r)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("accepted a source of an attribute the table does not have")
		}
	}()
	c.State("p", Declared(0x99, 0))
}

func TestCodesAndTags(t *testing.T) {
	if got := Codes("a.mode", map[string]uint64{"off": 0, "on": 4}); !reflect.DeepEqual(got, map[string]uint64{"a.mode.off": 0, "a.mode.on": 4}) {
		t.Fatalf("codes %v", got)
	}
	if r := Ordinal("p"); r.PartKey != "p" || r.ClusterID != 0x001D || r.AttributeID != 0x0004 || r.Origin != composition.OriginOrdinal || r.Declared != 7 || r.Mandatory {
		t.Fatalf("ordinal row %#v", r)
	}
	rows := byName(Tagged(Descriptor("p", 0x0011, 1, []uint32{0x001D}, true, nil), "tag"))
	if r := rows["Descriptor.TagList"]; r.Origin != composition.OriginDeclared || r.Reason != "" || !reflect.DeepEqual(r.Declared, []any{"tag"}) {
		t.Fatalf("tag list %#v", r)
	}
	if r := rows["Descriptor.ServerList"]; !reflect.DeepEqual(r.Declared, []any{"0x001D"}) {
		t.Fatalf("server list %#v", r)
	}
}

// Mutations caught: a member of the subject left out of a row, a row of another
// resource read from the resource of the profile, bounds or codes dropped, a
// fallback that changes the row it is given.
func TestASubjectFeedsItsRows(t *testing.T) {
	own := Subject{Pack: "a.pack", Version: "1.0.0", Dimension: "a.dimension"}
	far := own
	far.Via = []composition.Hop{{Relation: "a.meter"}}
	want := composition.AttributeRow{
		AttributeID: 4, Origin: composition.OriginSemreg, PackID: "a.pack", PackVersion: "1.0.0", Element: "a.power",
		Dimension: "a.dimension", Encoder: "watt_to_milliwatt", Own: true,
	}
	if got := own.Fact(4, "a.power", "watt_to_milliwatt"); !reflect.DeepEqual(got, want) {
		t.Fatalf("fact %#v", got)
	}
	want.Own, want.Via = false, far.Via
	if got := far.Fact(4, "a.power", "watt_to_milliwatt"); !reflect.DeepEqual(got, want) {
		t.Fatalf("fact of another resource %#v", got)
	}
	want.Round = &composition.Range{Minimum: -5, Maximum: 9}
	rounded := far.Rounded(4, "a.power", "watt_to_milliwatt", -5, 9)
	if !reflect.DeepEqual(rounded, want) {
		t.Fatalf("rounded %#v", rounded)
	}
	coded := own.Coded(1, "a.state", map[string]uint64{"on": 2})
	if coded.Encoder != "symbol_to_enum" || coded.Element != "a.state" || !coded.Own || !reflect.DeepEqual(coded.Symbols, map[string]uint64{"a.state.on": 2}) {
		t.Fatalf("coded %#v", coded)
	}
	null, declared := OrNull(rounded), OrDeclared(rounded, 7)
	if null.Absent != composition.AbsentNull || null.Declared != nil || declared.Declared != 7 || declared.Absent != "" || !reflect.DeepEqual(rounded, want) {
		t.Fatalf("fallbacks %#v %#v", null, declared)
	}
}

// Mutations caught: a figure of one measurement type fed to another, the pack
// prefix or the qualifier left out, a figure without an element fed, a member
// without the declared value that stands in for it.
func TestTheMembersOfAnAccuracy(t *testing.T) {
	of := Accuracy{Subject: Subject{Pack: "a.pack", Version: "1.0.0", Dimension: "a.dimension"}, Prefix: "a"}
	type source struct {
		element, encoder string
		declared         any
	}
	read := func(a Accuracy, symbol string) map[string]source {
		out := map[string]source{}
		for _, row := range a.Members(2, "[1].", 5, symbol, -Limit) {
			out[row.Field] = source{row.Element, row.Encoder, row.Declared}
			if row.AttributeID != 2 {
				t.Errorf("%s sits at attribute %d", row.Field, row.AttributeID)
			}
			qualified := reflect.DeepEqual(row.Qualifiers, []composition.Qualifier{{Dimension: "a.dimension.measurement_type", Value: symbol}})
			if qualified != (row.Origin == composition.OriginSemreg) {
				t.Errorf("%s of %s: qualifiers %+v", row.Field, symbol, row.Qualifiers)
			}
		}
		return out
	}
	figures := func(suffix, encoder string) map[string]source {
		element := func(name string) string {
			if suffix == "" {
				return ""
			}
			return "a.accuracy." + name + suffix
		}
		return map[string]source{
			"[1].MeasurementType":              {"", "", 5},
			"[1].Measured":                     {"a.accuracy.measured", "boolean", false},
			"[1].MinMeasuredValue":             {element("measured_minimum"), encoder, -Limit},
			"[1].MaxMeasuredValue":             {element("measured_maximum"), encoder, Limit},
			"[1].AccuracyRanges[0].RangeMin":   {element("range_minimum"), encoder, -Limit},
			"[1].AccuracyRanges[0].RangeMax":   {element("range_maximum"), encoder, Limit},
			"[1].AccuracyRanges[0].PercentMax": {"a.accuracy.ratio_maximum", "ratio_to_percent100ths", 10000},
		}
	}
	for symbol, want := range map[string]map[string]source{
		"active_power":   figures("_active_power", "watt_to_milliwatt"),
		"active_current": figures("_active_current", "ampere_to_milliampere"),
		"voltage":        figures("", ""),
	} {
		if got := read(of, symbol); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v\nwant %v", symbol, got, want)
		}
	}
	for field, got := range read(Accuracy{}, "active_power") {
		if got.element != "" || got.declared == nil {
			t.Errorf("%s has a source %+v where no fact is named", field, got)
		}
	}
	want := map[string]any{
		"MeasurementType": 5, "Measured": false, "MinMeasuredValue": int64(0), "MaxMeasuredValue": Limit,
		"AccuracyRanges": []any{map[string]any{"RangeMin": int64(0), "RangeMax": Limit, "PercentMax": 10000}},
	}
	if got := Widest(5, 0); !reflect.DeepEqual(got, want) {
		t.Errorf("widest %v", got)
	}
}

// Mutations caught: a server missing from the ServerList or from the part, a tag
// list on a part without a tag, the tag of another namespace.
func TestAPartCarriesItsDescriptor(t *testing.T) {
	for tag, features := range map[int]int{0: 0, 2: 1} {
		part := Part("p", 0x0510, 1, tag, []composition.AttributeRow{Declared(9, 1)}, table())
		if part.Role != "p" || part.DeviceTypeID != 0x0510 || part.Revision != 1 || part.Count != 1 || part.Optional || part.Each != nil ||
			!reflect.DeepEqual(part.Servers, Servers(table())) {
			t.Fatalf("part %#v", part)
		}
		rows := byName(part.Attributes)
		if got := rows["Descriptor.ServerList"].Declared; !reflect.DeepEqual(got, []any{"0x001D", "0x1234"}) {
			t.Errorf("server list %v", got)
		}
		if rows["Descriptor.FeatureMap"].Declared != features {
			t.Errorf("tag %d: feature map %v", tag, rows["Descriptor.FeatureMap"].Declared)
		}
		list, ok := rows["Descriptor.TagList"]
		if ok != (tag != 0) || ok && !reflect.DeepEqual(list.Declared, []any{map[string]any{"MfgCode": nil, "NamespaceId": 7, "Tag": tag}}) {
			t.Errorf("tag %d: tag list %#v", tag, list)
		}
		if last := part.Attributes[len(part.Attributes)-1]; last.AttributeID != 9 || last.Declared != 1 {
			t.Errorf("own row %#v", last)
		}
	}
}
