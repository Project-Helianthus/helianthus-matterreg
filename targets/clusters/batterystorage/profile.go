// Package batterystorage is the Battery Storage profile of Matter 1.6.1 for
// the battery pack resource kind. The device type requires two Power Source
// parts (the wired one and the battery) and two Electrical Sensor parts (the
// alternating current interface and the direct current terminals). The target
// adds a Device Energy Management part. All are below the one resource root.
package batterystorage

import (
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/deviceenergymanagement"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/electricalenergymeasurement"
	epm "github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/electricalpowermeasurement"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/powersource"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/powertopology"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// Device type identities.
const (
	DeviceTypeID                 uint32 = 0x0018
	DeviceTypeRevision           uint32 = 2
	PowerSourceDeviceTypeID      uint32 = 0x0011
	PowerSourceRevision          uint32 = 1
	ElectricalSensorDeviceTypeID uint32 = 0x0510
	ElectricalSensorRevision     uint32 = 1
)

// Part roles, one per device-type instance.
const (
	RoleElectricalSensorAC = "electrical_sensor_1"
	RoleElectricalSensorDC = "electrical_sensor_2"
	RolePowerSourceWired   = "power_source_1"
	RolePowerSourceBattery = "power_source_2"
	RoleDeviceEnergyMgmt   = "device_energy_management"
)

var batteryAttributes = []string{
	"BatVoltage", "BatPercentRemaining", "BatTimeRemaining", "ActiveBatFaults",
	"BatTimeToFullCharge", "BatChargingCurrent", "ActiveBatChargeFaults",
}

// Kinds returns the resource kinds this profile composes.
func Kinds() []string {
	return []string{"resource.battery_pack"}
}

func tagList() partrows.Requirement {
	return partrows.Requirement{Element: "server_cluster", ID: 0x001D, Name: "Descriptor", SDKSupplied: true, Mounted: true, Children: []partrows.Requirement{
		{Element: "feature", Name: "TAGLIST", Conformance: "M", Mounted: true},
	}}
}

func sensor(feature string) partrows.Requirement {
	return partrows.Requirement{Element: "device_type", ID: ElectricalSensorDeviceTypeID, Name: "Electrical Sensor", Conformance: "M", Min: 2, Mounted: true, Children: []partrows.Requirement{
		{Element: "server_cluster", ID: 0x0090, Name: "Electrical Power Measurement", Conformance: "M", Mounted: true, Children: []partrows.Requirement{
			{Element: "feature", Name: feature, Conformance: "M", Mounted: true},
			{Element: "attribute", ID: 0x0004, Name: "Voltage", Conformance: "M", Mounted: true},
			{Element: "attribute", ID: 0x0005, Name: "ActiveCurrent", Conformance: "M", Mounted: true},
		}},
		{Element: "server_cluster", ID: 0x0091, Name: "Electrical Energy Measurement", Conformance: "M", Mounted: true, Children: []partrows.Requirement{
			{Element: "feature", Name: "EXPE", Conformance: "M", Mounted: true},
		}},
		tagList(),
		{Element: "server_cluster", ID: 0x009C, Name: "Power Topology", Conformance: "M", Mounted: true, Note: "required by the Electrical Sensor device type itself"},
	}}
}

func source(feature string, attributes ...string) partrows.Requirement {
	children := []partrows.Requirement{{Element: "feature", Name: feature, Conformance: "M", Mounted: true}}
	for _, name := range attributes {
		children = append(children, partrows.Requirement{Element: "attribute", Name: name, Conformance: "M", Mounted: true})
	}
	return partrows.Requirement{Element: "device_type", ID: PowerSourceDeviceTypeID, Name: "Power Source", Conformance: "M", Min: 2, Mounted: true, Children: []partrows.Requirement{
		tagList(),
		{Element: "server_cluster", ID: 0x002F, Name: "Power Source", Mounted: true, Children: children},
	}}
}

// Requirements returns the requirements tree of the device type, instances in
// the order the data model lists them.
func Requirements() []partrows.Requirement {
	return []partrows.Requirement{
		{Element: "server_cluster", ID: 0x001D, Name: "Descriptor", SDKSupplied: true, Mounted: true},
		{Element: "server_cluster", ID: 0x0003, Name: "Identify", Conformance: "O"},
		sensor("ALTC"),
		sensor("DIRC"),
		source("WIRED"),
		source("BAT", batteryAttributes...),
		{Element: "device_type", ID: deviceenergymanagement.DeviceTypeID, Name: "Device Energy Management", Conformance: "O", Mounted: true, Note: "the target composes it"},
		{Element: "device_type", ID: 0x0017, Name: "Solar Power", Conformance: "O"},
		{Element: "device_type", ID: 0x0302, Name: "Temperature Sensor", Conformance: "O"},
	}
}

func subject(dimension string, via ...composition.Hop) partrows.Subject {
	return partrows.Subject{Pack: "helianthus.pack.storage", Version: "1.1.0", Dimension: dimension, Via: via}
}

var (
	pack        = subject("storage.dimension.pack")
	acInterface = subject("storage.dimension.interface", composition.Hop{Relation: "storage.relation.pack_interface"})
	// charging is the sign reference of a signed value of the pack: positive is
	// power and current that enter it.
	charging = []string{"storage.relation.interface_supply"}
	types    = []uint16{epm.ActivePower, epm.Voltage, epm.ActiveCurrent}
)

func alternating() []composition.AttributeRow {
	rows := epm.Sensor{
		Types: types,
		Values: []composition.AttributeRow{
			epm.Signed(epm.PowerOf(acInterface, "storage.interface.ac_power"), charging),
			partrows.Declared(0x0004, nil), partrows.Declared(0x0005, nil),
		},
	}.Rows(RoleElectricalSensorAC)
	rows = append(rows, electricalenergymeasurement.Rows(RoleElectricalSensorAC, []string{"EXPE"}, partrows.Accuracy{},
		partrows.Declared(electricalenergymeasurement.Exported, nil))...)
	return append(rows, powertopology.TreeRows(RoleElectricalSensorAC)...)
}

func direct() []composition.AttributeRow {
	accuracy := partrows.Accuracy{Subject: pack, Prefix: "storage"}
	rows := epm.Sensor{
		Direct: true, Types: types, Accuracy: accuracy,
		Values: []composition.AttributeRow{
			epm.Signed(epm.PowerOf(pack, "storage.pack.power"), charging),
			epm.VoltageOf(pack, "storage.pack.voltage"),
			epm.Signed(epm.CurrentOf(pack, "storage.pack.current"), charging),
		},
	}.Rows(RoleElectricalSensorDC)
	totals := append(electricalenergymeasurement.Total(electricalenergymeasurement.Imported, pack, "storage.energy.charged"),
		electricalenergymeasurement.Total(electricalenergymeasurement.Exported, pack, "storage.energy.discharged")...)
	rows = append(rows, electricalenergymeasurement.Rows(RoleElectricalSensorDC, []string{"IMPE", "EXPE"}, accuracy, totals...)...)
	return append(rows, powertopology.TreeRows(RoleElectricalSensorDC)...)
}

// Parts returns the parts in their declared geometry. A pack states the status,
// order and description of one power source, which is its battery.
func Parts() []composition.PartSpec {
	// The energy part is there only while the pack publishes all its values.
	energy := partrows.Part(RoleDeviceEnergyMgmt, deviceenergymanagement.DeviceTypeID, deviceenergymanagement.DeviceTypeRevision, 0,
		deviceenergymanagement.Rows(RoleDeviceEnergyMgmt, false), deviceenergymanagement.Table())
	energy.Complete = true
	source := func(role string, tag int, rows []composition.AttributeRow) composition.PartSpec {
		return partrows.Part(role, PowerSourceDeviceTypeID, PowerSourceRevision, tag, rows, powersource.Table())
	}
	sensor := func(role string, tag int, rows []composition.AttributeRow) composition.PartSpec {
		return partrows.Part(role, ElectricalSensorDeviceTypeID, ElectricalSensorRevision, tag, rows,
			epm.Table(), electricalenergymeasurement.Table(), powertopology.Table())
	}
	return []composition.PartSpec{
		source(RolePowerSourceWired, 1, powersource.WiredRows(RolePowerSourceWired, false, "Mains")),
		source(RolePowerSourceBattery, 2, powersource.BatteryRows(RolePowerSourceBattery, pack)),
		sensor(RoleElectricalSensorAC, 1, alternating()),
		sensor(RoleElectricalSensorDC, 2, direct()),
		energy,
	}
}

// Rows returns the rows of the root endpoint: the Descriptor values the profile
// fixes.
func Rows() []composition.AttributeRow {
	return append(partrows.Descriptor("", DeviceTypeID, DeviceTypeRevision, []uint32{0x001D}, false,
		[]string{RolePowerSourceWired, RolePowerSourceBattery, RoleElectricalSensorAC, RoleElectricalSensorDC, RoleDeviceEnergyMgmt}),
		partrows.Ordinal(""))
}

// Commands returns the commands that have a SemReg operation.
func Commands() []composition.CommandRow {
	return deviceenergymanagement.Commands(RoleDeviceEnergyMgmt)
}

// MissingRows returns the report names of the mandatory rows with no source.
func MissingRows() []string {
	return partrows.Missing(Rows(), Parts())
}

// Folds returns the declared losses. The target names no fold for this kind.
func Folds() []composition.Fold {
	return []composition.Fold{}
}
