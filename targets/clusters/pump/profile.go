// Package pump is the Pump profile of Matter 1.6.1 for the pump resource
// kind. The root serves Identify, On/Off and Pump Configuration and Control and
// has no nested device type. The features of Pump Configuration and Control follow
// what the pump publishes: a control mode is a feature where the pump publishes a
// limit of that mode or runs in it. A pump that shows no such mode has no
// endpoint.
package pump

import (
	"github.com/Project-Helianthus/helianthus-matterreg/command"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/identify"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/onoff"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/pumpconfigurationandcontrol"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// Device type identity.
const (
	DeviceTypeID       uint32 = 0x0303
	DeviceTypeRevision uint32 = 4
)

// Kinds returns the resource kinds this profile composes.
func Kinds() []string {
	return []string{"resource.pump"}
}

// Requirements returns the requirements tree of the device type. Mounted marks
// what the profile mounts; SDKSupplied marks what the SDK assembler supplies.
func Requirements() []partrows.Requirement {
	return []partrows.Requirement{
		{Element: "server_cluster", ID: 0x001D, Name: "Descriptor", SDKSupplied: true, Mounted: true},
		{Element: "server_cluster", ID: 0x0003, Name: "Identify", Conformance: "M", Mounted: true},
		{Element: "server_cluster", ID: 0x0004, Name: "Groups", Conformance: "O"},
		{Element: "server_cluster", ID: 0x0006, Name: "On/Off", Conformance: "M", Mounted: true},
		{Element: "server_cluster", ID: 0x0008, Name: "Level Control", Conformance: "O"},
		{Element: "server_cluster", ID: 0x0062, Name: "Scenes Management", Conformance: "O"},
		{Element: "server_cluster", ID: 0x0200, Name: "Pump Configuration and Control", Conformance: "M", Mounted: true},
		{Element: "server_cluster", ID: 0x0402, Name: "Temperature Measurement", Conformance: "O"},
		{Element: "server_cluster", ID: 0x0403, Name: "Pressure Measurement", Conformance: "O"},
		{Element: "server_cluster", ID: 0x0404, Name: "Flow Measurement", Conformance: "O"},
		{Element: "client_cluster", ID: 0x0402, Name: "Temperature Measurement", Conformance: "O"},
		{Element: "client_cluster", ID: 0x0403, Name: "Pressure Measurement", Conformance: "O"},
		{Element: "client_cluster", ID: 0x0404, Name: "Flow Measurement", Conformance: "O"},
		{Element: "client_cluster", ID: 0x0406, Name: "Occupancy Sensing", Conformance: "O"},
	}
}

func identifyCluster() partrows.Cluster {
	return partrows.Cluster{Table: identify.Table()}
}

func onOff() partrows.Cluster {
	return partrows.Cluster{Table: onoff.Table()}
}

func configuration() partrows.Cluster {
	return partrows.Cluster{Table: pumpconfigurationandcontrol.Table()}
}

const (
	pack    = "helianthus.pack.thermal"
	version = "1.0.0"
	subject = "thermal.dimension.pump"

	running            = "thermal.status.pump_running"
	operationMode      = "thermal.mode.pump_operation"
	effectiveOperation = "thermal.mode.pump_effective_operation"
	effectiveControl   = "thermal.mode.pump_effective_control"
	nameplate          = "thermal.nameplate.pump_"
)

// Attributes the features follow and the bits of the FeatureMap.
const (
	attrEffectiveOperation uint32 = 0x0011
	attrEffectiveControl   uint32 = 0x0012
	attrOperation          uint32 = 0x0020

	featureConstantPressure    uint32 = 1 << 0
	featureCompensatedPressure uint32 = 1 << 1
	featureConstantFlow        uint32 = 1 << 2
	featureConstantSpeed       uint32 = 1 << 3
	featureConstantTemperature uint32 = 1 << 4
	featureAutomatic           uint32 = 1 << 5
	featureLocal               uint32 = 1 << 6
)

func fact(attribute uint32, element, encoder string) composition.AttributeRow {
	return composition.AttributeRow{
		AttributeID: attribute, Origin: composition.OriginSemreg, PackID: pack, PackVersion: version,
		Element: element, Dimension: subject, Encoder: encoder,
	}
}

// scale is the conversion of one physical quantity.
type scale struct {
	encoder          string
	minimum, maximum int64
}

var (
	pressure    = scale{"pascal_to_tenth_kilopascal", -32767, 32767}
	speed       = scale{"reciprocal_second_to_revolutions_per_minute", 0, 65534}
	flow        = scale{"cubic_metre_per_second_to_tenth_cubic_metre_per_hour", 0, 65534}
	temperature = scale{"kelvin_to_centicelsius", -27315, 32767}
	capacity    = scale{"ratio_to_two_hundredths_of_a_percent", 0, 32767}
)

// quantity is a nullable attribute that is null where the pump publishes no value.
func quantity(attribute uint32, element string, by scale) composition.AttributeRow {
	row := fact(attribute, element, by.encoder)
	row.Round, row.Absent = &composition.Range{Minimum: by.minimum, Maximum: by.maximum}, composition.AbsentNull
	return row
}

// controlModes are the five control modes with limits: the first of the two limit
// attributes, the name of the mode in the elements, its feature and its number.
var controlModes = []struct {
	attribute uint32
	name      string
	by        scale
	feature   uint32
	number    uint64
}{
	{0x0003, "constant_pressure", pressure, featureConstantPressure, 1},
	{0x0005, "compensated_pressure", pressure, featureCompensatedPressure, 2},
	{0x0007, "constant_speed", speed, featureConstantSpeed, 0},
	{0x0009, "constant_flow", flow, featureConstantFlow, 3},
	{0x000B, "constant_temperature", temperature, featureConstantTemperature, 5},
}

func configurationRows() []composition.AttributeRow {
	features := composition.AttributeRow{
		AttributeID: 0xFFFC, Origin: composition.OriginFeatures, Detail: "follows what the pump publishes",
		Require: featureConstantPressure | featureCompensatedPressure | featureConstantFlow | featureConstantSpeed | featureConstantTemperature,
	}
	rows := []composition.AttributeRow{
		quantity(0x0000, nameplate+"maximum_pressure", pressure),
		quantity(0x0001, nameplate+"maximum_speed", speed),
		quantity(0x0002, nameplate+"maximum_flow", flow),
	}
	for _, m := range controlModes {
		low, high := quantity(m.attribute, nameplate+"minimum_"+m.name, m.by), quantity(m.attribute+1, nameplate+"maximum_"+m.name, m.by)
		low.WithFeature, high.WithFeature = m.feature|featureAutomatic, m.feature|featureAutomatic
		rows = append(rows, low, high)
		features.Features = append(features.Features, composition.FeatureRule{
			Mask: m.feature, Elements: []string{low.Element, high.Element},
			Values: []composition.AttributeValues{{AttributeID: attrEffectiveControl, Values: []uint64{m.number}}},
		})
	}
	// Minimum and maximum operation need the constant speed, local operation needs
	// the local setting.
	features.Features = append(features.Features,
		composition.FeatureRule{Mask: featureConstantSpeed, Values: []composition.AttributeValues{
			{AttributeID: attrOperation, Values: []uint64{1, 2}}, {AttributeID: attrEffectiveOperation, Values: []uint64{1, 2}},
		}},
		composition.FeatureRule{Mask: featureAutomatic, Values: []composition.AttributeValues{{AttributeID: attrEffectiveControl, Values: []uint64{7}}}},
		composition.FeatureRule{Mask: featureLocal, Values: []composition.AttributeValues{
			{AttributeID: attrOperation, Values: []uint64{3}}, {AttributeID: attrEffectiveOperation, Values: []uint64{3}},
		}},
	)
	operation := func(attribute uint32, element string) composition.AttributeRow {
		row := fact(attribute, element, "symbol_to_enum")
		row.Symbols = partrows.Codes(element, map[string]uint64{"normal": 0, "minimum": 1, "maximum": 2, "local": 3})
		return row
	}
	control := fact(attrEffectiveControl, effectiveControl, "symbol_to_enum")
	control.Symbols = partrows.Codes(effectiveControl, map[string]uint64{
		"constant_speed": 0, "constant_pressure": 1, "proportional_pressure": 2, "constant_flow": 3, "constant_temperature": 5, "automatic": 7,
	})
	rows = append(rows,
		operation(attrEffectiveOperation, effectiveOperation), control,
		quantity(0x0013, "thermal.measurement.pump_capacity", capacity),
		operation(attrOperation, operationMode), features,
	)
	return configuration().State("", rows...)
}

func onOffRows() []composition.AttributeRow {
	state := fact(0x0000, running, "symbol_to_boolean")
	state.Symbols = partrows.Codes(running, map[string]uint64{"off": 0, "on": 1})
	return onOff().State("", state)
}

// Commands returns the write and the commands that have a SemReg operation.
func Commands() []composition.CommandRow {
	operation := func(cluster, element uint32, name, argument, inverse string) composition.CommandRow {
		return composition.CommandRow{
			ClusterID: cluster, ElementID: element, Operation: "thermal.operation." + name, Capability: "thermal.capability." + name,
			Argument: argument, InverseEncoder: inverse,
		}
	}
	off := operation(0x0006, 0x0000, "set_pump_running", running, command.InverseFixedSymbol)
	on := operation(0x0006, 0x0001, "set_pump_running", running, command.InverseFixedSymbol)
	toggle := operation(0x0006, 0x0002, "set_pump_running", running, command.InverseOtherSymbol)
	off.Symbol, on.Symbol, toggle.Symbols = "off", "on", map[uint64][]string{0: {"off"}, 1: {"on"}}
	mode := operation(0x0200, attrOperation, "set_pump_operation_mode", operationMode, command.InverseSymbol)
	mode.Symbols = map[uint64][]string{0: {"normal"}, 1: {"minimum"}, 2: {"maximum"}, 3: {"local"}}
	mode.Needs = map[uint64]uint32{1: featureConstantSpeed, 2: featureConstantSpeed, 3: featureLocal}
	return []composition.CommandRow{off, on, toggle, mode}
}

// Parts returns the required parts; the device type requires none.
func Parts() []composition.PartSpec {
	return []composition.PartSpec{}
}

// Servers returns the server clusters mounted on the root endpoint besides
// Descriptor.
func Servers() []composition.ServerRow {
	return partrows.Servers(identifyCluster().Table, onOff().Table, configuration().Table)
}

// Rows returns the rows of the root endpoint: the Descriptor values the profile
// fixes and the rows of the three servers.
func Rows() []composition.AttributeRow {
	rows := partrows.Descriptor("", DeviceTypeID, DeviceTypeRevision, []uint32{0x001D, 0x0003, 0x0006, 0x0200}, false, nil)
	rows = append(rows, partrows.Ordinal(""))
	rows = append(rows, identifyCluster().State("", partrows.Declared(0x0000, 0), partrows.Declared(0x0001, 0))...)
	rows = append(rows, onOffRows()...)
	return append(rows, configurationRows()...)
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
