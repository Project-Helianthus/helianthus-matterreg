package node

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	"thingfabric.dev/go-fabric/cluster/spec"
	descriptordef "thingfabric.dev/go-fabric/cluster/spec/descriptor"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/endpoint"
	gfnode "thingfabric.dev/go-fabric/node"

	"github.com/Project-Helianthus/helianthus-matterreg/publication"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// Running is a started go-fabric node and the call that stops it.
type Running interface {
	Node() *gfnode.Node
	Stop(context.Context) error
}

// Launcher builds and starts a go-fabric node from a node configuration.
type Launcher interface {
	Launch(context.Context, gfnode.Config) (Running, error)
}

type sdkLauncher struct{}

type sdkRunning struct{ n *gfnode.Node }

func (sdkLauncher) Launch(ctx context.Context, cfg gfnode.Config) (Running, error) {
	n, err := gfnode.New(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := n.Start(ctx); err != nil {
		_ = n.Stop(context.WithoutCancel(ctx))
		return nil, err
	}
	return sdkRunning{n}, nil
}

func (r sdkRunning) Node() *gfnode.Node { return r.n }

func (r sdkRunning) Stop(ctx context.Context) error { return r.n.Stop(ctx) }

// Class orders previously unseen resources: equipment and function resources
// come before component resources.
type Class int

// Resource classes.
const (
	ClassEquipmentFunction Class = iota
	ClassComponent
)

// Resource is one live SemReg resource handed to Apply: the catalog elements
// it carries, the relation keys it was composed from and the encoded value of
// each served attribute.
//
// Contained lists the resources whose facts it carries because it contains them
// or a relation its profile names leads to them. Absent names the rows no fact
// states although the resource carries the row's element. ValueRefusals names
// the values that were not encoded.
type Resource struct {
	ID           string
	Kind         string
	Class        Class
	Depth        int
	Elements     []string
	RelationKeys []string
	Values       map[Selector]Value

	Contained     []string
	Absent        map[Selector]struct{}
	ValueRefusals []ValueRefusal

	facts facts
	// asset is the asset whose snapshot holds the resource, empty for a resource
	// that was not read from a lens.
	asset semreg.AssetID
	// unrelated says that the configured lens does not reach the resource from
	// its roots. A new endpoint of such a resource is added after the others.
	unrelated bool
	// conditional holds, for the rows with conditions, the value that one which
	// holds gives, or nil where that cannot be told.
	conditional map[Selector]*Value
	// profile is the profile of the kind with its repeated parts, nil for a
	// resource that was not read from a lens.
	profile *composition.Profile
	// measured holds the Measured parts by role; nil before they are read.
	measured map[string]presence
	// beside says that a published fact has given one of its other parts a value and
	// that a published fact has fed one of them in every cut of its asset since.
	beside bool
}

// PartReport is the report of one protocol part.
type PartReport struct {
	OwnerResourceID string
	Role            string
	Key             string
	DeviceType      uint32
	Rows            []string
}

// EndpointReport is the composition record of one endpoint. ResourceIDs starts
// with the resource the endpoint stands for; the other resources whose facts it
// carries follow.
type EndpointReport struct {
	ResourceIDs  []string
	RelationKeys []string
	Kind         string
	DeviceType   uint32
	Elements     []string
	Parts        []PartReport
}

// Refusal names a resource that has no endpoint and why. Missing lists the
// mandatory rows that have neither a transformed element nor a declared value.
type Refusal struct {
	ResourceID string
	Reason     string
	Missing    []string
}

// ValueRefusal names a fact value that is not served and why. The attribute is
// treated as one whose fact has no usable value.
type ValueRefusal struct {
	ResourceID string
	Row        string
	Element    string
	Reason     string
}

// Report is the outcome of the last Apply.
type Report struct {
	Endpoints []EndpointReport
	Withheld  []publication.Withholding
	Refused   []Refusal
	Values    []ValueRefusal
}

// Errors of the bridge lifecycle.
var (
	ErrStarted    = errors.New("node: bridge is already started")
	ErrNotStarted = errors.New("node: bridge is not started")
	ErrDuplicate  = errors.New("node: resource id is listed twice")
)

type entry struct {
	mount    *Mount
	rows     *partRows
	resource Resource
	shape    string
	applied  map[Selector]any
	numbered bool
}

// Bridge is one bridge node over a store directory.
type Bridge struct {
	cfg      Config
	profiles map[string]composition.Profile
	rule     *publication.Rule
	launcher Launcher

	mu      sync.Mutex
	running Running
	node    *gfnode.Node
	mounted map[string]*entry
	// measured holds the Measured parts whose measurement has begun, also after its
	// end, and those of a resource whose other parts have had a value, while their
	// resource is there in its asset or a cut leaves that asset out.
	measured map[measuredPart]presence
	report   Report

	cursor     driver.Cursor
	haveCursor bool

	operations driver.ScopedOperations
}

// SetOperations gives the bridge the scoped operations of the session whose
// SemanticInput the configuration carries. Endpoints composed afterwards
// dispatch their mapped writes and commands through them; without them a mapped
// write or command dispatches nothing and is refused.
func (b *Bridge) SetOperations(operations driver.ScopedOperations) {
	b.mu.Lock()
	b.operations = operations
	b.mu.Unlock()
}

// New validates cfg. It starts nothing.
func New(cfg Config) (*Bridge, error) { return NewWith(cfg, nil) }

// NewWith is New with the launcher that starts the SDK node; nil starts the
// SDK node directly.
func NewWith(cfg Config, launcher Launcher) (*Bridge, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	index, err := cfg.profileIndex()
	if err != nil {
		return nil, err
	}
	rule, err := publication.NewRule(cfg.Roster)
	if err != nil {
		return nil, err
	}
	if launcher == nil {
		launcher = sdkLauncher{}
	}
	return &Bridge{cfg: cfg, profiles: index, rule: rule, launcher: launcher, mounted: map[string]*entry{}}, nil
}

func (b *Bridge) nodeConfig() gfnode.Config {
	return gfnode.Config{
		Network:            gfnode.Network{Listen: b.cfg.Listen, MDNS: b.cfg.MDNS},
		Commissioning:      b.cfg.Commissioning,
		ProductDescription: b.cfg.ProductDescription,
		BasicInformation:   b.cfg.BasicInformation,
		Store:              gfnode.Store{Path: b.cfg.storePath()},
	}
}

// Start opens the store inside the store directory and starts the node. The
// attestation stays at the SDK's zero value, its test chain.
func (b *Bridge) Start(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.running != nil {
		return ErrStarted
	}
	if err := ensureDir(b.cfg.StoreDir); err != nil {
		return err
	}
	running, err := b.launcher.Launch(ctx, b.nodeConfig())
	if err != nil {
		return err
	}
	b.running, b.node = running, running.Node()
	b.mounted, b.measured = map[string]*entry{}, nil
	b.cursor, b.haveCursor = driver.Cursor{}, false
	return nil
}

// Stop stops the node. The store keeps the fabrics and the endpoint numbers.
func (b *Bridge) Stop(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.running == nil {
		return nil
	}
	if err := b.running.Stop(ctx); err != nil {
		return err
	}
	b.running, b.node, b.mounted, b.measured = nil, nil, map[string]*entry{}, nil
	b.cursor, b.haveCursor = driver.Cursor{}, false
	return nil
}

// Node returns the running SDK node, nil before Start.
func (b *Bridge) Node() *gfnode.Node {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.node
}

// Numbers returns the endpoint number of every assembled endpoint by stable
// key, the roots and the protocol parts alike.
func (b *Bridge) Numbers() map[string]uint16 {
	b.mu.Lock()
	n := b.node
	b.mu.Unlock()
	return numbersOf(n)
}

func numbersOf(n *gfnode.Node) map[string]uint16 {
	out := map[string]uint16{}
	if n == nil {
		return out
	}
	if topology := n.Bridge().Topology(); topology != nil {
		for _, ep := range topology.Endpoints {
			if ep != nil && ep.SourceKey != nil {
				out[ep.SourceKey.String()] = ep.ID
			}
		}
	}
	return out
}

// Report returns the outcome of the last Apply.
func (b *Bridge) Report() Report {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.report
}

// plan is one endpoint to serve. values holds the SDK Go value of every dynamic
// row, nil for null.
type plan struct {
	resource Resource
	rows     *partRows
	values   map[Selector]any
	shape    string
	commands map[Selector][]composition.CommandRow
}

func (p plan) initial() map[Selector]Value {
	out := make(map[Selector]Value, len(p.values))
	for selector, value := range p.values {
		if value == nil {
			out[selector] = Value{Null: true}
		} else {
			out[selector] = Value{Value: typed{value}}
		}
	}
	return out
}

// taggedMount is a mount whose Descriptors serve the semantic tags of the rows.
type taggedMount struct {
	*Mount
	rows *partRows
}

// Spec implements the SDK's node.Endpoint.
func (m taggedMount) Spec() endpoint.Spec {
	out := m.Mount.Spec()
	setTags(&out, m.rows)
	return out
}

func setTags(out *endpoint.Spec, rows *partRows) {
	out.Tags = rows.Tags
	for i, child := range rows.Children {
		setTags(&out.Parts[i], child)
	}
}

// Apply brings the endpoints to the given live resources. A resource that
// leaves is removed and its number stays reserved; a resource that returns
// gets its number back. A changed value of a served attribute is set on its
// server, which the SDK reports to subscribers; an unchanged value is not set.
func (b *Bridge) Apply(ctx context.Context, resources []Resource) (Report, error) {
	return b.apply(ctx, resources, driver.SemanticCut{})
}

// apply is Apply for the resources of one cut. The snapshots of that cut tell
// which source paths have ended, and with its completeness which assets it leaves
// out.
func (b *Bridge) apply(ctx context.Context, resources []Resource, cut driver.SemanticCut) (Report, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.running == nil {
		return Report{}, ErrNotStarted
	}
	seen := map[string]struct{}{}
	live := []publication.Live{}
	for _, r := range resources {
		if _, ok := seen[r.ID]; ok {
			return Report{}, fmt.Errorf("%w: %q", ErrDuplicate, r.ID)
		}
		seen[r.ID] = struct{}{}
		for _, element := range r.Elements {
			live = append(live, publication.Live{ResourceID: r.ID, Element: element})
		}
	}
	decision := b.rule.Decide(live)
	report := Report{Withheld: decision.Withheld}
	admitted := admittedOf(decision)
	plans := map[string]plan{}
	kept := map[measuredPart]presence{}
	ordered := append([]Resource(nil), resources...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	for _, r := range ordered {
		set, ok := admitted[r.ID]
		report.Values = append(report.Values, b.measure(&r, set, cut.Snapshots, kept)...)
		if !ok && !r.isMeasured() {
			continue
		}
		for _, refused := range r.ValueRefusals {
			if _, ok := set[refused.Element]; ok {
				report.Values = append(report.Values, refused)
			}
		}
		p, refusal := b.plan(r, set, &report)
		if refusal != nil {
			report.Refused = append(report.Refused, *refusal)
			continue
		}
		plans[r.ID] = p
	}
	for part, was := range b.measured {
		if part.omitted(cut) {
			kept[part] = was
		}
	}
	numberEndpoints(plans)
	agg := b.node.Aggregator()
	if err := b.reconcile(ctx, agg, plans, &report); err != nil {
		b.report = report
		return report, err
	}
	for _, p := range plans {
		p.resource.keepBeside(kept)
	}
	b.measured = kept
	b.updateValues(plans, &report)
	b.updateNumbers(&report)
	b.finish(&report)
	b.report = report
	return report, nil
}

// admittedOf returns the published elements of each published resource.
func admittedOf(decision publication.Decision) map[string]map[string]struct{} {
	admitted := map[string]map[string]struct{}{}
	for _, published := range decision.Published {
		set := map[string]struct{}{}
		for _, element := range published.Elements {
			set[element] = struct{}{}
		}
		admitted[published.ID] = set
	}
	return admitted
}

func (b *Bridge) plan(r Resource, admitted map[string]struct{}, report *Report) (plan, *Refusal) {
	return b.planFrom(r, admitted, b.lastOf(r), report)
}

// lastOf returns the values the endpoint of the resource served last. A resource
// with Measured parts takes none from the endpoint of another asset.
func (b *Bridge) lastOf(r Resource) map[Selector]any {
	mounted, ok := b.mounted[r.ID]
	if !ok || mounted.resource.Kind != r.Kind || len(r.measured) > 0 && mounted.resource.asset != r.asset {
		return nil
	}
	return mounted.applied
}

// profileOf returns the profile of the resource, with its repeated parts where it
// was read from a lens.
func (b *Bridge) profileOf(r Resource) (composition.Profile, bool) {
	profile, ok := b.profiles[r.Kind]
	if ok && r.profile != nil {
		profile = *r.profile
	}
	return profile, ok
}

// measure reads the Measured parts of a resource and adds those that have begun to
// kept. The bridge keeps them once the endpoints have them.
func (b *Bridge) measure(r *Resource, admitted map[string]struct{}, snapshots []semreg.Snapshot, kept map[measuredPart]presence) []ValueRefusal {
	profile, _ := b.profileOf(*r)
	refused := r.measure(profile, admitted, func(role string) presence { return b.measured[r.partOf(role)] }, snapshots)
	for role, now := range r.measured {
		r.beside = r.beside || b.measured[r.partOf(role)].beside
		if now.begun {
			now.beside = false
			kept[r.partOf(role)] = now
		}
	}
	return refused
}

func (r *Resource) partOf(role string) measuredPart {
	return measuredPart{asset: r.asset, resource: r.ID, kind: r.Kind, role: role}
}

// keepBeside adds beside of a resource that has its endpoint to kept, also where no
// measurement has begun.
func (r *Resource) keepBeside(kept map[measuredPart]presence) {
	if !r.beside {
		return
	}
	for role, now := range r.measured {
		now.beside = true
		kept[r.partOf(role)] = now
	}
}

// planFrom plans the endpoint of one resource. last holds the values served
// last, for the rows whose fact has no usable value now.
func (b *Bridge) planFrom(r Resource, admitted map[string]struct{}, last map[Selector]any, report *Report) (plan, *Refusal) {
	profile, ok := b.profileOf(r)
	if !ok {
		return plan{}, &Refusal{ResourceID: r.ID, Reason: "no composition profile for kind " + r.Kind}
	}
	declared := len(profile.Parts)
	profile.Parts = r.partsThere(profile.Parts, admitted)
	if declared > 0 && len(profile.Parts) == 0 {
		return plan{}, &Refusal{ResourceID: r.ID, Reason: notStarted}
	}
	rows, err := classifyFed(profile, func(selector Selector, element string) bool {
		_, ok := admitted[element]
		_, absent := r.Absent[selector]
		return ok && !absent
	}, func(selector Selector) (any, bool) {
		if value, ok := r.Values[selector]; ok {
			return value.Value, true
		}
		value, ok := last[selector]
		return value, ok
	})
	if err != nil {
		return plan{}, &Refusal{ResourceID: r.ID, Reason: err.Error()}
	}
	if missing := missingOf(rows); len(missing) > 0 {
		return plan{}, &Refusal{ResourceID: r.ID, Reason: "mandatory rows have neither a transformed element nor a declared value", Missing: missing}
	}
	values := map[Selector]any{}
	if unknown := settle(rows, r, last, values, report); len(unknown) > 0 {
		return plan{}, &Refusal{ResourceID: r.ID, Reason: "mandatory rows that are not nullable have a fact without a usable value", Missing: unknown}
	}
	rows.Children = r.independent(rows.Children, values)
	if len(r.measured) > 0 && len(rows.Children) == 0 {
		return plan{}, &Refusal{ResourceID: r.ID, Reason: notFed}
	}
	if err := applyAllLimits(rows, values); err != nil {
		return plan{}, &Refusal{ResourceID: r.ID, Reason: err.Error()}
	}
	return plan{resource: r, rows: rows, values: values, commands: commandRows(profile)}, nil
}

func applyAllLimits(rows *partRows, values map[Selector]any) error {
	if err := applyLimits(rows, values); err != nil {
		return err
	}
	for _, child := range rows.Children {
		if err := applyAllLimits(child, values); err != nil {
			return err
		}
	}
	return nil
}

// numberEndpoints gives the endpoints of each device type that asks for it their
// numbers, from 1 in the order of the resource identities, where there are two
// or more. It then fixes the shape of every plan.
func numberEndpoints(plans map[string]plan) {
	byType := map[uint32][]string{}
	for id, p := range plans {
		if p.rows.HasOrdinal {
			byType[p.rows.DeviceTypeID] = append(byType[p.rows.DeviceTypeID], id)
		}
		numberParts(p.rows)
	}
	for _, ids := range byType {
		sort.Strings(ids)
		siblings := make([]*partRows, len(ids))
		for i, id := range ids {
			siblings[i] = plans[id].rows
		}
		numberSiblings(siblings)
	}
	for id, p := range plans {
		p.shape = shapeOf(p.resource.Kind, p.rows)
		plans[id] = p
	}
}

// numberParts numbers the parts below an endpoint in the same way, in the order
// of their roles.
func numberParts(rows *partRows) {
	byType := map[uint32][]*partRows{}
	for _, child := range rows.Children {
		if child.HasOrdinal {
			byType[child.DeviceTypeID] = append(byType[child.DeviceTypeID], child)
		}
		numberParts(child)
	}
	for _, siblings := range byType {
		sort.Slice(siblings, func(i, j int) bool { return siblings[i].Role < siblings[j].Role })
		numberSiblings(siblings)
	}
}

func numberSiblings(siblings []*partRows) {
	if len(siblings) < 2 {
		return
	}
	for i, rows := range siblings {
		rows.Tags = []device.SemanticTag{{
			MfgCode: spec.NullOf[uint16](), NamespaceId: descriptordef.Namespace(rows.TagNamespace), Tag: uint8(i + 1),
		}}
	}
}

// updateNumbers sets the attributes that list the endpoint numbers of a resource
// and all its parts.
func (b *Bridge) updateNumbers(report *Report) {
	var numbers map[string]uint16
	for _, id := range slices.Sorted(maps.Keys(b.mounted)) {
		e := b.mounted[id]
		selectors, keys := numbered(e.rows, id)
		if len(selectors) == 0 || e.numbered {
			continue
		}
		if numbers == nil {
			numbers = numbersOf(b.node)
		}
		list := make([]any, len(keys))
		for i, key := range keys {
			list[i] = int(numbers[key])
		}
		sort.Slice(list, func(i, j int) bool { return list[i].(int) < list[j].(int) })
		e.numbered = true
		for _, selector := range selectors {
			value, err := modelValue(selector.ClusterID, selector.AttributeID, list)
			if err == nil {
				err = e.mount.Servers[selector.PartRole][selector.ClusterID].SetAttributes(map[uint32]any{selector.AttributeID: value})
			}
			if err != nil {
				report.Refused = append(report.Refused, Refusal{ResourceID: id, Reason: fmt.Sprintf("endpoint numbers refused: %v", err)})
			}
		}
	}
}

// numbered returns the attributes that list the endpoints of a resource and the
// stable keys of these endpoints.
func numbered(rows *partRows, id string) (selectors []Selector, keys []string) {
	key := RootKey(id)
	if rows.Role != "" {
		key = PartKey(id, rows.Role)
	}
	selectors, keys = slices.Clone(rows.Numbered), []string{key.String()}
	for _, child := range rows.Children {
		s, k := numbered(child, id)
		selectors, keys = append(selectors, s...), append(keys, k...)
	}
	return selectors, keys
}

// settle gives every dynamic row its value. A row whose fact has no usable value
// is null where the attribute is nullable and otherwise keeps the last value
// served. With no such value an optional attribute is not served, and a
// mandatory one is returned by name, unless it is one of a Complete part, which
// is then left out.
func settle(rows *partRows, r Resource, last, values map[Selector]any, report *Report) []string {
	var unknown []string
	served := rows.Dynamic[:0]
	for _, row := range rows.Dynamic {
		value, ok, err := r.valueOf(row)
		if err != nil {
			report.Values = append(report.Values, ValueRefusal{
				ResourceID: r.ID, Row: rowName(rows.Role, row.Row), Element: row.Row.Element, Reason: err.Error(),
			})
		}
		if !ok && !row.Row.Nullable {
			value, ok = last[row.Selector]
			if !ok && row.Row.Declared != nil {
				value, err = convertRow(row.Row, row.Row.Declared)
				ok = err == nil
				row.Absent = ok
			}
			if !ok {
				if row.Row.Mandatory {
					unknown = append(unknown, rowName(rows.Role, row.Row))
				}
				continue
			}
		}
		values[row.Selector] = value
		served = append(served, row)
	}
	rows.Dynamic = served
	children := rows.Children[:0]
	for _, child := range rows.Children {
		missed := settle(child, r, last, values, report)
		if len(missed) > 0 && child.Complete {
			forget(child, values)
			continue
		}
		unknown, children = append(unknown, missed...), append(children, child)
	}
	rows.Children = children
	return unknown
}

// forget takes away the values of a part that is left out, so that none of them
// counts as served.
func forget(rows *partRows, values map[Selector]any) {
	for _, row := range rows.Dynamic {
		delete(values, row.Selector)
	}
	for _, child := range rows.Children {
		forget(child, values)
	}
}

// valueOf is the value of one row. A row whose fact is not published takes the
// value of its conditions, where one holds, before its declared one. It has none
// where a condition cannot be decided.
func (r Resource) valueOf(row dynamicRow) (any, bool, error) {
	stand, stated := r.conditional[row.Selector]
	switch {
	case !row.Absent || !stated:
		return resolve(row, r.Values)
	case stand == nil:
		return nil, false, nil
	}
	value, err := convertRow(row.Row, stand.Value)
	return value, err == nil, err
}

func shapeOf(kind string, rows *partRows) string {
	var parts []string
	var walk func(*partRows)
	walk = func(p *partRows) {
		parts = append(parts, fmt.Sprintf("%s/%d/%v/%v", p.Role, p.DeviceTypeID, p.Features, tagTexts(p.Tags)))
		for _, d := range p.Dynamic {
			parts = append(parts, fmt.Sprintf("%s/%d/%d", d.PartRole, d.ClusterID, d.AttributeID))
		}
		for _, c := range p.Children {
			walk(c)
		}
	}
	walk(rows)
	return kind + "|" + strings.Join(parts, ",")
}

// tagTexts returns the tags as text. A label is a pointer, so the tag itself does
// not print the same for the same label.
func tagTexts(tags []device.SemanticTag) []string {
	out := make([]string, len(tags))
	for i, tag := range tags {
		var label any
		if tag.Label != nil {
			label = *tag.Label
		}
		tag.Label = nil
		out[i] = fmt.Sprintf("%v %q", tag, fmt.Sprint(label))
	}
	return out
}

func (b *Bridge) reconcile(ctx context.Context, agg *gfnode.Aggregator, plans map[string]plan, report *Report) error {
	var removals, replacements []string
	for id, e := range b.mounted {
		p, ok := plans[id]
		switch {
		case !ok:
			removals = append(removals, id)
		case p.shape != e.shape:
			replacements = append(replacements, id)
		}
	}
	sort.Strings(removals)
	sort.Strings(replacements)
	var additions []plan
	for id, p := range plans {
		if _, ok := b.mounted[id]; !ok {
			additions = append(additions, p)
		}
	}
	sort.Slice(additions, func(i, j int) bool {
		a, c := additions[i].resource, additions[j].resource
		if a.unrelated != c.unrelated {
			return c.unrelated
		}
		if a.Class != c.Class {
			return a.Class < c.Class
		}
		if a.Depth != c.Depth {
			return a.Depth < c.Depth
		}
		return a.ID < c.ID
	})
	built := map[string]*Mount{}
	ports := &CommandPorts{Input: b.cfg.Input, Operations: b.operations, Observe: b.observe}
	compose := func(p plan) bool {
		mount, err := composeEndpoint(p.resource.ID, p.rows, p.initial(), p.commands, ports)
		if err != nil {
			report.Refused = append(report.Refused, Refusal{ResourceID: p.resource.ID, Reason: err.Error()})
			delete(plans, p.resource.ID)
			return false
		}
		built[p.resource.ID] = mount
		return true
	}
	var addList []plan
	for _, p := range additions {
		if compose(p) {
			addList = append(addList, p)
		}
	}
	var replaceList []plan
	for _, id := range replacements {
		if compose(plans[id]) {
			replaceList = append(replaceList, plans[id])
		} else {
			removals = append(removals, id)
		}
	}
	err := agg.Batch(ctx, func(batch *gfnode.Batch) error {
		for _, id := range removals {
			if err := batch.Remove(RootKey(id)); err != nil {
				return err
			}
		}
		for _, p := range replaceList {
			if err := batch.Replace(RootKey(p.resource.ID), taggedMount{built[p.resource.ID], p.rows}); err != nil {
				return err
			}
		}
		for _, p := range addList {
			if err := batch.Add(taggedMount{built[p.resource.ID], p.rows}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, id := range removals {
		delete(b.mounted, id)
	}
	for _, p := range append(replaceList, addList...) {
		// The SDK restores the last value a controller wrote to a non-volatile
		// attribute. The value read back takes its place.
		for selector := range p.commands {
			built[p.resource.ID].markWritten(selector.PartRole, selector.ClusterID)
		}
		b.mounted[p.resource.ID] = &entry{mount: built[p.resource.ID], rows: p.rows, resource: p.resource, shape: p.shape, applied: p.values}
	}
	return nil
}

func (b *Bridge) updateValues(plans map[string]plan, report *Report) {
	ids := make([]string, 0, len(b.mounted))
	for id := range b.mounted {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		e := b.mounted[id]
		p, ok := plans[id]
		if !ok {
			continue
		}
		e.mount.setting.Lock()
		written := e.mount.takeWritten()
		batches := map[Selector]map[uint32]any{}
		var walk func(*partRows)
		walk = func(rows *partRows) {
			for _, d := range rows.Dynamic {
				v := p.values[d.Selector]
				if old, had := e.applied[d.Selector]; had && !written[Selector{PartRole: d.PartRole, ClusterID: d.ClusterID}] && reflect.DeepEqual(old, v) {
					continue
				}
				key := Selector{PartRole: d.PartRole, ClusterID: d.ClusterID}
				if batches[key] == nil {
					batches[key] = map[uint32]any{}
				}
				batches[key][d.AttributeID] = v
			}
			for _, c := range rows.Children {
				walk(c)
			}
		}
		walk(e.rows)
		for key, values := range batches {
			setter, ok := e.mount.Servers[key.PartRole][key.ClusterID]
			if !ok {
				continue
			}
			if err := setter.SetAttributes(values); err != nil {
				report.Refused = append(report.Refused, Refusal{ResourceID: id, Reason: fmt.Sprintf("value change refused: %v", err)})
				if written[key] {
					// The server still holds the value written.
					e.mount.markWritten(key.PartRole, key.ClusterID)
				}
				continue
			}
			for attr, v := range values {
				e.applied[Selector{PartRole: key.PartRole, ClusterID: key.ClusterID, AttributeID: attr}] = v
			}
		}
		e.resource = p.resource
		e.mount.setServed(e.applied)
		e.mount.refreshes++
		e.mount.setting.Unlock()
	}
}

func (b *Bridge) finish(report *Report) {
	ids := make([]string, 0, len(b.mounted))
	for id := range b.mounted {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		e := b.mounted[id]
		report.Endpoints = append(report.Endpoints, endpointReport(e))
	}
	sort.Slice(report.Refused, func(i, j int) bool { return report.Refused[i].ResourceID < report.Refused[j].ResourceID })
}

func endpointReport(e *entry) EndpointReport {
	out := EndpointReport{
		ResourceIDs:  append([]string{e.resource.ID}, e.resource.Contained...),
		RelationKeys: append([]string(nil), e.resource.RelationKeys...),
		Kind:         e.resource.Kind,
		DeviceType:   e.rows.DeviceTypeID,
		Elements:     append([]string(nil), e.resource.Elements...),
	}
	sort.Strings(out.RelationKeys)
	sort.Strings(out.Elements)
	var walk func(*partRows)
	walk = func(p *partRows) {
		for _, child := range p.Children {
			out.Parts = append(out.Parts, PartReport{
				OwnerResourceID: e.resource.ID, Role: child.Role, Key: PartKey(e.resource.ID, child.Role).String(),
				DeviceType: child.DeviceTypeID, Rows: append([]string(nil), child.Rows...),
			})
			walk(child)
		}
	}
	walk(e.rows)
	return out
}

func commandRows(profile composition.Profile) map[Selector][]composition.CommandRow {
	out := map[Selector][]composition.CommandRow{}
	for _, row := range profile.Commands {
		key := Selector{PartRole: row.PartKey, ClusterID: row.ClusterID, AttributeID: row.ElementID}
		out[key] = append(out[key], row)
	}
	return out
}
