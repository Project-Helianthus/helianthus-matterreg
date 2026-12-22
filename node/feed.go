package node

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sort"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// ErrNoInput is returned by Refresh when the configuration carries no
// SemanticInput.
var ErrNoInput = errors.New("node: no SemanticInput is configured")

// InitializeFeed applies the session's current capture and records the
// position from which the next Refresh waits for commits.
func (b *Bridge) InitializeFeed(ctx context.Context) error {
	input := b.cfg.Input
	if input == nil {
		return ErrNoInput
	}
	cut, err := input.Capture(ctx, driver.Filter{})
	if err != nil {
		return err
	}
	if _, err := b.applyCut(ctx, input, cut); err != nil {
		return err
	}
	b.mu.Lock()
	b.cursor, b.haveCursor = driver.Cursor{}, true
	b.mu.Unlock()
	return nil
}

// Refresh reads SemReg once through the configured SemanticInput and brings
// the endpoints to what it read. The first Refresh after Start, and a Refresh
// answered with a resync, reads a new Capture and its lens; any other Refresh
// reads the lens of each commit Resume returns, in order. Nothing is written to
// SemReg.
func (b *Bridge) Refresh(ctx context.Context) (Report, error) {
	input := b.cfg.Input
	if input == nil {
		return Report{}, ErrNoInput
	}
	b.mu.Lock()
	cursor, have := b.cursor, b.haveCursor
	b.mu.Unlock()
	var last Report
	capture := func() error {
		cut, err := input.Capture(ctx, driver.Filter{})
		if err != nil {
			return err
		}
		last, err = b.applyCut(ctx, input, cut)
		return err
	}
	if !have {
		// The zero cursor stands for the position of the latest capture, so a
		// capture comes first.
		if err := capture(); err != nil {
			return last, err
		}
		cursor = driver.Cursor{}
	}
	changes, err := input.Resume(ctx, cursor, driver.Filter{})
	if err != nil {
		return last, err
	}
	if err := changes.Validate(); err != nil {
		return last, err
	}
	if changes.Resync {
		if err := capture(); err != nil {
			return last, err
		}
		// The cursor of a resync is the stale one; the zero cursor is the
		// position of the capture just read.
		changes.Cursor = driver.Cursor{}
	} else {
		for _, commit := range changes.Commits {
			var err error
			if last, err = b.applyCut(ctx, input, commit); err != nil {
				return last, err
			}
		}
		if len(changes.Commits) == 0 && !have {
			// last already holds the capture's report.
		} else if len(changes.Commits) == 0 {
			last = b.Report()
		}
	}
	b.mu.Lock()
	b.cursor, b.haveCursor = changes.Cursor, true
	b.mu.Unlock()
	return last, nil
}

func (b *Bridge) applyCut(ctx context.Context, input driver.SemanticInput, cut driver.SemanticCut) (Report, error) {
	if err := cut.Validate(); err != nil {
		return Report{}, err
	}
	resources, err := b.readResources(ctx, input, cut.Ref)
	if err != nil {
		return Report{}, err
	}
	return b.Apply(ctx, resources)
}

// readResources reads the live resources of one cut. The configured lens says
// which resources there are and how they are contained. The further lenses are
// read from the same cut and add facts and relations, joined by the identity of
// the resource.
func (b *Bridge) readResources(ctx context.Context, input driver.SemanticInput, ref graph.CutRef) ([]Resource, error) {
	lens, err := readLens(ctx, input, ref, b.cfg.Lens)
	if err != nil {
		return nil, err
	}
	var joined graph.LensResult
	for _, request := range b.cfg.Join {
		further, err := readLens(ctx, input, ref, request)
		if err != nil {
			return nil, err
		}
		joined.Relations = append(joined.Relations, further.Relations...)
		joined.Facts = append(joined.Facts, further.Facts...)
	}
	return b.resourcesOf(lens, joined), nil
}

// joinFacts adds the facts of the further lenses to those of the first one. Two
// lenses that carry one plane both hold its facts, so a fact is kept once.
func joinFacts(first, further []graph.LensFact) []graph.LensFact {
	out := slices.Clip(first)
	for _, fact := range further {
		if !slices.ContainsFunc(out, func(known graph.LensFact) bool {
			return known.Subject == fact.Subject && known.AssetID == fact.AssetID && reflect.DeepEqual(known.Key, fact.Key)
		}) {
			out = append(out, fact)
		}
	}
	return out
}

func readLens(ctx context.Context, input driver.SemanticInput, ref graph.CutRef, request graph.LensRequest) (graph.LensResult, error) {
	var all graph.LensResult
	for page := 0; ; page++ {
		result, err := input.RetrieveLens(ctx, ref, request)
		if err != nil {
			return graph.LensResult{}, err
		}
		if page == 0 {
			all = result
		} else {
			all.Resources = append(all.Resources, result.Resources...)
			all.Relations = append(all.Relations, result.Relations...)
			all.Facts = append(all.Facts, result.Facts...)
		}
		if result.NextPage == nil || *result.NextPage == "" {
			all.NextPage = nil
			return all, nil
		}
		request.PageToken = *result.NextPage
	}
}

// resourcesOf turns a lens result into the live resources of Apply: for each
// reached resource its kind, class, depth, the fact elements it carries, the
// relation keys it appears in and the encoded value of each served attribute
// that has a usable current value.
//
// A resource whose kind has no profile, such as a phase, gets no endpoint. Each
// of its facts that a row names goes to the nearest resource that contains it
// and has a profile, through the published relations; its other facts stay with
// it.
func (b *Bridge) resourcesOf(lens, joined graph.LensResult) []Resource {
	kinds := map[string]string{}
	for _, reached := range lens.Resources {
		kinds[string(reached.Resource.ResourceID)] = string(reached.Resource.Kind)
	}
	relationsBy := map[string][]string{}
	for _, relation := range lens.Relations {
		if !relation.InPlane {
			continue
		}
		key := relationKeyOf(relation)
		relationsBy[string(relation.From)] = append(relationsBy[string(relation.From)], key)
		if relation.To != relation.From {
			relationsBy[string(relation.To)] = append(relationsBy[string(relation.To)], key)
		}
	}
	containers := containersOf(lens.Relations)
	own, contained := map[string][]graph.LensFact{}, map[string][]graph.LensFact{}
	members := map[string][]string{}
	all := graph.LensResult{
		Relations: slices.Concat(lens.Relations, joined.Relations),
		Facts:     joinFacts(lens.Facts, joined.Facts),
	}
	for _, fact := range all.Facts {
		subject := string(fact.Subject)
		if _, ok := b.profiles[kinds[subject]]; !ok {
			whole, path := b.containerOf(subject, kinds, containers)
			if whole != "" && names(b.profiles[kinds[whole]], fact.Key) {
				contained[whole] = append(contained[whole], fact)
				members[whole] = addMissing(members[whole], subject)
				relationsBy[whole] = addMissing(relationsBy[whole], path...)
				continue
			}
		}
		own[subject] = append(own[subject], fact)
	}
	out := make([]Resource, 0, len(lens.Resources))
	for _, reached := range lens.Resources {
		id := string(reached.Resource.ResourceID)
		resource := Resource{
			ID: id, Kind: kinds[id], Depth: reached.Depth, Contained: members[id],
			RelationKeys: relationsBy[id], Values: map[Selector]Value{}, Absent: map[Selector]struct{}{},
		}
		if reached.Resource.Anchor.Class == semreg.AnchorComponent {
			resource.Class = ClassComponent
		}
		for _, facts := range [][]graph.LensFact{own[id], contained[id]} {
			for _, fact := range facts {
				resource.Elements = addMissing(resource.Elements, string(fact.Key.FactID))
			}
		}
		sort.Strings(resource.Elements)
		sort.Strings(resource.Contained)
		if profile, ok := b.profiles[resource.Kind]; ok {
			resource.facts = facts{own: own[id], contained: contained[id], zone: zonesOf(id, all)}
			resource.facts.collect(&resource, profile)
		}
		out = append(out, resource)
	}
	return out
}

func addMissing(list []string, items ...string) []string {
	for _, item := range items {
		if !slices.Contains(list, item) {
			list = append(list, item)
		}
	}
	return list
}

// container is the resource that contains another one and the key of the
// relation that says so. An empty whole marks a resource that two relations
// place in different resources.
type container struct{ whole, key string }

func containersOf(relations []graph.LensRelation) map[string]container {
	out := map[string]container{}
	for _, relation := range relations {
		if !relation.InPlane || relation.CoreType != graph.CoreContains {
			continue
		}
		whole, part := string(relation.From), string(relation.To)
		if relation.Orientation == graph.OrientationInverse {
			whole, part = part, whole
		}
		if known, ok := out[part]; ok && known.whole != whole {
			out[part] = container{}
			continue
		}
		out[part] = container{whole: whole, key: relationKeyOf(relation)}
	}
	return out
}

// containerOf returns the nearest resource that contains id and has a profile,
// and the relation keys that lead to it. It returns "" when there is none.
func (b *Bridge) containerOf(id string, kinds map[string]string, containers map[string]container) (string, []string) {
	var path []string
	for range len(containers) {
		next := containers[id]
		if next.whole == "" {
			return "", nil
		}
		path = append(path, next.key)
		if _, ok := b.profiles[kinds[next.whole]]; ok {
			return next.whole, path
		}
		id = next.whole
	}
	return "", nil
}

// eachFact calls fn for every row of the profile that a fact feeds, with the
// role of its part.
func eachFact(profile composition.Profile, fn func(role string, row composition.AttributeRow)) {
	rows := func(role string, attributes []composition.AttributeRow) {
		for _, row := range attributes {
			if row.Origin == composition.OriginSemreg {
				fn(role, row)
			}
		}
	}
	rows("", profile.Attributes)
	var walk func([]composition.PartSpec)
	walk = func(parts []composition.PartSpec) {
		for _, part := range parts {
			rows(part.Role, part.Attributes)
			walk(part.Children)
		}
	}
	walk(profile.Parts)
}

func names(profile composition.Profile, key semreg.FactKey) bool {
	found := false
	eachFact(profile, func(_ string, row composition.AttributeRow) {
		fallback := row
		fallback.Element = row.Fallback
		found = found || (!row.Own && (rowKey(row, key) || rowKey(fallback, key)))
	})
	return found
}

func relationKeyOf(relation graph.LensRelation) string {
	return RelationKey(string(relation.Definition.ID), string(relation.From), string(relation.To))
}

// RelationKey is the key of one relation instance in a target report: its
// definition, from and to.
func RelationKey(definition, from, to string) string {
	return definition + ":" + from + ">" + to
}

// collect reads the value of each row from the resource's own facts. Only a row
// that none of them states is read from the facts of the resources it contains.
// Several contained facts are never summed, and none of them stands for the
// whole: the row then has no usable value, however many of them have one.
func (f facts) collect(resource *Resource, profile composition.Profile) {
	byPart := map[string][]composition.AttributeRow{}
	eachFact(profile, func(role string, row composition.AttributeRow) { byPart[role] = append(byPart[role], row) })
	for role, rows := range byPart {
		for _, records := range []bool{false, true} {
			for _, row := range rows {
				// The row of a record reads the value its record is selected by.
				if row.Each == "" && (row.Record != nil) == records {
					f.collectRow(resource, role, row)
				}
			}
		}
		f.collectLists(resource, role, rows)
	}
	sort.Slice(resource.ValueRefusals, func(i, j int) bool { return resource.ValueRefusals[i].Row < resource.ValueRefusals[j].Row })
}

func (f facts) collectRow(resource *Resource, role string, row composition.AttributeRow) {
	selector := selectorOf(role, row)
	row = f.source(row)
	found, usable := f.stating(row)
	if row.Record != nil {
		found = f.recordFacts(row, resource.Values, role)
	}
	if !usable {
		return
	}
	if len(found) == 0 {
		resource.Absent[selector] = struct{}{}
		return
	}
	candidate, ok := currentCandidate(found)
	if !ok {
		return
	}
	encoded, err := f.encodeCandidate(row, candidate)
	if err != nil {
		resource.refuse(role, row, err)
		return
	}
	resource.Values[selector] = Value{Value: encoded}
}

func matching(row composition.AttributeRow, facts []graph.LensFact) []graph.LensFact {
	var out []graph.LensFact
	for _, fact := range facts {
		if rowKey(row, fact.Key) {
			out = append(out, fact)
		}
	}
	return out
}

// currentCandidate is the one usable candidate of the facts that state a row: an
// observed, qualified, promoted, good, available and fresh candidate that the
// evaluation also reports fresh and available. No usable value, a conflict or
// more than one candidate is unknown.
func currentCandidate(facts []graph.LensFact) (semreg.FactCandidate, bool) {
	var found []semreg.FactCandidate
	for _, fact := range facts {
		if len(fact.Conflicts) != 0 {
			return semreg.FactCandidate{}, false
		}
		for _, candidate := range fact.Candidates {
			if candidate.Value != nil && usable(candidate) && evaluated(candidate.CandidateID, fact.Evaluation) {
				found = append(found, candidate)
			}
		}
	}
	if len(found) != 1 {
		return semreg.FactCandidate{}, false
	}
	return found[0], true
}

func rowKey(row composition.AttributeRow, key semreg.FactKey) bool {
	if row.Element == "" || string(key.FactID) != row.Element {
		return false
	}
	if row.PackID != "" && (string(key.PackID) != row.PackID || string(key.PackVersion) != row.PackVersion) {
		return false
	}
	for _, qualifier := range row.Qualifiers {
		if value, ok := dimensionOf(key, qualifier.Dimension); !ok || value != qualifier.Value {
			return false
		}
	}
	if row.Dimension == "" {
		return true
	}
	for _, dimension := range key.Dimensions {
		if string(dimension.ID) == row.Dimension {
			symbol := dimension.Value.Symbol
			return row.DimensionValue == "" || (symbol != nil && symbol.Token == row.DimensionValue)
		}
	}
	return false
}

func usable(candidate semreg.FactCandidate) bool {
	q := candidate.Quality
	return q.Assertion == semreg.AssertionObserved && q.Qualification == semreg.QualificationQualified &&
		q.Promotion == semreg.PromotionPromoted && q.Validity == semreg.ValidityGood &&
		q.Availability == semreg.AvailabilityAvailable && q.Freshness == semreg.FreshnessFresh
}

func evaluated(id semreg.CandidateID, items []semreg.EvaluatedFact) bool {
	for _, item := range items {
		if item.CandidateID == id {
			return item.Freshness == semreg.FreshnessFresh && item.EffectiveAvailability == semreg.AvailabilityAvailable
		}
	}
	return false
}
