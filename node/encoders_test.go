package node

import (
	"errors"
	"testing"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

func quantity(coefficient string, exponent10 int32, unit semreg.DefinitionID) semreg.Value {
	return semreg.Value{Kind: semreg.ValueQuantity, Quantity: &semreg.Quantity{
		Number: semreg.Decimal{Coefficient: coefficient, Exponent10: exponent10}, Unit: unit,
	}}
}

func symbol(namespace, token string, known bool) semreg.Value {
	return semreg.Value{Kind: semreg.ValueSymbol, Symbol: &semreg.Symbol{Namespace: semreg.DefinitionID(namespace), Token: token, Known: known}}
}

func boolean(v bool) semreg.Value { return semreg.Value{Kind: semreg.ValueBoolean, Boolean: &v} }

// TestQuantityEncoderVectors holds each scaling to a value worked out from the
// unit the data model states for the attribute.
func TestQuantityEncoderVectors(t *testing.T) {
	cases := []struct {
		name, encoder, coefficient string
		exponent                   int32
		unit                       semreg.DefinitionID
		want                       int64
		err                        error
	}{
		{"2.5 kW is 2 500 000 mW", "watt_to_milliwatt", "25", 2, "unit.watt", 2500000, nil},
		{"-0.001 W is -1 mW", "watt_to_milliwatt", "-1", -3, "unit.watt", -1, nil},
		{"0.0005 W is no whole mW", "watt_to_milliwatt", "5", -4, "unit.watt", 0, ErrInexact},
		{"230.5 V is 230 500 mV", "volt_to_millivolt", "2305", -1, "unit.volt", 230500, nil},
		{"0.0001 V is no whole mV", "volt_to_millivolt", "1", -4, "unit.volt", 0, ErrInexact},
		{"16 A is 16 000 mA", "ampere_to_milliampere", "16", 0, "unit.ampere", 16000, nil},
		{"0.0005 A is no whole mA", "ampere_to_milliampere", "5", -4, "unit.ampere", 0, ErrInexact},
		{"1 kWh is 1 000 000 mWh", "joule_to_milliwatt_hour", "36", 5, "unit.joule", 1000000, nil},
		{"18 J is 5 mWh", "joule_to_milliwatt_hour", "18", 0, "unit.joule", 5, nil},
		{"1 J is no whole mWh", "joule_to_milliwatt_hour", "1", 0, "unit.joule", 0, ErrInexact},
		{"0.57 is 57 percent", "ratio_to_percent", "57", -2, "unit.ratio", 57, nil},
		{"0.575 is no whole percent", "ratio_to_percent", "575", -3, "unit.ratio", 0, ErrInexact},
		{"0.575 is 115 half percent", "ratio_to_half_percent", "575", -3, "unit.ratio", 115, nil},
		{"0.571 is no whole half percent", "ratio_to_half_percent", "571", -3, "unit.ratio", 0, ErrInexact},
		{"0.9512 is 9512 hundredths of a percent", "ratio_to_percent100ths", "9512", -4, "unit.ratio", 9512, nil},
		{"0.95125 is no whole hundredth of a percent", "ratio_to_percent100ths", "95125", -5, "unit.ratio", 0, ErrInexact},
		{"294.15 K is 21.00 °C", "kelvin_to_centicelsius", "29415", -2, "unit.kelvin", 2100, nil},
		{"0 K is -273.15 °C", "kelvin_to_centicelsius", "0", 0, "unit.kelvin", -27315, nil},
		{"294.155 K is no whole hundredth of a degree", "kelvin_to_centicelsius", "294155", -3, "unit.kelvin", 0, ErrInexact},
		{"0.0005 m3/s is 1.8 m3/h", "cubic_metre_per_second_to_tenth_cubic_metre_per_hour", "5", -4, "unit.cubic_metre_per_second", 18, nil},
		{"0.0001 m3/s is 0.36 m3/h", "cubic_metre_per_second_to_tenth_cubic_metre_per_hour", "1", -4, "unit.cubic_metre_per_second", 0, ErrInexact},
		{"150 kPa is 1500 tenths", "pascal_to_tenth_kilopascal", "15", 4, "unit.pascal", 1500, nil},
		{"150 Pa is no whole tenth of a kPa", "pascal_to_tenth_kilopascal", "150", 0, "unit.pascal", 0, ErrInexact},
		{"25 per second are 1500 per minute", "reciprocal_second_to_revolutions_per_minute", "25", 0, "unit.reciprocal_second", 1500, nil},
		{"0.01 per second is no whole number per minute", "reciprocal_second_to_revolutions_per_minute", "1", -2, "unit.reciprocal_second", 0, ErrInexact},
		{"0.455 is 9100 steps of 0.005 percent", "ratio_to_two_hundredths_of_a_percent", "455", -3, "unit.ratio", 9100, nil},
		{"0.00001 is no whole step of 0.005 percent", "ratio_to_two_hundredths_of_a_percent", "1", -5, "unit.ratio", 0, ErrInexact},
		{"900 s are 900 s", "second", "9", 2, "unit.second", 900, nil},
		{"25 W generated are -25 000 mW", "watt_to_negated_milliwatt", "25", 0, "unit.watt", -25000, nil},
		{"0 W generated are 0 mW", "watt_to_negated_milliwatt", "0", 0, "unit.watt", 0, nil},
		{"0.0005 W generated are no whole mW", "watt_to_negated_milliwatt", "5", -4, "unit.watt", 0, ErrInexact},
		{"49.98 Hz are 49 980 mHz", "hertz_to_millihertz", "4998", -2, "unit.hertz", 49980, nil},
		{"0.0001 Hz are no whole mHz", "hertz_to_millihertz", "1", -4, "unit.hertz", 0, ErrInexact},
		{"52.5 Ah are 52 500 mAh", "ampere_hour_to_milliampere_hour", "525", -1, "unit.ampere_hour", 52500, nil},
		{"0.0001 Ah are no whole mAh", "ampere_hour_to_milliampere_hour", "1", -4, "unit.ampere_hour", 0, ErrInexact},
		{"a count of 3 is 3", "count", "3", 0, "unit.one", 3, nil},
		{"a count of 3.5 is no whole number", "count", "35", -1, "unit.one", 0, ErrInexact},
		{"0.5 s is no whole second", "second", "5", -1, "unit.second", 0, ErrInexact},
		{"0 rad are 0 millidegrees", "radian_to_millidegree", "0", 0, "unit.radian", 0, nil},
		{"1 rad is no whole millidegree", "radian_to_millidegree", "1", 0, "unit.radian", 0, ErrInexact},
		{"0.0015 m/J are 5400 m/kWh", "metre_per_joule_to_metre_per_kilowatt_hour", "15", -4, "unit.metre_per_joule", 5400, nil},
		{"0.0000001 m/J is no whole m/kWh", "metre_per_joule_to_metre_per_kilowatt_hour", "1", -7, "unit.metre_per_joule", 0, ErrInexact},
		{"another unit", "watt_to_milliwatt", "1", 0, "unit.volt", 0, ErrKind},
		{"beyond 64 bits", "watt_to_milliwatt", "1", 18, "unit.watt", 0, ErrOutside},
		{"not a number", "watt_to_milliwatt", "1.5", 0, "unit.watt", 0, ErrNumber},
		{"exponent out of range", "watt_to_milliwatt", "1", 65, "unit.watt", 0, ErrNumber},
		{"no encoder", "", "1", 0, "unit.watt", 0, ErrEncoder},
	}
	covered := map[string]bool{}
	for _, tc := range cases {
		covered[tc.encoder] = true
		t.Run(tc.name, func(t *testing.T) {
			got, err := encode(composition.AttributeRow{Encoder: tc.encoder}, quantity(tc.coefficient, tc.exponent, tc.unit))
			if !errors.Is(err, tc.err) || (tc.err == nil && got != tc.want) {
				t.Fatalf("got %v, %v; want %d, %v", got, err, tc.want, tc.err)
			}
		})
	}
	for name := range quantityEncoders {
		if !covered[name] {
			t.Errorf("encoder %s has no vector", name)
		}
	}
}

func TestSymbolAndBooleanEncoders(t *testing.T) {
	row := composition.AttributeRow{Encoder: "symbol_to_enum", Symbols: map[string]uint64{"synthetic.mode.dc": 1, "synthetic.mode.ac": 2}}
	if got, err := encode(row, symbol("synthetic.mode", "ac", true)); err != nil || got != uint64(2) {
		t.Fatalf("ac = %v, %v", got, err)
	}
	for name, value := range map[string]semreg.Value{
		"another token":         symbol("synthetic.mode", "other", true),
		"another namespace":     symbol("synthetic.other", "ac", true),
		"an unknown native one": symbol("synthetic.mode", "ac", false),
	} {
		if got, err := encode(row, value); !errors.Is(err, ErrNoSymbol) {
			t.Errorf("%s = %v, %v", name, got, err)
		}
	}
	if _, err := encode(row, boolean(true)); !errors.Is(err, ErrKind) {
		t.Errorf("a boolean for a symbol: %v", err)
	}
	flag := composition.AttributeRow{Encoder: "boolean"}
	for _, want := range []bool{true, false} {
		if got, err := encode(flag, boolean(want)); err != nil || got != want {
			t.Errorf("%v = %v, %v", want, got, err)
		}
	}
	if _, err := encode(flag, symbol("synthetic.mode", "ac", true)); !errors.Is(err, ErrKind) {
		t.Errorf("a symbol for a boolean: %v", err)
	}
}
