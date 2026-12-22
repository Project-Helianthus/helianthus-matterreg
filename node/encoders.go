package node

import (
	"errors"
	"fmt"
	"math/big"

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
	encoderSymbolToEnum          = "symbol_to_enum"
	encoderBoolean               = "boolean"
)

// Named reasons for a fact value that is not encoded. Nothing is rounded.
var (
	ErrEncoder  = errors.New("node: encoder is not known")
	ErrKind     = errors.New("node: value is not of the kind and unit the encoder takes")
	ErrNumber   = errors.New("node: value is not a decimal number")
	ErrInexact  = errors.New("node: value is not an exact integer of the Matter unit")
	ErrOutside  = errors.New("node: value is outside the 64-bit range")
	ErrNoSymbol = errors.New("node: symbol has no value in the enumeration")
)

type quantityEncoder struct {
	unit           semreg.DefinitionID
	factor, offset *big.Rat
}

func scale(unit semreg.DefinitionID, numerator, denominator int64) quantityEncoder {
	return quantityEncoder{unit: unit, factor: big.NewRat(numerator, denominator), offset: new(big.Rat)}
}

// quantityEncoders holds the scaling of each quantity encoder. A milliwatt-hour
// is 3.6 J. Flow is ten times the cubic metres per hour and pressure ten times
// the kilopascals.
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
}

// encode converts the value of a SemReg fact to the integer or boolean the row's
// encoder gives. A value the encoding cannot represent exactly is an error.
func encode(row composition.AttributeRow, value semreg.Value) (any, error) {
	if encoder, ok := quantityEncoders[row.Encoder]; ok {
		return encoder.encode(value)
	}
	switch row.Encoder {
	case encoderSymbolToEnum:
		if value.Kind != semreg.ValueSymbol || value.Symbol == nil {
			return nil, fmt.Errorf("%w: want a symbol", ErrKind)
		}
		name := string(value.Symbol.Namespace) + "." + value.Symbol.Token
		number, ok := row.Symbols[name]
		if !ok || !value.Symbol.Known {
			return nil, fmt.Errorf("%w: %s", ErrNoSymbol, name)
		}
		return number, nil
	case encoderBoolean:
		if value.Kind != semreg.ValueBoolean || value.Boolean == nil {
			return nil, fmt.Errorf("%w: want a boolean", ErrKind)
		}
		return *value.Boolean, nil
	}
	return nil, fmt.Errorf("%w: %q", ErrEncoder, row.Encoder)
}

func (e quantityEncoder) encode(value semreg.Value) (any, error) {
	if value.Kind != semreg.ValueQuantity || value.Quantity == nil || value.Quantity.Unit != e.unit {
		return nil, fmt.Errorf("%w: want a quantity in %s", ErrKind, e.unit)
	}
	coefficient, ok := new(big.Int).SetString(value.Quantity.Number.Coefficient, 10)
	if !ok {
		return nil, fmt.Errorf("%w: coefficient", ErrNumber)
	}
	exponent := int64(value.Quantity.Number.Exponent10)
	if exponent > 64 || exponent < -64 {
		return nil, fmt.Errorf("%w: exponent", ErrNumber)
	}
	power := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(max(exponent, -exponent)), nil))
	number := new(big.Rat).SetInt(coefficient)
	if exponent >= 0 {
		number.Mul(number, power)
	} else {
		number.Quo(number, power)
	}
	number.Mul(number, e.factor)
	number.Add(number, e.offset)
	switch {
	case !number.IsInt():
		return nil, ErrInexact
	case !number.Num().IsInt64():
		return nil, ErrOutside
	}
	return number.Num().Int64(), nil
}
