package electricalenergymeasurement

import (
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

const (
	electricalEnergy uint16 = 14
	symbol                  = "electrical_energy"

	attrAccuracy uint32 = 0x0000
	// Imported and Exported are the running totals.
	Imported uint32 = 0x0001
	Exported uint32 = 0x0002
)

// Rows returns the rows of a sensor of running totals at part. Features are the
// directions it has, and totals the rows of their values.
func Rows(part string, features []string, accuracy partrows.Accuracy, totals ...composition.AttributeRow) []composition.AttributeRow {
	rows := []composition.AttributeRow{partrows.Declared(attrAccuracy, partrows.Widest(electricalEnergy, 0))}
	if accuracy.Prefix != "" {
		rows[0] = composition.AttributeRow{AttributeID: attrAccuracy, Origin: composition.OriginFields}
		rows = append(rows, accuracy.Members(attrAccuracy, "", electricalEnergy, symbol, 0)...)
	}
	return partrows.Cluster{Table: Table(), Features: append([]string{"CUME"}, features...)}.State(part, append(rows, totals...)...)
}

// Total returns the rows of a running total: the energy and the time of its
// observation. It is null without a value or without a time on clock.utc.
func Total(attribute uint32, of partrows.Subject, element string) []composition.AttributeRow {
	energy := of.Rounded(attribute, element, "joule_to_milliwatt_hour", 0, partrows.Limit)
	energy.Field = "Energy"
	end := of.Fact(attribute, element, "observation_time")
	end.Field = "EndTimestamp"
	return []composition.AttributeRow{
		{AttributeID: attribute, Origin: composition.OriginFields, Absent: composition.AbsentNull}, energy, end,
	}
}
