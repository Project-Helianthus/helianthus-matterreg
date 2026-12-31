package node_test

import (
	"maps"
	"slices"
	"testing"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"

	"github.com/Project-Helianthus/helianthus-matterreg/node"
	"github.com/Project-Helianthus/helianthus-matterreg/node/nodetest"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/batterystorage"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/evse"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/heatpump"
)

// The attributes of the rules.
const (
	attrBatChargeLevel  uint32 = 0x000E
	attrBatReplacement  uint32 = 0x000F
	attrBatFaults       uint32 = 0x0012
	attrBatCapacity     uint32 = 0x0018
	attrBatChargeFaults uint32 = 0x001E
	attrSupplyState     uint32 = 0x0001
	attrFaultState      uint32 = 0x0002
	attrCircuitCapacity uint32 = 0x0005
	attrMinimumCharge   uint32 = 0x0006
	attrMaximumCharge   uint32 = 0x0007
	attrHeaterTypes     uint32 = 0x0000
	attrHeatDemand      uint32 = 0x0001
	attrBoostState      uint32 = 0x0005
	energyValueCount           = 6
	connectorSuffix            = "-connector"
	storageProtection          = "storage.status.protection"
	storageAlarm               = "storage.status.alarm"
	chargerFault               = "evse.status.fault"
	connectorState             = "evse.status.state"
	allocatedCurrent           = "evse.limit.allocated_current"
	configuredCurrent          = "evse.limit.configured_current"
)

// barePack is a battery that publishes its state of charge, voltage, current and
// power and nothing else.
func (p *plant) barePack(id string) {
	system, battery := id+"-system", id+"-battery"
	p.add(system, "resource.storage_system", "")
	p.relate("relation.site_system", "site", system)
	p.relate("storage.relation.system_battery", system, battery)
	p.add(battery, "resource.battery", "")
	p.add(id, "resource.battery_pack", "")
	p.relate("storage.relation.battery_pack", battery, id)
	p.values(id, map[string]*semreg.Value{
		"storage.state.soc": quantityOf("645", -3, "unit.ratio"), "storage.pack.voltage": quantityOf("512", -1, "unit.volt"),
		"storage.pack.current": quantityOf("29", 0, "unit.ampere"), "storage.pack.power": quantityOf("1500", 0, "unit.watt"),
	})
}

// bareCharger is a charger that publishes its configured and its allocated
// current and nothing else.
func (p *plant) bareCharger(id string) {
	station, connector := id+"-station", id+connectorSuffix
	p.add(station, "resource.charging_station", "")
	p.add(id, "resource.evse", station)
	p.add(connector, "resource.connector", id)
	p.relate("relation.site_system", "site", station)
	p.relate("evse.relation.asset_evse", station, id)
	p.relate("evse.relation.evse_connector", id, connector)
	p.set(id, configuredCurrent, amperes("32"))
	p.set(connector, allocatedCurrent, amperes("16"))
}

func amperes(value string) *semreg.Value { return quantityOf(value, 0, "unit.ampere") }

// energyValues are the values without which a device has no Device Energy
// Management part.
func energyValues(kind string) map[string]*semreg.Value {
	return map[string]*semreg.Value{
		"energy.esa.type": symbolOf("energy.esa.type", kind), "energy.esa.can_generate": booleanOf(false),
		"energy.esa.state":         symbolOf("energy.esa.state", "online"),
		"energy.esa.minimum_power": quantityOf("1", 3, "unit.watt"), "energy.esa.maximum_power": quantityOf("11", 3, "unit.watt"),
		"energy.esa.opt_out": symbolOf("energy.esa.opt_out", "no_opt_out"),
	}
}

// same fails where a change moved, added or took away an endpoint number.
func (s *station) same(step string, numbers map[string]uint16) {
	s.t.Helper()
	if got := s.bridge.Numbers(); !maps.Equal(got, numbers) {
		s.t.Errorf("%s: numbers %v, want %v", step, got, numbers)
	}
}

func (h *heating) listed(id string) {
	h.t.Helper()
	number := h.endpoint(id)
	if !slices.Contains(nodetest.Descriptor(h.ctx, h.t, h.site, h.pair, aggregatorEP).PartsList, number) {
		h.t.Fatalf("the aggregator does not list %s at %d", id, number)
	}
}

func (h *heating) has(endpoint uint16, cluster, attribute uint32) bool {
	h.t.Helper()
	list, ok := h.read(endpoint, cluster, attrAttributeList).([]any)
	if !ok {
		h.t.Fatalf("cluster 0x%04X has no attribute list", cluster)
	}
	return slices.Contains(list, any(uint64(attribute)))
}

// TestABatteryWithoutAFaultListHasTheFaultsOfItsProtectionAndAlarm reads the
// list of a pack that states no fault list. Mutations caught: the condition on
// storage.status.protection left out or on another symbol; the condition on
// storage.status.alarm left out or on another symbol; a condition that does not
// reach the row, which leaves the list empty; a value kept after the protection
// cleared; a part that is composed again under another number.
func TestABatteryWithoutAFaultListHasTheFaultsOfItsProtectionAndAlarm(t *testing.T) {
	t.Parallel()
	s := startStation(t, func(p *plant) { p.barePack(packID) })
	s.listed(packID)
	at := s.part(packID, batterystorage.RolePowerSourceBattery)
	s.expect(at, clusterPowerSrc, map[uint32]any{
		attrBatFaults: []any{}, attrBatChargeFaults: []any{}, attrBatChargeLevel: uint64(0), attrBatReplacement: false,
	})
	if s.has(at, clusterPowerSrc, attrBatCapacity) {
		t.Error("BatCapacity is served without a rated capacity")
	}
	if _, ok := s.bridge.Numbers()[node.PartKey(packID, batterystorage.RoleDeviceEnergyMgmt).String()]; ok {
		t.Error("an energy part without energy values")
	}
	numbers := s.bridge.Numbers()
	unknown := &semreg.Value{Kind: semreg.ValueSymbol, Symbol: &semreg.Symbol{Namespace: "native.synthetic", Token: "tripped"}}
	one, none := []any{uint64(0)}, []any{}
	for _, step := range []struct {
		name, element string
		value         *semreg.Value
		want          []any
	}{
		{"protection active", storageProtection, symbolOf(storageProtection, "active"), one},
		{"protection that cannot be compared", storageProtection, unknown, one},
		{"protection clear", storageProtection, symbolOf(storageProtection, "clear"), none},
		{"alarm present", storageAlarm, symbolOf(storageAlarm, "present"), one},
		{"alarm clear", storageAlarm, symbolOf(storageAlarm, "clear"), none},
		{"protection active again", storageProtection, symbolOf(storageProtection, "active"), one},
		{"protection gone", storageProtection, nil, none},
	} {
		s.change(func(p *plant) { p.set(packID, step.element, step.value) })
		if got := s.read(at, clusterPowerSrc, attrBatFaults); !slices.Equal(got.([]any), step.want) {
			t.Errorf("%s: ActiveBatFaults %v, want %v", step.name, got, step.want)
		}
		s.same(step.name, numbers)
	}
}

// TestAPublishedBatteryValueWinsOverItsRule publishes each value of a rule of the
// battery. Mutations caught, for each attribute: the declared value or the value
// of a condition in place of the published one.
func TestAPublishedBatteryValueWinsOverItsRule(t *testing.T) {
	t.Parallel()
	s := startStation(t, func(p *plant) { p.barePack(packID) })
	at := s.part(packID, batterystorage.RolePowerSourceBattery)
	set := func(element string, value *semreg.Value) {
		t.Helper()
		s.change(func(p *plant) { p.set(packID, element, value) })
	}
	faults := func(want ...any) {
		t.Helper()
		if got := s.read(at, clusterPowerSrc, attrBatFaults).([]any); !slices.Equal(got, want) {
			t.Errorf("ActiveBatFaults %v, want %v", got, want)
		}
	}
	set(storageProtection, symbolOf(storageProtection, "active"))
	set(storageAlarm, symbolOf(storageAlarm, "present"))
	set("storage.status.faults", symbolsOf("storage.status.faults", "over_temperature"))
	faults(uint64(1))
	// A list that is published empty is a value too.
	set("storage.status.faults", &semreg.Value{Kind: semreg.ValueSymbols, Symbols: []semreg.Symbol{}})
	faults()
	set("storage.status.faults", nil)
	faults(uint64(0))

	set("storage.status.charge_faults", symbolsOf("storage.status.charge_faults", "battery_too_cold"))
	set("storage.status.charge_level", symbolOf("storage.status.charge_level", "critical"))
	set("storage.status.replacement_needed", booleanOf(true))
	s.expect(at, clusterPowerSrc, map[uint32]any{
		attrBatChargeFaults: []any{uint64(4)}, attrBatChargeLevel: uint64(2), attrBatReplacement: true,
	})

	numbers := s.bridge.Numbers()
	set("equipment.power.battery_capacity", quantityOf("100", 0, "unit.ampere_hour"))
	if !s.has(at, clusterPowerSrc, attrBatCapacity) {
		t.Fatal("BatCapacity is not served with a rated capacity")
	}
	s.expect(at, clusterPowerSrc, map[uint32]any{attrBatCapacity: uint64(100000)})
	s.same("with a capacity", numbers)
}

// TestAChargerWithOnlyItsCurrentsIsListed reads the rules of a charger. Mutations
// caught: Disabled by another current than the allocated one, or left out; the
// configured current before the allocated one, or no configured current, in
// MaximumChargeCurrent; a declared value in place of a published current or
// supply state.
func TestAChargerWithOnlyItsCurrentsIsListed(t *testing.T) {
	s := startStation(t, func(p *plant) { p.bareCharger(chargerID) })
	s.listed(chargerID)
	at := s.endpoint(chargerID)
	s.expect(at, clusterEVSE, map[uint32]any{
		attrSupplyState: uint64(1), attrFaultState: uint64(0), attrCircuitCapacity: int64(32000), attrMinimumCharge: int64(6000),
		attrMaximumCharge: int64(16000),
	})
	if _, ok := s.bridge.Numbers()[node.PartKey(chargerID, evse.RoleDeviceEnergyMgmt).String()]; ok {
		t.Error("an energy part without energy values")
	}
	connector := chargerID + connectorSuffix
	for _, step := range []struct {
		name string
		edit func(*plant)
		want map[uint32]any
	}{
		{"no current allocated", func(p *plant) { p.set(connector, allocatedCurrent, amperes("0")) },
			map[uint32]any{attrSupplyState: uint64(0), attrMaximumCharge: int64(0), attrCircuitCapacity: int64(32000)}},
		{"a published supply state", func(p *plant) {
			p.set(chargerID, "evse.status.supply", symbolOf("evse.status.supply", "charging_enabled"))
		}, map[uint32]any{attrSupplyState: uint64(1)}},
		{"a published disabled supply", func(p *plant) {
			p.set(chargerID, "evse.status.supply", symbolOf("evse.status.supply", "disabled"))
			p.set(connector, allocatedCurrent, amperes("16"))
		}, map[uint32]any{attrSupplyState: uint64(0), attrMaximumCharge: int64(16000)}},
		{"a published minimum", func(p *plant) {
			p.set(chargerID, "evse.status.supply", nil)
			p.set(connector, "evse.limit.minimum_charge_current", amperes("8"))
			p.set(connector, allocatedCurrent, nil)
		}, map[uint32]any{attrSupplyState: uint64(1), attrMaximumCharge: int64(32000), attrMinimumCharge: int64(8000)}},
		{"no configured current", func(p *plant) { p.set(chargerID, configuredCurrent, nil) },
			map[uint32]any{attrMaximumCharge: int64(0), attrCircuitCapacity: int64(0), attrSupplyState: uint64(1)}},
	} {
		s.change(step.edit)
		t.Log(step.name)
		s.expect(at, clusterEVSE, step.want)
	}
}

// TestTheFaultStateOfAChargerFollowsItsFaultAndItsState reads FaultState without
// a fault cause. Mutations caught: the condition on evse.status.fault or that on
// the state of the connector left out or on another symbol; Other in place of a
// published cause.
func TestTheFaultStateOfAChargerFollowsItsFaultAndItsState(t *testing.T) {
	t.Parallel()
	s := startStation(t, func(p *plant) { p.bareCharger(chargerID) })
	at := s.endpoint(chargerID)
	connector := chargerID + connectorSuffix
	for _, step := range []struct {
		name, resource, element, symbol string
		want                            uint64
	}{
		{"fault present", chargerID, chargerFault, "present", 255},
		{"fault clear", chargerID, chargerFault, "clear", 0},
		{"state fault", connector, connectorState, "fault", 255},
		{"state in demand", connector, connectorState, "plugged_in_demand", 0},
		{"a fault again", chargerID, chargerFault, "present", 255},
		{"a published cause no_error", chargerID, "evse.status.fault_cause", "no_error", 0},
		{"a published cause", chargerID, "evse.status.fault_cause", "ground_fault", 7},
	} {
		s.change(func(p *plant) { p.set(step.resource, step.element, symbolOf(step.element, step.symbol)) })
		if got := s.read(at, clusterEVSE, attrFaultState); got != any(step.want) {
			t.Errorf("%s: FaultState %v, want %v", step.name, got, step.want)
		}
	}
}

// TestTheEnergyPartNeedsEveryEnergyValue takes each value of the Device Energy
// Management part of a battery and of a charger away, and the direction of each
// power. Mutations caught: a part that is composed without one of the values; a
// part that stays on the value served last; a device that goes away or changes
// its number with its part.
func TestTheEnergyPartNeedsEveryEnergyValue(t *testing.T) {
	t.Parallel()
	for _, device := range []struct {
		name, id, kind, role string
		furnish              func(*plant)
	}{
		{"battery", packID, "battery_storage", batterystorage.RoleDeviceEnergyMgmt, func(p *plant) { p.barePack(packID) }},
		{"charger", chargerID, "evse", evse.RoleDeviceEnergyMgmt, func(p *plant) { p.bareCharger(chargerID) }},
	} {
		t.Run(device.name, func(t *testing.T) {
			t.Parallel()
			values := energyValues(device.kind)
			if len(values) != energyValueCount {
				t.Fatalf("%d values", len(values))
			}
			s := startStation(t, func(p *plant) { device.furnish(p); p.values(device.id, values) })
			root, part := s.endpoint(device.id), s.part(device.id, device.role)
			s.expect(part, clusterEnergy, map[uint32]any{3: int64(1000000), 4: int64(11000000)})
			key := node.PartKey(device.id, device.role).String()
			check := func(step string, present bool) {
				t.Helper()
				if got := s.endpoint(device.id); got != root {
					t.Errorf("%s: the device moved from %d to %d", step, root, got)
				}
				served := false
				for _, endpoint := range s.bridge.Report().Endpoints {
					for _, p := range endpoint.Parts {
						served = served || p.Role == device.role
					}
				}
				if served != present {
					t.Errorf("%s: energy part served %v, want %v: %+v", step, served, present, s.bridge.Report())
				}
				if present && s.bridge.Numbers()[key] != part {
					t.Errorf("%s: the part has number %d, want %d", step, s.bridge.Numbers()[key], part)
				}
			}
			for element, value := range values {
				s.change(func(p *plant) { p.set(device.id, element, nil) })
				check("without "+element, false)
				s.change(func(p *plant) { p.set(device.id, element, value) })
				check("again with "+element, true)
			}
			for _, element := range []semreg.DefinitionID{"energy.esa.minimum_power", "energy.esa.maximum_power"} {
				s.change(func(p *plant) { p.unstated = map[semreg.DefinitionID]bool{element: true} })
				check("no direction of "+string(element), false)
				s.change(func(p *plant) { p.unstated = nil })
				check("a direction of "+string(element), true)
			}
		})
	}
}

// bareGenerator is a heat pump that publishes its power and no energy.esa value.
func (h *house) bareGenerator(id string) {
	h.add(id, generatorKind)
	h.set(id, "thermal.measurement.electrical_power", quantityOf("15005", -1, "unit.watt"))
}

// bareCircuit is a hot water circuit that states no heat source, no demand and no
// boost.
func (h *house) bareCircuit(id string) {
	h.add(id, dhwKind)
	h.set(id, "thermal.mode.dhw_supported", symbolsOf("thermal.mode.dhw_supported", "off", "auto", "eco", "on"))
	h.set(id, "thermal.mode.dhw", symbolOf("thermal.mode.dhw", "eco"))
	h.set(id, "thermal.measurement.dhw_temperature", celsius(4850))
	h.set(id, "thermal.setpoint.dhw_temperature_setpoint", celsius(5000))
}

// TestAHeatPumpWithoutEnergyValuesIsListedWithoutItsEnergyPart starts a heat pump
// without energy values, states them and takes each away. Mutations caught: a
// heat pump that is refused for the values of its energy part; a part without one
// of them; a heat pump that changes its number when the part comes or goes.
func TestAHeatPumpWithoutEnergyValuesIsListedWithoutItsEnergyPart(t *testing.T) {
	h := startHeating(t, func(h *house) { h.bareGenerator("generator-a") })
	h.listed("generator-a")
	root, key := h.endpoint("generator-a"), node.PartKey("generator-a", heatpump.RoleDeviceEnergyMgmt).String()
	h.part("generator-a", heatpump.RolePowerSource)
	h.part("generator-a", heatpump.RoleElectricalSensor)
	served := func() bool {
		for _, endpoint := range h.bridge.Report().Endpoints {
			for _, part := range endpoint.Parts {
				if part.Role == heatpump.RoleDeviceEnergyMgmt {
					return true
				}
			}
		}
		return false
	}
	if _, ok := h.bridge.Numbers()[key]; ok || served() {
		t.Fatalf("an energy part without energy values: %+v", h.bridge.Report())
	}
	values := energyValues("space_heating")
	h.change(func(h *house) {
		for element, value := range values {
			h.set("generator-a", element, value)
		}
	})
	if !served() || h.endpoint("generator-a") != root {
		t.Fatalf("with every value: %+v", h.bridge.Report())
	}
	part := h.part("generator-a", heatpump.RoleDeviceEnergyMgmt)
	h.expect(part, clusterEnergy, map[uint32]any{0: uint64(1), 1: false, 2: uint64(1), 3: int64(1000000), 4: int64(11000000), 5: nil, 7: uint64(0)})
	for element, value := range values {
		h.change(func(h *house) { h.set("generator-a", element, nil) })
		if served() || h.endpoint("generator-a") != root {
			t.Errorf("without %s: %+v", element, h.bridge.Report())
		}
		h.change(func(h *house) { h.set("generator-a", element, value) })
		if !served() || h.part("generator-a", heatpump.RoleDeviceEnergyMgmt) != part {
			t.Errorf("again with %s: %+v", element, h.bridge.Report())
		}
	}
}

// TestAHotWaterCircuitWithoutHeatSourcesIsListed reads the three rules of the
// water heater and then publishes each value. Mutations caught, for each
// attribute: no declared value, another declared value, and the declared one in
// place of a published one.
func TestAHotWaterCircuitWithoutHeatSourcesIsListed(t *testing.T) {
	h := startHeating(t, func(h *house) { h.bareCircuit("dhw-a") })
	h.listed("dhw-a")
	at := h.endpoint("dhw-a")
	h.expect(at, clusterManagement, map[uint32]any{attrHeaterTypes: uint64(16), attrHeatDemand: uint64(0), attrBoostState: uint64(0)})
	h.change(func(h *house) {
		h.set("dhw-a", "thermal.dhw.heater_types", symbolsOf("thermal.dhw.heater_types", "heat_pump", "boiler"))
		h.set("dhw-a", "thermal.dhw.heat_demand", symbolsOf("thermal.dhw.heat_demand", "heat_pump"))
		h.set("dhw-a", "thermal.dhw.boost_state", symbolOf("thermal.dhw.boost_state", "active"))
	})
	if got := h.endpoint("dhw-a"); got != at {
		t.Fatalf("the circuit moved from %d to %d", at, got)
	}
	h.expect(at, clusterManagement, map[uint32]any{attrHeaterTypes: uint64(12), attrHeatDemand: uint64(4), attrBoostState: uint64(1)})
	// A set that is published empty is a value too.
	h.change(func(h *house) {
		h.set("dhw-a", "thermal.dhw.heater_types", &semreg.Value{Kind: semreg.ValueSymbols, Symbols: []semreg.Symbol{}})
	})
	h.expect(at, clusterManagement, map[uint32]any{attrHeaterTypes: uint64(0)})
}
