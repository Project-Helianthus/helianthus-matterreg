package batterystorage

import (
	"reflect"
	"testing"
)

func TestIdentityAndKinds(t *testing.T) {
	if DeviceTypeID != 0x0018 || DeviceTypeRevision != 2 {
		t.Fatal("device type identity")
	}
	if !reflect.DeepEqual(Kinds(), []string{"resource.battery_pack"}) {
		t.Fatalf("kinds %v", Kinds())
	}
}

func TestRequirementsTree(t *testing.T) {
	counts := map[uint32]int{}
	features := map[string][]string{}
	for _, r := range Requirements() {
		if r.Element != "device_type" || r.Conformance != "M" {
			continue
		}
		if r.Min != 2 {
			t.Fatalf("%s multiplicity %d", r.Name, r.Min)
		}
		counts[r.ID]++
		for _, c := range r.Children {
			for _, f := range c.Children {
				if f.Element == "feature" && f.Name != "TAGLIST" {
					features[r.Name] = append(features[r.Name], f.Name)
				}
			}
		}
	}
	if !reflect.DeepEqual(counts, map[uint32]int{0x0510: 2, 0x0011: 2}) {
		t.Fatalf("instances %v", counts)
	}
	if !reflect.DeepEqual(features["Electrical Sensor"], []string{"ALTC", "EXPE", "DIRC", "EXPE"}) ||
		!reflect.DeepEqual(features["Power Source"], []string{"WIRED", "BAT"}) {
		t.Fatalf("features %v", features)
	}
	for _, r := range Requirements() {
		if (r.Name == "Solar Power" || r.Name == "Temperature Sensor") && (r.Mounted || r.Conformance != "O") {
			t.Fatalf("%s %#v", r.Name, r)
		}
	}
}

func TestPartGeometryMatchesRequirements(t *testing.T) {
	want := []struct {
		role             string
		device, revision uint32
		servers          []uint32
	}{
		{RolePowerSourceWired, 0x0011, 1, []uint32{0x002F}},
		{RolePowerSourceBattery, 0x0011, 1, []uint32{0x002F}},
		{RoleElectricalSensorAC, 0x0510, 1, []uint32{0x0090, 0x0091, 0x009C}},
		{RoleElectricalSensorDC, 0x0510, 1, []uint32{0x0090, 0x0091, 0x009C}},
		{RoleDeviceEnergyMgmt, 0x050D, 3, []uint32{0x0098}},
	}
	parts := Parts()
	if len(parts) != len(want) {
		t.Fatalf("%d parts", len(parts))
	}
	for i, w := range want {
		p := parts[i]
		if p.Role != w.role || p.DeviceTypeID != w.device || p.Revision != w.revision || p.Count != 1 || len(p.Children) != 0 || p.Optional || p.Each != nil {
			t.Fatalf("part %#v", p)
		}
		var got []uint32
		for _, s := range p.Servers {
			got = append(got, s.ClusterID)
		}
		if !reflect.DeepEqual(got, w.servers) {
			t.Fatalf("%s servers %v", p.Role, got)
		}
		for _, r := range p.Attributes {
			if r.PartKey != p.Role {
				t.Fatalf("%s row %s sits at %q", p.Role, r.ReportName(), r.PartKey)
			}
		}
	}
}

func TestFoldsNameNothingTheTargetDoesNotName(t *testing.T) {
	if len(Folds()) != 0 {
		t.Fatalf("folds %#v", Folds())
	}
}
