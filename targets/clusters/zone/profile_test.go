package zone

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
	if DeviceTypeID != 0x0301 || DeviceTypeRevision != 7 {
		t.Fatal("device type identity")
	}
	if !reflect.DeepEqual(Kinds(), []string{"resource.zone"}) {
		t.Fatalf("kinds %v", Kinds())
	}
}

func TestRequirementsTreeAndNoParts(t *testing.T) {
	want := map[string]string{
		"server_cluster:Descriptor": "", "server_cluster:Identify": "M", "server_cluster:Groups": "Active",
		"server_cluster:Energy Preference": "O", "server_cluster:Thermostat": "M", "client_cluster:Fan Control": "O",
		"server_cluster:Thermostat User Interface Configuration": "O", "client_cluster:Temperature Measurement": "O",
		"client_cluster:Relative Humidity Measurement": "O", "client_cluster:Occupancy Sensing": "O",
		"client_cluster:Ambient Context Sensing": "P, [Rev >= v6]",
	}
	if !reflect.DeepEqual(rootTree(t), want) {
		t.Fatalf("tree %v", rootTree(t))
	}
	for _, r := range Requirements() {
		if r.Element == "device_type" {
			t.Fatalf("the device type nests no device type: %#v", r)
		}
		if r.Mounted != (r.Conformance == "M" || r.Name == "Descriptor" || r.Name == "Groups") {
			t.Fatalf("mounted flag of %#v", r)
		}
	}
	if len(Parts()) != 0 {
		t.Fatalf("parts %#v", Parts())
	}
	if !reflect.DeepEqual(rootServers(), []uint32{0x0003, 0x0004, 0x0201}) {
		t.Fatalf("root servers %v", rootServers())
	}
	if !reflect.DeepEqual(descriptorList("", 0x0001), []any{"0x001D", "0x0003", "0x0004", "0x0201"}) || !reflect.DeepEqual(descriptorList("", 0x0003), []any{}) {
		t.Fatal("descriptor lists")
	}
}

func TestEveryRowHasItsSource(t *testing.T) {
	declared := map[key]any{
		{"", 0x001D, 0x0000, ""}: []any{map[string]any{"device_type": "0x0301", "revision": 7}},
		{"", 0x001D, 0x0001, ""}: []any{"0x001D", "0x0003", "0x0004", "0x0201"},
		{"", 0x001D, 0x0002, ""}: []any{},
		{"", 0x001D, 0x0003, ""}: []any{},
		{"", 0x001D, 0xFFFC, ""}: 0,
		{"", 0x001D, 0xFFFD, ""}: 3,
		{"", 0x0003, 0xFFFC, ""}: 0,
		{"", 0x0003, 0xFFFD, ""}: 6,
		{"", 0x0003, 0x0000, ""}: 0,
		{"", 0x0003, 0x0001, ""}: 0,
		{"", 0x0004, 0xFFFC, ""}: 1,
		{"", 0x0004, 0xFFFD, ""}: 4,
		{"", 0x0004, 0x0000, ""}: 128,
		{"", 0x0201, 0xFFFD, ""}: 11,
		{"", 0x0201, 0x001B, ""}: nil,
	}
	fed := map[key]string{
		{"", 0x001D, 0x0004, ""}:        composition.OriginOrdinal,
		{"", 0x0201, 0x0000, ""}:        "thermal.measurement.air_temperature kelvin_to_centicelsius",
		{"", 0x0201, 0x0003, ""}:        "thermal.limit.absolute_minimum_heating_setpoint kelvin_to_centicelsius",
		{"", 0x0201, 0x0004, ""}:        "thermal.limit.absolute_maximum_heating_setpoint kelvin_to_centicelsius",
		{"", 0x0201, 0x0012, ""}:        "thermal.setpoint.occupied_heating kelvin_to_centicelsius",
		{"", 0x0201, 0x0015, ""}:        "thermal.limit.minimum_heating_setpoint kelvin_to_centicelsius",
		{"", 0x0201, 0x0016, ""}:        "thermal.limit.maximum_heating_setpoint kelvin_to_centicelsius",
		{"", 0x0201, 0x001C, ""}:        composition.OriginSides,
		{"", 0x0201, 0x001C, "Heating"}: "thermal.mode.zone symbol_to_enum",
		{"", 0x0201, 0x001C, "Cooling"}: "thermal.mode.zone_cooling symbol_to_enum",
		{"", 0x0201, 0xFFFC, ""}:        composition.OriginFeatures,
		{"", 0x0201, 0x0005, ""}:        "thermal.limit.absolute_minimum_cooling_setpoint kelvin_to_centicelsius",
		{"", 0x0201, 0x0006, ""}:        "thermal.limit.absolute_maximum_cooling_setpoint kelvin_to_centicelsius",
		{"", 0x0201, 0x0011, ""}:        "thermal.setpoint.occupied_cooling kelvin_to_centicelsius",
		{"", 0x0201, 0x0017, ""}:        "thermal.limit.minimum_cooling_setpoint kelvin_to_centicelsius",
		{"", 0x0201, 0x0018, ""}:        "thermal.limit.maximum_cooling_setpoint kelvin_to_centicelsius",
		{"", 0x0201, 0x0019, ""}:        "thermal.limit.minimum_setpoint_deadband kelvin_to_decikelvin",
	}
	checkRows(t, declared, fed)
}

func TestTheCommandsAreTheOperationsOfTheTarget(t *testing.T) {
	checkCommands(t, map[element]string{
		{"", 0x0201, 0x0012}: "thermal.operation.set_occupied_heating thermal.setpoint.occupied_heating setpoint_within_limits",
		{"", 0x0201, 0x0000}: "thermal.operation.set_occupied_heating thermal.setpoint.occupied_heating setpoint_step_within_limits",
		{"", 0x0201, 0x0015}: "thermal.operation.set_minimum_heating_setpoint thermal.limit.minimum_heating_setpoint minimum_setpoint_limit",
		{"", 0x0201, 0x0016}: "thermal.operation.set_maximum_heating_setpoint thermal.limit.maximum_heating_setpoint maximum_setpoint_limit",
		{"", 0x0201, 0x001C}: "thermal.operation.set_zone_mode thermal.mode.zone system_mode",
		{"", 0x0201, 0x0011}: "thermal.operation.set_occupied_cooling thermal.setpoint.occupied_cooling cooling_setpoint_within_limits",
		{"", 0x0201, 0x0017}: "thermal.operation.set_minimum_cooling_setpoint thermal.limit.minimum_cooling_setpoint minimum_cooling_setpoint_limit",
		{"", 0x0201, 0x0018}: "thermal.operation.set_maximum_cooling_setpoint thermal.limit.maximum_cooling_setpoint maximum_cooling_setpoint_limit",
	})
}

// The rows that reach both sides name the operation of the other one.
func TestTheOtherSideOfACommand(t *testing.T) {
	got := map[uint32]string{}
	for _, c := range Commands() {
		if other := c.Other; other != nil {
			got[c.ElementID] = strings.Join([]string{other.Operation, other.Capability, other.Argument, other.InverseEncoder}, " ")
			if other.ClusterID != c.ClusterID || other.ElementID != c.ElementID || other.PartKey != c.PartKey || other.Other != nil {
				t.Errorf("the other side of 0x%04X sits elsewhere: %+v", c.ElementID, other)
			}
		}
	}
	cooling := "thermal.operation.set_occupied_cooling thermal.capability.set_occupied_cooling thermal.setpoint.occupied_cooling "
	want := map[uint32]string{
		0x0000: cooling + "setpoint_step_within_limits",
		0x0011: "thermal.operation.set_occupied_heating thermal.capability.set_occupied_heating thermal.setpoint.occupied_heating setpoint_within_limits",
		0x0012: cooling + "cooling_setpoint_within_limits",
		0x001C: "thermal.operation.set_zone_cooling_mode thermal.capability.set_zone_cooling_mode thermal.mode.zone_cooling system_mode",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("other sides %v, want %v", got, want)
	}
	for _, c := range Commands() {
		if c.ElementID != 0x001C {
			continue
		}
		symbols := []map[uint64][]string{c.Symbols, c.Other.Symbols}
		if want := []map[uint64][]string{
			{0: {"off"}, 1: {"auto"}, 3: {"off"}, 4: {"auto"}},
			{0: {"off"}, 1: {"auto"}, 3: {"auto"}, 4: {"off"}},
		}; !reflect.DeepEqual(symbols, want) {
			t.Fatalf("symbols %v", symbols)
		}
		if want := map[uint64]uint32{1: 0x20, 3: 2, 4: 1}; !reflect.DeepEqual(c.Needs, want) {
			t.Fatalf("needed features %v", c.Needs)
		}
	}
}

// Every row of a side is served with the feature of that side alone, and the
// features, the control sequence and the system mode follow both pairs.
func TestTheRowsOfTheSides(t *testing.T) {
	features := map[uint32]uint32{
		0x0003: 1, 0x0004: 1, 0x0012: 1, 0x0015: 1, 0x0016: 1,
		0x0005: 2, 0x0006: 2, 0x0011: 2, 0x0017: 2, 0x0018: 2, 0x0019: 0x20,
	}
	declared := map[uint32]any{0x0003: -5000, 0x0004: 15000, 0x0005: -5000, 0x0006: 15000, 0x0019: 0}
	limits := map[uint32]composition.Limit{
		0x0003: {Of: 0x0012}, 0x0004: {Of: 0x0012, Upper: true}, 0x0015: {Of: 0x0012}, 0x0016: {Of: 0x0012, Upper: true},
		0x0005: {Of: 0x0011}, 0x0006: {Of: 0x0011, Upper: true}, 0x0017: {Of: 0x0011}, 0x0018: {Of: 0x0011, Upper: true},
	}
	for _, r := range thermostatRows() {
		if r.Field != "" || r.ClusterID != 0x0201 {
			continue
		}
		if r.WithFeature != features[r.AttributeID] {
			t.Errorf("%s is served with 0x%X", r.ReportName(), r.WithFeature)
		}
		if r.Origin == composition.OriginSemreg && !reflect.DeepEqual(r.Declared, declared[r.AttributeID]) {
			t.Errorf("%s declares %v", r.ReportName(), r.Declared)
		}
		limit, isLimit := limits[r.AttributeID]
		if isLimit != (r.Limit != nil) || (isLimit && *r.Limit != limit) {
			t.Errorf("%s limits %+v", r.ReportName(), r.Limit)
		}
		switch r.AttributeID {
		case 0x001B:
			if want := map[uint32]any{1: 2, 2: 0, 35: 4}; !reflect.DeepEqual(r.ByFeatures, want) {
				t.Errorf("control sequences %v", r.ByFeatures)
			}
		case 0x001C:
			if r.Both != 1 {
				t.Errorf("both sides are %d", r.Both)
			}
		case 0xFFFC:
			heating := []string{"thermal.setpoint.occupied_heating", "thermal.setpoint.temperature_setpoint"}
			want := []composition.FeatureRule{
				{Mask: 1, Elements: heating, And: [][]string{{"thermal.mode.zone"}}},
				{Mask: 2, Elements: []string{"thermal.setpoint.occupied_cooling"}, And: [][]string{{"thermal.mode.zone_cooling"}}},
				{Mask: 32, Elements: heating, And: [][]string{{"thermal.mode.zone"}, {"thermal.setpoint.occupied_cooling"}, {"thermal.mode.zone_cooling"}}},
			}
			if !reflect.DeepEqual(r.Features, want) || r.Require != 3 {
				t.Errorf("features %+v, required 0x%X", r.Features, r.Require)
			}
		}
	}
	codes := map[string]map[string]uint64{}
	for _, r := range thermostatRows() {
		if r.AttributeID == 0x001C && r.Field != "" {
			codes[r.Field] = r.Symbols
			if want := map[string]uint32{"Heating": 1, "Cooling": 2}[r.Field]; r.WithFeature != want {
				t.Errorf("the %s side is served with 0x%X", r.Field, r.WithFeature)
			}
		}
	}
	want := map[string]map[string]uint64{
		"Heating": {"thermal.mode.zone.off": 0, "thermal.mode.zone.auto": 4, "thermal.mode.zone.comfort": 4, "thermal.mode.zone.eco": 4, "thermal.mode.zone.on": 4},
		"Cooling": {"thermal.mode.zone_cooling.off": 0, "thermal.mode.zone_cooling.auto": 3, "thermal.mode.zone_cooling.eco": 3, "thermal.mode.zone_cooling.on": 3},
	}
	if !reflect.DeepEqual(codes, want) {
		t.Errorf("mode codes %v", codes)
	}
}
