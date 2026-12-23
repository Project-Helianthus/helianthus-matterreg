// Package zone is the Thermostat profile of Matter 1.6.1 for the zone
// resource kind. The root serves Identify, Groups and Thermostat and has no
// nested device type. The features of the Thermostat follow what the zone
// publishes: HEAT with a heating setpoint and the zone mode, COOL with a cooling
// setpoint and the cooling mode, AUTO with both. A zone with neither pair has no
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

// thermostatCluster names the attributes of a side as mandatory; a row of a side
// is served only with the feature of that side.
func thermostatCluster() partrows.Cluster {
	return partrows.Cluster{Table: thermostat.Table(), Attributes: []string{"OccupiedCoolingSetpoint", "OccupiedHeatingSetpoint", "MinSetpointDeadBand"}}
}

// FeatureMap bits of the Thermostat.
const (
	featureHeating uint32 = 1 << 0
	featureCooling uint32 = 1 << 1
	featureAuto    uint32 = 1 << 5
)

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
	occupiedCooling     = "thermal.setpoint.occupied_cooling"
	minimumCooling      = "thermal.limit.minimum_cooling_setpoint"
	maximumCooling      = "thermal.limit.maximum_cooling_setpoint"
	zoneCoolingMode     = "thermal.mode.zone_cooling"
	minimumDeadBand     = "thermal.limit.minimum_setpoint_deadband"
)

// temperature is an attribute in steps of 0.01 degree Celsius.
func temperature(attribute uint32, element string) composition.AttributeRow {
	return composition.AttributeRow{
		AttributeID: attribute, Origin: composition.OriginSemreg, PackID: pack, PackVersion: version,
		Element: element, Dimension: subject, Encoder: "kelvin_to_centicelsius",
		Round: &composition.Range{Minimum: -27315, Maximum: 32767},
	}
}

// limit is a limit of the setpoint attribute of.
func limit(attribute uint32, element string, of uint32, upper bool) composition.AttributeRow {
	row := temperature(attribute, element)
	row.Limit = &composition.Limit{Of: of, Upper: upper}
	return row
}

// absolute is an absolute limit, with the value the target declares for a zone
// that publishes none.
func absolute(attribute uint32, element string, of uint32, upper bool, declared int) composition.AttributeRow {
	row := limit(attribute, element, of, upper)
	row.Declared = declared
	return row
}

// onlyWith serves the rows of one side with its feature alone.
func onlyWith(feature uint32, rows ...composition.AttributeRow) []composition.AttributeRow {
	for i := range rows {
		rows[i].WithFeature = feature
	}
	return rows
}

// featureMap states the features from what the zone publishes.
func featureMap() composition.AttributeRow {
	heating := []string{occupiedHeating, temperatureSetpoint}
	return composition.AttributeRow{
		AttributeID: 0xFFFC, Origin: composition.OriginFeatures, Require: featureHeating | featureCooling,
		Features: []composition.FeatureRule{
			{Mask: featureHeating, Elements: heating, And: [][]string{{zoneMode}}},
			{Mask: featureCooling, Elements: []string{occupiedCooling}, And: [][]string{{zoneCoolingMode}}},
			{Mask: featureAuto, Elements: heating, And: [][]string{{zoneMode}, {occupiedCooling}, {zoneCoolingMode}}},
		},
	}
}

// controlSequence is HeatingOnly, CoolingOnly or CoolingAndHeating by the
// features.
func controlSequence() composition.AttributeRow {
	row := partrows.Declared(0x001B, nil)
	row.ByFeatures = map[uint32]any{featureHeating: 2, featureCooling: 0, featureHeating | featureCooling | featureAuto: 4}
	return row
}

// systemMode is built from the mode of each side: off is Off, and every other
// mode is Heat or Cool. With neither side off it is Auto.
func systemMode() []composition.AttributeRow {
	side := func(field, element string, feature uint32, codes map[string]uint64) composition.AttributeRow {
		return composition.AttributeRow{
			AttributeID: 0x001C, Field: field, Origin: composition.OriginSemreg, PackID: pack, PackVersion: version,
			Element: element, Dimension: subject, Encoder: "symbol_to_enum", WithFeature: feature,
			Symbols: partrows.Codes(element, codes),
		}
	}
	return []composition.AttributeRow{
		{AttributeID: 0x001C, Origin: composition.OriginSides, Both: 1},
		side("Heating", zoneMode, featureHeating, map[string]uint64{"off": 0, "auto": 4, "comfort": 4, "eco": 4, "on": 4}),
		side("Cooling", zoneCoolingMode, featureCooling, map[string]uint64{"off": 0, "auto": 3, "eco": 3, "on": 3}),
	}
}

// deadBand is MinSetpointDeadBand, in steps of 0.1 kelvin.
func deadBand() composition.AttributeRow {
	return composition.AttributeRow{
		AttributeID: 0x0019, Origin: composition.OriginSemreg, PackID: pack, PackVersion: version,
		Element: minimumDeadBand, Dimension: subject, Encoder: "kelvin_to_decikelvin",
		Round: &composition.Range{Minimum: 0, Maximum: 127}, Declared: 0, WithFeature: featureAuto,
	}
}

func thermostatRows() []composition.AttributeRow {
	local := temperature(0x0000, airTemperature)
	local.Absent = composition.AbsentNull
	setpoint := temperature(0x0012, occupiedHeating)
	setpoint.Fallback = temperatureSetpoint
	rows := []composition.AttributeRow{local, featureMap(), controlSequence(), deadBand()}
	rows = append(rows, onlyWith(featureHeating,
		absolute(0x0003, "thermal.limit.absolute_minimum_heating_setpoint", 0x0012, false, -5000),
		absolute(0x0004, "thermal.limit.absolute_maximum_heating_setpoint", 0x0012, true, 15000),
		setpoint,
		limit(0x0015, minimumHeating, 0x0012, false), limit(0x0016, maximumHeating, 0x0012, true),
	)...)
	rows = append(rows, onlyWith(featureCooling,
		absolute(0x0005, "thermal.limit.absolute_minimum_cooling_setpoint", 0x0011, false, -5000),
		absolute(0x0006, "thermal.limit.absolute_maximum_cooling_setpoint", 0x0011, true, 15000),
		temperature(0x0011, occupiedCooling),
		limit(0x0017, minimumCooling, 0x0011, false), limit(0x0018, maximumCooling, 0x0011, true),
	)...)
	return thermostatCluster().State("", append(rows, systemMode()...)...)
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
	cooling := func(element uint32, inverse string) composition.CommandRow {
		return operation(element, "set_occupied_cooling", occupiedCooling, inverse)
	}
	both := func(row, other composition.CommandRow) composition.CommandRow {
		row.Other = &other
		return row
	}
	mode := operation(0x001C, "set_zone_mode", zoneMode, command.InverseSystemMode)
	mode.Symbols = map[uint64][]string{0: {"off"}, 1: {"auto"}, 3: {"off"}, 4: {"auto"}}
	mode.Needs = map[uint64]uint32{1: featureAuto, 3: featureCooling, 4: featureHeating}
	coolingMode := operation(0x001C, "set_zone_cooling_mode", zoneCoolingMode, command.InverseSystemMode)
	coolingMode.Symbols = map[uint64][]string{0: {"off"}, 1: {"auto"}, 3: {"auto"}, 4: {"off"}}
	return []composition.CommandRow{
		both(heating(0x0012, command.InverseSetpoint), cooling(0x0012, command.InverseCoolingSetpoint)),
		both(cooling(0x0011, command.InverseCoolingSetpoint), heating(0x0011, command.InverseSetpoint)),
		both(heating(0x0000, command.InverseSetpointStep), cooling(0x0000, command.InverseSetpointStep)), // SetpointRaiseLower
		operation(0x0015, "set_minimum_heating_setpoint", minimumHeating, command.InverseMinimumLimit),
		operation(0x0016, "set_maximum_heating_setpoint", maximumHeating, command.InverseMaximumLimit),
		operation(0x0017, "set_minimum_cooling_setpoint", minimumCooling, command.InverseMinimumCoolingLimit),
		operation(0x0018, "set_maximum_cooling_setpoint", maximumCooling, command.InverseMaximumCoolingLimit),
		both(mode, coolingMode),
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
