// Package evse is the Energy EVSE profile of Matter 1.6.1 for the charger
// resource kind. The device type requires a Power Source part, an Electrical
// Sensor part and a Device Energy Management part, all below the one resource
// root, with the Energy EVSE and Energy EVSE Mode servers on the root itself.
// Voltage and current are values of a phase, so each phase of the connector that
// publishes one has a sensor of its own beside the sensor of the charger. The
// connector folds into the root endpoint as a declared loss.
package evse

import (
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/deviceenergymanagement"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/electricalenergymeasurement"
	epm "github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/electricalpowermeasurement"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/energyevse"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/energyevsemode"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/powersource"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/powertopology"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/pilot"
)

// Device type identities.
const (
	DeviceTypeID                 uint32 = 0x050C
	DeviceTypeRevision           uint32 = 2
	PowerSourceDeviceTypeID      uint32 = 0x0011
	PowerSourceRevision          uint32 = 1
	DeviceEnergyMgmtDeviceTypeID uint32 = 0x050D
	DeviceEnergyMgmtRevision     uint32 = 3
	ElectricalSensorDeviceTypeID uint32 = 0x0510
	ElectricalSensorRevision     uint32 = 1
)

// Part roles, one per required device-type instance and one for each phase.
const (
	RolePowerSource      = "power_source"
	RoleDeviceEnergyMgmt = "device_energy_management"
	RoleElectricalSensor = "electrical_sensor"
	RolePhase            = "phase"
)

// Kinds returns the resource kinds this profile composes.
func Kinds() []string {
	return []string{"resource.evse"}
}

// Requirements returns the requirements tree of the device type. Mounted marks
// what the profile mounts; SDKSupplied marks what the SDK assembler supplies.
func Requirements() []partrows.Requirement {
	return []partrows.Requirement{
		{Element: "server_cluster", ID: 0x001D, Name: "Descriptor", SDKSupplied: true, Mounted: true},
		{Element: "server_cluster", ID: 0x0003, Name: "Identify", Conformance: "O"},
		{Element: "server_cluster", ID: 0x0099, Name: "Energy EVSE", Conformance: "M", Mounted: true, Note: "the cluster itself requires the PREF feature"},
		{Element: "server_cluster", ID: 0x009D, Name: "Energy EVSE Mode", Conformance: "M", Mounted: true},
		{Element: "server_cluster", ID: 0x0402, Name: "Temperature Measurement", Conformance: "O"},
		{Element: "device_type", ID: PowerSourceDeviceTypeID, Name: "Power Source", Conformance: "M", Min: 1, Mounted: true},
		{Element: "device_type", ID: DeviceEnergyMgmtDeviceTypeID, Name: "Device Energy Management", Conformance: "M", Min: 1, Mounted: true, Children: []partrows.Requirement{
			{Element: "server_cluster", ID: 0x0098, Name: "Device Energy Management", Mounted: true, Children: []partrows.Requirement{
				{Element: "feature", Name: "PFR", Conformance: "M", Mounted: true},
				{Element: "feature", Name: "PA", Conformance: "desc", Mounted: true, Note: "the energy subject carries its state and its adjustment ranges"},
			}},
		}},
		{Element: "device_type", ID: ElectricalSensorDeviceTypeID, Name: "Electrical Sensor", Conformance: "M", Min: 1, Mounted: true, Children: []partrows.Requirement{
			{Element: "server_cluster", ID: 0x0090, Name: "Electrical Power Measurement", Conformance: "M", Mounted: true},
			{Element: "server_cluster", ID: 0x0091, Name: "Electrical Energy Measurement", Conformance: "M", Mounted: true},
			{Element: "server_cluster", ID: 0x009C, Name: "Power Topology", Conformance: "M", Mounted: true, Note: "required by the Electrical Sensor device type itself"},
		}},
	}
}

func subject(dimension string, via ...composition.Hop) partrows.Subject {
	return partrows.Subject{Pack: "helianthus.pack.evse", Version: "1.0.0", Dimension: dimension, Via: via}
}

var (
	charger = subject("evse.dimension.evse")
	phase   = subject("evse.dimension.phase")
	meter   = subject("evse.dimension.meter", composition.Hop{Relation: "evse.relation.evse_meter"})
	// charging is the sign reference of a power of the charger and of its
	// phases: positive is power that enters the vehicle.
	charging = []string{"evse.relation.connector_supply"}
	accuracy = partrows.Accuracy{Subject: meter, Prefix: "evse"}
)

func sensor() []composition.AttributeRow {
	rows := epm.Sensor{
		Types: []uint16{epm.ActivePower, epm.Frequency}, Accuracy: accuracy,
		Values: []composition.AttributeRow{
			epm.Signed(epm.PowerOf(charger, "evse.ac.total_active_power"), charging), epm.FrequencyOf(charger, "evse.ac.frequency"),
		},
	}.Rows(RoleElectricalSensor)
	rows = append(rows, electricalenergymeasurement.Rows(RoleElectricalSensor, []string{"IMPE"}, accuracy,
		electricalenergymeasurement.Total(electricalenergymeasurement.Imported, meter, "evse.energy.lifetime")...)...)
	return append(rows, powertopology.TreeRows(RoleElectricalSensor)...)
}

// phases returns the sensor of each phase of the connector.
func phases() composition.PartSpec {
	// The target takes the current of a phase exactly and rounds no value of it.
	current := partrows.OrNull(phase.Fact(0x0005, "evse.ac.current", "ampere_to_milliampere"))
	rows := epm.Sensor{
		Types: []uint16{epm.ActivePower, epm.Voltage, epm.ActiveCurrent}, Accuracy: accuracy,
		Values: []composition.AttributeRow{
			epm.Signed(epm.PowerOf(phase, "evse.ac.active_power"), charging), epm.VoltageOf(phase, "evse.ac.voltage"), current,
		},
	}.Rows(RolePhase)
	rows = append(rows, powertopology.TreeRows(RolePhase)...)
	part := partrows.Part(RolePhase, ElectricalSensorDeviceTypeID, ElectricalSensorRevision, 0,
		append(rows, partrows.Ordinal(RolePhase)), epm.Table(), powertopology.Table())
	part.Each = &composition.Each{Kind: pilot.ResourceKind}
	return part
}

// Parts returns the parts in their declared geometry, each with its nested
// clusters, rows and servers.
func Parts() []composition.PartSpec {
	// The sensors carry a number each where the charger has more than one.
	whole := partrows.Part(RoleElectricalSensor, ElectricalSensorDeviceTypeID, ElectricalSensorRevision, 0,
		append(sensor(), partrows.Ordinal(RoleElectricalSensor)), epm.Table(), electricalenergymeasurement.Table(), powertopology.Table())
	// The energy part is there only while the charger publishes all its values.
	energy := partrows.Part(RoleDeviceEnergyMgmt, DeviceEnergyMgmtDeviceTypeID, DeviceEnergyMgmtRevision, 0,
		deviceenergymanagement.Rows(RoleDeviceEnergyMgmt, true), deviceenergymanagement.Table())
	energy.Complete = true
	return []composition.PartSpec{
		partrows.Part(RolePowerSource, PowerSourceDeviceTypeID, PowerSourceRevision, 0,
			powersource.WiredRows(RolePowerSource, true, "Mains"), powersource.Table()),
		whole, phases(), energy,
	}
}

// Servers returns the server clusters mounted on the root endpoint besides
// Descriptor.
func Servers() []composition.ServerRow {
	return partrows.Servers(energyevse.Table(), energyevsemode.Table())
}

// Rows returns the rows of the root endpoint: the Descriptor values the profile
// fixes and the rows of the Energy EVSE and Energy EVSE Mode servers.
func Rows() []composition.AttributeRow {
	rows := append(partrows.Descriptor("", DeviceTypeID, DeviceTypeRevision, []uint32{0x001D, 0x0099, 0x009D},
		false, []string{RolePowerSource, RoleElectricalSensor, RolePhase, RoleDeviceEnergyMgmt}), partrows.Ordinal(""))
	rows = append(rows, energyevse.Rows("")...)
	return append(rows, energyevsemode.Rows("")...)
}

// Commands returns the commands and the writes that have a SemReg operation.
func Commands() []composition.CommandRow {
	return append(energyevse.Commands(""), deviceenergymanagement.Commands(RoleDeviceEnergyMgmt)...)
}

// MissingRows returns the report names of the mandatory rows with no source.
func MissingRows() []string {
	return partrows.Missing(Rows(), Parts())
}

// Folds returns the declared losses: the connector folds into the root endpoint,
// and its own identity stays in SemReg, MCP and GraphQL.
func Folds() []composition.Fold {
	return []composition.Fold{{
		Name: "connector", Kind: "identity", SourceItems: []string{"evse.dimension.connector"}, Declared: true,
		Description: "connectors fold into the EVSE endpoint; the connector qualifier is not retained as an endpoint identity",
	}}
}
