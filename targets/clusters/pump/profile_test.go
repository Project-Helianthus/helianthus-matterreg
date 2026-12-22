package pump

import (
	"reflect"
	"strings"
	"testing"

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

// checkRows compares every row of the profile, without the Descriptor, with its
// source: the declared value, or the element and encoder it is fed by. No row
// is missing.
func checkRows(t *testing.T, declared map[key]any, fed map[key]string) {
	t.Helper()
	got := map[key]bool{}
	for _, r := range allRows() {
		k := key{r.PartKey, r.ClusterID, r.AttributeID, r.Field}
		if got[k] {
			t.Fatalf("duplicate row %v", k)
		}
		got[k] = true
		value, isDeclared := declared[k]
		source, isFed := fed[k]
		switch r.Origin {
		case composition.OriginDeclared:
			if !isDeclared || !reflect.DeepEqual(r.Declared, value) {
				t.Fatalf("%s declares %#v, want %#v", r.ReportName(), r.Declared, value)
			}
		case composition.OriginSemreg:
			if !isFed || r.Element+" "+r.Encoder != source {
				t.Fatalf("%s is fed by %s %s, want %s", r.ReportName(), r.Element, r.Encoder, source)
			}
		default:
			if !isFed || r.Origin != source {
				t.Fatalf("%s has the source %q, want %q", r.ReportName(), r.Origin, source)
			}
		}
	}
	if len(got) != len(declared)+len(fed) {
		t.Fatalf("%d rows, want %d", len(got), len(declared)+len(fed))
	}
	if missing := MissingRows(); len(missing) != 0 {
		t.Fatalf("missing %v", missing)
	}
}

type element struct {
	part        string
	cluster, id uint32
}

// checkCommands compares the operation, its capability, its argument and its
// inverse encoder of every command row.
func checkCommands(t *testing.T, want map[element]string) {
	t.Helper()
	got := map[element]string{}
	for _, c := range Commands() {
		k := element{c.PartKey, c.ClusterID, c.ElementID}
		row := c.Operation + " " + c.Argument + " " + c.InverseEncoder
		if c.Symbol != "" {
			row += " " + c.Symbol
		}
		if c.Capability != strings.Replace(c.Operation, ".operation.", ".capability.", 1) {
			t.Fatalf("%v needs the capability %s", k, c.Capability)
		}
		if _, dup := got[k]; dup {
			t.Fatalf("duplicate command %v", k)
		}
		got[k] = row
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("commands %v, want %v", got, want)
	}
}

func TestNoFoldIsNamed(t *testing.T) {
	if len(Folds()) != 0 {
		t.Fatalf("the target names no fold for this kind: %#v", Folds())
	}
}

func TestEveryRowSitsAtItsPart(t *testing.T) {
	for _, r := range Rows() {
		if r.PartKey != "" {
			t.Fatalf("root row %s sits at %q", r.ReportName(), r.PartKey)
		}
	}
	for _, p := range Parts() {
		for _, r := range p.Attributes {
			if r.PartKey != p.Role {
				t.Fatalf("%s row %s sits at %q", p.Role, r.ReportName(), r.PartKey)
			}
		}
	}
}

func rootServers() []uint32 {
	var out []uint32
	for _, s := range Servers() {
		out = append(out, s.ClusterID)
	}
	return out
}

func descriptorList(part string, attribute uint32) any {
	for _, r := range Rows() {
		if r.PartKey == part && r.ClusterID == 0x001D && r.AttributeID == attribute {
			return r.Declared
		}
	}
	return nil
}

func rootTree(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, r := range Requirements() {
		out[r.Element+":"+r.Name] = r.Conformance
	}
	return out
}

func TestIdentityAndKinds(t *testing.T) {
	if DeviceTypeID != 0x0303 || DeviceTypeRevision != 4 {
		t.Fatal("device type identity")
	}
	if !reflect.DeepEqual(Kinds(), []string{"resource.pump"}) {
		t.Fatalf("kinds %v", Kinds())
	}
}

func TestRequirementsTreeAndNoParts(t *testing.T) {
	tree := rootTree(t)
	mandatory := map[string]bool{}
	for k, c := range tree {
		if c == "M" {
			mandatory[k] = true
		}
	}
	wantMandatory := map[string]bool{"server_cluster:Identify": true, "server_cluster:On/Off": true, "server_cluster:Pump Configuration and Control": true}
	if !reflect.DeepEqual(mandatory, wantMandatory) {
		t.Fatalf("mandatory %v", mandatory)
	}
	if len(Requirements()) != 14 {
		t.Fatalf("%d requirements", len(Requirements()))
	}
	for _, r := range Requirements() {
		if r.Element == "device_type" {
			t.Fatalf("the device type nests no device type: %#v", r)
		}
		if r.Mounted != (r.Conformance == "M" || r.Name == "Descriptor") {
			t.Fatalf("mounted flag of %#v", r)
		}
	}
	if len(Parts()) != 0 {
		t.Fatalf("parts %#v", Parts())
	}
	if !reflect.DeepEqual(rootServers(), []uint32{0x0003, 0x0006, 0x0200}) {
		t.Fatalf("root servers %v", rootServers())
	}
}

func TestEveryRowHasItsSource(t *testing.T) {
	declared := map[key]any{
		{"", 0x001D, 0x0000, ""}: []any{map[string]any{"device_type": "0x0303", "revision": 4}},
		{"", 0x001D, 0x0001, ""}: []any{"0x001D", "0x0003", "0x0006", "0x0200"},
		{"", 0x001D, 0x0002, ""}: []any{},
		{"", 0x001D, 0x0003, ""}: []any{},
		{"", 0x001D, 0xFFFC, ""}: 0,
		{"", 0x001D, 0xFFFD, ""}: 3,
		{"", 0x0003, 0xFFFC, ""}: 0,
		{"", 0x0003, 0xFFFD, ""}: 6,
		{"", 0x0003, 0x0000, ""}: 0,
		{"", 0x0003, 0x0001, ""}: 0,
		{"", 0x0006, 0xFFFC, ""}: 0,
		{"", 0x0006, 0xFFFD, ""}: 6,
		{"", 0x0200, 0xFFFD, ""}: 5,
	}
	fed := map[key]string{
		{"", 0x001D, 0x0004, ""}: composition.OriginOrdinal,
		{"", 0x0006, 0x0000, ""}: "thermal.status.pump_running symbol_to_boolean",
		{"", 0x0200, 0x0000, ""}: "thermal.nameplate.pump_maximum_pressure pascal_to_tenth_kilopascal",
		{"", 0x0200, 0x0001, ""}: "thermal.nameplate.pump_maximum_speed reciprocal_second_to_revolutions_per_minute",
		{"", 0x0200, 0x0002, ""}: "thermal.nameplate.pump_maximum_flow cubic_metre_per_second_to_tenth_cubic_metre_per_hour",
		{"", 0x0200, 0x0003, ""}: "thermal.nameplate.pump_minimum_constant_pressure pascal_to_tenth_kilopascal",
		{"", 0x0200, 0x0004, ""}: "thermal.nameplate.pump_maximum_constant_pressure pascal_to_tenth_kilopascal",
		{"", 0x0200, 0x0005, ""}: "thermal.nameplate.pump_minimum_compensated_pressure pascal_to_tenth_kilopascal",
		{"", 0x0200, 0x0006, ""}: "thermal.nameplate.pump_maximum_compensated_pressure pascal_to_tenth_kilopascal",
		{"", 0x0200, 0x0007, ""}: "thermal.nameplate.pump_minimum_constant_speed reciprocal_second_to_revolutions_per_minute",
		{"", 0x0200, 0x0008, ""}: "thermal.nameplate.pump_maximum_constant_speed reciprocal_second_to_revolutions_per_minute",
		{"", 0x0200, 0x0009, ""}: "thermal.nameplate.pump_minimum_constant_flow cubic_metre_per_second_to_tenth_cubic_metre_per_hour",
		{"", 0x0200, 0x000A, ""}: "thermal.nameplate.pump_maximum_constant_flow cubic_metre_per_second_to_tenth_cubic_metre_per_hour",
		{"", 0x0200, 0x000B, ""}: "thermal.nameplate.pump_minimum_constant_temperature kelvin_to_centicelsius",
		{"", 0x0200, 0x000C, ""}: "thermal.nameplate.pump_maximum_constant_temperature kelvin_to_centicelsius",
		{"", 0x0200, 0x0011, ""}: "thermal.mode.pump_effective_operation symbol_to_enum",
		{"", 0x0200, 0x0012, ""}: "thermal.mode.pump_effective_control symbol_to_enum",
		{"", 0x0200, 0x0013, ""}: "thermal.measurement.pump_capacity ratio_to_two_hundredths_of_a_percent",
		{"", 0x0200, 0x0020, ""}: "thermal.mode.pump_operation symbol_to_enum",
		{"", 0x0200, 0xFFFC, ""}: "features",
	}
	checkRows(t, declared, fed)
}

func TestTheCommandsAreTheOperationsOfTheTarget(t *testing.T) {
	checkCommands(t, map[element]string{
		{"", 0x0006, 0x0000}: "thermal.operation.set_pump_running thermal.status.pump_running fixed_symbol off",
		{"", 0x0006, 0x0001}: "thermal.operation.set_pump_running thermal.status.pump_running fixed_symbol on",
		{"", 0x0006, 0x0002}: "thermal.operation.set_pump_running thermal.status.pump_running other_symbol",
		{"", 0x0200, 0x0020}: "thermal.operation.set_pump_operation_mode thermal.mode.pump_operation code_to_symbol",
	})
}
