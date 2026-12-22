package waterheater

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
	if DeviceTypeID != 0x050F || DeviceTypeRevision != 1 {
		t.Fatal("device type identity")
	}
	if !reflect.DeepEqual(Kinds(), []string{"resource.domestic_hot_water"}) {
		t.Fatalf("kinds %v", Kinds())
	}
}

func TestRequirementsTreeAndNoParts(t *testing.T) {
	want := map[string]string{
		"server_cluster:Descriptor": "", "server_cluster:Identify": "O", "server_cluster:Water Heater Management": "M",
		"server_cluster:Water Heater Mode": "M", "server_cluster:Thermostat": "M", "device_type:Power Source": "O",
		"device_type:Temperature Sensor": "O", "device_type:Device Energy Management": "O", "device_type:Electrical Sensor": "desc",
	}
	if !reflect.DeepEqual(rootTree(t), want) {
		t.Fatalf("tree %v", rootTree(t))
	}
	for _, r := range Requirements() {
		if r.Element == "device_type" && (r.Mounted || r.Conformance == "M") {
			t.Fatalf("no nested device type is mandatory: %#v", r)
		}
		if r.Name == "Thermostat" && (len(r.Children) != 1 || r.Children[0].Name != "HEAT" || r.Children[0].Conformance != "M") {
			t.Fatalf("thermostat requirement %#v", r)
		}
	}
	if len(Parts()) != 0 {
		t.Fatalf("parts %#v", Parts())
	}
	if !reflect.DeepEqual(rootServers(), []uint32{0x0094, 0x009E, 0x0201}) {
		t.Fatalf("root servers %v", rootServers())
	}
}

func TestEveryRowHasItsSource(t *testing.T) {
	declared := map[key]any{
		{"", 0x001D, 0x0000, ""}: []any{map[string]any{"device_type": "0x050F", "revision": 1}},
		{"", 0x001D, 0x0001, ""}: []any{"0x001D", "0x0094", "0x009E", "0x0201"},
		{"", 0x001D, 0x0002, ""}: []any{},
		{"", 0x001D, 0x0003, ""}: []any{},
		{"", 0x001D, 0xFFFC, ""}: 0,
		{"", 0x001D, 0xFFFD, ""}: 3,
		{"", 0x0094, 0xFFFC, ""}: 0,
		{"", 0x0094, 0xFFFD, ""}: 2,
		{"", 0x009E, 0xFFFC, ""}: 0,
		{"", 0x009E, 0xFFFD, ""}: 1,
		{"", 0x0201, 0xFFFC, ""}: 1,
		{"", 0x0201, 0xFFFD, ""}: 11,
		{"", 0x0201, 0x001B, ""}: 2,
	}
	fed := map[key]string{
		{"", 0x001D, 0x0004, ""}: composition.OriginOrdinal,
		{"", 0x0094, 0x0000, ""}: "thermal.dhw.heater_types symbols_to_bits",
		{"", 0x0094, 0x0001, ""}: "thermal.dhw.heat_demand symbols_to_bits",
		{"", 0x0094, 0x0005, ""}: "thermal.dhw.boost_state symbol_to_enum",
		{"", 0x009E, 0x0000, ""}: "thermal.mode.dhw_supported symbols_to_entries",
		{"", 0x009E, 0x0001, ""}: "thermal.mode.dhw symbol_to_enum",
		{"", 0x0201, 0x0000, ""}: "thermal.measurement.dhw_temperature kelvin_to_centicelsius",
		{"", 0x0201, 0x0003, ""}: "thermal.dhw.setpoint_temperature_minimum kelvin_to_centicelsius",
		{"", 0x0201, 0x0004, ""}: "thermal.dhw.setpoint_temperature_maximum kelvin_to_centicelsius",
		{"", 0x0201, 0x0012, ""}: "thermal.setpoint.dhw_temperature_setpoint kelvin_to_centicelsius",
		{"", 0x0201, 0x001C, ""}: "thermal.mode.dhw symbol_to_enum",
	}
	checkRows(t, declared, fed)
}

func TestTheCommandsAreTheOperationsOfTheTarget(t *testing.T) {
	checkCommands(t, map[element]string{
		{"", 0x0094, 0x0000}: "thermal.operation.set_dhw_boost thermal.dhw.boost_state boost_info active",
		{"", 0x0094, 0x0001}: "thermal.operation.set_dhw_boost thermal.dhw.boost_state fixed_symbol inactive",
		{"", 0x009E, 0x0000}: "thermal.operation.set_dhw_mode thermal.mode.dhw code_to_symbol",
		{"", 0x0201, 0x0012}: "thermal.operation.set_dhw_temperature thermal.setpoint.dhw_temperature_setpoint setpoint_within_limits",
		{"", 0x0201, 0x0000}: "thermal.operation.set_dhw_temperature thermal.setpoint.dhw_temperature_setpoint setpoint_step_within_limits",
		{"", 0x0201, 0x001C}: "thermal.operation.set_dhw_mode thermal.mode.dhw code_to_symbol",
	})
}
