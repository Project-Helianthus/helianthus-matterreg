package node_test

import (
	"fmt"
	"slices"
	"testing"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"thingfabric.dev/go-fabric/cluster/spec"
	"thingfabric.dev/go-fabric/cluster/spec/electricalpowermeasurement"
	"thingfabric.dev/go-fabric/im"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/batterystorage"
)

const (
	attrBatTimeRemaining    uint32 = 0x000D
	attrBatTimeToFullCharge uint32 = 0x001B
	attrEVEfficiency        uint32 = 0x0027
	attrHarmonicCurrents    uint32 = 0x000F
	attrHarmonicPhases      uint32 = 0x0010

	harmonicCurrent = "infrastructure.ac.harmonic_current"
	harmonicPhase   = "infrastructure.ac.harmonic_phase"
	harmonicOrder   = "infrastructure.dimension.harmonic_order"
)

// TestTheTimesOfABatteryReachTheController publishes both times of a pack. A
// millisecond or a minute in place of the second, a swap of the two attributes,
// the equipment fact in place of the storage one and a number in place of null
// each change a value read.
func TestTheTimesOfABatteryReachTheController(t *testing.T) {
	s := startStation(t, func(p *plant) { p.pack(packID) })
	at := s.part(packID, batterystorage.RolePowerSourceBattery)
	s.expect(at, clusterPowerSrc, map[uint32]any{attrBatTimeRemaining: nil, attrBatTimeToFullCharge: nil})

	seconds := func(coefficient string, exponent int32) *semreg.Value {
		return quantityOf(coefficient, exponent, "unit.second")
	}
	s.change(func(p *plant) {
		p.set(packID, "storage.state.time_remaining", seconds("72005", -1))
		p.set(packID, "storage.state.time_to_full", seconds("1800", 0))
	})
	s.expect(at, clusterPowerSrc, map[uint32]any{attrBatTimeRemaining: uint64(7200), attrBatTimeToFullCharge: uint64(1800)})

	s.change(func(p *plant) {
		p.set(packID, "equipment.power.battery_time_remaining", seconds("61", 0))
		p.set(packID, "equipment.power.battery_time_to_full", seconds("62", 0))
	})
	s.expect(at, clusterPowerSrc, map[uint32]any{attrBatTimeRemaining: uint64(7200), attrBatTimeToFullCharge: uint64(1800)})

	s.change(func(p *plant) {
		p.set(packID, "storage.state.time_remaining", nil)
		p.set(packID, "storage.state.time_to_full", nil)
	})
	s.expect(at, clusterPowerSrc, map[uint32]any{attrBatTimeRemaining: uint64(61), attrBatTimeToFullCharge: uint64(62)})

	s.change(func(p *plant) {
		p.set(packID, "equipment.power.battery_time_remaining", nil)
		p.set(packID, "equipment.power.battery_time_to_full", nil)
	})
	s.expect(at, clusterPowerSrc, map[uint32]any{attrBatTimeRemaining: nil, attrBatTimeToFullCharge: nil})
}

// TestTheEfficiencyOfAVehicleReachesTheController publishes the efficiency of the
// vehicle of a charger. Another factor than 3600000 changes the value read.
func TestTheEfficiencyOfAVehicleReachesTheController(t *testing.T) {
	s := startStation(t, func(p *plant) { p.charger(chargerID) })
	at := s.endpoint(chargerID)
	s.expect(at, clusterEVSE, map[uint32]any{attrEVEfficiency: nil})

	efficiency := func(coefficient string, exponent int32) {
		s.change(func(p *plant) {
			p.set(chargerID, "evse.vehicle.approximate_efficiency", quantityOf(coefficient, exponent, "unit.metre_per_joule"))
		})
	}
	efficiency("15", -4)
	s.expect(at, clusterEVSE, map[uint32]any{attrEVEfficiency: uint64(5400)})
	efficiency("16667", -7)
	s.expect(at, clusterEVSE, map[uint32]any{attrEVEfficiency: uint64(6000)})

	// 72000 is above what the attribute holds.
	efficiency("2", -2)
	s.expect(at, clusterEVSE, map[uint32]any{attrEVEfficiency: nil})
	s.change(func(p *plant) { p.set(chargerID, "evse.vehicle.approximate_efficiency", nil) })
	s.expect(at, clusterEVSE, map[uint32]any{attrEVEfficiency: nil})
}

func harmonics(values ...electricalpowermeasurement.HarmonicMeasurementStruct) spec.List[electricalpowermeasurement.HarmonicMeasurementStruct] {
	return values
}

func harmonic(order uint8, measurement int64) electricalpowermeasurement.HarmonicMeasurementStruct {
	return electricalpowermeasurement.HarmonicMeasurementStruct{Order: order, Measurement: spec.ValueOf(measurement)}
}

// servesHarmonics checks the FeatureMap of a phase and which of the two lists it
// has.
func (s *station) servesHarmonics(at uint16, features uint64, served ...uint32) {
	s.t.Helper()
	s.expect(at, clusterElecPwr, map[uint32]any{attrFeatureMap: features})
	list, _ := s.read(at, clusterElecPwr, attrAttributeList).([]any)
	for _, attribute := range []uint32{attrHarmonicCurrents, attrHarmonicPhases} {
		if got, want := slices.Contains(list, any(uint64(attribute))), slices.Contains(served, attribute); got != want {
			s.t.Errorf("attribute 0x%04X is listed: %v, want %v", attribute, got, want)
		}
	}
}

// TestTheHarmonicsOfAGridPhaseReachTheController publishes the harmonics of two of
// the three phases of a grid connection. They differ in the phase, the order, the
// element and the value: a list on the wrong part or attribute, an order that is
// not the one of its fact, an entry out of order, another factor and a feature
// claimed for a phase without the fact each change what is read.
func TestTheHarmonicsOfAGridPhaseReachTheController(t *testing.T) {
	phaseID := func(number int) string { return fmt.Sprintf("%s-phase-%d", gridID, number) }
	set := func(p *plant, number int, element string, order int, coefficient string, exponent int32, unit semreg.DefinitionID) {
		var value *semreg.Value
		if coefficient != "" {
			value = quantityOf(coefficient, exponent, unit)
		}
		p.set(phaseID(number), element, value, harmonicOrder, order)
	}
	current := func(p *plant, number, order int, coefficient string, exponent int32) {
		set(p, number, harmonicCurrent, order, coefficient, exponent, "unit.ampere")
	}
	angle := func(p *plant, number, order int, coefficient string, exponent int32) {
		set(p, number, harmonicPhase, order, coefficient, exponent, "unit.radian")
	}
	s := startStation(t, func(p *plant) {
		p.grid(gridID)
		current(p, 1, 5, "4", -1)
		current(p, 1, 3, "1250", -3)
		angle(p, 1, 3, "-5", -1)
		angle(p, 1, 1, "15707963267949", -13)
		current(p, 3, 7, "2", 0)
	})
	first, second, third := s.part(gridID, phaseRole(gridID, 1)), s.part(gridID, phaseRole(gridID, 2)), s.part(gridID, phaseRole(gridID, 3))
	s.servesHarmonics(first, 26, attrHarmonicCurrents, attrHarmonicPhases)
	s.expect(first, clusterElecPwr, map[uint32]any{
		attrHarmonicCurrents: harmonics(harmonic(3, 1250), harmonic(5, 400)),
		// The leading angle is positive, the lagging one negative.
		attrHarmonicPhases: harmonics(harmonic(1, 90000), harmonic(3, -28648)),
	})
	s.servesHarmonics(second, 2)
	s.servesHarmonics(third, 10, attrHarmonicCurrents)
	s.expect(third, clusterElecPwr, map[uint32]any{attrHarmonicCurrents: harmonics(harmonic(7, 2000))})
	if refused := s.bridge.Report().Values; len(refused) != 0 {
		t.Errorf("value refusals %+v", refused)
	}

	// 26 orders, one more than a list holds. None is a multiple of ten, whose
	// decimal the plant does not write.
	var orders []int
	for order := 1; len(orders) < 26; order++ {
		if order%10 != 0 {
			orders = append(orders, order)
		}
	}
	null := func(what string, edit func(*plant)) {
		report := s.change(edit)
		s.servesHarmonics(third, 10, attrHarmonicCurrents)
		s.expect(third, clusterElecPwr, map[uint32]any{attrHarmonicCurrents: nil})
		if len(report.Values) != 1 {
			t.Errorf("%s: refusals %+v, want one", what, report.Values)
		}
	}
	null("order 0", func(p *plant) {
		current(p, 3, 7, "", 0)
		current(p, 3, 0, "2", 0)
	})
	null("26 orders", func(p *plant) {
		current(p, 3, 0, "", 0)
		for _, order := range orders {
			current(p, 3, order, "2", 0)
		}
	})
	s.change(func(p *plant) {
		for _, order := range orders {
			current(p, 3, order, "", 0)
		}
	})
	third = s.part(gridID, phaseRole(gridID, 3))
	s.servesHarmonics(third, 2)
}

// TestAWrittenEfficiencyOfAVehicleIsDispatchedAndReadBack writes the efficiency
// of the vehicle of a charger. Another operation, argument, unit, factor or number
// of decimal places changes what is sent or read back. A value stored without a
// confirmed readback, an operation for the value the endpoint shows and a success
// for a null over a value each change what is read or sent.
func TestAWrittenEfficiencyOfAVehicleIsDispatchedAndReadBack(t *testing.T) {
	s := startStation(t, func(p *plant) { p.charger(chargerID) })
	at := s.endpoint(chargerID)
	write := func(value uint16) im.StatusCode {
		return s.write(at, clusterEVSE, attrEVEfficiency, spec.Uint16(value))
	}
	writeNull := func() im.StatusCode {
		return s.write(at, clusterEVSE, attrEVEfficiency, spec.Value[*uint16]{})
	}
	reads := func(value any) {
		t.Helper()
		s.expect(at, clusterEVSE, map[uint32]any{attrEVEfficiency: value})
	}
	sent := func(argument string) string {
		return "evse.operation.set_vehicle_efficiency evse.vehicle.approximate_efficiency=" + argument + " unit.metre_per_joule"
	}

	// Null is what the endpoint shows without a fact, and needs no operation.
	if status := writeNull(); status != im.StatusSuccess {
		t.Errorf("null over null: %v", status)
	}
	s.dispatched()

	// 5400 m/kWh is 0.0015 m/J exactly; 6500 is none of the decimals.
	for _, accepted := range []struct {
		value    uint16
		argument string
	}{{5400, "15e-4"}, {6500, "18056e-7"}, {1, "3e-7"}, {65534, "182039e-7"}, {0, "0e0"}} {
		if status := write(accepted.value); status != im.StatusSuccess {
			t.Fatalf("write %d: %v", accepted.value, status)
		}
		s.dispatched(sent(accepted.argument))
		s.refresh()
		reads(uint64(accepted.value))
	}

	// The value the endpoint shows needs no operation.
	if status := write(0); status != im.StatusSuccess {
		t.Errorf("the value shown: %v", status)
	}
	s.dispatched()

	// The device takes another value than the written one, which is what is shown.
	s.plant.readback = func(string, semreg.Value) semreg.Value { return *quantityOf("15", -4, "unit.metre_per_joule") }
	if status := write(6000); status != im.StatusSuccess {
		t.Fatalf("write 6000: %v", status)
	}
	s.dispatched(sent("16667e-7"))
	s.refresh()
	reads(uint64(5400))

	// No operation takes null, so a shown value stays.
	if status := writeNull(); status != im.StatusFailure {
		t.Errorf("null over a value: %v", status)
	}
	s.dispatched()
	reads(uint64(5400))

	s.plant.status = "failed"
	if status := write(7200); status == im.StatusSuccess {
		t.Error("an operation that is not confirmed reads as a success")
	}
	s.dispatched(sent("2e-3"))
	s.refresh()
	reads(uint64(5400))
}
