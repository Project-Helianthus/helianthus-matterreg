package electricalsensor

import (
	"reflect"
	"testing"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// Mutations caught: the energy server left out of the sensor of the whole
// connection or added to that of a phase, a phase of another kind, the path to
// the phases shortened, a phase served without its number.
func TestTheGeometryOfAGridConnection(t *testing.T) {
	if !reflect.DeepEqual(ConnectionKinds(), []string{"resource.grid_connection"}) {
		t.Fatalf("kinds %v", ConnectionKinds())
	}
	clusters := func(rows []composition.AttributeRow, part string) map[uint32]bool {
		out, ordinal := map[uint32]bool{}, false
		for _, row := range rows {
			if row.PartKey != part {
				t.Errorf("%s sits at %q, want %q", row.ReportName(), row.PartKey, part)
			}
			out[row.ClusterID] = true
			ordinal = ordinal || row.Origin == composition.OriginOrdinal
		}
		if !ordinal {
			t.Errorf("%q has no number among its kind", part)
		}
		return out
	}
	if got := clusters(ConnectionRows(), ""); !reflect.DeepEqual(got, map[uint32]bool{0x001D: true, 0x0090: true, 0x0091: true, 0x009C: true}) {
		t.Errorf("clusters of the connection %v", got)
	}
	parts := ConnectionParts()
	if len(parts) != 1 || parts[0].Role != RolePhase || parts[0].DeviceTypeID != DeviceTypeID || parts[0].Count != 1 || len(parts[0].Children) != 0 {
		t.Fatalf("parts %+v", parts)
	}
	if got := clusters(parts[0].Attributes, RolePhase); !reflect.DeepEqual(got, map[uint32]bool{0x001D: true, 0x0090: true, 0x009C: true}) {
		t.Errorf("clusters of a phase %v", got)
	}
	want := &composition.Each{Kind: "resource.phase", Path: []composition.Hop{
		{Relation: "infrastructure.relation.grid_connection_feeder"}, {Relation: "infrastructure.relation.feeder_circuit"},
		{Relation: "infrastructure.relation.circuit_phase"},
	}}
	if !reflect.DeepEqual(parts[0].Each, want) {
		t.Errorf("a phase for each of %+v", parts[0].Each)
	}
}

func TestTheMeterOfAConnectionIsADeclaredLoss(t *testing.T) {
	folds := ConnectionFolds()
	if len(folds) != 1 || folds[0].Name != "meter" || folds[0].Kind != "identity" || !folds[0].Declared || folds[0].Description == "" ||
		!reflect.DeepEqual(folds[0].SourceItems, []string{"infrastructure.dimension.meter"}) {
		t.Fatalf("folds %#v", folds)
	}
}
