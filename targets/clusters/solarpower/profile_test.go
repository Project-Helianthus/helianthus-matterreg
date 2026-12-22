package solarpower

import (
	"reflect"
	"testing"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

type key struct {
	part      string
	cluster   uint32
	attribute uint32
	field     string
}

func allRows() []composition.AttributeRow {
	rows := Rows()
	for _, p := range Parts() {
		rows = append(rows, p.Attributes...)
	}
	return rows
}

func TestIdentityAndKinds(t *testing.T) {
	if DeviceTypeID != 0x0017 || DeviceTypeRevision != 1 {
		t.Fatal("device type identity")
	}
	if !reflect.DeepEqual(Kinds(), []string{"resource.inverter"}) {
		t.Fatalf("kinds %v", Kinds())
	}
}

func TestRequirementsTree(t *testing.T) {
	tree := Requirements()
	var nested []partrows.Requirement
	for _, r := range tree {
		if r.Element == "device_type" && r.Conformance == "M" {
			nested = append(nested, r)
		}
	}
	if len(nested) != 2 || nested[0].ID != 0x0011 || nested[1].ID != 0x0510 || nested[0].Min != 1 || nested[1].Min != 1 {
		t.Fatalf("mandatory nested device types %#v", nested)
	}
	if tags := nested[0].Children[1]; tags.Children[0].Name != "TAGLIST" || tags.Children[0].Mounted || tags.Children[0].Note == "" {
		t.Fatalf("the tag the target does not declare: %#v", tags)
	}
	powerSource := nested[0].Children[0]
	if powerSource.ID != 0x002F || powerSource.Children[0].Name != "WIRED" || powerSource.Children[0].Conformance != "M" {
		t.Fatalf("power source requirement %#v", powerSource)
	}
	var energy, power partrows.Requirement
	for _, c := range nested[1].Children {
		switch c.ID {
		case 0x0091:
			energy = c
		case 0x0090:
			power = c
		}
	}
	if energy.Children[0].Name != "EXPE" || len(power.Children) != 2 || power.Children[0].Name != "Voltage" || power.Children[1].Name != "ActiveCurrent" {
		t.Fatalf("electrical sensor requirements %#v %#v", power, energy)
	}
	for _, r := range tree {
		if r.Name == "Device Energy Management" && (r.Mounted || r.Conformance != "desc") {
			t.Fatalf("device energy management %#v", r)
		}
		if r.Name == "Temperature Sensor" && (r.Mounted || r.Conformance != "O") {
			t.Fatalf("temperature sensor %#v", r)
		}
	}
}

func TestPartGeometryMatchesRequirements(t *testing.T) {
	parts := Parts()
	if len(parts) != 3 {
		t.Fatalf("parts %d", len(parts))
	}
	want := map[string]struct {
		device, revision uint32
		servers          []uint32
	}{
		RolePowerSource:      {0x0011, 1, []uint32{0x002F}},
		RoleElectricalSensor: {0x0510, 1, []uint32{0x0090, 0x0091, 0x009C}},
		RoleDirectCurrent:    {0x0510, 1, []uint32{0x0090, 0x0091, 0x009C}},
	}
	for _, p := range parts {
		w, ok := want[p.Role]
		if !ok || p.DeviceTypeID != w.device || p.Revision != w.revision || p.Count != 1 || len(p.Children) != 0 || p.Each != nil ||
			p.Optional != (p.Role == RoleDirectCurrent) {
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
	for _, r := range Rows() {
		if r.PartKey != "" {
			t.Fatalf("root row %s sits at %q", r.ReportName(), r.PartKey)
		}
	}
}

func TestFoldsAreDeclaredLosses(t *testing.T) {
	want := map[string]string{"dc_input": "pv.dimension.input", "phase": "pv.dimension.phase"}
	folds := Folds()
	if len(folds) != len(want) {
		t.Fatalf("folds %#v", folds)
	}
	for _, f := range folds {
		if want[f.Name] == "" || f.Kind != "identity" || !f.Declared || !reflect.DeepEqual(f.SourceItems, []string{want[f.Name]}) {
			t.Fatalf("fold %#v", f)
		}
	}
}

func TestEveryMandatoryAttributeOfMountedClustersHasARow(t *testing.T) {
	rows := map[key]bool{}
	for _, r := range allRows() {
		rows[key{r.PartKey, r.ClusterID, r.AttributeID, ""}] = true
	}
	mandatory := map[string][]uint32{
		RolePowerSource:      {0x002F, 0x0000, 0x0001, 0x0002, 0x0005, 0x001F, 0xFFFC, 0xFFFD},
		RoleElectricalSensor: {0x0090, 0x0000, 0x0001, 0x0002, 0x0004, 0x0005, 0x0008, 0xFFFC, 0xFFFD},
	}
	for part, ids := range mandatory {
		for _, id := range ids[1:] {
			if !rows[key{part, ids[0], id, ""}] {
				t.Fatalf("%s cluster %#x attribute %#x has no row", part, ids[0], id)
			}
		}
	}
	for _, id := range mandatory[RoleElectricalSensor][1:] {
		if !rows[key{RoleDirectCurrent, 0x0090, id, ""}] {
			t.Fatalf("direct current attribute %#x has no row", id)
		}
	}
	for _, c := range []struct {
		cluster uint32
		id      []uint32
	}{{0x0091, []uint32{0x0000, 0xFFFC, 0xFFFD}}, {0x009C, []uint32{0xFFFC, 0xFFFD}}} {
		for _, id := range c.id {
			if !rows[key{RoleElectricalSensor, c.cluster, id, ""}] || !rows[key{RoleDirectCurrent, c.cluster, id, ""}] {
				t.Fatalf("cluster %#x attribute %#x has no row", c.cluster, id)
			}
		}
	}
}
