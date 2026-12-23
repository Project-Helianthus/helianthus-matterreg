package energyevse

import (
	"math"

	"github.com/Project-Helianthus/helianthus-matterreg/command"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

func charger(dimension string, relations ...string) partrows.Subject {
	of := partrows.Subject{Pack: "helianthus.pack.evse", Version: "1.0.0", Dimension: dimension}
	for _, relation := range relations {
		of.Via = append(of.Via, composition.Hop{Relation: relation})
	}
	return of
}

// The subjects of the facts: the charger, its one connector and the session that
// connector hosts.
var (
	itself    = charger("evse.dimension.evse")
	connector = charger("evse.dimension.connector", "evse.relation.evse_connector")
	session   = charger("evse.dimension.session", "evse.relation.evse_connector", "evse.relation.connector_session")
)

// Rows returns the rows of a charger at part.
func Rows(part string) []composition.AttributeRow {
	current := func(of partrows.Subject, attribute uint32, element string) composition.AttributeRow {
		return of.Rounded(attribute, element, "ampere_to_milliampere", 0, math.MaxInt64)
	}
	energy := func(of partrows.Subject, attribute uint32, element string) composition.AttributeRow {
		return partrows.OrNull(of.Rounded(attribute, element, "joule_to_milliwatt_hour", 0, math.MaxInt64))
	}
	moment := func(attribute uint32, element string) composition.AttributeRow {
		return partrows.OrNull(itself.Fact(attribute, element, "time_to_epoch_second"))
	}
	// The maximum is the current the connector allocates and, without one, the
	// current the charger is configured for.
	maximum := partrows.OrDeclared(current(connector, 0x0007, "evse.limit.allocated_current"), 0)
	maximum.Fallback = "evse.limit.configured_current"
	maximum.FallbackSource = &composition.FactSource{PackID: itself.Pack, PackVersion: itself.Version, Dimension: itself.Dimension}
	supply := itself.Coded(0x0001, "evse.status.supply", map[string]uint64{
		"disabled": 0, "discharging_enabled": 0, "charging_enabled": 1, "enabled": 1, "disabled_error": 3, "disabled_diagnostics": 4,
	})
	fault := itself.Coded(0x0002, "evse.status.fault_cause", map[string]uint64{
		"no_error": 0, "meter_failure": 1, "over_voltage": 2, "under_voltage": 3, "over_current": 4, "contact_wet_failure": 5,
		"contact_dry_failure": 6, "ground_fault": 7, "power_loss": 8, "power_quality": 9, "pilot_short_circuit": 10,
		"emergency_stop": 11, "ev_disconnected": 12, "wrong_power_supply": 13, "live_neutral_swap": 14, "over_temperature": 15, "other": 255,
	})
	return partrows.Cluster{Table: Table(), Features: []string{"PREF"}}.State(part,
		// A charger that discharges has no state here without the feature V2X.
		partrows.OrNull(connector.Coded(0x0000, "evse.status.state", map[string]uint64{
			"not_plugged_in": 0, "plugged_in_no_demand": 1, "plugged_in_demand": 2, "plugged_in_charging": 3, "session_ending": 5, "fault": 6,
		})),
		// Disabled while the connector allocates no current, and ChargingEnabled
		// otherwise.
		partrows.While(partrows.OrDeclared(supply, 1), 0, connector.Is("evse.limit.allocated_current", 0)),
		// Other while the charger or its connector reports a fault.
		partrows.While(partrows.OrDeclared(fault, 0), 255,
			itself.Is("evse.status.fault", "present"), connector.Is("evse.status.state", "fault")),
		moment(0x0003, "evse.limit.charging_enabled_until"),
		partrows.OrDeclared(current(itself, 0x0005, "evse.limit.configured_current"), 0),
		partrows.OrDeclared(current(connector, 0x0006, "evse.limit.minimum_charge_current"), 6000),
		maximum,
		current(itself, 0x0009, "evse.limit.user_maximum_charge_current"),
		moment(0x0023, "evse.target.next_start"), moment(0x0024, "evse.target.next_target_time"),
		energy(itself, 0x0025, "evse.target.next_required_energy"),
		partrows.OrNull(itself.Rounded(0x0026, "evse.target.next_state_of_charge", "ratio_to_percent", 0, 100)),
		// The fact is in metres for each joule, the attribute in kilometres for
		// each kilowatt-hour, times 1000. 65535 is the null of a uint16.
		partrows.OrNull(itself.Rounded(0x0027, "evse.vehicle.approximate_efficiency",
			"metre_per_joule_to_metre_per_kilowatt_hour", 0, math.MaxUint16-1)),
		partrows.Declared(0x0040, nil),
		partrows.OrNull(session.Rounded(0x0041, "evse.session.duration", "second", 0, math.MaxUint32)),
		energy(session, 0x0042, "evse.energy.session"),
	)
}

// Commands returns the commands and the writes that have a SemReg operation.
// EnableDischarging has none here, because it needs the feature V2X.
func Commands(part string) []composition.CommandRow {
	supply := func(id uint32, encoder, symbol string) composition.CommandRow {
		return composition.CommandRow{
			PartKey: part, ClusterID: Table().ClusterID, ElementID: id, Operation: "evse.operation.set_supply", Capability: "evse.capability.set_supply",
			Argument: "evse.status.supply", InverseEncoder: encoder, Symbol: symbol,
		}
	}
	return []composition.CommandRow{
		supply(0x01, command.InverseFixedSymbol, "disabled"),
		supply(0x02, command.InverseEnableCharging, "charging_enabled"),
		{
			PartKey: part, ClusterID: Table().ClusterID, ElementID: 0x0009, Operation: "evse.operation.set_user_maximum_charge_current",
			Capability: "evse.capability.set_user_maximum_charge_current",
			Argument:   "evse.limit.user_maximum_charge_current", InverseEncoder: command.InverseChargeCurrent,
		},
		{
			PartKey: part, ClusterID: Table().ClusterID, ElementID: 0x0027, Operation: "evse.operation.set_vehicle_efficiency",
			Capability: "evse.capability.set_vehicle_efficiency",
			Argument:   "evse.vehicle.approximate_efficiency", InverseEncoder: command.InverseVehicleEfficiency,
		},
	}
}
