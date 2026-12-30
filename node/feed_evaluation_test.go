package node

import (
	"context"
	"strings"
	"testing"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

func evaluatedObservation(subject string) graph.LensFact {
	fact := stated(subject, "storage.state.soc", quantity("645", -3, "unit.ratio"))
	fact.Candidates[0].Key = fact.Key
	fact.Candidates[0].Quality.Freshness = semreg.FreshnessUnknown
	fact.Candidates[0].Revision = "7"
	fact.Evaluation[0].CandidateRevision = "7"
	return fact
}

func TestCurrentCandidateRequiresItsExactUsableEvaluation(t *testing.T) {
	for name, change := range map[string]func(*graph.LensFact){
		"current":                func(*graph.LensFact) {},
		"missing evaluation":     func(f *graph.LensFact) { f.Evaluation = nil },
		"missing value":          func(f *graph.LensFact) { f.Candidates[0].Value = nil },
		"different candidate ID": func(f *graph.LensFact) { f.Evaluation[0].CandidateID = "candidate:other" },
		"different revision":     func(f *graph.LensFact) { f.Evaluation[0].CandidateRevision = "6" },
		"missing revision":       func(f *graph.LensFact) { f.Evaluation[0].CandidateRevision = "" },
		"duplicate evaluation":   func(f *graph.LensFact) { f.Evaluation = append(f.Evaluation, f.Evaluation[0]) },
		"contradictory evaluation": func(f *graph.LensFact) {
			other := f.Evaluation[0]
			other.Freshness = semreg.FreshnessStale
			f.Evaluation = append(f.Evaluation, other)
		},
		"stale":                func(f *graph.LensFact) { f.Evaluation[0].Freshness = semreg.FreshnessStale },
		"expired":              func(f *graph.LensFact) { f.Evaluation[0].Freshness = semreg.FreshnessExpired },
		"unknown":              func(f *graph.LensFact) { f.Evaluation[0].Freshness = semreg.FreshnessUnknown },
		"degraded":             func(f *graph.LensFact) { f.Evaluation[0].EffectiveAvailability = semreg.AvailabilityDegraded },
		"unavailable":          func(f *graph.LensFact) { f.Evaluation[0].EffectiveAvailability = semreg.AvailabilityUnavailable },
		"withdrawn":            func(f *graph.LensFact) { f.Evaluation[0].EffectiveAvailability = semreg.AvailabilityWithdrawn },
		"inferred":             func(f *graph.LensFact) { f.Candidates[0].Quality.Assertion = semreg.AssertionInferred },
		"unqualified":          func(f *graph.LensFact) { f.Candidates[0].Quality.Qualification = semreg.QualificationCandidate },
		"unpromoted":           func(f *graph.LensFact) { f.Candidates[0].Quality.Promotion = semreg.PromotionUnpromoted },
		"invalid":              func(f *graph.LensFact) { f.Candidates[0].Quality.Validity = semreg.ValiditySuspect },
		"unavailable by owner": func(f *graph.LensFact) { f.Candidates[0].Quality.Availability = semreg.AvailabilityUnavailable },
		"withdrawn by owner":   func(f *graph.LensFact) { f.Candidates[0].Quality.Availability = semreg.AvailabilityWithdrawn },
		"open conflict":        func(f *graph.LensFact) { f.Conflicts = []semreg.Conflict{{State: semreg.ConflictOpen}} },
	} {
		t.Run(name, func(t *testing.T) {
			fact := evaluatedObservation("pack-a")
			change(&fact)
			candidate, ok := currentCandidate([]graph.LensFact{fact})
			if ok != (name == "current") {
				t.Fatalf("currentCandidate accepted=%t", ok)
			}
			if ok && (candidate.Quality.Freshness != semreg.FreshnessUnknown || candidate.Value != fact.Candidates[0].Value) {
				t.Fatalf("selected candidate was rewritten: %+v", candidate)
			}
		})
	}
}

func TestCurrentCandidateKeepsOtherCandidatesInTheDecision(t *testing.T) {
	fact := evaluatedObservation("pack-a")
	other, evaluation := fact.Candidates[0], fact.Evaluation[0]
	other.CandidateID, other.Quality.Freshness = "candidate:other", semreg.FreshnessFresh
	evaluation.CandidateID = other.CandidateID
	fact.Candidates = append(fact.Candidates, other)
	fact.Evaluation = append(fact.Evaluation, evaluation)
	if _, ok := currentCandidate([]graph.LensFact{fact}); ok {
		t.Fatal("accepted two current candidates")
	}
	fact.Evaluation[0].Freshness = semreg.FreshnessStale
	if got, ok := currentCandidate([]graph.LensFact{fact}); !ok || got.CandidateID != other.CandidateID {
		t.Fatalf("selected %s, accepted=%t, want %s", got.CandidateID, ok, other.CandidateID)
	}
}

func TestCurrentCandidateDoesNotBorrowASecondSubjectsEvaluation(t *testing.T) {
	first, second := evaluatedObservation("pack-a"), evaluatedObservation("pack-b")
	first.Evaluation, second.Candidates = nil, nil
	if _, ok := currentCandidate([]graph.LensFact{first, second}); ok {
		t.Fatal("borrowed an evaluation with the same candidate ID and revision from a second subject")
	}
}

func TestJoinedLensesDoNotHideAContradictoryEvaluation(t *testing.T) {
	first, second := evaluatedObservation("pack-a"), evaluatedObservation("pack-a")
	second.Evaluation[0].Freshness = semreg.FreshnessStale
	for _, order := range [][2]graph.LensFact{{first, second}, {second, first}} {
		joined := joinFacts([]graph.LensFact{order[0]}, []graph.LensFact{order[1]})
		if _, ok := currentCandidate(joined); ok {
			t.Fatal("accepted a candidate whose evaluations disagree")
		}
	}
	if _, ok := currentCandidate([]graph.LensFact{first}); !ok {
		t.Fatal("joining facts changed the original lens")
	}
}

type evaluationPages struct {
	driver.SemanticInput
	pages [2]graph.LensResult
}

func (input evaluationPages) RetrieveLens(_ context.Context, _ graph.CutRef, request graph.LensRequest) (graph.LensResult, error) {
	if request.PageToken == "" {
		return input.pages[0], nil
	}
	return input.pages[1], nil
}

func TestReadLensRequiresSelectedCutOnEveryPage(t *testing.T) {
	ref := graph.CutRef{CutID: "cut.selected"}
	next := "next"
	pages := evaluationPages{pages: [2]graph.LensResult{{Cut: ref, NextPage: &next}, {Cut: ref, Facts: []graph.LensFact{evaluatedObservation("pack-a")}}}}
	got, err := readLens(t.Context(), pages, ref, graph.LensRequest{})
	if err != nil || len(got.Facts) != 1 {
		t.Fatalf("same-cut pages returned %d facts, error %v", len(got.Facts), err)
	}
	for i := range pages.pages {
		wrong := pages
		wrong.pages[i].Cut.CutID = "cut.other"
		got, err := readLens(t.Context(), wrong, ref, graph.LensRequest{})
		if err == nil || !strings.Contains(err.Error(), "cut") || len(got.Facts) != 0 {
			t.Errorf("different cut on page %d returned %d facts, error %v", i+1, len(got.Facts), err)
		}
	}
}

func TestCommandObservationStillRequiresPublicationFreshness(t *testing.T) {
	const kind = "resource.battery_pack"
	row := composition.AttributeRow{
		Origin: composition.OriginSemreg, Element: "storage.state.soc", Encoder: "ratio_to_half_percent",
		ClusterID: 0x002F, AttributeID: 0x0C,
	}
	bridge := Bridge{profiles: map[string]composition.Profile{kind: {Attributes: []composition.AttributeRow{row}}}}
	ref := graph.CutRef{CutID: "cut.selected"}
	fact := evaluatedObservation("pack-a")
	result := graph.LensResult{
		Cut: ref, Facts: []graph.LensFact{fact},
		Resources: []graph.LensResource{{Resource: semreg.Resource{ResourceID: fact.Subject, Kind: kind}}},
	}
	input := evaluationPages{pages: [2]graph.LensResult{result}}
	ctx := t.Context()
	check := func(resources []Resource, err error, want bool) {
		t.Helper()
		if err != nil || len(resources) != 1 {
			t.Fatalf("got %d resources, error %v", len(resources), err)
		}
		_, value := resources[0].Values[selectorOf("", row)]
		_, observed := resources[0].facts.value(row.Element)
		if value != want || observed != want {
			t.Fatalf("projected=%t observed=%t, want %t for both", value, observed, want)
		}
	}
	resources, err := bridge.readResources(ctx, input, ref, nil)
	check(resources, err, false)
	resources, err = bridge.readCutResources(ctx, input, ref, nil, false)
	check(resources, err, true)
	fact.Candidates[0].Quality.Freshness = semreg.FreshnessFresh
	resources, err = bridge.readResources(ctx, input, ref, nil)
	check(resources, err, true)
}
