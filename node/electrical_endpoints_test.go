package node_test

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"
	"thingfabric.dev/go-fabric/cluster/spec"
	"thingfabric.dev/go-fabric/cluster/spec/deviceenergymanagement"
	"thingfabric.dev/go-fabric/cluster/spec/electricalenergymeasurement"
	"thingfabric.dev/go-fabric/cluster/spec/electricalpowermeasurement"
	"thingfabric.dev/go-fabric/cluster/spec/energyevse"
	"thingfabric.dev/go-fabric/cluster/spec/energyevsemode"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/im"

	"github.com/Project-Helianthus/helianthus-matterreg/command"
	"github.com/Project-Helianthus/helianthus-matterreg/node"
	"github.com/Project-Helianthus/helianthus-matterreg/node/nodetest"
	"github.com/Project-Helianthus/helianthus-matterreg/publication"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/catalog"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/batterystorage"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/electricalsensor"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/evse"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/solarpower"
)

const (
	clusterEVSE     uint32 = 0x0099
	clusterEVSEMode uint32 = 0x009D

	plantAsset = "asset:plant"
	// matterEpoch is the start of the year 2000 in UTC.
	matterEpoch = 946684800
)

// electricalLenses are the requests of the driver.
func electricalLenses() []graph.LensRequest {
	request := func(lens semreg.DefinitionID, entry graph.EntryKind, depth int) graph.LensRequest {
		return graph.LensRequest{Lens: lens, Entry: graph.EntryPoint{Kind: entry}, Direction: graph.DirectionBoth, Depth: depth, PageSize: 50}
	}
	return []graph.LensRequest{
		request("lens.installation_hierarchy", graph.EntryLensRoots, 16),
		request("lens.thermal", graph.EntryLensRoots, 8), request("lens.provenance", graph.EntryLensRoots, 8),
		request("lens.energy_flow", graph.EntryLensRoots, 16), request("lens.energy_flow", graph.EntryResource, 16),
		request("lens.equipment_composition", graph.EntryLensRoots, 8), request("lens.equipment_composition", graph.EntryResource, 8),
	}
}

type plantFact struct {
	key   semreg.FactKey
	value *semreg.Value
}

// plant is a synthetic site in a real SemReg graph with the embedded catalog. It
// implements SemanticInput and ScopedOperations: an operation sets the facts its
// arguments name, on the resource the catalog gives as their subject.
type plant struct {
	mu        sync.Mutex
	catalog   *graph.Catalog
	elements  map[semreg.DefinitionID]graph.Element
	kinds     map[string]string
	resources []semreg.Resource
	relations []semreg.RelationInstance
	facts     map[string]plantFact
	// unstated names the elements whose source states no direction.
	unstated map[semreg.DefinitionID]bool
	store    *graph.CutStore
	members  map[semreg.Digest]semreg.Snapshot
	commits  []graph.CutRef
	routes   bool
	status   driver.OperationStatus
	readback func(element string, wished semreg.Value) semreg.Value
	requests []driver.OperationRequest
}

func newPlant(t *testing.T) *plant {
	t.Helper()
	embedded, err := graph.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	p := &plant{
		catalog: embedded, elements: map[semreg.DefinitionID]graph.Element{}, kinds: map[string]string{}, facts: map[string]plantFact{},
		store: graph.NewCutStore(nil), members: map[semreg.Digest]semreg.Snapshot{}, status: command.StatusReadbackConfirmed,
	}
	for _, element := range embedded.Elements() {
		p.elements[element.Ref.ID] = element
	}
	return p
}

func plantEvidence(label string) []semreg.EvidenceRef {
	sum := sha256.Sum256([]byte(label))
	return []semreg.EvidenceRef{{
		Owner: "owner.synthetic", Kind: "evidence.synthetic", Digest: semreg.Digest("sha256:" + hex.EncodeToString(sum[:])),
		Contract: "synthetic.contract/v1", Access: semreg.EvidenceAccessPublic, Redaction: semreg.RedactionNone,
	}}
}

func operatorOrigin(label string) semreg.OriginRef {
	return semreg.OriginRef{OriginID: semreg.OriginID("origin:" + label), Kind: semreg.OriginOperator, Evidence: plantEvidence("origin")}
}

// add states a resource. A component and an episode name their parent.
func (p *plant) add(id, kind, parent string) {
	class, ok := p.catalog.ResourceKindClass(semreg.DefinitionID(kind))
	if !ok {
		panic(kind)
	}
	anchor := semreg.ResourceAnchor{Class: class, Basis: semreg.AnchorOperatorSlot, Slot: ptrOf(id), Evidence: plantEvidence("anchor")}
	if parent != "" {
		anchor.Parent = ptrOf(semreg.ResourceID(parent))
	}
	p.kinds[id] = kind
	p.resources = append(p.resources, semreg.Resource{
		ResourceID: semreg.ResourceID(id), Kind: semreg.DefinitionID(kind), Anchor: anchor, State: semreg.ResourceCurrent, Origin: operatorOrigin(id), Revision: "1",
	})
}

func (p *plant) relate(definition, from, to string) {
	element, ok := p.elements[semreg.DefinitionID(definition)]
	if !ok {
		panic(definition)
	}
	p.relations = append(p.relations, semreg.RelationInstance{
		Definition: element.Ref, From: semreg.ResourceID(from), To: semreg.ResourceID(to), State: semreg.LinkQualified,
		BasisClass: semreg.RelationConfiguration, Basis: plantEvidence("relation"), Origin: operatorOrigin(from + "." + to), Revision: "1",
	})
}

// set states one fact. The catalog gives its pack and the dimension that names
// its subject. A nil value takes the fact away.
func (p *plant) set(id, element string, value *semreg.Value, qualifiers ...any) {
	entry, ok := p.elements[semreg.DefinitionID(element)]
	if !ok || entry.Fact == nil {
		panic(element)
	}
	subject, ok := p.catalog.FactSubject(entry.Ref.Owner.Pack, entry.Ref.ID)
	if !ok || !subject.Resolved {
		panic("no subject of " + element)
	}
	key := semreg.FactKey{PackID: entry.Ref.Owner.Pack.ID, PackVersion: entry.Ref.Owner.Pack.Version, FactID: entry.Ref.ID}
	key.Dimensions = []semreg.Dimension{{ID: subject.Dimension, Value: *textOf(id)}}
	for i := 0; i < len(qualifiers); i += 2 {
		key.Dimensions = append(key.Dimensions, semreg.Dimension{ID: semreg.DefinitionID(qualifiers[i].(string)), Value: dimensionValue(qualifiers[i+1])})
	}
	slices.SortFunc(key.Dimensions, func(a, b semreg.Dimension) int { return cmp.Compare(a.ID, b.ID) })
	name := canonical(key)
	if value == nil {
		delete(p.facts, name)
		return
	}
	if quantity := value.Quantity; quantity != nil && quantity.Number.Coefficient != "0" {
		// A snapshot takes a decimal only without trailing zeros.
		number := quantity.Number
		for strings.HasSuffix(number.Coefficient, "0") {
			number.Coefficient, number.Exponent10 = strings.TrimSuffix(number.Coefficient, "0"), number.Exponent10+1
		}
		value = quantityOf(number.Coefficient, number.Exponent10, quantity.Unit)
	}
	p.facts[name] = plantFact{key: key, value: value}
}

func canonical(value semreg.Record) string {
	raw, err := semreg.CanonicalJSON(value)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func plantTime(offset int) semreg.TimePoint {
	return semreg.TimePoint{UnixNanoseconds: semreg.Int64(fmt.Sprintf("%d", int64(observedAt+offset)*1e9)), ClockID: "clock.utc", UncertaintyNS: "0"}
}

func plantClock(nanoseconds string) semreg.MonotonicPoint {
	return semreg.MonotonicPoint{ClockEpochID: "clock:plant", Nanoseconds: semreg.Uint64(nanoseconds)}
}

type plantObject map[string]any

func (plantObject) Validate() error { return nil }

func (p *plant) snapshot() (semreg.Snapshot, error) {
	source, epoch, binding, generation := semreg.SourceID("source:plant"), semreg.SourceEpochID("epoch:plant"), semreg.NativeBindingID("binding:plant"), semreg.Uint64("1")
	s := semreg.Snapshot{
		Contract: semreg.ContractKernelV1, AssetID: plantAsset,
		Revisions:   semreg.RevisionVector{Semantic: semreg.Uint64(fmt.Sprint(len(p.commits) + 1)), Identity: "1", Facts: "1", Services: "1", Capabilities: "1", Structure: "1"},
		EvaluatedAt: plantTime(0), EvaluateMonotonic: plantClock("6"),
		Sources: []semreg.SourceDescriptor{{
			SourceID: source, SourceEpochID: epoch, ProtocolID: "protocol.synthetic", ProfileID: "profile.synthetic", ProfileVersion: "release-1",
			RegistryEvidence: plantEvidence("registry")[0], StartedAt: plantTime(0), State: semreg.SourceCurrent, Revision: "1",
		}},
		Bindings: []semreg.NativeBinding{{
			BindingID: binding, AssetID: plantAsset, SourceID: source, SourceEpochID: epoch, DriverGeneration: generation,
			NativeResource: plantEvidence("native")[0], State: semreg.BindingCurrent, Revision: "1",
		}},
		IdentityLinks: []semreg.IdentityLink{}, Facts: []semreg.FactEnvelope{}, Services: []semreg.ServiceInstance{}, Capabilities: []semreg.CapabilityInstance{},
		Fences: []semreg.GenerationFence{}, Resources: slices.Clone(p.resources), Relations: slices.Clone(p.relations),
		Cursors: []semreg.PublicationCursor{{SourceID: source, SourceEpochID: epoch, DriverGeneration: generation, LastSequence: "1", LastBatchDigest: plantEvidence("batch")[0].Digest}},
	}
	for i, name := range slices.Sorted(maps.Keys(p.facts)) {
		fact := p.facts[name]
		origin := semreg.OriginRef{
			OriginID: semreg.OriginID(fmt.Sprintf("origin:fact:%d", i)), Kind: semreg.OriginNativeObservation, SourceID: &source, SourceEpochID: &epoch,
			BindingID: &binding, Evidence: plantEvidence("fact"),
		}
		reasons := []semreg.DefinitionID{}
		if p.unstated[fact.key.FactID] {
			reasons = append(reasons, semreg.ReasonDirectionUnstated)
		}
		s.Facts = append(s.Facts, semreg.FactEnvelope{AssetID: plantAsset, Key: fact.key, Conflicts: []semreg.Conflict{}, Revision: "1", Candidates: []semreg.FactCandidate{{
			CandidateID: semreg.CandidateID(fmt.Sprintf("candidate:%d", i)), Key: fact.key, Value: fact.value,
			Quality: semreg.Quality{
				Assertion: semreg.AssertionObserved, Qualification: semreg.QualificationQualified, Promotion: semreg.PromotionPromoted, Validity: semreg.ValidityGood,
				Availability: semreg.AvailabilityAvailable, Freshness: semreg.FreshnessFresh, Reasons: reasons,
			},
			Times:           semreg.Times{ReceivedAt: plantTime(0), ReceiptMonotonic: plantClock("5"), EvaluatedAt: plantTime(0), EvaluateMonotonic: plantClock("6")},
			FreshnessPolicy: semreg.FreshnessPolicy{PolicyID: "policy:plant", Version: "1.0.0", FreshForNS: "30", RetainForNS: "300", MaxWallUncertaintyNS: "1"},
			BindingID:       &binding, SourceEpochID: &epoch, DriverGeneration: &generation, Origin: origin, Evidence: plantEvidence("fact"), Revision: "1",
		}}})
	}
	slices.SortFunc(s.Resources, func(a, b semreg.Resource) int { return cmp.Compare(a.ResourceID, b.ResourceID) })
	slices.SortFunc(s.Relations, func(a, b semreg.RelationInstance) int {
		return cmp.Or(cmp.Compare(canonical(a.Definition), canonical(b.Definition)), cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
	})
	raw, err := json.Marshal(s)
	if err != nil {
		return s, err
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var object plantObject
	if err := decoder.Decode(&object); err != nil {
		return s, err
	}
	delete(object, "snapshot_id")
	sum := sha256.Sum256([]byte(canonical(object)))
	s.SnapshotID = semreg.SnapshotID("sha256:" + hex.EncodeToString(sum[:]))
	return s, s.Validate()
}

// publish makes the present facts a new cut of the graph.
func (p *plant) publish() error {
	snapshot, err := p.snapshot()
	if err != nil {
		return err
	}
	cut, err := graph.AssembleCut([]semreg.Snapshot{snapshot}, p.catalog, graph.CutComplete)
	if err != nil {
		return err
	}
	if err := p.store.Retain(cut, []semreg.Snapshot{snapshot}, p.catalog); err != nil {
		return err
	}
	p.members[cut.ID()] = snapshot
	p.commits = append(p.commits, graph.CutRef{CutID: cut.ID(), Completeness: graph.CutComplete})
	return nil
}

// RetrieveLens implements driver.SemanticInput.
func (p *plant) RetrieveLens(_ context.Context, ref graph.CutRef, request graph.LensRequest) (graph.LensResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	request.CutID, request.Members = &ref.CutID, []semreg.Snapshot{p.members[ref.CutID]}
	return graph.RetrieveLens(p.store, p.catalog, request, semreg.EvaluationContext{EvaluatedAt: plantTime(0), EvaluateMonotonic: plantClock("7")})
}

// SumMembers implements driver.SemanticInput; the bridge does not call it.
func (*plant) SumMembers(context.Context, graph.CutRef, graph.LensRequest, semreg.DefinitionRef, semreg.ResourceID) (graph.MemberSum, error) {
	return graph.MemberSum{}, errors.New("not used")
}

// Capture implements driver.SemanticInput. Every device has one service with a
// capability and a route for each operation its profile names.
func (p *plant) Capture(context.Context, driver.Filter) (driver.SemanticCut, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	cut := driver.SemanticCut{Ref: p.commits[len(p.commits)-1]}
	if !p.routes {
		return cut, nil
	}
	source, err := catalog.Load()
	if err != nil {
		return cut, err
	}
	for _, id := range slices.Sorted(maps.Keys(p.kinds)) {
		profile, _ := source.Lookup(p.kinds[id])
		snapshot := semreg.Snapshot{AssetID: semreg.AssetID("asset." + id), Revisions: semreg.RevisionVector{Semantic: "7", Capabilities: "5"}}
		service := semreg.ServiceInstance{
			InstanceID: semreg.ServiceInstanceID("service." + id), AssetID: snapshot.AssetID, BindingID: "binding.synthetic",
			SourceEpochID: "epoch.synthetic", DriverGeneration: "1", Resource: ptrOf(semreg.ResourceID(id)), Revision: "3",
		}
		snapshot.Services = []semreg.ServiceInstance{service}
		seen := map[string]bool{}
		for _, row := range profile.Commands {
			if seen[row.Operation] {
				continue
			}
			seen[row.Operation] = true
			capability := semreg.CapabilityInstance{
				InstanceID: semreg.CapabilityInstanceID(id + "/" + row.Capability), AssetID: snapshot.AssetID, ServiceInstance: service.InstanceID,
				Definition: semreg.DefinitionRef{ID: semreg.DefinitionID(row.Capability), Version: "1.0.0"},
				BindingID:  service.BindingID, SourceEpochID: service.SourceEpochID, DriverGeneration: service.DriverGeneration, Revision: "4",
			}
			snapshot.Capabilities = append(snapshot.Capabilities, capability)
			route := driver.SettingRoute{
				For:       driver.Element{Subject: driver.NodeRef{Bridge: "bridge.synthetic", ID: semreg.ResourceID(id)}},
				Operation: semreg.DefinitionRef{ID: semreg.DefinitionID(row.Operation), Version: "1.0.0"},
			}
			route.Route.CapabilityInstance, route.Route.ServiceInstance = capability.InstanceID, service.InstanceID
			route.Route.BindingID, route.Route.SourceEpochID, route.Route.DriverGeneration = service.BindingID, service.SourceEpochID, service.DriverGeneration
			cut.SettingRoutes = append(cut.SettingRoutes, route)
		}
		cut.Snapshots = append(cut.Snapshots, snapshot)
	}
	return cut, nil
}

// Resume implements driver.SemanticInput. The position is the number of commits.
func (p *plant) Resume(_ context.Context, cursor driver.Cursor, _ driver.Filter) (driver.Changes, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	from := len(p.commits)
	if cursor != (driver.Cursor{}) {
		if _, err := fmt.Sscan(string(cursor.Position), &from); err != nil {
			return driver.Changes{}, err
		}
	}
	out := driver.Changes{Cursor: driver.Cursor{Incarnation: "incarnation.synthetic", Position: semreg.Uint64(fmt.Sprint(len(p.commits)))}}
	for _, ref := range p.commits[from:] {
		out.Commits = append(out.Commits, driver.SemanticCut{Ref: ref})
	}
	return out, nil
}

// Invoke implements driver.ScopedOperations.
func (p *plant) Invoke(_ context.Context, request driver.OperationRequest) (driver.OperationResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	operation, ok := p.elements[request.Operation.ID]
	if !ok || operation.Operation == nil {
		return driver.OperationResult{}, fmt.Errorf("the catalog has no operation %s", request.Operation.ID)
	}
	allowed := []semreg.DefinitionID{operation.Operation.Argument.ID}
	for _, parameter := range operation.Operation.Parameters {
		allowed = append(allowed, parameter.ID)
	}
	for i, argument := range request.Arguments {
		if err := argument.Value.Validate(); err != nil {
			return driver.OperationResult{}, fmt.Errorf("argument %s: %w", argument.ID, err)
		}
		if !slices.Contains(allowed, argument.ID) || i > 0 && request.Arguments[i-1].ID >= argument.ID {
			return driver.OperationResult{}, fmt.Errorf("argument %s is not one of %v or out of order", argument.ID, allowed)
		}
	}
	p.requests = append(p.requests, request)
	if p.status != command.StatusReadbackConfirmed {
		return driver.OperationResult{Status: p.status}, nil
	}
	id := strings.TrimPrefix(string(request.AssetID), "asset.")
	for _, argument := range request.Arguments {
		value := argument.Value
		if p.readback != nil {
			value = p.readback(string(argument.ID), value)
		}
		on := id
		if subject, _ := p.catalog.FactSubject(p.elements[argument.ID].Ref.Owner.Pack, argument.ID); subject.Kind == "resource.connector" {
			on = id + "-connector"
		}
		p.set(on, string(argument.ID), &value)
	}
	return driver.OperationResult{Status: p.status}, p.publish()
}

// InvokeCallBound implements driver.ScopedOperations.
func (p *plant) InvokeCallBound(ctx context.Context, request driver.OperationRequest) (driver.OperationResult, error) {
	return p.Invoke(ctx, request)
}

// accuracy states the accuracy figures of one measurement type. Limits are the
// value and the range in the base unit; ratio is in thousandths.
func (p *plant) accuracy(id, pack, measurement, unit string, limit int, ratio int) {
	at := []any{pack + ".dimension.measurement_type", pack + ".dimension.measurement_type/" + measurement}
	p.set(id, pack+".accuracy.measured", booleanOf(true), at...)
	p.set(id, pack+".accuracy.ratio_maximum", quantityOf(fmt.Sprint(ratio), -3, "unit.ratio"), at...)
	if unit == "" {
		return
	}
	for _, figure := range []string{"measured", "range"} {
		p.set(id, pack+".accuracy."+figure+"_minimum_"+measurement, quantityOf(fmt.Sprint(-limit), 0, semreg.DefinitionID(unit)), at...)
		p.set(id, pack+".accuracy."+figure+"_maximum_"+measurement, quantityOf(fmt.Sprint(limit), 0, semreg.DefinitionID(unit)), at...)
	}
}

func (p *plant) values(id string, values map[string]*semreg.Value) {
	for element, value := range values {
		p.set(id, element, value)
	}
}

func (p *plant) inverter(id string) {
	system := id + "-system"
	p.add(system, "resource.pv_system", "")
	p.add(id, "resource.inverter", "")
	p.relate("relation.site_system", "site", system)
	p.relate("pv.relation.system_inverter", system, id)
	p.values(id, map[string]*semreg.Value{
		"pv.ac.aggregate_active_power": quantityOf("4200", 0, "unit.watt"), "pv.ac.aggregate_voltage": quantityOf("2305", -1, "unit.volt"),
		"pv.ac.aggregate_current": quantityOf("182", -1, "unit.ampere"), "pv.ac.frequency": quantityOf("4998", -2, "unit.hertz"),
		"pv.dc.aggregate_power": quantityOf("43215", -1, "unit.watt"), "pv.dc.aggregate_voltage": quantityOf("610", 0, "unit.volt"),
		"pv.dc.aggregate_current": quantityOf("7084", -3, "unit.ampere"), "pv.dc.aggregate_energy": quantityOf("72", 8, "unit.joule"),
		"equipment.power.source_status":      symbolOf("equipment.power.source_status", "active"),
		"equipment.power.source_description": textOf("Roof"),
	})
	p.set(system, "pv.energy.generated", quantityOf("36", 8, "unit.joule"))
	p.accuracy(id, "pv", "active_power", "unit.watt", 5000, 10)
	p.accuracy(id, "pv", "voltage", "", 0, 5)
	p.accuracy(id, "pv", "electrical_energy", "", 0, 20)
}

// energy states the values of a device whose power can be adjusted.
func (p *plant) energy(id, kind string) {
	p.values(id, map[string]*semreg.Value{
		"energy.esa.type": symbolOf("energy.esa.type", kind), "energy.esa.can_generate": booleanOf(false),
		"energy.esa.state":         symbolOf("energy.esa.state", "online"),
		"energy.esa.minimum_power": quantityOf("1", 3, "unit.watt"), "energy.esa.maximum_power": quantityOf("11", 3, "unit.watt"),
		"energy.esa.opt_out": symbolOf("energy.esa.opt_out", "no_opt_out"), "energy.esa.adjustment_cause": symbolOf("energy.esa.adjustment_cause", "no_adjustment"),
	})
	for name, value := range map[string]*semreg.Value{
		"minimum_power": quantityOf("2", 3, "unit.watt"), "maximum_power": quantityOf("7", 3, "unit.watt"),
		"minimum_duration": quantityOf("60", 0, "unit.second"), "maximum_duration": quantityOf("600", 0, "unit.second"),
	} {
		p.set(id, "energy.esa.adjustment_"+name, value, "energy.dimension.adjustment_range", 0)
	}
}

func (p *plant) pack(id string) {
	system, battery, connection := id+"-system", id+"-battery", id+"-interface"
	p.add(system, "resource.storage_system", "")
	p.relate("relation.site_system", "site", system)
	p.relate("storage.relation.system_battery", system, battery)
	p.add(battery, "resource.battery", "")
	p.add(id, "resource.battery_pack", "")
	p.add(connection, "resource.storage_interface", id)
	p.relate("storage.relation.battery_pack", battery, id)
	p.relate("storage.relation.pack_interface", id, connection)
	p.values(id, map[string]*semreg.Value{
		"storage.state.soc": quantityOf("645", -3, "unit.ratio"), "storage.pack.voltage": quantityOf("512", -1, "unit.volt"),
		"storage.pack.power": quantityOf("1500", 0, "unit.watt"), "storage.pack.current": quantityOf("29", 0, "unit.ampere"),
		"storage.energy.charged": quantityOf("36", 7, "unit.joule"), "storage.energy.discharged": quantityOf("18", 7, "unit.joule"),
		"storage.status.charge_level":       symbolOf("storage.status.charge_level", "ok"),
		"storage.status.replacement_needed": booleanOf(false),
		// The pack has no symbol for the absence of a fault, and a set is never empty.
		"storage.status.faults":                    symbolsOf("storage.status.faults", "unspecified"),
		"storage.status.charge_faults":             symbolsOf("storage.status.charge_faults", "battery_too_cold", "unspecified"),
		"equipment.power.battery_capacity":         quantityOf("100", 0, "unit.ampere_hour"),
		"equipment.power.battery_charge_state":     symbolOf("equipment.power.battery_charge_state", "charging"),
		"equipment.power.battery_charging_current": quantityOf("29", 0, "unit.ampere"),
	})
	p.set(connection, "storage.interface.ac_power", quantityOf("1550", 0, "unit.watt"))
	p.accuracy(id, "storage", "active_current", "unit.ampere", 100, 15)
	p.energy(id, "battery_storage")
}

func (p *plant) charger(id string) {
	station, connector, session, meter := id+"-station", id+"-connector", id+"-session", id+"-meter"
	p.add(station, "resource.charging_station", "")
	p.add(id, "resource.evse", station)
	p.add(connector, "resource.connector", id)
	p.add(session, "resource.charging_session", connector)
	p.add(meter, "resource.meter", "")
	p.relate("relation.site_system", "site", station)
	p.relate("evse.relation.asset_evse", station, id)
	p.relate("evse.relation.evse_connector", id, connector)
	p.relate("evse.relation.connector_session", connector, session)
	p.relate("evse.relation.evse_meter", id, meter)
	for i, voltage := range []string{"2301", "2302", "2303"} {
		phase := fmt.Sprintf("%s-phase-%d", id, i+1)
		p.add(phase, "resource.phase", connector)
		p.relate("evse.relation.connector_phase", connector, phase)
		p.set(phase, "evse.ac.voltage", quantityOf(voltage, -1, "unit.volt"))
		p.set(phase, "evse.ac.current", quantityOf(fmt.Sprint(16000+i), -3, "unit.ampere"))
		p.set(phase, "evse.ac.active_power", quantityOf("3680", 0, "unit.watt"))
	}
	p.values(id, map[string]*semreg.Value{
		"evse.status.supply": symbolOf("evse.status.supply", "disabled"), "evse.status.fault_cause": symbolOf("evse.status.fault_cause", "no_error"),
		"evse.limit.configured_current": quantityOf("32", 0, "unit.ampere"), "evse.limit.user_maximum_charge_current": quantityOf("20", 0, "unit.ampere"),
		"evse.ac.total_active_power": quantityOf("11040", 0, "unit.watt"), "evse.ac.frequency": quantityOf("50", 0, "unit.hertz"),
	})
	p.values(connector, map[string]*semreg.Value{
		"evse.status.state":                 symbolOf("evse.status.state", "plugged_in_demand"),
		"evse.limit.minimum_charge_current": quantityOf("6", 0, "unit.ampere"), "evse.limit.allocated_current": quantityOf("0", 0, "unit.ampere"),
	})
	p.set(session, "evse.session.duration", quantityOf("5400", 0, "unit.second"))
	p.set(session, "evse.energy.session", quantityOf("36", 6, "unit.joule"))
	p.set(meter, "evse.energy.lifetime", quantityOf("36", 9, "unit.joule"))
	p.accuracy(meter, "evse", "active_power", "unit.watt", 22000, 10)
	p.accuracy(meter, "evse", "active_current", "unit.ampere", 32, 10)
	p.energy(id, "evse")
}

func (p *plant) grid(id string) {
	feeder, circuit, meter := id+"-feeder", id+"-circuit", id+"-meter"
	p.add(id, "resource.grid_connection", "")
	p.add(feeder, "resource.feeder", "")
	p.add(circuit, "resource.electrical_circuit", "")
	p.add(meter, "resource.meter", "")
	p.relate("infrastructure.relation.site_grid_connection", "site", id)
	p.relate("infrastructure.relation.grid_connection_feeder", id, feeder)
	p.relate("infrastructure.relation.feeder_circuit", feeder, circuit)
	p.relate("infrastructure.relation.grid_connection_meter", id, meter)
	for i, voltage := range []string{"2311", "2312", "2313"} {
		phase := fmt.Sprintf("%s-phase-%d", id, i+1)
		p.add(phase, "resource.phase", circuit)
		p.relate("infrastructure.relation.circuit_phase", circuit, phase)
		p.set(phase, "infrastructure.ac.voltage", quantityOf(voltage, -1, "unit.volt"))
		p.set(phase, "infrastructure.ac.current", quantityOf(fmt.Sprint(5+i), 0, "unit.ampere"))
	}
	p.set(id, "infrastructure.power.pcc", quantityOf("2500", 0, "unit.watt"))
	p.set(id, "infrastructure.ac.frequency", quantityOf("50012", -3, "unit.hertz"))
	p.set(meter, "infrastructure.energy.import", quantityOf("72", 9, "unit.joule"))
	p.set(meter, "infrastructure.energy.export", quantityOf("36", 9, "unit.joule"))
	p.accuracy(meter, "infrastructure", "active_power", "unit.watt", 17000, 10)
	p.accuracy(meter, "infrastructure", "electrical_energy", "", 0, 10)
}

const (
	inverterID = "inverter-a"
	packID     = "pack-a"
	chargerID  = "charger-a"
	gridID     = "grid-a"
)

// station is a commissioned bridge over a plant with the profiles of the catalog.
type station struct {
	*heating
	plant *plant
	fix   *nodetest.Fixture
	cfg   node.Config
}

// startStation starts a station whose roster withholds the named elements.
func startStation(t *testing.T, furnish func(*plant), withheld ...string) *station {
	t.Helper()
	p := newPlant(t)
	p.add("site", "resource.site", "")
	furnish(p)
	if err := p.publish(); err != nil {
		t.Fatal(err)
	}
	source, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)
	cfg := nodetest.Config(f.Dir)
	cfg.Profiles, cfg.Input, cfg.Roster = source.Profiles(), p, nil
	lenses := electricalLenses()
	cfg.Lens, cfg.Join = lenses[0], lenses[1:]
	for _, element := range p.catalog.Elements() {
		if element.Fact != nil {
			disposition := publication.Transformed
			if slices.Contains(withheld, string(element.Ref.ID)) {
				disposition = publication.Withheld
			}
			cfg.Roster = append(cfg.Roster, publication.Row{Element: string(element.Ref.ID), Kind: "attribute", Disposition: disposition})
		}
	}
	s := &station{heating: &heating{house: newHouse(), t: t, ctx: bounded(t), site: f.Site}, plant: p, fix: f, cfg: cfg}
	s.launch()
	_, s.pair = f.Commission(s.ctx)
	return s
}

// launch starts a bridge on the store of the station and reads the plant.
func (s *station) launch() {
	s.t.Helper()
	routes := func(on bool) {
		s.plant.mu.Lock()
		defer s.plant.mu.Unlock()
		s.plant.routes = on
	}
	// The capture that starts a feed is checked in full, and the snapshots that
	// carry the routes of a command are not complete.
	routes(false)
	defer routes(true)
	bridge, err := node.NewWith(s.cfg, s.fix.Launcher)
	if err != nil {
		s.t.Fatal(err)
	}
	bridge.SetOperations(s.plant)
	if err := bridge.Start(s.ctx); err != nil {
		s.t.Fatal(err)
	}
	s.bridge = bridge
	s.refresh()
}

// change edits the facts, publishes them and refreshes the bridge.
func (s *station) change(edit func(*plant)) node.Report {
	s.t.Helper()
	s.plant.mu.Lock()
	edit(s.plant)
	err := s.plant.publish()
	s.plant.mu.Unlock()
	if err != nil {
		s.t.Fatal(err)
	}
	return s.refresh()
}

// dispatched returns the operations sent since the last call as text.
func (s *station) dispatched(want ...string) {
	s.t.Helper()
	s.plant.mu.Lock()
	defer s.plant.mu.Unlock()
	var got []string
	for _, request := range s.plant.requests {
		line := string(request.Operation.ID)
		for _, argument := range request.Arguments {
			value := valueText(argument.Value)
			if argument.Value.Time != nil {
				value = string(argument.Value.Time.UnixNanoseconds) + " " + string(argument.Value.Time.ClockID)
			}
			line += " " + string(argument.ID) + "=" + value
		}
		got = append(got, line)
	}
	s.plant.requests = nil
	if !slices.Equal(got, want) {
		s.t.Errorf("operations %q, want %q", got, want)
	}
}

func fourDevices(p *plant) {
	p.inverter(inverterID)
	p.pack(packID)
	p.charger(chargerID)
	p.grid(gridID)
}

// phaseRole is the role of the sensor of a phase of a charger or a connection.
func phaseRole(id string, number int) string {
	return fmt.Sprintf("%s:%s-phase-%d", electricalsensor.RolePhase, id, number)
}

// TestTheAggregatorListsTheFourElectricalDevicesWithTheirValues publishes an
// inverter, a pack, a charger and a grid connection with accuracy facts and reads
// what the target maps for them.
func TestTheAggregatorListsTheFourElectricalDevicesWithTheirValues(t *testing.T) {
	s := startStation(t, fourDevices)
	report := s.bridge.Report()
	if len(report.Refused) != 0 {
		t.Fatalf("refused %+v", report.Refused)
	}
	listed := map[uint32]string{}
	parts := nodetest.Descriptor(s.ctx, t, s.site, s.pair, aggregatorEP).PartsList
	for _, id := range []string{inverterID, packID, chargerID, gridID} {
		if number := s.endpoint(id); slices.Contains(parts, number) {
			listed[deviceTypes(s.heating, number)[0]] = id
		}
	}
	if want := map[uint32]string{0x0017: inverterID, 0x0018: packID, 0x050C: chargerID, 0x0510: gridID}; !reflect.DeepEqual(listed, want) {
		t.Fatalf("the aggregator lists %v, want %v", listed, want)
	}
	wantParts := map[string]map[string]uint32{
		inverterID: {solarpower.RolePowerSource: 0x0011, solarpower.RoleElectricalSensor: 0x0510, solarpower.RoleDirectCurrent: 0x0510},
		packID: {
			batterystorage.RolePowerSourceWired: 0x0011, batterystorage.RolePowerSourceBattery: 0x0011, batterystorage.RoleElectricalSensorAC: 0x0510,
			batterystorage.RoleElectricalSensorDC: 0x0510, batterystorage.RoleDeviceEnergyMgmt: 0x050D,
		},
		chargerID: {evse.RolePowerSource: 0x0011, evse.RoleElectricalSensor: 0x0510, evse.RoleDeviceEnergyMgmt: 0x050D},
		gridID:    {},
	}
	for number := 1; number <= 3; number++ {
		wantParts[chargerID][phaseRole(chargerID, number)], wantParts[gridID][phaseRole(gridID, number)] = 0x0510, 0x0510
	}
	for id, roles := range wantParts {
		count := 0
		for key := range s.bridge.Numbers() {
			if strings.HasPrefix(key, id+"\npart\n") {
				count++
			}
		}
		if count != len(roles) {
			t.Errorf("%s has %d parts, want %d: %v", id, count, len(roles), s.bridge.Numbers())
		}
		for role, device := range roles {
			if got := deviceTypes(s.heating, s.part(id, role)); got[0] != device {
				t.Errorf("%s %s has device type 0x%04X, want 0x%04X", id, role, got[0], device)
			}
		}
	}

	end := ptrOf(uint32(observedAt - matterEpoch))
	total := func(energy int64) any {
		return electricalenergymeasurement.EnergyMeasurementStruct{Energy: energy, EndTimestamp: end}
	}
	t.Run("solar power", func(t *testing.T) {
		sensor, direct := s.part(inverterID, solarpower.RoleElectricalSensor), s.part(inverterID, solarpower.RoleDirectCurrent)
		s.expect(sensor, clusterElecPwr, map[uint32]any{
			0: uint64(2), 1: uint64(4), 4: int64(230500), 5: int64(18200), 8: int64(-4200000), 14: int64(49980), attrFeatureMap: uint64(2),
		})
		s.expect(sensor, clusterElecEnrg, map[uint32]any{2: total(1000000000), attrFeatureMap: uint64(6)})
		s.expect(direct, clusterElecPwr, map[uint32]any{0: uint64(1), 1: uint64(3), 4: int64(610000), 5: int64(7084), 8: int64(-4321500), attrFeatureMap: uint64(1)})
		s.expect(direct, clusterElecEnrg, map[uint32]any{2: total(2000000000), attrFeatureMap: uint64(6)})
		s.expect(sensor, clusterPowerTop, map[uint32]any{attrFeatureMap: uint64(2)})
		s.expect(s.part(inverterID, solarpower.RolePowerSource), clusterPowerSrc, map[uint32]any{0: uint64(1), 1: uint64(0), 2: "Roof", 5: uint64(0), attrFeatureMap: uint64(1)})
		accuracy, _ := s.read(sensor, clusterElecPwr, 2).(spec.List[electricalpowermeasurement.MeasurementAccuracyStruct])
		full := int64(1) << 62
		want := []electricalpowermeasurement.MeasurementAccuracyStruct{
			accuracyEntry(5, true, 5000000, 100), accuracyEntry(1, true, full, 50), accuracyEntry(2, false, full, 10000), accuracyEntry(11, false, full, 10000),
		}
		if !reflect.DeepEqual([]electricalpowermeasurement.MeasurementAccuracyStruct(accuracy), want) {
			t.Errorf("accuracy %+v, want %+v", accuracy, want)
		}
		energy, _ := s.read(sensor, clusterElecEnrg, 0).(electricalenergymeasurement.MeasurementAccuracyStruct)
		if !energy.Measured || energy.MeasurementType != 14 || *energy.AccuracyRanges[0].PercentMax != 200 {
			t.Errorf("energy accuracy %+v", energy)
		}
	})
	t.Run("battery storage", func(t *testing.T) {
		alternating, direct := s.part(packID, batterystorage.RoleElectricalSensorAC), s.part(packID, batterystorage.RoleElectricalSensorDC)
		s.expect(alternating, clusterElecPwr, map[uint32]any{0: uint64(2), 4: nil, 5: nil, 8: int64(1550000)})
		s.expect(direct, clusterElecPwr, map[uint32]any{0: uint64(1), 4: int64(51200), 5: int64(29000), 8: int64(1500000)})
		s.expect(direct, clusterElecEnrg, map[uint32]any{1: total(100000000), 2: total(50000000), attrFeatureMap: uint64(7)})
		s.expect(s.part(packID, batterystorage.RolePowerSourceWired), clusterPowerSrc, map[uint32]any{0: uint64(0), 2: "Mains", attrFeatureMap: uint64(1)})
		s.expect(s.part(packID, batterystorage.RolePowerSourceBattery), clusterPowerSrc, map[uint32]any{
			0: uint64(0), 1: uint64(1), 2: "Battery", 0x0B: nil, 0x0C: uint64(129), 0x0D: nil, 0x0E: uint64(0), 0x0F: false, 0x10: uint64(0),
			0x12: []any{uint64(0)}, 0x18: uint64(100000), 0x1A: uint64(1), 0x1B: nil, 0x1C: true, 0x1D: uint64(29000), 0x1E: []any{uint64(0), uint64(4)}, attrFeatureMap: uint64(6),
		})
		s.expect(s.part(packID, batterystorage.RoleDeviceEnergyMgmt), clusterEnergy, map[uint32]any{
			0: uint64(5), 1: false, 2: uint64(1), 3: int64(1000000), 4: int64(11000000), 7: uint64(0), attrFeatureMap: uint64(1),
		})
		for role, tag := range map[string]uint8{
			batterystorage.RolePowerSourceWired: 1, batterystorage.RolePowerSourceBattery: 2, batterystorage.RoleElectricalSensorAC: 1, batterystorage.RoleElectricalSensorDC: 2,
		} {
			if got, want := s.read(s.part(packID, role), clusterDescriptor, attrTagList), tagList(7, tag); !reflect.DeepEqual(got, want) {
				t.Errorf("%s carries %#v, want %#v", role, got, want)
			}
		}
	})
	t.Run("energy evse", func(t *testing.T) {
		at := s.endpoint(chargerID)
		s.expect(at, clusterEVSE, map[uint32]any{
			0: uint64(2), 1: uint64(0), 2: uint64(0), 3: nil, 5: int64(32000), 6: int64(6000), 7: int64(0), 9: int64(20000),
			0x23: nil, 0x24: nil, 0x25: nil, 0x26: nil, 0x40: nil, 0x41: uint64(5400), 0x42: int64(10000000), attrFeatureMap: uint64(1),
		})
		sensor := s.part(chargerID, evse.RoleElectricalSensor)
		s.expect(sensor, clusterElecPwr, map[uint32]any{0: uint64(2), 1: uint64(2), 8: int64(11040000), 14: int64(50000)})
		s.expect(sensor, clusterElecEnrg, map[uint32]any{1: total(10000000000), attrFeatureMap: uint64(5)})
		for i, voltage := range []int64{230100, 230200, 230300} {
			s.expect(s.part(chargerID, phaseRole(chargerID, i+1)), clusterElecPwr, map[uint32]any{1: uint64(3), 4: voltage, 5: int64(16000 + i), 8: int64(3680000)})
		}
		s.expect(s.part(chargerID, evse.RoleDeviceEnergyMgmt), clusterEnergy, map[uint32]any{
			0: uint64(0), 6: nil, attrFeatureMap: uint64(3),
			5: deviceenergymanagement.PowerAdjustCapabilityStruct{PowerAdjustCapability: spec.Nullable[[]deviceenergymanagement.PowerAdjustStruct]{
				Value: []deviceenergymanagement.PowerAdjustStruct{{MinPower: 2000000, MaxPower: 7000000, MinDuration: 60, MaxDuration: 600}},
			}},
		})
	})
	t.Run("grid connection", func(t *testing.T) {
		at := s.endpoint(gridID)
		s.expect(at, clusterElecPwr, map[uint32]any{0: uint64(2), 1: uint64(2), 8: int64(2500000), 14: int64(50012)})
		s.expect(at, clusterElecEnrg, map[uint32]any{1: total(20000000000), 2: total(10000000000), attrFeatureMap: uint64(7)})
		for i, voltage := range []int64{231100, 231200, 231300} {
			s.expect(s.part(gridID, phaseRole(gridID, i+1)), clusterElecPwr, map[uint32]any{4: voltage, 5: int64(5000 + 1000*i), 8: nil})
		}
		accuracy, _ := s.read(at, clusterElecPwr, 2).(spec.List[electricalpowermeasurement.MeasurementAccuracyStruct])
		if len(accuracy) != 2 || !reflect.DeepEqual(accuracy[0], accuracyEntry(5, true, 17000000, 100)) {
			t.Errorf("accuracy %+v", accuracy)
		}
	})

	// Every source states its direction, so no value is refused.
	if len(report.Values) != 0 {
		t.Errorf("value refusals %+v", report.Values)
	}
}

// exchanging are the four devices with the inverter generating, the vehicle
// charging, the battery discharging and the grid connection exporting. A value
// is in the direction of its element, so what leaves the battery and the
// premises is negative.
func exchanging(p *plant) {
	fourDevices(p)
	p.set(packID+"-interface", "storage.interface.ac_power", quantityOf("-1550", 0, "unit.watt"))
	p.set(packID, "storage.pack.power", quantityOf("-1500", 0, "unit.watt"))
	p.set(packID, "storage.pack.current", quantityOf("-29", 0, "unit.ampere"))
	p.set(gridID, "infrastructure.power.pcc", quantityOf("-2500", 0, "unit.watt"))
	for i, power := range []string{"-810", "-820", "-830"} {
		p.set(fmt.Sprintf("%s-phase-%d", gridID, i+1), "infrastructure.ac.active_power", quantityOf(power, 0, "unit.watt"))
	}
}

// signedValue is one attribute that reads a signed element, with the value the
// target states for what exchanging publishes. Import is positive.
type signedValue struct {
	element, resource, role string
	attribute               uint32
	want                    int64
}

func signedValues() []signedValue {
	values := []signedValue{
		{"pv.ac.aggregate_active_power", inverterID, solarpower.RoleElectricalSensor, 8, -4200000},
		{"evse.ac.total_active_power", chargerID, evse.RoleElectricalSensor, 8, 11040000},
		{"storage.interface.ac_power", packID, batterystorage.RoleElectricalSensorAC, 8, -1550000},
		{"storage.pack.power", packID, batterystorage.RoleElectricalSensorDC, 8, -1500000},
		{"storage.pack.current", packID, batterystorage.RoleElectricalSensorDC, 5, -29000},
		{"infrastructure.power.pcc", gridID, "", 8, -2500000},
	}
	for number := 1; number <= 3; number++ {
		values = append(values,
			signedValue{"evse.ac.active_power", chargerID, phaseRole(chargerID, number), 8, 3680000},
			signedValue{"infrastructure.ac.active_power", gridID, phaseRole(gridID, number), 8, -800000 - 10000*int64(number)})
	}
	return values
}

func (s *station) at(value signedValue) uint16 {
	if value.role == "" {
		return s.endpoint(value.resource)
	}
	return s.part(value.resource, value.role)
}

// TestTheFourPowersCarryTheSignTheTargetStates reads the power of each device
// and of its parts. Mutations caught: the factor of a row with the other sign,
// and a signed row whose sign reference is not the one of its element.
func TestTheFourPowersCarryTheSignTheTargetStates(t *testing.T) {
	s := startStation(t, exchanging)
	for _, value := range signedValues() {
		s.expect(s.at(value), clusterElecPwr, map[uint32]any{value.attribute: value.want})
	}
	if refused := s.bridge.Report().Values; len(refused) != 0 {
		t.Errorf("value refusals %+v", refused)
	}
}

// TestAPowerWithoutAStatedDirectionIsNull takes the direction of one signed
// element away at a time. Mutations caught, for each element: a row without its
// sign rule, which keeps the value; a rule that reaches the values of another
// element.
func TestAPowerWithoutAStatedDirectionIsNull(t *testing.T) {
	s := startStation(t, exchanging)
	values := signedValues()
	elements := map[string]int{}
	for _, value := range values {
		elements[value.element]++
	}
	for _, element := range slices.Sorted(maps.Keys(elements)) {
		report := s.change(func(p *plant) { p.unstated = map[semreg.DefinitionID]bool{semreg.DefinitionID(element): true} })
		for _, value := range values {
			var want any = value.want
			if value.element == element {
				want = nil
			}
			s.expect(s.at(value), clusterElecPwr, map[uint32]any{value.attribute: want})
		}
		if len(report.Values) != elements[element] || slices.ContainsFunc(report.Values, func(v node.ValueRefusal) bool { return !withoutDirection(v) }) {
			t.Errorf("%s: refusals %+v, want %d values without a direction", element, report.Values, elements[element])
		}
	}
}

// TestAWithheldAccuracyElementIsNotServed withholds two accuracy facts that the
// inverter states. Mutation caught: the value of an element that is not admitted
// in place of the declared one.
func TestAWithheldAccuracyElementIsNotServed(t *testing.T) {
	withheld := []string{"pv.accuracy.measured_maximum_active_power", "pv.accuracy.ratio_maximum"}
	s := startStation(t, func(p *plant) { p.inverter(inverterID) }, withheld...)
	for _, element := range withheld {
		if !slices.ContainsFunc(s.bridge.Report().Withheld, func(w publication.Withholding) bool {
			return w.ResourceID == inverterID && w.Element == element
		}) {
			t.Errorf("%s is not reported as withheld", element)
		}
	}
	sensor := s.part(inverterID, solarpower.RoleElectricalSensor)
	accuracy, _ := s.read(sensor, clusterElecPwr, 2).(spec.List[electricalpowermeasurement.MeasurementAccuracyStruct])
	power := accuracyEntry(5, true, 5000000, 10000)
	power.MaxMeasuredValue = 1 << 62
	if len(accuracy) != 4 || !reflect.DeepEqual(accuracy[0], power) || !reflect.DeepEqual(accuracy[1], accuracyEntry(1, true, 1<<62, 10000)) {
		t.Errorf("accuracy %+v, want the declared maximum and ratio", accuracy)
	}
	energy, _ := s.read(sensor, clusterElecEnrg, 0).(electricalenergymeasurement.MeasurementAccuracyStruct)
	if !energy.Measured || len(energy.AccuracyRanges) != 1 || *energy.AccuracyRanges[0].PercentMax != 10000 {
		t.Errorf("energy accuracy %+v, want the declared ratio", energy)
	}
}

// accuracyEntry is an accuracy with one range from -limit to limit.
func accuracyEntry(measurement electricalpowermeasurement.MeasurementTypeEnum, measured bool, limit int64, percent uint16) electricalpowermeasurement.MeasurementAccuracyStruct {
	return electricalpowermeasurement.MeasurementAccuracyStruct{
		MeasurementType: measurement, Measured: measured, MinMeasuredValue: -limit, MaxMeasuredValue: limit,
		AccuracyRanges: []electricalpowermeasurement.MeasurementAccuracyRangeStruct{{RangeMin: -limit, RangeMax: limit, PercentMax: &percent}},
	}
}

func withoutDirection(value node.ValueRefusal) bool { return strings.Contains(value.Reason, "sign") }

// TestAChangedPowerOfAnInverterReachesTheSubscriber changes both powers of an
// inverter. Mutations caught: a changed fact that is not applied, of the sensor
// or of the optional part, and a changed value without its factor.
func TestAChangedPowerOfAnInverterReachesTheSubscriber(t *testing.T) {
	s := startStation(t, func(p *plant) { p.inverter(inverterID) })
	alternating := s.subscribe(s.part(inverterID, solarpower.RoleElectricalSensor), clusterElecPwr, 8)
	s.awaitLast("the first report", alternating, -4200000)
	s.change(func(p *plant) { p.set(inverterID, "pv.ac.aggregate_active_power", quantityOf("2650", 0, "unit.watt")) })
	s.awaitLast("the changed power", alternating, -2650000)
	direct := s.subscribe(s.part(inverterID, solarpower.RoleDirectCurrent), clusterElecPwr, 8)
	s.awaitLast("the first report of the direct current", direct, -4321500)
	s.change(func(p *plant) { p.set(inverterID, "pv.dc.aggregate_power", quantityOf("2750", 0, "unit.watt")) })
	s.awaitLast("the changed direct current power", direct, -2750000)
}

// TestChargingIsEnabledWithACurrentLimitAndReadBack sends the three commands of a
// charger. The charger allocates whole amperes, so what is read back is its value
// and not the requested one.
func TestChargingIsEnabledWithACurrentLimitAndReadBack(t *testing.T) {
	s := startStation(t, func(p *plant) { p.charger(chargerID) })
	at := s.endpoint(chargerID)
	s.plant.readback = func(element string, wished semreg.Value) semreg.Value {
		if element == "evse.limit.allocated_current" {
			return *quantityOf("16", 0, "unit.ampere")
		}
		return wished
	}
	reports := s.subscribe(at, clusterEVSE, 7)
	s.awaitLast("the current before", reports, 0)
	until := uint32(observedAt - matterEpoch + 7200)
	if status := s.invoke(at, clusterEVSE, 2, energyevse.EnableChargingRequest{
		ChargingEnabledUntil: spec.Nullable[uint32]{Value: until}, MinimumChargeCurrent: 6000, MaximumChargeCurrent: 16400,
	}); status != im.StatusSuccess {
		t.Fatalf("enable charging: %v", status)
	}
	s.dispatched(fmt.Sprintf("evse.operation.set_supply evse.limit.allocated_current=164e-1 unit.ampere "+
		"evse.limit.charging_enabled_until=%d clock.utc evse.limit.minimum_charge_current=6e0 unit.ampere evse.status.supply=charging_enabled",
		int64(observedAt+7200)*1e9))
	s.refresh()
	s.expect(at, clusterEVSE, map[uint32]any{1: uint64(1), 3: uint64(until), 6: int64(6000), 7: int64(16000)})
	s.awaitLast("the allocated current", reports, 16000)

	if status := s.write(at, clusterEVSE, 9, spec.Int64(12000)); status != im.StatusSuccess {
		t.Fatalf("user maximum: %v", status)
	}
	s.dispatched("evse.operation.set_user_maximum_charge_current evse.limit.user_maximum_charge_current=12e0 unit.ampere")
	s.refresh()
	s.expect(at, clusterEVSE, map[uint32]any{9: int64(12000)})

	if status := s.invoke(at, clusterEVSE, 1, energyevse.DisableRequest{}); status != im.StatusSuccess {
		t.Fatalf("disable: %v", status)
	}
	s.dispatched("evse.operation.set_supply evse.status.supply=disabled")
	s.refresh()
	s.expect(at, clusterEVSE, map[uint32]any{1: uint64(0)})
}

// TestARefusedChargerOperationChangesNothing covers a negative current, which is
// not dispatched, and an operation the device does not confirm.
func TestARefusedChargerOperationChangesNothing(t *testing.T) {
	s := startStation(t, func(p *plant) { p.charger(chargerID) })
	at := s.endpoint(chargerID)
	enable := func(minimum, maximum int64) im.StatusCode {
		return s.invoke(at, clusterEVSE, 2, energyevse.EnableChargingRequest{
			ChargingEnabledUntil: spec.NullOf[uint32](), MinimumChargeCurrent: minimum, MaximumChargeCurrent: maximum,
		})
	}
	for _, currents := range [][2]int64{{-1, 16000}, {6000, -1}} {
		if status := enable(currents[0], currents[1]); status != im.StatusConstraintError {
			t.Errorf("currents %v: %v", currents, status)
		}
	}
	s.dispatched()
	s.plant.status = "failed"
	if status := enable(6000, 16000); status == im.StatusSuccess {
		t.Error("an operation that is not confirmed reads as a success")
	}
	s.dispatched("evse.operation.set_supply evse.limit.allocated_current=16e0 unit.ampere evse.limit.minimum_charge_current=6e0 unit.ampere evse.status.supply=charging_enabled")
	s.refresh()
	s.expect(at, clusterEVSE, map[uint32]any{1: uint64(0), 6: int64(6000), 7: int64(0)})
}

// TestTheModeOfAChargerIsFixed asks for the present mode, for the other one the
// charger lists and for one it does not list. No operation changes the mode.
func TestTheModeOfAChargerIsFixed(t *testing.T) {
	s := startStation(t, func(p *plant) { p.charger(chargerID) })
	at := s.endpoint(chargerID)
	option := func(label string, mode uint8, tag energyevsemode.ModeTag) energyevsemode.ModeOptionStruct {
		return energyevsemode.ModeOptionStruct{Label: label, Mode: mode, ModeTags: []energyevsemode.ModeTagStruct{{Value: tag}}}
	}
	s.expect(at, clusterEVSEMode, map[uint32]any{
		0: spec.List[energyevsemode.ModeOptionStruct]{option("Manual", 0, 0x4000), option("Time of use", 1, 0x4001)}, 1: uint64(0), attrFeatureMap: uint64(0),
	})
	for mode, want := range map[uint8]energyevsemode.ModeChangeStatus{
		0: energyevsemode.ModeChangeStatusSuccess, 1: energyevsemode.ModeChangeStatusInvalidInMode, 2: energyevsemode.ModeChangeStatusUnsupportedMode,
	} {
		result, err := fabrictest.Invoke(s.ctx, s.pair, client.CommandAt(at, clusterEVSEMode, 0), energyevsemode.ChangeToModeRequest{NewMode: mode})
		if err != nil {
			t.Fatal(err)
		}
		var response energyevsemode.ChangeToModeResponse
		if err := response.DecodeTLV(result.Fields); err != nil {
			t.Fatal(err)
		}
		if response.Status != want {
			t.Errorf("mode %d: %+v, want %v", mode, response, want)
		}
	}
	s.dispatched()
	s.expect(at, clusterEVSEMode, map[uint32]any{1: uint64(0)})
}

// TestTheElectricalDevicesKeepTheirNumbersAcrossARestart starts a second bridge
// on the store of the first. A new inverter joins, whose name sorts first.
func TestTheElectricalDevicesKeepTheirNumbersAcrossARestart(t *testing.T) {
	s := startStation(t, fourDevices)
	before := s.bridge.Numbers()
	if len(before) != 4+3+5+6+3 {
		t.Fatalf("numbers %v", before)
	}
	if err := s.bridge.Stop(s.ctx); err != nil {
		t.Fatal(err)
	}
	s.plant.mu.Lock()
	s.plant.inverter("aaa-inverter")
	err := s.plant.publish()
	s.plant.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	s.launch()
	after := s.bridge.Numbers()
	for key, number := range before {
		if after[key] != number {
			t.Errorf("%q had %d and has %d", key, number, after[key])
		}
	}
	if len(after) != len(before)+4 {
		t.Errorf("%d numbers after the restart, want %d", len(after), len(before)+4)
	}
	s.expect(before[node.RootKey(chargerID).String()], clusterEVSE, map[uint32]any{5: int64(32000)})
}

// TestTheDirectCurrentPartFollowsItsFacts takes the direct current values of an
// inverter away and brings them back.
func TestTheDirectCurrentPartFollowsItsFacts(t *testing.T) {
	s := startStation(t, func(p *plant) { p.inverter(inverterID) })
	number, key := s.part(inverterID, solarpower.RoleDirectCurrent), node.PartKey(inverterID, solarpower.RoleDirectCurrent).String()
	parts := func() []string {
		var out []string
		for _, endpoint := range s.bridge.Report().Endpoints {
			for _, part := range endpoint.Parts {
				out = append(out, part.Role)
			}
		}
		return out
	}
	elements := []string{"pv.dc.aggregate_power", "pv.dc.aggregate_voltage", "pv.dc.aggregate_current", "pv.dc.aggregate_energy"}
	s.change(func(p *plant) {
		for _, element := range elements[:3] {
			p.set(inverterID, element, nil)
		}
	})
	if !slices.Contains(parts(), solarpower.RoleDirectCurrent) {
		t.Fatalf("one fact is enough for the part: %v", parts())
	}
	s.expect(number, clusterElecPwr, map[uint32]any{4: nil, 5: nil, 8: nil})
	s.change(func(p *plant) { p.set(inverterID, elements[3], nil) })
	if slices.Contains(parts(), solarpower.RoleDirectCurrent) {
		t.Fatalf("a part without a fact is served: %v", parts())
	}
	s.change(func(p *plant) { p.set(inverterID, elements[1], quantityOf("600", 0, "unit.volt")) })
	if again := s.bridge.Numbers()[key]; again != number {
		t.Fatalf("the part returns with %d, want %d", again, number)
	}
	s.expect(number, clusterElecPwr, map[uint32]any{4: int64(600000)})
}

// TestTheRelatedResourceMustBeTheOnlyOne covers the energy of a PV system with a
// second inverter and the phases of a grid connection with a second circuit. The
// values that then belong to neither device are not published.
func TestTheRelatedResourceMustBeTheOnlyOne(t *testing.T) {
	s := startStation(t, func(p *plant) { p.inverter(inverterID); p.grid(gridID) })
	s.change(func(p *plant) {
		p.add("inverter-b", "resource.inverter", "")
		p.relate("pv.relation.system_inverter", inverterID+"-system", "inverter-b")
		p.add(gridID+"-circuit-b", "resource.electrical_circuit", "")
		p.relate("infrastructure.relation.feeder_circuit", gridID+"-feeder", gridID+"-circuit-b")
	})
	s.expect(s.part(inverterID, solarpower.RoleElectricalSensor), clusterElecEnrg, map[uint32]any{2: nil})
	for _, endpoint := range s.bridge.Report().Endpoints {
		if endpoint.ResourceIDs[0] == gridID && len(endpoint.Parts) != 0 {
			t.Errorf("phases of an ambiguous circuit are served: %+v", endpoint.Parts)
		}
	}
}

// TestADeviceWithoutAValueTheTargetRequiresIsWithheld takes one required fact of
// each kind away. Mutation caught: a declared value in place of a state, a fault
// list, a capacity or a limit that no source states.
func TestADeviceWithoutAValueTheTargetRequiresIsWithheld(t *testing.T) {
	s := startStation(t, fourDevices)
	for id, element := range map[string]string{packID: "equipment.power.battery_capacity", chargerID: "evse.status.supply"} {
		var before *semreg.Value
		s.change(func(p *plant) {
			for _, fact := range p.facts {
				if string(fact.key.FactID) == element {
					before = fact.value
				}
			}
			p.set(id, element, nil)
		})
		if !slices.ContainsFunc(s.bridge.Report().Refused, func(r node.Refusal) bool { return r.ResourceID == id && len(r.Missing) == 1 }) {
			t.Errorf("%s without %s: %+v", id, element, s.bridge.Report().Refused)
		}
		s.change(func(p *plant) { p.set(id, element, before) })
		s.endpoint(id)
	}
}

// TestThePowerOfAPackIsAdjusted sends the command of the energy management part.
func TestThePowerOfAPackIsAdjusted(t *testing.T) {
	s := startStation(t, func(p *plant) { p.pack(packID) })
	at := s.part(packID, batterystorage.RoleDeviceEnergyMgmt)
	if status := s.invoke(at, clusterEnergy, 0, deviceenergymanagement.PowerAdjustRequestRequest{Power: 3000000, Duration: 120, Cause: 1}); status != im.StatusSuccess {
		t.Fatalf("adjust: %v", status)
	}
	s.plant.mu.Lock()
	defer s.plant.mu.Unlock()
	if len(s.plant.requests) != 1 || s.plant.requests[0].Operation.ID != "energy.operation.adjust_power" {
		t.Fatalf("operations %+v", s.plant.requests)
	}
}
