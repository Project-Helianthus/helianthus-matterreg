package node_test

import (
	"context"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"thingfabric.dev/go-fabric/cluster/spec"
	descriptordef "thingfabric.dev/go-fabric/cluster/spec/descriptor"
	"thingfabric.dev/go-fabric/cluster/spec/electricalenergymeasurement"
	"thingfabric.dev/go-fabric/cluster/spec/electricalpowermeasurement"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/fabrictest"

	"github.com/Project-Helianthus/helianthus-matterreg/node"
	"github.com/Project-Helianthus/helianthus-matterreg/node/nodetest"
	"github.com/Project-Helianthus/helianthus-matterreg/publication"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters"
	eemtable "github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/electricalenergymeasurement"
	epmtable "github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/electricalpowermeasurement"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/powersource"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/powertopology"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/solarpower"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

const (
	inverterKind    = "resource.inverter"
	liveElement     = "synthetic.inverter.live"
	aggregatorEP    = 1
	clusterElecPwr  = 0x0090
	clusterElecEnrg = 0x0091
	clusterPowerTop = 0x009C
	clusterPowerSrc = 0x002F
)

// shippedInverter is the Solar Power profile the repository ships, built from
// its profile package without any change.
func shippedInverter() composition.Profile {
	return composition.Profile{Kind: inverterKind, Attributes: solarpower.Rows(), Parts: solarpower.Parts()}
}

// unsourcedInverter has the geometry of the shipped inverter and no source for
// any mandatory value, as a profile has whose target maps nothing.
func unsourcedInverter() composition.Profile {
	attributes := []string{"Voltage", "ActiveCurrent"}
	part := func(role string, deviceType uint32, tagged bool, mounted ...partrows.Cluster) composition.PartSpec {
		servers := []uint32{0x001D}
		var tables []clusters.Table
		for _, cluster := range mounted {
			servers, tables = append(servers, cluster.Table.ClusterID), append(tables, cluster.Table)
		}
		rows := partrows.Descriptor(role, deviceType, 1, servers, tagged, nil)
		for _, cluster := range mounted {
			rows = append(rows, cluster.Rows(role)...)
		}
		return composition.PartSpec{Role: role, DeviceTypeID: deviceType, Revision: 1, Count: 1, Attributes: rows, Servers: partrows.Servers(tables...)}
	}
	const open = "the target maps no feature"
	return composition.Profile{Kind: inverterKind, Attributes: solarpower.Rows(), Parts: []composition.PartSpec{
		part(solarpower.RolePowerSource, 0x0011, true, partrows.Cluster{Table: powersource.Table(), Features: []string{"WIRED"}}),
		part(solarpower.RoleElectricalSensor, 0x0510, false,
			partrows.Cluster{Table: epmtable.Table(), FeatureChoice: open, Attributes: attributes},
			partrows.Cluster{Table: eemtable.Table(), FeatureChoice: open}, partrows.Cluster{Table: powertopology.Table(), FeatureChoice: open}),
	}}
}

type managed struct {
	t        *testing.T
	site     *fabrictest.Site
	launcher *nodetest.SiteLauncher
	dir      string
	profiles []composition.Profile
	bridge   *node.Bridge
}

// newManaged runs the ordinary untagged node on the loopback interface with the
// given profiles and one admitted live element.
func newManaged(t *testing.T, profiles ...composition.Profile) *managed {
	t.Helper()
	site := fabrictest.NewSite(t, fabrictest.Options{Loopback: true})
	return &managed{t: t, site: site, launcher: &nodetest.SiteLauncher{Site: site}, dir: t.TempDir(), profiles: profiles}
}

func (m *managed) start(ctx context.Context) {
	m.t.Helper()
	cfg := nodetest.Config(m.dir)
	cfg.Profiles = m.profiles
	cfg.Roster = []publication.Row{{Element: liveElement, Kind: "attribute", Disposition: publication.Transformed}}
	bridge, err := node.NewWith(cfg, m.launcher)
	if err != nil {
		m.t.Fatal(err)
	}
	if err := bridge.Start(ctx); err != nil {
		m.t.Fatal(err)
	}
	m.bridge = bridge
}

func (m *managed) apply(ctx context.Context, id, kind string) node.Report {
	m.t.Helper()
	report, err := m.bridge.Apply(ctx, []node.Resource{{ID: id, Kind: kind, Elements: []string{liveElement}}})
	if err != nil {
		m.t.Fatalf("apply: %v", err)
	}
	return report
}

// expectedMissing is read from the rows: every mandatory row with no
// source that the node reports by name (global attributes and the Descriptor rows
// other than the tag list are supplied by the SDK).
func expectedMissing(p composition.Profile) []string {
	var out []string
	for _, part := range p.Parts {
		for _, r := range part.Attributes {
			global := r.AttributeID == 0xFFFD || (r.AttributeID >= 0xFFF8 && r.AttributeID < 0xFFFC)
			supplied := r.ClusterID == 0x001D && r.AttributeID != 0x0004
			if r.Origin == composition.OriginMissing && r.Mandatory && !supplied && !global {
				out = append(out, part.Role+":"+r.ReportName())
			}
		}
	}
	sort.Strings(out)
	return out
}

func sorted(in []string) []string {
	out := slices.Clone(in)
	sort.Strings(out)
	return out
}

// geometryProblems reports each mandatory nested device type the requirements
// tree names that the parts do not supply in its multiplicity, and each row
// that is not held by the part it belongs to.
func geometryProblems(requirements []partrows.Requirement, parts []composition.PartSpec) []string {
	var problems []string
	for _, req := range requirements {
		if req.Element != "device_type" || req.Conformance != "M" {
			continue
		}
		count := 0
		for _, part := range parts {
			if part.DeviceTypeID == req.ID {
				count += max(part.Count, 1)
			}
		}
		if count < max(req.Min, 1) {
			problems = append(problems, "missing part "+req.Name)
		}
	}
	for _, part := range parts {
		for _, r := range part.Attributes {
			if r.PartKey != part.Role {
				problems = append(problems, "row "+r.ReportName()+" of part "+r.PartKey+" sits in "+part.Role)
			}
		}
	}
	return problems
}

// synthetic returns a copy of the profile in which the rows the target
// leaves without a source are given test-only declared values of a type the
// node converts, so that what the SDK still refuses is visible. The values are
// fixtures; they are not shipped and not a source.
func synthetic(p composition.Profile) composition.Profile {
	type fix struct {
		typ   string
		value any
	}
	table := map[[2]uint32]fix{
		{clusterPowerSrc, 0}: {"enum8", 1}, {clusterPowerSrc, 1}: {"uint8", 0}, {clusterPowerSrc, 5}: {"enum8", 0},
		{clusterElecPwr, 0}: {"enum8", 1}, {clusterElecPwr, 1}: {"uint8", 1}, {clusterElecPwr, 4}: {"int64", 230000},
		{clusterElecPwr, 5}: {"int64", 1000}, {clusterElecPwr, 8}: {"int64", 1000},
		{clusterElecPwr, 0xFFFC}: {"bitmap32", 2}, {clusterElecEnrg, 0xFFFC}: {"bitmap32", 6}, {clusterPowerTop, 0xFFFC}: {"bitmap32", 1},
	}
	out := p
	out.Parts = nil
	for _, part := range p.Parts {
		var rows []composition.AttributeRow
		for _, r := range part.Attributes {
			if r.Origin != composition.OriginMissing {
				rows = append(rows, r)
				continue
			}
			f, ok := table[[2]uint32{r.ClusterID, r.AttributeID}]
			if !ok || r.Field != "" {
				continue
			}
			r.MatterType, r.Origin, r.Declared = f.typ, composition.OriginDeclared, f.value
			rows = append(rows, r)
		}
		part.Attributes = rows
		out.Parts = append(out.Parts, part)
	}
	return out
}

// TestManagedFullProfileComposition runs the ordinary untagged node on the
// loopback interface with the geometry of the Solar Power profile. What the node
// and the SDK do with a row that has no source or sits at another part is proven
// here; the values of the shipped profile are proven in the electrical test.
func TestManagedFullProfileComposition(t *testing.T) {
	t.Run("an inverter without sources has no endpoint and no part over CASE, before and after a restart", func(t *testing.T) {
		m := newManaged(t, unsourcedInverter())
		ctx := nodetest.Bounded(t)
		m.start(ctx)
		want := expectedMissing(unsourcedInverter())
		if len(want) == 0 {
			t.Fatal("the inverter without sources has no missing mandatory row")
		}
		check := func(report node.Report) {
			t.Helper()
			if len(report.Endpoints) != 0 || len(m.bridge.Numbers()) != 0 {
				t.Fatalf("endpoints %+v numbers %v", report.Endpoints, m.bridge.Numbers())
			}
			if len(report.Refused) != 1 || report.Refused[0].ResourceID != "inv-a" || !slices.Equal(sorted(report.Refused[0].Missing), want) {
				t.Fatalf("refused %+v\nwant missing %v", report.Refused, want)
			}
		}
		check(m.apply(ctx, "inv-a", inverterKind))
		dev, err := m.launcher.Last()
		if err != nil {
			t.Fatal(err)
		}
		pair, err := m.site.AddController(fabrictest.ControllerOptions{}).Commission(ctx, dev, fabrictest.CommissionOptions{})
		if err != nil {
			t.Fatalf("commission: %v", err)
		}
		if !dev.Addr().IP.IsLoopback() {
			t.Fatalf("device address %v is not on the loopback interface", dev.Addr())
		}
		if parts := nodetest.Descriptor(ctx, t, m.site, pair, aggregatorEP).PartsList; len(parts) != 0 {
			t.Fatalf("Aggregator PartsList %v", parts)
		}
		if err := m.bridge.Stop(ctx); err != nil {
			t.Fatal(err)
		}
		m.start(ctx)
		check(m.apply(ctx, "inv-a", inverterKind))
		if parts := nodetest.Descriptor(ctx, t, m.site, pair, aggregatorEP).PartsList; len(parts) != 0 {
			t.Fatalf("Aggregator PartsList after restart %v", parts)
		}
	})

	t.Run("the shipped geometry holds both mandatory parts, each row at its own part", func(t *testing.T) {
		p := shippedInverter()
		if problems := geometryProblems(solarpower.Requirements(), p.Parts); len(problems) != 0 {
			t.Fatalf("shipped geometry %v", problems)
		}
		roles := map[string]uint32{}
		for _, part := range p.Parts {
			roles[part.Role] = part.DeviceTypeID
		}
		if len(roles) != 3 || roles[solarpower.RolePowerSource] != 0x0011 || roles[solarpower.RoleElectricalSensor] != 0x0510 || roles[solarpower.RoleDirectCurrent] != 0x0510 {
			t.Fatalf("roles %v", roles)
		}
	})

	t.Run("an absent required part and a flat-only profile are not complete", func(t *testing.T) {
		p := shippedInverter()
		absent := slices.Clone(p.Parts[:1])
		if problems := geometryProblems(solarpower.Requirements(), absent); !slices.Equal(problems, []string{"missing part Electrical Sensor"}) {
			t.Fatalf("absent part %v", problems)
		}
		if problems := geometryProblems(solarpower.Requirements(), nil); len(problems) != 2 {
			t.Fatalf("flat-only %v", problems)
		}
	})

	t.Run("a part row at the wrong location is refused by the SDK on the real node", func(t *testing.T) {
		good := synthetic(unsourcedInverter())
		good.Kind = "resource.synthetic.located"
		moved := synthetic(unsourcedInverter())
		moved.Kind = "resource.synthetic.moved"
		moved.Parts = slices.Clone(moved.Parts)
		moved.Parts[0].Attributes = append(slices.Clone(moved.Parts[0].Attributes), moved.Parts[1].Attributes...)
		moved.Parts[1].Attributes = nil
		if problems := geometryProblems(solarpower.Requirements(), moved.Parts); len(problems) == 0 {
			t.Fatal("the geometry check missed the moved rows")
		}
		m := newManaged(t, good, moved)
		ctx := nodetest.Bounded(t)
		m.start(ctx)
		report, err := m.bridge.Apply(ctx, []node.Resource{
			{ID: "inv-good", Kind: good.Kind, Elements: []string{liveElement}},
			{ID: "inv-moved", Kind: moved.Kind, Elements: []string{liveElement}},
		})
		if err != nil {
			t.Fatal(err)
		}
		reasons := map[string]string{}
		for _, r := range report.Refused {
			reasons[r.ResourceID] = r.Reason
		}
		if !strings.Contains(reasons["inv-moved"], "PowerSource has no server cluster requirement for cluster 0x0090") {
			t.Fatalf("moved reasons %v", reasons)
		}
		if reason := reasons["inv-good"]; !strings.Contains(reason, "Accuracy") || strings.Contains(reason, "no server cluster requirement") {
			t.Fatalf("with the rows in place the SDK still lacks only Accuracy; got %q", reason)
		}
	})
}

const (
	factMode      = "synthetic.mode"
	factPower     = "synthetic.power"
	factMaximum   = "synthetic.maximum"
	factEnergy    = "synthetic.energy"
	modeNamespace = "synthetic.mode.kind"
)

func accuracyValue(measurement string) map[string]any {
	return map[string]any{
		"MeasurementType": measurement, "Measured": true, "MinMeasuredValue": 0, "MaxMeasuredValue": 1000,
		"AccuracyRanges": []any{map[string]any{"RangeMin": 0, "RangeMax": 1000, "PercentMax": 100}},
	}
}

// sourced completes the inverter without sources with test-only sources: the device
// types, servers and revisions stay the shipped ones; the power mode, the power,
// the accuracy list and the exported energy are fed by synthetic facts and every
// other mandatory attribute is declared.
func sourced() composition.Profile {
	declared := map[[2]uint32]any{
		{0x001D, 4}:               []any{map[string]any{"MfgCode": nil, "NamespaceId": 7, "Tag": 1}},
		{clusterPowerSrc, 0}:      1,
		{clusterPowerSrc, 1}:      0,
		{clusterPowerSrc, 2}:      "synthetic",
		{clusterPowerSrc, 5}:      "Ac",
		{clusterPowerSrc, 0x1F}:   []any{},
		{clusterElecPwr, 1}:       1,
		{clusterElecPwr, 4}:       230000,
		{clusterElecPwr, 5}:       1000,
		{clusterElecPwr, 0xFFFC}:  2,
		{clusterElecEnrg, 0}:      accuracyValue("ElectricalEnergy"),
		{clusterElecEnrg, 0xFFFC}: 6,
		{clusterPowerTop, 0xFFFC}: 1,
	}
	feed := func(r composition.AttributeRow, element, encoder string) composition.AttributeRow {
		r.Origin, r.Element, r.Encoder = composition.OriginSemreg, element, encoder
		return r
	}
	p := unsourcedInverter()
	for i, part := range p.Parts {
		var rows []composition.AttributeRow
		for _, r := range part.Attributes {
			if r.Field != "" {
				continue
			}
			at := [2]uint32{r.ClusterID, r.AttributeID}
			switch value, ok := declared[at]; {
			case r.Origin != composition.OriginMissing:
			case ok:
				r.Origin, r.Declared = composition.OriginDeclared, value
			case at == [2]uint32{clusterElecPwr, 0}:
				r = feed(r, factMode, "symbol_to_enum")
				r.Symbols = map[string]uint64{modeNamespace + ".direct": 1, modeNamespace + ".alternating": 2}
			case at == [2]uint32{clusterElecPwr, 2}:
				r.Origin = composition.OriginFields
				member := func(field string, value any) {
					m := r
					m.Field, m.Origin, m.Declared = field, composition.OriginDeclared, value
					rows = append(rows, m)
				}
				member("[0].MeasurementType", "ActivePower")
				member("[0].Measured", true)
				member("[0].MinMeasuredValue", 0)
				member("[0].AccuracyRanges[0].RangeMin", 0)
				member("[0].AccuracyRanges[0].PercentMax", 100)
				for _, field := range []string{"[0].MaxMeasuredValue", "[0].AccuracyRanges[0].RangeMax"} {
					m := feed(r, factMaximum, "watt_to_milliwatt")
					m.Field = field
					rows = append(rows, m)
				}
			case at == [2]uint32{clusterElecPwr, 8}:
				r = feed(r, factPower, "watt_to_milliwatt")
			}
			rows = append(rows, r)
		}
		if part.Role == solarpower.RoleElectricalSensor {
			energy := composition.AttributeRow{
				PartKey: part.Role, ClusterID: clusterElecEnrg, ClusterName: "Electrical Energy Measurement", AttributeID: 2,
				Name: "CumulativeEnergyExported", MatterType: "EnergyMeasurementStruct", Mandatory: true, Nullable: true, Origin: composition.OriginFields,
			}
			member := feed(energy, factEnergy, "joule_to_milliwatt_hour")
			member.Field, member.Nullable = "Energy", false
			rows = append(rows, energy, member)
		}
		p.Parts[i].Attributes = rows
	}
	return p
}

func amount(coefficient string, exponent10 int32, unit semreg.DefinitionID) *semreg.Value {
	return &semreg.Value{Kind: semreg.ValueQuantity, Quantity: &semreg.Quantity{
		Number: semreg.Decimal{Coefficient: coefficient, Exponent10: exponent10}, Unit: unit,
	}}
}

func mode(token string, known bool) *semreg.Value {
	return &semreg.Value{Kind: semreg.ValueSymbol, Symbol: &semreg.Symbol{Namespace: modeNamespace, Token: token, Known: known}}
}

// readModel reads one attribute and decodes it by the SDK's data model.
func readModel(ctx context.Context, t *testing.T, site *fabrictest.Site, pair *fabrictest.Pair, ep uint16, cluster, attr uint32) any {
	t.Helper()
	n, err := pair.Node()
	if err != nil {
		t.Fatal(err)
	}
	var out any
	err = site.Run(ctx, func(ctx context.Context) error {
		rep, err := n.Read(ctx, client.ReadRequest{Attributes: []client.AttributePath{client.AttributeAt(ep, cluster, attr)}})
		if err != nil {
			return err
		}
		if len(rep.Attributes) != 1 {
			return client.ErrNoValue
		}
		out, err = spec.DecodeAttribute(spec.Lookup(cluster), attr, rep.Attributes[0].Value)
		return err
	})
	if err != nil {
		t.Fatalf("read %d/0x%04X/0x%04X: %v", ep, cluster, attr, err)
	}
	return out
}

// TestSyntheticProfileServesAListAStructureAnEnumerationAndNull feeds a complete
// synthetic inverter from facts and reads each value shape over CASE.
func TestSyntheticProfileServesAListAStructureAnEnumerationAndNull(t *testing.T) {
	f := newFixture(t)
	ctx := bounded(t)
	input := newRelationInput()
	inverter := func(id string, power, mode, maximum, energy *semreg.Value) nodetest.Item {
		return nodetest.Item{ID: id, Kind: inverterKind, Facts: []nodetest.Fact{
			{Element: factPower, Value: power}, {Element: factMode, Value: mode},
			{Element: factMaximum, Value: maximum}, {Element: factEnergy, Value: energy},
		}}
	}
	five, hour := amount("5000", 0, "unit.watt"), amount("36", 5, "unit.joule")
	unstated := inverter("inv-unstated", nil, nil, five, hour)
	absent := inverter("inv-absent", nil, mode("alternating", true), five, hour)
	absent.Facts = absent.Facts[1:]
	input.Publish([]nodetest.Item{inverter("inv-a", nil, mode("alternating", true), five, hour), unstated, absent}, nil)

	cfg := nodetest.Config(f.Dir)
	cfg.Input, cfg.Profiles, cfg.Roster = input, []composition.Profile{sourced()}, nil
	for _, element := range []string{factEnergy, factMaximum, factMode, factPower} {
		cfg.Roster = append(cfg.Roster, publication.Row{Element: element, Kind: "attribute", Disposition: publication.Transformed})
	}
	bridge, err := node.NewWith(cfg, f.Launcher)
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.Start(ctx); err != nil {
		t.Fatal(err)
	}
	report, err := bridge.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	missing := map[string][]string{}
	for _, refusal := range report.Refused {
		missing[refusal.ResourceID] = refusal.Missing
	}
	const sensor = solarpower.RoleElectricalSensor + ":Electrical Power Measurement."
	if want := map[string][]string{"inv-unstated": {sensor + "PowerMode"}, "inv-absent": {sensor + "ActivePower"}}; !reflect.DeepEqual(missing, want) {
		t.Fatalf("refused %+v, want missing %v", report.Refused, want)
	}
	if len(report.Endpoints) != 1 || len(report.Values) != 0 {
		t.Fatalf("endpoints %+v value refusals %+v", report.Endpoints, report.Values)
	}

	_, pair := f.Commission(ctx)
	numbers := bridge.Numbers()
	at := numbers[node.PartKey("inv-a", solarpower.RoleElectricalSensor).String()]
	source := numbers[node.PartKey("inv-a", solarpower.RolePowerSource).String()]
	if at == 0 || source == 0 {
		t.Fatalf("part numbers %v", numbers)
	}
	percent := uint16(100)
	accuracy := func(maximum int64) any {
		return spec.List[electricalpowermeasurement.MeasurementAccuracyStruct]{{
			MeasurementType: electricalpowermeasurement.MeasurementTypeActivePower, Measured: true, MaxMeasuredValue: maximum,
			AccuracyRanges: []electricalpowermeasurement.MeasurementAccuracyRangeStruct{{RangeMax: maximum, PercentMax: &percent}},
		}}
	}
	check := func(when string, list, structure, enumeration, power any) {
		t.Helper()
		for _, c := range []struct {
			shape         string
			cluster, attr uint32
			want          any
		}{
			{"list", clusterElecPwr, 2, list}, {"structure", clusterElecEnrg, 2, structure},
			{"enumeration", clusterElecPwr, 0, enumeration}, {"power", clusterElecPwr, 8, power},
		} {
			if got := readModel(ctx, t, f.Site, pair, at, c.cluster, c.attr); !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s: %s reads %#v, want %#v", when, c.shape, got, c.want)
			}
		}
	}
	energy := func(mwh int64) any { return electricalenergymeasurement.EnergyMeasurementStruct{Energy: mwh} }
	check("composed", accuracy(5000000), energy(1000000), uint64(2), nil)
	tags := nodetest.Descriptor(ctx, t, f.Site, pair, source).TagList
	if want := []descriptordef.Semtag{{MfgCode: spec.NullOf[uint16](), NamespaceId: 7, Tag: 1}}; !reflect.DeepEqual([]descriptordef.Semtag(tags), want) {
		t.Errorf("tag list %#v, want %#v", tags, want)
	}

	input.Publish([]nodetest.Item{inverter("inv-a", amount("12345", -1, "unit.watt"), mode("direct", true), amount("6", 3, "unit.watt"), nil)}, nil)
	if report, err = bridge.Refresh(ctx); err != nil || len(report.Refused) != 0 || len(report.Values) != 0 {
		t.Fatalf("second refresh: %v, %+v", err, report)
	}
	check("changed", accuracy(6000000), nil, uint64(1), int64(1234500))

	input.Publish([]nodetest.Item{inverter("inv-a", amount("1", -4, "unit.watt"), mode("other", true), nil, hour)}, nil)
	if report, err = bridge.Refresh(ctx); err != nil || len(report.Refused) != 0 || len(report.Endpoints) != 1 {
		t.Fatalf("third refresh: %v, %+v", err, report)
	}
	reasons := map[string]string{}
	for _, refused := range report.Values {
		reasons[refused.Row] = refused.Reason
	}
	if want := map[string]string{
		sensor + "ActivePower": node.ErrInexact.Error(), sensor + "PowerMode": node.ErrNoSymbol.Error() + ": " + modeNamespace + ".other",
	}; !reflect.DeepEqual(reasons, want) {
		t.Errorf("value refusals %v, want %v", reasons, want)
	}
	check("without usable values", accuracy(6000000), energy(1000000), uint64(1), nil)
}
