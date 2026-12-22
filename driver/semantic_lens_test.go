package driver

import (
	"encoding/json"
	"slices"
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
	cfg := configured.(*instance).cfg
	names := []string{string(cfg.Lens.Lens)}
	for _, request := range append([]graph.LensRequest{cfg.Lens}, cfg.Join...) {
		lens, err := graph.RetrieveLens(store, catalog, request, evaluation)
		if err != nil {
			t.Fatalf("%s: %v", request.Lens, err)
		}
		if len(lens.Resources) != 0 {
			t.Fatalf("%s: empty site returned %d resources", request.Lens, len(lens.Resources))
		}
	}
	for _, request := range cfg.Join {
		names = append(names, string(request.Lens))
	}
	if want := []string{"lens.installation_hierarchy", "lens.thermal", "lens.provenance"}; !slices.Equal(names, want) {
		t.Fatalf("lenses %v, want %v", names, want)
	}
}
