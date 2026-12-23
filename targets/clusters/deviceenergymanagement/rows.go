package deviceenergymanagement

import (
	"math"

	"github.com/Project-Helianthus/helianthus-matterreg/command"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// Identity of the device type that carries the cluster.
const (
	DeviceTypeID       uint32 = 0x050D
	DeviceTypeRevision uint32 = 3
)

// itself is the device as the subject of its energy facts. The catalog names no
// relation from a device to another energy subject.
var itself = partrows.Subject{Pack: "helianthus.pack.energy_management", Version: "1.0.0", Dimension: "energy.dimension.subject"}

const (
	adjustment = "energy.esa.adjustment_"

	attrPowerAdjustment uint32 = 0x0005
	attrForecast        uint32 = 0x0006
)

// Imported gives a power of an energy subject its sign rule: positive is power
// the device takes. A power whose source states no direction has no value.
func Imported(row composition.AttributeRow) composition.AttributeRow {
	row.Sign = &composition.Sign{Import: []string{"infrastructure.relation.feeder_circuit"}}
	return row
}

// Rows returns the rows of a device whose power can be adjusted. With forecast
// the device type asks for a forecast too, which is null because no fact states
// one.
func Rows(part string, forecast bool) []composition.AttributeRow {
	power := func(attribute uint32, element string) composition.AttributeRow {
		return itself.Rounded(attribute, element, "watt_to_milliwatt", math.MinInt64, math.MaxInt64)
	}
	duration := func(element string) composition.AttributeRow {
		return itself.Rounded(attrPowerAdjustment, element, "second", 0, math.MaxUint32)
	}
	entry := func(member string, row composition.AttributeRow) composition.AttributeRow {
		row.Field, row.Each, row.Maximum = "PowerAdjustCapability[]."+member, "energy.dimension.adjustment_range", 8
		return row
	}
	cause := itself.Coded(attrPowerAdjustment, adjustment+"cause", map[string]uint64{"no_adjustment": 0, "local_optimization": 1, "grid_optimization": 2})
	cause.Field = "Cause"
	rows := []composition.AttributeRow{
		itself.Coded(0x0000, "energy.esa.type", map[string]uint64{
			"evse": 0, "space_heating": 1, "water_heating": 2, "space_cooling": 3, "space_heating_cooling": 4, "battery_storage": 5,
			"solar_pv": 6, "fridge_freezer": 7, "washing_machine": 8, "dishwasher": 9, "cooking": 10, "home_water_pump": 11,
			"irrigation_water_pump": 12, "pool_pump": 13, "other": 255,
		}),
		itself.Fact(0x0001, "energy.esa.can_generate", "boolean"),
		// Paused has a value of its own only with the feature Pausable.
		itself.Coded(0x0002, "energy.esa.state", map[string]uint64{"offline": 0, "online": 1, "paused": 1, "fault": 2, "power_adjust_active": 3}),
		Imported(power(0x0003, "energy.esa.minimum_power")), Imported(power(0x0004, "energy.esa.maximum_power")),
		{AttributeID: attrPowerAdjustment, Origin: composition.OriginFields, Absent: composition.AbsentNull},
		entry("MinPower", power(attrPowerAdjustment, adjustment+"minimum_power")), entry("MaxPower", power(attrPowerAdjustment, adjustment+"maximum_power")),
		entry("MinDuration", duration(adjustment+"minimum_duration")), entry("MaxDuration", duration(adjustment+"maximum_duration")),
		cause,
		itself.Coded(0x0007, "energy.esa.opt_out", map[string]uint64{"no_opt_out": 0, "local_opt_out": 1, "grid_opt_out": 2, "opt_out": 3}),
	}
	mounted := partrows.Cluster{Table: Table(), Features: []string{"PA"}, Attributes: []string{"OptOutState"}}
	if forecast {
		mounted.Features, mounted.Attributes = append(mounted.Features, "PFR"), append(mounted.Attributes, "Forecast")
		rows = append(rows, partrows.Declared(attrForecast, nil))
	}
	return mounted.State(part, rows...)
}

// Commands returns the commands that adjust the power of the device.
func Commands(part string) []composition.CommandRow {
	adjust := composition.CommandRow{
		PartKey: part, ClusterID: Table().ClusterID, ElementID: 0x0000, Operation: "energy.operation.adjust_power",
		Capability: "energy.capability.adjust_power", Argument: "energy.esa.requested_power", InverseEncoder: command.InversePower,
	}
	cancel := adjust
	cancel.ElementID, cancel.InverseEncoder = 0x0001, command.InversePowerEnd
	return []composition.CommandRow{adjust, cancel}
}
