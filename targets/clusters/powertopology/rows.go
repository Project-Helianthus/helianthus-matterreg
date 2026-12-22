package powertopology

import (
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// TreeRows returns the rows of a sensor that measures its own endpoint and the
// endpoints below it.
func TreeRows(part string) []composition.AttributeRow {
	return partrows.Cluster{Table: Table(), Features: []string{"TREE"}}.Rows(part)
}
