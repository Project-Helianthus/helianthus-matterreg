package heatpump

import (
	"reflect"
	"strings"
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
	if DeviceTypeID != 0x0309 || DeviceTypeRevision != 1 {
		t.Fatal("device type identity")
	}
	if !reflect.DeepEqual(Kinds(), []string{"resource.heat_generator"}) {
		t.Fatalf("kinds %v", Kinds())
	}
}

func TestRequirementsTree(t *testing.T) {
	var nested, sensor []partrows.Requirement
	optional := map[string]string{}
	for _, r := range Requirements() {
		if r.Element != "device_type" {
			continue
		}
		if r.Conformance == "M" {
			nested = append(nested, r)
		} else {
			optional[r.Name] = r.Conformance
			if r.Mounted != (r.ID == 0x0302) {
				t.Fatalf("optional device type %#v", r)
			}
			if r.Mounted {
				sensor = r.Children
			}
		}
	}
	if !reflect.DeepEqual(optional, map[string]string{"Thermostat": "O", "Temperature Sensor": "O", "Water Heater": "O"}) {
		t.Fatalf("optional %v", optional)
	}
	if len(nested) != 3 || nested[0].ID != 0x0011 || nested[1].ID != 0x050D || nested[2].ID != 0x0510 {
		t.Fatalf("mandatory nested device types %#v", nested)
	}
	for _, n := range nested {
		if n.Min != 1 || !n.Mounted {
			t.Fatalf("nested %#v", n)
		}
	}
	if len(sensor) != 3 || sensor[0].ID != 0x0402 || sensor[0].Conformance != "M" || sensor[1].ID != 0x0003 || sensor[1].Conformance != "M" ||
		sensor[2].ID != 0x001D || sensor[2].Children[0].Name != "TAGLIST" || sensor[2].Children[0].Conformance != "M" || !sensor[2].Children[0].Mounted {
		t.Fatalf("temperature sensor requirements %#v", sensor)
	}
	ps := nested[0].Children
	if len(ps) != 2 || ps[0].ID != 0x002F || ps[0].Children[0].Name != "WIRED" || ps[0].Children[0].Conformance != "M" ||
		ps[1].ID != 0x001D || ps[1].Children[0].Name != "TAGLIST" || ps[1].Children[0].Conformance != "M" {
		t.Fatalf("power source requirements %#v", ps)
	}
	dem := nested[1].Children
	if len(dem) != 1 || dem[0].ID != 0x0098 || len(dem[0].Children) != 1 || dem[0].Children[0].Name != "PA" || dem[0].Children[0].Conformance != "M" {
		t.Fatalf("device energy management requirements %#v", dem)
	}
	es := nested[2].Children
	if len(es) != 3 || es[0].ID != 0x0090 || es[1].ID != 0x0091 || es[2].ID != 0x009C {
		t.Fatalf("electrical sensor requirements %#v", es)
	}
	epm := map[string]string{}
	for _, c := range es[0].Children {
		epm[c.Element+":"+c.Name] = c.Conformance
	}
	if !reflect.DeepEqual(epm, map[string]string{"feature:ALTC": "M", "attribute:Voltage": "M", "attribute:ActiveCurrent": "M"}) {
		t.Fatalf("electrical power measurement requirements %v", epm)
	}
}

func TestPartGeometryMatchesRequirements(t *testing.T) {
	parts := Parts()
	if len(parts) != 4 {
		t.Fatalf("parts %d", len(parts))
	}
	want := map[string]struct {
		device, revision uint32
		servers          []uint32
	}{
		RolePowerSource:      {0x0011, 1, []uint32{0x002F}},
		RoleDeviceEnergyMgmt: {0x050D, 3, []uint32{0x0098}},
		RoleElectricalSensor: {0x0510, 1, []uint32{0x0090, 0x0091, 0x009C}},
		RoleFlowTemperature:  {0x0302, 3, []uint32{0x0003, 0x0402}},
	}
	var roles []any
	for _, p := range parts {
		w, ok := want[p.Role]
		if !ok || p.DeviceTypeID != w.device || p.Revision != w.revision || p.Count < 1 || len(p.Children) != 0 {
			t.Fatalf("part %#v", p)
		}
		if p.Measured != (p.Role == RoleFlowTemperature) || p.Complete != (p.Role == RoleDeviceEnergyMgmt) || p.Optional {
			t.Fatalf("%s: measured %v, complete %v, optional %v", p.Role, p.Measured, p.Complete, p.Optional)
		}
		roles = append(roles, p.Role)
		var got []uint32
		for _, s := range p.Servers {
			got = append(got, s.ClusterID)
		}
		if !reflect.DeepEqual(got, w.servers) {
			t.Fatalf("%s servers %v", p.Role, got)
		}
	}
	if !reflect.DeepEqual(descriptorList("", 0x0003), roles) {
		t.Fatalf("PartsList %v, parts %v", descriptorList("", 0x0003), roles)
	}
	if len(Servers()) != 0 {
		t.Fatalf("root servers %v", rootServers())
	}
}

// widest is the accuracy entry of a value whose accuracy no fact states.
func widest(measurementType int, minimum int64) map[string]any {
	return map[string]any{
		"MeasurementType": measurementType, "Measured": false, "MinMeasuredValue": minimum, "MaxMeasuredValue": int64(1 << 62),
		"AccuracyRanges": []any{map[string]any{"RangeMin": minimum, "RangeMax": int64(1 << 62), "PercentMax": 10000}},
	}
}

func TestEveryRowHasItsSource(t *testing.T) {
	declared := map[key]any{
		{"", 0x001D, 0x0000, ""}:                   []any{map[string]any{"device_type": "0x0309", "revision": 1}},
		{"", 0x001D, 0x0001, ""}:                   []any{"0x001D"},
		{"", 0x001D, 0x0002, ""}:                   []any{},
		{"", 0x001D, 0x0003, ""}:                   []any{RolePowerSource, RoleDeviceEnergyMgmt, RoleElectricalSensor, RoleFlowTemperature},
		{"", 0x001D, 0xFFFC, ""}:                   0,
		{"", 0x001D, 0xFFFD, ""}:                   3,
		{RolePowerSource, 0x001D, 0x0000, ""}:      []any{map[string]any{"device_type": "0x0011", "revision": 1}},
		{RolePowerSource, 0x001D, 0x0001, ""}:      []any{"0x001D", "0x002F"},
		{RolePowerSource, 0x001D, 0x0002, ""}:      []any{},
		{RolePowerSource, 0x001D, 0x0003, ""}:      []any{},
		{RolePowerSource, 0x001D, 0xFFFC, ""}:      1,
		{RolePowerSource, 0x001D, 0xFFFD, ""}:      3,
		{RoleDeviceEnergyMgmt, 0x001D, 0x0000, ""}: []any{map[string]any{"device_type": "0x050D", "revision": 3}},
		{RoleDeviceEnergyMgmt, 0x001D, 0x0001, ""}: []any{"0x001D", "0x0098"},
		{RoleDeviceEnergyMgmt, 0x001D, 0x0002, ""}: []any{},
		{RoleDeviceEnergyMgmt, 0x001D, 0x0003, ""}: []any{},
		{RoleDeviceEnergyMgmt, 0x001D, 0xFFFC, ""}: 0,
		{RoleDeviceEnergyMgmt, 0x001D, 0xFFFD, ""}: 3,
		{RoleElectricalSensor, 0x001D, 0x0000, ""}: []any{map[string]any{"device_type": "0x0510", "revision": 1}},
		{RoleElectricalSensor, 0x001D, 0x0001, ""}: []any{"0x001D", "0x0090", "0x0091", "0x009C"},
		{RoleElectricalSensor, 0x001D, 0x0002, ""}: []any{},
		{RoleElectricalSensor, 0x001D, 0x0003, ""}: []any{},
		{RoleElectricalSensor, 0x001D, 0xFFFC, ""}: 0,
		{RoleElectricalSensor, 0x001D, 0xFFFD, ""}: 3,
		{RolePowerSource, 0x001D, 0x0004, ""}:      []any{map[string]any{"MfgCode": nil, "NamespaceId": 15, "Tag": 1}},
		{RolePowerSource, 0x002F, 0xFFFC, ""}:      1,
		{RolePowerSource, 0x002F, 0xFFFD, ""}:      3,
		{RolePowerSource, 0x002F, 0x0000, ""}:      0,
		{RolePowerSource, 0x002F, 0x0001, ""}:      0,
		{RolePowerSource, 0x002F, 0x0002, ""}:      "Mains",
		{RolePowerSource, 0x002F, 0x0005, ""}:      0,
		{RoleDeviceEnergyMgmt, 0x0098, 0xFFFC, ""}: 1,
		{RoleDeviceEnergyMgmt, 0x0098, 0xFFFD, ""}: 4,
		{RoleElectricalSensor, 0x0090, 0xFFFC, ""}: 2,
		{RoleElectricalSensor, 0x0090, 0xFFFD, ""}: 3,
		{RoleElectricalSensor, 0x0090, 0x0000, ""}: 2,
		{RoleElectricalSensor, 0x0090, 0x0001, ""}: 3,
		{RoleElectricalSensor, 0x0090, 0x0002, ""}: []any{widest(5, -1<<62), widest(1, -1<<62), widest(2, -1<<62)},
		{RoleElectricalSensor, 0x0090, 0x0004, ""}: nil,
		{RoleElectricalSensor, 0x0090, 0x0005, ""}: nil,
		{RoleElectricalSensor, 0x0091, 0xFFFC, ""}: 9,
		{RoleElectricalSensor, 0x0091, 0xFFFD, ""}: 2,
		{RoleElectricalSensor, 0x0091, 0x0000, ""}: widest(14, 0),
		{RoleElectricalSensor, 0x009C, 0xFFFC, ""}: 2,
		{RoleElectricalSensor, 0x009C, 0xFFFD, ""}: 1,
		{RoleFlowTemperature, 0x001D, 0x0000, ""}:  []any{map[string]any{"device_type": "0x0302", "revision": 3}},
		{RoleFlowTemperature, 0x001D, 0x0001, ""}:  []any{"0x0003", "0x001D", "0x0402"},
		{RoleFlowTemperature, 0x001D, 0x0002, ""}:  []any{},
		{RoleFlowTemperature, 0x001D, 0x0003, ""}:  []any{},
		{RoleFlowTemperature, 0x001D, 0x0004, ""}:  []any{map[string]any{"MfgCode": nil, "NamespaceId": 7, "Tag": 1, "Label": "Flow water temperature"}},
		{RoleFlowTemperature, 0x001D, 0xFFFC, ""}:  1,
		{RoleFlowTemperature, 0x001D, 0xFFFD, ""}:  3,
		{RoleFlowTemperature, 0x0003, 0x0000, ""}:  0,
		{RoleFlowTemperature, 0x0003, 0x0001, ""}:  0,
		{RoleFlowTemperature, 0x0003, 0xFFFC, ""}:  0,
		{RoleFlowTemperature, 0x0003, 0xFFFD, ""}:  6,
		{RoleFlowTemperature, 0x0402, 0x0001, ""}:  nil,
		{RoleFlowTemperature, 0x0402, 0x0002, ""}:  nil,
		{RoleFlowTemperature, 0x0402, 0xFFFC, ""}:  0,
		{RoleFlowTemperature, 0x0402, 0xFFFD, ""}:  6,
	}
	fed := map[key]string{
		{"", 0x001D, 0x0004, ""}:                                                      composition.OriginOrdinal,
		{RolePowerSource, 0x002F, 0x001F, ""}:                                         "endpoints",
		{RoleDeviceEnergyMgmt, 0x0098, 0x0000, ""}:                                    "energy.esa.type symbol_to_enum",
		{RoleDeviceEnergyMgmt, 0x0098, 0x0001, ""}:                                    "energy.esa.can_generate boolean",
		{RoleDeviceEnergyMgmt, 0x0098, 0x0002, ""}:                                    "energy.esa.state symbol_to_enum",
		{RoleDeviceEnergyMgmt, 0x0098, 0x0003, ""}:                                    "energy.esa.minimum_power watt_to_milliwatt",
		{RoleDeviceEnergyMgmt, 0x0098, 0x0004, ""}:                                    "energy.esa.maximum_power watt_to_milliwatt",
		{RoleDeviceEnergyMgmt, 0x0098, 0x0005, ""}:                                    "fields",
		{RoleDeviceEnergyMgmt, 0x0098, 0x0005, "PowerAdjustCapability[].MinPower"}:    "energy.esa.adjustment_minimum_power watt_to_milliwatt",
		{RoleDeviceEnergyMgmt, 0x0098, 0x0005, "PowerAdjustCapability[].MaxPower"}:    "energy.esa.adjustment_maximum_power watt_to_milliwatt",
		{RoleDeviceEnergyMgmt, 0x0098, 0x0005, "PowerAdjustCapability[].MinDuration"}: "energy.esa.adjustment_minimum_duration second",
		{RoleDeviceEnergyMgmt, 0x0098, 0x0005, "PowerAdjustCapability[].MaxDuration"}: "energy.esa.adjustment_maximum_duration second",
		{RoleDeviceEnergyMgmt, 0x0098, 0x0005, "Cause"}:                               "energy.esa.adjustment_cause symbol_to_enum",
		{RoleDeviceEnergyMgmt, 0x0098, 0x0007, ""}:                                    "energy.esa.opt_out symbol_to_enum",
		{RoleElectricalSensor, 0x0090, 0x0008, ""}:                                    "thermal.measurement.electrical_power watt_to_milliwatt",
		{RoleElectricalSensor, 0x0091, 0x0003, ""}:                                    "fields",
		{RoleElectricalSensor, 0x0091, 0x0003, "Energy"}:                              "thermal.energy.electrical_consumed joule_to_milliwatt_hour",
		{RoleElectricalSensor, 0x0091, 0x0003, "StartTimestamp"}:                      "thermal.energy.electrical_consumed local_midnight",
		{RoleElectricalSensor, 0x0091, 0x0003, "EndTimestamp"}:                        "thermal.energy.electrical_consumed observation_time",
		{RoleFlowTemperature, 0x0402, 0x0000, ""}:                                     "thermal.measurement.heat_generator_flow_temperature kelvin_to_centicelsius",
	}
	checkRows(t, declared, fed)
}

func TestTheCommandsAreTheOperationsOfTheTarget(t *testing.T) {
	checkCommands(t, map[element]string{
		{RoleDeviceEnergyMgmt, 0x0098, 0x0000}: "energy.operation.adjust_power energy.esa.requested_power power_adjustment",
		{RoleDeviceEnergyMgmt, 0x0098, 0x0001}: "energy.operation.adjust_power energy.esa.requested_power power_adjustment_end",
	})
}

// The catalog names no subject of a heat generator's energy facts, so each of
// them is read from the heat generator alone, and so is its flow temperature.
// Mutation caught: an energy or a flow row that takes the fact of any subject.
func TestEveryEnergyFactAndTheFlowAreTheGeneratorsOwn(t *testing.T) {
	for _, r := range allRows() {
		if r.Origin == composition.OriginSemreg && r.Own != (strings.HasPrefix(r.Element, "energy.") || r.PartKey == RoleFlowTemperature) {
			t.Fatalf("%s has Own %v", r.ReportName(), r.Own)
		}
	}
}

// The row takes the target's conversion bounds and its key: the pack, its version,
// the element and the dimension of the generator. Mutations caught: a change of any
// of them, a clamped or an exact-only conversion, and a missing value that refuses
// the endpoint.
func TestTheFlowTemperatureRow(t *testing.T) {
	var flow []composition.AttributeRow
	for _, r := range allRows() {
		if r.PartKey == RoleFlowTemperature && r.Origin == composition.OriginSemreg {
			flow = append(flow, r)
		}
	}
	if len(flow) != 1 {
		t.Fatalf("rows %#v", flow)
	}
	r := flow[0]
	if r.PackID != "helianthus.pack.thermal" || r.PackVersion != "1.0.0" || r.Dimension != "thermal.dimension.heat_generator" ||
		r.Element != "thermal.measurement.heat_generator_flow_temperature" || len(r.Via) != 0 || r.Fallback != "" || r.Declared != nil {
		t.Fatalf("source %#v", r)
	}
	if !reflect.DeepEqual(r.Round, &composition.Range{Minimum: -27315, Maximum: 32767}) || !r.Nullable || r.Absent != composition.AbsentNull || r.MatterType != "temperature" {
		t.Fatalf("representation %#v", r)
	}
	for _, c := range Commands() {
		if c.PartKey == RoleFlowTemperature {
			t.Fatalf("the read-only sensor has the command %#v", c)
		}
	}
}
