package node

import (
	"context"
	"errors"
	"fmt"
	"maps"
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
	resources, err := b.readCutResources(ctx, input, cut.Ref, b.devicesOf(cut), false)
	if err != nil {
		return Report{}, err
	}
	return b.apply(ctx, resources, cut)
}

// devicesOf returns the devices of a cut: every current resource of its
// snapshots whose kind has a profile, whatever its relations.
func (b *Bridge) devicesOf(cut driver.SemanticCut) []semreg.ResourceID {
	var devices []semreg.ResourceID
	for _, snapshot := range cut.Snapshots {
		for _, resource := range snapshot.Resources {
			if _, ok := b.profiles[string(resource.Kind)]; ok && resource.State == semreg.ResourceCurrent {
				devices = append(devices, resource.ResourceID)
			}
		}
	}
	slices.Sort(devices)
	return slices.Compact(devices)
}

// readResources plans the observations used by commands with their existing
// requirement for publication-time freshness.
func (b *Bridge) readResources(ctx context.Context, input driver.SemanticInput, ref graph.CutRef, devices []semreg.ResourceID) ([]Resource, error) {
	return b.readCutResources(ctx, input, ref, devices, true)
}

// readCutResources reads the live resources of one cut. The configured lens says
// how they are contained. A device of the cut that it does not reach from its
// roots is read with it from the device itself, so that the containment around
// that device is known too. The further lenses are read from the same cut and
// add facts and relations, joined by the identity of the resource.
//
// A further lens whose entry is a resource it does not name is read for each
// resource with a profile that the roots of the configured lens lead to and the
// lens has not reached yet. The planes of a lens follow only their own
// relations, so its roots do not lead to every such resource. A device that the
// roots of the configured lens do not lead to is then read in this way with
// every further lens, after all of the others.
func (b *Bridge) readCutResources(ctx context.Context, input driver.SemanticInput, ref graph.CutRef, devices []semreg.ResourceID, forCommand bool) ([]Resource, error) {
	lens, unrelated, err := b.readContainment(ctx, input, ref, devices)
	if err != nil {
		return nil, err
	}
	var joined graph.LensResult
	reached := map[semreg.DefinitionID]map[semreg.ResourceID]bool{}
	join := func(request graph.LensRequest) error {
		further, err := readLens(ctx, input, ref, request)
		if err != nil {
			return err
		}
		if reached[request.Lens] == nil {
			reached[request.Lens] = map[semreg.ResourceID]bool{}
		}
		for _, resource := range further.Resources {
			reached[request.Lens][resource.Resource.ResourceID] = true
		}
		joined.Resources = append(joined.Resources, further.Resources...)
		joined.Relations = append(joined.Relations, further.Relations...)
		joined.Facts = append(joined.Facts, further.Facts...)
		return nil
	}
	// readEach reads a lens from each resource with a profile that it has not
	// reached, among those that are unrelated or among the others.
	readEach := func(request graph.LensRequest, alone bool) error {
		for _, resource := range lens.Resources {
			id := resource.Resource.ResourceID
			if _, ok := b.profiles[string(resource.Resource.Kind)]; !ok || unrelated[id] != alone || reached[request.Lens][id] {
				continue
			}
			request.Entry = graph.EntryPoint{Kind: graph.EntryResource, Resource: id}
			if err := join(request); err != nil {
				return err
			}
		}
		return nil
	}
	for _, request := range b.cfg.Join {
		if request.Entry.Kind == graph.EntryResource && request.Entry.Resource == "" {
			err = readEach(request, false)
		} else {
			err = join(request)
		}
		if err != nil {
			return nil, err
		}
	}
	for _, request := range b.cfg.Join {
		if err := readEach(request, true); err != nil {
			return nil, err
		}
	}
	if forCommand {
		lens.Facts = commandEvaluations(lens.Facts)
		joined.Facts = commandEvaluations(joined.Facts)
	}
	out := b.resourcesOf(lens, joined)
	for i := range out {
		out[i].unrelated = unrelated[semreg.ResourceID(out[i].ID)]
	}
	return out, nil
}

// commandEvaluations limits the observations available to commands without
// changing the original candidates or the input's lens results.
func commandEvaluations(facts []graph.LensFact) []graph.LensFact {
	out := slices.Clone(facts)
	for i, fact := range facts {
		out[i].Evaluation = slices.DeleteFunc(slices.Clone(fact.Evaluation), func(item semreg.EvaluatedFact) bool {
			return !slices.ContainsFunc(fact.Candidates, func(candidate semreg.FactCandidate) bool {
				return candidate.CandidateID == item.CandidateID && candidate.Quality.Freshness == semreg.FreshnessFresh
			})
		})
	}
	return out
}

// readContainment reads the configured lens, and from each device it has not
// reached the same lens with that device as its entry. It returns the resources
// these further reads added, which the roots of the lens do not lead to.
func (b *Bridge) readContainment(ctx context.Context, input driver.SemanticInput, ref graph.CutRef, devices []semreg.ResourceID) (graph.LensResult, map[semreg.ResourceID]bool, error) {
	lens, err := readLens(ctx, input, ref, b.cfg.Lens)
	if err != nil {
		return graph.LensResult{}, nil, err
	}
	known, unrelated := map[semreg.ResourceID]bool{}, map[semreg.ResourceID]bool{}
	for _, resource := range lens.Resources {
		known[resource.Resource.ResourceID] = true
	}
	related := map[string]bool{}
	for _, relation := range lens.Relations {
		related[relationKeyOf(relation)] = true
	}
	for _, device := range devices {
		if known[device] {
			continue
		}
		request := b.cfg.Lens
		request.Entry = graph.EntryPoint{Kind: graph.EntryResource, Resource: device}
		further, err := readLens(ctx, input, ref, request)
		if err != nil {
			return graph.LensResult{}, nil, err
		}
		for _, resource := range further.Resources {
			if id := resource.Resource.ResourceID; !known[id] {
				known[id], unrelated[id] = true, true
				lens.Resources = append(lens.Resources, resource)
			}
		}
		for _, relation := range further.Relations {
			if key := relationKeyOf(relation); !related[key] {
				related[key] = true
				lens.Relations = append(lens.Relations, relation)
			}
		}
		lens.Facts = joinFacts(lens.Facts, further.Facts)
	}
	return lens, unrelated, nil
}

// joinFacts adds the facts of the further lenses to those of the first one.
// A repeated fact is kept once. Disagreement leaves it without an evaluation.
func joinFacts(first, further []graph.LensFact) []graph.LensFact {
	type subject struct {
		asset    semreg.AssetID
		resource semreg.ResourceID
		fact     semreg.DefinitionID
	}
	known := map[subject][]int{}
	var out []graph.LensFact
	for _, group := range [][]graph.LensFact{first, further} {
		for _, fact := range group {
			of := subject{fact.AssetID, fact.Subject, fact.Key.FactID}
			indexes := known[of]
			match := slices.IndexFunc(indexes, func(i int) bool { return reflect.DeepEqual(out[i].Key, fact.Key) })
			if match < 0 {
				known[of] = append(indexes, len(out))
				out = append(out, fact)
				continue
			}
			prior := &out[indexes[match]]
			if !reflect.DeepEqual(*prior, fact) {
				prior.Evaluation = nil
				if len(prior.Conflicts) == 0 {
					prior.Conflicts = fact.Conflicts
				}
			}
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
		if result.Cut.CutID != ref.CutID {
			return graph.LensResult{}, fmt.Errorf("node: lens %s returned cut %s, expected %s", request.Lens, result.Cut.CutID, ref.CutID)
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
// A resource whose kind has no profile, such as a connector, gets no endpoint.
// Each of its facts that a row names goes to the nearest resource that contains
// it and has a profile, through the published relations. A row or a part that
// names a relation reads the resource at its end instead. The other facts stay
// with the resource.
func (b *Bridge) resourcesOf(lens, joined graph.LensResult) []Resource {
	site := newSite(lens, joined)
	expanded := map[string]expansion{}
	taken := map[string]map[string]bool{}
	for _, reached := range lens.Resources {
		id := string(reached.Resource.ResourceID)
		profile, ok := b.profiles[site.kinds[id]]
		if !ok {
			continue
		}
		e := site.expand(id, profile)
		expanded[id] = e
		for subject, elements := range e.used {
			if taken[subject] == nil {
				taken[subject] = map[string]bool{}
			}
			maps.Copy(taken[subject], elements)
		}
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
	for _, fact := range site.facts {
		subject := string(fact.Subject)
		if _, ok := b.profiles[site.kinds[subject]]; !ok {
			if taken[subject][string(fact.Key.FactID)] {
				continue
			}
			whole, path := b.containerOf(subject, site.kinds, containers)
			if whole != "" && names(b.profiles[site.kinds[whole]], fact.Key) {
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
		e, profiled := expanded[id]
		resource := Resource{
			ID: id, asset: reached.AssetID, Kind: site.kinds[id], Depth: reached.Depth, Contained: addMissing(members[id], slices.Sorted(maps.Keys(e.used))...),
			RelationKeys: addMissing(relationsBy[id], e.relations...), Values: map[Selector]Value{}, Absent: map[Selector]struct{}{},
			conditional: map[Selector]*Value{},
		}
		if reached.Resource.Anchor.Class == semreg.AnchorComponent {
			resource.Class = ClassComponent
		}
		for _, facts := range [][]graph.LensFact{own[id], contained[id]} {
			for _, fact := range facts {
				resource.Elements = addMissing(resource.Elements, string(fact.Key.FactID))
			}
		}
		for _, elements := range e.used {
			resource.Elements = addMissing(resource.Elements, slices.Collect(maps.Keys(elements))...)
		}
		sort.Strings(resource.Elements)
		sort.Strings(resource.Contained)
		if profiled {
			resource.profile = &e.profile
			resource.facts = facts{own: observations(e.profile, id, own[id]), contained: contained[id], zone: zonesOf(id, site), via: e.via, parts: e.parts}
			resource.facts.collect(&resource, e.profile)
		}
		out = append(out, resource)
	}
	return out
}

// link is one end of a relation instance as seen from the other: the resource
// there and the key of the instance.
type link struct{ id, key string }

// site is what the lenses of one cut show together, indexed for the rows that
// follow relations.
type site struct {
	kinds     map[string]string
	facts     []graph.LensFact
	relations []graph.LensRelation
	bySubject map[string][]graph.LensFact
	// links holds the instances of each definition by the resource they start
	// from, forward from the first end and back from the second.
	links map[composition.Hop]map[string][]link
	// parts holds what each resource contains.
	parts map[string][]link
}

func newSite(lens, joined graph.LensResult) *site {
	s := &site{
		kinds: map[string]string{}, facts: joinFacts(lens.Facts, joined.Facts), relations: slices.Concat(lens.Relations, joined.Relations),
		bySubject: map[string][]graph.LensFact{}, links: map[composition.Hop]map[string][]link{}, parts: map[string][]link{},
	}
	for _, resources := range [][]graph.LensResource{lens.Resources, joined.Resources} {
		for _, reached := range resources {
			s.kinds[string(reached.Resource.ResourceID)] = string(reached.Resource.Kind)
		}
	}
	for _, fact := range s.facts {
		s.bySubject[string(fact.Subject)] = append(s.bySubject[string(fact.Subject)], fact)
	}
	for _, relation := range s.relations {
		if !relation.InPlane {
			continue
		}
		from, to, key := string(relation.From), string(relation.To), relationKeyOf(relation)
		s.link(composition.Hop{Relation: string(relation.Definition.ID)}, from, link{to, key})
		s.link(composition.Hop{Relation: string(relation.Definition.ID), Back: true}, to, link{from, key})
		if relation.CoreType == graph.CoreContains {
			if relation.Orientation == graph.OrientationInverse {
				from, to = to, from
			}
			if next := (link{to, key}); !slices.Contains(s.parts[from], next) {
				s.parts[from] = append(s.parts[from], next)
			}
		}
	}
	return s
}

func (s *site) link(along composition.Hop, from string, next link) {
	if s.links[along] == nil {
		s.links[along] = map[string][]link{}
	}
	if !slices.Contains(s.links[along][from], next) {
		s.links[along][from] = append(s.links[along][from], next)
	}
}

func (s *site) next(from string, hop composition.Hop) []link {
	found := s.links[composition.Hop{Relation: hop.Relation, Back: hop.Back}][from]
	if hop.Sole && len(found) == 1 && len(s.links[composition.Hop{Relation: hop.Relation, Back: !hop.Back}][found[0].id]) != 1 {
		return nil
	}
	return found
}

// follow returns the resources at the end of the hops and the relation keys on
// the way. Every hop but the last must lead to exactly one resource.
func (s *site) follow(from string, hops []composition.Hop) (ends []link, path []string) {
	for i, hop := range hops {
		ends = s.next(from, hop)
		if i == len(hops)-1 {
			break
		}
		if len(ends) != 1 {
			return nil, nil
		}
		from, path = ends[0].id, append(path, ends[0].key)
	}
	return ends, path
}

// containedOf returns the resources of a kind that a resource contains, through
// any number of others, each with the relation keys that lead to it.
func (s *site) containedOf(id, kind string) map[string][]string {
	found, seen := map[string][]string{}, map[string]bool{id: true}
	var walk func(id string, path []string)
	walk = func(id string, path []string) {
		for _, part := range s.parts[id] {
			if seen[part.id] {
				continue
			}
			seen[part.id] = true
			keys := append(slices.Clip(path), part.key)
			if s.kinds[part.id] == kind {
				found[part.id] = keys
			}
			walk(part.id, keys)
		}
	}
	walk(id, nil)
	return found
}

// expansion is the profile of one resource with a part for each resource its
// repeated parts stand for, and the facts of the related resources that feed it.
type expansion struct {
	profile    composition.Profile
	via, parts map[string][]graph.LensFact
	// used names the elements read from each related resource, and relations the
	// keys of the relations that lead to them.
	used      map[string]map[string]bool
	relations []string
}

func hopsKey(hops []composition.Hop) string { return fmt.Sprint(hops) }

func (s *site) expand(id string, profile composition.Profile) expansion {
	e := expansion{profile: profile, via: map[string][]graph.LensFact{}, parts: map[string][]graph.LensFact{}, used: map[string]map[string]bool{}}
	related := func(row composition.AttributeRow) {
		if len(row.Via) == 0 {
			return
		}
		ends, path := s.follow(id, row.Via)
		if len(ends) != 1 {
			return
		}
		e.via[hopsKey(row.Via)] = s.bySubject[ends[0].id]
		e.use(ends[0].id, append(path, ends[0].key), matching(row, s.bySubject[ends[0].id]))
	}
	eachFact(profile, func(_ string, row composition.AttributeRow) {
		related(row)
		if row.While != nil {
			for _, condition := range row.While.Any {
				related(condition.Fact)
			}
		}
	})
	var repeat func([]composition.PartSpec) []composition.PartSpec
	repeat = func(parts []composition.PartSpec) []composition.PartSpec {
		var out []composition.PartSpec
		for _, part := range parts {
			if part.Each == nil {
				part.Children = repeat(part.Children)
				out = append(out, part)
				continue
			}
			subjects := s.subjectsOf(id, *part.Each)
			for _, subject := range slices.Sorted(maps.Keys(subjects)) {
				var found []graph.LensFact
				for _, row := range part.Attributes {
					if len(row.Via) == 0 {
						found = append(found, matching(row, s.bySubject[subject])...)
					}
				}
				if len(found) == 0 {
					continue
				}
				one := part
				one.Role, one.Each, one.Optional = part.Role+":"+subject, nil, true
				e.parts[one.Role] = s.bySubject[subject]
				e.use(subject, subjects[subject], found)
				out = append(out, one)
			}
		}
		return out
	}
	e.profile.Parts = repeat(profile.Parts)
	return e
}

// subjectsOf returns the resources a repeated part stands for and the relation
// keys that lead to each.
func (s *site) subjectsOf(id string, each composition.Each) map[string][]string {
	subjects := s.containedOf(id, each.Kind)
	if len(subjects) > 0 {
		return subjects
	}
	ends, path := s.follow(id, each.Path)
	for _, end := range ends {
		if s.kinds[end.id] == each.Kind {
			subjects[end.id] = append(slices.Clip(path), end.key)
		}
	}
	return subjects
}

func (e *expansion) use(subject string, path []string, found []graph.LensFact) {
	if len(found) == 0 {
		return
	}
	if e.used[subject] == nil {
		e.used[subject] = map[string]bool{}
	}
	for _, fact := range found {
		e.used[subject][string(fact.Key.FactID)] = true
	}
	e.relations = addMissing(e.relations, path...)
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

// names reports whether a row that is fed by the resource itself or by one it
// contains names a fact.
func names(profile composition.Profile, key semreg.FactKey) bool {
	found := false
	eachFact(profile, func(_ string, row composition.AttributeRow) {
		if len(row.Via) > 0 {
			return
		}
		found = found || (!row.Own && (rowKey(row, key) || rowKey(row.FromFallback(), key)))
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
		f := f.at(role)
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
	f.collectCondition(resource, selector, row)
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
	candidate, err := signed(row, found[0], candidate)
	// A power that cannot be null is not published without its direction, so
	// that no value served before stands for it.
	if errors.Is(err, ErrSign) && !row.Nullable {
		resource.Absent[selector] = struct{}{}
	}
	var encoded any
	if err == nil {
		encoded, err = f.encodeCandidate(row, candidate)
	}
	if err != nil {
		resource.refuse(role, row, err)
		return
	}
	resource.Values[selector] = Value{Value: encoded}
}

// collectCondition records what the conditions of a row give: their value where
// one holds, nil where that cannot be told and nothing where none holds. The
// planner reads it only for a row whose own fact is not published.
func (f facts) collectCondition(resource *Resource, selector Selector, row composition.AttributeRow) {
	if row.While == nil {
		return
	}
	holds, decided := f.holds(*row.While)
	switch {
	case holds:
		resource.conditional[selector] = &Value{Value: row.While.Value}
	case !decided:
		resource.conditional[selector] = nil
	}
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
// observed, qualified, promoted, good and available candidate that its current
// evaluation reports fresh and available. No usable value, a conflict or
// more than one candidate is unknown.
func currentCandidate(facts []graph.LensFact) (semreg.FactCandidate, bool) {
	var found []semreg.FactCandidate
	for _, fact := range facts {
		if len(fact.Conflicts) != 0 {
			return semreg.FactCandidate{}, false
		}
		for _, candidate := range fact.Candidates {
			if candidate.Value != nil && usable(candidate) && evaluated(candidate, fact.Evaluation) {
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
		q.Availability == semreg.AvailabilityAvailable
}

func evaluated(candidate semreg.FactCandidate, items []semreg.EvaluatedFact) bool {
	found := false
	for _, item := range items {
		if item.CandidateID != candidate.CandidateID {
			continue
		}
		if found || item.CandidateRevision != candidate.Revision || item.Freshness != semreg.FreshnessFresh ||
			item.EffectiveAvailability != semreg.AvailabilityAvailable {
			return false
		}
		found = true
	}
	return found
}
