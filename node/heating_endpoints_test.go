package node_test

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"
	"thingfabric.dev/go-fabric/cluster/spec"
	"thingfabric.dev/go-fabric/cluster/spec/descriptor"
	"thingfabric.dev/go-fabric/cluster/spec/deviceenergymanagement"
	"thingfabric.dev/go-fabric/cluster/spec/electricalenergymeasurement"
	"thingfabric.dev/go-fabric/cluster/spec/electricalpowermeasurement"
	"thingfabric.dev/go-fabric/cluster/spec/thermostat"
	"thingfabric.dev/go-fabric/cluster/spec/waterheatermanagement"
	"thingfabric.dev/go-fabric/cluster/spec/waterheatermode"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/im"

	"github.com/Project-Helianthus/helianthus-matterreg/command"
	"github.com/Project-Helianthus/helianthus-matterreg/node"
	"github.com/Project-Helianthus/helianthus-matterreg/node/nodetest"
	"github.com/Project-Helianthus/helianthus-matterreg/publication"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/catalog"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/heatpump"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

const (
	hierarchyLens  = "lens.installation_hierarchy"
	thermalLens    = "lens.thermal"
	provenanceLens = "lens.provenance"

	zoneKind      = "resource.zone"
	dhwKind       = "resource.domestic_hot_water"
	pumpKind      = "resource.pump"
	generatorKind = "resource.heat_generator"

	clusterDescriptor uint32 = 0x001D
	clusterIdentify   uint32 = 0x0003
	clusterGroups     uint32 = 0x0004
	clusterOnOff      uint32 = 0x0006
	clusterManagement uint32 = 0x0094
	clusterEnergy     uint32 = 0x0098
	clusterMode       uint32 = 0x009E
	clusterPump       uint32 = 0x0200
	clusterThermostat uint32 = 0x0201

	attrLocalTemperature uint32 = 0x0000
	attrAbsMinHeat       uint32 = 0x0003
	attrAbsMaxHeat       uint32 = 0x0004
	attrHeating          uint32 = 0x0012
	attrMinHeat          uint32 = 0x0015
	attrMaxHeat          uint32 = 0x0016
	attrControlSequence  uint32 = 0x001B
	attrSystemMode       uint32 = 0x001C
	attrFeatureMap       uint32 = 0xFFFC
	attrTagList          uint32 = 0x0004
	attrAttributeList    uint32 = 0xFFFB
)

// subjectOf is the dimension that names the resource of a thermal fact.
var subjectOf = map[string]string{
	zoneKind: "thermal.dimension.zone", dhwKind: "thermal.dimension.dhw", pumpKind: "thermal.dimension.pump",
	generatorKind: "thermal.dimension.heat_generator", "resource.meter": "equipment.dimension.unit",
}

type houseFact struct {
	lens string
	fact graph.LensFact
}

// house is a synthetic SemanticInput and ScopedOperations. Its facts are spread
// over three lenses as the catalog spreads them over its planes. An operation it
// carries out sets the facts its arguments name and publishes a new cut.
type house struct {
	mu       sync.Mutex
	kinds    map[string]string
	order    []string
	facts    []houseFact
	measures [][2]string
	cuts     map[semreg.Digest]map[string]graph.LensResult
	commits  []graph.CutRef
	routes   bool
	status   driver.OperationStatus
	readback func(element string, wished semreg.Value) semreg.Value
	// refuses names an operation the device does not carry out.
	refuses   semreg.DefinitionID
	returning func()
	requests  []driver.OperationRequest
	requested []graph.LensRequest
}

func newHouse() *house {
	return &house{kinds: map[string]string{}, cuts: map[semreg.Digest]map[string]graph.LensResult{}, status: command.StatusReadbackConfirmed}
}

// add lists a resource once; its facts can be stated again.
func (h *house) add(id, kind string) {
	if _, listed := h.kinds[id]; !listed {
		h.order = append(h.order, id)
	}
	h.kinds[id] = kind
}

func dimensionValue(value any) semreg.Value {
	switch v := value.(type) {
	case int:
		return *quantityOf(fmt.Sprint(v), 0, "unit.one")
	case string:
		id, token, _ := strings.Cut(v, "/")
		if token == "" {
			return semreg.Value{Kind: semreg.ValueText, Text: &v}
		}
		return semreg.Value{Kind: semreg.ValueSymbol, Symbol: &semreg.Symbol{Namespace: semreg.DefinitionID(id), Token: token, Known: true}}
	}
	panic("dimension value")
}

func quantityOf(coefficient string, exponent int32, unit semreg.DefinitionID) *semreg.Value {
	return &semreg.Value{Kind: semreg.ValueQuantity, Quantity: &semreg.Quantity{Number: semreg.Decimal{Coefficient: coefficient, Exponent10: exponent}, Unit: unit}}
}

func celsius(hundredths int) *semreg.Value {
	return quantityOf(fmt.Sprint(hundredths+27315), -2, "unit.kelvin")
}

func symbolsOf(element string, tokens ...string) *semreg.Value {
	value := &semreg.Value{Kind: semreg.ValueSymbols}
	for _, token := range tokens {
		value.Symbols = append(value.Symbols, semreg.Symbol{Namespace: semreg.DefinitionID(element), Token: token, Known: true})
	}
	return value
}

func symbolOf(element, token string) *semreg.Value {
	return &semreg.Value{Kind: semreg.ValueSymbol, Symbol: &symbolsOf(element, token).Symbols[0]}
}

func booleanOf(v bool) *semreg.Value { return &semreg.Value{Kind: semreg.ValueBoolean, Boolean: &v} }

func textOf(v string) *semreg.Value { return &semreg.Value{Kind: semreg.ValueText, Text: &v} }

// observedAt is 2026-01-15 10:30:00 UTC.
const observedAt = 1768473000

func lensOf(element string) string {
	for prefix, lens := range map[string]string{
		"energy.": thermalLens, "thermal.energy.": thermalLens, "thermal.nameplate.": thermalLens, "equipment.": provenanceLens,
		"thermal.measurement.electrical_power": thermalLens, "thermal.measurement.pump_capacity": thermalLens,
	} {
		if strings.HasPrefix(element, prefix) {
			return lens
		}
	}
	return hierarchyLens
}

// set states one fact of a resource. A nil value takes the fact away. The
// dimensions besides the subject are given as pairs of an id and a value.
func (h *house) set(id, element string, value *semreg.Value, dimensions ...any) {
	key := semreg.FactKey{FactID: semreg.DefinitionID(element)}
	key.PackID, key.PackVersion = "helianthus.pack.thermal", "1.0.0"
	subject := subjectOf[h.kinds[id]]
	if strings.HasPrefix(element, "energy.") {
		key.PackID, subject = "helianthus.pack.energy_management", "energy.dimension.subject"
	}
	for i := 0; i < len(dimensions); i += 2 {
		key.Dimensions = append(key.Dimensions, semreg.Dimension{ID: semreg.DefinitionID(dimensions[i].(string)), Value: dimensionValue(dimensions[i+1])})
	}
	key.Dimensions = append(key.Dimensions, semreg.Dimension{ID: semreg.DefinitionID(subject), Value: *textOf(id)})
	h.facts = slices.DeleteFunc(h.facts, func(f houseFact) bool {
		return string(f.fact.Subject) == id && reflect.DeepEqual(f.fact.Key, key)
	})
	if value == nil {
		return
	}
	candidate := semreg.CandidateID(fmt.Sprintf("candidate-%d", len(h.facts)))
	// An energy power is signed: the catalog gives it the direction of the feeder.
	var sign *graph.LensSign
	if element == "energy.esa.minimum_power" || element == "energy.esa.maximum_power" {
		sign = &graph.LensSign{Relation: &graph.ElementRef{ID: "infrastructure.relation.feeder_circuit"}}
	}
	h.facts = append(h.facts, houseFact{lens: lensOf(element), fact: graph.LensFact{
		Subject: semreg.ResourceID(id), Key: key, Sign: sign,
		Candidates: []semreg.FactCandidate{{
			CandidateID: candidate, Value: value,
			Times: semreg.Times{ReceivedAt: semreg.TimePoint{UnixNanoseconds: semreg.Int64(fmt.Sprint(observedAt * int64(time.Second))), ClockID: "clock.utc", UncertaintyNS: "0"}},
			Quality: semreg.Quality{
				Assertion: semreg.AssertionObserved, Qualification: semreg.QualificationQualified, Promotion: semreg.PromotionPromoted,
				Validity: semreg.ValidityGood, Availability: semreg.AvailabilityAvailable, Freshness: semreg.FreshnessFresh,
			},
		}},
		Evaluation: []semreg.EvaluatedFact{{CandidateID: candidate, Freshness: semreg.FreshnessFresh, EffectiveAvailability: semreg.AvailabilityAvailable}},
	}})
}

// publish makes the present facts a new cut.
func (h *house) publish() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.publishLocked()
}

func (h *house) publishLocked() {
	sum := sha256.Sum256([]byte(fmt.Sprintf("house-%d", len(h.commits))))
	ref := graph.CutRef{CutID: semreg.Digest("sha256:" + hex.EncodeToString(sum[:])), Completeness: graph.CutComplete}
	lenses := map[string]graph.LensResult{}
	for _, lens := range []string{hierarchyLens, thermalLens, provenanceLens} {
		result := graph.LensResult{Cut: ref}
		for _, id := range h.order {
			if h.kinds[id] == "resource.meter" && lens == hierarchyLens {
				continue
			}
			result.Resources = append(result.Resources, graph.LensResource{Resource: semreg.Resource{
				ResourceID: semreg.ResourceID(id), Kind: semreg.DefinitionID(h.kinds[id]), Anchor: semreg.ResourceAnchor{Class: semreg.AnchorFunction},
			}})
		}
		for _, fact := range h.facts {
			if fact.lens == lens {
				result.Facts = append(result.Facts, fact.fact)
			}
		}
		if lens == thermalLens {
			for _, pair := range h.measures {
				result.Relations = append(result.Relations, graph.LensRelation{
					Definition: semreg.CoreElement("relation.meter_measures", "1.0.0"), CoreType: graph.CoreMeasures, InPlane: true,
					From: semreg.ResourceID(pair[0]), To: semreg.ResourceID(pair[1]),
				})
			}
		}
		lenses[lens] = result
	}
	h.cuts[ref.CutID] = lenses
	h.commits = append(h.commits, ref)
}

// Capture implements driver.SemanticInput. Each resource has one service with a
// capability and a route for every operation its profile names.
func (h *house) Capture(context.Context, driver.Filter) (driver.SemanticCut, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cut := driver.SemanticCut{Ref: h.commits[len(h.commits)-1]}
	if !h.routes {
		return cut, nil
	}
	source, err := catalog.Load()
	if err != nil {
		return cut, err
	}
	for _, id := range h.order {
		profile, _ := source.Lookup(h.kinds[id])
		snapshot := semreg.Snapshot{AssetID: semreg.AssetID("asset." + id), Revisions: semreg.RevisionVector{Semantic: "7", Capabilities: "5"}}
		service := semreg.ServiceInstance{
			InstanceID: semreg.ServiceInstanceID("service." + id), AssetID: snapshot.AssetID, BindingID: "binding.synthetic",
			SourceEpochID: "epoch.synthetic", DriverGeneration: "1", Resource: ptrOf(semreg.ResourceID(id)), Revision: "3",
		}
		snapshot.Services = []semreg.ServiceInstance{service}
		seen := map[string]bool{}
		for _, row := range profile.Commands {
			var references []composition.OperationRef
			for side := &row; side != nil; side = side.Other {
				references = append(references, composition.OperationRef{Operation: side.Operation, Capability: side.Capability})
				if side.Fallback != nil {
					references = append(references, *side.Fallback)
				}
			}
			for _, reference := range references {
				if seen[reference.Operation] {
					continue
				}
				seen[reference.Operation] = true
				capability := semreg.CapabilityInstance{
					InstanceID: semreg.CapabilityInstanceID(id + "/" + reference.Capability), AssetID: snapshot.AssetID, ServiceInstance: service.InstanceID,
					Definition: semreg.DefinitionRef{ID: semreg.DefinitionID(reference.Capability), Version: "1.0.0"},
					BindingID:  service.BindingID, SourceEpochID: service.SourceEpochID, DriverGeneration: service.DriverGeneration, Revision: "4",
				}
				snapshot.Capabilities = append(snapshot.Capabilities, capability)
				route := driver.SettingRoute{
					For:       driver.Element{Subject: driver.NodeRef{Bridge: "bridge.synthetic", ID: semreg.ResourceID(id)}},
					Operation: semreg.DefinitionRef{ID: semreg.DefinitionID(reference.Operation), Version: "1.0.0"},
				}
				route.Route.CapabilityInstance, route.Route.ServiceInstance = capability.InstanceID, service.InstanceID
				route.Route.BindingID, route.Route.SourceEpochID, route.Route.DriverGeneration = service.BindingID, service.SourceEpochID, service.DriverGeneration
				cut.SettingRoutes = append(cut.SettingRoutes, route)
			}
		}
		cut.Snapshots = append(cut.Snapshots, snapshot)
	}
	return cut, nil
}

func ptrOf[T any](v T) *T { return &v }

// Resume implements driver.SemanticInput. The position is the number of commits.
func (h *house) Resume(_ context.Context, cursor driver.Cursor, _ driver.Filter) (driver.Changes, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	from := len(h.commits)
	if cursor != (driver.Cursor{}) {
		if _, err := fmt.Sscan(string(cursor.Position), &from); err != nil {
			return driver.Changes{}, err
		}
	}
	out := driver.Changes{Cursor: driver.Cursor{Incarnation: "incarnation.synthetic", Position: semreg.Uint64(fmt.Sprint(len(h.commits)))}}
	for _, ref := range h.commits[from:] {
		out.Commits = append(out.Commits, driver.SemanticCut{Ref: ref})
	}
	return out, nil
}

// RetrieveLens implements driver.SemanticInput.
func (h *house) RetrieveLens(_ context.Context, ref graph.CutRef, request graph.LensRequest) (graph.LensResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.requested = append(h.requested, request)
	result, ok := h.cuts[ref.CutID][string(request.Lens)]
	if !ok {
		return graph.LensResult{}, errors.New("unknown cut or lens")
	}
	return result, nil
}

// SumMembers implements driver.SemanticInput; the bridge does not call it.
func (*house) SumMembers(context.Context, graph.CutRef, graph.LensRequest, semreg.DefinitionRef, semreg.ResourceID) (graph.MemberSum, error) {
	return graph.MemberSum{}, errors.New("not used")
}

// run carries out an operation. returning runs after its commit and before the
// call returns.
func (h *house) run(request driver.OperationRequest) (driver.OperationResult, error) {
	result, err := h.carryOut(request)
	if h.returning != nil {
		h.returning()
	}
	return result, err
}

func (h *house) carryOut(request driver.OperationRequest) (driver.OperationResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, argument := range request.Arguments {
		if err := argument.Value.Validate(); err != nil {
			return driver.OperationResult{}, fmt.Errorf("argument %s: %w", argument.ID, err)
		}
		if i > 0 && cmp.Compare(request.Arguments[i-1].ID, argument.ID) >= 0 {
			return driver.OperationResult{}, errors.New("arguments are not in the order of their ids")
		}
	}
	h.requests = append(h.requests, request)
	if h.status != command.StatusReadbackConfirmed {
		return driver.OperationResult{Status: h.status}, nil
	}
	if request.Operation.ID == h.refuses {
		return driver.OperationResult{Status: command.StatusFailed}, nil
	}
	id := strings.TrimPrefix(string(request.AssetID), "asset.")
	for _, argument := range request.Arguments {
		value := argument.Value
		if h.readback != nil {
			value = h.readback(string(argument.ID), value)
		}
		h.set(id, string(argument.ID), &value)
	}
	h.publishLocked()
	return driver.OperationResult{Status: h.status}, nil
}

// Invoke implements driver.ScopedOperations.
func (h *house) Invoke(_ context.Context, request driver.OperationRequest) (driver.OperationResult, error) {
	return h.run(request)
}

// InvokeCallBound implements driver.ScopedOperations.
func (h *house) InvokeCallBound(_ context.Context, request driver.OperationRequest) (driver.OperationResult, error) {
	return h.run(request)
}

// taken returns the operations sent since the last call as text.
func (h *house) taken() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []string{}
	for _, request := range h.requests {
		line := string(request.Operation.ID)
		for _, argument := range request.Arguments {
			line += " " + string(argument.ID) + "=" + valueText(argument.Value)
		}
		out = append(out, line)
	}
	h.requests = nil
	return out
}

func valueText(value semreg.Value) string {
	switch value.Kind {
	case semreg.ValueQuantity:
		return fmt.Sprintf("%se%d %s", value.Quantity.Number.Coefficient, value.Quantity.Number.Exponent10, value.Quantity.Unit)
	case semreg.ValueSymbol:
		return value.Symbol.Token
	case semreg.ValueBoolean:
		return fmt.Sprint(*value.Boolean)
	}
	return string(value.Kind)
}

func (h *house) zone(id string) {
	h.add(id, zoneKind)
	h.set(id, "thermal.measurement.air_temperature", quantityOf("294154", -3, "unit.kelvin"))
	h.set(id, "thermal.setpoint.occupied_heating", celsius(2100))
	h.set(id, "thermal.mode.zone", symbolOf("thermal.mode.zone", "comfort"))
	h.set(id, "thermal.limit.absolute_minimum_heating_setpoint", celsius(500))
	h.set(id, "thermal.limit.absolute_maximum_heating_setpoint", celsius(3500))
	h.set(id, "thermal.limit.minimum_heating_setpoint", celsius(700))
	h.set(id, "thermal.limit.maximum_heating_setpoint", celsius(3000))
}

func (h *house) circuit(id string) {
	h.add(id, dhwKind)
	h.set(id, "thermal.dhw.heater_types", symbolsOf("thermal.dhw.heater_types", "heat_pump", "immersion_element_1"))
	h.set(id, "thermal.dhw.heat_demand", symbolsOf("thermal.dhw.heat_demand", "heat_pump"))
	h.set(id, "thermal.dhw.boost_state", symbolOf("thermal.dhw.boost_state", "inactive"))
	h.set(id, "thermal.mode.dhw_supported", symbolsOf("thermal.mode.dhw_supported", "off", "auto", "eco", "on"))
	h.set(id, "thermal.mode.dhw", symbolOf("thermal.mode.dhw", "eco"))
	h.set(id, "thermal.measurement.dhw_temperature", celsius(4850))
	h.set(id, "thermal.setpoint.dhw_temperature_setpoint", celsius(5000))
	for index, record := range [][3]int{{4500, 3500, 6000}, {5000, 4000, 6500}} {
		for i, name := range []string{"value", "minimum", "maximum"} {
			h.set(id, "thermal.dhw.setpoint_temperature_"+name, celsius(record[i]), "thermal.dimension.dhw_setpoint", index)
		}
	}
}

func (h *house) pump(id string) {
	h.add(id, pumpKind)
	h.set(id, "thermal.status.pump_running", symbolOf("thermal.status.pump_running", "on"))
	h.set(id, "thermal.mode.pump_operation", symbolOf("thermal.mode.pump_operation", "normal"))
	h.set(id, "thermal.mode.pump_effective_operation", symbolOf("thermal.mode.pump_effective_operation", "normal"))
	h.set(id, "thermal.mode.pump_effective_control", symbolOf("thermal.mode.pump_effective_control", "proportional_pressure"))
	h.set(id, "thermal.measurement.pump_capacity", quantityOf("455", -3, "unit.ratio"))
	h.set(id, "thermal.nameplate.pump_maximum_pressure", quantityOf("6", 4, "unit.pascal"))
	h.set(id, "thermal.nameplate.pump_maximum_speed", quantityOf("80", 0, "unit.reciprocal_second"))
	h.set(id, "thermal.nameplate.pump_maximum_flow", quantityOf("9", -4, "unit.cubic_metre_per_second"))
	h.set(id, "thermal.nameplate.pump_minimum_constant_speed", quantityOf("20", 0, "unit.reciprocal_second"))
}

func (h *house) generator(id string) {
	h.add(id, generatorKind)
	h.set(id, "thermal.measurement.electrical_power", quantityOf("15005", -1, "unit.watt"))
	h.set(id, "energy.esa.type", symbolOf("energy.esa.type", "space_heating"))
	h.set(id, "energy.esa.can_generate", booleanOf(false))
	h.set(id, "energy.esa.state", symbolOf("energy.esa.state", "online"))
	h.set(id, "energy.esa.minimum_power", quantityOf("5", 2, "unit.watt"))
	h.set(id, "energy.esa.maximum_power", quantityOf("4", 3, "unit.watt"))
	h.set(id, "energy.esa.opt_out", symbolOf("energy.esa.opt_out", "no_opt_out"))
	h.set(id, "energy.esa.adjustment_cause", symbolOf("energy.esa.adjustment_cause", "no_adjustment"))
	h.adjustment(id, 1, "2", "4", "600", "3600")
	h.adjustment(id, 0, "1", "2", "60", "600")
	h.set(id, "thermal.energy.electrical_consumed", quantityOf("36", 6, "unit.joule"),
		"thermal.dimension.period", "thermal.dimension.period/day", "thermal.dimension.period_offset", 0)
	h.set(id, "thermal.energy.electrical_consumed", quantityOf("72", 6, "unit.joule"),
		"thermal.dimension.period", "thermal.dimension.period/day", "thermal.dimension.period_offset", 1)
	h.set(id, "thermal.energy.electrical_consumed", quantityOf("36", 7, "unit.joule"),
		"thermal.dimension.period", "thermal.dimension.period/month", "thermal.dimension.period_offset", 0)
	meter := id + "-meter"
	h.add(meter, "resource.meter")
	h.set(meter, "equipment.time.timezone", textOf("PT2H"))
	h.measures = append(h.measures, [2]string{meter, id})
}

// adjustment states one range of the power adjustment, in kilowatts and seconds.
func (h *house) adjustment(id string, index int, minimum, maximum, shortest, longest string) {
	for name, value := range map[string]*semreg.Value{
		"minimum_power": quantityOf(minimum, 3, "unit.watt"), "maximum_power": quantityOf(maximum, 3, "unit.watt"),
		"minimum_duration": quantityOf(shortest, 0, "unit.second"), "maximum_duration": quantityOf(longest, 0, "unit.second"),
	} {
		h.set(id, "energy.esa.adjustment_"+name, value, "energy.dimension.adjustment_range", index)
	}
}

// heating is a commissioned bridge over a house with the profiles of the catalog.
type heating struct {
	*house
	t      *testing.T
	ctx    context.Context
	site   *fabrictest.Site
	pair   *fabrictest.Pair
	bridge *node.Bridge
}

func startHeating(t *testing.T, furnish func(*house)) *heating {
	t.Helper()
	h := newHouse()
	furnish(h)
	h.publish()
	source, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)
	ctx := bounded(t)
	cfg := nodetest.Config(f.Dir)
	cfg.Profiles, cfg.Input, cfg.Roster = source.Profiles(), h, nil
	cfg.Lens = graph.LensRequest{Lens: hierarchyLens}
	cfg.Join = []graph.LensRequest{{Lens: thermalLens}, {Lens: provenanceLens}}
	seen := map[string]bool{"": true}
	for _, profile := range cfg.Profiles {
		rows := slices.Clone(profile.Attributes)
		for _, part := range profile.Parts {
			rows = append(rows, part.Attributes...)
		}
		for _, row := range rows {
			for _, element := range []string{row.Element, row.Fallback} {
				if !seen[element] {
					seen[element] = true
					cfg.Roster = append(cfg.Roster, publication.Row{Element: element, Kind: "attribute", Disposition: publication.Transformed})
				}
			}
		}
	}
	bridge, err := node.NewWith(cfg, f.Launcher)
	if err != nil {
		t.Fatal(err)
	}
	bridge.SetOperations(h)
	if err := bridge.Start(ctx); err != nil {
		t.Fatal(err)
	}
	out := &heating{house: h, t: t, ctx: ctx, site: f.Site, bridge: bridge}
	if report := out.refresh(); len(report.Refused) != 0 || len(report.Values) != 0 {
		t.Fatalf("report %+v", report)
	}
	_, out.pair = f.Commission(ctx)
	h.mu.Lock()
	h.routes = true
	h.mu.Unlock()
	return out
}

func (h *heating) refresh() node.Report {
	h.t.Helper()
	report, err := h.bridge.Refresh(h.ctx)
	if err != nil {
		h.t.Fatalf("refresh: %v", err)
	}
	return report
}

// change edits the facts, publishes them and refreshes the bridge.
func (h *heating) change(edit func(*house)) node.Report {
	h.t.Helper()
	h.mu.Lock()
	edit(h.house)
	h.publishLocked()
	h.mu.Unlock()
	return h.refresh()
}

func (h *heating) endpoint(id string) uint16 {
	h.t.Helper()
	number := h.bridge.Numbers()[node.RootKey(id).String()]
	if number == 0 {
		h.t.Fatalf("%s has no endpoint: %+v", id, h.bridge.Report())
	}
	return number
}

func (h *heating) part(id, role string) uint16 {
	h.t.Helper()
	number := h.bridge.Numbers()[node.PartKey(id, role).String()]
	if number == 0 {
		h.t.Fatalf("%s has no part %s: %+v", id, role, h.bridge.Report())
	}
	return number
}

func (h *heating) read(endpoint uint16, cluster, attribute uint32) any {
	h.t.Helper()
	return readModel(h.ctx, h.t, h.site, h.pair, endpoint, cluster, attribute)
}

func (h *heating) expect(endpoint uint16, cluster uint32, want map[uint32]any) {
	h.t.Helper()
	for attribute, value := range want {
		if got := h.read(endpoint, cluster, attribute); !reflect.DeepEqual(got, value) {
			h.t.Errorf("0x%04X/0x%04X reads %#v, want %#v", cluster, attribute, got, value)
		}
	}
}

func statusOf(t *testing.T, err error) im.StatusCode {
	t.Helper()
	var refused *client.StatusError
	switch {
	case err == nil:
		return im.StatusSuccess
	case errors.As(err, &refused):
		return refused.Status
	}
	t.Fatalf("no status: %v", err)
	return 0
}

func (h *heating) write(endpoint uint16, cluster, attribute uint32, value spec.Encodable) im.StatusCode {
	h.t.Helper()
	return statusOf(h.t, fabrictest.Write(h.ctx, h.pair, client.AttributeAt(endpoint, cluster, attribute), value))
}

func (h *heating) invoke(endpoint uint16, cluster, id uint32, fields spec.Encodable) im.StatusCode {
	h.t.Helper()
	_, err := fabrictest.Invoke(h.ctx, h.pair, client.CommandAt(endpoint, cluster, id), fields)
	return statusOf(h.t, err)
}

func (h *heating) sent(want ...string) {
	h.t.Helper()
	if want == nil {
		want = []string{}
	}
	if got := h.taken(); !reflect.DeepEqual(got, want) {
		h.t.Errorf("operations %q, want %q", got, want)
	}
}

func deviceTypes(h *heating, endpoint uint16) []uint32 {
	var out []uint32
	for _, item := range nodetest.Descriptor(h.ctx, h.t, h.site, h.pair, endpoint).DeviceTypeList {
		out = append(out, uint32(item.DeviceType))
	}
	return out
}

// TestTheAggregatorListsTheFourHeatingDevicesWithTheirValues publishes one
// resource of each kind and reads everything the target maps for it.
func TestTheAggregatorListsTheFourHeatingDevicesWithTheirValues(t *testing.T) {
	h := startHeating(t, func(h *house) {
		h.zone("zone-a")
		h.circuit("dhw-a")
		h.pump("pump-a")
		h.generator("generator-a")
	})
	listed := map[uint32]string{}
	for _, part := range nodetest.Descriptor(h.ctx, t, h.site, h.pair, aggregatorEP).PartsList {
		for _, id := range []string{"zone-a", "dhw-a", "pump-a", "generator-a"} {
			if h.endpoint(id) == uint16(part) {
				types := deviceTypes(h, uint16(part))
				listed[types[0]] = id
			}
		}
	}
	if want := map[uint32]string{0x0301: "zone-a", 0x050F: "dhw-a", 0x0303: "pump-a", 0x0309: "generator-a"}; !reflect.DeepEqual(listed, want) {
		t.Fatalf("the aggregator lists %v, want %v", listed, want)
	}

	t.Run("thermostat", func(t *testing.T) {
		at := h.endpoint("zone-a")
		h.expect(at, clusterThermostat, map[uint32]any{
			attrLocalTemperature: int64(2100), attrHeating: int64(2100), attrSystemMode: uint64(4), attrControlSequence: uint64(2),
			attrAbsMinHeat: int64(500), attrAbsMaxHeat: int64(3500), attrMinHeat: int64(700), attrMaxHeat: int64(3000), attrFeatureMap: uint64(1),
		})
		h.expect(at, clusterIdentify, map[uint32]any{0: uint64(0), 1: uint64(0), attrFeatureMap: uint64(0)})
		h.expect(at, clusterGroups, map[uint32]any{0: uint64(128), attrFeatureMap: uint64(1)})
	})
	t.Run("water heater", func(t *testing.T) {
		at := h.endpoint("dhw-a")
		h.expect(at, clusterManagement, map[uint32]any{0: uint64(5), 1: uint64(4), 5: uint64(0), attrFeatureMap: uint64(0)})
		option := func(label string, mode uint8, tags ...waterheatermode.ModeTag) waterheatermode.ModeOptionStruct {
			out := waterheatermode.ModeOptionStruct{Label: label, Mode: mode}
			for _, tag := range tags {
				out.ModeTags = append(out.ModeTags, waterheatermode.ModeTagStruct{Value: tag})
			}
			return out
		}
		h.expect(at, clusterMode, map[uint32]any{
			0: spec.List[waterheatermode.ModeOptionStruct]{option("Off", 0, 0x4000), option("Auto", 1, 0, 0x4002), option("Eco", 2, 4), option("Manual", 3, 0x4001)},
			1: uint64(2), attrFeatureMap: uint64(0),
		})
		h.expect(at, clusterThermostat, map[uint32]any{
			attrLocalTemperature: int64(4850), attrHeating: int64(5000), attrSystemMode: uint64(4), attrControlSequence: uint64(2),
			attrAbsMinHeat: int64(4000), attrAbsMaxHeat: int64(6500), attrFeatureMap: uint64(1),
		})
	})
	t.Run("pump", func(t *testing.T) {
		at := h.endpoint("pump-a")
		h.expect(at, clusterOnOff, map[uint32]any{0: true, attrFeatureMap: uint64(0)})
		h.expect(at, clusterPump, map[uint32]any{
			0x00: int64(600), 0x01: uint64(4800), 0x02: uint64(32), 0x05: nil, 0x06: nil, 0x07: uint64(1200), 0x08: nil,
			0x11: uint64(0), 0x12: uint64(2), 0x13: int64(9100), 0x20: uint64(0), attrFeatureMap: uint64(2 | 8),
		})
	})
	t.Run("heat pump", func(t *testing.T) {
		source, energy, sensor := h.part("generator-a", heatpump.RolePowerSource), h.part("generator-a", heatpump.RoleDeviceEnergyMgmt), h.part("generator-a", heatpump.RoleElectricalSensor)
		for number, want := range map[uint16]uint32{source: 0x0011, energy: 0x050D, sensor: 0x0510} {
			if got := deviceTypes(h, number); got[0] != want {
				t.Errorf("part %d has device type 0x%04X, want 0x%04X", number, got[0], want)
			}
		}
		h.expect(sensor, clusterElecPwr, map[uint32]any{
			0x00: uint64(2), 0x01: uint64(3), 0x04: nil, 0x05: nil, 0x08: int64(1500500), attrFeatureMap: uint64(2),
		})
		accuracy, _ := h.read(sensor, clusterElecPwr, 0x02).(spec.List[electricalpowermeasurement.MeasurementAccuracyStruct])
		if len(accuracy) != 3 || accuracy[0].MeasurementType != 5 || accuracy[1].MeasurementType != 1 || accuracy[2].MeasurementType != 2 ||
			accuracy[0].Measured || accuracy[0].MinMeasuredValue != -(1<<62) || accuracy[0].AccuracyRanges[0].RangeMax != 1<<62 {
			t.Errorf("accuracy %+v", accuracy)
		}
		h.expectGeneratorEnergy(sensor)
		h.expect(sensor, clusterPowerTop, map[uint32]any{attrFeatureMap: uint64(2)})
		h.expect(energy, clusterEnergy, map[uint32]any{
			0: uint64(1), 1: false, 2: uint64(1), 3: int64(500000), 4: int64(4000000), 7: uint64(0), attrFeatureMap: uint64(1),
			5: deviceenergymanagement.PowerAdjustCapabilityStruct{PowerAdjustCapability: spec.Nullable[[]deviceenergymanagement.PowerAdjustStruct]{
				Value: []deviceenergymanagement.PowerAdjustStruct{
					{MinPower: 1000000, MaxPower: 2000000, MinDuration: 60, MaxDuration: 600},
					{MinPower: 2000000, MaxPower: 4000000, MinDuration: 600, MaxDuration: 3600},
				},
			}},
		})
		numbers := []any{}
		for _, number := range []uint16{h.endpoint("generator-a"), source, energy, sensor} {
			numbers = append(numbers, uint64(number))
		}
		slices.SortFunc(numbers, func(a, b any) int { return cmp.Compare(a.(uint64), b.(uint64)) })
		h.expect(source, clusterPowerSrc, map[uint32]any{0: uint64(0), 1: uint64(0), 2: "Mains", 5: uint64(0), 0x1F: numbers, attrFeatureMap: uint64(1)})
		if got, want := h.read(source, clusterDescriptor, attrTagList), tagList(15, 1); !reflect.DeepEqual(got, want) {
			t.Errorf("tags %#v, want %#v", got, want)
		}
	})
}

func tagList(namespace descriptor.Namespace, tag uint8) any {
	return spec.List[descriptor.Semtag]{{MfgCode: spec.NullOf[uint16](), NamespaceId: namespace, Tag: tag}}
}

// subscribe collects the reported values of one attribute.
func (h *heating) subscribe(endpoint uint16, cluster, attribute uint32) func() []int64 {
	h.t.Helper()
	var mu sync.Mutex
	var reports []int64
	sub, err := fabrictest.Subscribe(h.ctx, h.pair, fabrictest.SubscribeRequest{
		Attributes: []fabrictest.AttributePath{client.AttributeAt(endpoint, cluster, attribute)}, MaxIntervalCeiling: ptrOf(time.Minute),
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
		h.t.Fatal(err)
	}
	h.t.Cleanup(sub.Close)
	return func() []int64 { mu.Lock(); defer mu.Unlock(); return slices.Clone(reports) }
}

func (h *heating) awaitLast(what string, reports func() []int64, want int64) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(h.ctx, 10*time.Second)
	defer cancel()
	if err := h.site.Eventually(ctx, what, func() bool { got := reports(); return len(got) > 0 && got[len(got)-1] == want }); err != nil {
		h.t.Fatalf("%v: reports %v", err, reports())
	}
}

const occupied = "thermal.operation.set_occupied_heating thermal.setpoint.occupied_heating="

// TestAHeatingSetpointIsDispatchedOnceAndReadBack covers the write and the raise
// or lower command of a zone. The device takes steps of half a kelvin, so what is
// read back differs from what was asked.
func TestAHeatingSetpointIsDispatchedOnceAndReadBack(t *testing.T) {
	h := startHeating(t, func(h *house) { h.zone("zone-a") })
	h.house.readback = func(element string, wished semreg.Value) semreg.Value {
		if wished.Kind == semreg.ValueQuantity {
			return *celsius(2250)
		}
		return wished
	}
	at := h.endpoint("zone-a")
	reports := h.subscribe(at, clusterThermostat, attrHeating)
	if status := h.write(at, clusterThermostat, attrHeating, spec.Int16(2237)); status != im.StatusSuccess {
		t.Fatalf("write: %v", status)
	}
	h.sent(occupied + "29552e-2 unit.kelvin")
	h.refresh()
	h.awaitLast("the value read back", reports, 2250)
	h.expect(at, clusterThermostat, map[uint32]any{attrHeating: int64(2250)})

	// The step starts from the value read back, not from the value written.
	h.house.readback = nil
	if status := h.invoke(at, clusterThermostat, 0, thermostat.SetpointRaiseLowerRequest{Mode: thermostat.SetpointRaiseLowerModeBoth, Amount: -15}); status != im.StatusSuccess {
		t.Fatalf("raise or lower: %v", status)
	}
	h.sent(occupied + "29415e-2 unit.kelvin")
	h.refresh()
	h.awaitLast("the lowered setpoint", reports, 2100)

	// A sum outside the limits becomes the limit.
	if status := h.invoke(at, clusterThermostat, 0, thermostat.SetpointRaiseLowerRequest{Mode: thermostat.SetpointRaiseLowerModeHeat, Amount: 127}); status != im.StatusSuccess {
		t.Fatalf("raise: %v", status)
	}
	h.sent(occupied + "30315e-2 unit.kelvin")
	h.refresh()
	h.awaitLast("the upper limit", reports, 3000)
}

// TestTheValueReadBackStaysWhenItIsAppliedBeforeTheWriteReturns applies the commit
// of the readback while the operation call is still returning. The server stores
// the value written after that, and no later commit comes.
func TestTheValueReadBackStaysWhenItIsAppliedBeforeTheWriteReturns(t *testing.T) {
	h := startHeating(t, func(h *house) { h.zone("zone-a"); h.circuit("dhw-a"); h.pump("pump-a") })
	const (
		zoneSetpoint, zoneMaximum = "thermal.setpoint.occupied_heating", "thermal.limit.maximum_heating_setpoint"
		waterSetpoint, pumpMode   = "thermal.setpoint.dhw_temperature_setpoint", "thermal.mode.pump_operation"
	)
	back := map[string]semreg.Value{}
	h.readback = func(element string, _ semreg.Value) semreg.Value { return back[element] }
	refresh := func() {
		if _, err := h.bridge.Refresh(h.ctx); err != nil {
			t.Errorf("refresh: %v", err)
		}
	}
	for _, step := range []struct {
		name, resource, element string
		cluster, attribute      uint32
		value                   spec.Encodable
		readback                *semreg.Value
		want                    any
	}{
		{"a rounded setpoint", "zone-a", zoneSetpoint, clusterThermostat, attrHeating, spec.Int16(2237), celsius(2250), int64(2250)},
		{"a setpoint the device did not move", "zone-a", zoneSetpoint, clusterThermostat, attrHeating, spec.Int16(2300), celsius(2250), int64(2250)},
		{"a setpoint taken as written", "zone-a", zoneSetpoint, clusterThermostat, attrHeating, spec.Int16(2200), celsius(2200), int64(2200)},
		{"a limit", "zone-a", zoneMaximum, clusterThermostat, attrMaxHeat, spec.Int16(2885), celsius(2900), int64(2900)},
		{"a hot water setpoint", "dhw-a", waterSetpoint, clusterThermostat, attrHeating, spec.Int16(5120), celsius(5100), int64(5100)},
		{"a pump mode", "pump-a", pumpMode, clusterPump, 0x20, spec.Uint8(1), symbolOf(pumpMode, "maximum"), uint64(2)},
		{"a pump mode the device did not move", "pump-a", pumpMode, clusterPump, 0x20, spec.Uint8(1), symbolOf(pumpMode, "maximum"), uint64(2)},
	} {
		t.Run(step.name, func(t *testing.T) {
			h.t = t
			back[step.element] = *step.readback
			at := h.endpoint(step.resource)
			h.returning = refresh
			if status := h.write(at, step.cluster, step.attribute, step.value); status != im.StatusSuccess {
				t.Fatalf("write: %v", status)
			}
			h.returning = nil
			h.expect(at, step.cluster, map[uint32]any{step.attribute: step.want})
			if sent := h.taken(); len(sent) != 1 {
				t.Errorf("operations %q", sent)
			}
			h.refresh()
			h.expect(at, step.cluster, map[uint32]any{step.attribute: step.want})
		})
	}
}

// TestTheValueReadBackStaysUnderContinuousRefreshes refreshes the bridge without
// pause while a controller writes, as the driver does, so a refresh can end at any
// point of a write.
func TestTheValueReadBackStaysUnderContinuousRefreshes(t *testing.T) {
	h := startHeating(t, func(h *house) { h.zone("zone-a"); h.pump("pump-a") })
	const pumpMode = "thermal.mode.pump_operation"
	h.readback = func(element string, wished semreg.Value) semreg.Value {
		if element == pumpMode {
			return *symbolOf(pumpMode, "maximum")
		}
		return *celsius(2250)
	}
	zone, pump := h.endpoint("zone-a"), h.endpoint("pump-a")
	for i := range 20 {
		stop, done := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-stop:
					return
				default:
					if _, err := h.bridge.Refresh(h.ctx); err != nil {
						t.Errorf("refresh: %v", err)
						return
					}
				}
			}
		}()
		if status := h.write(zone, clusterThermostat, attrHeating, spec.Int16(int16(2200+i))); status != im.StatusSuccess {
			t.Errorf("setpoint: %v", status)
		}
		if status := h.write(pump, clusterPump, 0x20, spec.Uint8(1)); status != im.StatusSuccess {
			t.Errorf("pump mode: %v", status)
		}
		close(stop)
		<-done
		h.refresh()
		h.expect(zone, clusterThermostat, map[uint32]any{attrHeating: int64(2250)})
		h.expect(pump, clusterPump, map[uint32]any{0x20: uint64(2)})
	}
}

// TestARefusedOperationChangesNothing covers what is refused before an operation
// and an operation the device does not confirm.
func TestARefusedOperationChangesNothing(t *testing.T) {
	h := startHeating(t, func(h *house) { h.zone("zone-a") })
	at := h.endpoint("zone-a")
	unchanged := func() {
		t.Helper()
		h.expect(at, clusterThermostat, map[uint32]any{
			attrHeating: int64(2100), attrSystemMode: uint64(4), attrMinHeat: int64(700), attrMaxHeat: int64(3000), attrControlSequence: uint64(2),
		})
	}
	raise := func(mode thermostat.SetpointRaiseLowerModeEnum) im.StatusCode {
		return h.invoke(at, clusterThermostat, 0, thermostat.SetpointRaiseLowerRequest{Mode: mode, Amount: 5})
	}
	for name, attempt := range map[string]struct {
		do   func() im.StatusCode
		want im.StatusCode
	}{
		"setpoint below the limits":   {func() im.StatusCode { return h.write(at, clusterThermostat, attrHeating, spec.Int16(699)) }, im.StatusConstraintError},
		"setpoint above the limits":   {func() im.StatusCode { return h.write(at, clusterThermostat, attrHeating, spec.Int16(3001)) }, im.StatusConstraintError},
		"minimum below the absolute":  {func() im.StatusCode { return h.write(at, clusterThermostat, attrMinHeat, spec.Int16(499)) }, im.StatusConstraintError},
		"minimum above the maximum":   {func() im.StatusCode { return h.write(at, clusterThermostat, attrMinHeat, spec.Int16(3001)) }, im.StatusConstraintError},
		"maximum above the absolute":  {func() im.StatusCode { return h.write(at, clusterThermostat, attrMaxHeat, spec.Int16(3501)) }, im.StatusConstraintError},
		"maximum below the minimum":   {func() im.StatusCode { return h.write(at, clusterThermostat, attrMaxHeat, spec.Int16(699)) }, im.StatusConstraintError},
		"raise of the cool setpoint":  {func() im.StatusCode { return raise(thermostat.SetpointRaiseLowerModeCool) }, im.StatusFailure},
		"a mode without an operation": {func() im.StatusCode { return h.write(at, clusterThermostat, attrSystemMode, spec.Uint8(5)) }, im.StatusFailure},
	} {
		if status := attempt.do(); status != attempt.want {
			t.Errorf("%s: status %v, want %v", name, status, attempt.want)
		}
		h.sent()
	}
	if status := h.write(at, clusterThermostat, attrSystemMode, spec.Uint8(3)); status == im.StatusSuccess {
		t.Error("cooling is accepted")
	}
	h.sent()
	unchanged()

	// The reported mode and each control sequence that is valid with the feature
	// Heating are accepted without effect.
	if status := h.write(at, clusterThermostat, attrSystemMode, spec.Uint8(4)); status != im.StatusSuccess {
		t.Errorf("reported mode: %v", status)
	}
	for sequence, want := range []im.StatusCode{
		im.StatusConstraintError, im.StatusConstraintError, im.StatusSuccess, im.StatusSuccess, im.StatusConstraintError, im.StatusConstraintError,
	} {
		if status := h.write(at, clusterThermostat, attrControlSequence, spec.Uint8(uint8(sequence))); status != want {
			t.Errorf("control sequence %d: %v, want %v", sequence, status, want)
		}
	}
	h.sent()
	unchanged()

	// An operation the device refuses is sent once and leaves the values as they are.
	h.house.status = command.StatusFailed
	if status := h.write(at, clusterThermostat, attrHeating, spec.Int16(2200)); status != im.StatusFailure {
		t.Errorf("unconfirmed write: %v", status)
	}
	if status := raise(thermostat.SetpointRaiseLowerModeHeat); status != im.StatusFailure {
		t.Errorf("unconfirmed raise: %v", status)
	}
	h.sent(occupied+"29515e-2 unit.kelvin", occupied+"29465e-2 unit.kelvin")
	h.refresh()
	unchanged()
}

// TestTheOperationsOfAZone covers the mode and the user limits, and the operation
// that takes the place of the heating setpoint where the zone does not publish it.
func TestTheOperationsOfAZone(t *testing.T) {
	h := startHeating(t, func(h *house) { h.zone("zone-a") })
	at := h.endpoint("zone-a")
	step := func(attribute uint32, value spec.Encodable, operation string, reads any) {
		t.Helper()
		if status := h.write(at, clusterThermostat, attribute, value); status != im.StatusSuccess {
			t.Errorf("0x%04X: %v", attribute, status)
		}
		h.sent(operation)
		h.refresh()
		h.expect(at, clusterThermostat, map[uint32]any{attribute: reads})
	}
	step(attrSystemMode, spec.Uint8(0), "thermal.operation.set_zone_mode thermal.mode.zone=off", uint64(0))
	step(attrSystemMode, spec.Uint8(4), "thermal.operation.set_zone_mode thermal.mode.zone=auto", uint64(4))
	step(attrMinHeat, spec.Int16(800), "thermal.operation.set_minimum_heating_setpoint thermal.limit.minimum_heating_setpoint=28115e-2 unit.kelvin", int64(800))
	step(attrMaxHeat, spec.Int16(2885), "thermal.operation.set_maximum_heating_setpoint thermal.limit.maximum_heating_setpoint=302e0 unit.kelvin", int64(2885))

	h.change(func(h *house) {
		h.set("zone-a", "thermal.setpoint.occupied_heating", nil)
		h.set("zone-a", "thermal.setpoint.temperature_setpoint", celsius(1900))
	})
	h.expect(at, clusterThermostat, map[uint32]any{attrHeating: int64(1900)})
	const general = "thermal.operation.set_temperature thermal.setpoint.temperature_setpoint="
	step(attrHeating, spec.Int16(1950), general+"29265e-2 unit.kelvin", int64(1950))
	if status := h.invoke(at, clusterThermostat, 0, thermostat.SetpointRaiseLowerRequest{Mode: thermostat.SetpointRaiseLowerModeHeat, Amount: 5}); status != im.StatusSuccess {
		t.Errorf("raise: %v", status)
	}
	h.sent(general + "29315e-2 unit.kelvin")
}

// TestTheLimitsOfAZone covers a limit that would exclude the setpoint, a limit
// that is not published and a zone without a heating setpoint.
func TestTheLimitsOfAZone(t *testing.T) {
	h := startHeating(t, func(h *house) { h.zone("zone-a") })
	served := func() []uint32 {
		var out []uint32
		list, _ := h.read(h.endpoint("zone-a"), clusterThermostat, attrAttributeList).([]any)
		for _, item := range list {
			if id, _ := item.(uint64); id < 0xFFF8 {
				out = append(out, uint32(id))
			}
		}
		slices.Sort(out)
		return out
	}
	all := []uint32{attrLocalTemperature, attrAbsMinHeat, attrAbsMaxHeat, attrHeating, attrMinHeat, attrMaxHeat, attrControlSequence, attrSystemMode}
	if got := served(); !slices.Equal(got, all) {
		t.Fatalf("attributes %x, want %x", got, all)
	}
	h.change(func(h *house) {
		h.set("zone-a", "thermal.setpoint.occupied_heating", celsius(400))
		h.set("zone-a", "thermal.limit.absolute_maximum_heating_setpoint", nil)
	})
	at := h.endpoint("zone-a")
	h.expect(at, clusterThermostat, map[uint32]any{attrHeating: int64(400), attrAbsMinHeat: int64(-5000), attrAbsMaxHeat: int64(15000), attrMaxHeat: int64(3000)})
	if got, want := served(), slices.DeleteFunc(slices.Clone(all), func(id uint32) bool { return id == attrMinHeat }); !slices.Equal(got, want) {
		t.Fatalf("attributes %x, want %x", got, want)
	}
	if status := h.write(at, clusterThermostat, attrHeating, spec.Int16(-5000)); status != im.StatusSuccess {
		t.Errorf("the absolute limit does not take the place of the user limit: %v", status)
	}
	h.taken()
	report := h.change(func(h *house) { h.set("zone-a", "thermal.setpoint.occupied_heating", nil) })
	if len(report.Endpoints) != 0 || len(report.Refused) != 1 || !slices.Equal(report.Refused[0].Missing, []string{"Thermostat.FeatureMap"}) {
		t.Fatalf("a zone without a heating setpoint: %+v", report)
	}
}

// TestAUserLimitOutsideTheAbsoluteLimit covers a user limit a zone publishes
// beyond its absolute limit: the absolute limit takes its place, the other values
// follow and a write still ends in the value read back.
func TestAUserLimitOutsideTheAbsoluteLimit(t *testing.T) {
	const (
		minimum, absoluteMaximum = "thermal.limit.minimum_heating_setpoint", "thermal.limit.absolute_maximum_heating_setpoint"
		airTemperature           = "thermal.measurement.air_temperature"
	)
	h := startHeating(t, func(h *house) { h.zone("zone-a") })
	accepted := func(report node.Report) {
		t.Helper()
		if len(report.Refused) != 0 {
			t.Fatalf("refused %+v", report.Refused)
		}
	}
	unserved := func(id string, attribute uint32) {
		t.Helper()
		list, _ := h.read(h.endpoint(id), clusterThermostat, attrAttributeList).([]any)
		if len(list) == 0 || slices.Contains(list, any(uint64(attribute))) {
			t.Errorf("%s: attributes %v, want none 0x%04X", id, list, attribute)
		}
	}
	at := h.endpoint("zone-a")
	// The stored value of the limit is one a controller wrote.
	if status := h.write(at, clusterThermostat, attrMaxHeat, spec.Int16(2885)); status != im.StatusSuccess {
		t.Fatalf("user limit: %v", status)
	}
	h.taken()
	accepted(h.refresh())

	accepted(h.change(func(h *house) {
		h.set("zone-a", absoluteMaximum, celsius(2500))
		h.set("zone-a", airTemperature, celsius(1800))
	}))
	if now := h.endpoint("zone-a"); now != at {
		t.Fatalf("the endpoint number is %d, want %d", now, at)
	}
	h.expect(at, clusterThermostat, map[uint32]any{
		attrLocalTemperature: int64(1800), attrHeating: int64(2100), attrAbsMaxHeat: int64(2500), attrMinHeat: int64(700),
	})
	unserved("zone-a", attrMaxHeat)
	accepted(h.change(func(h *house) { h.set("zone-a", airTemperature, celsius(1900)) }))
	h.expect(at, clusterThermostat, map[uint32]any{attrLocalTemperature: int64(1900)})

	h.readback = func(string, semreg.Value) semreg.Value { return *celsius(2250) }
	if status := h.write(at, clusterThermostat, attrHeating, spec.Int16(2501)); status != im.StatusConstraintError {
		t.Errorf("a setpoint above the absolute limit: %v", status)
	}
	h.sent()
	if status := h.write(at, clusterThermostat, attrHeating, spec.Int16(2237)); status != im.StatusSuccess {
		t.Fatalf("write: %v", status)
	}
	h.sent(occupied + "29552e-2 unit.kelvin")
	accepted(h.refresh())
	h.expect(at, clusterThermostat, map[uint32]any{attrHeating: int64(2250)})

	// A zone that appears with such a limit is mounted.
	accepted(h.change(func(h *house) {
		h.zone("zone-b")
		h.set("zone-b", minimum, celsius(400))
	}))
	h.expect(h.endpoint("zone-b"), clusterThermostat, map[uint32]any{attrHeating: int64(2100), attrAbsMinHeat: int64(500), attrMaxHeat: int64(3000)})
	unserved("zone-b", attrMinHeat)

	// The limit is served again once the two agree.
	accepted(h.change(func(h *house) { h.set("zone-a", absoluteMaximum, celsius(3500)) }))
	h.expect(h.endpoint("zone-a"), clusterThermostat, map[uint32]any{attrAbsMaxHeat: int64(3500), attrMaxHeat: int64(2885), attrHeating: int64(2250)})
}

// TestTheOperationsOfAHotWaterCircuit covers its modes, its boost and its setpoint.
func TestTheOperationsOfAHotWaterCircuit(t *testing.T) {
	h := startHeating(t, func(h *house) { h.circuit("dhw-a") })
	at := h.endpoint("dhw-a")
	change := func(mode uint8) waterheatermode.ChangeToModeResponse {
		t.Helper()
		result, err := fabrictest.Invoke(h.ctx, h.pair, client.CommandAt(at, clusterMode, 0), waterheatermode.ChangeToModeRequest{NewMode: mode})
		if err != nil {
			t.Fatalf("change to mode %d: %v", mode, err)
		}
		var response waterheatermode.ChangeToModeResponse
		if !result.HasFields {
			t.Fatalf("change to mode %d answers no response", mode)
		}
		if err := response.DecodeTLV(result.Fields); err != nil {
			t.Fatalf("change to mode %d: %v", mode, err)
		}
		return response
	}
	const mode = "thermal.operation.set_dhw_mode thermal.mode.dhw="
	if got := change(2); got.Status != waterheatermode.ModeChangeStatusSuccess {
		t.Errorf("the present mode: %+v", got)
	}
	h.sent()
	if got := change(3); got.Status != waterheatermode.ModeChangeStatusSuccess {
		t.Errorf("manual: %+v", got)
	}
	h.sent(mode + "on")
	h.refresh()
	h.expect(at, clusterMode, map[uint32]any{1: uint64(3)})
	if got := change(6); got.Status != waterheatermode.ModeChangeStatusUnsupportedMode {
		t.Errorf("a mode that is not offered: %+v", got)
	}
	h.sent()
	if status := h.write(at, clusterThermostat, attrSystemMode, spec.Uint8(0)); status != im.StatusSuccess {
		t.Errorf("off: %v", status)
	}
	h.sent(mode + "off")
	h.refresh()
	h.expect(at, clusterThermostat, map[uint32]any{attrSystemMode: uint64(0)})
	h.expect(at, clusterMode, map[uint32]any{1: uint64(0)})
	h.change(func(h *house) {
		h.set("dhw-a", "thermal.mode.dhw_supported", symbolsOf("thermal.mode.dhw_supported", "off", "eco", "manual", "on"))
	})
	if status := h.write(at, clusterThermostat, attrSystemMode, spec.Uint8(4)); status != im.StatusFailure {
		t.Errorf("auto that is not offered: %v", status)
	}
	h.sent()
	if got := change(3); got.Status != waterheatermode.ModeChangeStatusSuccess {
		t.Errorf("manual: %+v", got)
	}
	h.sent(mode + "manual")
	h.refresh()

	boost := func(info waterheatermanagement.WaterHeaterBoostInfoStruct) im.StatusCode {
		return h.invoke(at, clusterManagement, 0, waterheatermanagement.BoostRequest{BoostInfo: info})
	}
	const boosted = "thermal.operation.set_dhw_boost thermal.dhw.boost_duration=36e2 unit.second"
	if status := boost(waterheatermanagement.WaterHeaterBoostInfoStruct{Duration: 3600}); status != im.StatusSuccess {
		t.Errorf("boost: %v", status)
	}
	h.sent(boosted + " thermal.dhw.boost_state=active")
	h.refresh()
	h.expect(at, clusterManagement, map[uint32]any{5: uint64(1)})
	if status := h.invoke(at, clusterManagement, 1, waterheatermanagement.CancelBoostRequest{}); status != im.StatusSuccess {
		t.Errorf("cancel: %v", status)
	}
	h.sent("thermal.operation.set_dhw_boost thermal.dhw.boost_state=inactive")
	h.refresh()
	h.expect(at, clusterManagement, map[uint32]any{5: uint64(0)})
	if status := boost(waterheatermanagement.WaterHeaterBoostInfoStruct{
		Duration: 3600, OneShot: ptrOf(true), EmergencyBoost: ptrOf(false), TemporarySetpoint: ptrOf(int16(6000)),
	}); status != im.StatusSuccess {
		t.Errorf("boost with all parameters: %v", status)
	}
	h.sent(boosted + " thermal.dhw.boost_emergency=false thermal.dhw.boost_one_shot=true thermal.dhw.boost_state=active thermal.dhw.boost_temporary_setpoint=33315e-2 unit.kelvin")
	h.refresh()
	for name, info := range map[string]waterheatermanagement.WaterHeaterBoostInfoStruct{
		"target percentage":                {Duration: 60, TargetPercentage: ptrOf(uint8(80))},
		"target percentage and reheat":     {Duration: 60, TargetPercentage: ptrOf(uint8(80)), TargetReheat: ptrOf(uint8(40))},
		"a setpoint outside of the limits": {Duration: 60, TemporarySetpoint: ptrOf(int16(6501))},
	} {
		if status := boost(info); status == im.StatusSuccess {
			t.Errorf("a boost with %s is accepted", name)
		}
	}
	h.sent()

	if status := h.write(at, clusterThermostat, attrHeating, spec.Int16(6501)); status != im.StatusConstraintError {
		t.Errorf("a setpoint above the limit: %v", status)
	}
	h.sent()
	if status := h.write(at, clusterThermostat, attrHeating, spec.Int16(4500)); status != im.StatusSuccess {
		t.Errorf("setpoint: %v", status)
	}
	h.sent("thermal.operation.set_dhw_temperature thermal.setpoint.dhw_temperature_setpoint=31815e-2 unit.kelvin")
	h.refresh()
	// The setpoint selects the other record.
	h.expect(at, clusterThermostat, map[uint32]any{attrHeating: int64(4500), attrAbsMinHeat: int64(3500), attrAbsMaxHeat: int64(6000)})
	h.change(func(h *house) {
		h.set("dhw-a", "thermal.dhw.setpoint_temperature_value", celsius(4500), "thermal.dimension.dhw_setpoint", 1)
	})
	h.expect(at, clusterThermostat, map[uint32]any{attrAbsMinHeat: int64(-5000), attrAbsMaxHeat: int64(15000)})
}

// TestAFollowUpBeforeTheNextRefreshIsDispatched sends a second request while the
// endpoint still serves the values from before the first one. The cut, not the
// served value, says whether a request asks for the present value.
func TestAFollowUpBeforeTheNextRefreshIsDispatched(t *testing.T) {
	h := startHeating(t, func(h *house) { h.zone("zone-a"); h.circuit("dhw-a"); h.pump("pump-a") })
	zone, circuit, pump := h.endpoint("zone-a"), h.endpoint("dhw-a"), h.endpoint("pump-a")
	const (
		dhwMode   = "thermal.operation.set_dhw_mode thermal.mode.dhw="
		maximum   = "thermal.operation.set_maximum_heating_setpoint thermal.limit.maximum_heating_setpoint="
		operation = "thermal.operation.set_pump_operation_mode thermal.mode.pump_operation="
		pumpMode  = "thermal.mode.pump_operation"
	)
	change := func(mode uint8) func() im.StatusCode {
		return func() im.StatusCode {
			result, err := fabrictest.Invoke(h.ctx, h.pair, client.CommandAt(circuit, clusterMode, 0), waterheatermode.ChangeToModeRequest{NewMode: mode})
			var response waterheatermode.ChangeToModeResponse
			if err == nil {
				err = response.DecodeTLV(result.Fields)
			}
			if err != nil || response.Status != waterheatermode.ModeChangeStatusSuccess {
				t.Errorf("change to mode %d: %+v %v", mode, response, err)
			}
			return im.StatusSuccess
		}
	}
	write := func(at uint16, cluster, attribute uint32, value spec.Encodable) func() im.StatusCode {
		return func() im.StatusCode { return h.write(at, cluster, attribute, value) }
	}
	raise := func() im.StatusCode {
		return h.invoke(zone, clusterThermostat, 0, thermostat.SetpointRaiseLowerRequest{Mode: thermostat.SetpointRaiseLowerModeHeat, Amount: 5})
	}
	for _, step := range []struct {
		name          string
		first, second func() im.StatusCode
		sent          []string
		at            uint16
		cluster       uint32
		reads         map[uint32]any
	}{
		{"a mode and back", change(3), change(2), []string{dhwMode + "on", dhwMode + "eco"}, circuit, clusterMode, map[uint32]any{1: uint64(2)}},
		{"off by the mode, on by the system mode", change(0), write(circuit, clusterThermostat, attrSystemMode, spec.Uint8(4)),
			[]string{dhwMode + "off", dhwMode + "auto"}, circuit, clusterThermostat, map[uint32]any{attrSystemMode: uint64(4)}},
		{"off by the system mode, on by the mode", write(circuit, clusterThermostat, attrSystemMode, spec.Uint8(0)), change(1),
			[]string{dhwMode + "off", dhwMode + "auto"}, circuit, clusterMode, map[uint32]any{1: uint64(1)}},
		{"the same mode twice", change(3), change(3), []string{dhwMode + "on"}, circuit, clusterMode, map[uint32]any{1: uint64(3)}},
		{"a raised setpoint and back", raise, write(zone, clusterThermostat, attrHeating, spec.Int16(2100)),
			[]string{occupied + "29465e-2 unit.kelvin", occupied + "29415e-2 unit.kelvin"}, zone, clusterThermostat, map[uint32]any{attrHeating: int64(2100)}},
		{"a setpoint the server moved with a limit", write(zone, clusterThermostat, attrMaxHeat, spec.Int16(2000)), write(zone, clusterThermostat, attrHeating, spec.Int16(2000)),
			[]string{maximum + "29315e-2 unit.kelvin", occupied + "29315e-2 unit.kelvin"}, zone, clusterThermostat, map[uint32]any{attrHeating: int64(2000), attrMaxHeat: int64(2000)}},
		{"the present setpoint", write(zone, clusterThermostat, attrHeating, spec.Int16(2000)), write(zone, clusterThermostat, attrMaxHeat, spec.Int16(2000)),
			[]string{}, zone, clusterThermostat, map[uint32]any{attrHeating: int64(2000)}},
	} {
		if first, second := step.first(), step.second(); first != im.StatusSuccess || second != im.StatusSuccess {
			t.Errorf("%s: %v, %v", step.name, first, second)
		}
		if got := h.taken(); !slices.Equal(got, step.sent) {
			t.Errorf("%s: operations %q, want %q", step.name, got, step.sent)
		}
		h.refresh()
		h.expect(step.at, step.cluster, step.reads)
	}

	// The device answers minimum with maximum, so minimum is not the present mode.
	h.readback = func(element string, wished semreg.Value) semreg.Value {
		if element == pumpMode {
			return *symbolOf(pumpMode, "maximum")
		}
		return wished
	}
	for range 2 {
		if status := h.write(pump, clusterPump, 0x20, spec.Uint8(1)); status != im.StatusSuccess {
			t.Errorf("pump mode: %v", status)
		}
	}
	h.sent(operation+"minimum", operation+"minimum")
	h.refresh()
	h.expect(pump, clusterPump, map[uint32]any{0x20: uint64(2)})
	if status := h.write(pump, clusterPump, 0x20, spec.Uint8(2)); status != im.StatusSuccess {
		t.Errorf("the present pump mode: %v", status)
	}
	h.sent()

	// A follow-up the device does not confirm is not a success.
	h.change(func(h *house) { h.set("zone-a", "thermal.limit.maximum_heating_setpoint", celsius(3000)) })
	if status := raise(); status != im.StatusSuccess {
		t.Fatalf("raise: %v", status)
	}
	h.status = command.StatusFailed
	if status := h.write(zone, clusterThermostat, attrHeating, spec.Int16(2000)); status != im.StatusFailure {
		t.Errorf("an unconfirmed follow-up: %v", status)
	}
	h.sent(occupied+"29365e-2 unit.kelvin", occupied+"29315e-2 unit.kelvin")
	h.refresh()
	h.expect(zone, clusterThermostat, map[uint32]any{attrHeating: int64(2050)})
}

// TestAWriteBetweenAPublicationAndItsRefresh writes while the server of the
// endpoint still holds limits older than the cut. The cut alone decides: a value it
// admits is dispatched and succeeds, and a value it excludes dispatches nothing.
func TestAWriteBetweenAPublicationAndItsRefresh(t *testing.T) {
	const (
		minimum, maximum                 = "thermal.limit.minimum_heating_setpoint", "thermal.limit.maximum_heating_setpoint"
		absoluteMinimum, absoluteMaximum = "thermal.limit.absolute_minimum_heating_setpoint", "thermal.limit.absolute_maximum_heating_setpoint"
		setMinimum                       = "thermal.operation.set_minimum_heating_setpoint " + minimum + "="
		setMaximum                       = "thermal.operation.set_maximum_heating_setpoint " + maximum + "="
	)
	for _, step := range []struct {
		name, element string
		published     int
		attribute     uint32
		value         int16
		status        im.StatusCode
		sent          []string
		reads         int64
	}{
		{"a setpoint above the old maximum", maximum, 3200, attrHeating, 3100, im.StatusSuccess, []string{occupied + "30415e-2 unit.kelvin"}, 3100},
		{"a setpoint below the old minimum", minimum, 600, attrHeating, 650, im.StatusSuccess, []string{occupied + "27965e-2 unit.kelvin"}, 650},
		{"a maximum above the old absolute one", absoluteMaximum, 4000, attrMaxHeat, 3600, im.StatusSuccess, []string{setMaximum + "30915e-2 unit.kelvin"}, 3600},
		{"a minimum below the old absolute one", absoluteMinimum, 300, attrMinHeat, 400, im.StatusSuccess, []string{setMinimum + "27715e-2 unit.kelvin"}, 400},
		{"a setpoint above the new maximum", maximum, 2500, attrHeating, 2700, im.StatusConstraintError, nil, 2100},
		{"a setpoint below the new minimum", minimum, 1500, attrHeating, 1400, im.StatusConstraintError, nil, 2100},
		{"a maximum above the new absolute one", absoluteMaximum, 3300, attrMaxHeat, 3400, im.StatusConstraintError, nil, 3000},
	} {
		t.Run(step.name, func(t *testing.T) {
			h := startHeating(t, func(h *house) { h.zone("zone-a") })
			at := h.endpoint("zone-a")
			h.set("zone-a", step.element, celsius(step.published))
			h.publish()
			if status := h.write(at, clusterThermostat, step.attribute, spec.Int16(step.value)); status != step.status {
				t.Errorf("status %v, want %v", status, step.status)
			}
			h.sent(step.sent...)
			h.refresh()
			h.expect(at, clusterThermostat, map[uint32]any{step.attribute: step.reads})
		})
	}

	// The device takes another maximum than the one written, which the server holds
	// until the refresh.
	t.Run("a setpoint above the maximum written", func(t *testing.T) {
		h := startHeating(t, func(h *house) { h.zone("zone-a") })
		at := h.endpoint("zone-a")
		h.readback = func(element string, wished semreg.Value) semreg.Value {
			if element == maximum {
				return *celsius(2500)
			}
			return wished
		}
		for _, write := range []struct {
			attribute uint32
			value     int16
		}{{attrMaxHeat, 2000}, {attrHeating, 2200}} {
			if status := h.write(at, clusterThermostat, write.attribute, spec.Int16(write.value)); status != im.StatusSuccess {
				t.Errorf("0x%04X: %v", write.attribute, status)
			}
		}
		h.sent(setMaximum+"29315e-2 unit.kelvin", occupied+"29515e-2 unit.kelvin")
		h.refresh()
		h.expect(at, clusterThermostat, map[uint32]any{attrHeating: int64(2200), attrMaxHeat: int64(2500)})
	})
}

// TestTheOperationsOfAPump covers its switch, its operation mode and the
// features that follow what it publishes.
func TestTheOperationsOfAPump(t *testing.T) {
	h := startHeating(t, func(h *house) { h.pump("pump-a") })
	at := h.endpoint("pump-a")
	const running = "thermal.operation.set_pump_running thermal.status.pump_running="
	for _, step := range []struct {
		command uint32
		want    string
		on      bool
	}{{0, "off", false}, {2, "on", true}, {2, "off", false}, {1, "on", true}} {
		if status := h.invoke(at, clusterOnOff, step.command, nil); status != im.StatusSuccess {
			t.Errorf("command %d: %v", step.command, status)
		}
		h.sent(running + step.want)
		h.refresh()
		h.expect(at, clusterOnOff, map[uint32]any{0: step.on})
	}
	const operation = "thermal.operation.set_pump_operation_mode thermal.mode.pump_operation="
	if status := h.write(at, clusterPump, 0x20, spec.Uint8(3)); status == im.StatusSuccess {
		t.Error("local operation without the feature is accepted")
	}
	h.sent()
	for mode, name := range []string{1: "minimum", 2: "maximum", 0: "normal"} {
		if mode == 0 {
			continue
		}
		if status := h.write(at, clusterPump, 0x20, spec.Uint8(uint8(mode))); status != im.StatusSuccess {
			t.Errorf("%s: %v", name, status)
		}
		h.sent(operation + name)
		h.refresh()
		h.expect(at, clusterPump, map[uint32]any{0x20: uint64(mode)})
	}
	report := h.change(func(h *house) {
		h.set("pump-a", "thermal.mode.pump_operation", symbolOf("thermal.mode.pump_operation", "local"))
	})
	if len(report.Refused) != 0 || len(report.Values) != 0 {
		t.Fatalf("local operation: %+v", report)
	}
	h.expect(at, clusterPump, map[uint32]any{0x20: uint64(3), attrFeatureMap: uint64(2 | 8 | 64)})
	if status := h.write(at, clusterPump, 0x20, spec.Uint8(0)); status != im.StatusSuccess {
		t.Errorf("normal: %v", status)
	}
	h.sent(operation + "normal")

	report = h.change(func(h *house) {
		h.set("pump-a", "thermal.nameplate.pump_minimum_constant_speed", nil)
		h.set("pump-a", "thermal.mode.pump_effective_control", symbolOf("thermal.mode.pump_effective_control", "automatic"))
	})
	if len(report.Endpoints) != 0 || len(report.Refused) != 1 || !slices.Equal(report.Refused[0].Missing, []string{"Pump Configuration and Control.FeatureMap"}) {
		t.Fatalf("a pump without one of the five modes: %+v", report)
	}
}

// TestTheOperationsOfAHeatPump covers the power adjustment and its refusals.
func TestTheOperationsOfAHeatPump(t *testing.T) {
	h := startHeating(t, func(h *house) { h.generator("generator-a") })
	at := h.part("generator-a", heatpump.RoleDeviceEnergyMgmt)
	adjust := func(power int64, duration uint32, cause deviceenergymanagement.AdjustmentCauseEnum) im.StatusCode {
		return h.invoke(at, clusterEnergy, 0, deviceenergymanagement.PowerAdjustRequestRequest{Power: power, Duration: duration, Cause: cause})
	}
	cancel := func() im.StatusCode {
		return h.invoke(at, clusterEnergy, 1, deviceenergymanagement.CancelPowerAdjustRequestRequest{})
	}
	expect := func(what string, got, want im.StatusCode) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	expect("cancel without an adjustment", cancel(), im.StatusInvalidInState)
	expect("a power no entry admits", adjust(999999, 60, 0), im.StatusConstraintError)
	expect("a duration the entry does not admit", adjust(1000000, 601, 0), im.StatusConstraintError)
	h.sent()
	const request = "energy.operation.adjust_power energy.esa.request_cause="
	expect("adjustment", adjust(1500500, 120, 1), im.StatusSuccess)
	h.sent(request + "grid_optimization energy.esa.requested_duration=12e1 unit.second energy.esa.requested_power=15005e-1 unit.watt")
	state := func(token string) func(*house) {
		return func(h *house) { h.set("generator-a", "energy.esa.state", symbolOf("energy.esa.state", token)) }
	}
	h.change(state("power_adjust_active"))
	h.expect(at, clusterEnergy, map[uint32]any{2: uint64(3)})
	expect("cancel", cancel(), im.StatusSuccess)
	h.sent("energy.operation.adjust_power energy.esa.requested_duration=0e0 unit.second energy.esa.requested_power=15005e-1 unit.watt")

	for _, tc := range []struct {
		optOut       string
		local, grid  im.StatusCode
		operationsOf []string
	}{
		{"local_opt_out", im.StatusConstraintError, im.StatusSuccess, []string{"grid_optimization"}},
		{"grid_opt_out", im.StatusSuccess, im.StatusConstraintError, []string{"local_optimization"}},
		{"opt_out", im.StatusConstraintError, im.StatusConstraintError, nil},
	} {
		h.change(func(h *house) {
			h.set("generator-a", "energy.esa.opt_out", symbolOf("energy.esa.opt_out", tc.optOut))
			state("online")(h)
		})
		expect(tc.optOut+", local cause", adjust(1000000, 60, 0), tc.local)
		expect(tc.optOut+", grid cause", adjust(1000000, 60, 1), tc.grid)
		var want []string
		for _, cause := range tc.operationsOf {
			want = append(want, request+cause+" energy.esa.requested_duration=6e1 unit.second energy.esa.requested_power=1e3 unit.watt")
		}
		h.sent(want...)
	}
	h.change(func(h *house) {
		h.set("generator-a", "energy.esa.opt_out", symbolOf("energy.esa.opt_out", "no_opt_out"))
		state("offline")(h)
	})
	expect("an appliance that is offline", adjust(1000000, 60, 0), im.StatusFailure)
	expect("constraints before the state", adjust(1, 60, 0), im.StatusConstraintError)
	h.change(func(h *house) {
		state("online")(h)
		h.set("generator-a", "energy.esa.adjustment_cause", nil)
	})
	h.expect(at, clusterEnergy, map[uint32]any{5: nil})
	expect("no power adjustment", adjust(1000000, 60, 0), im.StatusConstraintError)
	h.sent()
}

// TestEndpointsOfOneDeviceTypeAreNumbered covers the tag that tells them apart.
func TestEndpointsOfOneDeviceTypeAreNumbered(t *testing.T) {
	h := startHeating(t, func(h *house) {
		h.zone("zone-b")
		h.circuit("dhw-a")
	})
	tags := func(id string) []descriptor.Semtag {
		return nodetest.Descriptor(h.ctx, t, h.site, h.pair, h.endpoint(id)).TagList
	}
	if len(tags("zone-b")) != 0 || len(tags("dhw-a")) != 0 {
		t.Fatalf("single endpoints carry tags: %v %v", tags("zone-b"), tags("dhw-a"))
	}
	h.change(func(h *house) { h.zone("zone-a") })
	for id, number := range map[string]uint8{"zone-a": 1, "zone-b": 2} {
		if got, want := h.read(h.endpoint(id), clusterDescriptor, attrTagList), tagList(7, number); !reflect.DeepEqual(got, want) {
			t.Errorf("%s carries %#v, want %#v", id, got, want)
		}
	}
	if len(tags("dhw-a")) != 0 {
		t.Errorf("another device type carries a tag: %v", tags("dhw-a"))
	}
}

// TestEveryLensIsReadFromTheCutOfTheCommand checks that the observed values of a
// command come from the cut it is checked against.
func TestEveryLensIsReadFromTheCutOfTheCommand(t *testing.T) {
	h := startHeating(t, func(h *house) { h.zone("zone-a") })
	h.house.requested = nil
	// The device moves its setpoint; the bridge has not refreshed yet.
	h.house.set("zone-a", "thermal.setpoint.occupied_heating", celsius(2400))
	h.house.publish()
	if status := h.invoke(h.endpoint("zone-a"), clusterThermostat, 0, thermostat.SetpointRaiseLowerRequest{Mode: thermostat.SetpointRaiseLowerModeHeat, Amount: 10}); status != im.StatusSuccess {
		t.Fatalf("raise: %v", status)
	}
	h.sent(occupied + "29815e-2 unit.kelvin")
	var lenses []string
	for _, request := range h.house.requested {
		lenses = append(lenses, string(request.Lens))
	}
	if want := []string{hierarchyLens, thermalLens, provenanceLens}; !slices.Equal(lenses, want) {
		t.Fatalf("lenses %v, want %v", lenses, want)
	}
}

const (
	attrAbsMinCool uint32 = 0x0005
	attrAbsMaxCool uint32 = 0x0006
	attrCooling    uint32 = 0x0011
	attrMinCool    uint32 = 0x0017
	attrMaxCool    uint32 = 0x0018
	attrDeadBand   uint32 = 0x0019

	heatingSetpoint = "thermal.setpoint.occupied_heating"
	coolingSetpoint = "thermal.setpoint.occupied_cooling"
	heatingMode     = "thermal.mode.zone"
	coolingMode     = "thermal.mode.zone_cooling"
	deadBandLimit   = "thermal.limit.minimum_setpoint_deadband"

	cooled       = "thermal.operation.set_occupied_cooling thermal.setpoint.occupied_cooling="
	heatingModes = "thermal.operation.set_zone_mode thermal.mode.zone="
	coolingModes = "thermal.operation.set_zone_cooling_mode thermal.mode.zone_cooling="
)

// kelvinOf is the text of a temperature argument of hundredths of a degree.
func kelvinOf(hundredths int) string {
	return valueText(*celsius(hundredths))
}

func heated(hundredths int) string  { return occupied + kelvinOf(hundredths) }
func chilled(hundredths int) string { return cooled + kelvinOf(hundredths) }
func difference(tenths int) *semreg.Value {
	return quantityOf(fmt.Sprint(tenths), -1, "unit.kelvin")
}

// cooling states the cooling side of a zone.
func (h *house) cooling(id string) {
	h.set(id, coolingSetpoint, celsius(2500))
	h.set(id, coolingMode, symbolOf(coolingMode, "auto"))
	h.set(id, "thermal.limit.absolute_minimum_cooling_setpoint", celsius(1500))
	h.set(id, "thermal.limit.absolute_maximum_cooling_setpoint", celsius(3600))
	h.set(id, "thermal.limit.minimum_cooling_setpoint", celsius(1700))
	h.set(id, "thermal.limit.maximum_cooling_setpoint", celsius(3200))
}

// cooledZone is a zone that only cools.
func (h *house) cooledZone(id string) {
	h.add(id, zoneKind)
	h.set(id, "thermal.measurement.air_temperature", celsius(2600))
	h.cooling(id)
}

// combinedZone heats and cools, with a dead band of 2 K.
func (h *house) combinedZone(id string) {
	h.zone(id)
	h.cooling(id)
	h.set(id, deadBandLimit, difference(20))
}

// stale keeps a fact published without a usable value.
func (h *house) stale(id, element string) {
	for i := range h.facts {
		if string(h.facts[i].fact.Subject) == id && string(h.facts[i].fact.Key.FactID) == element {
			h.facts[i].fact.Candidates[0].Quality.Freshness = semreg.FreshnessStale
			h.facts[i].fact.Evaluation[0].Freshness = semreg.FreshnessStale
		}
	}
}

// attributes returns the attribute IDs of a thermostat, the global ones apart.
func (h *heating) attributes(id string) []uint32 {
	h.t.Helper()
	var out []uint32
	list, _ := h.read(h.endpoint(id), clusterThermostat, attrAttributeList).([]any)
	for _, item := range list {
		if attribute, _ := item.(uint64); attribute < 0xFFF8 {
			out = append(out, uint32(attribute))
		}
	}
	slices.Sort(out)
	return out
}

var (
	heatingAttributes  = []uint32{attrAbsMinHeat, attrAbsMaxHeat, attrHeating, attrMinHeat, attrMaxHeat}
	coolingAttributes  = []uint32{attrAbsMinCool, attrAbsMaxCool, attrCooling, attrMinCool, attrMaxCool}
	commonAttributes   = []uint32{attrLocalTemperature, attrControlSequence, attrSystemMode}
	combinedAttributes = slices.Concat(commonAttributes, heatingAttributes, coolingAttributes, []uint32{attrDeadBand})
)

func ascending(ids ...[]uint32) []uint32 {
	out := slices.Concat(ids...)
	slices.Sort(out)
	return out
}

// combined are the values of a combinedZone.
func combined() map[uint32]any {
	return map[uint32]any{
		attrFeatureMap: uint64(35), attrControlSequence: uint64(4), attrSystemMode: uint64(1), attrLocalTemperature: int64(2100),
		attrHeating: int64(2100), attrCooling: int64(2500), attrDeadBand: int64(20),
		attrAbsMinHeat: int64(500), attrAbsMaxHeat: int64(3500), attrMinHeat: int64(700), attrMaxHeat: int64(3000),
		attrAbsMinCool: int64(1500), attrAbsMaxCool: int64(3600), attrMinCool: int64(1700), attrMaxCool: int64(3200),
	}
}

// TestAZoneHasTheSidesItPublishes reads a zone that heats, one that cools and one
// that does both.
func TestAZoneHasTheSidesItPublishes(t *testing.T) {
	h := startHeating(t, func(h *house) {
		h.zone("zone-heat")
		h.cooledZone("zone-cool")
		h.combinedZone("zone-both")
	})
	for _, id := range []string{"zone-heat", "zone-cool", "zone-both"} {
		if got := deviceTypes(h, h.endpoint(id)); got[0] != 0x0301 {
			t.Errorf("%s has device type 0x%04X", id, got[0])
		}
	}
	h.expect(h.endpoint("zone-heat"), clusterThermostat, map[uint32]any{
		attrFeatureMap: uint64(1), attrControlSequence: uint64(2), attrSystemMode: uint64(4), attrHeating: int64(2100),
	})
	h.expect(h.endpoint("zone-cool"), clusterThermostat, map[uint32]any{
		attrFeatureMap: uint64(2), attrControlSequence: uint64(0), attrSystemMode: uint64(3), attrLocalTemperature: int64(2600),
		attrCooling: int64(2500), attrAbsMinCool: int64(1500), attrAbsMaxCool: int64(3600), attrMinCool: int64(1700), attrMaxCool: int64(3200),
	})
	h.expect(h.endpoint("zone-both"), clusterThermostat, combined())
	for id, want := range map[string][]uint32{
		"zone-heat": ascending(commonAttributes, heatingAttributes),
		"zone-cool": ascending(commonAttributes, coolingAttributes),
		"zone-both": ascending(combinedAttributes),
	} {
		if got := h.attributes(id); !slices.Equal(got, want) {
			t.Errorf("%s: attributes %x, want %x", id, got, want)
		}
	}
}

// TestAPairOfFactsMakesASide takes each fact of a side away from a combined zone
// and from a zone with that side alone. A setpoint and a mode make a side.
func TestAPairOfFactsMakesASide(t *testing.T) {
	h := startHeating(t, func(h *house) { h.combinedZone("zone-a"); h.cooledZone("zone-b") })
	for element, want := range map[string]struct {
		features, sequence, mode uint64
	}{
		heatingSetpoint: {2, 0, 3}, heatingMode: {2, 0, 3}, coolingSetpoint: {1, 2, 4}, coolingMode: {1, 2, 4},
	} {
		h.change(func(h *house) { h.set("zone-a", element, nil) })
		h.expect(h.endpoint("zone-a"), clusterThermostat, map[uint32]any{
			attrFeatureMap: want.features, attrControlSequence: want.sequence, attrSystemMode: want.mode,
		})
		h.change(func(h *house) { h.combinedZone("zone-a") })
		h.expect(h.endpoint("zone-a"), clusterThermostat, combined())
	}
	for _, element := range []string{coolingSetpoint, coolingMode} {
		report := h.change(func(h *house) { h.set("zone-b", element, nil) })
		if len(report.Refused) != 1 || report.Refused[0].ResourceID != "zone-b" || !slices.Equal(report.Refused[0].Missing, []string{"Thermostat.FeatureMap"}) {
			t.Fatalf("without %s: %+v", element, report)
		}
		h.change(func(h *house) { h.cooledZone("zone-b") })
		h.endpoint("zone-b")
	}
}

// TestTheSystemModeFollowsBothZoneModes reads every pair of an off and an on
// mode.
func TestTheSystemModeFollowsBothZoneModes(t *testing.T) {
	h := startHeating(t, func(h *house) { h.combinedZone("zone-a") })
	at := h.endpoint("zone-a")
	for _, state := range []struct {
		heating, cooling string
		want             uint64
	}{
		{"off", "off", 0}, {"comfort", "off", 4}, {"off", "eco", 3}, {"eco", "on", 1}, {"on", "auto", 1}, {"auto", "off", 4}, {"off", "on", 3},
	} {
		h.change(func(h *house) {
			h.set("zone-a", heatingMode, symbolOf(heatingMode, state.heating))
			h.set("zone-a", coolingMode, symbolOf(coolingMode, state.cooling))
		})
		h.expect(at, clusterThermostat, map[uint32]any{attrSystemMode: state.want})
	}
}

// TestAModeThatBecomesUnavailable keeps the last system mode and serves the other
// values, and a zone that appears without a usable mode is not mounted.
func TestAModeThatBecomesUnavailable(t *testing.T) {
	h := startHeating(t, func(h *house) { h.combinedZone("zone-a"); h.cooledZone("zone-b"); h.zone("zone-d") })
	at, only := h.endpoint("zone-a"), h.endpoint("zone-b")
	h.change(func(h *house) {
		h.stale("zone-d", heatingMode)
		h.set("zone-d", heatingSetpoint, celsius(1900))
	})
	h.expect(h.endpoint("zone-d"), clusterThermostat, map[uint32]any{attrSystemMode: uint64(4), attrHeating: int64(1900), attrFeatureMap: uint64(1)})
	for _, unavailable := range []string{heatingMode, coolingMode} {
		h.change(func(h *house) {
			h.combinedZone("zone-a")
			h.stale("zone-a", unavailable)
			h.set("zone-a", coolingSetpoint, celsius(2600))
		})
		h.expect(at, clusterThermostat, map[uint32]any{attrSystemMode: uint64(1), attrCooling: int64(2600), attrFeatureMap: uint64(35)})
		// The other side turns off; the joined mode is not taken from it alone.
		other, side := coolingMode, "zone-a"
		if unavailable == coolingMode {
			other = heatingMode
		}
		h.change(func(h *house) { h.set(side, other, symbolOf(other, "off")) })
		h.expect(at, clusterThermostat, map[uint32]any{attrSystemMode: uint64(1)})
	}
	h.change(func(h *house) {
		h.cooledZone("zone-b")
		h.stale("zone-b", coolingMode)
	})
	h.expect(only, clusterThermostat, map[uint32]any{attrSystemMode: uint64(3)})
	report := h.change(func(h *house) {
		h.cooledZone("zone-c")
		h.stale("zone-c", coolingMode)
	})
	if len(report.Refused) != 1 || report.Refused[0].ResourceID != "zone-c" || !slices.Equal(report.Refused[0].Missing, []string{"Thermostat.SystemMode"}) {
		t.Fatalf("a new zone without a usable mode: %+v", report)
	}
}

// TestAPublishedPairIsServedAsPublished keeps a heating setpoint above the
// cooling setpoint: the adjustment of the SDK's server is for a controller.
func TestAPublishedPairIsServedAsPublished(t *testing.T) {
	h := startHeating(t, func(h *house) { h.combinedZone("zone-a") })
	at := h.endpoint("zone-a")
	heating, cooling := h.subscribe(at, clusterThermostat, attrHeating), h.subscribe(at, clusterThermostat, attrCooling)
	for _, pair := range []struct{ heating, cooling, band int }{
		{2700, 2400, 0}, {2300, 2400, 0}, {2200, 2400, 20}, {2400, 2400, 0},
	} {
		h.change(func(h *house) {
			h.set("zone-a", heatingSetpoint, celsius(pair.heating))
			h.set("zone-a", coolingSetpoint, celsius(pair.cooling))
		})
		h.expect(at, clusterThermostat, map[uint32]any{
			attrHeating: int64(pair.heating), attrCooling: int64(pair.cooling), attrDeadBand: int64(pair.band),
			attrMinHeat: int64(700), attrMaxHeat: int64(3000), attrMinCool: int64(1700), attrMaxCool: int64(3200),
		})
		h.awaitLast("the heating setpoint", heating, int64(pair.heating))
		h.awaitLast("the cooling setpoint", cooling, int64(pair.cooling))
	}
	// Published limits are not held to the other side either.
	h.change(func(h *house) {
		h.set("zone-a", "thermal.limit.minimum_cooling_setpoint", celsius(600))
		h.set("zone-a", "thermal.limit.absolute_minimum_cooling_setpoint", celsius(550))
	})
	h.expect(at, clusterThermostat, map[uint32]any{attrAbsMinCool: int64(550), attrMinCool: int64(600), attrAbsMinHeat: int64(500), attrMinHeat: int64(700)})
}

// TestTheDeclaredLimitsOfACombinedZoneKeepTheDeadBand covers a zone that
// publishes no absolute limit and no dead band.
func TestTheDeclaredLimitsOfACombinedZoneKeepTheDeadBand(t *testing.T) {
	absolute := []string{
		"thermal.limit.absolute_minimum_heating_setpoint", "thermal.limit.absolute_maximum_heating_setpoint",
		"thermal.limit.absolute_minimum_cooling_setpoint", "thermal.limit.absolute_maximum_cooling_setpoint",
	}
	h := startHeating(t, func(h *house) {
		h.combinedZone("zone-a")
		for _, element := range absolute {
			h.set("zone-a", element, nil)
		}
	})
	at := h.endpoint("zone-a")
	h.expect(at, clusterThermostat, map[uint32]any{
		attrAbsMinHeat: int64(-5000), attrAbsMaxHeat: int64(14800), attrAbsMinCool: int64(-4800), attrAbsMaxCool: int64(15000), attrDeadBand: int64(20),
	})
	h.change(func(h *house) { h.set("zone-a", deadBandLimit, nil) })
	h.expect(at, clusterThermostat, map[uint32]any{
		attrAbsMinHeat: int64(-5000), attrAbsMaxHeat: int64(15000), attrAbsMinCool: int64(-5000), attrAbsMaxCool: int64(15000), attrDeadBand: int64(0),
	})
}

// TestAWriteOfASetpointKeepsTheDeadBand writes each setpoint of a combined zone.
func TestAWriteOfASetpointKeepsTheDeadBand(t *testing.T) {
	h := startHeating(t, func(h *house) { h.combinedZone("zone-a") })
	at := h.endpoint("zone-a")
	for _, step := range []struct {
		attribute        uint32
		value            int16
		sent             []string
		heating, cooling int64
	}{
		{attrHeating, 2200, []string{heated(2200)}, 2200, 2500},
		{attrHeating, 2400, []string{heated(2400), chilled(2600)}, 2400, 2600},
		{attrCooling, 2700, []string{chilled(2700)}, 2400, 2700},
		{attrCooling, 2300, []string{chilled(2300), heated(2100)}, 2100, 2300},
		// The constructor values of the SDK's server are writes like any other.
		{attrHeating, 2000, []string{heated(2000)}, 2000, 2300},
		{attrCooling, 2600, []string{chilled(2600)}, 2000, 2600},
		// The reported value requests nothing.
		{attrCooling, 2600, nil, 2000, 2600},
		{attrHeating, 2000, nil, 2000, 2600},
	} {
		if status := h.write(at, clusterThermostat, step.attribute, spec.Int16(step.value)); status != im.StatusSuccess {
			t.Fatalf("0x%04X = %d: %v", step.attribute, step.value, status)
		}
		h.sent(step.sent...)
		h.refresh()
		h.expect(at, clusterThermostat, map[uint32]any{attrHeating: step.heating, attrCooling: step.cooling, attrDeadBand: int64(20)})
	}
}

// TestTheWritesOfACoolingOnlyZone covers the cooling setpoint, its limits, the
// system mode and the raise or lower command.
func TestTheWritesOfACoolingOnlyZone(t *testing.T) {
	h := startHeating(t, func(h *house) { h.cooledZone("zone-a") })
	at := h.endpoint("zone-a")
	write := func(attribute uint32, value spec.Encodable, reads any, sent ...string) {
		t.Helper()
		if status := h.write(at, clusterThermostat, attribute, value); status != im.StatusSuccess {
			t.Errorf("0x%04X: %v", attribute, status)
		}
		h.sent(sent...)
		h.refresh()
		h.expect(at, clusterThermostat, map[uint32]any{attribute: reads})
	}
	write(attrCooling, spec.Int16(2400), int64(2400), chilled(2400))
	write(attrMinCool, spec.Int16(1800), int64(1800), "thermal.operation.set_minimum_cooling_setpoint thermal.limit.minimum_cooling_setpoint="+kelvinOf(1800))
	write(attrMaxCool, spec.Int16(3100), int64(3100), "thermal.operation.set_maximum_cooling_setpoint thermal.limit.maximum_cooling_setpoint="+kelvinOf(3100))
	write(attrSystemMode, spec.Uint8(0), uint64(0), coolingModes+"off")
	write(attrSystemMode, spec.Uint8(3), uint64(3), coolingModes+"auto")
	write(attrSystemMode, spec.Uint8(3), uint64(3))

	raise := func(mode thermostat.SetpointRaiseLowerModeEnum, amount int8, want im.StatusCode, sent ...string) {
		t.Helper()
		if status := h.invoke(at, clusterThermostat, 0, thermostat.SetpointRaiseLowerRequest{Mode: mode, Amount: amount}); status != want {
			t.Errorf("mode %d by %d: %v, want %v", mode, amount, status, want)
		}
		h.sent(sent...)
		h.refresh()
	}
	raise(thermostat.SetpointRaiseLowerModeCool, 5, im.StatusSuccess, chilled(2450))
	raise(thermostat.SetpointRaiseLowerModeBoth, -5, im.StatusSuccess, chilled(2400))
	raise(thermostat.SetpointRaiseLowerModeCool, 127, im.StatusSuccess, chilled(3100))
	raise(thermostat.SetpointRaiseLowerModeHeat, 5, im.StatusFailure)

	for name, attempt := range map[string]struct {
		attribute uint32
		value     spec.Encodable
		want      im.StatusCode
	}{
		"setpoint below the limits":  {attrCooling, spec.Int16(1799), im.StatusConstraintError},
		"setpoint above the limits":  {attrCooling, spec.Int16(3101), im.StatusConstraintError},
		"minimum below the absolute": {attrMinCool, spec.Int16(1499), im.StatusConstraintError},
		"maximum above the absolute": {attrMaxCool, spec.Int16(3601), im.StatusConstraintError},
		"minimum above the maximum":  {attrMinCool, spec.Int16(3101), im.StatusConstraintError},
		"maximum below the minimum":  {attrMaxCool, spec.Int16(1799), im.StatusConstraintError},
		"a heating mode":             {attrSystemMode, spec.Uint8(4), im.StatusFailure},
		"an automatic mode":          {attrSystemMode, spec.Uint8(1), im.StatusFailure},
	} {
		if status := h.write(at, clusterThermostat, attempt.attribute, attempt.value); status == im.StatusSuccess ||
			(attempt.attribute != attrSystemMode && status != attempt.want) {
			t.Errorf("%s: status %v, want %v", name, status, attempt.want)
		}
		h.sent()
	}

	h.house.status = command.StatusFailed
	if status := h.write(at, clusterThermostat, attrCooling, spec.Int16(2200)); status != im.StatusFailure {
		t.Errorf("a refused setpoint: %v", status)
	}
	h.sent(chilled(2200))
	if status := h.write(at, clusterThermostat, attrSystemMode, spec.Uint8(0)); status != im.StatusFailure {
		t.Errorf("a refused mode: %v", status)
	}
	h.sent(coolingModes + "off")
	h.refresh()
	h.expect(at, clusterThermostat, map[uint32]any{attrCooling: int64(3100), attrSystemMode: uint64(3)})
}

// TestTheSystemModeOfACombinedZoneRequestsTheSidesItChanges writes every mode
// from every other one.
func TestTheSystemModeOfACombinedZoneRequestsTheSidesItChanges(t *testing.T) {
	h := startHeating(t, func(h *house) { h.combinedZone("zone-a") })
	at := h.endpoint("zone-a")
	for _, step := range []struct {
		mode uint8
		sent []string
	}{
		{4, []string{coolingModes + "off"}},
		{3, []string{heatingModes + "off", coolingModes + "auto"}},
		{1, []string{heatingModes + "auto"}},
		{0, []string{heatingModes + "off", coolingModes + "off"}},
		{3, []string{coolingModes + "auto"}},
		{4, []string{heatingModes + "auto", coolingModes + "off"}},
		{0, []string{heatingModes + "off"}},
		{1, []string{heatingModes + "auto", coolingModes + "auto"}},
		{1, nil},
		{3, []string{heatingModes + "off"}},
	} {
		if status := h.write(at, clusterThermostat, attrSystemMode, spec.Uint8(step.mode)); status != im.StatusSuccess {
			t.Fatalf("mode %d: %v", step.mode, status)
		}
		h.sent(step.sent...)
		h.refresh()
		h.expect(at, clusterThermostat, map[uint32]any{attrSystemMode: uint64(step.mode)})
	}
	if status := h.write(at, clusterThermostat, attrSystemMode, spec.Uint8(5)); status != im.StatusFailure {
		t.Errorf("a mode without an operation: %v", status)
	}
	h.sent()

	// One side is refused and the other stands.
	h.refuses = "thermal.operation.set_zone_cooling_mode"
	if status := h.write(at, clusterThermostat, attrSystemMode, spec.Uint8(4)); status != im.StatusFailure {
		t.Errorf("a half refused mode: %v", status)
	}
	h.sent(heatingModes+"auto", coolingModes+"off")
	h.refresh()
	h.expect(at, clusterThermostat, map[uint32]any{attrSystemMode: uint64(1)})
}

// TestARefusedSideOfACombinedWrite covers a companion outside the limits of its
// side and a companion the device refuses.
func TestARefusedSideOfACombinedWrite(t *testing.T) {
	h := startHeating(t, func(h *house) {
		h.combinedZone("zone-a")
		h.set("zone-a", "thermal.limit.minimum_heating_setpoint", celsius(1600))
		h.set("zone-a", "thermal.limit.maximum_cooling_setpoint", celsius(2900))
	})
	at := h.endpoint("zone-a")
	for name, attempt := range map[string]struct {
		attribute uint32
		value     int16
	}{
		"heating would fall below its limits": {attrCooling, 1700},
		"cooling would rise above its limits": {attrHeating, 2800},
		"heating outside its own limits":      {attrHeating, 1599},
		"cooling outside its own limits":      {attrCooling, 2901},
	} {
		if status := h.write(at, clusterThermostat, attempt.attribute, spec.Int16(attempt.value)); status != im.StatusConstraintError {
			t.Errorf("%s: %v", name, status)
		}
		h.sent()
	}

	h.refuses = "thermal.operation.set_occupied_cooling"
	if status := h.write(at, clusterThermostat, attrHeating, spec.Int16(2400)); status != im.StatusFailure {
		t.Errorf("a refused companion: %v", status)
	}
	h.sent(heated(2400), chilled(2600))
	h.refresh()
	// Both follow what is read back; the pair no longer keeps the dead band.
	h.expect(at, clusterThermostat, map[uint32]any{attrHeating: int64(2400), attrCooling: int64(2500), attrDeadBand: int64(0)})

	// The written side is refused and the companion stands.
	h.change(func(h *house) { h.set("zone-a", heatingSetpoint, celsius(2100)) })
	h.refuses = "thermal.operation.set_occupied_heating"
	if status := h.write(at, clusterThermostat, attrCooling, spec.Int16(2200)); status != im.StatusFailure {
		t.Errorf("a refused heating companion: %v", status)
	}
	h.sent(chilled(2200), heated(2000))
	h.refresh()
	h.expect(at, clusterThermostat, map[uint32]any{attrHeating: int64(2100), attrCooling: int64(2200)})

	h.refuses = ""
	if status := h.write(at, clusterThermostat, attrDeadBand, spec.Int8(30)); status != im.StatusSuccess {
		t.Errorf("dead band: %v", status)
	}
	h.sent()
}

// TestTheRaiseOrLowerCommandOfACombinedZone moves one and both setpoints.
func TestTheRaiseOrLowerCommandOfACombinedZone(t *testing.T) {
	h := startHeating(t, func(h *house) { h.combinedZone("zone-a") })
	at := h.endpoint("zone-a")
	for _, step := range []struct {
		mode             thermostat.SetpointRaiseLowerModeEnum
		amount           int8
		sent             []string
		heating, cooling int64
	}{
		{thermostat.SetpointRaiseLowerModeHeat, 5, []string{heated(2150)}, 2150, 2500},
		{thermostat.SetpointRaiseLowerModeCool, 5, []string{chilled(2550)}, 2150, 2550},
		{thermostat.SetpointRaiseLowerModeBoth, -5, []string{heated(2100), chilled(2500)}, 2100, 2500},
		{thermostat.SetpointRaiseLowerModeHeat, 30, []string{heated(2400), chilled(2600)}, 2400, 2600},
		{thermostat.SetpointRaiseLowerModeCool, -30, []string{chilled(2300), heated(2100)}, 2100, 2300},
		// Heating stops where cooling can still keep the dead band.
		{thermostat.SetpointRaiseLowerModeHeat, 127, []string{heated(3000), chilled(3200)}, 3000, 3200},
		// Cooling stops at its own limit, which heating can keep.
		{thermostat.SetpointRaiseLowerModeCool, -127, []string{chilled(1930), heated(1730)}, 1730, 1930},
		{thermostat.SetpointRaiseLowerModeCool, -127, []string{chilled(1700), heated(1500)}, 1500, 1700},
		{thermostat.SetpointRaiseLowerModeCool, -127, []string{chilled(1700)}, 1500, 1700},
	} {
		if status := h.invoke(at, clusterThermostat, 0, thermostat.SetpointRaiseLowerRequest{Mode: step.mode, Amount: step.amount}); status != im.StatusSuccess {
			t.Fatalf("mode %d by %d: %v", step.mode, step.amount, status)
		}
		h.sent(step.sent...)
		h.refresh()
		h.expect(at, clusterThermostat, map[uint32]any{attrHeating: step.heating, attrCooling: step.cooling})
	}
}

const (
	clusterTemperature uint32 = 0x0402
	flowTemperature           = "thermal.measurement.heat_generator_flow_temperature"
)

// flow states the measured flow temperature of a generator, in hundredths of a
// degree Celsius.
func (h *house) flow(id string, hundredths int) {
	h.add(id, generatorKind)
	h.set(id, flowTemperature, celsius(hundredths))
}

// editFlow changes the published fact of the flow temperature.
func (h *house) editFlow(id string, edit func(*graph.LensFact)) {
	for i := range h.facts {
		if string(h.facts[i].fact.Subject) == id && h.facts[i].fact.Key.FactID == flowTemperature {
			edit(&h.facts[i].fact)
		}
	}
}

// withdrawFlow leaves the one candidate without a value and withdrawn.
func (h *house) withdrawFlow(id string) {
	h.editFlow(id, func(f *graph.LensFact) {
		f.Candidates[0].Value, f.Candidates[0].Quality.Availability = nil, semreg.AvailabilityWithdrawn
		f.Evaluation[0].EffectiveAvailability = semreg.AvailabilityWithdrawn
	})
}

// remove takes a resource and its facts away.
func (h *house) remove(id string) {
	delete(h.kinds, id)
	h.order = slices.DeleteFunc(h.order, func(listed string) bool { return listed == id })
	h.facts = slices.DeleteFunc(h.facts, func(f houseFact) bool { return string(f.fact.Subject) == id })
}

// listOf returns a list of numbers of a Descriptor in ascending order. It reads the
// one attribute: the SDK's client leaves out a cluster it has read before.
func (h *heating) listOf(endpoint uint16, attribute uint32) []uint16 {
	h.t.Helper()
	out := []uint16{}
	list, _ := h.read(endpoint, clusterDescriptor, attribute).([]any)
	for _, item := range list {
		number, _ := item.(uint64)
		out = append(out, uint16(number))
	}
	slices.Sort(out)
	return out
}

// parts returns the endpoints of a PartsList in ascending order.
func (h *heating) parts(endpoint uint16) []uint16 {
	h.t.Helper()
	return h.listOf(endpoint, 3)
}

func (h *heating) serves(id string) bool {
	return h.bridge.Numbers()[node.RootKey(id).String()] != 0
}

func (h *heating) expectGeneratorEnergy(sensor uint16) {
	h.t.Helper()
	// 10:30 UTC is 12:30 at the meter, whose day began at 22:00 UTC.
	const epoch = 946684800
	start, end := uint32(observedAt-12*3600-1800-epoch), uint32(observedAt-epoch)
	h.expect(sensor, clusterElecEnrg, map[uint32]any{
		0x03:           electricalenergymeasurement.EnergyMeasurementStruct{Energy: 10000000, StartTimestamp: &start, EndTimestamp: &end},
		attrFeatureMap: uint64(9),
	})
}

// TestTheMeasuredFlowOfAGeneratorReachesTheController acquires the flow of a
// generator that publishes nothing else and of one with electrical and energy
// values, and reads the whole Temperature Sensor of each.
func TestTheMeasuredFlowOfAGeneratorReachesTheController(t *testing.T) {
	t.Parallel()
	h := startHeating(t, func(h *house) {
		h.flow("generator-b", 4500)
		h.generator("generator-a")
		h.zone("zone-a")
	})
	numbers := map[string]uint16{}
	for key, number := range h.bridge.Numbers() {
		numbers[key] = number
	}
	before := h.parts(h.endpoint("generator-a"))
	if len(before) != 3 {
		t.Fatalf("a generator without a measured flow has the parts %v", before)
	}
	h.change(func(h *house) { h.set("generator-a", flowTemperature, quantityOf("333155", -3, "unit.kelvin")) })
	for key, number := range numbers {
		if got := h.bridge.Numbers()[key]; got != number {
			t.Errorf("endpoint %q moved from %d to %d", key, number, got)
		}
	}
	for id, want := range map[string]int64{"generator-a": 6000, "generator-b": 4500} {
		root, sensor := h.endpoint(id), h.part(id, heatpump.RoleFlowTemperature)
		if types, _ := h.read(root, clusterDescriptor, 0).(spec.List[descriptor.DeviceTypeStruct]); len(types) == 0 || types[0].DeviceType != 0x0309 {
			t.Errorf("%s has the device types %+v", id, types)
		}
		h.expect(sensor, clusterDescriptor, map[uint32]any{0: spec.List[descriptor.DeviceTypeStruct]{{DeviceType: 0x0302, Revision: 3}}})
		if servers := h.listOf(sensor, 1); !slices.Equal(servers, []uint16{0x0003, 0x001D, 0x0402}) || len(h.parts(sensor)) != 0 {
			t.Errorf("sensor of %s serves %#x with the parts %v", id, servers, h.parts(sensor))
		}
		label := spec.Nullable[string]{Value: "Flow water temperature"}
		tags := spec.List[descriptor.Semtag]{{MfgCode: spec.NullOf[uint16](), NamespaceId: 7, Tag: 1, Label: &label}}
		h.expect(sensor, clusterDescriptor, map[uint32]any{attrTagList: tags, attrFeatureMap: uint64(1)})
		h.expect(sensor, clusterTemperature, map[uint32]any{0: want, 1: nil, 2: nil, attrFeatureMap: uint64(0), 0xFFFD: uint64(6)})
		h.expect(sensor, clusterIdentify, map[uint32]any{0: uint64(0), 1: uint64(0), attrFeatureMap: uint64(0), 0xFFFD: uint64(6)})
		list, _ := h.read(sensor, clusterTemperature, attrAttributeList).([]any)
		if slices.Contains(list, any(uint64(3))) || len(list) == 0 {
			t.Errorf("sensor of %s has the attributes %v, Tolerance is not known", id, list)
		}
	}
	if got := h.parts(h.endpoint("generator-b")); !slices.Equal(got, []uint16{h.part("generator-b", heatpump.RoleFlowTemperature)}) {
		t.Errorf("the flow alone brings the parts %v", got)
	}
	all := append(slices.Clone(before), h.part("generator-a", heatpump.RoleFlowTemperature))
	slices.Sort(all)
	if got := h.parts(h.endpoint("generator-a")); !slices.Equal(got, all) {
		t.Errorf("parts %v, want %v", got, all)
	}
	// The power and the energy stay, and EndpointList names the new part too.
	h.expectGeneratorEnergy(h.part("generator-a", heatpump.RoleElectricalSensor))
	h.expect(h.part("generator-a", heatpump.RoleElectricalSensor), clusterElecPwr, map[uint32]any{0x04: nil, 0x05: nil, 0x08: int64(1500500)})
	h.expect(h.part("generator-a", heatpump.RoleDeviceEnergyMgmt), clusterEnergy, map[uint32]any{2: uint64(1), 3: int64(500000)})
	listed := []any{uint64(h.endpoint("generator-a"))}
	for _, part := range all {
		listed = append(listed, uint64(part))
	}
	slices.SortFunc(listed, func(a, b any) int { return cmp.Compare(a.(uint64), b.(uint64)) })
	h.expect(h.part("generator-a", heatpump.RolePowerSource), clusterPowerSrc, map[uint32]any{0x1F: listed})
	h.sent()
}

// TestTheFlowSensorsOfTwoGeneratorsThroughTheirLife takes one generator through
// updates, losses, withdrawals and returns, while the other one keeps its
// endpoints and its value. Mutations caught: an absence that ends or begins the
// part, a withdrawal that leaves it, a number that moves and a state shared
// between generators.
func TestTheFlowSensorsOfTwoGeneratorsThroughTheirLife(t *testing.T) {
	t.Parallel()
	h := startHeating(t, func(h *house) {
		h.flow("generator-a", 4500)
		h.flow("generator-b", 4500)
	})
	numbers := h.bridge.Numbers()
	root, sensor := h.endpoint("generator-a"), h.part("generator-a", heatpump.RoleFlowTemperature)
	otherRoot, otherSensor := h.endpoint("generator-b"), h.part("generator-b", heatpump.RoleFlowTemperature)
	if root == otherRoot || sensor == otherSensor {
		t.Fatalf("shared endpoints: %v", numbers)
	}
	reports := h.subscribe(sensor, clusterTemperature, 0)
	h.change(func(h *house) { h.flow("generator-a", 5025) })
	h.awaitLast("the new flow", reports, 5025)

	there := func(want any) func(*testing.T) {
		return func(t *testing.T) {
			if h.endpoint("generator-a") != root || h.part("generator-a", heatpump.RoleFlowTemperature) != sensor {
				t.Fatalf("numbers %v, want those of %v", h.bridge.Numbers(), numbers)
			}
			h.expect(sensor, clusterTemperature, map[uint32]any{0: want})
			if got := h.parts(root); !slices.Contains(got, sensor) {
				t.Errorf("parts %v without the sensor", got)
			}
		}
	}
	gone := func(t *testing.T) {
		if h.serves("generator-a") {
			t.Errorf("a generator that had only its flow is still there: %v", h.bridge.Numbers())
		}
		if got := h.parts(aggregatorEP); slices.Contains(got, root) {
			t.Errorf("the aggregator lists %v", got)
		}
	}
	candidate := func(h *house) {
		h.flow("generator-a", 5300)
		h.editFlow("generator-a", func(f *graph.LensFact) {
			f.Candidates[0].Quality.Qualification = semreg.QualificationCandidate
		})
	}
	evaluate := func(freshness semreg.Freshness, availability semreg.Availability) func(*house) {
		return func(h *house) {
			h.flow("generator-a", 5200)
			h.editFlow("generator-a", func(f *graph.LensFact) {
				f.Evaluation[0].Freshness, f.Evaluation[0].EffectiveAvailability = freshness, availability
			})
		}
	}
	absent := func(h *house) { h.set("generator-a", flowTemperature, nil) }
	electrical := func(value *semreg.Value) func(*house) {
		return func(h *house) { h.set("generator-a", "thermal.measurement.electrical_power", value) }
	}
	for _, step := range []struct {
		name  string
		edit  func(*house)
		check func(*testing.T)
	}{
		{"no sample", absent, there(nil)},
		{"still no sample", func(*house) {}, there(nil)},
		{"a sample again", func(h *house) { h.flow("generator-a", 5100) }, there(int64(5100))},
		{"stale", evaluate(semreg.FreshnessStale, semreg.AvailabilityDegraded), there(nil)},
		{"expired", evaluate(semreg.FreshnessExpired, semreg.AvailabilityUnavailable), there(nil)},
		{"after the expiry", func(h *house) { h.flow("generator-a", -150) }, there(int64(-150))},
		{"withdrawn", func(h *house) { h.withdrawFlow("generator-a") }, gone},
		{"absent after the withdrawal", absent, gone},
		{"stale after the withdrawal", evaluate(semreg.FreshnessStale, semreg.AvailabilityDegraded), gone},
		{"candidate after the withdrawal", candidate, gone},
		{"a new sample", func(h *house) { h.flow("generator-a", 5300) }, there(int64(5300))},
		{"candidate after a qualified sample", candidate, there(nil)},
		{"qualified again", func(h *house) { h.flow("generator-a", 5300) }, there(int64(5300))},
		{"the generator withdrawn", func(h *house) { h.remove("generator-a") }, gone},
		{"the generator back without a sample", func(h *house) { h.add("generator-a", generatorKind) }, gone},
		{"the generator back with a sample", func(h *house) { h.flow("generator-a", 5400) }, there(int64(5400))},
		{"with its power", electrical(quantityOf("5", 2, "unit.watt")), there(int64(5400))},
		{"withdrawn beside its power", func(h *house) { h.withdrawFlow("generator-a") }, func(t *testing.T) {
			if h.endpoint("generator-a") != root || len(h.parts(root)) != 2 || slices.Contains(h.parts(root), sensor) {
				t.Errorf("parts %v", h.parts(root))
			}
			h.expect(h.part("generator-a", heatpump.RoleElectricalSensor), clusterElecPwr, map[uint32]any{0x08: int64(500000)})
		}},
		{"a sample beside its power", func(h *house) { h.flow("generator-a", 5500) }, there(int64(5500))},
		{"the power gone", electrical(nil), func(t *testing.T) {
			there(int64(5500))(t)
			if got := h.parts(root); !slices.Equal(got, []uint16{sensor}) {
				t.Errorf("parts %v, want the sensor alone", got)
			}
		}},
	} {
		h.change(step.edit)
		t.Run(step.name, func(t *testing.T) {
			step.check(t)
			if h.endpoint("generator-b") != otherRoot || h.part("generator-b", heatpump.RoleFlowTemperature) != otherSensor {
				t.Errorf("the other generator moved: %v", h.bridge.Numbers())
			}
			h.expect(otherSensor, clusterTemperature, map[uint32]any{0: int64(4500)})
		})
	}
}

// TestARefusedFlowChangesNothing gives a generator inputs that tell neither a
// value nor its absence. They leave the value, are reported, and bring no part.
func TestARefusedFlowChangesNothing(t *testing.T) {
	t.Parallel()
	conflict := func(f *graph.LensFact) { f.Conflicts = []semreg.Conflict{{State: semreg.ConflictOpen}} }
	h := startHeating(t, func(h *house) { h.flow("generator-a", 4500) })
	sensor := h.part("generator-a", heatpump.RoleFlowTemperature)
	for name, edit := range map[string]func(*graph.LensFact){
		"conflict":         conflict,
		"suspect":          func(f *graph.LensFact) { f.Candidates[0].Quality.Validity = semreg.ValiditySuspect },
		"another revision": func(f *graph.LensFact) { f.Evaluation[0].CandidateRevision = "9" },
		"another revision beside a usable candidate": func(f *graph.LensFact) {
			candidate, evaluation := f.Candidates[0], f.Evaluation[0]
			candidate.CandidateID, evaluation.CandidateID, evaluation.CandidateRevision = "candidate-other", "candidate-other", "9"
			f.Candidates, f.Evaluation = append(f.Candidates, candidate), append(f.Evaluation, evaluation)
		},
		"suspect beside a usable candidate": func(f *graph.LensFact) {
			candidate, evaluation := f.Candidates[0], f.Evaluation[0]
			candidate.CandidateID, evaluation.CandidateID, candidate.Quality.Validity = "candidate-other", "candidate-other", semreg.ValiditySuspect
			f.Candidates, f.Evaluation = append(f.Candidates, candidate), append(f.Evaluation, evaluation)
		},
		"outside the type beside a declared one": func(f *graph.LensFact) {
			f.Candidates[0].Value = quantityOf("60083", -2, "unit.kelvin")
			candidate, evaluation := f.Candidates[0], f.Evaluation[0]
			candidate.CandidateID, evaluation.CandidateID, candidate.Origin.Kind = "candidate-other", "candidate-other", semreg.OriginDeclared
			f.Candidates, f.Evaluation = append(f.Candidates, candidate), append(f.Evaluation, evaluation)
		},
		"outside the type": func(f *graph.LensFact) { f.Candidates[0].Value = quantityOf("60083", -2, "unit.kelvin") },
		"another unit":     func(f *graph.LensFact) { f.Candidates[0].Value = quantityOf("50", 0, "unit.watt") },
	} {
		// A usable value with a further dimension is not the flow of the generator and
		// changes nothing in the report of the flow.
		for _, lookalike := range []*semreg.Value{nil, celsius(5000)} {
			name := fmt.Sprintf("%s, lookalike %t", name, lookalike != nil)
			report := h.change(func(h *house) {
				h.flow("generator-a", 6000)
				h.editFlow("generator-a", edit)
				h.flow("generator-b", 6000)
				h.editFlow("generator-b", edit)
				h.set("generator-a", flowTemperature, lookalike, "thermal.dimension.period", "day")
				h.set("generator-b", flowTemperature, lookalike, "thermal.dimension.period", "day")
			})
			if len(report.Values) != 2 || report.Values[0].Element != flowTemperature || report.Values[0].ResourceID == report.Values[1].ResourceID {
				t.Errorf("%s: reported %+v", name, report.Values)
			}
			if h.serves("generator-b") || len(report.Refused) != 1 || report.Refused[0].ResourceID != "generator-b" {
				t.Errorf("%s began a measurement: %+v", name, report.Refused)
			}
			if h.part("generator-a", heatpump.RoleFlowTemperature) != sensor {
				t.Fatalf("%s moved the sensor", name)
			}
			h.expect(sensor, clusterTemperature, map[uint32]any{0: int64(4500)})
		}
	}
	h.change(func(h *house) { h.flow("generator-a", 4700) })
	h.expect(sensor, clusterTemperature, map[uint32]any{0: int64(4700)})
}

// TestAValueOutsideTheTypeOfTheSensorIsRefusedByApply hands Apply values that do
// not fit the attribute or are below its lowest value. They bring no sensor and
// leave the value of one that is there. Mutations caught: a given value taken as
// usable before its conversion, and one held to its integer type alone.
func TestAValueOutsideTheTypeOfTheSensorIsRefusedByApply(t *testing.T) {
	t.Parallel()
	h := startHeating(t, func(*house) {})
	generator := func(id string, value any) node.Resource {
		return node.Resource{
			ID: id, Kind: generatorKind, Elements: []string{flowTemperature},
			Values: map[node.Selector]node.Value{{PartRole: heatpump.RoleFlowTemperature, ClusterID: clusterTemperature}: {Value: value}},
		}
	}
	apply := func(resources ...node.Resource) node.Report {
		t.Helper()
		report, err := h.bridge.Apply(h.ctx, resources)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	if report := apply(generator("generator-a", 4500)); len(report.Values) != 0 || len(report.Refused) != 0 {
		t.Fatalf("report %+v", report)
	}
	root, sensor := h.endpoint("generator-a"), h.part("generator-a", heatpump.RoleFlowTemperature)
	h.expect(sensor, clusterTemperature, map[uint32]any{0: int64(4500)})
	for _, value := range []any{40000, -32769, -27316, int16(-27316), "-27316", "warm"} {
		report := apply(generator("generator-a", value), generator("generator-b", value))
		if len(report.Values) != 2 || report.Values[0].ResourceID != "generator-a" || report.Values[1].ResourceID != "generator-b" ||
			report.Values[0].Element != flowTemperature || report.Values[1].Element != flowTemperature {
			t.Errorf("%v: reported %+v", value, report.Values)
		}
		if h.serves("generator-b") || len(report.Refused) != 1 || report.Refused[0].ResourceID != "generator-b" {
			t.Errorf("%v began a measurement: %+v", value, report.Refused)
		}
		if h.endpoint("generator-a") != root || h.part("generator-a", heatpump.RoleFlowTemperature) != sensor {
			t.Fatalf("%v moved the sensor", value)
		}
		h.expect(sensor, clusterTemperature, map[uint32]any{0: int64(4500)})
	}
	for _, value := range []int{4700, -27315} {
		apply(generator("generator-a", value))
		h.expect(sensor, clusterTemperature, map[uint32]any{0: int64(value)})
	}
}

// TestARefusalHandedToApplyKeepsTheLastFlow hands Apply a flow that its caller has
// refused, without a value and beside one. The refusal is reported once, brings no
// sensor and leaves the value of one that is there. Mutations caught: such a refusal
// taken as a missing value, one read only where a value is given, one reported twice
// and the refusal of another element taken as one of the flow.
func TestARefusalHandedToApplyKeepsTheLastFlow(t *testing.T) {
	t.Parallel()
	const power = "thermal.measurement.electrical_power"
	h := startHeating(t, func(*house) {})
	generator := func(id string, value any, refused ...string) node.Resource {
		r := node.Resource{ID: id, Kind: generatorKind, Elements: []string{flowTemperature}}
		if value != nil {
			r.Values = map[node.Selector]node.Value{{PartRole: heatpump.RoleFlowTemperature, ClusterID: clusterTemperature}: {Value: value}}
		}
		for _, element := range refused {
			r.ValueRefusals = append(r.ValueRefusals, node.ValueRefusal{ResourceID: id, Row: "synthetic", Element: element, Reason: "refused by the caller"})
		}
		return r
	}
	apply := func(resources ...node.Resource) node.Report {
		t.Helper()
		report, err := h.bridge.Apply(h.ctx, resources)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	apply(generator("generator-a", 4500))
	root, sensor := h.endpoint("generator-a"), h.part("generator-a", heatpump.RoleFlowTemperature)
	h.expect(sensor, clusterTemperature, map[uint32]any{0: int64(4500)})
	for name, value := range map[string]any{"no value": nil, "a value": 4700, "a value outside the type": 40000} {
		report := apply(generator("generator-a", value, flowTemperature), generator("generator-b", value, flowTemperature))
		if len(report.Values) != 2 || report.Values[0].ResourceID != "generator-a" || report.Values[1].ResourceID != "generator-b" ||
			report.Values[0].Reason != "refused by the caller" || report.Values[1].Reason != "refused by the caller" {
			t.Errorf("%s: reported %+v", name, report.Values)
		}
		if h.serves("generator-b") || len(report.Refused) != 1 || report.Refused[0].ResourceID != "generator-b" {
			t.Errorf("%s began a measurement: %+v", name, report.Refused)
		}
		if h.endpoint("generator-a") != root || h.part("generator-a", heatpump.RoleFlowTemperature) != sensor {
			t.Fatalf("%s moved the sensor", name)
		}
		h.expect(sensor, clusterTemperature, map[uint32]any{0: int64(4500)})
	}
	apply(generator("generator-a", 4700, power))
	h.expect(sensor, clusterTemperature, map[uint32]any{0: int64(4700)})
	apply(generator("generator-a", nil))
	h.expect(sensor, clusterTemperature, map[uint32]any{0: nil})
}

// TestAnEnergyValueAloneBringsNoPartBesideTheFlow publishes energy values beside
// the flow of a generator without electrical values. Mutations caught: an
// incomplete set that brings the power source and the electrical sensor, and a
// complete set or an electrical value that does not bring them, a power that is
// stale from the first that brings them, and one that takes them away when it
// becomes stale. The rule leaves a generator that never had a flow as it was.
func TestAnEnergyValueAloneBringsNoPartBesideTheFlow(t *testing.T) {
	t.Parallel()
	const kind, power = "energy.esa.type", "thermal.measurement.electrical_power"
	h := startHeating(t, func(h *house) { h.flow("generator-a", 4500) })
	root, sensor := h.endpoint("generator-a"), h.part("generator-a", heatpump.RoleFlowTemperature)
	expect := func(step string, roles ...string) {
		t.Helper()
		want := []uint16{sensor}
		for _, role := range roles {
			want = append(want, h.part("generator-a", role))
		}
		slices.Sort(want)
		if got := h.parts(root); h.endpoint("generator-a") != root || !slices.Equal(got, want) {
			t.Errorf("%s: endpoint %d with the parts %v, want %d with %v", step, h.endpoint("generator-a"), got, root, want)
		}
		h.expect(sensor, clusterTemperature, map[uint32]any{0: int64(4500)})
	}
	values := energyValues("space_heating")
	h.change(func(h *house) { h.set("generator-a", kind, values[kind]) })
	expect("the type alone")
	stalePower := func(h *house) {
		h.set("generator-a", power, quantityOf("5", 2, "unit.watt"))
		h.stale("generator-a", power)
	}
	h.change(stalePower)
	expect("a power that is stale from the first")
	h.change(func(*house) {})
	expect("the power still stale")
	h.change(func(h *house) { h.set("generator-a", power, quantityOf("5", 2, "unit.watt")) })
	expect("with its power", heatpump.RolePowerSource, heatpump.RoleElectricalSensor)
	h.expect(h.part("generator-a", heatpump.RoleElectricalSensor), clusterElecPwr, map[uint32]any{0x08: int64(500000)})
	h.change(stalePower)
	expect("the power stale after a value", heatpump.RolePowerSource, heatpump.RoleElectricalSensor)
	h.expect(h.part("generator-a", heatpump.RoleElectricalSensor), clusterElecPwr, map[uint32]any{0x08: nil})
	h.change(func(h *house) { h.set("generator-a", power, nil) })
	expect("the power gone")
	h.change(func(h *house) {
		for element, value := range values {
			h.set("generator-a", element, value)
		}
	})
	expect("every energy value", heatpump.RolePowerSource, heatpump.RoleElectricalSensor, heatpump.RoleDeviceEnergyMgmt)
	h.change(func(h *house) { h.set("generator-a", "energy.esa.opt_out", nil) })
	expect("an incomplete set")

	// A generator that never had a flow keeps the two parts it has always had.
	h.change(func(h *house) {
		h.add("generator-b", generatorKind)
		h.set("generator-b", kind, values[kind])
	})
	want := []uint16{h.part("generator-b", heatpump.RolePowerSource), h.part("generator-b", heatpump.RoleElectricalSensor)}
	slices.Sort(want)
	if got := h.parts(h.endpoint("generator-b")); !slices.Equal(got, want) {
		t.Errorf("a generator without a flow has the parts %v, want %v", got, want)
	}

	// An incomplete set and a stale power before the flow are no value, also after
	// they have been served as null. A complete set is one, and the parts then stay
	// for the stale power.
	h.change(func(h *house) {
		h.set("generator-b", power, quantityOf("5", 2, "unit.watt"))
		h.stale("generator-b", power)
		h.add("generator-c", generatorKind)
		for element, value := range values {
			h.set("generator-c", element, value)
		}
		h.set("generator-c", power, quantityOf("5", 2, "unit.watt"))
		h.stale("generator-c", power)
	})
	h.part("generator-c", heatpump.RoleDeviceEnergyMgmt)
	h.change(func(h *house) { h.set("generator-c", "energy.esa.opt_out", nil) })
	h.change(func(h *house) {
		h.flow("generator-b", 4600)
		h.flow("generator-c", 4700)
	})
	for id, roles := range map[string][]string{
		"generator-b": {heatpump.RoleFlowTemperature},
		"generator-c": {heatpump.RoleFlowTemperature, heatpump.RolePowerSource, heatpump.RoleElectricalSensor},
	} {
		want := []uint16{}
		for _, role := range roles {
			want = append(want, h.part(id, role))
		}
		slices.Sort(want)
		if got := h.parts(h.endpoint(id)); !slices.Equal(got, want) {
			t.Errorf("%s has the parts %v after its first flow, want %v", id, got, want)
		}
	}
}
