package node_test

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Project-Helianthus/helianthus-semreg/semreg/host"
	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"
	"thingfabric.dev/go-fabric/cluster/spec"
	"thingfabric.dev/go-fabric/im"

	matterdriver "github.com/Project-Helianthus/helianthus-matterreg/driver"
	"github.com/Project-Helianthus/helianthus-matterreg/node"
	"github.com/Project-Helianthus/helianthus-matterreg/node/nodetest"
	"github.com/Project-Helianthus/helianthus-matterreg/publication"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/catalog"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/batterystorage"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/evse"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/heatpump"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/solarpower"
)

// captured is the plant whose cuts carry their snapshot, as the cuts of a host
// do. The device list of the bridge comes from it.
type captured struct{ *plant }

func (c captured) carry(cut driver.SemanticCut) driver.SemanticCut {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(cut.Snapshots) == 0 {
		cut.Snapshots = []semreg.Snapshot{c.members[cut.Ref.CutID]}
	}
	return cut
}

func (c captured) Capture(ctx context.Context, filter driver.Filter) (driver.SemanticCut, error) {
	cut, err := c.plant.Capture(ctx, filter)
	if err != nil {
		return cut, err
	}
	return c.carry(cut), nil
}

func (c captured) Resume(ctx context.Context, cursor driver.Cursor, filter driver.Filter) (driver.Changes, error) {
	changes, err := c.plant.Resume(ctx, cursor, filter)
	for i := range changes.Commits {
		changes.Commits[i] = c.carry(changes.Commits[i])
	}
	return changes, err
}

// catalogRoster transforms every fact element of the semantic catalog.
func catalogRoster(t *testing.T) []publication.Row {
	t.Helper()
	embedded, err := graph.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	var rows []publication.Row
	for _, element := range embedded.Elements() {
		if element.Fact != nil {
			rows = append(rows, publication.Row{Element: string(element.Ref.ID), Kind: "attribute", Disposition: publication.Transformed})
		}
	}
	return rows
}

// deviceConfig is a bridge over input with the profiles of the catalog and the
// lenses of the driver.
func deviceConfig(t *testing.T, dir string, input driver.SemanticInput) node.Config {
	t.Helper()
	source, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg := nodetest.Config(dir)
	cfg.Profiles, cfg.Input, cfg.Roster = source.Profiles(), input, catalogRoster(t)
	cfg.Lens, cfg.Join = matterdriver.Lenses()
	return cfg
}

// startCaptured is startStation over cuts that carry their snapshot, with no
// resource but those furnish adds.
func startCaptured(t *testing.T, furnish func(*plant), arrange ...func(*node.Config)) *station {
	t.Helper()
	p := newPlant(t)
	furnish(p)
	if err := p.publish(); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)
	cfg := deviceConfig(t, f.Dir, captured{p})
	for _, change := range arrange {
		change(&cfg)
	}
	s := &station{heating: &heating{house: newHouse(), t: t, ctx: bounded(t), site: f.Site}, plant: p, fix: f, cfg: cfg}
	s.launch()
	_, s.pair = f.Commission(s.ctx)
	return s
}

// thermal states in the plant the resources and facts build states in a house,
// without the relations between them.
func (p *plant) thermal(build func(*house)) {
	h := newHouse()
	build(h)
	for _, id := range h.order {
		p.add(id, h.kinds[id], "")
	}
	for _, stated := range h.facts {
		dimensions := stated.fact.Key.Dimensions
		var qualifiers []any
		// The last dimension names the subject.
		for _, dimension := range dimensions[:len(dimensions)-1] {
			var value any
			switch {
			case dimension.Value.Symbol != nil:
				value = string(dimension.Value.Symbol.Namespace) + "/" + dimension.Value.Symbol.Token
			default:
				number, err := strconv.Atoi(dimension.Value.Quantity.Number.Coefficient)
				if err != nil {
					panic(err)
				}
				value = number
			}
			qualifiers = append(qualifiers, string(dimension.ID), value)
		}
		value := *stated.fact.Candidates[0].Value
		// A published set is in canonical order.
		value.Symbols = slices.Clone(value.Symbols)
		slices.SortFunc(value.Symbols, func(a, b semreg.Symbol) int { return cmp.Compare(a.Token, b.Token) })
		p.set(string(stated.fact.Subject), string(stated.fact.Key.FactID), &value, qualifiers...)
	}
}

// loose are devices of every kind, published without any relation.
func loose(p *plant) {
	fourDevices(p)
	p.thermal(func(h *house) {
		h.zone("zone-a")
		h.circuit("dhw-a")
		h.pump("pump-a")
		h.generator("generator-a")
	})
	p.relations = nil
}

var looseIDs = []string{chargerID, "dhw-a", "generator-a", gridID, inverterID, packID, "pump-a", "zone-a"}

// behindAnInverter is a pack behind an inverter as the Modbus driver publishes
// it: the storage interface belongs to the inverter, the coupling is in the
// energy plane only and no relation of the site leads to any of the three.
func behindAnInverter(p *plant) {
	const connection = "interface-a"
	p.add(inverterID, "resource.inverter", "")
	p.add(connection, "resource.storage_interface", inverterID)
	p.add(packID, "resource.battery_pack", "")
	p.relate("relation.storage_coupling", inverterID, connection)
	p.relate("storage.relation.pack_interface", packID, connection)
	p.values(inverterID, map[string]*semreg.Value{
		"pv.ac.aggregate_active_power": quantityOf("4200", 0, "unit.watt"), "pv.ac.frequency": quantityOf("4998", -2, "unit.hertz"),
	})
	p.values(packID, map[string]*semreg.Value{
		"storage.state.soc": quantityOf("645", -3, "unit.ratio"), "storage.pack.voltage": quantityOf("512", -1, "unit.volt"),
		"storage.pack.power": quantityOf("1500", 0, "unit.watt"),
	})
	p.set(connection, "storage.interface.ac_power", quantityOf("1550", 0, "unit.watt"))
}

// endpointIDs are the resources the endpoints stand for.
func endpointIDs(report node.Report) []string {
	out := []string{}
	for _, endpoint := range report.Endpoints {
		out = append(out, endpoint.ResourceIDs[0])
	}
	return out
}

func endpointOf(t *testing.T, report node.Report, id string) node.EndpointReport {
	t.Helper()
	for _, endpoint := range report.Endpoints {
		if endpoint.ResourceIDs[0] == id {
			return endpoint
		}
	}
	t.Fatalf("%s has no endpoint: %+v", id, report)
	return node.EndpointReport{}
}

// isListed reads the parts of the aggregator once: a controller is not sent an
// unchanged cluster again.
func isListed(h *heating, ids []string) {
	h.t.Helper()
	parts := nodetest.Descriptor(h.ctx, h.t, h.site, h.pair, aggregatorEP).PartsList
	for _, id := range ids {
		number := h.endpoint(id)
		if !slices.Contains(parts, number) {
			h.t.Fatalf("the aggregator does not list %s at %d", id, number)
		}
		if got := deviceTypes(h, number); got[0] != deviceTypeOf[id] {
			h.t.Errorf("%s has device type 0x%04X, want 0x%04X", id, got[0], deviceTypeOf[id])
		}
	}
}

var deviceTypeOf = map[string]uint32{
	chargerID: 0x050C, "dhw-a": 0x050F, "generator-a": 0x0309, gridID: 0x0510, inverterID: 0x0017, packID: 0x0018,
	"pump-a": 0x0303, "zone-a": 0x0301,
}

// Mutations caught: the device list taken from the hierarchy lens alone, which
// gives neither device an endpoint; the further lenses not read from the pack,
// which leaves it without its power.
func TestAPackBehindAnInverterAndTheInverterAreBothDevices(t *testing.T) {
	s := startCaptured(t, behindAnInverter)
	report := s.bridge.Report()
	if want := []string{inverterID, packID}; !slices.Equal(endpointIDs(report), want) || len(report.Refused) != 0 {
		t.Fatalf("endpoints %v, want %v; refused %+v", endpointIDs(report), want, report.Refused)
	}
	isListed(s.heating, []string{inverterID, packID})
	s.expect(s.part(inverterID, solarpower.RoleElectricalSensor), clusterElecPwr, map[uint32]any{8: int64(-4200000), 14: int64(49980)})
	s.expect(s.part(packID, batterystorage.RoleElectricalSensorDC), clusterElecPwr, map[uint32]any{4: int64(51200), 8: int64(1500000)})
	s.expect(s.part(packID, batterystorage.RoleElectricalSensorAC), clusterElecPwr, map[uint32]any{8: int64(1550000)})
	want := "storage.relation.pack_interface:pack-a>interface-a"
	if pack := endpointOf(t, report, packID); !slices.Equal(pack.ResourceIDs, []string{packID, "interface-a"}) || !slices.Equal(pack.RelationKeys, []string{want}) {
		t.Errorf("pack %+v", pack)
	}

	s.change(func(p *plant) { p.set(packID, "storage.pack.power", quantityOf("1200", 0, "unit.watt")) })
	s.expect(s.part(packID, batterystorage.RoleElectricalSensorDC), clusterElecPwr, map[uint32]any{8: int64(1200000)})
}

// Mutations caught: a kind left to the hierarchy; a lens with lens roots not
// read from an unrelated device, which leaves the pump without its capacity and
// its nameplate.
func TestEveryDevicePublishedWithoutARelationHasItsValuesAndStates(t *testing.T) {
	t.Parallel()
	s := startCaptured(t, loose)
	report := s.bridge.Report()
	if !slices.Equal(endpointIDs(report), looseIDs) {
		t.Fatalf("endpoints %v, want %v; refused %+v", endpointIDs(report), looseIDs, report.Refused)
	}
	isListed(s.heating, looseIDs)
	s.expect(s.part(inverterID, solarpower.RoleElectricalSensor), clusterElecPwr, map[uint32]any{4: int64(230500), 8: int64(-4200000)})
	s.expect(s.part(inverterID, solarpower.RolePowerSource), clusterPowerSrc, map[uint32]any{2: "Roof"})
	s.expect(s.part(packID, batterystorage.RoleElectricalSensorDC), clusterElecPwr, map[uint32]any{4: int64(51200), 8: int64(1500000)})
	s.expect(s.part(packID, batterystorage.RolePowerSourceBattery), clusterPowerSrc, map[uint32]any{0x1A: uint64(1), 0x1D: uint64(29000)})
	charger := s.endpoint(chargerID)
	s.expect(charger, clusterEVSE, map[uint32]any{1: uint64(0), 2: uint64(0), 5: int64(32000), 9: int64(20000)})
	s.expect(s.part(chargerID, evse.RoleElectricalSensor), clusterElecPwr, map[uint32]any{8: int64(11040000), 14: int64(50000)})
	s.expect(s.endpoint(gridID), clusterElecPwr, map[uint32]any{8: int64(2500000), 14: int64(50012)})
	s.expect(s.endpoint("zone-a"), clusterThermostat, map[uint32]any{attrLocalTemperature: int64(2100), attrHeating: int64(2100), attrSystemMode: uint64(4)})
	s.expect(s.endpoint("dhw-a"), clusterThermostat, map[uint32]any{attrLocalTemperature: int64(4850), attrHeating: int64(5000)})
	s.expect(s.endpoint("dhw-a"), clusterMode, map[uint32]any{1: uint64(2)})
	s.expect(s.endpoint("pump-a"), clusterOnOff, map[uint32]any{0: true})
	s.expect(s.endpoint("pump-a"), clusterPump, map[uint32]any{0x00: int64(600), 0x07: uint64(1200), 0x13: int64(9100), 0x12: uint64(2)})
	s.expect(s.part("generator-a", heatpump.RoleElectricalSensor), clusterElecPwr, map[uint32]any{8: int64(1500500)})
	s.expect(s.part("generator-a", heatpump.RoleDeviceEnergyMgmt), clusterEnergy, map[uint32]any{0: uint64(1), 3: int64(500000), 4: int64(4000000)})
}

// Mutation caught: the command path reading the hierarchy alone, which then
// finds no endpoint of the zone and dispatches nothing.
func TestAWriteOfAnUnrelatedZoneIsDispatchedAndReadBack(t *testing.T) {
	s := startCaptured(t, func(p *plant) { p.thermal(func(h *house) { h.zone("zone-a") }) })
	if status := s.write(s.endpoint("zone-a"), clusterThermostat, attrHeating, spec.Int16(2237)); status != im.StatusSuccess {
		t.Fatalf("write: %v", status)
	}
	s.dispatched("thermal.operation.set_occupied_heating thermal.setpoint.occupied_heating=29552e-2 unit.kelvin")
	s.refresh()
	s.expect(s.endpoint("zone-a"), clusterThermostat, map[uint32]any{attrHeating: int64(2237)})
}

// A charger with its connector and phases and no relation to a station or a
// site. Mutations caught: the configured lens not read from the charger, which
// loses what it contains; a resource of a kind without a profile given an
// endpoint or a refusal.
func TestAnUnrelatedDeviceHasWhatItContains(t *testing.T) {
	s := startCaptured(t, func(p *plant) {
		p.charger(chargerID)
		p.relations = slices.DeleteFunc(p.relations, func(r semreg.RelationInstance) bool {
			return r.Definition.ID == "relation.site_system" || r.Definition.ID == "evse.relation.asset_evse"
		})
		p.add("meter-loose", "resource.meter", "")
		p.set("meter-loose", "equipment.time.timezone", textOf("PT2H"))
	})
	report := s.bridge.Report()
	if !slices.Equal(endpointIDs(report), []string{chargerID}) || len(report.Refused) != 0 {
		t.Fatalf("report %+v", report)
	}
	at := s.endpoint(chargerID)
	s.expect(at, clusterEVSE, map[uint32]any{0: uint64(2), 6: int64(6000), 0x41: uint64(5400)})
	for i, voltage := range []int64{230100, 230200, 230300} {
		s.expect(s.part(chargerID, phaseRole(chargerID, i+1)), clusterElecPwr, map[uint32]any{4: voltage, 8: int64(3680000)})
	}
	charger := endpointOf(t, report, chargerID)
	if !slices.Contains(charger.ResourceIDs, chargerID+"-connector") || !slices.Contains(charger.ResourceIDs, chargerID+"-phase-1") {
		t.Errorf("charger %+v", charger)
	}
}

// A pump and a zone of one heating circuit, with no site or system above them.
// With a lens of depth one the pump and the zone are read separately and both
// reads reach the circuit between them. Mutation caught: a resource listed once
// for each read that reaches it, which Apply refuses.
func TestAResourceThatTwoReadsReachIsOneResource(t *testing.T) {
	for _, depth := range []int{16, 1} {
		s := startCaptured(t, func(p *plant) {
			p.thermal(func(h *house) {
				h.zone("zone-a")
				h.pump("pump-a")
			})
			p.add("circuit-a", "resource.thermal_circuit", "")
			p.relate("thermal.relation.pump_member", "circuit-a", "pump-a")
			p.relate("thermal.relation.circuit_zone", "circuit-a", "zone-a")
		}, func(cfg *node.Config) { cfg.Lens.Depth = depth })
		report := s.bridge.Report()
		if !slices.Equal(endpointIDs(report), []string{"pump-a", "zone-a"}) || len(report.Refused) != 0 {
			t.Fatalf("depth %d: report %+v", depth, report)
		}
		s.expect(s.endpoint("pump-a"), clusterOnOff, map[uint32]any{0: true})
		s.expect(s.endpoint("zone-a"), clusterThermostat, map[uint32]any{attrLocalTemperature: int64(2100)})
	}
}

// The unrelated devices have identities that sort before those of the site.
// Mutation caught: a new endpoint of an unrelated device numbered among those of
// the hierarchy.
func TestDevicesOfTheHierarchyKeepTheirNumbersAndValues(t *testing.T) {
	t.Parallel()
	related := func(p *plant) {
		p.add("site", "resource.site", "")
		p.inverter(inverterID)
		p.pack(packID)
	}
	unrelated := func(p *plant) {
		p.thermal(func(h *house) { h.pump("a-pump") })
		p.add("a-pack", "resource.battery_pack", "")
		p.set("a-pack", "storage.pack.power", quantityOf("700", 0, "unit.watt"))
	}
	reached := []string{inverterID, packID}
	s := startCaptured(t, related)
	before, report := s.bridge.Numbers(), s.bridge.Report()
	if !slices.Equal(endpointIDs(report), reached) {
		t.Fatalf("endpoints %v, want %v", endpointIDs(report), reached)
	}
	// What the powers of the site read before there is any unrelated device.
	read := func(station *station) []any {
		var values []any
		for _, value := range signedValues() {
			if slices.Contains(reached, value.resource) {
				values = append(values, station.read(station.at(value), clusterElecPwr, value.attribute))
			}
		}
		return values
	}
	powers := read(s)
	unchanged := func(step string, station *station) {
		t.Helper()
		numbers, after := station.bridge.Numbers(), station.bridge.Report()
		for key, number := range before {
			if numbers[key] != number {
				t.Errorf("%s: %q has number %d, want %d", step, key, numbers[key], number)
			}
		}
		for _, id := range reached {
			if got, want := endpointOf(t, after, id), endpointOf(t, report, id); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %s\n got %+v\nwant %+v", step, id, got, want)
			}
		}
		if got := read(station); !reflect.DeepEqual(got, powers) {
			t.Errorf("%s: powers %v, want %v", step, got, powers)
		}
	}
	added := s.change(unrelated)
	if want := []string{"a-pack", "a-pump", inverterID, packID}; !slices.Equal(endpointIDs(added), want) {
		t.Fatalf("endpoints %v, want %v", endpointIDs(added), want)
	}
	unchanged("added later", s)

	fresh := startCaptured(t, func(p *plant) {
		related(p)
		unrelated(p)
	})
	unchanged("from the start", fresh)
}

// Mutations caught: a retired resource listed as a device, whose lens read then
// fails; an endpoint kept after its resource left the cut.
func TestAnUnrelatedDeviceThatLeavesTheCutLosesItsEndpoint(t *testing.T) {
	s := startCaptured(t, func(p *plant) {
		p.thermal(func(h *house) {
			h.zone("zone-a")
			h.circuit("dhw-a")
			h.pump("pump-a")
		})
	})
	numbers := s.bridge.Numbers()
	retired := s.change(func(p *plant) {
		for i := range p.resources {
			if p.resources[i].ResourceID == "pump-a" {
				p.resources[i].State, p.resources[i].Revision = semreg.ResourceRetired, "2"
			}
		}
	})
	if want := []string{"dhw-a", "zone-a"}; !slices.Equal(endpointIDs(retired), want) {
		t.Fatalf("endpoints %v, want %v", endpointIDs(retired), want)
	}
	removed := s.change(func(p *plant) {
		p.resources = slices.DeleteFunc(p.resources, func(r semreg.Resource) bool { return r.ResourceID == "zone-a" })
		for name, fact := range p.facts {
			for _, dimension := range fact.key.Dimensions {
				if text := dimension.Value.Text; text != nil && *text == "zone-a" {
					delete(p.facts, name)
				}
			}
		}
	})
	if want := []string{"dhw-a"}; !slices.Equal(endpointIDs(removed), want) {
		t.Fatalf("endpoints %v, want %v", endpointIDs(removed), want)
	}
	now := s.bridge.Numbers()
	if key := node.RootKey("dhw-a").String(); now[key] != numbers[key] {
		t.Errorf("dhw-a has number %d, want %d", now[key], numbers[key])
	}
	for _, id := range []string{"pump-a", "zone-a"} {
		if number, ok := now[node.RootKey(id).String()]; ok {
			t.Errorf("%s still has endpoint %d", id, number)
		}
	}
}

// The joined lenses in the reverse order give the same numbers and the same
// endpoints.
func TestTheOrderOfTheLensesDoesNotOrderTheEndpoints(t *testing.T) {
	t.Parallel()
	furnish := func(p *plant) {
		p.add("site", "resource.site", "")
		p.inverter(inverterID)
		p.thermal(func(h *house) {
			h.zone("a-zone")
			h.pump("a-pump")
		})
	}
	first := startCaptured(t, furnish)
	reversed := startCaptured(t, furnish, func(cfg *node.Config) { slices.Reverse(cfg.Join) })
	if a, b := first.bridge.Numbers(), reversed.bridge.Numbers(); !reflect.DeepEqual(a, b) {
		t.Errorf("numbers %v and %v", a, b)
	}
	if a, b := first.bridge.Report().Endpoints, reversed.bridge.Report().Endpoints; !reflect.DeepEqual(a, b) {
		t.Errorf("endpoints\n%+v\n%+v", a, b)
	}
}

// hostClock is a fixed installation clock.
type hostClock struct{ now time.Time }

func (c hostClock) Now() time.Time                       { return c.now }
func (hostClock) Sample() (uint64, error)                { return 0, nil }
func (hostClock) Anchor(uint64) ([]byte, error)          { return []byte("0"), nil }
func (hostClock) Elapsed([]byte, uint64) (uint64, error) { return 0, nil }

// siteFactory builds the two instances of the synthetic site: one publishes the
// graph of a plant and one holds the session a bridge reads through.
type siteFactory struct {
	graph *plant

	mu      sync.Mutex
	owner   driver.Session
	reading driver.Session
	failed  error // of the first publication
}

type siteInstance struct {
	start func(context.Context, driver.Session) error
}

func (i siteInstance) Start(ctx context.Context, s driver.Session) error { return i.start(ctx, s) }
func (siteInstance) FenceWithdrawal()                                    {}
func (siteInstance) Stop(context.Context) driver.CloseReport {
	return driver.CloseReport{Confirmed: true}
}

const (
	siteOwner  driver.DriverKind = "synthetic.owner"
	siteReader driver.DriverKind = "synthetic.reader"
)

func (*siteFactory) Descriptor() driver.Descriptor {
	return driver.Descriptor{Kinds: []driver.DriverKind{siteOwner, siteReader}}
}

func (*siteFactory) Plan(c driver.Config) ([]driver.InstancePlan, error) {
	var kind driver.DriverKind
	if err := json.Unmarshal(c.Options, &kind); err != nil {
		return nil, err
	}
	return []driver.InstancePlan{{Driver: kind, Instance: driver.InstanceKey(c.Instance)}}, nil
}

func (f *siteFactory) Construct(_ context.Context, plan driver.InstancePlan) (driver.Instance, error) {
	return siteInstance{start: func(ctx context.Context, s driver.Session) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if plan.Driver == siteReader {
			f.reading = s
			return nil
		}
		f.owner = s
		f.failed = f.publish(ctx, hostBatch(f.graph, f.graph.resources))
		return f.failed
	}}, nil
}

func (f *siteFactory) publish(ctx context.Context, batch semreg.PublicationBatch) error {
	tx, err := f.owner.Publisher().Begin(ctx)
	if err != nil {
		return err
	}
	if err := tx.Stage(batch); err != nil {
		_ = tx.Abort(ctx)
		return err
	}
	return tx.Commit(ctx)
}

var siteStart = time.Unix(observedAt, 0).UTC()

// hostBatch is the publication of the resources, relations and facts of a plant
// by one source, which observes each resource through a binding of its own.
func hostBatch(p *plant, resources []semreg.Resource) semreg.PublicationBatch {
	at := semreg.TimePoint{UnixNanoseconds: semreg.Int64(strconv.FormatInt(siteStart.UnixNano(), 10)), ClockID: "clock.utc", UncertaintyNS: "0"}
	source, epoch, generation := semreg.SourceID("placeholder"), semreg.SourceEpochID("placeholder"), semreg.Uint64("1")
	bindingOf := func(id semreg.ResourceID) semreg.NativeBindingID { return semreg.NativeBindingID("binding:" + id) }
	batch := semreg.PublicationBatch{
		SourceUpserts: []semreg.SourceDescriptor{{
			ProtocolID: "protocol.synthetic", ProfileID: "profile.synthetic", ProfileVersion: "1",
			RegistryEvidence: plantEvidence("registry")[0], StartedAt: at, State: semreg.SourceCurrent, Revision: "1",
		}},
		ResourceUpserts: slices.SortedFunc(slices.Values(resources), func(a, b semreg.Resource) int { return cmp.Compare(a.ResourceID, b.ResourceID) }),
		RelationUpserts: slices.Clone(p.relations),
		ObservedAt:      at,
	}
	// A relation that its definition does not admit from configuration is one the
	// source observes.
	for i, relation := range batch.RelationUpserts {
		definition, _ := p.catalog.Relation(relation.Definition)
		if slices.Contains(definition.BasisClasses, semreg.RelationConfiguration) {
			continue
		}
		binding := bindingOf(relation.From)
		batch.RelationUpserts[i].BasisClass = definition.BasisClasses[0]
		batch.RelationUpserts[i].Origin = semreg.OriginRef{
			OriginID: "origin:native", Kind: semreg.OriginNativeObservation, SourceID: &source, SourceEpochID: &epoch, BindingID: &binding, Evidence: plantEvidence("relation"),
		}
	}
	for _, resource := range batch.ResourceUpserts {
		id := resource.ResourceID
		batch.BindingUpserts = append(batch.BindingUpserts, semreg.NativeBinding{
			BindingID: bindingOf(id), NativeResource: plantEvidence("native:" + string(id))[0], State: semreg.BindingCurrent, Revision: "1",
		})
		batch.IdentityLinkUpserts = append(batch.IdentityLinkUpserts, semreg.IdentityLink{
			BindingID: bindingOf(id), State: semreg.LinkQualified, Basis: plantEvidence("link"), Revision: "1", Resource: &id,
		})
	}
	for i, name := range slices.Sorted(maps.Keys(p.facts)) {
		fact := p.facts[name]
		var binding semreg.NativeBindingID
		for _, dimension := range fact.key.Dimensions {
			if text := dimension.Value.Text; text != nil && p.kinds[*text] != "" {
				binding = bindingOf(semreg.ResourceID(*text))
			}
		}
		batch.FactUpserts = append(batch.FactUpserts, semreg.FactCandidate{
			CandidateID: semreg.CandidateID("candidate:site:" + strconv.Itoa(i)), Key: fact.key, Value: fact.value,
			Quality: semreg.Quality{
				Assertion: semreg.AssertionObserved, Qualification: semreg.QualificationQualified, Promotion: semreg.PromotionPromoted,
				Validity: semreg.ValidityGood, Availability: semreg.AvailabilityAvailable, Freshness: semreg.FreshnessFresh, Reasons: []semreg.DefinitionID{},
			},
			Times:           semreg.Times{ReceivedAt: at, EvaluatedAt: at},
			FreshnessPolicy: semreg.FreshnessPolicy{PolicyID: "policy:site", Version: "1.0.0", FreshForNS: "30000000000", RetainForNS: "120000000000", MaxWallUncertaintyNS: "0"},
			BindingID:       &binding, SourceEpochID: &epoch, DriverGeneration: &generation,
			Origin:   semreg.OriginRef{OriginID: "origin:native", Kind: semreg.OriginNativeObservation, SourceID: &source, SourceEpochID: &epoch, BindingID: &binding, Evidence: plantEvidence("fact")},
			Evidence: plantEvidence("fact"), Revision: "1",
		})
	}
	return batch
}

// TestTheLensesOfTheDriverFindTheDevicesOfAPublishedGraph runs a bridge with the
// lenses of the driver over a graph published through the SemReg host: the lens
// results, the snapshots of the cuts and the commits are those of the host.
func TestTheLensesOfTheDriverFindTheDevicesOfAPublishedGraph(t *testing.T) {
	p := newPlant(t)
	behindAnInverter(p)
	p.thermal(func(h *house) {
		h.pump("pump-a")
		h.generator("generator-a")
	})
	// The host accepts a component, as a pump is, only with its parent.
	for i := range p.resources {
		if p.resources[i].ResourceID == "pump-a" {
			p.resources[i].Anchor.Parent = ptrOf(semreg.ResourceID("generator-a"))
		}
	}
	p.add(gridID, "resource.grid_connection", "")
	p.set(gridID, "infrastructure.power.pcc", quantityOf("2500", 0, "unit.watt"))
	p.add(chargerID+"-station", "resource.charging_station", "")
	p.add(chargerID, "resource.evse", chargerID+"-station")
	p.set(chargerID, "evse.ac.total_active_power", quantityOf("11040", 0, "unit.watt"))
	// The host has no validator for the equipment pack.
	maps.DeleteFunc(p.facts, func(_ string, fact plantFact) bool { return fact.key.PackID == "helianthus.pack.equipment" })

	ctx := bounded(t)
	factory := &siteFactory{graph: p}
	config := host.Config{
		InstallationKey: "installation.synthetic", BridgeID: "bridge.synthetic", StateDir: t.TempDir(),
		Clock: hostClock{siteStart}, Calendar: ptrOf("UTC"),
	}
	for _, kind := range []driver.DriverKind{siteOwner, siteReader} {
		options, err := json.Marshal(kind)
		if err != nil {
			t.Fatal(err)
		}
		config.Instances = append(config.Instances, host.InstanceConfig{Kind: kind, Instance: driver.InstanceKey(kind), Enabled: true, Options: options})
	}
	site, err := host.Open(ctx, config, factory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = site.Close(context.Background()) })
	if err := site.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := site.WaitInitial(ctx); err != nil {
		t.Fatal(err)
	}
	factory.mu.Lock()
	reading, failed := factory.reading, factory.failed
	factory.mu.Unlock()
	if reading == nil || factory.owner == nil || failed != nil {
		t.Fatalf("the site has not published its graph: %v", failed)
	}

	f := newFixture(t)
	bridge, err := node.NewWith(deviceConfig(t, f.Dir, reading.SemanticInput()), f.Launcher)
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bridge.Stop(context.Background()) })
	// A resume of the host waits for the next commit, so the first read is the
	// capture alone.
	if err := bridge.InitializeFeed(ctx); err != nil {
		t.Fatal(err)
	}
	report := bridge.Report()
	devices := []string{chargerID, "generator-a", gridID, inverterID, packID, "pump-a"}
	if !slices.Equal(endpointIDs(report), devices) {
		t.Fatalf("endpoints %v, want %v; report %+v", endpointIDs(report), devices, report)
	}
	s := &heating{house: newHouse(), t: t, ctx: ctx, site: f.Site, bridge: bridge}
	_, s.pair = f.Commission(ctx)
	isListed(s, devices)
	s.expect(s.part(inverterID, solarpower.RoleElectricalSensor), clusterElecPwr, map[uint32]any{8: int64(-4200000)})
	s.expect(s.part(packID, batterystorage.RoleElectricalSensorDC), clusterElecPwr, map[uint32]any{8: int64(1500000)})
	s.expect(s.part(packID, batterystorage.RoleElectricalSensorAC), clusterElecPwr, map[uint32]any{8: int64(1550000)})
	s.expect(s.endpoint(gridID), clusterElecPwr, map[uint32]any{8: int64(2500000)})
	s.expect(s.part(chargerID, evse.RoleElectricalSensor), clusterElecPwr, map[uint32]any{8: int64(11040000)})
	s.expect(s.endpoint("pump-a"), clusterPump, map[uint32]any{0x13: int64(9100)})
	s.expect(s.part("generator-a", heatpump.RoleElectricalSensor), clusterElecPwr, map[uint32]any{8: int64(1500500)})

	// A retired device loses its endpoint with the refresh that reads the commit of
	// the host that retires it, and the other devices of that commit stay.
	at := semreg.TimePoint{UnixNanoseconds: semreg.Int64(strconv.FormatInt(siteStart.UnixNano(), 10)), ClockID: "clock.utc", UncertaintyNS: "0"}
	publish := func(batch semreg.PublicationBatch) node.Report {
		t.Helper()
		batch.ObservedAt = at
		factory.mu.Lock()
		err := factory.publish(ctx, batch)
		factory.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		report, err := bridge.Refresh(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	var pump semreg.Resource
	for _, resource := range p.resources {
		if resource.ResourceID == "pump-a" {
			pump = resource
		}
	}
	pump.State, pump.Revision = semreg.ResourceRetired, "2"
	retirement := semreg.PublicationBatch{ResourceUpserts: []semreg.Resource{pump}}
	// The facts of a retired resource are withdrawn with it.
	for _, fact := range hostBatch(p, p.resources).FactUpserts {
		if *fact.BindingID == "binding:pump-a" {
			retirement.FactWithdrawals = append(retirement.FactWithdrawals, fact.CandidateID)
		}
	}
	slices.Sort(retirement.FactWithdrawals)
	if want := slices.DeleteFunc(slices.Clone(devices), func(id string) bool { return id == "pump-a" }); !slices.Equal(endpointIDs(publish(retirement)), want) {
		t.Fatalf("endpoints after the retirement %v, want %v", endpointIDs(bridge.Report()), want)
	}
}
