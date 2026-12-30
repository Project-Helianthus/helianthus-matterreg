// Package heatpump is the Heat Pump profile of Matter 1.6.1 for the heat
// generator resource kind. The device type requires a Power Source part, a
// Device Energy Management part and an Electrical Sensor part, all scoped under
// the one resource root; the root itself serves no cluster besides Descriptor.
// The model gives no boiler device type; a heat generator that is a boiler is
// told apart by its facts alone, since the Device Energy Management part needs the
// facts of an energy subject.
//
// The optional Temperature Sensor part reads the measured temperature of the water
// that leaves the generator. That measurement alone also gives the generator its
// endpoint, with this one part.
package heatpump

import (
	"math"

	"github.com/Project-Helianthus/helianthus-matterreg/command"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/deviceenergymanagement"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/electricalenergymeasurement"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/electricalpowermeasurement"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/identify"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/powersource"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/powertopology"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/temperaturemeasurement"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// Device type identities.
const (
	DeviceTypeID                 uint32 = 0x0309
	DeviceTypeRevision           uint32 = 1
	PowerSourceDeviceTypeID      uint32 = 0x0011
	PowerSourceRevision          uint32 = 1
	DeviceEnergyMgmtDeviceTypeID uint32 = 0x050D
	DeviceEnergyMgmtRevision     uint32 = 3
	ElectricalSensorDeviceTypeID uint32 = 0x0510
	ElectricalSensorRevision     uint32 = 1
	TemperatureSensorTypeID      uint32 = 0x0302
	TemperatureSensorRevision    uint32 = 3
)

// Part roles, one per required device-type instance and one for the measured
// flow water temperature.
const (
	RolePowerSource      = "power_source"
	RoleDeviceEnergyMgmt = "device_energy_management"
	RoleElectricalSensor = "electrical_sensor"
	RoleFlowTemperature  = "flow_water_temperature"
)

// Kinds returns the resource kinds this profile composes.
func Kinds() []string {
	return []string{"resource.heat_generator"}
}

// Requirements returns the requirements tree of the device type. Mounted marks
// what the profile mounts; SDKSupplied marks what the SDK assembler supplies.
func Requirements() []partrows.Requirement {
	return []partrows.Requirement{
		{Element: "server_cluster", ID: 0x001D, Name: "Descriptor", SDKSupplied: true, Mounted: true},
		{Element: "server_cluster", ID: 0x0003, Name: "Identify", Conformance: "O"},
		{Element: "client_cluster", ID: 0x0201, Name: "Thermostat", Conformance: "O"},
		{Element: "device_type", ID: PowerSourceDeviceTypeID, Name: "Power Source", Conformance: "M", Min: 1, Mounted: true, Children: []partrows.Requirement{
			{Element: "server_cluster", ID: 0x002F, Name: "Power Source", Mounted: true, Children: []partrows.Requirement{
				{Element: "feature", Name: "WIRED", Conformance: "M", Mounted: true},
			}},
			{Element: "server_cluster", ID: 0x001D, Name: "Descriptor", SDKSupplied: true, Mounted: true, Children: []partrows.Requirement{
				{Element: "feature", Name: "TAGLIST", Conformance: "M", Mounted: true},
			}},
		}},
		{Element: "device_type", ID: 0x0301, Name: "Thermostat", Conformance: "O", Children: []partrows.Requirement{
			{Element: "server_cluster", ID: 0x0041, Name: "User Label", Conformance: "M"},
			{Element: "server_cluster", ID: 0x001D, Name: "Descriptor", Children: []partrows.Requirement{
				{Element: "feature", Name: "TAGLIST", Conformance: "M"},
			}},
		}},
		{Element: "device_type", ID: TemperatureSensorTypeID, Name: "Temperature Sensor", Conformance: "O", Mounted: true, Children: []partrows.Requirement{
			{Element: "server_cluster", ID: 0x0402, Name: "Temperature Measurement", Conformance: "M", Mounted: true, Note: "required by the Temperature Sensor device type itself"},
			{Element: "server_cluster", ID: 0x0003, Name: "Identify", Conformance: "M", Mounted: true, Note: "required by the Temperature Sensor device type itself"},
			{Element: "server_cluster", ID: 0x001D, Name: "Descriptor", SDKSupplied: true, Mounted: true, Children: []partrows.Requirement{
				{Element: "feature", Name: "TAGLIST", Conformance: "M", Mounted: true},
			}},
		}},
		{Element: "device_type", ID: DeviceEnergyMgmtDeviceTypeID, Name: "Device Energy Management", Conformance: "M", Min: 1, Mounted: true, Children: []partrows.Requirement{
			{Element: "server_cluster", ID: 0x0098, Name: "Device Energy Management", Mounted: true, Children: []partrows.Requirement{
				{Element: "feature", Name: "PA", Conformance: "M", Mounted: true},
			}},
		}},
		{Element: "device_type", ID: 0x050F, Name: "Water Heater", Conformance: "O"},
		{Element: "device_type", ID: ElectricalSensorDeviceTypeID, Name: "Electrical Sensor", Conformance: "M", Min: 1, Mounted: true, Children: []partrows.Requirement{
			{Element: "server_cluster", ID: 0x0090, Name: "Electrical Power Measurement", Conformance: "M", Mounted: true, Children: []partrows.Requirement{
				{Element: "feature", Name: "ALTC", Conformance: "M", Mounted: true},
				{Element: "attribute", ID: 0x0004, Name: "Voltage", Conformance: "M", Mounted: true},
				{Element: "attribute", ID: 0x0005, Name: "ActiveCurrent", Conformance: "M", Mounted: true},
			}},
			{Element: "server_cluster", ID: 0x0091, Name: "Electrical Energy Measurement", Conformance: "M", Mounted: true},
			{Element: "server_cluster", ID: 0x009C, Name: "Power Topology", Conformance: "M", Mounted: true, Note: "required by the Electrical Sensor device type itself"},
		}},
	}
}

func powerSource() partrows.Cluster {
	return partrows.Cluster{Table: powersource.Table(), Features: []string{"WIRED"}}
}

func deviceEnergy() partrows.Cluster {
	return partrows.Cluster{Table: deviceenergymanagement.Table(), Features: []string{"PA"}, Attributes: []string{"OptOutState"}}
}

func electricalPower() partrows.Cluster {
	return partrows.Cluster{Table: electricalpowermeasurement.Table(), Features: []string{"ALTC"}, Attributes: []string{"Voltage", "ActiveCurrent"}}
}

func electricalEnergy() partrows.Cluster {
	return partrows.Cluster{Table: electricalenergymeasurement.Table(), Features: []string{"IMPE", "PERE"}}
}

func powerTopology() partrows.Cluster {
	return partrows.Cluster{Table: powertopology.Table(), Features: []string{"TREE"}}
}

func identifyCluster() partrows.Cluster {
	return partrows.Cluster{Table: identify.Table()}
}

func temperatureMeasurement() partrows.Cluster {
	return partrows.Cluster{Table: temperaturemeasurement.Table()}
}

const (
	thermalPack = "helianthus.pack.thermal"
	energyPack  = "helianthus.pack.energy_management"
	version     = "1.0.0"

	consumedEnergy = "thermal.energy.electrical_consumed"
	measuredFlow   = "thermal.measurement.heat_generator_flow_temperature"
	adjustment     = "energy.esa.adjustment_"

	attrPeriodicEnergy  uint32 = 0x0003
	attrPowerAdjustment uint32 = 0x0005

	measurementLimit int64 = 1 << 62
)

// generatorFact is a fact of the heat generator.
func generatorFact(attribute uint32, element, encoder string) composition.AttributeRow {
	return composition.AttributeRow{
		AttributeID: attribute, Origin: composition.OriginSemreg, PackID: thermalPack, PackVersion: version,
		Element: element, Dimension: "thermal.dimension.heat_generator", Encoder: encoder,
	}
}

// energyFact is a fact whose energy subject is the heat generator itself. The
// catalog names no relation from a heat generator to another energy subject.
func energyFact(attribute uint32, element, encoder string) composition.AttributeRow {
	return composition.AttributeRow{
		AttributeID: attribute, Origin: composition.OriginSemreg, PackID: energyPack, PackVersion: version,
		Element: element, Dimension: "energy.dimension.subject", Encoder: encoder, Own: true,
	}
}

// unstated is the declared accuracy of a value whose accuracy no fact states: the
// widest range the data model admits, with an error of up to 100 percent.
func unstated(measurementType int, minimum int64) map[string]any {
	return map[string]any{
		"MeasurementType": measurementType, "Measured": false, "MinMeasuredValue": minimum, "MaxMeasuredValue": measurementLimit,
		"AccuracyRanges": []any{map[string]any{"RangeMin": minimum, "RangeMax": measurementLimit, "PercentMax": 10000}},
	}
}

func electricalPowerRows() []composition.AttributeRow {
	power := generatorFact(0x0008, "thermal.measurement.electrical_power", "watt_to_milliwatt")
	power.Round, power.Absent = &composition.Range{Minimum: -measurementLimit, Maximum: measurementLimit}, composition.AbsentNull
	return electricalPower().State(RoleElectricalSensor,
		partrows.Declared(0x0000, 2), partrows.Declared(0x0001, 3),
		partrows.Declared(0x0002, []any{
			unstated(5, -measurementLimit), unstated(1, -measurementLimit), unstated(2, -measurementLimit),
		}),
		partrows.Declared(0x0004, nil), partrows.Declared(0x0005, nil), power,
	)
}

func electricalEnergyRows() []composition.AttributeRow {
	member := func(field, encoder string) composition.AttributeRow {
		row := generatorFact(attrPeriodicEnergy, consumedEnergy, encoder)
		row.Field = field
		row.Qualifiers = []composition.Qualifier{
			{Dimension: "thermal.dimension.period", Value: "day"}, {Dimension: "thermal.dimension.period_offset", Value: "0"},
		}
		return row
	}
	energy := member("Energy", "joule_to_milliwatt_hour")
	energy.Round = &composition.Range{Minimum: 0, Maximum: measurementLimit}
	start, end := member("StartTimestamp", "local_midnight"), member("EndTimestamp", "observation_time")
	start.Zone, end.Zone = "equipment.time.timezone", "equipment.time.timezone"
	return electricalEnergy().State(RoleElectricalSensor,
		partrows.Declared(0x0000, unstated(14, 0)),
		composition.AttributeRow{AttributeID: attrPeriodicEnergy, Origin: composition.OriginFields, Absent: composition.AbsentNull},
		energy, start, end,
	)
}

func powerSourceRows() []composition.AttributeRow {
	return powerSource().State(RolePowerSource,
		partrows.Declared(0x0000, 0), partrows.Declared(0x0001, 0), partrows.Declared(0x0002, "Mains"), partrows.Declared(0x0005, 0),
		composition.AttributeRow{AttributeID: 0x001F, Origin: composition.OriginEndpoints, Detail: "the endpoint of the heat pump and all its parts"},
	)
}

func deviceEnergyRows() []composition.AttributeRow {
	symbol := func(attribute uint32, element string, codes map[string]uint64) composition.AttributeRow {
		row := energyFact(attribute, element, "symbol_to_enum")
		row.Symbols = partrows.Codes(element, codes)
		return row
	}
	power := func(attribute uint32, element string) composition.AttributeRow {
		row := energyFact(attribute, element, "watt_to_milliwatt")
		row.Round = &composition.Range{Minimum: math.MinInt64, Maximum: math.MaxInt64}
		return row
	}
	entry := func(member string, row composition.AttributeRow) composition.AttributeRow {
		row.Field, row.Each, row.Maximum = "PowerAdjustCapability[]."+member, "energy.dimension.adjustment_range", 8
		return row
	}
	duration := func(element string) composition.AttributeRow {
		row := energyFact(attrPowerAdjustment, element, "second")
		row.Round = &composition.Range{Minimum: 0, Maximum: math.MaxUint32}
		return row
	}
	cause := symbol(attrPowerAdjustment, adjustment+"cause", map[string]uint64{"no_adjustment": 0, "local_optimization": 1, "grid_optimization": 2})
	cause.Field = "Cause"
	return deviceEnergy().State(RoleDeviceEnergyMgmt,
		symbol(0x0000, "energy.esa.type", map[string]uint64{
			"evse": 0, "space_heating": 1, "water_heating": 2, "space_cooling": 3, "space_heating_cooling": 4, "battery_storage": 5,
			"solar_pv": 6, "fridge_freezer": 7, "washing_machine": 8, "dishwasher": 9, "cooking": 10, "home_water_pump": 11,
			"irrigation_water_pump": 12, "pool_pump": 13, "other": 255,
		}),
		energyFact(0x0001, "energy.esa.can_generate", "boolean"),
		// Paused has a value of its own only with the feature Pausable.
		symbol(0x0002, "energy.esa.state", map[string]uint64{"offline": 0, "online": 1, "paused": 1, "fault": 2, "power_adjust_active": 3}),
		deviceenergymanagement.Imported(power(0x0003, "energy.esa.minimum_power")),
		deviceenergymanagement.Imported(power(0x0004, "energy.esa.maximum_power")),
		composition.AttributeRow{AttributeID: attrPowerAdjustment, Origin: composition.OriginFields, Absent: composition.AbsentNull},
		entry("MinPower", power(attrPowerAdjustment, adjustment+"minimum_power")), entry("MaxPower", power(attrPowerAdjustment, adjustment+"maximum_power")),
		entry("MinDuration", duration(adjustment+"minimum_duration")), entry("MaxDuration", duration(adjustment+"maximum_duration")),
		cause,
		symbol(0x0007, "energy.esa.opt_out", map[string]uint64{"no_opt_out": 0, "local_opt_out": 1, "grid_opt_out": 2, "opt_out": 3}),
	)
}

// flowTemperatureRows feeds MeasuredValue from the generator's own measured flow
// temperature. No fact states the range or the tolerance of the sensor: the range
// is null and the optional Tolerance is not served.
func flowTemperatureRows() []composition.AttributeRow {
	generator := partrows.Subject{Pack: thermalPack, Version: version, Dimension: "thermal.dimension.heat_generator"}
	return append(
		identifyCluster().State(RoleFlowTemperature, partrows.Declared(0x0000, 0), partrows.Declared(0x0001, 0)),
		temperatureMeasurement().State(RoleFlowTemperature,
			partrows.OrNull(generator.Rounded(0x0000, measuredFlow, "kelvin_to_centicelsius", -27315, math.MaxInt16)),
			partrows.Declared(0x0001, nil), partrows.Declared(0x0002, nil),
		)...,
	)
}

// Commands returns the commands that have a SemReg operation.
func Commands() []composition.CommandRow {
	adjust := composition.CommandRow{
		PartKey: RoleDeviceEnergyMgmt, ClusterID: 0x0098, ElementID: 0x0000, Operation: "energy.operation.adjust_power",
		Capability: "energy.capability.adjust_power", Argument: "energy.esa.requested_power", InverseEncoder: command.InversePower,
	}
	cancel := adjust
	cancel.ElementID, cancel.InverseEncoder = 0x0001, command.InversePowerEnd
	return []composition.CommandRow{adjust, cancel}
}

// Parts returns the parts in their declared geometry, each with its nested
// clusters, rows and servers.
func Parts() []composition.PartSpec {
	sourceRows := partrows.Descriptor(RolePowerSource, PowerSourceDeviceTypeID, PowerSourceRevision, []uint32{0x001D, 0x002F}, true, nil)
	sourceRows = partrows.Tagged(sourceRows, map[string]any{"MfgCode": nil, "NamespaceId": 15, "Tag": 1})
	sourceRows = append(sourceRows, powerSourceRows()...)
	energyRows := partrows.Descriptor(RoleDeviceEnergyMgmt, DeviceEnergyMgmtDeviceTypeID, DeviceEnergyMgmtRevision, []uint32{0x001D, 0x0098}, false, nil)
	energyRows = append(energyRows, deviceEnergyRows()...)
	sensorRows := partrows.Descriptor(RoleElectricalSensor, ElectricalSensorDeviceTypeID, ElectricalSensorRevision,
		[]uint32{0x001D, 0x0090, 0x0091, 0x009C}, false, nil)
	sensorRows = append(sensorRows, electricalPowerRows()...)
	sensorRows = append(sensorRows, electricalEnergyRows()...)
	sensorRows = append(sensorRows, powerTopology().Rows(RoleElectricalSensor)...)
	flowRows := partrows.Descriptor(RoleFlowTemperature, TemperatureSensorTypeID, TemperatureSensorRevision, []uint32{0x0003, 0x001D, 0x0402}, true, nil)
	flowRows = partrows.Tagged(flowRows, map[string]any{"MfgCode": nil, "NamespaceId": 7, "Tag": 1, "Label": "Flow water temperature"})
	flowRows = append(flowRows, flowTemperatureRows()...)
	return []composition.PartSpec{
		{Role: RolePowerSource, DeviceTypeID: PowerSourceDeviceTypeID, Revision: PowerSourceRevision, Count: 1,
			Attributes: sourceRows, Servers: partrows.Servers(powerSource().Table)},
		// The energy part is there only while the generator publishes all its values.
		{Role: RoleDeviceEnergyMgmt, DeviceTypeID: DeviceEnergyMgmtDeviceTypeID, Revision: DeviceEnergyMgmtRevision, Count: 1,
			Complete: true, Attributes: energyRows, Servers: partrows.Servers(deviceEnergy().Table)},
		{Role: RoleElectricalSensor, DeviceTypeID: ElectricalSensorDeviceTypeID, Revision: ElectricalSensorRevision, Count: 1,
			Attributes: sensorRows, Servers: partrows.Servers(electricalPower().Table, electricalEnergy().Table, powerTopology().Table)},
		// The first usable measurement brings this part; it alone brings no other.
		{Role: RoleFlowTemperature, DeviceTypeID: TemperatureSensorTypeID, Revision: TemperatureSensorRevision, Count: 1,
			Measured: true, Attributes: flowRows, Servers: partrows.Servers(identifyCluster().Table, temperatureMeasurement().Table)},
	}
}

// Servers returns the server clusters mounted on the root endpoint besides
// Descriptor; the device type requires none.
func Servers() []composition.ServerRow {
	return partrows.Servers()
}

// Rows returns the rows of the root endpoint: the Descriptor values the profile
// fixes.
func Rows() []composition.AttributeRow {
	return append(partrows.Descriptor("", DeviceTypeID, DeviceTypeRevision, []uint32{0x001D},
		false, []string{RolePowerSource, RoleDeviceEnergyMgmt, RoleElectricalSensor, RoleFlowTemperature}), partrows.Ordinal(""))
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
