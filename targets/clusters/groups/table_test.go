package groups

import "testing"

func TestTableFacts(t *testing.T) {
	table := Table()
	if table.ClusterID != 0x0004 || table.Revision != 4 || table.Name != "Groups" {
		t.Fatalf("identity %#v", table)
	}
	if len(table.Features) != 1 || table.Features[0].Code != "GN" || table.Features[0].Bit != 0 || table.Features[0].Conformance != "O" {
		t.Fatalf("features %#v", table.Features)
	}
	attributes := map[string]uint32{"NameSupport": 0x0000, "FeatureMap": 0xFFFC, "ClusterRevision": 0xFFFD}
	if len(table.Attributes) != len(attributes) {
		t.Fatalf("attributes %#v", table.Attributes)
	}
	for _, a := range table.Attributes {
		if id, ok := attributes[a.Name]; !ok || id != a.ID || !a.Mandatory || a.Conformance != "M" {
			t.Fatalf("attribute %#v", a)
		}
	}
	commands := []string{"AddGroup", "ViewGroup", "GetGroupMembership", "RemoveGroup", "RemoveAllGroups", "AddGroupIfIdentifying"}
	if len(table.Commands) != len(commands) {
		t.Fatalf("commands %#v", table.Commands)
	}
	for i, c := range table.Commands {
		if c.ID != uint32(i) || c.Name != commands[i] || c.Conformance != "M" {
			t.Fatalf("command %#v", c)
		}
	}
	if len(table.Mappings) != 0 {
		t.Fatalf("the target maps no attribute of this cluster: %#v", table.Mappings)
	}
}
