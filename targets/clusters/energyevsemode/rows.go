package energyevsemode

import (
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// Rows returns the rows of a charger at part. No fact names the modes of a
// charger in a published format, nor says that it follows charging targets, so
// both attributes are declared.
func Rows(part string) []composition.AttributeRow {
	mode := func(number int, label string, tag int) map[string]any {
		return map[string]any{"Label": label, "Mode": number, "ModeTags": []any{map[string]any{"Value": tag}}}
	}
	return partrows.Cluster{Table: Table()}.State(part,
		partrows.Declared(0x0000, []any{mode(0, "Manual", 16384), mode(1, "Time of use", 16385)}),
		partrows.Declared(0x0001, 0),
	)
}
