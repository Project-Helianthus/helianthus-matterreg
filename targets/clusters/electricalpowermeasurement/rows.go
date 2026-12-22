package electricalpowermeasurement

import (
	"fmt"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// Types an electrical sensor states an accuracy of.
const (
	Voltage       uint16 = 1
	ActiveCurrent uint16 = 2
	ActivePower   uint16 = 5
	Frequency     uint16 = 11
)

// Sensor is one electrical sensor: the kind of its current, the measurement
// types of its Accuracy list in their order, the source of their figures and the
// rows of its values.
type Sensor struct {
	Direct   bool
	Types    []uint16
	Accuracy partrows.Accuracy
	Values   []composition.AttributeRow
}

// Rows returns the rows of the sensor at part. A list whose figures have no
// source is declared as a whole.
func (s Sensor) Rows(part string) []composition.AttributeRow {
	mode, feature := 2, "ALTC"
	if s.Direct {
		mode, feature = 1, "DIRC"
	}
	rows := []composition.AttributeRow{partrows.Declared(0x0000, mode), partrows.Declared(0x0001, len(s.Types))}
	if s.Accuracy.Prefix == "" {
		list := make([]any, len(s.Types))
		for i, id := range s.Types {
			list[i] = partrows.Widest(id, -partrows.Limit)
		}
		rows = append(rows, partrows.Declared(0x0002, list))
	} else {
		rows = append(rows, composition.AttributeRow{AttributeID: 0x0002, Origin: composition.OriginFields})
		for i, id := range s.Types {
			rows = append(rows, s.Accuracy.Members(0x0002, fmt.Sprintf("[%d].", i), id, symbolOf(id), -partrows.Limit)...)
		}
	}
	return partrows.Cluster{Table: Table(), Features: []string{feature}}.State(part, append(rows, s.Values...)...)
}

func symbolOf(id uint16) string {
	for _, t := range MeasurementTypes() {
		if t.ID == id {
			return t.Symbol
		}
	}
	panic(fmt.Sprintf("electrical power measurement: no measurement type %d", id))
}

// value is the row of a measured value that is null where it is not published.
func value(of partrows.Subject, attribute uint32, element, encoder string) composition.AttributeRow {
	return partrows.OrNull(of.Rounded(attribute, element, encoder, -partrows.Limit, partrows.Limit))
}

// VoltageOf is the row of Voltage.
func VoltageOf(of partrows.Subject, element string) composition.AttributeRow {
	return value(of, 0x0004, element, "volt_to_millivolt")
}

// CurrentOf is the row of ActiveCurrent.
func CurrentOf(of partrows.Subject, element string) composition.AttributeRow {
	return value(of, 0x0005, element, "ampere_to_milliampere")
}

// PowerOf is the row of ActivePower.
func PowerOf(of partrows.Subject, element string) composition.AttributeRow {
	return value(of, 0x0008, element, "watt_to_milliwatt")
}

// GeneratedPowerOf is the row of ActivePower fed by a power that is generated and
// never negative.
func GeneratedPowerOf(of partrows.Subject, element string) composition.AttributeRow {
	return value(of, 0x0008, element, "watt_to_negated_milliwatt")
}

// FrequencyOf is the row of Frequency.
func FrequencyOf(of partrows.Subject, element string) composition.AttributeRow {
	return partrows.OrNull(of.Rounded(0x000E, element, "hertz_to_millihertz", 0, 1000000))
}

// Signed gives a row the sign rule of its value: import are the relations whose
// direction enters the device, export those whose direction leaves it.
func Signed(row composition.AttributeRow, imports []string, exports ...string) composition.AttributeRow {
	row.Sign = &composition.Sign{Import: imports, Export: exports}
	return row
}
