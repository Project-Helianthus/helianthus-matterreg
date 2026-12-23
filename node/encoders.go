package node

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// Encoders a profile row names. A quantity encoder takes the SI value of the
// fact to the integer of the Matter unit.
const (
	encoderWattToMilliwatt       = "watt_to_milliwatt"
	encoderVoltToMillivolt       = "volt_to_millivolt"
	encoderAmpereToMilliampere   = "ampere_to_milliampere"
	encoderJouleToMilliwattHour  = "joule_to_milliwatt_hour"
	encoderRatioToPercent        = "ratio_to_percent"
	encoderRatioToHalfPercent    = "ratio_to_half_percent"
	encoderRatioToPercent100ths  = "ratio_to_percent100ths"
	encoderKelvinToCentiCelsus   = "kelvin_to_centicelsius"
	encoderFlowToTenthCubicMetre = "cubic_metre_per_second_to_tenth_cubic_metre_per_hour"
	encoderPascalToTenthKPa      = "pascal_to_tenth_kilopascal"
	encoderPerSecondToRPM        = "reciprocal_second_to_revolutions_per_minute"
	encoderRatioToCapacity       = "ratio_to_two_hundredths_of_a_percent"
	encoderSecond                = "second"
	encoderSymbolToEnum          = "symbol_to_enum"
	encoderSymbolToBoolean       = "symbol_to_boolean"
	encoderSymbolsToBits         = "symbols_to_bits"
	encoderSymbolsToEntries      = "symbols_to_entries"
	encoderBoolean               = "boolean"
	encoderLocalMidnight         = "local_midnight"
	encoderObservationTime       = "observation_time"
	encoderWattToNegated         = "watt_to_negated_milliwatt"
	encoderHertzToMillihertz     = "hertz_to_millihertz"
	encoderAmpereHour            = "ampere_hour_to_milliampere_hour"
	encoderCount                 = "count"
	encoderText                  = "text"
	encoderEpochSecond           = "time_to_epoch_second"
	encoderRadianToMillidegree   = "radian_to_millidegree"
	encoderMetrePerJoule         = "metre_per_joule_to_metre_per_kilowatt_hour"
)

// Named reasons for a fact value that is not encoded. A value is rounded only
// where its row states the bounds of the rounding.
var (
	ErrEncoder  = errors.New("node: encoder is not known")
	ErrKind     = errors.New("node: value is not of the kind and unit the encoder takes")
	ErrNumber   = errors.New("node: value is not a decimal number")
	ErrInexact  = errors.New("node: value is not an exact integer of the Matter unit")
	ErrOutside  = errors.New("node: value is outside the 64-bit range")
	ErrNoSymbol = errors.New("node: symbol has no value in the enumeration")
	ErrBounds   = errors.New("node: value is outside the bounds of the attribute")
	ErrEntries  = errors.New("node: the list has too few or too many entries")
	ErrChoice   = errors.New("node: symbol is not one the resource lists")
	ErrTime     = errors.New("node: the observation has no usable time or time zone")
	ErrClock    = errors.New("node: the time is not on clock.utc or is outside the Matter epoch")
	ErrSign     = errors.New("node: the source states no direction for the sign of the value")
)

type quantityEncoder struct {
	unit           semreg.DefinitionID
	factor, offset *big.Rat
}

func scale(unit semreg.DefinitionID, numerator, denominator int64) quantityEncoder {
	return quantityEncoder{unit: unit, factor: big.NewRat(numerator, denominator), offset: new(big.Rat)}
}

// millidegreesPerRadian is 180000 divided by pi, with pi to 50 decimal places.
// No radian value is a whole number of millidegrees, so a row of an angle states
// the bounds of its rounding.
var millidegreesPerRadian = func() *big.Rat {
	pi, _ := new(big.Rat).SetString("3.14159265358979323846264338327950288419716939937510")
	return new(big.Rat).Quo(big.NewRat(180000, 1), pi)
}()

// quantityEncoders holds the scaling of each quantity encoder. A milliwatt-hour
// is 3.6 J and a kilowatt-hour 3600000 J. Flow is ten times the cubic metres per
// hour and pressure ten times the kilopascals.
var quantityEncoders = map[string]quantityEncoder{
	encoderWattToMilliwatt:       scale("unit.watt", 1000, 1),
	encoderVoltToMillivolt:       scale("unit.volt", 1000, 1),
	encoderAmpereToMilliampere:   scale("unit.ampere", 1000, 1),
	encoderJouleToMilliwattHour:  scale("unit.joule", 5, 18),
	encoderRatioToPercent:        scale("unit.ratio", 100, 1),
	encoderRatioToHalfPercent:    scale("unit.ratio", 200, 1),
	encoderRatioToPercent100ths:  scale("unit.ratio", 10000, 1),
	encoderKelvinToCentiCelsus:   {unit: "unit.kelvin", factor: big.NewRat(100, 1), offset: big.NewRat(-27315, 1)},
	encoderFlowToTenthCubicMetre: scale("unit.cubic_metre_per_second", 36000, 1),
	encoderPascalToTenthKPa:      scale("unit.pascal", 1, 100),
	encoderPerSecondToRPM:        scale("unit.reciprocal_second", 60, 1),
	encoderRatioToCapacity:       scale("unit.ratio", 20000, 1),
	encoderSecond:                scale("unit.second", 1, 1),
	encoderWattToNegated:         scale("unit.watt", -1000, 1),
	encoderHertzToMillihertz:     scale("unit.hertz", 1000, 1),
	encoderAmpereHour:            scale("unit.ampere_hour", 1000, 1),
	encoderCount:                 scale("unit.one", 1, 1),
	encoderRadianToMillidegree:   {unit: "unit.radian", factor: millidegreesPerRadian, offset: new(big.Rat)},
	// Metres for each kilowatt-hour are kilometres for each one, times 1000.
	encoderMetrePerJoule: scale("unit.metre_per_joule", 3600000, 1),
}

// encode converts the value of a SemReg fact to the integer, boolean or list the
// row's encoder gives. A value the encoding cannot represent is an error.
func encode(row composition.AttributeRow, value semreg.Value) (any, error) {
	if encoder, ok := quantityEncoders[row.Encoder]; ok {
		return encoder.encode(value, row.Round)
	}
	switch row.Encoder {
	case encoderSymbolToEnum, encoderSymbolToBoolean:
		if value.Kind != semreg.ValueSymbol || value.Symbol == nil {
			return nil, fmt.Errorf("%w: want a symbol", ErrKind)
		}
		number, err := numberOf(row, *value.Symbol)
		if err != nil || row.Encoder == encoderSymbolToEnum {
			return number, err
		}
		return number != 0, nil
	case encoderSymbolsToBits:
		return encodeBits(row, value)
	case encoderSymbolsToEntries:
		return encodeEntries(row, value)
	case encoderBoolean:
		if value.Kind != semreg.ValueBoolean || value.Boolean == nil {
			return nil, fmt.Errorf("%w: want a boolean", ErrKind)
		}
		return *value.Boolean, nil
	case encoderText:
		return encodeText(row, value)
	case encoderEpochSecond:
		return encodeEpoch(value)
	}
	return nil, fmt.Errorf("%w: %q", ErrEncoder, row.Encoder)
}

// encodeText returns a text whose number of bytes is inside the bounds of the row.
func encodeText(row composition.AttributeRow, value semreg.Value) (any, error) {
	if value.Kind != semreg.ValueText || value.Text == nil {
		return nil, fmt.Errorf("%w: want a text", ErrKind)
	}
	if size := int64(len(*value.Text)); row.Round != nil && (size < row.Round.Minimum || size > row.Round.Maximum) {
		return nil, fmt.Errorf("%w: %d to %d bytes", ErrBounds, row.Round.Minimum, row.Round.Maximum)
	}
	return *value.Text, nil
}

// encodeEpoch returns a time in seconds of the Matter epoch, the nearest one.
func encodeEpoch(value semreg.Value) (any, error) {
	if value.Kind != semreg.ValueTime || value.Time == nil {
		return nil, fmt.Errorf("%w: want a time", ErrKind)
	}
	nanoseconds, err := strconv.ParseInt(string(value.Time.UnixNanoseconds), 10, 64)
	if value.Time.ClockID != clockUTC || err != nil {
		return nil, ErrClock
	}
	return epochSeconds(roundToEven(big.NewRat(nanoseconds, int64(time.Second))).Int64())
}

// epochSeconds takes seconds of the Unix epoch to those of the Matter epoch.
func epochSeconds(unix int64) (any, error) {
	seconds := unix - matterEpoch.Unix()
	if seconds < 0 || seconds > math.MaxUint32 {
		return nil, ErrClock
	}
	return seconds, nil
}

// symbolName is the full name of a symbol. Its token is the last part of that
// name or the full name itself.
func symbolName(symbol semreg.Symbol) string {
	prefix := string(symbol.Namespace) + "."
	return prefix + strings.TrimPrefix(symbol.Token, prefix)
}

func numberOf(row composition.AttributeRow, symbol semreg.Symbol) (uint64, error) {
	name := symbolName(symbol)
	number, ok := row.Symbols[name]
	if !ok || !symbol.Known {
		return 0, fmt.Errorf("%w: %s", ErrNoSymbol, name)
	}
	return number, nil
}

func encodeBits(row composition.AttributeRow, value semreg.Value) (any, error) {
	if value.Kind != semreg.ValueSymbols {
		return nil, fmt.Errorf("%w: want a symbol set", ErrKind)
	}
	var bits uint64
	for _, symbol := range value.Symbols {
		number, err := numberOf(row, symbol)
		if err != nil {
			return nil, err
		}
		bits |= number
	}
	return bits, nil
}

func encodeEntries(row composition.AttributeRow, value semreg.Value) (any, error) {
	if value.Kind != semreg.ValueSymbols {
		return nil, fmt.Errorf("%w: want a symbol set", ErrKind)
	}
	held := make([]bool, len(row.Entries))
	for _, symbol := range value.Symbols {
		name := symbolName(symbol)
		entry := slices.IndexFunc(row.Entries, func(e composition.Entry) bool { return slices.Contains(e.Symbols, name) })
		if entry < 0 || !symbol.Known {
			return nil, fmt.Errorf("%w: %s", ErrNoSymbol, name)
		}
		held[entry] = true
	}
	list := []any{}
	for i, entry := range row.Entries {
		if held[i] {
			list = append(list, entry.Value)
		}
	}
	if len(list) < row.Minimum {
		return nil, fmt.Errorf("%w: %d, at least %d", ErrEntries, len(list), row.Minimum)
	}
	return list, nil
}

// roundToEven returns the integer nearest to n, the even one of two that are
// equally near.
func roundToEven(n *big.Rat) *big.Int {
	floor, rest := new(big.Int).DivMod(n.Num(), n.Denom(), new(big.Int))
	switch rest.Lsh(rest, 1).Cmp(n.Denom()) {
	case 1:
		floor.Add(floor, big.NewInt(1))
	case 0:
		floor.Add(floor, new(big.Int).And(floor, big.NewInt(1)))
	}
	return floor
}

func (e quantityEncoder) encode(value semreg.Value, round *composition.Range) (any, error) {
	if value.Kind != semreg.ValueQuantity || value.Quantity == nil || value.Quantity.Unit != e.unit {
		return nil, fmt.Errorf("%w: want a quantity in %s", ErrKind, e.unit)
	}
	number, err := decimal(value.Quantity.Number)
	if err != nil {
		return nil, err
	}
	number.Mul(number, e.factor)
	number.Add(number, e.offset)
	if round != nil {
		step := roundToEven(number)
		if !step.IsInt64() || step.Int64() < round.Minimum || step.Int64() > round.Maximum {
			return nil, fmt.Errorf("%w: %d to %d", ErrBounds, round.Minimum, round.Maximum)
		}
		return step.Int64(), nil
	}
	switch {
	case !number.IsInt():
		return nil, ErrInexact
	case !number.Num().IsInt64():
		return nil, ErrOutside
	}
	return number.Num().Int64(), nil
}

func decimal(n semreg.Decimal) (*big.Rat, error) {
	coefficient, ok := new(big.Int).SetString(n.Coefficient, 10)
	if !ok {
		return nil, fmt.Errorf("%w: coefficient", ErrNumber)
	}
	exponent := int64(n.Exponent10)
	if exponent > 64 || exponent < -64 {
		return nil, fmt.Errorf("%w: exponent", ErrNumber)
	}
	power := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(max(exponent, -exponent)), nil))
	number := new(big.Rat).SetInt(coefficient)
	if exponent >= 0 {
		return number.Mul(number, power), nil
	}
	return number.Quo(number, power), nil
}
