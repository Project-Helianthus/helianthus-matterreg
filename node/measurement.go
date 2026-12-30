package node

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// ErrMeasurement is the reason of a measurement whose input is refused. The part
// it feeds and the value that part serves stay as they are.
var ErrMeasurement = errors.New("node: the input of the measurement is conflicted, ambiguous, invalid or of another revision")

// notStarted is the reason of a resource that only publishes facts of Measured
// parts, none of which has had a usable value.
const notStarted = "no measurement of the resource has had a usable value"

// notFed is the reason of a resource whose measurement has ended and none of whose
// other parts is there.
const notFed = "the measurement of the resource has ended and no published fact has brought another part"

// measuredPart names the Measured part of one resource in one asset. A resource
// that another asset gives the same identity has a measurement of its own.
type measuredPart struct {
	asset                semreg.AssetID
	resource, kind, role string
}

// presence tells whether a Measured part is there, whether it has been there since
// the resource came, the source path its last usable value was read on and the value
// it serves, nil for null. The value outlives an endpoint that goes because a cut
// leaves the asset out, and so does beside, which tells that the other parts of the
// resource were there then.
type presence struct {
	there, begun bool
	path         sourcePath
	value        *Value
	beside       bool
}

// omitted reports whether a cut leaves out the asset of the resource and says that
// it does not hold every asset. Such a cut tells nothing of the resource.
func (p measuredPart) omitted(cut driver.SemanticCut) bool {
	return p.asset != "" && cut.Ref.Completeness == graph.CutPartial &&
		!slices.ContainsFunc(cut.Snapshots, func(s semreg.Snapshot) bool { return s.AssetID == p.asset })
}

// sourcePath is the native path of an observation: the binding, and the source
// epoch and driver generation that own it, in the snapshot of one asset. The zero
// path is not known and never ends.
type sourcePath struct {
	asset      semreg.AssetID
	source     semreg.SourceID
	epoch      semreg.SourceEpochID
	generation semreg.Uint64
	binding    semreg.NativeBindingID
}

func pathOf(asset semreg.AssetID, candidate semreg.FactCandidate) sourcePath {
	source, epoch, generation, binding := candidate.Origin.SourceID, candidate.SourceEpochID, candidate.DriverGeneration, candidate.BindingID
	if source == nil || epoch == nil || generation == nil || binding == nil {
		return sourcePath{}
	}
	return sourcePath{asset: asset, source: *source, epoch: *epoch, generation: *generation, binding: *binding}
}

// ended reports whether a snapshot of the path's asset states its end: the epoch
// is retired or another epoch of the source is current, the generation is fenced,
// or the identity link of the binding is withdrawn. A record that is not there
// states nothing.
func (p sourcePath) ended(snapshots []semreg.Snapshot) bool {
	if p == (sourcePath{}) {
		return false
	}
	for _, snapshot := range snapshots {
		if snapshot.AssetID != p.asset {
			continue
		}
		if slices.ContainsFunc(snapshot.Sources, func(s semreg.SourceDescriptor) bool {
			// A source has at most one current epoch.
			return s.SourceID == p.source && (s.SourceEpochID == p.epoch) == (s.State == semreg.SourceRetired)
		}) || slices.ContainsFunc(snapshot.Fences, func(f semreg.GenerationFence) bool {
			return f.SourceID == p.source && f.SourceEpochID == p.epoch && f.DriverGeneration == p.generation
		}) || slices.ContainsFunc(snapshot.IdentityLinks, func(l semreg.IdentityLink) bool {
			return l.BindingID == p.binding && l.State == semreg.LinkWithdrawn
		}) {
			return true
		}
	}
	return false
}

// measurement is what one cut says of the fact that feeds a Measured part.
type measurement int

const (
	// measurementMissing: no usable value. It neither brings the part nor ends it.
	measurementMissing measurement = iota
	// measurementUsable: one usable value.
	measurementUsable
	// measurementWithdrawn: no usable value, and the path that the last usable value
	// was read on has withdrawn candidates alone. It ends the part.
	measurementWithdrawn
	// measurementRefused: the input tells neither a value nor its absence.
	measurementRefused
)

// measuredRow returns the row of a Measured part that a fact feeds.
func measuredRow(part composition.PartSpec) (composition.AttributeRow, bool) {
	if part.Measured {
		for _, row := range part.Attributes {
			if row.Origin == composition.OriginSemreg {
				return row, true
			}
		}
	}
	return composition.AttributeRow{}, false
}

// observations returns the facts of a resource as its rows read them. For a row of a
// Measured part it leaves out every fact that has not the resource as its one
// dimension, so that every reader of the row takes the same fact, and the declared
// candidates of the others. A document states such a value and no device observed
// it, whatever its assertion, so it is no measurement. The facts stay published, and
// one that is read keeps its conflicts.
func observations(profile composition.Profile, resource string, own []graph.LensFact) []graph.LensFact {
	own = slices.Clone(own)
	for _, part := range profile.Parts {
		row, ok := measuredRow(part)
		if !ok {
			continue
		}
		own = slices.DeleteFunc(own, func(fact graph.LensFact) bool { return rowKey(row, fact.Key) && !solelyOf(fact.Key, resource) })
		for i := range own {
			if rowKey(row, own[i].Key) {
				own[i].Candidates = slices.DeleteFunc(slices.Clone(own[i].Candidates), func(c semreg.FactCandidate) bool { return c.Origin.Kind == semreg.OriginDeclared })
			}
		}
	}
	return own
}

// measure reads the Measured parts of the resource from its cut. before gives the
// part as the last cut left it, admitted holds the published elements and snapshots
// those of the cut. It records the parts that are there now and gives each the value
// of the cut, null without one and the last one where the input is refused. A part
// without a value goes where the cut states the end of the path it was read on. It
// returns the refused inputs.
func (r *Resource) measure(profile composition.Profile, admitted map[string]struct{}, before func(role string) presence, snapshots []semreg.Snapshot) []ValueRefusal {
	var refused []ValueRefusal
	for _, part := range profile.Parts {
		row, ok := measuredRow(part)
		if !ok {
			continue
		}
		if r.measured == nil {
			r.measured, r.Values, r.Absent = map[string]presence{}, maps.Clone(r.Values), maps.Clone(r.Absent)
			if r.Values == nil {
				r.Values = map[Selector]Value{}
			}
		}
		selector := selectorOf(part.Role, row)
		was := before(part.Role)
		state, value, path, err := r.measurementOf(selector, row, was.path)
		if err != nil {
			refused = append(refused, ValueRefusal{ResourceID: r.ID, Row: rowName(part.Role, row), Element: row.Element, Reason: err.Error()})
		}
		_, published := admitted[row.Element]
		delete(r.Values, selector)
		switch state {
		case measurementUsable:
			r.measured[part.Role] = presence{there: published, begun: published || was.begun, path: path, value: &value}
			r.Values[selector] = value
			delete(r.Absent, selector)
		case measurementWithdrawn:
			r.measured[part.Role] = presence{begun: was.begun}
		case measurementRefused:
			r.measured[part.Role] = was
			if was.value != nil {
				r.Values[selector] = *was.value
				delete(r.Absent, selector)
			}
		default:
			if was.path.ended(snapshots) {
				was = presence{begun: was.begun}
			}
			was.value = nil
			r.measured[part.Role] = was
		}
	}
	return refused
}

// isMeasured reports whether a Measured part of the resource is there.
func (r Resource) isMeasured() bool {
	return r.anyMeasured(func(part presence) bool { return part.there })
}

func (r Resource) anyMeasured(is func(presence) bool) bool {
	for _, part := range r.measured {
		if is(part) {
			return true
		}
	}
	return false
}

// measurementOf returns what the cut says of the fact of a row, its encoded value
// and the path that value was read on. last is the path of the last usable value.
// A value that cannot be encoded refuses the input. The reader of the facts has
// reported it, as has one that hands over a resource without a lens and names it in
// ValueRefusals; any other value given without a lens is reported here.
func (r *Resource) measurementOf(selector Selector, row composition.AttributeRow, last sourcePath) (measurement, Value, sourcePath, error) {
	if r.profile == nil {
		// Without a lens the values and their refusals are given as they are.
		if slices.ContainsFunc(r.ValueRefusals, func(refused ValueRefusal) bool { return refused.Element == row.Element }) {
			return measurementRefused, Value{}, sourcePath{}, nil
		}
		value, ok := r.Values[selector]
		if !ok || value.Null {
			return measurementMissing, Value{}, sourcePath{}, nil
		}
		// The int16 of a Matter type is its wire form, not an accepted Go input: convert
		// reads a signed value with toInt, which refuses a Go int16 here, before the
		// bounds. Only plan.initial gives convert the SDK's form, as typed, for a mount.
		if _, err := convertRow(row, value.Value); err != nil {
			return measurementRefused, Value{}, sourcePath{}, err
		}
		if number, err := toInt(value.Value); err == nil && row.Round != nil && (number < row.Round.Minimum || number > row.Round.Maximum) {
			return measurementRefused, Value{}, sourcePath{}, fmt.Errorf("%w: %d to %d", ErrBounds, row.Round.Minimum, row.Round.Maximum)
		}
		return measurementUsable, value, sourcePath{}, nil
	}
	own := matching(row, r.facts.own)
	state, candidate := measured(own, last)
	switch state {
	case measurementUsable:
		encoded, err := r.facts.encodeCandidate(row, candidate)
		if err != nil {
			return measurementRefused, Value{}, sourcePath{}, nil
		}
		return state, Value{Value: encoded}, pathOf(own[0].AssetID, candidate), nil
	case measurementRefused:
		return state, Value{}, sourcePath{}, ErrMeasurement
	}
	return state, Value{}, sourcePath{}, nil
}

// solelyOf reports whether the resource is the one dimension of a fact key.
func solelyOf(key semreg.FactKey, resource string) bool {
	return len(key.Dimensions) == 1 && key.Dimensions[0].Value.Text != nil && *key.Dimensions[0].Value.Text == resource
}

// measured reads the facts of one measurement: its state and, where it is usable,
// the one usable candidate. A candidate that its evaluation in the cut reports as
// expired or unavailable is no value, whatever its validity. An evaluation that
// does not match its candidate refuses the input, also beside a usable candidate,
// and so does a current observation that is not valid. Without a usable value the
// candidates of last, the path of the last usable value, tell a withdrawal: those
// of other paths neither make one nor prevent it.
func measured(facts []graph.LensFact, last sourcePath) (measurement, semreg.FactCandidate) {
	switch {
	case len(facts) == 0:
		return measurementMissing, semreg.FactCandidate{}
	case len(facts) > 1 || len(facts[0].Conflicts) != 0,
		slices.ContainsFunc(facts[0].Candidates, func(c semreg.FactCandidate) bool {
			return !evaluatedOnce(c, facts[0].Evaluation) || doubtful(c, facts[0].Evaluation)
		}):
		return measurementRefused, semreg.FactCandidate{}
	}
	if candidate, ok := currentCandidate(facts); ok {
		return measurementUsable, candidate
	}
	onPath, withdrawn := 0, 0
	for _, candidate := range facts[0].Candidates {
		if candidate.Value != nil && usable(candidate) && evaluated(candidate, facts[0].Evaluation) {
			// Several candidates are usable.
			return measurementRefused, semreg.FactCandidate{}
		}
		if pathOf(facts[0].AssetID, candidate) != last {
			continue
		}
		onPath++
		if candidate.Quality.Availability == semreg.AvailabilityWithdrawn {
			withdrawn++
		}
	}
	if withdrawn > 0 && withdrawn == onPath {
		return measurementWithdrawn, semreg.FactCandidate{}
	}
	return measurementMissing, semreg.FactCandidate{}
}

// doubtful reports whether a candidate would be usable now but for its validity.
func doubtful(candidate semreg.FactCandidate, items []semreg.EvaluatedFact) bool {
	if candidate.Value == nil || candidate.Quality.Validity == semreg.ValidityGood {
		return false
	}
	candidate.Quality.Validity = semreg.ValidityGood
	return usable(candidate) && evaluated(candidate, items)
}

// evaluatedOnce reports whether the cut evaluates a candidate once and at its own
// revision.
func evaluatedOnce(candidate semreg.FactCandidate, items []semreg.EvaluatedFact) bool {
	found := 0
	for _, item := range items {
		if item.CandidateID != candidate.CandidateID {
			continue
		}
		if item.CandidateRevision != candidate.Revision {
			return false
		}
		found++
	}
	return found == 1
}

// partsThere returns the parts the resource has: the Measured ones that are there,
// and the others where it publishes an element that feeds no Measured part. A
// profile without a Measured part has all of its parts.
func (r Resource) partsThere(parts []composition.PartSpec, admitted map[string]struct{}) []composition.PartSpec {
	elements := map[string]bool{}
	for _, part := range parts {
		if row, ok := measuredRow(part); ok {
			elements[row.Element] = true
		}
	}
	if len(elements) == 0 {
		return parts
	}
	others := false
	for element := range admitted {
		others = others || !elements[element]
	}
	return slices.DeleteFunc(slices.Clone(parts), func(part composition.PartSpec) bool {
		if part.Measured {
			return !r.measured[part.Role].there
		}
		return !others
	})
}

// independent returns the settled parts of the resource. Once a Measured part has
// been there, the others come only with a value that a published fact gives one of
// them, and stay only while a published fact feeds one of them. A fact without a
// usable value and the facts of a Complete part that is left out therefore bring no
// other part, and the end of the measurement brings none either. last holds the
// values served last, which tell the parts that are there.
func (r Resource) independent(children []*partRows, last, values map[Selector]any) []*partRows {
	isMeasured := func(child *partRows) bool { _, ok := r.measured[child.Role]; return ok }
	begun := r.anyMeasured(func(part presence) bool { return part.begun })
	if !begun || slices.ContainsFunc(children, func(child *partRows) bool {
		return !isMeasured(child) && (child.valued(values) || (child.stated() && (r.beside || child.servedIn(last))))
	}) {
		return children
	}
	return slices.DeleteFunc(children, func(child *partRows) bool {
		if isMeasured(child) {
			return false
		}
		forget(child, values)
		return true
	})
}

// stated reports whether a published fact feeds a row of the part or of a part
// below it.
func (p *partRows) stated() bool {
	return slices.ContainsFunc(p.Dynamic, func(row dynamicRow) bool { return !row.Absent }) || slices.ContainsFunc(p.Children, (*partRows).stated)
}

// valued reports whether a published fact gives a row of the part or of a part
// below it a value other than null.
func (p *partRows) valued(values map[Selector]any) bool {
	return slices.ContainsFunc(p.Dynamic, func(row dynamicRow) bool { return !row.Absent && values[row.Selector] != nil }) ||
		slices.ContainsFunc(p.Children, func(child *partRows) bool { return child.valued(values) })
}

// servedIn reports whether the values served last hold a row of the part.
func (p *partRows) servedIn(last map[Selector]any) bool {
	return slices.ContainsFunc(p.Dynamic, func(row dynamicRow) bool { _, ok := last[row.Selector]; return ok })
}

// besideMeasured reports whether the endpoint has a part that is not Measured.
func (e *entry) besideMeasured() bool {
	return slices.ContainsFunc(e.rows.Children, func(child *partRows) bool { _, ok := e.resource.measured[child.Role]; return !ok })
}
