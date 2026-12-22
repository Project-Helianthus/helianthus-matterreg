// Package zone is the Thermostat profile of Matter 1.6.1 for the zone
// resource kind. The root serves Identify, Groups and Thermostat and has no
// nested device type. The profile is the heating part of the target: the
// Thermostat has the feature HEAT, and a zone without a heating setpoint has no
// endpoint.
package zone

import (
	"github.com/Project-Helianthus/helianthus-matterreg/command"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/groups"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/identify"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/thermostat"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// Device type identity.
const (
	DeviceTypeID       uint32 = 0x0301
	DeviceTypeRevision uint32 = 7
)

// Kinds returns the resource kinds this profile composes.
func Kinds() []string {
	return []string{"resource.zone"}
}

// Requirements returns the requirements tree of the device type. Mounted marks
// what the profile mounts; SDKSupplied marks what the SDK assembler supplies.
func Requirements() []partrows.Requirement {
	return []partrows.Requirement{
		{Element: "server_cluster", ID: 0x001D, Name: "Descriptor", SDKSupplied: true, Mounted: true},
		{Element: "server_cluster", ID: 0x0003, Name: "Identify", Conformance: "M", Mounted: true},
		{Element: "server_cluster", ID: 0x0004, Name: "Groups", Conformance: "Active", Mounted: true},
		{Element: "server_cluster", ID: 0x009B, Name: "Energy Preference", Conformance: "O"},
		{Element: "server_cluster", ID: 0x0201, Name: "Thermostat", Conformance: "M", Mounted: true},
		{Element: "client_cluster", ID: 0x0202, Name: "Fan Control", Conformance: "O"},
		{Element: "server_cluster", ID: 0x0204, Name: "Thermostat User Interface Configuration", Conformance: "O"},
		{Element: "client_cluster", ID: 0x0402, Name: "Temperature Measurement", Conformance: "O"},
		{Element: "client_cluster", ID: 0x0405, Name: "Relative Humidity Measurement", Conformance: "O"},
		{Element: "client_cluster", ID: 0x0406, Name: "Occupancy Sensing", Conformance: "O"},
		{Element: "client_cluster", ID: 0x0431, Name: "Ambient Context Sensing", Conformance: "P, [Rev >= v6]"},
	}
}

func identifyCluster() partrows.Cluster {
	return partrows.Cluster{Table: identify.Table()}
}

func groupsCluster() partrows.Cluster {
	return partrows.Cluster{Table: groups.Table(), Features: []string{"GN"}}
}

func thermostatCluster() partrows.Cluster {
	return partrows.Cluster{Table: thermostat.Table(), Features: []string{"HEAT"}}
}

const (
	pack    = "helianthus.pack.thermal"
	version = "1.0.0"
	subject = "thermal.dimension.zone"

	airTemperature      = "thermal.measurement.air_temperature"
	occupiedHeating     = "thermal.setpoint.occupied_heating"
	temperatureSetpoint = "thermal.setpoint.temperature_setpoint"
	minimumHeating      = "thermal.limit.minimum_heating_setpoint"
	maximumHeating      = "thermal.limit.maximum_heating_setpoint"
	zoneMode            = "thermal.mode.zone"
)

// temperature is an attribute in steps of 0.01 degree Celsius.
func temperature(attribute uint32, element string) composition.AttributeRow {
	return composition.AttributeRow{
		AttributeID: attribute, Origin: composition.OriginSemreg, PackID: pack, PackVersion: version,
		Element: element, Dimension: subject, Encoder: "kelvin_to_centicelsius",
		Round: &composition.Range{Minimum: -27315, Maximum: 32767},
	}
}

// limit is a limit of the heating setpoint.
func limit(attribute uint32, element string, upper bool) composition.AttributeRow {
	row := temperature(attribute, element)
	row.Limit = &composition.Limit{Of: 0x0012, Upper: upper}
	return row
}

func thermostatRows() []composition.AttributeRow {
	local := temperature(0x0000, airTemperature)
	local.Absent = composition.AbsentNull
	lowest, highest := limit(0x0003, "thermal.limit.absolute_minimum_heating_setpoint", false), limit(0x0004, "thermal.limit.absolute_maximum_heating_setpoint", true)
	lowest.Declared, highest.Declared = -5000, 15000
	setpoint := temperature(0x0012, occupiedHeating)
	setpoint.Fallback = temperatureSetpoint
	mode := composition.AttributeRow{
		AttributeID: 0x001C, Origin: composition.OriginSemreg, PackID: pack, PackVersion: version,
		Element: zoneMode, Dimension: subject, Encoder: "symbol_to_enum",
		Symbols: partrows.Codes(zoneMode, map[string]uint64{"off": 0, "auto": 4, "comfort": 4, "eco": 4, "on": 4}),
	}
	return thermostatCluster().State("",
		local, lowest, highest, setpoint,
		limit(0x0015, minimumHeating, false), limit(0x0016, maximumHeating, true),
		partrows.Declared(0x001B, 2), mode,
	)
}

// Commands returns the writes and the command that have a SemReg operation.
func Commands() []composition.CommandRow {
	operation := func(element uint32, name, argument, inverse string) composition.CommandRow {
		return composition.CommandRow{
			ClusterID: 0x0201, ElementID: element, Operation: "thermal.operation." + name, Capability: "thermal.capability." + name,
			Argument: argument, InverseEncoder: inverse,
		}
	}
	heating := func(element uint32, inverse string) composition.CommandRow {
		row := operation(element, "set_occupied_heating", occupiedHeating, inverse)
		row.Fallback = &composition.OperationRef{
			Operation: "thermal.operation.set_temperature", Capability: "thermal.capability.set_temperature", Argument: temperatureSetpoint,
		}
		return row
	}
	mode := operation(0x001C, "set_zone_mode", zoneMode, command.InverseSymbol)
	mode.Symbols = map[uint64][]string{0: {"off"}, 4: {"auto"}}
	return []composition.CommandRow{
		heating(0x0012, command.InverseSetpoint),
		heating(0x0000, command.InverseSetpointStep), // SetpointRaiseLower
		operation(0x0015, "set_minimum_heating_setpoint", minimumHeating, command.InverseMinimumLimit),
		operation(0x0016, "set_maximum_heating_setpoint", maximumHeating, command.InverseMaximumLimit),
		mode,
	}
}

// Parts returns the required parts; the device type requires none.
func Parts() []composition.PartSpec {
	return []composition.PartSpec{}
}

// Servers returns the server clusters mounted on the root endpoint besides
// Descriptor.
func Servers() []composition.ServerRow {
	return partrows.Servers(identifyCluster().Table, groupsCluster().Table, thermostatCluster().Table)
}

// Rows returns the rows of the root endpoint: the Descriptor values the profile
// fixes and the rows of the Identify, Groups and Thermostat servers.
func Rows() []composition.AttributeRow {
	rows := partrows.Descriptor("", DeviceTypeID, DeviceTypeRevision, []uint32{0x001D, 0x0003, 0x0004, 0x0201}, false, nil)
	rows = append(rows, partrows.Ordinal(""))
	rows = append(rows, identifyCluster().State("", partrows.Declared(0x0000, 0), partrows.Declared(0x0001, 0))...)
	rows = append(rows, groupsCluster().State("", partrows.Declared(0x0000, 128))...)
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
