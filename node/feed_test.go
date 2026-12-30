package node_test

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/fabrictest"

	"github.com/Project-Helianthus/helianthus-matterreg/node"
	"github.com/Project-Helianthus/helianthus-matterreg/node/nodetest"
	"github.com/Project-Helianthus/helianthus-matterreg/publication"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/catalog"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/batterystorage"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/pilot"
)

const dimension = "synthetic.dimension"

func publishBatteryEvaluationCut(t *testing.T, p *plant, freshFor, revision semreg.Uint64, wantFreshness semreg.Freshness) {
	t.Helper()
	snapshot, err := p.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	measured := []semreg.DefinitionID{"storage.state.soc", "storage.pack.voltage"}
	for i := range snapshot.Facts {
		envelope := &snapshot.Facts[i]
		if !slices.Contains(measured, envelope.Key.FactID) || *envelope.Key.Dimensions[0].Value.Text != packID {
			continue
		}
		candidate := &envelope.Candidates[0]
		candidate.Quality.Freshness = semreg.FreshnessUnknown
		candidate.Times.SourceAt = ptrOf(plantTime(-1))
		candidate.FreshnessPolicy.FreshForNS = freshFor
		candidate.Revision, envelope.Revision = revision, revision
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var body plantObject
	if err := decoder.Decode(&body); err != nil {
		t.Fatal(err)
	}
	delete(body, "snapshot_id")
	digest, err := semreg.DigestRecord(body)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.SnapshotID = semreg.SnapshotID(digest)
	members := []semreg.Snapshot{snapshot}
	cut, err := graph.AssembleCut(members, p.catalog, graph.CutComplete)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.store.Retain(cut, members, p.catalog); err != nil {
		t.Fatal(err)
	}
	ref := graph.CutRef{CutID: cut.ID(), Completeness: graph.CutComplete}
	p.members[ref.CutID] = snapshot
	p.commits = append(p.commits, ref)

	request := electricalLenses()[4]
	request.Entry.Resource = packID
	lens, err := p.RetrieveLens(t.Context(), ref, request)
	if err != nil {
		t.Fatal(err)
	}
	wantAvailability := semreg.AvailabilityAvailable
	if wantFreshness == semreg.FreshnessStale {
		wantAvailability = semreg.AvailabilityDegraded
	}
	for _, element := range measured {
		index := slices.IndexFunc(lens.Facts, func(f graph.LensFact) bool { return f.Subject == packID && f.Key.FactID == element })
		if index < 0 {
			t.Fatalf("no lens fact for %s", element)
		}
		fact := lens.Facts[index]
		candidate := fact.Candidates[0]
		if candidate.Quality.Freshness != semreg.FreshnessUnknown || candidate.Times.SourceAt == nil || candidate.Times.ReceiptMonotonic != plantClock("5") {
			t.Fatalf("%s lost original freshness or timing: %+v", element, candidate)
		}
		want := semreg.EvaluatedFact{CandidateID: candidate.CandidateID, CandidateRevision: revision, Freshness: wantFreshness, EffectiveAvailability: wantAvailability}
		if len(fact.Candidates) != 1 || !slices.Equal(fact.Evaluation, []semreg.EvaluatedFact{want}) {
			t.Fatalf("%s evaluation %+v, want %+v", element, fact.Evaluation, want)
		}
	}
}

func TestBatteryReadsUseCurrentLensEvaluation(t *testing.T) {
	const otherPack = "pack-b"
	p := newPlant(t)
	p.add("site", "resource.site", "")
	p.pack(packID)
	p.pack(otherPack)
	p.set(otherPack, "storage.state.soc", quantityOf("4", -1, "unit.ratio"))
	p.set(otherPack, "storage.pack.voltage", quantityOf("48", 0, "unit.volt"))
	publishBatteryEvaluationCut(t, p, "30", "1", semreg.FreshnessFresh)

	source, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)
	cfg := nodetest.Config(f.Dir)
	cfg.Input, cfg.Profiles = p, source.Profiles()
	cfg.Roster = []publication.Row{
		{Element: "storage.state.soc", Kind: "attribute", Disposition: publication.Transformed},
		{Element: "storage.pack.voltage", Kind: "attribute", Disposition: publication.Transformed},
	}
	lenses := electricalLenses()
	cfg.Lens, cfg.Join = lenses[0], lenses[1:]
	bridge, err := node.NewWith(cfg, f.Launcher)
	if err != nil {
		t.Fatal(err)
	}
	ctx := bounded(t)
	if err := bridge.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	_, pair := f.Commission(ctx)
	read := &heating{t: t, ctx: ctx, site: f.Site, pair: pair, bridge: bridge}
	percent, voltage := read.part(packID, batterystorage.RolePowerSourceBattery), read.part(packID, batterystorage.RoleElectricalSensorDC)
	otherPercent, otherVoltage := read.part(otherPack, batterystorage.RolePowerSourceBattery), read.part(otherPack, batterystorage.RoleElectricalSensorDC)
	// 0.645 ratio is 129 half-percent units. 51.2 V is 51,200 mV.
	read.expect(percent, clusterPowerSrc, map[uint32]any{0x0C: uint64(129)})
	read.expect(voltage, clusterElecPwr, map[uint32]any{4: int64(51200)})

	// The new revision has a stricter owner policy and keeps the original receipt.
	publishBatteryEvaluationCut(t, p, "2", "2", semreg.FreshnessStale)
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	read.expect(percent, clusterPowerSrc, map[uint32]any{0x0C: nil})
	read.expect(voltage, clusterElecPwr, map[uint32]any{4: nil})
	read.expect(otherPercent, clusterPowerSrc, map[uint32]any{0x0C: uint64(80)})
	read.expect(otherVoltage, clusterElecPwr, map[uint32]any{4: int64(48000)})
}

func zoneItem(id string, kelvin *string) nodetest.Item {
	item := nodetest.Item{ID: id, Kind: nodetest.KindZone}
	fact := nodetest.Fact{Element: nodetest.ElementTemperature, Dimension: dimension}
	if kelvin != nil {
		fact.Value = nodetest.Kelvin(*kelvin, -2)
	}
	item.Facts = []nodetest.Fact{fact}
	return item
}

func text(s string) *string { return &s }

func TestRefreshWithoutAnInputIsRefused(t *testing.T) {
	f := newFixture(t)
	ctx := bounded(t)
	bridge := f.Start(ctx)
	if _, err := bridge.Refresh(ctx); err != node.ErrNoInput {
		t.Fatalf("refresh without an input: %v", err)
	}
}

func TestThermalZoneInKelvinReachesTheControllerAsCentiCelsius(t *testing.T) {
	f := newFixture(t)
	f.Input = nodetest.NewInput()
	ctx := bounded(t)
	f.Input.Publish([]nodetest.Item{zoneItem("zone-a", text("29415"))}, nil)
	bridge := f.Start(ctx)
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	_, pair := f.Commission(ctx)
	if v, null := nodetest.ReadInt(ctx, t, f.Site, pair, 2, nodetest.ClusterTemperature, nodetest.AttrMeasured); null || v != 2100 {
		t.Fatalf("294.15 K reads %d null=%v, want 2100", v, null)
	}
	if f.Input.Captures != 1 || f.Input.Retrieved != 1 {
		t.Fatalf("captures %d lens reads %d", f.Input.Captures, f.Input.Retrieved)
	}
}

func TestRefreshReportsChangedValueAndUnchangedIsSilent(t *testing.T) {
	f := newFixture(t)
	f.Input = nodetest.NewInput()
	ctx := bounded(t)
	f.Input.Publish([]nodetest.Item{zoneItem("zone-a", text("29415"))}, nil)
	bridge := f.Start(ctx)
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	_, pair := f.Commission(ctx)
	var mu sync.Mutex
	var reports []int64
	ceiling := time.Minute
	sub, err := fabrictest.Subscribe(ctx, pair, fabrictest.SubscribeRequest{
		Attributes:         []fabrictest.AttributePath{client.AttributeAt(2, nodetest.ClusterTemperature, nodetest.AttrMeasured)},
		MaxIntervalCeiling: &ceiling,
		Updated: func(r *fabrictest.Report) error {
			mu.Lock()
			defer mu.Unlock()
			for _, a := range r.Attributes {
				reports = append(reports, a.Value.El.Int)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sub.Close)
	count := func() []int64 { mu.Lock(); defer mu.Unlock(); return slices.Clone(reports) }
	if got := count(); !slices.Equal(got, []int64{2100}) {
		t.Fatalf("priming %v", got)
	}
	f.Input.Publish([]nodetest.Item{zoneItem("zone-a", text("29515"))}, nil)
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.Site.Eventually(ctx, "changed value report", func() bool { return len(count()) == 2 }); err != nil {
		t.Fatal(err)
	}
	if got := count(); !slices.Equal(got, []int64{2100, 2200}) {
		t.Fatalf("reports %v", got)
	}
	f.Input.Publish([]nodetest.Item{zoneItem("zone-a", text("29515"))}, nil)
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.Site.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if got := count(); len(got) != 2 {
		t.Fatalf("an unchanged value sent a report: %v", got)
	}
	f.Input.Publish([]nodetest.Item{zoneItem("zone-a", nil)}, nil)
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if _, null := nodetest.ReadInt(ctx, t, f.Site, pair, 2, nodetest.ClusterTemperature, nodetest.AttrMeasured); !null {
		t.Fatal("a value that became unknown is not null")
	}
}

func TestRefreshAfterRestartCapturesAgainAndKeepsNumbers(t *testing.T) {
	f := newFixture(t)
	f.Input = nodetest.NewInput()
	ctx := bounded(t)
	f.Input.Publish([]nodetest.Item{zoneItem("zone-b", text("29415")), zoneItem("zone-a", text("29415"))}, nil)
	bridge := f.Start(ctx)
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	before := bridge.Numbers()
	if err := bridge.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	bridge = f.Start(ctx)
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, bridge.Numbers()) || f.Input.Captures != 2 {
		t.Fatalf("numbers %v then %v, captures %d", before, bridge.Numbers(), f.Input.Captures)
	}
}

func TestExclusionOverCASEThroughTheFeed(t *testing.T) {
	f := newFixture(t)
	f.Input = nodetest.NewInput()
	ctx := bounded(t)
	build := func(kelvin string, tolerance string) []nodetest.Item {
		both := zoneItem("zone-a", text(kelvin))
		both.Facts = append(both.Facts, nodetest.Fact{Element: nodetest.ElementTolerance, Value: nodetest.Kelvin(tolerance, 0), Dimension: dimension})
		unadmitted := nodetest.Item{ID: "zone-x", Kind: nodetest.KindUnmapped, Facts: []nodetest.Fact{{Element: nodetest.ElementUnrostered, Value: nodetest.Kelvin("29415", -2), Dimension: dimension}}}
		return []nodetest.Item{both, unadmitted}
	}
	f.Input.Publish(build("29415", "7"), nil)
	bridge := f.Start(ctx)
	report, err := bridge.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []publication.Withholding{
		{ResourceID: "zone-a", Element: nodetest.ElementTolerance, Reason: publication.ReasonUnmapped},
		{ResourceID: "zone-x", Element: nodetest.ElementUnrostered, Reason: publication.ReasonUnmapped},
	}
	if !reflect.DeepEqual(report.Withheld, want) {
		t.Fatalf("withheld %+v", report.Withheld)
	}
	if _, ok := bridge.Numbers()["zone-x"]; ok {
		t.Fatal("a wholly unadmitted resource has an endpoint")
	}
	_, pair := f.Commission(ctx)
	if _, err := fabrictest.Read(ctx, pair, client.AttributeAt(2, nodetest.ClusterTemperature, nodetest.AttrTolerance)); err == nil {
		t.Fatal("the unadmitted optional attribute is served")
	}
	var mu sync.Mutex
	var attrs []uint32
	ceiling := time.Minute
	sub, err := fabrictest.Subscribe(ctx, pair, fabrictest.SubscribeRequest{
		Attributes: []fabrictest.AttributePath{
			client.AttributeAt(2, nodetest.ClusterTemperature, nodetest.AttrMeasured),
			client.AttributeAt(2, nodetest.ClusterTemperature, nodetest.AttrTolerance),
		},
		MaxIntervalCeiling: &ceiling,
		Updated: func(r *fabrictest.Report) error {
			mu.Lock()
			defer mu.Unlock()
			for _, a := range r.Attributes {
				attrs = append(attrs, a.Path.Attribute)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sub.Close)
	mu.Lock()
	primed := len(attrs)
	mu.Unlock()
	f.Input.Publish(build("29515", "9"), nil)
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.Site.Eventually(ctx, "admitted report", func() bool { mu.Lock(); defer mu.Unlock(); return len(attrs) > primed }); err != nil {
		t.Fatal(err)
	}
	if err := f.Site.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, id := range attrs[primed:] {
		if id != nodetest.AttrMeasured {
			t.Fatalf("a report carried attribute 0x%04X", id)
		}
	}
}

func TestCompositionReportFromTheLensEqualsTheHandWrittenRecord(t *testing.T) {
	f := newFixture(t)
	f.Input = nodetest.NewInput()
	ctx := bounded(t)
	assembly := nodetest.Item{ID: "assembly-a", Kind: nodetest.KindAssembly, Facts: []nodetest.Fact{
		{Element: nodetest.ElementPartValue, Value: nodetest.Kelvin("29015", -2), Dimension: dimension},
		{Element: nodetest.ElementBackupValue, Value: nodetest.Kelvin("29115", -2), Dimension: dimension},
	}}
	zone := zoneItem("zone-a", text("29415"))
	zone.Component, zone.Depth = true, 1
	f.Input.Publish([]nodetest.Item{zone, assembly}, []nodetest.Relation{{Definition: "contains", From: "assembly-a", To: "zone-a"}})
	bridge := f.Start(ctx)
	report, err := bridge.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rows := []string{"Temperature Measurement.MeasuredValue", "Temperature Measurement.MinMeasuredValue", "Temperature Measurement.MaxMeasuredValue"}
	want := []node.EndpointReport{
		{
			ResourceIDs: []string{"assembly-a"}, RelationKeys: []string{"contains:assembly-a>zone-a"}, Kind: nodetest.KindAssembly, DeviceType: 0x0013,
			Elements: []string{nodetest.ElementBackupValue, nodetest.ElementPartValue},
			Parts: []node.PartReport{
				{OwnerResourceID: "assembly-a", Role: nodetest.PartSensor, Key: node.PartKey("assembly-a", nodetest.PartSensor).String(), DeviceType: 0x0302, Rows: rows},
				{OwnerResourceID: "assembly-a", Role: nodetest.PartBackup, Key: node.PartKey("assembly-a", nodetest.PartBackup).String(), DeviceType: 0x0302, Rows: rows},
			},
		},
		{
			ResourceIDs: []string{"zone-a"}, RelationKeys: []string{"contains:assembly-a>zone-a"}, Kind: nodetest.KindZone, DeviceType: 0x0302,
			Elements: []string{nodetest.ElementTemperature},
		},
	}
	if !reflect.DeepEqual(report.Endpoints, want) {
		t.Fatalf("composition report\n got %+v\nwant %+v", report.Endpoints, want)
	}
	numbers := bridge.Numbers()
	if numbers["assembly-a"] >= numbers["zone-a"] {
		t.Fatalf("an equipment resource is numbered after a component: %v", numbers)
	}
}

func TestShippedPilotIsWithheldWithItsMissingRowsNamed(t *testing.T) {
	source, err := composition.Load()
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)
	f.Input = nodetest.NewInput()
	cfg := nodetest.Config(f.Dir)
	cfg.Input = f.Input
	cfg.Profiles = nil
	profile, ok := source.Lookup(pilot.ResourceKind)
	if !ok {
		t.Fatal("no pilot profile")
	}
	cfg.Profiles = []composition.Profile{profile}
	cfg.Roster = []publication.Row{{Element: "evse.ac.current", Kind: "attribute", Disposition: publication.Transformed}}
	var want []string
	for _, row := range pilot.Rows() {
		if row.Mandatory && row.Origin == pilot.OriginMissing && !(row.AttributeID >= 0xFFF8 && row.AttributeID < 0xFFFC) && row.AttributeID != 0xFFFD {
			name := row.ClusterName + "." + row.Name
			if row.Field != "" {
				name += "." + row.Field
			}
			want = append(want, name)
		}
	}
	sort.Strings(want)
	if len(want) == 0 {
		t.Fatal("the shipped pilot has no missing mandatory row")
	}
	f.Input.Publish([]nodetest.Item{{ID: "phase-a", Kind: pilot.ResourceKind, Facts: []nodetest.Fact{{Element: "evse.ac.current", Dimension: "evse.dimension.phase"}}}}, nil)
	ctx := bounded(t)
	bridge, err := node.NewWith(cfg, f.Launcher)
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bridge.Stop(ctx) })
	report, err := bridge.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Endpoints) != 0 || len(bridge.Numbers()) != 0 {
		t.Fatalf("the shipped pilot published an endpoint: %+v", report.Endpoints)
	}
	if len(report.Refused) != 1 || report.Refused[0].ResourceID != "phase-a" || !reflect.DeepEqual(report.Refused[0].Missing, want) {
		t.Fatalf("refused %+v\nwant missing %v", report.Refused, want)
	}
}

func TestRefreshAfterResyncReadsCommitsAgainAndDoesNotRecapture(t *testing.T) {
	f := newFixture(t)
	f.Input = nodetest.NewInput()
	ctx := bounded(t)
	f.Input.Publish([]nodetest.Item{zoneItem("zone-a", text("29415"))}, nil)
	bridge := f.Start(ctx)
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	f.Input.Reincarnate()
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if f.Input.Captures != 2 {
		t.Fatalf("captures %d after a resync, want 2", f.Input.Captures)
	}
	f.Input.Publish([]nodetest.Item{zoneItem("zone-a", text("29515"))}, nil)
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if f.Input.Captures != 2 {
		t.Fatalf("captures %d, the bridge recaptured instead of resuming", f.Input.Captures)
	}
	_, pair := f.Commission(ctx)
	if v, null := nodetest.ReadInt(ctx, t, f.Site, pair, 2, nodetest.ClusterTemperature, nodetest.AttrMeasured); null || v != 2200 {
		t.Fatalf("reads %d null=%v, want 2200", v, null)
	}
}

// relationInput is the synthetic input with what the lens of a real host states
// beside it: the core type and the orientation of each relation, by its
// definition, and the symbol of a fact dimension written as "id=token".
type relationInput struct {
	*nodetest.Input
	core        map[string]graph.CoreType
	orientation map[string]graph.Orientation
}

func (in relationInput) RetrieveLens(ctx context.Context, ref graph.CutRef, request graph.LensRequest) (graph.LensResult, error) {
	result, err := in.Input.RetrieveLens(ctx, ref, request)
	if err != nil {
		return result, err
	}
	result.Relations, result.Facts = slices.Clone(result.Relations), slices.Clone(result.Facts)
	for i := range result.Relations {
		relation := &result.Relations[i]
		relation.CoreType = in.core[string(relation.Definition.ID)]
		relation.Orientation = graph.OrientationAsCore
		if orientation, ok := in.orientation[string(relation.Definition.ID)]; ok {
			relation.Orientation = orientation
		}
	}
	for i := range result.Facts {
		fact := &result.Facts[i]
		for _, dimension := range fact.Key.Dimensions {
			if id, token, ok := strings.Cut(string(dimension.ID), "="); ok {
				fact.Key.Dimensions = []semreg.Dimension{{ID: semreg.DefinitionID(id), Value: semreg.Value{
					Kind: semreg.ValueSymbol, Symbol: &semreg.Symbol{Namespace: semreg.DefinitionID(id), Token: token, Known: true},
				}}}
			}
		}
	}
	return result, nil
}

const (
	kindPhase     = "resource.phase"
	kindConnector = "resource.connector"
)

// newRelationInput knows one containing relation, its inverse form and one
// relation that contains nothing.
func newRelationInput() relationInput {
	return relationInput{
		Input:       nodetest.NewInput(),
		core:        map[string]graph.CoreType{"synthetic.contains": graph.CoreContains, "synthetic.part_of": graph.CoreContains, "synthetic.groups": graph.CoreGroups},
		orientation: map[string]graph.Orientation{"synthetic.part_of": graph.OrientationInverse},
	}
}

func phase(id string, kelvin *string) nodetest.Item {
	item := zoneItem(id, kelvin)
	item.Kind, item.Component, item.Depth = kindPhase, true, 1
	return item
}

// inverterProfile is the complete synthetic temperature profile under the
// inverter kind, so that one mandatory attribute stands for any measurement.
func inverterProfile() composition.Profile {
	for _, profile := range nodetest.Profiles() {
		if profile.Kind == nodetest.KindZone {
			profile.Kind = inverterKind
			return profile
		}
	}
	return composition.Profile{}
}

func startOn(ctx context.Context, t *testing.T, f *nodetest.Fixture, input relationInput, profiles ...composition.Profile) *node.Bridge {
	t.Helper()
	cfg := nodetest.Config(f.Dir)
	cfg.Input, cfg.Profiles = input, profiles
	bridge, err := node.NewWith(cfg, f.Launcher)
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.Start(ctx); err != nil {
		t.Fatal(err)
	}
	return bridge
}

func TestPhaseFactReachesTheEndpointOfItsInverterAndAnUnrelatedPhaseDoesNot(t *testing.T) {
	f := newFixture(t)
	ctx := bounded(t)
	input := newRelationInput()
	inverter := func(id string) nodetest.Item { return nodetest.Item{ID: id, Kind: inverterKind} }
	connector := nodetest.Item{ID: "connector-c", Kind: kindConnector, Component: true, Depth: 1}
	items := func(first string) []nodetest.Item {
		return []nodetest.Item{
			inverter("inv-a"), inverter("inv-b"), inverter("inv-c"), inverter("inv-d"),
			phase("phase-a", text(first)), phase("phase-b", text("29515")), phase("phase-c", text("29615")),
			phase("phase-loose", text("30015")), phase("phase-grouped", text("30115")), connector,
		}
	}
	relations := []nodetest.Relation{
		{Definition: "synthetic.contains", From: "inv-a", To: "phase-a"},
		{Definition: "synthetic.part_of", From: "phase-b", To: "inv-b"},
		{Definition: "synthetic.contains", From: "inv-c", To: "connector-c"},
		{Definition: "synthetic.contains", From: "connector-c", To: "phase-c"},
		{Definition: "synthetic.groups", From: "inv-d", To: "phase-grouped"},
	}
	first := items("29415")
	for i := range first {
		if first[i].ID == "phase-b" {
			first[i].Facts = append(first[i].Facts, nodetest.Fact{Element: "synthetic.unnamed"})
		}
	}
	input.Publish(first, relations)
	bridge := startOn(ctx, t, f, input, inverterProfile())
	report, err := bridge.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var composed [][]string
	for _, endpoint := range report.Endpoints {
		composed = append(composed, endpoint.ResourceIDs)
	}
	if want := [][]string{{"inv-a", "phase-a"}, {"inv-b", "phase-b"}, {"inv-c", "phase-c"}}; !reflect.DeepEqual(composed, want) {
		t.Fatalf("endpoints %v, want %v; refused %+v", composed, want, report.Refused)
	}
	if got := report.Endpoints[1].Elements; !slices.Equal(got, []string{nodetest.ElementTemperature}) {
		t.Fatalf("elements %v: a fact no row names left its phase", got)
	}
	if want := []string{"synthetic.contains:connector-c>phase-c", "synthetic.contains:inv-c>connector-c"}; !slices.Equal(report.Endpoints[2].RelationKeys, want) {
		t.Fatalf("relation keys %v, want %v", report.Endpoints[2].RelationKeys, want)
	}
	reasons := map[string]string{}
	for _, refusal := range report.Refused {
		reasons[refusal.ResourceID] = refusal.Reason
	}
	noProfile := "no composition profile for kind " + kindPhase
	if want := map[string]string{"phase-loose": noProfile, "phase-grouped": noProfile}; !reflect.DeepEqual(reasons, want) {
		t.Fatalf("refused %v, want %v", reasons, want)
	}
	_, pair := f.Commission(ctx)
	numbers := nodetest.RootNumbers(bridge, "inv-a", "inv-b", "inv-c")
	read := func(want map[string]int64) {
		t.Helper()
		for id, value := range want {
			if got, null := nodetest.ReadInt(ctx, t, f.Site, pair, numbers[id], nodetest.ClusterTemperature, nodetest.AttrMeasured); null || got != value {
				t.Errorf("%s reads %d null=%v, want %d", id, got, null, value)
			}
		}
	}
	read(map[string]int64{"inv-a": 2100, "inv-b": 2200, "inv-c": 2300})
	input.Publish(items("29715"), relations)
	if _, err := bridge.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	read(map[string]int64{"inv-a": 2400, "inv-b": 2200, "inv-c": 2300})
}

func TestOwnFactIsPreferredAndPhasesAreNotSummed(t *testing.T) {
	f := newFixture(t)
	ctx := bounded(t)
	input := newRelationInput()
	own := zoneItem("inv-own", text("29415"))
	own.Kind = inverterKind
	unknown := zoneItem("inv-unknown", nil)
	unknown.Kind = inverterKind
	outer, inner := nodetest.Item{ID: "inv-outer", Kind: inverterKind}, zoneItem("zone-inner", text("29915"))
	input.Publish([]nodetest.Item{
		own, unknown, {ID: "inv-two", Kind: inverterKind}, outer, inner,
		phase("phase-own", text("29515")), phase("phase-unknown", text("29515")),
		phase("phase-one", text("29515")), phase("phase-two", text("29615")), phase("phase-inner", text("29715")),
	}, []nodetest.Relation{
		{Definition: "synthetic.contains", From: "inv-own", To: "phase-own"},
		{Definition: "synthetic.contains", From: "inv-unknown", To: "phase-unknown"},
		{Definition: "synthetic.contains", From: "inv-two", To: "phase-one"},
		{Definition: "synthetic.contains", From: "inv-two", To: "phase-two"},
		{Definition: "synthetic.contains", From: "inv-outer", To: "zone-inner"},
		{Definition: "synthetic.contains", From: "zone-inner", To: "phase-inner"},
	})
	zoneProfile := nodetest.Profiles()[0]
	bridge := startOn(ctx, t, f, input, inverterProfile(), zoneProfile)
	report, err := bridge.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Endpoints) != 4 {
		t.Fatalf("endpoints %+v refused %+v", report.Endpoints, report.Refused)
	}
	if len(report.Refused) != 0 {
		t.Fatalf("refused %+v", report.Refused)
	}
	_, pair := f.Commission(ctx)
	numbers := nodetest.RootNumbers(bridge, "inv-own", "inv-unknown", "inv-two", "zone-inner")
	for id, want := range map[string]struct {
		value int64
		null  bool
	}{"inv-own": {2100, false}, "inv-unknown": {0, true}, "inv-two": {0, true}, "zone-inner": {2600, false}} {
		got, null := nodetest.ReadInt(ctx, t, f.Site, pair, numbers[id], nodetest.ClusterTemperature, nodetest.AttrMeasured)
		if null != want.null || (!null && got != want.value) {
			t.Errorf("%s reads %d null=%v, want %+v", id, got, null, want)
		}
	}
	if _, ok := bridge.Numbers()["inv-outer"]; ok {
		t.Error("the facts of a phase passed the resource that has its own endpoint")
	}
}

func TestOnePhaseDoesNotStandForItsInverterWhenAnotherHasNoValue(t *testing.T) {
	f := newFixture(t)
	ctx := bounded(t)
	input := newRelationInput()
	input.Publish([]nodetest.Item{
		{ID: "inv-first", Kind: inverterKind}, {ID: "inv-last", Kind: inverterKind}, {ID: "inv-single", Kind: inverterKind},
		phase("phase-first-one", text("29515")), phase("phase-first-two", nil),
		phase("phase-last-one", nil), phase("phase-last-two", text("29515")),
		phase("phase-single", text("29515")),
	}, []nodetest.Relation{
		{Definition: "synthetic.contains", From: "inv-first", To: "phase-first-one"},
		{Definition: "synthetic.contains", From: "inv-first", To: "phase-first-two"},
		{Definition: "synthetic.contains", From: "inv-last", To: "phase-last-one"},
		{Definition: "synthetic.contains", From: "inv-last", To: "phase-last-two"},
		{Definition: "synthetic.contains", From: "inv-single", To: "phase-single"},
	})
	bridge := startOn(ctx, t, f, input, inverterProfile())
	report, err := bridge.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Endpoints) != 3 || len(report.Refused) != 0 {
		t.Fatalf("endpoints %+v refused %+v", report.Endpoints, report.Refused)
	}
	_, pair := f.Commission(ctx)
	numbers := nodetest.RootNumbers(bridge, "inv-first", "inv-last", "inv-single")
	for id, wantNull := range map[string]bool{"inv-first": true, "inv-last": true, "inv-single": false} {
		got, null := nodetest.ReadInt(ctx, t, f.Site, pair, numbers[id], nodetest.ClusterTemperature, nodetest.AttrMeasured)
		if null != wantNull || (!null && got != 2200) {
			t.Errorf("%s reads %d null=%v, want null=%v", id, got, null, wantNull)
		}
	}
}

func TestAbsentFactIsMissingAndAFactWithoutAValueIsNull(t *testing.T) {
	f := newFixture(t)
	ctx := bounded(t)
	input := newRelationInput()
	profile := inverterProfile()
	profile.Attributes = slices.Clone(profile.Attributes)
	for i := range profile.Attributes {
		if profile.Attributes[i].Name == "MeasuredValue" {
			profile.Attributes[i].DimensionValue = "one"
		}
	}
	item := func(id, dimension string, value *semreg.Value) nodetest.Item {
		return nodetest.Item{ID: id, Kind: inverterKind, Facts: []nodetest.Fact{{Element: nodetest.ElementTemperature, Dimension: dimension, Value: value}}}
	}
	input.Publish([]nodetest.Item{
		item("inv-inexact", dimension+"=one", nodetest.Kelvin("294155", -3)),
		item("inv-other", dimension+"=two", nodetest.Kelvin("29415", -2)),
		item("inv-unvalued", dimension+"=one", nil),
		item("inv-valued", dimension+"=one", nodetest.Kelvin("29415", -2)),
	}, nil)
	bridge := startOn(ctx, t, f, input, profile)
	report, err := bridge.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Refused) != 1 || report.Refused[0].ResourceID != "inv-other" || !slices.Equal(report.Refused[0].Missing, []string{"Temperature Measurement.MeasuredValue"}) {
		t.Fatalf("refused %+v", report.Refused)
	}
	want := []node.ValueRefusal{{
		ResourceID: "inv-inexact", Row: "Temperature Measurement.MeasuredValue", Element: nodetest.ElementTemperature, Reason: node.ErrInexact.Error(),
	}}
	if !reflect.DeepEqual(report.Values, want) {
		t.Fatalf("value refusals %+v", report.Values)
	}
	_, pair := f.Commission(ctx)
	numbers := nodetest.RootNumbers(bridge, "inv-inexact", "inv-unvalued", "inv-valued")
	for id, wantNull := range map[string]bool{"inv-inexact": true, "inv-unvalued": true, "inv-valued": false} {
		got, null := nodetest.ReadInt(ctx, t, f.Site, pair, numbers[id], nodetest.ClusterTemperature, nodetest.AttrMeasured)
		if null != wantNull || (!null && got != 2100) {
			t.Errorf("%s reads %d null=%v", id, got, null)
		}
	}
}
