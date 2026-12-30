package temperaturemeasurement

import (
	"testing"

	"thingfabric.dev/go-fabric/cluster/spec"
	_ "thingfabric.dev/go-fabric/cluster/spec/temperaturemeasurement"
)

// The expected values are those of the Matter 1.6.1 model of the selected SDK
// and of the cluster's own table of attributes.
func TestTableFacts(t *testing.T) {
	table := Table()
	if table.ClusterID != 0x0402 || table.Revision != 6 || table.Name != "Temperature Measurement" {
		t.Fatalf("identity %#v", table)
	}
	if len(table.Features) != 0 || len(table.Commands) != 0 || len(table.Mappings) != 0 {
		t.Fatalf("features %v, commands %v, mappings %v", table.Features, table.Commands, table.Mappings)
	}
	want := map[uint32]struct {
		name                string
		nullable, mandatory bool
	}{
		0x0000: {"MeasuredValue", true, true}, 0x0001: {"MinMeasuredValue", true, true}, 0x0002: {"MaxMeasuredValue", true, true},
		0x0003: {"Tolerance", false, false}, 0xFFFC: {"FeatureMap", false, true}, 0xFFFD: {"ClusterRevision", false, true},
	}
	if len(table.Attributes) != len(want) {
		t.Fatalf("attributes %#v", table.Attributes)
	}
	definition := spec.Lookup(table.ClusterID)
	if definition == nil || definition.Revision != table.Revision {
		t.Fatalf("SDK definition %+v", definition)
	}
	for _, a := range table.Attributes {
		w, ok := want[a.ID]
		if !ok || a.Name != w.name || a.Nullable != w.nullable || a.Mandatory != w.mandatory || a.Access != "R V" {
			t.Fatalf("attribute %#v", a)
		}
		if a.ID >= 0xFFF8 {
			continue
		}
		model := definition.Attribute(a.ID)
		if model == nil || model.Name != a.Name || model.Type.Name != a.MatterType || model.Quality.Nullable != a.Nullable || model.Conformance.Text != a.Conformance {
			t.Fatalf("0x%04X is %#v in the table and %+v in the SDK", a.ID, a, model)
		}
	}
}
