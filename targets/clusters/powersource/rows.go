package powersource

import (
	"math"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// unit is the resource itself as the subject of the facts of its power source.
var unit = partrows.Subject{Pack: "helianthus.pack.equipment", Version: "1.0.0", Dimension: "equipment.dimension.unit"}

const power = "equipment.power."

// source returns the rows every power source has. With facts, those of the
// resource take the place of the declared status, order and description.
func source(facts bool, order int, description string) []composition.AttributeRow {
	rows := []composition.AttributeRow{
		partrows.Declared(0x0000, 0), partrows.Declared(0x0001, order), partrows.Declared(0x0002, description),
		{AttributeID: 0x001F, Origin: composition.OriginEndpoints, Detail: "the endpoint of the device and all its parts"},
	}
	if facts {
		rows[0] = partrows.OrDeclared(unit.Coded(0x0000, power+"source_status", map[string]uint64{
			"unspecified": 0, "active": 1, "standby": 2, "unavailable": 3,
		}), 0)
		rows[1] = partrows.OrDeclared(unit.Rounded(0x0001, power+"source_order", "count", 0, math.MaxUint8), order)
		rows[2] = partrows.OrDeclared(unit.Rounded(0x0002, power+"source_description", "text", 0, 60), description)
	}
	return rows
}

// WiredRows returns the rows of a wired source. A resource with a second power
// source states its status, order and description for that one, and facts is
// then false.
func WiredRows(part string, facts bool, description string) []composition.AttributeRow {
	current := partrows.OrDeclared(unit.Coded(0x0005, power+"wired_current_type", map[string]uint64{"ac": 0, "dc": 1}), 0)
	return partrows.Cluster{Table: Table(), Features: []string{"WIRED"}}.State(part, append(source(facts, 0, description), current)...)
}

// orUnit makes the battery fact of the equipment pack feed a row where the
// resource publishes none of the row's own element.
func orUnit(row composition.AttributeRow, element string) composition.AttributeRow {
	row.Fallback = power + element
	row.FallbackSource = &composition.FactSource{PackID: unit.Pack, PackVersion: unit.Version, Dimension: unit.Dimension}
	return partrows.OrNull(row)
}

// faults is the row of ActiveBatFaults. Where the pack states no fault list, the
// list has the one entry Unspecified while its protection is active or it has an
// alarm, and is empty otherwise.
func faults(pack partrows.Subject, list composition.AttributeRow) composition.AttributeRow {
	return partrows.While(partrows.OrDeclared(list, []any{}), []any{0},
		pack.Is("storage.status.protection", "active"), pack.Is("storage.status.alarm", "present"))
}

// BatteryRows returns the rows of the rechargeable battery that pack names. The
// data model conforms BatTimeToFullCharge, BatChargingCurrent and
// ActiveBatChargeFaults to RECHG, so the feature is set besides BAT.
func BatteryRows(part string, pack partrows.Subject) []composition.AttributeRow {
	entries := func(attribute uint32, element string, codes ...string) composition.AttributeRow {
		row := pack.Fact(attribute, element, "symbols_to_entries")
		for code, symbol := range codes {
			row.Entries = append(row.Entries, composition.Entry{Symbols: []string{element + "." + symbol}, Value: code})
		}
		return row
	}
	rows := append(source(true, 1, "Battery"),
		partrows.OrNull(unit.Rounded(0x000B, power+"battery_voltage", "volt_to_millivolt", 0, math.MaxUint32-1)),
		partrows.OrNull(pack.Rounded(0x000C, "storage.state.soc", "ratio_to_half_percent", 0, 200)),
		orUnit(pack.Rounded(0x000D, "storage.state.time_remaining", "second", 0, math.MaxUint32-1), "battery_time_remaining"),
		partrows.OrDeclared(pack.Coded(0x000E, "storage.status.charge_level", map[string]uint64{"ok": 0, "warning": 1, "critical": 2}), 0),
		partrows.OrDeclared(pack.Fact(0x000F, "storage.status.replacement_needed", "boolean"), false),
		partrows.OrDeclared(unit.Coded(0x0010, power+"battery_replaceability", map[string]uint64{
			"unspecified": 0, "not_replaceable": 1, "user_replaceable": 2, "factory_replaceable": 3,
		}), 0),
		faults(pack, entries(0x0012, "storage.status.faults", "unspecified", "over_temperature", "under_temperature")),
		unit.Rounded(0x0018, power+"battery_capacity", "ampere_hour_to_milliampere_hour", 0, math.MaxUint32),
		partrows.OrDeclared(unit.Coded(0x001A, power+"battery_charge_state", map[string]uint64{
			"unknown": 0, "charging": 1, "full": 2, "not_charging": 3,
		}), 0),
		orUnit(pack.Rounded(0x001B, "storage.state.time_to_full", "second", 0, math.MaxUint32-1), "battery_time_to_full"),
		partrows.OrDeclared(unit.Fact(0x001C, power+"battery_functional_while_charging", "boolean"), true),
		partrows.OrNull(unit.Rounded(0x001D, power+"battery_charging_current", "ampere_to_milliampere", 0, math.MaxUint32-1)),
		partrows.OrDeclared(entries(0x001E, "storage.status.charge_faults", "unspecified", "ambient_too_hot", "ambient_too_cold",
			"battery_too_hot", "battery_too_cold", "battery_absent", "battery_over_voltage", "battery_under_voltage",
			"charger_over_voltage", "charger_under_voltage", "safety_timeout"), []any{}),
	)
	return partrows.Cluster{
		Table: Table(), Features: []string{"BAT", "RECHG"},
		Attributes: []string{
			"BatVoltage", "BatPercentRemaining", "BatTimeRemaining", "ActiveBatFaults",
			"BatTimeToFullCharge", "BatChargingCurrent", "ActiveBatChargeFaults",
		},
	}.State(part, rows...)
}
