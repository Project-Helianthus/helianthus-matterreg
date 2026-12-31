package node_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/packs/thermal"

	"github.com/Project-Helianthus/helianthus-matterreg/node"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/heatpump"
)

// published is a plant whose snapshots come from the SemReg publication kernel:
// every end of a source path in them is the one the kernel made of a batch.
type published struct {
	captured
	kernel   *semreg.PublicationKernel
	now      int // monotonic nanoseconds
	batches  int
	sequence map[string]int
	// spoil changes the snapshot that the cuts carry, unread fails every lens.
	spoil  func(*semreg.Snapshot)
	unread error
	// withdrawn are candidates that every lens gives without a value, as withdrawn.
	withdrawn []semreg.CandidateID
}

func (p *published) carry(cut driver.SemanticCut) driver.SemanticCut {
	cut = p.captured.carry(cut)
	if p.spoil != nil {
		cut.Snapshots = slices.Clone(cut.Snapshots)
		p.spoil(&cut.Snapshots[0])
	}
	return cut
}

func (p *published) Capture(ctx context.Context, filter driver.Filter) (driver.SemanticCut, error) {
	cut, err := p.captured.Capture(ctx, filter)
	return p.carry(cut), err
}

func (p *published) Resume(ctx context.Context, cursor driver.Cursor, filter driver.Filter) (driver.Changes, error) {
	changes, err := p.captured.Resume(ctx, cursor, filter)
	for i := range changes.Commits {
		changes.Commits[i] = p.carry(changes.Commits[i])
	}
	return changes, err
}

// RetrieveLens evaluates a cut at the present time of the plant.
func (p *published) RetrieveLens(_ context.Context, ref graph.CutRef, request graph.LensRequest) (graph.LensResult, error) {
	if p.unread != nil {
		return graph.LensResult{}, p.unread
	}
	request.CutID, request.Members = &ref.CutID, []semreg.Snapshot{p.members[ref.CutID]}
	result, err := graph.RetrieveLens(p.store, p.catalog, request, semreg.EvaluationContext{EvaluatedAt: plantTime(0), EvaluateMonotonic: p.clock()})
	return p.withdraw(result), err
}

func (p *published) withdraw(result graph.LensResult) graph.LensResult {
	result.Facts = slices.Clone(result.Facts)
	for i := range result.Facts {
		fact := &result.Facts[i]
		fact.Candidates, fact.Evaluation = slices.Clone(fact.Candidates), slices.Clone(fact.Evaluation)
		for j := range fact.Candidates {
			if candidate := &fact.Candidates[j]; slices.Contains(p.withdrawn, candidate.CandidateID) {
				candidate.Value, candidate.Quality.Availability = nil, semreg.AvailabilityWithdrawn
			}
		}
		for j := range fact.Evaluation {
			if slices.Contains(p.withdrawn, fact.Evaluation[j].CandidateID) {
				fact.Evaluation[j].EffectiveAvailability = semreg.AvailabilityWithdrawn
			}
		}
	}
	return result
}

func (p *published) clock() semreg.MonotonicPoint { return plantClock(fmt.Sprint(p.now)) }

// path is one native path: a source, its epoch, the driver generation and the
// binding that observes a resource.
type path struct{ source, epoch, generation, binding string }

func (p path) sourceRecord() semreg.SourceDescriptor {
	return semreg.SourceDescriptor{
		SourceID: semreg.SourceID(p.source), SourceEpochID: semreg.SourceEpochID(p.epoch), ProtocolID: "protocol.synthetic", ProfileID: "profile.synthetic",
		ProfileVersion: "1", RegistryEvidence: plantEvidence("registry")[0], StartedAt: plantTime(0), State: semreg.SourceCurrent, Revision: "1",
	}
}

func (p path) link(resource string) semreg.IdentityLink {
	return semreg.IdentityLink{
		BindingID: semreg.NativeBindingID(p.binding), AssetID: plantAsset, State: semreg.LinkQualified, Basis: plantEvidence("link"), Revision: "1",
		Resource: ptrOf(semreg.ResourceID(resource)),
	}
}

func (p path) fence() semreg.GenerationFence {
	return semreg.GenerationFence{
		SourceID: semreg.SourceID(p.source), SourceEpochID: semreg.SourceEpochID(p.epoch), DriverGeneration: semreg.Uint64(p.generation),
		Reason: "lifecycle.driver_replaced", Evidence: plantEvidence("fence"), Revision: "1",
	}
}

// bind adds the binding of the path and its link to a resource.
func (p path) bind(batch *semreg.PublicationBatch, resource string) {
	batch.BindingUpserts = append(batch.BindingUpserts, semreg.NativeBinding{
		BindingID: semreg.NativeBindingID(p.binding), AssetID: plantAsset, SourceID: semreg.SourceID(p.source), SourceEpochID: semreg.SourceEpochID(p.epoch),
		DriverGeneration: semreg.Uint64(p.generation), NativeResource: plantEvidence("native:" + resource)[0], State: semreg.BindingCurrent, Revision: "1",
	})
	batch.IdentityLinkUpserts = append(batch.IdentityLinkUpserts, p.link(resource))
}

// observe is a usable observation of a thermal element of a generator, received
// now on the path. It is fresh for 100 ns and kept for 1000 ns.
func (p *published) observe(on path, resource, element string, value *semreg.Value, qualifiers ...any) semreg.FactCandidate {
	p.set(resource, element, value, qualifiers...)
	var key semreg.FactKey
	for _, fact := range p.facts {
		if string(fact.key.FactID) == element && *fact.key.Dimensions[0].Value.Text == resource {
			key, value = fact.key, fact.value
		}
	}
	source, epoch, generation, binding := semreg.SourceID(on.source), semreg.SourceEpochID(on.epoch), semreg.Uint64(on.generation), semreg.NativeBindingID(on.binding)
	return semreg.FactCandidate{
		CandidateID: semreg.CandidateID(fmt.Sprintf("candidate:%d:%s", p.batches, element)), Key: key, Value: value,
		Quality: semreg.Quality{
			Assertion: semreg.AssertionObserved, Qualification: semreg.QualificationQualified, Promotion: semreg.PromotionPromoted, Validity: semreg.ValidityGood,
			Availability: semreg.AvailabilityAvailable, Freshness: semreg.FreshnessFresh, Reasons: []semreg.DefinitionID{},
		},
		Times:           semreg.Times{ReceivedAt: plantTime(0), ReceiptMonotonic: p.clock(), EvaluatedAt: plantTime(0), EvaluateMonotonic: p.clock()},
		FreshnessPolicy: semreg.FreshnessPolicy{PolicyID: "policy:plant", Version: "1.0.0", FreshForNS: "100", RetainForNS: "1000", MaxWallUncertaintyNS: "0"},
		BindingID:       &binding, SourceEpochID: &epoch, DriverGeneration: &generation,
		Origin: semreg.OriginRef{
			OriginID: "origin:native", Kind: semreg.OriginNativeObservation, SourceID: &source, SourceEpochID: &epoch, BindingID: &binding, Evidence: plantEvidence("fact"),
		},
		Evidence: plantEvidence("fact"), Revision: "1",
	}
}

// batch is an empty batch of the path for an asset.
func (p path) batch(asset semreg.AssetID, number, sequence int) semreg.PublicationBatch {
	return semreg.PublicationBatch{
		Contract: semreg.ContractKernelV1, BatchID: semreg.BatchID(fmt.Sprintf("batch:%d", number)), AssetID: asset,
		SourceID: semreg.SourceID(p.source), SourceEpochID: semreg.SourceEpochID(p.epoch), DriverGeneration: semreg.Uint64(p.generation),
		Sequence: semreg.Uint64(fmt.Sprint(sequence)), ExpectedSemanticRevision: "0", ObservedAt: plantTime(0),
		SourceUpserts: []semreg.SourceDescriptor{}, SourceRetirements: []semreg.SourceEpochID{}, BindingUpserts: []semreg.NativeBinding{},
		IdentityLinkUpserts: []semreg.IdentityLink{}, FactUpserts: []semreg.FactCandidate{}, FactWithdrawals: []semreg.CandidateID{},
		ServiceUpserts: []semreg.ServiceInstance{}, ServiceWithdrawals: []semreg.ServiceInstanceID{}, CapabilityUpserts: []semreg.CapabilityInstance{},
		CapabilityWithdrawals: []semreg.CapabilityInstanceID{}, GenerationFences: []semreg.GenerationFence{},
	}
}

// commit publishes one batch of the path through the kernel and makes the
// snapshot it gives a new cut.
func (p *published) commit(t *testing.T, on path, fill func(*semreg.PublicationBatch)) {
	t.Helper()
	p.batches++
	p.now++
	domain := on.source + "/" + on.epoch + "/" + on.generation
	p.sequence[domain]++
	current, _, _ := p.kernel.Current()
	batch := on.batch(plantAsset, p.batches, p.sequence[domain])
	if current.Revisions.Semantic != "" {
		batch.ExpectedSemanticRevision = current.Revisions.Semantic
	}
	if !slices.ContainsFunc(current.Sources, func(s semreg.SourceDescriptor) bool {
		return string(s.SourceID) == on.source && string(s.SourceEpochID) == on.epoch
	}) {
		batch.SourceUpserts = append(batch.SourceUpserts, on.sourceRecord())
	}
	fill(&batch)
	p.keep(t, p.kernel, batch, graph.CutRef{Completeness: graph.CutComplete})
}

// keep applies a batch to a kernel and makes the snapshot it gives a new cut.
func (p *published) keep(t *testing.T, kernel *semreg.PublicationKernel, batch semreg.PublicationBatch, ref graph.CutRef) {
	t.Helper()
	var err error
	if batch.BatchDigest, err = batch.ComputedDigest(); err != nil {
		t.Fatal(err)
	}
	snapshot, _, err := kernel.Apply(batch, p.clock())
	if err != nil {
		t.Fatal(err)
	}
	members := []semreg.Snapshot{snapshot}
	cut, err := graph.AssembleCut(members, p.catalog, ref.Completeness)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.store.Retain(cut, members, p.catalog); err != nil {
		t.Fatal(err)
	}
	ref.CutID = cut.ID()
	p.members[ref.CutID] = snapshot
	p.commits = append(p.commits, ref)
}

// omit makes a new cut of one other asset, without the asset of the generators. A
// partial cut says that it leaves an asset out, a complete one that there is none.
// fill adds what the other asset holds.
func (p *published) omit(t *testing.T, completeness graph.Completeness, fill ...func(path, *semreg.PublicationBatch)) {
	t.Helper()
	p.batches++
	on := path{source: "source:other", epoch: fmt.Sprintf("epoch:other:%d", p.batches), generation: "1", binding: "binding:other"}
	asset := semreg.AssetID("asset:other")
	kernel, err := semreg.NewGraphPublicationKernel(asset, p.catalog, thermal.New())
	if err != nil {
		t.Fatal(err)
	}
	batch := on.batch(asset, p.batches, 1)
	batch.SourceUpserts = append(batch.SourceUpserts, on.sourceRecord())
	for _, add := range fill {
		add(on, &batch)
	}
	ref := graph.CutRef{Completeness: completeness}
	if completeness == graph.CutPartial {
		ref.NotIncluded = []graph.NotIncludedAsset{{AssetID: plantAsset, Reason: graph.NotIncludedSourceUnavailable}}
	}
	p.keep(t, kernel, batch, ref)
}

// twin gives another asset a generator with the identity of generator-a and the
// given samples of its flow.
func (p *published) twin(samples ...int) func(path, *semreg.PublicationBatch) {
	return func(on path, b *semreg.PublicationBatch) {
		on.bind(b, "generator-a")
		b.BindingUpserts[0].AssetID, b.IdentityLinkUpserts[0].AssetID = b.AssetID, b.AssetID
		b.ResourceUpserts = p.resources[:1]
		for i, hundredths := range samples {
			candidate := p.observe(on, "generator-a", flowTemperature, celsius(hundredths))
			candidate.CandidateID += semreg.CandidateID(fmt.Sprintf(":%d", i))
			b.FactUpserts = append(b.FactUpserts, candidate)
		}
	}
}

// flowSite is a bridge over a plant of the kernel with generator-a and
// generator-b. Each has a flow temperature of 45.00 on a source of its own.
// A site has its own kernel, cut store, node store, in-memory network and clock, so
// tests with a site each run in parallel. The steps on one site keep their order.
type flowSite struct {
	*heating
	site         *published
	on           path // of the flow of generator-a
	root, sensor uint16
	flow         semreg.CandidateID // of generator-a, last published
}

func startFlowSite(t *testing.T) *flowSite {
	t.Helper()
	p := &published{captured: captured{newPlant(t)}, sequence: map[string]int{}}
	kernel, err := semreg.NewGraphPublicationKernel(plantAsset, p.catalog, thermal.New())
	if err != nil {
		t.Fatal(err)
	}
	p.kernel = kernel
	p.add("generator-a", generatorKind, "")
	p.add("generator-b", generatorKind, "")
	s := &flowSite{site: p, on: path{"source:a", "epoch:a1", "1", "binding:a1"}}
	s.sample(t, s.on, 4500, func(b *semreg.PublicationBatch) {
		s.on.bind(b, "generator-a")
		b.ResourceUpserts = p.resources
	})
	other := path{"source:b", "epoch:b1", "1", "binding:b1"}
	p.commit(t, other, func(b *semreg.PublicationBatch) {
		other.bind(b, "generator-b")
		b.FactUpserts = append(b.FactUpserts, p.observe(other, "generator-b", flowTemperature, celsius(4500)))
		b.FactUpserts[0].FreshnessPolicy.FreshForNS, b.FactUpserts[0].FreshnessPolicy.RetainForNS = "1000000", "2000000"
	})
	f := newFixture(t)
	cfg := deviceConfig(t, f.Dir, p)
	// This site publishes only thermal facts on two generators without a
	// meter. Keep the driver's hierarchy and thermal reads, including the
	// per-device reads, without traversing unrelated planes on every cut.
	cfg.Join = slices.DeleteFunc(cfg.Join, func(r graph.LensRequest) bool { return r.Lens != thermalLens })
	bridge, err := node.NewWith(cfg, f.Launcher)
	if err != nil {
		t.Fatal(err)
	}
	s.heating = &heating{house: newHouse(), t: t, ctx: bounded(t), site: f.Site, bridge: bridge}
	if err := bridge.Start(s.ctx); err != nil {
		t.Fatal(err)
	}
	if report := s.refresh(); len(report.Refused) != 0 || len(report.Values) != 0 {
		t.Fatalf("report %+v", report)
	}
	_, s.pair = f.Commission(s.ctx)
	s.root, s.sensor = s.endpoint("generator-a"), s.part("generator-a", heatpump.RoleFlowTemperature)
	s.there(t, int64(4500))
	return s
}

// sample publishes a flow temperature of generator-a on a path.
func (s *flowSite) sample(t *testing.T, on path, hundredths int, further ...func(*semreg.PublicationBatch)) {
	t.Helper()
	s.site.commit(t, on, func(b *semreg.PublicationBatch) {
		candidate := s.site.observe(on, "generator-a", flowTemperature, celsius(hundredths))
		b.FactUpserts, s.flow, s.on = append(b.FactUpserts, candidate), candidate.CandidateID, on
		for _, fill := range further {
			fill(b)
		}
	})
}

// replace publishes a new sample in place of the last one.
func (s *flowSite) replace(t *testing.T, hundredths int) {
	t.Helper()
	last := s.flow
	s.sample(t, s.on, hundredths, func(b *semreg.PublicationBatch) { b.FactWithdrawals = append(b.FactWithdrawals, last) })
}

// lose takes the sample away and leaves its path as it is.
func (s *flowSite) lose(t *testing.T) {
	t.Helper()
	s.site.commit(t, s.on, func(b *semreg.PublicationBatch) { b.FactWithdrawals = append(b.FactWithdrawals, s.flow) })
}

// next is the path that follows one whose generation is fenced or whose epoch is
// retired.
func (s *flowSite) next(epoch, generation string) path {
	return path{source: s.on.source, epoch: epoch, generation: generation, binding: fmt.Sprintf("binding:a:%s:%s", epoch, generation)}
}

func (s *flowSite) there(t *testing.T, want any) {
	t.Helper()
	if s.endpoint("generator-a") != s.root || s.part("generator-a", heatpump.RoleFlowTemperature) != s.sensor {
		t.Fatalf("the endpoints moved from %d and %d: %v", s.root, s.sensor, s.bridge.Numbers())
	}
	if !slices.Contains(s.parts(s.root), s.sensor) {
		t.Errorf("parts %v without the sensor", s.parts(s.root))
	}
	s.expect(s.sensor, clusterTemperature, map[uint32]any{0: want})
}

func (s *flowSite) gone(t *testing.T) {
	t.Helper()
	if s.serves("generator-a") || slices.Contains(s.parts(aggregatorEP), s.root) {
		t.Errorf("a generator that had only its flow is still there: %v", s.bridge.Numbers())
	}
}

// other checks that generator-b has its endpoints and its value.
func (s *flowSite) other(t *testing.T, root, sensor uint16) {
	t.Helper()
	if s.endpoint("generator-b") != root || s.part("generator-b", heatpump.RoleFlowTemperature) != sensor {
		t.Errorf("the other generator moved: %v", s.bridge.Numbers())
	}
	s.expect(sensor, clusterTemperature, map[uint32]any{0: int64(4500)})
}

// TestTheEndOfTheSourcePathEndsTheMeasurement ends the path of the flow in every
// way the kernel has, and brings the flow back on the path that follows. Mutations
// caught: an end that is not read, by its kind; an end read as a missing sample and
// the reverse; an end of an earlier path that ends its successor; an end that takes
// the other generator.
func TestTheEndOfTheSourcePathEndsTheMeasurement(t *testing.T) {
	t.Parallel()
	s := startFlowSite(t)
	root, sensor := s.endpoint("generator-b"), s.part("generator-b", heatpump.RoleFlowTemperature)
	for _, step := range []struct {
		name  string
		edit  func(*testing.T)
		check func(*testing.T)
	}{
		{"an update", func(t *testing.T) { s.replace(t, 4600) }, func(t *testing.T) { s.there(t, int64(4600)) }},
		{"a missing sample on a current path", s.lose, func(t *testing.T) { s.there(t, nil) }},
		{"the generation fenced after the missing sample", func(t *testing.T) {
			s.site.commit(t, s.next("epoch:a1", "2"), func(b *semreg.PublicationBatch) { b.GenerationFences = append(b.GenerationFences, s.on.fence()) })
		}, s.gone},
		{"a sample on the next generation", func(t *testing.T) {
			on := s.next("epoch:a1", "2")
			s.sample(t, on, 4700, func(b *semreg.PublicationBatch) { on.bind(b, "generator-a") })
		}, func(t *testing.T) { s.there(t, int64(4700)) }},
		{"no sample while an earlier generation is fenced", s.lose, func(t *testing.T) { s.there(t, nil) }},
		{"a sample again", func(t *testing.T) { s.sample(t, s.on, 4750) }, func(t *testing.T) { s.there(t, int64(4750)) }},
		{"the epoch retired with its sample", func(t *testing.T) {
			s.site.commit(t, s.next("epoch:a2", "1"), func(b *semreg.PublicationBatch) { b.SourceRetirements = append(b.SourceRetirements, "epoch:a1") })
		}, s.gone},
		{"a sample of the next epoch", func(t *testing.T) {
			on := s.next("epoch:a2", "1")
			s.sample(t, on, 4800, func(b *semreg.PublicationBatch) { on.bind(b, "generator-a") })
		}, func(t *testing.T) { s.there(t, int64(4800)) }},
		{"the epoch replaced by one with a sample", func(t *testing.T) {
			on := s.next("epoch:a3", "1")
			s.sample(t, on, 4900, func(b *semreg.PublicationBatch) {
				b.SourceRetirements = append(b.SourceRetirements, "epoch:a2")
				on.bind(b, "generator-a")
			})
		}, func(t *testing.T) { s.there(t, int64(4900)) }},
		{"no sample while an earlier epoch is retired", s.lose, func(t *testing.T) { s.there(t, nil) }},
		{"the identity of the binding withdrawn", func(t *testing.T) {
			s.site.commit(t, s.on, func(b *semreg.PublicationBatch) {
				link := s.on.link("generator-a")
				link.State, link.Revision = semreg.LinkWithdrawn, "2"
				b.IdentityLinkUpserts = append(b.IdentityLinkUpserts, link)
			})
		}, s.gone},
	} {
		step.edit(t)
		if report := s.refresh(); len(report.Values) != 0 {
			t.Errorf("%s: reported %+v", step.name, report.Values)
		}
		t.Run(step.name, func(t *testing.T) {
			step.check(t)
			s.other(t, root, sensor)
		})
	}
}

// TestALinkIsNotWithdrawnBesideItsCurrentSample withdraws the identity link of the
// flow while its sample is fresh. The publication kernel refuses the link alone,
// because a current observed fact needs a link that names its subject, so no cut
// holds a withdrawn link beside the reading. The link and its sample withdrawn in
// one batch end the measurement.
func TestALinkIsNotWithdrawnBesideItsCurrentSample(t *testing.T) {
	t.Parallel()
	s := startFlowSite(t)
	root, sensor := s.endpoint("generator-b"), s.part("generator-b", heatpump.RoleFlowTemperature)
	s.replace(t, 4900)
	s.refresh()
	s.there(t, int64(4900))
	link := s.on.link("generator-a")
	link.State, link.Revision = semreg.LinkWithdrawn, "2"

	// The number and sequence of the refused batch stay free for the next one.
	p := s.site
	before, _, _ := p.kernel.Current()
	cuts := len(p.commits)
	alone := s.on.batch(plantAsset, p.batches+1, p.sequence[s.on.source+"/"+s.on.epoch+"/"+s.on.generation]+1)
	alone.ExpectedSemanticRevision = before.Revisions.Semantic
	alone.IdentityLinkUpserts = append(alone.IdentityLinkUpserts, link)
	var err error
	if alone.BatchDigest, err = alone.ComputedDigest(); err != nil {
		t.Fatal(err)
	}
	_, _, err = p.kernel.Apply(alone, p.clock())
	var refused *semreg.Error
	if !errors.As(err, &refused) || refused.ID != semreg.IdentityNotQualified {
		t.Fatalf("the link alone: %v, want %s", err, semreg.IdentityNotQualified)
	}
	if after, _, _ := p.kernel.Current(); after.SnapshotID != before.SnapshotID || len(p.commits) != cuts {
		t.Errorf("the refused batch left snapshot %s and %d cuts, want %s and %d", after.SnapshotID, len(p.commits), before.SnapshotID, cuts)
	}
	s.refresh()
	s.there(t, int64(4900))

	p.commit(t, s.on, func(b *semreg.PublicationBatch) {
		b.IdentityLinkUpserts = append(b.IdentityLinkUpserts, link)
		b.FactWithdrawals = append(b.FactWithdrawals, s.flow)
	})
	s.refresh()
	s.gone(t)
	s.other(t, root, sensor)
}

// TestTheEndOfTheSourcePathLeavesTheIndependentParts ends the path of the flow of
// a generator whose power another source observes. Mutations caught: an end that
// removes the endpoint or another part, and an end of the source of the power that
// ends the flow.
func TestTheEndOfTheSourcePathLeavesTheIndependentParts(t *testing.T) {
	t.Parallel()
	s := startFlowSite(t)
	power := path{"source:p", "epoch:p1", "1", "binding:p1"}
	watts := func(on path, coefficient string) func(*semreg.PublicationBatch) {
		return func(b *semreg.PublicationBatch) {
			on.bind(b, "generator-a")
			b.FactUpserts = append(b.FactUpserts, s.site.observe(on, "generator-a", "thermal.measurement.electrical_power", quantityOf(coefficient, 0, "unit.watt")))
		}
	}
	s.site.commit(t, power, watts(power, "500"))
	s.refresh()
	s.there(t, int64(4500))
	electrical := s.part("generator-a", heatpump.RoleElectricalSensor)
	s.expect(electrical, clusterElecPwr, map[uint32]any{0x08: int64(500000)})
	parts := s.parts(s.root)

	// The source of the power starts again: the flow and its path stay.
	again := path{"source:p", "epoch:p2", "1", "binding:p2"}
	s.site.commit(t, again, func(b *semreg.PublicationBatch) {
		b.SourceRetirements = append(b.SourceRetirements, "epoch:p1")
		watts(again, "600")(b)
	})
	s.refresh()
	s.there(t, int64(4500))
	s.lose(t)
	s.refresh()
	s.there(t, nil)

	s.site.commit(t, s.next("epoch:a2", "1"), func(b *semreg.PublicationBatch) { b.SourceRetirements = append(b.SourceRetirements, "epoch:a1") })
	s.refresh()
	want := slices.DeleteFunc(slices.Clone(parts), func(number uint16) bool { return number == s.sensor })
	if got := s.parts(s.root); s.endpoint("generator-a") != s.root || !slices.Equal(got, want) {
		t.Errorf("endpoint %d with the parts %v, want %d with %v", s.endpoint("generator-a"), got, s.root, want)
	}
	if s.part("generator-a", heatpump.RoleElectricalSensor) != electrical {
		t.Errorf("the electrical sensor moved: %v", s.bridge.Numbers())
	}
	s.expect(electrical, clusterElecPwr, map[uint32]any{0x08: int64(600000)})

	on := s.next("epoch:a2", "1")
	s.sample(t, on, 5000, func(b *semreg.PublicationBatch) { on.bind(b, "generator-a") })
	s.refresh()
	s.there(t, int64(5000))
	if got := s.parts(s.root); !slices.Equal(got, parts) {
		t.Errorf("parts %v, want %v", got, parts)
	}
}

// TestTheEndOfTheFlowBringsNoOtherPart ends the flow of a generator that also
// publishes the electrical energy of yesterday, which feeds no attribute. It had
// its flow sensor alone and has no endpoint after it, also in the cuts that follow,
// until a published fact feeds a part. Mutations caught: an end that brings a Power
// Source and an Electrical Sensor without a reading, at once or one cut later, and
// a power that does not bring them.
func TestTheEndOfTheFlowBringsNoOtherPart(t *testing.T) {
	t.Parallel()
	s := startFlowSite(t)
	power := path{"source:p", "epoch:p1", "1", "binding:p1"}
	s.site.commit(t, power, func(b *semreg.PublicationBatch) {
		power.bind(b, "generator-a")
		b.FactUpserts = append(b.FactUpserts, s.site.observe(power, "generator-a", "thermal.energy.electrical_consumed", quantityOf("72", 6, "unit.joule"),
			"thermal.dimension.period", "thermal.dimension.period/day", "thermal.dimension.period_offset", 1))
	})
	s.refresh()
	s.there(t, int64(4500))
	if got := s.parts(s.root); !slices.Equal(got, []uint16{s.sensor}) {
		t.Fatalf("parts %v, want the sensor alone", got)
	}

	s.site.commit(t, s.next("epoch:a2", "1"), func(b *semreg.PublicationBatch) { b.SourceRetirements = append(b.SourceRetirements, "epoch:a1") })
	for range 2 {
		report := s.refresh()
		s.gone(t)
		if len(report.Refused) != 1 || report.Refused[0].ResourceID != "generator-a" {
			t.Errorf("refused %+v", report.Refused)
		}
		s.site.commit(t, power, func(*semreg.PublicationBatch) {})
	}

	s.site.commit(t, power, func(b *semreg.PublicationBatch) {
		b.FactUpserts = append(b.FactUpserts, s.site.observe(power, "generator-a", "thermal.measurement.electrical_power", quantityOf("500", 0, "unit.watt")))
	})
	s.refresh()
	want := []uint16{s.part("generator-a", heatpump.RolePowerSource), s.part("generator-a", heatpump.RoleElectricalSensor)}
	slices.Sort(want)
	if got := s.parts(s.root); s.endpoint("generator-a") != s.root || !slices.Equal(got, want) {
		t.Errorf("endpoint %d with the parts %v, want %d with %v", s.endpoint("generator-a"), got, s.root, want)
	}
	s.expect(s.part("generator-a", heatpump.RoleElectricalSensor), clusterElecPwr, map[uint32]any{0x08: int64(500000)})
}

// TestACutWithoutTheAssetKeepsTheMeasurement leaves the asset of the generators out
// of a cut. Mutations caught: a partial cut that ends the measurement of a resource
// it tells nothing of, a complete one that does not, and an end of the path that is
// not read when the asset is back.
func TestACutWithoutTheAssetKeepsTheMeasurement(t *testing.T) {
	t.Parallel()
	s := startFlowSite(t)
	root, sensor := s.endpoint("generator-b"), s.part("generator-b", heatpump.RoleFlowTemperature)
	back := func() { s.site.commit(t, s.on, func(*semreg.PublicationBatch) {}) }
	omit := func(completeness graph.Completeness) {
		t.Helper()
		s.site.omit(t, completeness)
		s.refresh()
		s.gone(t)
	}
	s.lose(t)
	s.refresh()
	s.there(t, nil)

	omit(graph.CutPartial)
	omit(graph.CutPartial)
	back()
	s.refresh()
	s.there(t, nil)
	s.other(t, root, sensor)

	omit(graph.CutPartial)
	s.site.commit(t, s.next("epoch:a1", "2"), func(b *semreg.PublicationBatch) { b.GenerationFences = append(b.GenerationFences, s.on.fence()) })
	s.refresh()
	s.gone(t)
	s.other(t, root, sensor)

	on := s.next("epoch:a1", "2")
	s.sample(t, on, 4700, func(b *semreg.PublicationBatch) { on.bind(b, "generator-a") })
	s.refresh()
	s.there(t, int64(4700))
	s.lose(t)
	s.refresh()
	s.there(t, nil)
	omit(graph.CutComplete)
	back()
	s.refresh()
	s.gone(t)
}

// TestAStalePowerStaysThroughACutWithoutTheAsset lets the power of generator-a grow
// stale beside its flow and leaves the asset out of partial cuts. The electrical
// parts come back with null where they were there before, and a power that was stale
// from the first still brings none. Mutations caught: parts that a partial cut takes
// away, and a stale power that such a cut turns into one that brings them.
func TestAStalePowerStaysThroughACutWithoutTheAsset(t *testing.T) {
	t.Parallel()
	for name, had := range map[string]bool{"after a value": true, "stale from the first": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := startFlowSite(t)
			power := path{"source:p", "epoch:p1", "1", "binding:p1"}
			s.site.commit(t, power, func(b *semreg.PublicationBatch) {
				power.bind(b, "generator-a")
				b.FactUpserts = append(b.FactUpserts, s.site.observe(power, "generator-a", "thermal.measurement.electrical_power", quantityOf("500", 0, "unit.watt")))
			})
			want := 1
			if had {
				s.refresh()
				s.expect(s.part("generator-a", heatpump.RoleElectricalSensor), clusterElecPwr, map[uint32]any{0x08: int64(500000)})
				want = 3
			}
			s.site.now += 200
			s.replace(t, 4600)
			check := func() {
				t.Helper()
				s.refresh()
				s.there(t, int64(4600))
				if got := s.parts(s.root); len(got) != want {
					t.Fatalf("parts %v, want %d", got, want)
				}
				if had {
					s.expect(s.part("generator-a", heatpump.RoleElectricalSensor), clusterElecPwr, map[uint32]any{0x08: nil})
				}
			}
			check()
			for range 2 {
				s.site.omit(t, graph.CutPartial)
				s.refresh()
				s.gone(t)
			}
			for range 2 {
				s.site.commit(t, s.on, func(*semreg.PublicationBatch) {})
				check()
			}
		})
	}
}

// electricalPower publishes a power of generator-a on a path of its own.
func (s *flowSite) electricalPower(t *testing.T, on path, further ...func(*semreg.PublicationBatch)) semreg.CandidateID {
	t.Helper()
	var id semreg.CandidateID
	s.site.commit(t, on, func(b *semreg.PublicationBatch) {
		candidate := s.site.observe(on, "generator-a", "thermal.measurement.electrical_power", quantityOf("500", 0, "unit.watt"))
		b.FactUpserts, id = append(b.FactUpserts, candidate), candidate.CandidateID
		for _, fill := range further {
			fill(b)
		}
	})
	return id
}

// TestAPowerBeforeTheFlowKeepsItsPartsOnlyAfterAValue publishes the power of
// generator-a before its flow. The electrical parts are there with null while the
// power is stale. The first usable flow leaves them where the power had a value and
// has been published since, and takes them away where they only ever served null.
// Mutations caught: a null served last taken for a value, a value forgotten once
// null is served or in a partial cut, one that outlives the withdrawal of the power,
// and one that the generator of another asset takes over.
func TestAPowerBeforeTheFlowKeepsItsPartsOnlyAfterAValue(t *testing.T) {
	t.Parallel()
	power := path{"source:p", "epoch:p1", "1", "binding:p1"}
	type steps struct {
		*testing.T
		*flowSite
		power semreg.CandidateID
	}
	again := func(s *steps) { s.site.commit(s.T, power, func(*semreg.PublicationBatch) {}) }
	// electrical refreshes the bridge and reads the power of the two parts.
	electrical := func(s *steps, want any) {
		s.Helper()
		s.refresh()
		if got := s.parts(s.endpoint("generator-a")); len(got) != 2 {
			s.Fatalf("parts %v before the flow, want the electrical two", got)
		}
		s.expect(s.part("generator-a", heatpump.RoleElectricalSensor), clusterElecPwr, map[uint32]any{0x08: want})
	}
	value := func(s *steps) { electrical(s, int64(500000)) }
	stale := func(s *steps) {
		s.site.now += 200
		again(s)
		electrical(s, nil)
	}
	partial := func(s *steps) {
		s.site.omit(s.T, graph.CutPartial)
		s.refresh()
		s.gone(s.T)
		again(s)
		electrical(s, nil)
	}
	withdrawn := func(s *steps) {
		s.site.commit(s.T, power, func(b *semreg.PublicationBatch) { b.FactWithdrawals = append(b.FactWithdrawals, s.power) })
		s.refresh()
		s.gone(s.T)
		s.power = s.electricalPower(s.T, power)
	}
	removed := func(s *steps) {
		s.site.omit(s.T, graph.CutComplete)
		s.refresh()
		s.gone(s.T)
		again(s)
		electrical(s, nil)
	}
	// twin leaves the asset out twice. The other asset has a generator-a with a power
	// that is stale from the first, without a flow and then with one.
	twin := func(s *steps) {
		for _, samples := range [][]int{nil, {5200}} {
			received := s.site.clock()
			s.site.now += 200
			s.site.omit(s.T, graph.CutPartial, func(on path, b *semreg.PublicationBatch) {
				candidate := s.site.observe(on, "generator-a", "thermal.measurement.electrical_power", quantityOf("700", 0, "unit.watt"))
				candidate.Times.ReceiptMonotonic = received
				b.FactUpserts = append(b.FactUpserts, candidate)
			}, s.site.twin(samples...))
			if samples == nil {
				electrical(s, nil)
			}
		}
		s.refresh()
		s.there(s.T, int64(5200))
		if got := s.parts(s.root); !slices.Equal(got, []uint16{s.sensor}) {
			s.Errorf("parts %v of the other generator, want the sensor alone", got)
		}
	}
	for name, tc := range map[string]struct {
		before []func(*steps)
		want   int
	}{
		"stale from the first":                       {[]func(*steps){stale}, 1},
		"stale from the first, for two cuts":         {[]func(*steps){stale, stale}, 1},
		"stale from the first, a partial cut":        {[]func(*steps){stale, partial}, 1},
		"a value":                                    {[]func(*steps){value}, 3},
		"stale after a value":                        {[]func(*steps){value, stale}, 3},
		"stale after a value, for two cuts":          {[]func(*steps){value, stale, stale}, 3},
		"stale after a value, a partial cut":         {[]func(*steps){value, stale, partial, partial}, 3},
		"withdrawn after a value, back stale":        {[]func(*steps){value, withdrawn, stale}, 1},
		"a value, no generator, back stale":          {[]func(*steps){value, stale, removed}, 1},
		"a value, another asset with the generator":  {[]func(*steps){value, stale, twin}, 3},
		"no value, another asset with the generator": {[]func(*steps){stale, twin}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &steps{T: t, flowSite: startFlowSite(t)}
			// A complete cut without the generator ends all that the bridge keeps of it.
			s.lose(t)
			s.site.omit(t, graph.CutComplete)
			s.refresh()
			s.gone(t)
			s.power = s.electricalPower(t, power, func(b *semreg.PublicationBatch) { power.bind(b, "generator-a") })
			for _, step := range tc.before {
				step(s)
			}
			for _, hundredths := range []int{4600, 4700} {
				if hundredths == 4600 {
					s.sample(t, s.on, hundredths)
				} else {
					s.replace(t, hundredths)
				}
				s.refresh()
				s.there(t, int64(hundredths))
				if got := s.parts(s.root); len(got) != tc.want {
					t.Fatalf("parts %v beside the flow, want %d", got, tc.want)
				}
			}
			last := s.power
			s.electricalPower(t, power, func(b *semreg.PublicationBatch) { b.FactWithdrawals = append(b.FactWithdrawals, last) })
			s.refresh()
			s.there(t, int64(4700))
			if got := s.parts(s.root); len(got) != 3 {
				t.Errorf("parts %v with a usable power, want 3", got)
			}
			s.expect(s.part("generator-a", heatpump.RoleElectricalSensor), clusterElecPwr, map[uint32]any{0x08: int64(500000)})
		})
	}
}

// TestAnEvaluatedLossIsNoEndOfThePath lets the sample grow old on a path that
// stays current. The evaluations are those of SemReg. Mutation caught: a sample
// that is stale or expired taken as the end of its path.
func TestAnEvaluatedLossIsNoEndOfThePath(t *testing.T) {
	t.Parallel()
	s := startFlowSite(t)
	for name, age := range map[string]int{"stale": 200, "expired": 2000} {
		s.site.now += age
		s.site.commit(t, s.on, func(*semreg.PublicationBatch) {})
		s.refresh()
		s.there(t, nil)
		s.replace(t, 4650)
		s.refresh()
		s.there(t, int64(4650))
		if t.Failed() {
			t.Fatal(name)
		}
	}
}

// TestASuspectSampleHoldsTheValueUntilItExpires publishes a suspect sample alone on
// a path that stays current. While it is current the input is refused; once SemReg
// evaluates it as stale or expired there is no value. Mutation caught: an old sample
// that is not valid taken as a fresh refusal, which keeps the previous value.
func TestASuspectSampleHoldsTheValueUntilItExpires(t *testing.T) {
	t.Parallel()
	for name, age := range map[string]int{"stale": 200, "expired": 2000} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := startFlowSite(t)
			last := s.flow
			s.sample(t, s.on, 5200, func(b *semreg.PublicationBatch) {
				b.FactUpserts[0].Quality.Validity = semreg.ValiditySuspect
				b.FactWithdrawals = append(b.FactWithdrawals, last)
			})
			if report := s.refresh(); len(report.Values) != 1 {
				t.Errorf("reported %+v", report.Values)
			}
			s.there(t, int64(4500))

			s.site.now += age
			s.site.commit(t, s.on, func(*semreg.PublicationBatch) {})
			if report := s.refresh(); len(report.Values) != 0 {
				t.Errorf("reported %+v", report.Values)
			}
			s.there(t, nil)
		})
	}
}

// TestARefusedReturnKeepsTheLastValue leaves the asset of the generators out of a
// partial cut and brings it back with a refused flow: two samples in conflict, or a
// suspect one. Mutations caught: a last value that goes with the endpoint, and one
// kept past a cut that had no value.
func TestARefusedReturnKeepsTheLastValue(t *testing.T) {
	t.Parallel()
	for name, refuse := range map[string]func(*testing.T, *flowSite){
		"conflicted": func(t *testing.T, s *flowSite) { s.sample(t, s.on, 5200) },
		"suspect": func(t *testing.T, s *flowSite) {
			last := s.flow
			s.sample(t, s.on, 5200, func(b *semreg.PublicationBatch) {
				b.FactUpserts[0].Quality.Validity = semreg.ValiditySuspect
				b.FactWithdrawals = append(b.FactWithdrawals, last)
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := startFlowSite(t)
			s.site.omit(t, graph.CutPartial)
			s.refresh()
			s.gone(t)
			s.site.omit(t, graph.CutPartial)
			s.refresh()
			refuse(t, s)
			if report := s.refresh(); len(report.Values) != 1 || report.Values[0].ResourceID != "generator-a" {
				t.Errorf("reported %+v", report.Values)
			}
			s.there(t, int64(4500))
		})
	}
	t.Run("after a cut without a value", func(t *testing.T) {
		t.Parallel()
		s := startFlowSite(t)
		s.lose(t)
		s.refresh()
		s.there(t, nil)
		s.site.omit(t, graph.CutPartial)
		s.refresh()
		s.sample(t, s.on, 5200, func(b *semreg.PublicationBatch) { b.FactUpserts[0].Quality.Validity = semreg.ValiditySuspect })
		s.refresh()
		s.there(t, nil)
	})
}

// TestAnotherAssetTakesNoValueOfTheMeasurement leaves the asset of the generators out
// of a partial cut whose other asset has a generator with the identity of
// generator-a. That one is refused or has no value, and serves nothing of the first;
// its own value is served, and the first one keeps its value for its return.
// Mutations caught: a measurement kept by the resource without its asset, and one
// that goes because another asset has the same resource.
func TestAnotherAssetTakesNoValueOfTheMeasurement(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		samples []int
		stale   bool
		refused int
		want    any
	}{
		"conflicted": {samples: []int{5200, 5300}, refused: 1},
		"stale":      {samples: []int{5200}, stale: true},
		"usable":     {samples: []int{5200}, want: int64(5200)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := startFlowSite(t)
			s.site.omit(t, graph.CutPartial, s.site.twin(tc.samples...))
			if tc.stale {
				s.site.now += 200
			}
			if report := s.refresh(); len(report.Values) != tc.refused {
				t.Errorf("reported %+v, want %d", report.Values, tc.refused)
			}
			if tc.want == nil {
				s.gone(t)
			} else {
				s.there(t, tc.want)
			}

			s.sample(t, s.on, 5400)
			if report := s.refresh(); len(report.Values) != 1 {
				t.Errorf("reported %+v on the return", report.Values)
			}
			s.there(t, int64(4500))
		})
	}
}

// TestAnotherAssetTakesNoPartOfTheGenerator does the same for two cuts with a
// generator-a that has its power beside its flow. The other generator has its flow
// alone, or beside it a power that is stale from the first; the first one comes back
// with a stale power and keeps its electrical parts. Mutations caught: the parts of
// one asset read from the endpoint of another, and a stale power that brings parts
// because the endpoint of another asset served them.
func TestAnotherAssetTakesNoPartOfTheGenerator(t *testing.T) {
	t.Parallel()
	for name, stale := range map[string]bool{"its flow alone": false, "a stale power beside its flow": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := startFlowSite(t)
			power := path{"source:p", "epoch:p1", "1", "binding:p1"}
			s.site.commit(t, power, func(b *semreg.PublicationBatch) {
				power.bind(b, "generator-a")
				b.FactUpserts = append(b.FactUpserts, s.site.observe(power, "generator-a", "thermal.measurement.electrical_power", quantityOf("500", 0, "unit.watt")))
			})
			s.refresh()
			parts := s.parts(s.root)
			if len(parts) != 3 {
				t.Fatalf("parts %v, want 3", parts)
			}
			fill := []func(path, *semreg.PublicationBatch){s.site.twin(5200)}
			if stale {
				received := s.site.clock()
				s.site.now += 200
				fill = slices.Insert(fill, 0, func(on path, b *semreg.PublicationBatch) {
					candidate := s.site.observe(on, "generator-a", "thermal.measurement.electrical_power", quantityOf("700", 0, "unit.watt"))
					candidate.Times.ReceiptMonotonic = received
					b.FactUpserts = append(b.FactUpserts, candidate)
				})
			}
			for range 2 {
				s.site.omit(t, graph.CutPartial, fill...)
				report := s.refresh()
				s.there(t, int64(5200))
				if got := s.parts(s.root); !slices.Equal(got, []uint16{s.sensor}) {
					t.Errorf("parts %v, want the sensor alone", got)
				}
				for _, reported := range report.Endpoints {
					if reported.ResourceIDs[0] == "generator-a" && slices.Contains(reported.Elements, "thermal.measurement.electrical_power") != stale {
						t.Errorf("elements %v, want the power there: %v", reported.Elements, stale)
					}
				}
			}
			s.site.now += 200
			s.replace(t, 4600)
			s.refresh()
			s.there(t, int64(4600))
			if got := s.parts(s.root); !slices.Equal(got, parts) {
				t.Errorf("parts %v, want %v", got, parts)
			}
		})
	}
}

// TestAFailedCutEndsNothing gives the bridge a cut that states the end of the path
// and cannot be admitted. Mutation caught: an end read before the cut is admitted.
func TestAFailedCutEndsNothing(t *testing.T) {
	t.Parallel()
	s := startFlowSite(t)
	s.site.commit(t, s.next("epoch:a1", "2"), func(b *semreg.PublicationBatch) { b.GenerationFences = append(b.GenerationFences, s.on.fence()) })
	unread := errors.New("the lens cannot be read")
	for name, fail := range map[string]func(){
		"an invalid snapshot": func() { s.site.spoil = func(snapshot *semreg.Snapshot) { snapshot.Revisions.Facts = "99" } },
		"no lens":             func() { s.site.unread = unread },
	} {
		fail()
		if _, err := s.bridge.Refresh(s.ctx); err == nil {
			t.Fatalf("%s is admitted", name)
		}
		s.there(t, int64(4500))
		s.site.spoil, s.site.unread = nil, nil
	}
	s.refresh()
	s.gone(t)
}

// TestACandidateFlowIsNotServed gives a generator a flow that its owner publishes
// as a candidate: promoted, valid, available and fresh, and not qualified. It
// brings no endpoint, and is no value of a measurement that has begun. Mutation
// caught: a reading served without its qualification.
func TestACandidateFlowIsNotServed(t *testing.T) {
	t.Parallel()
	s := startFlowSite(t)
	unqualified := func(b *semreg.PublicationBatch) {
		b.FactUpserts[0].Quality.Qualification = semreg.QualificationCandidate
	}
	last := s.flow
	s.sample(t, s.on, 5200, unqualified, func(b *semreg.PublicationBatch) { b.FactWithdrawals = append(b.FactWithdrawals, last) })
	s.refresh()
	s.there(t, nil)

	on := s.next("epoch:a2", "1")
	s.sample(t, on, 5300, unqualified, func(b *semreg.PublicationBatch) {
		b.SourceRetirements = append(b.SourceRetirements, "epoch:a1")
		on.bind(b, "generator-a")
	})
	report := s.refresh()
	s.gone(t)
	if len(report.Refused) != 1 || report.Refused[0].ResourceID != "generator-a" {
		t.Errorf("refused %+v", report.Refused)
	}
}

// certified makes the candidate a value that a document states about the generator:
// observed, qualified, promoted and fresh, with a declared origin and no path.
func certified(candidate *semreg.FactCandidate) {
	evidence := plantEvidence("certificate")
	evidence[0].Kind = semreg.EvidenceKindCertification
	candidate.CandidateID += ":declared"
	candidate.BindingID, candidate.SourceEpochID, candidate.DriverGeneration = nil, nil, nil
	candidate.Origin, candidate.Evidence = semreg.OriginRef{OriginID: "origin:declared", Kind: semreg.OriginDeclared, Evidence: evidence}, evidence
}

// TestADeclaredFlowIsNotServed publishes a declared flow of generator-a through the
// kernel, beside the observed one and without it. Mutations caught: a declared value
// served as the measurement, one that makes the observed value ambiguous, one that
// keeps the part past the end of its path and one that begins a measurement.
func TestADeclaredFlowIsNotServed(t *testing.T) {
	t.Parallel()
	s := startFlowSite(t)
	root, sensor := s.endpoint("generator-b"), s.part("generator-b", heatpump.RoleFlowTemperature)
	var declared semreg.CandidateID
	s.site.commit(t, s.on, func(b *semreg.PublicationBatch) {
		candidate := s.site.observe(s.on, "generator-a", flowTemperature, celsius(4500))
		certified(&candidate)
		candidate.FreshnessPolicy.FreshForNS, candidate.FreshnessPolicy.RetainForNS = "1000000", "2000000"
		b.FactUpserts, declared = append(b.FactUpserts, candidate), candidate.CandidateID
	})
	if report := s.refresh(); len(report.Values) != 0 {
		t.Errorf("reported beside the observed flow: %+v", report.Values)
	}
	s.there(t, int64(4500))

	s.lose(t)
	if report := s.refresh(); len(report.Values) != 0 {
		t.Errorf("reported without the observed flow: %+v", report.Values)
	}
	s.there(t, nil)

	on := s.next("epoch:a2", "1")
	s.site.commit(t, on, func(b *semreg.PublicationBatch) { b.SourceRetirements = append(b.SourceRetirements, "epoch:a1") })
	report := s.refresh()
	s.gone(t)
	if len(report.Refused) != 1 || report.Refused[0].ResourceID != "generator-a" {
		t.Errorf("refused %+v", report.Refused)
	}

	s.sample(t, on, 4700, func(b *semreg.PublicationBatch) {
		on.bind(b, "generator-a")
		b.FactWithdrawals = append(b.FactWithdrawals, declared)
	})
	s.refresh()
	s.there(t, int64(4700))
	s.other(t, root, sensor)
}

// TestAWithdrawalOnAnotherPathEndsNothing withdraws the flow of generator-a on a
// path that never gave its value, while the path that did stays current without a
// sample, and then on that path. The thermal pack takes no candidate without a
// value, so the lens makes each one withdrawn. Mutations caught: a withdrawal of
// any path that ends the part, and one of its own path that does not.
func TestAWithdrawalOnAnotherPathEndsNothing(t *testing.T) {
	t.Parallel()
	s := startFlowSite(t)
	own, other := s.on, path{"source:c", "epoch:c1", "1", "binding:c1"}
	withdraw := func(on path, further ...func(*semreg.PublicationBatch)) {
		t.Helper()
		s.sample(t, on, 4600, further...)
		s.site.withdrawn = append(s.site.withdrawn, s.flow)
	}
	s.lose(t)
	s.refresh()
	s.there(t, nil)
	withdraw(other, func(b *semreg.PublicationBatch) { other.bind(b, "generator-a") })
	s.refresh()
	s.there(t, nil)

	withdraw(own)
	s.refresh()
	s.gone(t)
}

// TestAnExpiredSampleOfAnotherPathPreventsNoWithdrawal withdraws the flow of
// generator-a on the path that gave its value, while another path has only an
// expired sample. Mutation caught: an end that every candidate has to state.
func TestAnExpiredSampleOfAnotherPathPreventsNoWithdrawal(t *testing.T) {
	t.Parallel()
	s := startFlowSite(t)
	own, other := s.on, path{"source:c", "epoch:c1", "1", "binding:c1"}
	first := s.flow
	s.sample(t, other, 4500, func(b *semreg.PublicationBatch) { other.bind(b, "generator-a") })
	s.site.now += 2000
	s.sample(t, own, 4500, func(b *semreg.PublicationBatch) { b.FactWithdrawals = append(b.FactWithdrawals, first) })
	s.refresh()
	s.there(t, int64(4500))

	s.site.withdrawn = append(s.site.withdrawn, s.flow)
	s.site.commit(t, own, func(*semreg.PublicationBatch) {})
	s.refresh()
	s.gone(t)
}
