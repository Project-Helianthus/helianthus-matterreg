package driver

import (
	"encoding/json"
	"testing"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	semdriver "github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"
)

func TestFactoryLensReadsAnEmptySemRegSite(t *testing.T) {
	ctx := t.Context()
	options, err := json.Marshal(Options{EndpointStore: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	factory := NewFactory()
	plans, err := factory.Plan(semdriver.Config{
		Instance: string(DefaultInstance), Enabled: true, Options: options,
	})
	if err != nil || len(plans) != 1 {
		t.Fatalf("plan = %v, %v", plans, err)
	}
	configured, err := factory.Construct(ctx, plans[0])
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := graph.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	cut, err := graph.AssembleCut(nil, catalog, graph.CutComplete)
	if err != nil {
		t.Fatal(err)
	}
	store := graph.NewCutStore(nil)
	if err := store.Retain(cut, nil, catalog); err != nil {
		t.Fatal(err)
	}
	evaluation := semreg.EvaluationContext{
		EvaluatedAt:       semreg.TimePoint{UnixNanoseconds: "130", ClockID: "clock.utc", UncertaintyNS: "0"},
		EvaluateMonotonic: semreg.MonotonicPoint{ClockEpochID: "clock:cut", Nanoseconds: "20"},
	}
	lens, err := graph.RetrieveLens(store, catalog, configured.(*instance).cfg.Lens, evaluation)
	if err != nil {
		t.Fatal(err)
	}
	if len(lens.Resources) != 0 {
		t.Fatalf("empty site returned %d resources", len(lens.Resources))
	}
}
