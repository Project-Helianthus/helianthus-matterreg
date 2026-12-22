package node

import (
	"reflect"
	"strings"
	"testing"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"
	"thingfabric.dev/go-fabric/cluster/spec"
	descriptordef "thingfabric.dev/go-fabric/cluster/spec/descriptor"
	"thingfabric.dev/go-fabric/cluster/spec/electricalpowermeasurement"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

const (
	declared = composition.OriginDeclared
	semregO  = composition.OriginSemreg
	missingO = composition.OriginMissing
)

func accuracyRow(field, origin string, value any) composition.AttributeRow {
	row := composition.AttributeRow{
		ClusterID: 0x0090, ClusterName: "Electrical Power Measurement", AttributeID: 0x0002, Name: "Accuracy",
		MatterType: "list[MeasurementAccuracyStruct]", Mandatory: true, Field: field, Origin: origin, Declared: value,
	}
	if origin == semregO {
		row.Element, row.Declared = value.(string), nil
	}
	return row
}

func accuracyRows() []composition.AttributeRow {
	return []composition.AttributeRow{
		accuracyRow("", composition.OriginFields, nil),
		accuracyRow("[0].MeasurementType", declared, "ActivePower"),
		accuracyRow("[0].Measured", semregO, "synthetic.measured"),
		accuracyRow("[0].MinMeasuredValue", declared, 0),
		accuracyRow("[0].MaxMeasuredValue", semregO, "synthetic.maximum"),
		accuracyRow("[0].AccuracyRanges[0].RangeMin", declared, 0),
		accuracyRow("[0].AccuracyRanges[0].RangeMax", semregO, "synthetic.maximum"),
		accuracyRow("[0].AccuracyRanges[0].PercentMax", declared, 100),
	}
}

func placed(t *testing.T, rows []composition.AttributeRow, elements ...string) *partRows {
	t.Helper()
	p := &partRows{}
	err := fill(p, nil, rows, func(_ Selector, element string) bool {
		for _, known := range elements {
			if known == element {
				return true
			}
		}
		return false
	}, nothingKnown)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFieldRowsBuildTheAccuracyList(t *testing.T) {
	p := placed(t, accuracyRows(), "synthetic.measured", "synthetic.maximum")
	if len(p.Missing) != 0 || len(p.Dynamic) != 1 {
		t.Fatalf("missing %v dynamic %d", p.Missing, len(p.Dynamic))
	}
	at := func(field string) Selector { return Selector{ClusterID: 0x0090, AttributeID: 0x0002, Field: field} }
	values := map[Selector]Value{
		at("[0].Measured"):                   {Value: true},
		at("[0].MaxMeasuredValue"):           {Value: int64(5000000)},
		at("[0].AccuracyRanges[0].RangeMax"): {Value: int64(4000000)},
	}
	got, ok, err := resolve(p.Dynamic[0], values)
	if err != nil || !ok {
		t.Fatalf("resolve: %v %v", ok, err)
	}
	percent := uint16(100)
	want := spec.List[electricalpowermeasurement.MeasurementAccuracyStruct]{{
		MeasurementType: 5, Measured: true, MinMeasuredValue: 0, MaxMeasuredValue: 5000000,
		AccuracyRanges: []electricalpowermeasurement.MeasurementAccuracyRangeStruct{{RangeMin: 0, RangeMax: 4000000, PercentMax: &percent}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("accuracy %#v\nwant %#v", got, want)
	}
	delete(values, at("[0].Measured"))
	if _, ok, err := resolve(p.Dynamic[0], values); ok || err != nil {
		t.Fatalf("a mandatory member without a value gives a value: %v %v", ok, err)
	}
}

// A declared value stands in for a member without a usable value and for one
// whose element is not admitted. Mutations caught: the declared value used beside
// a stated one, a member with a declared value reported as missing, the value of
// an element that is not admitted.
func TestAMemberFallsBackToItsDeclaredValue(t *testing.T) {
	rows := accuracyRows()
	rows[2].Declared = false
	admitted, withheld := []string{"synthetic.measured", "synthetic.maximum"}, []string{"synthetic.maximum"}
	at := func(field string) Selector { return Selector{ClusterID: 0x0090, AttributeID: 0x0002, Field: field} }
	measured := at("[0].Measured")
	values := map[Selector]Value{at("[0].MaxMeasuredValue"): {Value: int64(5)}, at("[0].AccuracyRanges[0].RangeMax"): {Value: int64(5)}}
	for name, tc := range map[string]struct {
		elements []string
		value    *Value
		want     bool
	}{
		"no fact":              {admitted, nil, false},
		"no usable value":      {admitted, &Value{Null: true}, false},
		"stated":               {admitted, &Value{Value: true}, true},
		"not admitted":         {withheld, nil, false},
		"stated, not admitted": {withheld, &Value{Value: true}, false},
	} {
		p := placed(t, rows, tc.elements...)
		if len(p.Missing) != 0 || len(p.Dynamic) != 1 {
			t.Fatalf("%s: missing %v dynamic %d", name, p.Missing, len(p.Dynamic))
		}
		delete(values, measured)
		if tc.value != nil {
			values[measured] = *tc.value
		}
		got, ok, err := resolve(p.Dynamic[0], values)
		if err != nil || !ok {
			t.Fatalf("%s: %v %v", name, ok, err)
		}
		if list := got.(spec.List[electricalpowermeasurement.MeasurementAccuracyStruct]); list[0].Measured != tc.want {
			t.Errorf("%s: measured %v", name, list[0].Measured)
		}
	}
}

func TestFieldWithoutASourceIsNamedOrLeftOut(t *testing.T) {
	p := placed(t, accuracyRows(), "synthetic.maximum")
	if !reflect.DeepEqual(p.Missing, []string{"Electrical Power Measurement.Accuracy[0].Measured"}) || len(p.Dynamic) != 0 {
		t.Fatalf("missing %v dynamic %v", p.Missing, p.Dynamic)
	}
	unsourced := accuracyRows()
	unsourced[1].Origin = missingO
	if p := placed(t, unsourced, "synthetic.measured", "synthetic.maximum"); !reflect.DeepEqual(p.Missing, []string{"Electrical Power Measurement.Accuracy[0].MeasurementType"}) {
		t.Fatalf("missing %v", p.Missing)
	}
	optionalField := accuracyRows()
	optionalField[2].Mandatory = false
	if p := placed(t, optionalField, "synthetic.maximum"); len(p.Missing) != 0 || len(p.Dynamic) != 1 || len(p.Dynamic[0].Fields) != 6 {
		t.Fatalf("optional field: missing %v dynamic %v", p.Missing, p.Dynamic)
	}
	optional := accuracyRows()
	optional[0].Mandatory = false
	if p := placed(t, optional, "synthetic.maximum"); len(p.Missing) != 0 || len(p.Dynamic) != 0 {
		t.Fatalf("optional attribute: missing %v dynamic %v", p.Missing, p.Dynamic)
	}
	if err := fill(&partRows{}, nil, accuracyRows()[:1], func(Selector, string) bool { return true }, nothingKnown); err == nil {
		t.Fatal("an attribute built from no field is accepted")
	}
}

func TestModelValueConvertsByTheDataModel(t *testing.T) {
	cases := []struct {
		name               string
		cluster, attribute uint32
		in, want           any
	}{
		{"enumeration by name", 0x0090, 0x0000, "Ac", uint64(2)},
		{"enumeration by number", 0x0090, 0x0000, 1, uint64(1)},
		{"string", 0x002F, 0x0002, "synthetic", "synthetic"},
		{"list of enumerations", 0x002F, 0x0012, []any{1, 2}, []uint64{1, 2}},
		{"empty list of integers", 0x002F, 0x001F, []any{}, []uint64{}},
		{"null", 0x0091, 0x0001, nil, nil},
		{"tags", 0x001D, 0x0004, []any{map[string]any{"MfgCode": nil, "NamespaceId": 7, "Tag": 1}},
			spec.List[descriptordef.Semtag]{{MfgCode: spec.NullOf[uint16](), NamespaceId: 7, Tag: 1}}},
	}
	for _, tc := range cases {
		got, err := modelValue(tc.cluster, tc.attribute, tc.in)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s = %#v, %v; want %#v", tc.name, got, err, tc.want)
		}
	}
	for name, tc := range map[string]struct {
		cluster, attribute uint32
		in                 any
	}{
		"unknown cluster":          {0xFFF1FC00, 0, 1},
		"unknown attribute":        {0x0090, 0x7FFF, 1},
		"null where not nullable":  {0x0090, 0x0000, nil},
		"mandatory member absent":  {0x0091, 0x0001, map[string]any{}},
		"member not in the struct": {0x0091, 0x0001, map[string]any{"Energy": 1, "Other": 1}},
		"another shape":            {0x0090, 0x0002, 5},
	} {
		if got, err := modelValue(tc.cluster, tc.attribute, tc.in); err == nil {
			t.Errorf("%s = %#v", name, got)
		}
	}
}

func TestFieldPaths(t *testing.T) {
	if got, err := parsePath("[1].AccuracyRanges[0].RangeMin"); err != nil || !reflect.DeepEqual(got, []any{1, "AccuracyRanges", 0, "RangeMin"}) {
		t.Fatalf("path %v, %v", got, err)
	}
	for _, path := range []string{"", "a..b", "[x]", "[0", "a[0][1]", "[-1]"} {
		if got, err := parsePath(path); err == nil {
			t.Errorf("path %q = %v", path, got)
		}
	}
	build := func(paths ...string) (any, error) {
		var tree any
		for i, path := range paths {
			steps, err := parsePath(path)
			if err != nil {
				return nil, err
			}
			if tree, err = insert(tree, steps, i); err != nil {
				return nil, err
			}
		}
		return flatten(tree), nil
	}
	if got, err := build("[2].A", "[0].A", "[0].B"); err != nil || !reflect.DeepEqual(got, []any{map[string]any{"A": 1, "B": 2}, map[string]any{"A": 0}}) {
		t.Fatalf("tree %v, %v", got, err)
	}
	for _, paths := range [][]string{{"A", "A"}, {"A", "A.B"}, {"A.B", "A"}, {"[0]", "A"}} {
		if got, err := build(paths...); err == nil {
			t.Errorf("%v = %v", paths, got)
		}
	}
}

func TestTagListNeedsADeclaredValue(t *testing.T) {
	row := composition.AttributeRow{ClusterID: 0x001D, ClusterName: "Descriptor", AttributeID: 0x0004, Name: "TagList", MatterType: "list", Mandatory: true, Origin: missingO}
	if p := placed(t, []composition.AttributeRow{row}); !reflect.DeepEqual(p.Missing, []string{"Descriptor.TagList"}) || p.Tags != nil {
		t.Fatalf("missing %v tags %v", p.Missing, p.Tags)
	}
	row.Origin, row.Declared = declared, []any{map[string]any{"MfgCode": nil, "NamespaceId": 7, "Tag": 1}}
	if p := placed(t, []composition.AttributeRow{row}); len(p.Missing) != 0 || len(p.Tags) != 1 || p.Tags[0].NamespaceId != 7 || p.Tags[0].Tag != 1 {
		t.Fatalf("missing %v tags %v", p.Missing, p.Tags)
	}
}

// TestRowKeyReadsEveryMemberOfTheFactKey changes one member at a time.
func TestRowKeyReadsEveryMemberOfTheFactKey(t *testing.T) {
	row := composition.AttributeRow{Element: "synthetic.fact", PackID: "synthetic.pack", PackVersion: "1.0.0", Dimension: "synthetic.dimension", DimensionValue: "one"}
	key := func(change func(*semreg.FactKey)) semreg.FactKey {
		out := semreg.FactKey{PackID: "synthetic.pack", PackVersion: "1.0.0", FactID: "synthetic.fact", Dimensions: []semreg.Dimension{
			{ID: "synthetic.dimension", Value: symbol("synthetic.dimension", "one", true)},
		}}
		change(&out)
		return out
	}
	if !rowKey(row, key(func(*semreg.FactKey) {})) {
		t.Fatal("the row's own key does not match")
	}
	for name, change := range map[string]func(*semreg.FactKey){
		"fact id":              func(k *semreg.FactKey) { k.FactID = "synthetic.other" },
		"pack id":              func(k *semreg.FactKey) { k.PackID = "synthetic.other" },
		"pack version":         func(k *semreg.FactKey) { k.PackVersion = "2.0.0" },
		"dimension id":         func(k *semreg.FactKey) { k.Dimensions[0].ID = "synthetic.other" },
		"dimension value":      func(k *semreg.FactKey) { k.Dimensions[0].Value = symbol("synthetic.dimension", "two", true) },
		"dimension value kind": func(k *semreg.FactKey) { k.Dimensions[0].Value = boolean(true) },
		"no dimension":         func(k *semreg.FactKey) { k.Dimensions = nil },
	} {
		if rowKey(row, key(change)) {
			t.Errorf("%s: another key matches", name)
		}
	}
}

// TestContainersReadEveryMemberOfTheRelation changes one member at a time.
func TestContainersReadEveryMemberOfTheRelation(t *testing.T) {
	relation := func(change func(*graph.LensRelation)) graph.LensRelation {
		out := graph.LensRelation{
			Definition: semreg.PackElement(semreg.DefinitionRef{ID: "synthetic.relation"}), From: "whole", To: "part",
			InPlane: true, CoreType: graph.CoreContains, Orientation: graph.OrientationAsCore,
		}
		change(&out)
		return out
	}
	own := relation(func(*graph.LensRelation) {})
	want := map[string]container{"part": {whole: "whole", key: "synthetic.relation:whole>part"}}
	if got := containersOf([]graph.LensRelation{own, own}); !reflect.DeepEqual(got, want) {
		t.Fatalf("containers %v", got)
	}
	inverse := relation(func(r *graph.LensRelation) { r.Orientation, r.From, r.To = graph.OrientationInverse, "part", "whole" })
	if got := containersOf([]graph.LensRelation{inverse}); got["part"].whole != "whole" || len(got) != 1 {
		t.Fatalf("inverse relation %v", got)
	}
	for name, change := range map[string]func(*graph.LensRelation){
		"not in plane":      func(r *graph.LensRelation) { r.InPlane = false },
		"another core type": func(r *graph.LensRelation) { r.CoreType = graph.CoreGroups },
		"no core type":      func(r *graph.LensRelation) { r.CoreType = "" },
		"another part":      func(r *graph.LensRelation) { r.To = "other" },
		"the other way":     func(r *graph.LensRelation) { r.Orientation = graph.OrientationInverse },
	} {
		if got := containersOf([]graph.LensRelation{relation(change)}); got["part"].whole != "" {
			t.Errorf("%s: %v", name, got)
		}
	}
	second := relation(func(r *graph.LensRelation) { r.From = "second" })
	if got := containersOf([]graph.LensRelation{own, second}); got["part"].whole != "" {
		t.Fatalf("a part in two resources has a container: %v", got)
	}
}

func TestReportNameOfAField(t *testing.T) {
	row := accuracyRow("[0].Measured", declared, true)
	if got := rowName("sensor", row); got != "sensor:Electrical Power Measurement.Accuracy[0].Measured" {
		t.Fatal(got)
	}
	row.Field = "Energy"
	if got := rowName("", row); !strings.HasSuffix(got, "Accuracy.Energy") {
		t.Fatal(got)
	}
}
