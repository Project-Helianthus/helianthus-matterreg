// Package waterheater is the Water Heater profile of Matter 1.6.1 for the
// domestic hot water resource kind. The root serves Water Heater Management,
// Water Heater Mode and Thermostat with the feature HEAT and has no nested device
// type.
package waterheater

import (
	"github.com/Project-Helianthus/helianthus-matterreg/command"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/thermostat"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/waterheatermanagement"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/waterheatermode"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// Device type identity.
const (
	DeviceTypeID       uint32 = 0x050F
	DeviceTypeRevision uint32 = 1
)

// Kinds returns the resource kinds this profile composes.
func Kinds() []string {
	return []string{"resource.domestic_hot_water"}
}

// Requirements returns the requirements tree of the device type. Mounted marks
// what the profile mounts; SDKSupplied marks what the SDK assembler supplies.
// Every nested device type is optional or described elsewhere in the data
// model, so none is mounted.
func Requirements() []partrows.Requirement {
	return []partrows.Requirement{
		{Element: "server_cluster", ID: 0x001D, Name: "Descriptor", SDKSupplied: true, Mounted: true},
		{Element: "server_cluster", ID: 0x0003, Name: "Identify", Conformance: "O"},
		{Element: "server_cluster", ID: 0x0094, Name: "Water Heater Management", Conformance: "M", Mounted: true},
		{Element: "server_cluster", ID: 0x009E, Name: "Water Heater Mode", Conformance: "M", Mounted: true},
		{Element: "server_cluster", ID: 0x0201, Name: "Thermostat", Conformance: "M", Mounted: true, Children: []partrows.Requirement{
			{Element: "feature", Name: "HEAT", Conformance: "M", Mounted: true},
		}},
		{Element: "device_type", ID: 0x0011, Name: "Power Source", Conformance: "O"},
		{Element: "device_type", ID: 0x0302, Name: "Temperature Sensor", Conformance: "O"},
		{Element: "device_type", ID: 0x050D, Name: "Device Energy Management", Conformance: "O", Children: []partrows.Requirement{
			{Element: "server_cluster", ID: 0x0098, Name: "Device Energy Management", Children: []partrows.Requirement{
				{Element: "feature", Name: "PFR", Conformance: "M"},
			}},
		}},
		{Element: "device_type", ID: 0x0510, Name: "Electrical Sensor", Conformance: "desc", Note: "conformance is described elsewhere in the data model; not mounted"},
	}
}

func management() partrows.Cluster {
	return partrows.Cluster{Table: waterheatermanagement.Table()}
}

func mode() partrows.Cluster {
	return partrows.Cluster{Table: waterheatermode.Table()}
}

func thermostatCluster() partrows.Cluster {
	return partrows.Cluster{Table: thermostat.Table(), Features: []string{"HEAT"}}
}

const (
	pack    = "helianthus.pack.thermal"
	version = "1.0.0"
	subject = "thermal.dimension.dhw"

	temperatureSetpoint = "thermal.setpoint.dhw_temperature_setpoint"
	circuitMode         = "thermal.mode.dhw"
	supportedModes      = "thermal.mode.dhw_supported"
	boostState          = "thermal.dhw.boost_state"
)

func fact(attribute uint32, element, encoder string) composition.AttributeRow {
	return composition.AttributeRow{
		AttributeID: attribute, Origin: composition.OriginSemreg, PackID: pack, PackVersion: version,
		Element: element, Dimension: subject, Encoder: encoder,
	}
}

// temperature is an attribute in steps of 0.01 degree Celsius.
func temperature(attribute uint32, element string) composition.AttributeRow {
	row := fact(attribute, element, "kelvin_to_centicelsius")
	row.Round = &composition.Range{Minimum: -27315, Maximum: 32767}
	return row
}

// limit is a limit of the setpoint, from the one setpoint record of the circuit
// whose value is the present setpoint.
func limit(attribute uint32, element string, upper bool, declared int) composition.AttributeRow {
	row := temperature(attribute, element)
	row.Limit = &composition.Limit{Of: 0x0012, Upper: upper}
	row.Record = &composition.Record{Dimension: "thermal.dimension.dhw_setpoint", Element: "thermal.dhw.setpoint_temperature_value", Equals: 0x0012}
	row.Declared = declared
	return row
}

func managementRows() []composition.AttributeRow {
	heatSources := func(attribute uint32, element string) composition.AttributeRow {
		row := fact(attribute, element, "symbols_to_bits")
		row.Symbols = partrows.Codes(element, map[string]uint64{
			"immersion_element_1": 1, "immersion_element_2": 2, "heat_pump": 4, "boiler": 8, "other": 16,
		})
		return row
	}
	boost := fact(0x0005, boostState, "symbol_to_enum")
	boost.Symbols = partrows.Codes(boostState, map[string]uint64{"inactive": 0, "active": 1})
	// A circuit without these facts has the heat source Other, no demand and no
	// boost.
	return management().State("",
		partrows.OrDeclared(heatSources(0x0000, "thermal.dhw.heater_types"), 16),
		partrows.OrDeclared(heatSources(0x0001, "thermal.dhw.heat_demand"), 0),
		partrows.OrDeclared(boost, 0))
}

// modes are the entries of SupportedModes in the order of their mode numbers.
var modes = []struct {
	number  uint64
	label   string
	tags    []any
	symbols []string
}{
	{0, "Off", []any{0x4000}, []string{"off"}},
	{1, "Auto", []any{0x0000, 0x4002}, []string{"auto"}},
	{2, "Eco", []any{0x0004}, []string{"eco"}},
	{3, "Manual", []any{0x4001}, []string{"manual", "on"}},
	{5, "Timed", []any{0x4002}, []string{"timed"}},
	{6, "Vacation", []any{0x0005}, []string{"vacation"}},
}

func modeRows() []composition.AttributeRow {
	supported, current := fact(0x0000, supportedModes, "symbols_to_entries"), fact(0x0001, circuitMode, "symbol_to_enum")
	supported.Minimum, current.Choices = 2, supportedModes
	current.Symbols = map[string]uint64{}
	for _, m := range modes {
		tags := make([]any, len(m.tags))
		for i, tag := range m.tags {
			tags[i] = map[string]any{"Value": tag}
		}
		entry := composition.Entry{Value: map[string]any{"Label": m.label, "Mode": int(m.number), "ModeTags": tags}}
		for _, symbol := range m.symbols {
			entry.Symbols = append(entry.Symbols, supportedModes+"."+symbol)
			current.Symbols[circuitMode+"."+symbol] = m.number
		}
		supported.Entries = append(supported.Entries, entry)
	}
	return mode().State("", supported, current)
}

func thermostatRows() []composition.AttributeRow {
	local := temperature(0x0000, "thermal.measurement.dhw_temperature")
	local.Absent = composition.AbsentNull
	system := fact(0x001C, circuitMode, "symbol_to_enum")
	system.Symbols = partrows.Codes(circuitMode, map[string]uint64{"off": 0, "auto": 4, "eco": 4, "manual": 4, "on": 4, "timed": 4, "vacation": 4})
	return thermostatCluster().State("",
		local,
		limit(0x0003, "thermal.dhw.setpoint_temperature_minimum", false, -5000),
		limit(0x0004, "thermal.dhw.setpoint_temperature_maximum", true, 15000),
		temperature(0x0012, temperatureSetpoint),
		partrows.Declared(0x001B, 2), system,
	)
}

// Commands returns the writes and the commands that have a SemReg operation.
func Commands() []composition.CommandRow {
	operation := func(cluster, element uint32, name, argument, inverse string) composition.CommandRow {
		return composition.CommandRow{
			ClusterID: cluster, ElementID: element, Operation: "thermal.operation." + name, Capability: "thermal.capability." + name,
			Argument: argument, InverseEncoder: inverse,
		}
	}
	boost := operation(0x0094, 0x0000, "set_dhw_boost", boostState, command.InverseBoost)
	boost.Symbol = "active"
	cancel := operation(0x0094, 0x0001, "set_dhw_boost", boostState, command.InverseFixedSymbol)
	cancel.Symbol = "inactive"
	change := operation(0x009E, 0x0000, "set_dhw_mode", circuitMode, command.InverseSymbol)
	change.Choices, change.Symbols = supportedModes, map[uint64][]string{}
	for _, m := range modes {
		change.Symbols[m.number] = m.symbols
	}
	system := operation(0x0201, 0x001C, "set_dhw_mode", circuitMode, command.InverseSymbol)
	system.Choices, system.Symbols = supportedModes, map[uint64][]string{0: {"off"}, 4: {"auto"}}
	return []composition.CommandRow{
		boost, cancel, change,
		operation(0x0201, 0x0012, "set_dhw_temperature", temperatureSetpoint, command.InverseSetpoint),
		operation(0x0201, 0x0000, "set_dhw_temperature", temperatureSetpoint, command.InverseSetpointStep), // SetpointRaiseLower
		system,
	}
}

// Parts returns the required parts; no nested device type is required.
func Parts() []composition.PartSpec {
	return []composition.PartSpec{}
}

// Servers returns the server clusters mounted on the root endpoint besides
// Descriptor.
func Servers() []composition.ServerRow {
	return partrows.Servers(management().Table, mode().Table, thermostatCluster().Table)
}

// Rows returns the rows of the root endpoint: the Descriptor values the profile
// fixes and the rows of the three servers.
func Rows() []composition.AttributeRow {
	rows := partrows.Descriptor("", DeviceTypeID, DeviceTypeRevision, []uint32{0x001D, 0x0094, 0x009E, 0x0201}, false, nil)
	rows = append(rows, partrows.Ordinal(""))
	rows = append(rows, managementRows()...)
	rows = append(rows, modeRows()...)
	return append(rows, thermostatRows()...)
}

// MissingRows returns the report names of the mandatory rows with no source.
func MissingRows() []string {
	return partrows.Missing(Rows(), Parts())
}

// Folds returns the components that fold into the endpoint. The target names none
// for this kind.
func Folds() []composition.Fold {
	return []composition.Fold{}
}
