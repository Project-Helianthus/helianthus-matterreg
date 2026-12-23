// Package solarpower is the Solar Power profile of Matter 1.6.1 for the
// inverter resource kind. The device type requires a Power Source part and an
// Electrical Sensor part, both below the one resource root. The first sensor
// measures the alternating current side; a second one measures the direct current
// side of an inverter that publishes it.
package solarpower

import (
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/electricalenergymeasurement"
	epm "github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/electricalpowermeasurement"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/powersource"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/powertopology"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// Device type identities.
const (
	DeviceTypeID                 uint32 = 0x0017
	DeviceTypeRevision           uint32 = 1
	PowerSourceDeviceTypeID      uint32 = 0x0011
	PowerSourceDeviceTypeRev     uint32 = 1
	ElectricalSensorDeviceTypeID uint32 = 0x0510
	ElectricalSensorRevision     uint32 = 1
)

// Part roles.
const (
	RolePowerSource      = "power_source"
	RoleElectricalSensor = "electrical_sensor"
	RoleDirectCurrent    = "electrical_sensor_dc"
)

// Kinds returns the resource kinds this profile composes.
func Kinds() []string {
	return []string{"resource.inverter"}
}

// Requirements returns the requirements tree of the device type. Mounted marks
// what the profile mounts; SDKSupplied marks what the SDK assembler supplies.
func Requirements() []partrows.Requirement {
	return []partrows.Requirement{
		{Element: "server_cluster", ID: 0x001D, Name: "Descriptor", SDKSupplied: true, Mounted: true},
		{Element: "server_cluster", ID: 0x0003, Name: "Identify", Conformance: "O"},
		{Element: "device_type", ID: PowerSourceDeviceTypeID, Name: "Power Source", Conformance: "M", Min: 1, Mounted: true, Children: []partrows.Requirement{
			{Element: "server_cluster", ID: 0x002F, Name: "Power Source", Mounted: true, Children: []partrows.Requirement{
				{Element: "feature", Name: "WIRED", Conformance: "M", Mounted: true},
			}},
			{Element: "server_cluster", ID: 0x001D, Name: "Descriptor", SDKSupplied: true, Mounted: true, Children: []partrows.Requirement{
				{Element: "feature", Name: "TAGLIST", Conformance: "M", Note: "the target declares no tag for this part"},
			}},
		}},
		{Element: "device_type", ID: 0x0302, Name: "Temperature Sensor", Conformance: "O"},
		{Element: "device_type", ID: 0x050D, Name: "Device Energy Management", Conformance: "desc", Note: "conformance is described elsewhere in the data model; not mounted"},
		{Element: "device_type", ID: ElectricalSensorDeviceTypeID, Name: "Electrical Sensor", Conformance: "M", Min: 1, Mounted: true, Children: []partrows.Requirement{
			{Element: "server_cluster", ID: 0x0041, Name: "User Label", Conformance: "desc"},
			{Element: "server_cluster", ID: 0x0090, Name: "Electrical Power Measurement", Conformance: "M", Mounted: true, Children: []partrows.Requirement{
				{Element: "attribute", ID: 0x0004, Name: "Voltage", Conformance: "M", Mounted: true},
				{Element: "attribute", ID: 0x0005, Name: "ActiveCurrent", Conformance: "M", Mounted: true},
			}},
			{Element: "server_cluster", ID: 0x0091, Name: "Electrical Energy Measurement", Conformance: "M", Mounted: true, Children: []partrows.Requirement{
				{Element: "feature", Name: "EXPE", Conformance: "M", Mounted: true},
			}},
			{Element: "server_cluster", ID: 0x009C, Name: "Power Topology", Conformance: "M", Mounted: true, Note: "required by the Electrical Sensor device type itself"},
		}},
	}
}

func subject(dimension string, via ...composition.Hop) partrows.Subject {
	return partrows.Subject{Pack: "helianthus.pack.pv", Version: "1.0.0", Dimension: dimension, Via: via}
}

var (
	inverter = subject("pv.dimension.inverter")
	// system is the PV system the inverter belongs to. Its energy is that of the
	// inverter only where the system has no other inverter.
	system = subject("pv.dimension.system", composition.Hop{Relation: "pv.relation.system_inverter", Back: true, Sole: true})
)

func alternating() []composition.AttributeRow {
	accuracy := partrows.Accuracy{Subject: inverter, Prefix: "pv"}
	// Generated power that leaves the inverter is positive in the source, and
	// import is positive in the attribute.
	power := epm.Signed(epm.PowerOf(inverter, "pv.ac.aggregate_active_power"), nil, "pv.relation.inverter_array")
	rows := epm.Sensor{
		Types: []uint16{epm.ActivePower, epm.Voltage, epm.ActiveCurrent, epm.Frequency}, Accuracy: accuracy,
		Values: []composition.AttributeRow{
			power, epm.VoltageOf(inverter, "pv.ac.aggregate_voltage"), epm.CurrentOf(inverter, "pv.ac.aggregate_current"),
			epm.FrequencyOf(inverter, "pv.ac.frequency"),
		},
	}.Rows(RoleElectricalSensor)
	rows = append(rows, electricalenergymeasurement.Rows(RoleElectricalSensor, []string{"EXPE"}, accuracy,
		electricalenergymeasurement.Total(electricalenergymeasurement.Exported, system, "pv.energy.generated")...)...)
	return append(rows, powertopology.TreeRows(RoleElectricalSensor)...)
}

func direct() []composition.AttributeRow {
	rows := epm.Sensor{
		Direct: true, Types: []uint16{epm.ActivePower, epm.Voltage, epm.ActiveCurrent},
		Values: []composition.AttributeRow{
			epm.GeneratedPowerOf(inverter, "pv.dc.aggregate_power"), epm.VoltageOf(inverter, "pv.dc.aggregate_voltage"),
			epm.CurrentOf(inverter, "pv.dc.aggregate_current"),
		},
	}.Rows(RoleDirectCurrent)
	rows = append(rows, electricalenergymeasurement.Rows(RoleDirectCurrent, []string{"EXPE"}, partrows.Accuracy{},
		electricalenergymeasurement.Total(electricalenergymeasurement.Exported, inverter, "pv.dc.aggregate_energy")...)...)
	return append(rows, powertopology.TreeRows(RoleDirectCurrent)...)
}

// Parts returns the parts in their declared geometry, each with its nested
// clusters, rows and servers.
func Parts() []composition.PartSpec {
	sensor := func(role string, tag int, rows []composition.AttributeRow) composition.PartSpec {
		return partrows.Part(role, ElectricalSensorDeviceTypeID, ElectricalSensorRevision, tag, rows,
			epm.Table(), electricalenergymeasurement.Table(), powertopology.Table())
	}
	dc := sensor(RoleDirectCurrent, 2, direct())
	dc.Optional = true
	return []composition.PartSpec{
		partrows.Part(RolePowerSource, PowerSourceDeviceTypeID, PowerSourceDeviceTypeRev, 0,
			powersource.WiredRows(RolePowerSource, true, "Solar"), powersource.Table()),
		sensor(RoleElectricalSensor, 1, alternating()), dc,
	}
}

// Rows returns the rows of the root endpoint: the Descriptor values the profile
// fixes. The device type has no other server cluster at the root.
func Rows() []composition.AttributeRow {
	return append(partrows.Descriptor("", DeviceTypeID, DeviceTypeRevision, []uint32{0x001D},
		false, []string{RolePowerSource, RoleElectricalSensor, RoleDirectCurrent}), partrows.Ordinal(""))
}

// MissingRows returns the report names of the mandatory rows with no source.
func MissingRows() []string {
	return partrows.Missing(Rows(), Parts())
}

// Folds returns the declared losses: the aggregate values of the inverter stand
// for its DC inputs and phases, whose own values stay in SemReg, MCP and GraphQL.
func Folds() []composition.Fold {
	return []composition.Fold{
		{
			Name: "dc_input", Kind: "identity", SourceItems: []string{"pv.dimension.input"}, Declared: true,
			Description: "DC inputs fold into the aggregate values of the direct current sensor; the input qualifier is not retained as an endpoint identity",
		},
		{
			Name: "phase", Kind: "identity", SourceItems: []string{"pv.dimension.phase"}, Declared: true,
			Description: "phases fold into the aggregate values of the alternating current sensor; the phase qualifier is not retained as an endpoint identity",
		},
	}
}
