package node

import (
	"errors"
	"fmt"
	"testing"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/catalog"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/heatpump"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

const (
	flowElement        = "thermal.measurement.heat_generator_flow_temperature"
	generatorDimension = "thermal.dimension.heat_generator"
)

// shippedProfiles are the profiles of the catalog by resource kind.
func shippedProfiles(t *testing.T) map[string]composition.Profile {
	t.Helper()
	source, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]composition.Profile{}
	for _, profile := range source.Profiles() {
		out[profile.Kind] = profile
	}
	return out
}

func shippedFlowRow(t *testing.T) composition.AttributeRow {
	t.Helper()
	for _, part := range shippedProfiles(t)["resource.heat_generator"].Parts {
		if row, ok := measuredRow(part); ok {
			return row
		}
	}
	t.Fatal("the heat generator has no Measured part")
	return composition.AttributeRow{}
}

// thermalFact is a usable thermal fact whose one dimension names the subject.
func thermalFact(subject, element, dimension, hundredthsOfKelvin string) graph.LensFact {
	fact := stated(subject, element, kelvin(hundredthsOfKelvin))
	fact.Key.PackID = "helianthus.pack.thermal"
	fact.Key.Dimensions = []semreg.Dimension{{ID: semreg.DefinitionID(dimension), Value: plainText(subject)}}
	return fact
}

func flowFact(subject, hundredthsOfKelvin string) graph.LensFact {
	return thermalFact(subject, flowElement, generatorDimension, hundredthsOfKelvin)
}

// The expected numbers are K x 100 - 27315 to the nearest integer, a tie to the
// even one. Mutations caught: another factor or offset, a tie away from zero,
// truncation, a clamp at either bound and a value taken in another unit.
func TestTheFlowTemperatureIsTheNearestHundredthOfADegree(t *testing.T) {
	row := shippedFlowRow(t)
	for name, tc := range map[string]struct {
		value semreg.Value
		want  int64
		err   error
	}{
		"exact":                     {quantity("31815", -2, "unit.kelvin"), 4500, nil},
		"whole kelvin":              {quantity("318", 0, "unit.kelvin"), 4485, nil},
		"below the freezing point":  {quantity("26315", -2, "unit.kelvin"), -1000, nil},
		"below a half step":         {quantity("3181549", -4, "unit.kelvin"), 4500, nil},
		"tie to the even one below": {quantity("318155", -3, "unit.kelvin"), 4500, nil},
		"tie to the even one above": {quantity("318165", -3, "unit.kelvin"), 4502, nil},
		"negative tie":              {quantity("263145", -3, "unit.kelvin"), -1000, nil},
		"a sixteenth of a degree":   {quantity("3182125", -4, "unit.kelvin"), 4506, nil},
		"lowest pack value":         {quantity("17315", -2, "unit.kelvin"), -10000, nil},
		"highest pack value":        {quantity("47315", -2, "unit.kelvin"), 20000, nil},
		"lowest":                    {quantity("0", 0, "unit.kelvin"), -27315, nil},
		"highest":                   {quantity("60082", -2, "unit.kelvin"), 32767, nil},
		"below the lowest":          {quantity("-6", -3, "unit.kelvin"), 0, ErrBounds},
		"above the highest":         {quantity("600825", -3, "unit.kelvin"), 0, ErrBounds},
		"another unit":              {quantity("45", 0, "unit.celsius"), 0, ErrKind},
		"no quantity":               {plainText("318.15"), 0, ErrKind},
		"no number":                 {quantity("x", 0, "unit.kelvin"), 0, ErrNumber},
	} {
		got, err := encode(row, tc.value)
		if !errors.Is(err, tc.err) || (tc.err == nil && got != tc.want) {
			t.Errorf("%s: %v, %v; want %d, %v", name, got, err, tc.want, tc.err)
		}
	}
}

// Mutations caught: a missing sample taken as a withdrawal, a withdrawal taken as
// a missing sample, and a refused input taken as either.
func TestWhatACutSaysOfAMeasurement(t *testing.T) {
	second := func(edit func(*semreg.FactCandidate, *semreg.EvaluatedFact)) func(*graph.LensFact) {
		return func(f *graph.LensFact) {
			candidate, evaluation := f.Candidates[0], f.Evaluation[0]
			candidate.CandidateID, evaluation.CandidateID = "candidate.other", "candidate.other"
			edit(&candidate, &evaluation)
			f.Candidates, f.Evaluation = append(f.Candidates, candidate), append(f.Evaluation, evaluation)
		}
	}
	withdraw := func(c *semreg.FactCandidate, e *semreg.EvaluatedFact) {
		c.Value, c.Quality.Availability, e.EffectiveAvailability = nil, semreg.AvailabilityWithdrawn, semreg.AvailabilityWithdrawn
	}
	for name, tc := range map[string]struct {
		edit func(*graph.LensFact)
		want measurement
	}{
		"current":              {func(*graph.LensFact) {}, measurementUsable},
		"no candidate":         {func(f *graph.LensFact) { f.Candidates, f.Evaluation = nil, nil }, measurementMissing},
		"stale":                {func(f *graph.LensFact) { f.Evaluation[0].Freshness = semreg.FreshnessStale }, measurementMissing},
		"expired":              {func(f *graph.LensFact) { f.Evaluation[0].Freshness = semreg.FreshnessExpired }, measurementMissing},
		"unavailable":          {func(f *graph.LensFact) { f.Evaluation[0].EffectiveAvailability = semreg.AvailabilityUnavailable }, measurementMissing},
		"not observed":         {func(f *graph.LensFact) { f.Candidates[0].Quality.Assertion = semreg.AssertionInferred }, measurementMissing},
		"withdrawn":            {func(f *graph.LensFact) { withdraw(&f.Candidates[0], &f.Evaluation[0]) }, measurementWithdrawn},
		"one of two withdrawn": {second(withdraw), measurementUsable},
		"withdrawn beside an expired one": {func(f *graph.LensFact) {
			f.Evaluation[0].Freshness = semreg.FreshnessExpired
			second(withdraw)(f)
		}, measurementMissing},
		"two current": {second(func(*semreg.FactCandidate, *semreg.EvaluatedFact) {}), measurementRefused},
		"conflict":    {func(f *graph.LensFact) { f.Conflicts = []semreg.Conflict{{State: semreg.ConflictOpen}} }, measurementRefused},
		"suspect":     {func(f *graph.LensFact) { f.Candidates[0].Quality.Validity = semreg.ValiditySuspect }, measurementRefused},
		"bad":         {func(f *graph.LensFact) { f.Candidates[0].Quality.Validity = semreg.ValidityBad }, measurementRefused},
		"expired suspect": {func(f *graph.LensFact) {
			f.Candidates[0].Quality.Validity, f.Evaluation[0].Freshness = semreg.ValiditySuspect, semreg.FreshnessExpired
		}, measurementMissing},
		"stale bad": {func(f *graph.LensFact) {
			f.Candidates[0].Quality.Validity, f.Evaluation[0].Freshness = semreg.ValidityBad, semreg.FreshnessStale
		}, measurementMissing},
		"not evaluated": {func(f *graph.LensFact) { f.Evaluation = nil }, measurementRefused},
		"evaluated twice": {func(f *graph.LensFact) {
			f.Evaluation = append(f.Evaluation, f.Evaluation[0])
		}, measurementRefused},
		"another revision": {func(f *graph.LensFact) { f.Evaluation[0].CandidateRevision = "9" }, measurementRefused},
		"withdrawn at another revision": {func(f *graph.LensFact) {
			withdraw(&f.Candidates[0], &f.Evaluation[0])
			f.Evaluation[0].CandidateRevision = "9"
		}, measurementRefused},
		"current beside a suspect one": {second(func(c *semreg.FactCandidate, _ *semreg.EvaluatedFact) { c.Quality.Validity = semreg.ValiditySuspect }), measurementRefused},
		"current beside a bad one":     {second(func(c *semreg.FactCandidate, _ *semreg.EvaluatedFact) { c.Quality.Validity = semreg.ValidityBad }), measurementRefused},
		"current beside an expired suspect one": {second(func(c *semreg.FactCandidate, e *semreg.EvaluatedFact) {
			c.Quality.Validity, e.Freshness = semreg.ValiditySuspect, semreg.FreshnessExpired
		}), measurementUsable},
		"current beside a suspect one that is not qualified": {second(func(c *semreg.FactCandidate, _ *semreg.EvaluatedFact) {
			c.Quality.Validity, c.Quality.Qualification = semreg.ValiditySuspect, semreg.QualificationCandidate
		}), measurementUsable},
		"current beside one at another revision": {second(func(_ *semreg.FactCandidate, e *semreg.EvaluatedFact) { e.CandidateRevision = "9" }), measurementRefused},
		"current beside one not evaluated": {func(f *graph.LensFact) {
			second(func(*semreg.FactCandidate, *semreg.EvaluatedFact) {})(f)
			f.Evaluation = f.Evaluation[:1]
		}, measurementRefused},
	} {
		fact := flowFact("generator-a", "31815")
		tc.edit(&fact)
		if got, _ := measured([]graph.LensFact{fact}, sourcePath{}); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
	if got, _ := measured(nil, sourcePath{}); got != measurementMissing {
		t.Errorf("no fact: %d", got)
	}
	if got, _ := measured([]graph.LensFact{flowFact("generator-a", "31815"), flowFact("generator-a", "31815")}, sourcePath{}); got != measurementRefused {
		t.Errorf("two facts: %d", got)
	}
}

// The path of the last usable value decides what a withdrawal says. Mutations
// caught: a candidate of another path that prevents the end, a withdrawal of
// another path that makes one, and one withdrawn sample of a path taken as the
// withdrawal of a path that still has another.
func TestTheLastPathDecidesAWithdrawal(t *testing.T) {
	own := sourcePath{asset: "asset.synthetic", source: "source:a", epoch: "epoch:a", generation: "1", binding: "binding:a"}
	other := sourcePath{asset: "asset.synthetic", source: "source:b", epoch: "epoch:b", generation: "1", binding: "binding:b"}
	type sample struct {
		on        sourcePath
		withdrawn bool
	}
	for name, tc := range map[string]struct {
		samples []sample
		want    measurement
	}{
		"withdrawn on the last path":                                 {[]sample{{own, true}}, measurementWithdrawn},
		"withdrawn on the last path, expired on another":             {[]sample{{own, true}, {other, false}}, measurementWithdrawn},
		"expired on another path, withdrawn on the last":             {[]sample{{other, false}, {own, true}}, measurementWithdrawn},
		"withdrawn on both":                                          {[]sample{{own, true}, {other, true}}, measurementWithdrawn},
		"withdrawn on another path":                                  {[]sample{{other, true}}, measurementMissing},
		"withdrawn on another path, expired on the last":             {[]sample{{other, true}, {own, false}}, measurementMissing},
		"one of two samples of the last path withdrawn, one expired": {[]sample{{own, true}, {own, false}}, measurementMissing},
	} {
		fact := flowFact("generator-a", "31815")
		candidate, evaluation := fact.Candidates[0], fact.Evaluation[0]
		fact.Candidates, fact.Evaluation = nil, nil
		for i, s := range tc.samples {
			c, e := candidate, evaluation
			c.CandidateID = semreg.CandidateID(fmt.Sprintf("candidate.%d", i))
			c.Origin.SourceID, c.SourceEpochID, c.DriverGeneration, c.BindingID = &s.on.source, &s.on.epoch, &s.on.generation, &s.on.binding
			e.CandidateID, e.Freshness, e.EffectiveAvailability = c.CandidateID, semreg.FreshnessExpired, semreg.AvailabilityUnavailable
			if s.withdrawn {
				c.Value, c.Quality.Availability, e.EffectiveAvailability = nil, semreg.AvailabilityWithdrawn, semreg.AvailabilityWithdrawn
			}
			fact.Candidates, fact.Evaluation = append(fact.Candidates, c), append(fact.Evaluation, e)
		}
		if got, _ := measured([]graph.LensFact{fact}, own); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
}

// The key of the fact is its pack, pack version, element and the one dimension
// with the generator's identity; each case changes one member or takes a fact of
// another meaning. Mutations caught, by member: PackID, PackVersion, the element or
// the dimension not compared in rowKey, the dimension's value not compared or a
// further dimension admitted in solelyOf, and the facts of every subject read. A
// substitute also hides no refusal of the generator's own flow and is not refused in
// its place; the mutation caught is a substitute left among the facts of the row.
func TestOnlyTheGeneratorsOwnFlowFeedsItsSensor(t *testing.T) {
	bridge := &Bridge{profiles: shippedProfiles(t)}
	row := shippedFlowRow(t)
	selector := selectorOf(heatpump.RoleFlowTemperature, row)
	read := func(facts ...graph.LensFact) Resource {
		t.Helper()
		lens := graph.LensResult{Facts: facts, Relations: []graph.LensRelation{contains("generator-a", "circuit-a")}}
		for id, kind := range map[string]string{
			"generator-a": "resource.heat_generator", "generator-b": "resource.heat_generator", "circuit-a": "resource.heating_circuit",
		} {
			lens.Resources = append(lens.Resources, graph.LensResource{Resource: semreg.Resource{ResourceID: semreg.ResourceID(id), Kind: semreg.DefinitionID(kind)}})
		}
		for _, r := range bridge.resourcesOf(lens, graph.LensResult{}) {
			if r.ID != "generator-a" {
				continue
			}
			admitted := map[string]struct{}{flowElement: {}}
			for _, element := range r.Elements {
				admitted[element] = struct{}{}
			}
			r.ValueRefusals = append(r.ValueRefusals, r.measure(*r.profile, admitted, func(string) presence { return presence{} }, nil)...)
			return r
		}
		t.Fatal("generator-a is not read")
		return Resource{}
	}
	own, foreign := flowFact("generator-a", "31815"), flowFact("generator-a", "33315")
	outside := flowFact("generator-a", "60083")
	foreign.Subject = "generator-b"
	if r := read(own); !r.measured[heatpump.RoleFlowTemperature].there || r.Values[selector].Value != int64(4500) {
		t.Fatalf("the generator's own flow gives %+v, %v", r.Values[selector], r.measured)
	}
	changed := func(edit func(*semreg.FactKey)) graph.LensFact {
		fact := flowFact("generator-a", "33315")
		edit(&fact.Key)
		return fact
	}
	of := func(element string) graph.LensFact {
		return thermalFact("generator-a", element, generatorDimension, "33315")
	}
	for name, substitute := range map[string]graph.LensFact{
		"another pack":            changed(func(k *semreg.FactKey) { k.PackID = "helianthus.pack.equipment" }),
		"another pack version":    changed(func(k *semreg.FactKey) { k.PackVersion = "1.1.0" }),
		"another dimension":       changed(func(k *semreg.FactKey) { k.Dimensions[0].ID = "thermal.dimension.system" }),
		"another dimension value": changed(func(k *semreg.FactKey) { k.Dimensions[0].Value = plainText("generator-b") }),
		"no dimension":            changed(func(k *semreg.FactKey) { k.Dimensions = nil }),
		"a further dimension": changed(func(k *semreg.FactKey) {
			k.Dimensions = append(k.Dimensions, semreg.Dimension{ID: "thermal.dimension.period", Value: plainText("day")})
		}),
		"the return temperature":  of("thermal.measurement.heat_generator_return_temperature"),
		"the flow setpoint":       of("thermal.setpoint.heat_generator_flow_temperature"),
		"the system flow":         thermalFact("generator-a", "thermal.measurement.system_flow_temperature", "thermal.dimension.system", "33315"),
		"the hot water of a tank": thermalFact("generator-a", "thermal.measurement.dhw_temperature", "thermal.dimension.dhw", "33315"),
		"a store":                 thermalFact("generator-a", "thermal.measurement.store_temperature", "thermal.dimension.store", "33315"),
		"the other generator":     flowFact("generator-b", "33315"),
		"a contained circuit":     thermalFact("circuit-a", "thermal.measurement.circuit_flow_temperature", "thermal.dimension.circuit", "33315"),
		"the flow of a circuit":   flowFact("circuit-a", "33315"),
		"another subject":         foreign,
	} {
		if r := read(substitute); r.measured[heatpump.RoleFlowTemperature].there || r.Values[selector].Value != nil {
			t.Errorf("%s feeds the sensor: %+v", name, r.Values[selector])
		}
		if r := read(substitute, own); !r.measured[heatpump.RoleFlowTemperature].there || r.Values[selector].Value != int64(4500) {
			t.Errorf("%s beside the generator's own flow gives %+v", name, r.Values[selector])
		}
		if r := read(substitute, outside); r.measured[heatpump.RoleFlowTemperature].there || len(r.ValueRefusals) != 1 || r.ValueRefusals[0].Element != flowElement {
			t.Errorf("%s beside the generator's own flow outside the type: refused %+v", name, r.ValueRefusals)
		}
	}
	outside.Key.Dimensions = append(outside.Key.Dimensions, semreg.Dimension{ID: "thermal.dimension.period", Value: plainText("day")})
	if r := read(outside, own); len(r.ValueRefusals) != 0 || r.Values[selector].Value != int64(4500) {
		t.Errorf("a substitute outside the type beside the generator's own flow: %+v, refused %+v", r.Values[selector], r.ValueRefusals)
	}
	if r := read(outside); len(r.ValueRefusals) != 0 {
		t.Errorf("a substitute outside the type is refused as the generator's own flow: %+v", r.ValueRefusals)
	}
}

// A mount keeps its endpoint while its shape is the same. Mutation caught: a tag
// printed with the address of its label, which replaces the endpoint at every
// refresh.
func TestALabelIsPartOfTheShapeByItsText(t *testing.T) {
	shape := func(label any) string {
		rows := placed(t, []composition.AttributeRow{{
			ClusterID: 0x001D, ClusterName: "Descriptor", AttributeID: 0x0004, Name: "TagList", MatterType: "list", Origin: composition.OriginDeclared,
			Declared: []any{map[string]any{"MfgCode": nil, "NamespaceId": 7, "Tag": 1, "Label": label}},
		}})
		if len(rows.Tags) != 1 || rows.Tags[0].Label == nil {
			t.Fatalf("tags %+v", rows.Tags)
		}
		return shapeOf("synthetic.kind", rows)
	}
	if shape("Flow") != shape("Flow") {
		t.Error("the same label gives two shapes")
	}
	if shape("Flow") == shape("Return") {
		t.Error("two labels give the same shape")
	}
}

// The path of a value is its asset, source, source epoch, driver generation and
// binding. Each case of another member changes the one record that would end the
// path. Mutations caught, by member: the asset, the source, the epoch, the
// generation or the binding not compared, and a record of any kind not read.
func TestOnlyTheRecordsOfItsOwnPathEndIt(t *testing.T) {
	own := sourcePath{asset: "asset:a", source: "source:a", epoch: "epoch:a", generation: "1", binding: "binding:a"}
	source := func(id, epoch string, state semreg.SourceState) func(*semreg.Snapshot) {
		return func(s *semreg.Snapshot) {
			s.Sources = append(s.Sources, semreg.SourceDescriptor{SourceID: semreg.SourceID(id), SourceEpochID: semreg.SourceEpochID(epoch), State: state})
		}
	}
	fence := func(id, epoch, generation string) func(*semreg.Snapshot) {
		return func(s *semreg.Snapshot) {
			s.Fences = append(s.Fences, semreg.GenerationFence{SourceID: semreg.SourceID(id), SourceEpochID: semreg.SourceEpochID(epoch), DriverGeneration: semreg.Uint64(generation)})
		}
	}
	link := func(binding string, state semreg.LinkState) func(*semreg.Snapshot) {
		return func(s *semreg.Snapshot) {
			s.IdentityLinks = append(s.IdentityLinks, semreg.IdentityLink{BindingID: semreg.NativeBindingID(binding), State: state})
		}
	}
	for name, tc := range map[string]struct {
		edit func(*semreg.Snapshot)
		want bool
	}{
		"no record":                          {func(*semreg.Snapshot) {}, false},
		"the epoch current":                  {source("source:a", "epoch:a", semreg.SourceCurrent), false},
		"the epoch retired":                  {source("source:a", "epoch:a", semreg.SourceRetired), true},
		"another epoch current":              {source("source:a", "epoch:b", semreg.SourceCurrent), true},
		"another epoch retired":              {source("source:a", "epoch:b", semreg.SourceRetired), false},
		"an epoch of another source retired": {source("source:b", "epoch:a", semreg.SourceRetired), false},
		"an epoch of another source current": {source("source:b", "epoch:b", semreg.SourceCurrent), false},
		"the generation fenced":              {fence("source:a", "epoch:a", "1"), true},
		"another generation fenced":          {fence("source:a", "epoch:a", "2"), false},
		"a generation of another epoch":      {fence("source:a", "epoch:b", "1"), false},
		"a generation of another source":     {fence("source:b", "epoch:a", "1"), false},
		"the link withdrawn":                 {link("binding:a", semreg.LinkWithdrawn), true},
		"the link qualified":                 {link("binding:a", semreg.LinkQualified), false},
		"the link in conflict":               {link("binding:a", semreg.LinkConflict), false},
		"another link withdrawn":             {link("binding:b", semreg.LinkWithdrawn), false},
		"every record of another asset": {func(s *semreg.Snapshot) {
			s.AssetID = "asset:b"
			source("source:a", "epoch:a", semreg.SourceRetired)(s)
			fence("source:a", "epoch:a", "1")(s)
			link("binding:a", semreg.LinkWithdrawn)(s)
		}, false},
	} {
		snapshot := semreg.Snapshot{AssetID: "asset:a"}
		tc.edit(&snapshot)
		if got := own.ended([]semreg.Snapshot{{AssetID: "asset:other"}, snapshot}); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
	if own.ended(nil) || (sourcePath{}).ended([]semreg.Snapshot{{Sources: []semreg.SourceDescriptor{{SourceEpochID: "epoch:a", State: semreg.SourceCurrent}}}}) {
		t.Error("a path ends without a record, or an unknown path ends")
	}
}
