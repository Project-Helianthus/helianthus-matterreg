package node

import (
	"errors"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"
	"thingfabric.dev/go-fabric/cluster/spec"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

func symbols(namespace string, tokens ...string) semreg.Value {
	out := semreg.Value{Kind: semreg.ValueSymbols}
	for _, token := range tokens {
		out.Symbols = append(out.Symbols, semreg.Symbol{Namespace: semreg.DefinitionID(namespace), Token: token, Known: true})
	}
	return out
}

func plainText(v string) semreg.Value { return semreg.Value{Kind: semreg.ValueText, Text: &v} }

// stated is a usable fact of a resource. dimensions are pairs of an identifier
// and a symbol token or an integer.
func stated(subject, element string, value semreg.Value, dimensions ...any) graph.LensFact {
	fact := graph.LensFact{Subject: semreg.ResourceID(subject), AssetID: "asset.synthetic", Key: semreg.FactKey{
		PackID: "synthetic.pack", PackVersion: "1.0.0", FactID: semreg.DefinitionID(element),
	}}
	for i := 0; i < len(dimensions); i += 2 {
		id := dimensions[i].(string)
		held := quantity("0", 0, "unit.one")
		if token, ok := dimensions[i+1].(string); ok {
			held = symbol(id, token, true)
		} else {
			held.Quantity.Number.Coefficient = strconv.Itoa(dimensions[i+1].(int))
		}
		fact.Key.Dimensions = append(fact.Key.Dimensions, semreg.Dimension{ID: semreg.DefinitionID(id), Value: held})
	}
	fact.Candidates = []semreg.FactCandidate{{CandidateID: "candidate.synthetic", Value: &value, Quality: semreg.Quality{
		Assertion: semreg.AssertionObserved, Qualification: semreg.QualificationQualified, Promotion: semreg.PromotionPromoted,
		Validity: semreg.ValidityGood, Availability: semreg.AvailabilityAvailable, Freshness: semreg.FreshnessFresh,
	}}}
	fact.Evaluation = []semreg.EvaluatedFact{{CandidateID: "candidate.synthetic", Freshness: semreg.FreshnessFresh, EffectiveAvailability: semreg.AvailabilityAvailable}}
	return fact
}

func unusable(fact graph.LensFact) graph.LensFact {
	fact.Evaluation = nil
	return fact
}

func kelvin(coefficient string) semreg.Value { return quantity(coefficient, -2, "unit.kelvin") }

// Each qualifier is compared by its dimension and its value. Mutations caught:
// only the first qualifier compared, an integer dimension never equal.
func TestEveryQualifierOfARowIsCompared(t *testing.T) {
	row := composition.AttributeRow{Element: "a.energy", Qualifiers: []composition.Qualifier{{Dimension: "d.period", Value: "day"}, {Dimension: "d.offset", Value: "0"}}}
	for name, tc := range map[string]struct {
		dimensions []any
		want       bool
	}{
		"both":              {[]any{"d.period", "day", "d.offset", 0}, true},
		"with another":      {[]any{"d.period", "day", "d.offset", 0, "d.other", "x"}, true},
		"another symbol":    {[]any{"d.period", "month", "d.offset", 0}, false},
		"another integer":   {[]any{"d.period", "day", "d.offset", 1}, false},
		"no symbol":         {[]any{"d.offset", 0}, false},
		"no integer":        {[]any{"d.period", "day"}, false},
		"another dimension": {[]any{"d.period", "day", "d.other", 0}, false},
	} {
		if got := rowKey(row, stated("r", "a.energy", boolean(true), tc.dimensions...).Key); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	for name, value := range map[string]semreg.Value{
		"unknown symbol": symbol("d", "day", false), "fraction": quantity("5", -1, "unit.one"), "boolean": boolean(true), "not a number": quantity("x", 0, "unit.one"),
	} {
		if text, ok := dimensionText(value); ok {
			t.Errorf("%s reads as %q", name, text)
		}
	}
	if text, ok := dimensionText(quantity("2", 1, "unit.one")); !ok || text != "20" {
		t.Errorf("integer with an exponent reads as %q", text)
	}
}

// Mutations caught: a tie rounded up or away from zero, truncation of a negative
// value, an exclusive bound, a rounded value without bounds.
func TestARowWithBoundsRoundsToTheNearestStep(t *testing.T) {
	row := composition.AttributeRow{Encoder: encoderKelvinToCentiCelsus, Round: &composition.Range{Minimum: -300, Maximum: 2151}}
	for _, tc := range []struct {
		coefficient string
		exponent    int32
		want        any
		err         error
	}{
		{"294655", -3, int64(2150), nil},
		{"294645", -3, int64(2150), nil},
		{"294646", -3, int64(2150), nil},
		{"294664", -3, int64(2151), nil},
		{"294665", -3, nil, ErrBounds},
		{"273145", -3, int64(0), nil},
		{"273135", -3, int64(-2), nil},
		{"273136", -3, int64(-1), nil},
		{"27015", -2, int64(-300), nil},
		{"27014", -2, nil, ErrBounds},
	} {
		got, err := encode(row, quantity(tc.coefficient, tc.exponent, "unit.kelvin"))
		if !errors.Is(err, tc.err) || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%se%d: %v, %v; want %v, %v", tc.coefficient, tc.exponent, got, err, tc.want, tc.err)
		}
	}
	row.Round = nil
	if _, err := encode(row, quantity("294655", -3, "unit.kelvin")); !errors.Is(err, ErrInexact) {
		t.Errorf("a row without bounds rounds: %v", err)
	}
}

// Mutations caught: an unknown symbol skipped, entries in the order of the set,
// one entry twice for two symbols that share it, a list below its minimum.
func TestSymbolSetsBecomeBitsAndEntries(t *testing.T) {
	bits := composition.AttributeRow{Encoder: encoderSymbolsToBits, Symbols: map[string]uint64{"a.heater.one": 1, "a.heater.two": 4}}
	entries := composition.AttributeRow{Encoder: encoderSymbolsToEntries, Minimum: 2, Entries: []composition.Entry{
		{Symbols: []string{"a.mode.off"}, Value: "off"}, {Symbols: []string{"a.mode.manual", "a.mode.on"}, Value: "manual"},
	}}
	unknown := symbols("a.heater", "one")
	unknown.Symbols[0].Known = false
	for name, tc := range map[string]struct {
		row   composition.AttributeRow
		value semreg.Value
		want  any
		err   error
	}{
		"no bits":           {bits, symbols("a.heater"), uint64(0), nil},
		"two bits":          {bits, symbols("a.heater", "one", "two"), uint64(5), nil},
		"no such bit":       {bits, symbols("a.heater", "one", "three"), nil, ErrNoSymbol},
		"unknown bit":       {bits, unknown, nil, ErrNoSymbol},
		"bits of a symbol":  {bits, symbol("a.heater", "one", true), nil, ErrKind},
		"ordered entries":   {entries, symbols("a.mode", "on", "off"), []any{"off", "manual"}, nil},
		"shared entry":      {entries, symbols("a.mode", "on", "manual", "off"), []any{"off", "manual"}, nil},
		"too few entries":   {entries, symbols("a.mode", "on", "manual"), nil, ErrEntries},
		"no such entry":     {entries, symbols("a.mode", "off", "eco"), nil, ErrNoSymbol},
		"entries of a text": {entries, plainText("off"), nil, ErrKind},
	} {
		got, err := encode(tc.row, tc.value)
		if !errors.Is(err, tc.err) || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %#v, %v; want %#v, %v", name, got, err, tc.want, tc.err)
		}
	}
}

// Mutations caught: a current value served though the resource does not list it.
func TestASymbolIsServedOnlyWhereTheResourceListsIt(t *testing.T) {
	row := composition.AttributeRow{Element: "a.mode", Encoder: encoderSymbolToEnum, Choices: "a.offered", Symbols: map[string]uint64{"a.mode.eco": 2}}
	candidate := stated("r", "a.mode", symbol("a.mode", "eco", true)).Candidates[0]
	offered := stated("r", "a.offered", symbols("a.offered", "a.offered.eco", "a.offered.off"))
	for name, tc := range map[string]struct {
		own []graph.LensFact
		err error
	}{
		"listed":          {[]graph.LensFact{offered}, nil},
		"not listed":      {[]graph.LensFact{stated("r", "a.offered", symbols("a.offered", "off"))}, ErrChoice},
		"no list":         {nil, ErrChoice},
		"no usable list":  {[]graph.LensFact{unusable(offered)}, ErrChoice},
		"list not a set":  {[]graph.LensFact{stated("r", "a.offered", symbol("a.offered", "eco", true))}, ErrChoice},
		"another element": {[]graph.LensFact{stated("r", "a.other", symbols("a.offered", "eco"))}, ErrChoice},
	} {
		got, err := facts{own: tc.own}.encodeCandidate(row, candidate)
		if !errors.Is(err, tc.err) || (err == nil && got != uint64(2)) {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
}

// Mutations caught: a contained fact that feeds a row of the resource's own
// subject, several contained facts taken as one, the fallback read beside a
// published fact.
func TestWhichFactsStateARow(t *testing.T) {
	row := composition.AttributeRow{Element: "a.power", Fallback: "a.other"}
	mine, theirs := stated("r", "a.power", boolean(true)), stated("part", "a.power", boolean(false))
	own := row
	own.Own = true
	for name, tc := range map[string]struct {
		facts   facts
		row     composition.AttributeRow
		found   int
		usable  bool
		element string
	}{
		"own fact":               {facts{own: []graph.LensFact{mine}, contained: []graph.LensFact{theirs}}, row, 1, true, "a.power"},
		"contained fact":         {facts{contained: []graph.LensFact{theirs}}, row, 1, true, "a.power"},
		"two contained facts":    {facts{contained: []graph.LensFact{theirs, theirs}}, row, 2, false, "a.power"},
		"contained, own subject": {facts{contained: []graph.LensFact{theirs}}, own, 0, true, "a.other"},
		"nothing":                {facts{}, row, 0, true, "a.other"},
		"unusable fact":          {facts{own: []graph.LensFact{unusable(mine)}}, row, 1, true, "a.power"},
	} {
		found, usable := tc.facts.stating(tc.row)
		if len(found) != tc.found || usable != tc.usable || tc.facts.source(tc.row).Element != tc.element {
			t.Errorf("%s: %d facts, usable %v, from %s", name, len(found), usable, tc.facts.source(tc.row).Element)
		}
	}
	profile := composition.Profile{Attributes: []composition.AttributeRow{{Origin: composition.OriginSemreg, Element: "a.power", Fallback: "a.other"}}}
	for element, want := range map[string]bool{"a.power": true, "a.other": true, "a.third": false} {
		if names(profile, stated("part", element, boolean(true)).Key) != want {
			t.Errorf("%s named: %v", element, !want)
		}
	}
	profile.Attributes[0].Own = true
	if names(profile, theirs.Key) {
		t.Error("a row of the resource's own subject names the fact of a part")
	}
}

// The identity of a fact is its subject, its asset and its key; each is varied
// alone. Mutations caught: a member of the identity left out, so that a fact of
// another resource, asset or element is dropped.
func TestAFactOfTwoLensesIsKeptOnce(t *testing.T) {
	base := stated("r", "a.power", boolean(true), "d.period", "day")
	if got := joinFacts([]graph.LensFact{base}, []graph.LensFact{base, base}); len(got) != 1 {
		t.Fatalf("%d facts", len(got))
	}
	for name, change := range map[string]func(*graph.LensFact){
		"subject":      func(f *graph.LensFact) { f.Subject = "other" },
		"asset":        func(f *graph.LensFact) { f.AssetID = "asset.other" },
		"pack":         func(f *graph.LensFact) { f.Key.PackID = "synthetic.other" },
		"pack version": func(f *graph.LensFact) { f.Key.PackVersion = "2.0.0" },
		"element":      func(f *graph.LensFact) { f.Key.FactID = "a.other" },
		"dimension": func(f *graph.LensFact) {
			f.Key.Dimensions = stated("r", "a", boolean(true), "d.other", "day").Key.Dimensions
		},
		"dimension value": func(f *graph.LensFact) {
			f.Key.Dimensions = stated("r", "a", boolean(true), "d.period", "month").Key.Dimensions
		},
	} {
		other := base
		change(&other)
		first := []graph.LensFact{base}
		if got := joinFacts(first, []graph.LensFact{other, base}); len(got) != 2 || len(first) != 1 {
			t.Errorf("%s: %d facts", name, len(got))
		}
	}
}

// Mutations caught: the limits of the first record taken though another one is
// selected, or though none or two match.
func TestARowReadsTheOneSelectedRecord(t *testing.T) {
	row := composition.AttributeRow{ClusterID: 0x0201, AttributeID: 0x0003, Element: "a.minimum", Encoder: encoderKelvinToCentiCelsus,
		Record: &composition.Record{Dimension: "d.record", Element: "a.value", Equals: 0x0012}}
	setpoint := Selector{PartRole: "p", ClusterID: 0x0201, AttributeID: 0x0012}
	value := func(record int, coefficient string) graph.LensFact {
		return stated("r", "a.value", kelvin(coefficient), "d.record", record)
	}
	minimum := func(record int) graph.LensFact {
		return stated("r", "a.minimum", kelvin("30315"), "d.record", record)
	}
	for name, tc := range map[string]struct {
		own    []graph.LensFact
		values map[Selector]Value
		want   string
	}{
		"second record":     {[]graph.LensFact{value(1, "31315"), value(2, "32315"), minimum(1), minimum(2)}, map[Selector]Value{setpoint: {Value: int64(5000)}}, "2"},
		"no record":         {[]graph.LensFact{value(1, "31315"), minimum(1)}, map[Selector]Value{setpoint: {Value: int64(5000)}}, ""},
		"two records":       {[]graph.LensFact{value(1, "32315"), value(2, "32315"), minimum(1), minimum(2)}, map[Selector]Value{setpoint: {Value: int64(5000)}}, ""},
		"unusable record":   {[]graph.LensFact{unusable(value(1, "32315")), value(2, "32315"), minimum(1), minimum(2)}, map[Selector]Value{setpoint: {Value: int64(5000)}}, "2"},
		"no setpoint":       {[]graph.LensFact{value(1, "32315"), minimum(1)}, map[Selector]Value{}, ""},
		"another part":      {[]graph.LensFact{value(1, "32315"), minimum(1)}, map[Selector]Value{{ClusterID: 0x0201, AttributeID: 0x0012}: {Value: int64(5000)}}, ""},
		"without dimension": {[]graph.LensFact{stated("r", "a.value", kelvin("32315")), minimum(1)}, map[Selector]Value{setpoint: {Value: int64(5000)}}, ""},
		"no such limit":     {[]graph.LensFact{value(2, "32315"), minimum(1)}, map[Selector]Value{setpoint: {Value: int64(5000)}}, ""},
	} {
		got := ""
		for _, fact := range (facts{own: tc.own}).recordFacts(row, tc.values, "p") {
			record, _ := dimensionOf(fact.Key, "d.record")
			got += record
		}
		if got != tc.want {
			t.Errorf("%s: records %q, want %q", name, got, tc.want)
		}
	}
}

// Mutations caught: entries in the order of the text, an entry without one of
// its members, more entries than the list takes, a refused member served.
func TestAListHasOneEntryForEachValueOfItsDimension(t *testing.T) {
	member := func(field, element string) composition.AttributeRow {
		return composition.AttributeRow{ClusterID: 0x0098, AttributeID: 5, Field: "List[]." + field, Element: element, Encoder: encoderSecond, Each: "d.index", Maximum: 2}
	}
	rows := []composition.AttributeRow{member("Min", "a.minimum"), member("Max", "a.maximum")}
	at := func(element string, index int, seconds string) graph.LensFact {
		return stated("r", element, quantity(seconds, 0, "unit.second"), "d.index", index)
	}
	selector := Selector{PartRole: "p", ClusterID: 0x0098, AttributeID: 5, Field: "List"}
	entry := func(minimum, maximum int64) any { return map[string]any{"Min": minimum, "Max": maximum} }
	for name, tc := range map[string]struct {
		own     []graph.LensFact
		want    any
		absent  bool
		refusal string
	}{
		"ascending":       {[]graph.LensFact{at("a.minimum", 10, "3"), at("a.maximum", 10, "4"), at("a.minimum", 9, "1"), at("a.maximum", 9, "2")}, []any{entry(1, 2), entry(3, 4)}, false, ""},
		"without member":  {[]graph.LensFact{at("a.minimum", 1, "1"), at("a.maximum", 1, "2"), at("a.minimum", 2, "3")}, []any{entry(1, 2)}, false, ""},
		"unusable member": {[]graph.LensFact{at("a.minimum", 1, "1"), unusable(at("a.maximum", 1, "2"))}, nil, true, ""},
		"no index":        {[]graph.LensFact{stated("r", "a.minimum", quantity("1", 0, "unit.second")), stated("r", "a.maximum", quantity("2", 0, "unit.second"))}, nil, true, ""},
		"nothing":         {nil, nil, true, ""},
		"too many": {[]graph.LensFact{at("a.minimum", 1, "1"), at("a.maximum", 1, "2"), at("a.minimum", 2, "1"), at("a.maximum", 2, "2"), at("a.minimum", 3, "1"), at("a.maximum", 3, "2")},
			nil, false, ErrEntries.Error()},
		"inexact member": {[]graph.LensFact{at("a.minimum", 1, "1"), stated("r", "a.maximum", quantity("25", -1, "unit.second"), "d.index", 1)}, nil, true, ErrInexact.Error()},
	} {
		resource := Resource{ID: "r", Values: map[Selector]Value{}, Absent: map[Selector]struct{}{}}
		facts{own: tc.own}.collectLists(&resource, "p", rows)
		_, absent := resource.Absent[selector]
		refusal := ""
		if len(resource.ValueRefusals) > 0 {
			refusal = resource.ValueRefusals[0].Reason
		}
		if !reflect.DeepEqual(resource.Values[selector].Value, tc.want) || absent != tc.absent || refusal != tc.refusal {
			t.Errorf("%s: %v, absent %v, refusal %q", name, resource.Values[selector].Value, absent, refusal)
		}
	}
}

func TestTheFormsOfATimeZone(t *testing.T) {
	at := time.Date(2026, time.July, 1, 0, 0, 0, 0, time.UTC)
	for text, want := range map[string]int{
		"Europe/Berlin": 7200, "UTC": 0, "Z": 0, "+02:00": 7200, "-03:30": -12600, "PT2H": 7200, "-PT3H30M": -12600, "+PT45M": 2700, "PT0H": 0,
	} {
		zone, ok := zoneOf(text)
		if !ok {
			t.Errorf("%s is not read", text)
			continue
		}
		if _, offset := at.In(zone).Zone(); offset != want {
			t.Errorf("%s has the offset %d, want %d", text, offset, want)
		}
	}
	for _, text := range []string{"", "Local", "PT", "+2", "Synthetic/Nowhere"} {
		if zone, ok := zoneOf(text); ok {
			t.Errorf("%q reads as %v", text, zone)
		}
	}
}

func point(at time.Time) semreg.TimePoint {
	return semreg.TimePoint{ClockID: clockUTC, UnixNanoseconds: semreg.Int64(strconv.FormatInt(at.UnixNano(), 10))}
}

// Mutations caught: midnight of UTC in place of the zone of the meter, a fixed
// 24 hours in place of the calendar day, the time of receipt in place of the
// time of the observation, another clock taken as UTC.
func TestTheDayOfAnObservationStartsAtLocalMidnight(t *testing.T) {
	berlin, ok := zoneOf("Europe/Berlin")
	if !ok {
		t.Fatal("no time zone database")
	}
	f := facts{zone: func(element string) (*time.Location, bool) { return berlin, element == "a.zone" }}
	seconds := func(at time.Time) int64 { return at.Unix() - matterEpoch.Unix() }
	noon := time.Date(2026, time.March, 29, 12, 0, 0, 0, berlin)
	midnight := time.Date(2026, time.March, 29, 0, 0, 0, 0, berlin)
	if noon.Sub(midnight) != 11*time.Hour {
		t.Fatalf("the synthetic day has no clock change: %v", noon.Sub(midnight))
	}
	other, later := point(noon), point(noon.Add(time.Hour))
	other.ClockID = "clock.other"
	first := point(noon)
	early, exact := point(time.Date(1999, time.June, 1, 12, 0, 0, 0, berlin)), point(midnight)
	for name, tc := range map[string]struct {
		times      semreg.Times
		zone       string
		start, end int64
		err        error
	}{
		"received":          {semreg.Times{ReceivedAt: first}, "a.zone", seconds(midnight), seconds(noon), nil},
		"source first":      {semreg.Times{SourceAt: &first, ReceivedAt: later}, "a.zone", seconds(midnight), seconds(noon), nil},
		"phenomenon first":  {semreg.Times{PhenomenonAt: &first, SourceAt: &later, ReceivedAt: later}, "a.zone", seconds(midnight), seconds(noon), nil},
		"another clock":     {semreg.Times{ReceivedAt: other}, "a.zone", 0, 0, ErrTime},
		"no zone":           {semreg.Times{ReceivedAt: first}, "a.other", 0, 0, ErrTime},
		"no time":           {semreg.Times{}, "a.zone", 0, 0, ErrTime},
		"before the epoch":  {semreg.Times{ReceivedAt: early}, "a.zone", 0, 0, ErrTime},
		"at local midnight": {semreg.Times{ReceivedAt: exact}, "a.zone", 0, 0, ErrTime},
	} {
		for encoder, want := range map[string]int64{encoderLocalMidnight: tc.start, encoderObservationTime: tc.end} {
			got, err := f.encodeCandidate(composition.AttributeRow{Encoder: encoder, Zone: tc.zone}, semreg.FactCandidate{Times: tc.times})
			if !errors.Is(err, tc.err) || (err == nil && got != want) {
				t.Errorf("%s, %s: %v, %v; want %d, %v", name, encoder, got, err, want, tc.err)
			}
		}
	}
}

// Every member of the measuring relation is varied alone. Mutations caught: a
// relation of another type, plane or resource taken as the meter, the first of
// two meters chosen.
func TestTheZoneIsThatOfTheOneMeter(t *testing.T) {
	relation := func(change func(*graph.LensRelation)) graph.LensRelation {
		out := graph.LensRelation{From: "meter", To: "r", InPlane: true, CoreType: graph.CoreMeasures, Orientation: graph.OrientationAsCore}
		change(&out)
		return out
	}
	same := func(*graph.LensRelation) {}
	zone := stated("meter", "a.zone", plainText("+02:00"))
	for name, tc := range map[string]struct {
		relations []graph.LensRelation
		facts     []graph.LensFact
		want      bool
	}{
		"meter":          {[]graph.LensRelation{relation(same)}, []graph.LensFact{zone}, true},
		"stated twice":   {[]graph.LensRelation{relation(same), relation(same)}, []graph.LensFact{zone}, true},
		"inverse":        {[]graph.LensRelation{relation(func(r *graph.LensRelation) { r.Orientation, r.From, r.To = graph.OrientationInverse, "r", "meter" })}, []graph.LensFact{zone}, true},
		"the other way":  {[]graph.LensRelation{relation(func(r *graph.LensRelation) { r.Orientation = graph.OrientationInverse })}, []graph.LensFact{zone}, false},
		"not in plane":   {[]graph.LensRelation{relation(func(r *graph.LensRelation) { r.InPlane = false })}, []graph.LensFact{zone}, false},
		"another type":   {[]graph.LensRelation{relation(func(r *graph.LensRelation) { r.CoreType = graph.CoreContains })}, []graph.LensFact{zone}, false},
		"another target": {[]graph.LensRelation{relation(func(r *graph.LensRelation) { r.To = "other" })}, []graph.LensFact{zone}, false},
		"two meters":     {[]graph.LensRelation{relation(same), relation(func(r *graph.LensRelation) { r.From = "second" })}, []graph.LensFact{zone}, false},
		"no meter":       {nil, []graph.LensFact{zone}, false},
		"another fact":   {[]graph.LensRelation{relation(same)}, []graph.LensFact{stated("meter", "a.other", plainText("+02:00"))}, false},
		"own fact":       {[]graph.LensRelation{relation(same)}, []graph.LensFact{stated("r", "a.zone", plainText("+02:00"))}, false},
		"not a text":     {[]graph.LensRelation{relation(same)}, []graph.LensFact{stated("meter", "a.zone", boolean(true))}, false},
	} {
		if _, ok := zonesOf("r", newSite(graph.LensResult{Relations: tc.relations, Facts: tc.facts}, graph.LensResult{}))("a.zone"); ok != tc.want {
			t.Errorf("%s: %v", name, ok)
		}
	}
}

// Mutations caught: only the first element or value of a rule read, the value of
// another attribute, cluster or part taken.
func TestAFeatureFollowsItsElementsAndValues(t *testing.T) {
	row := composition.AttributeRow{ClusterID: 0x0200, Features: []composition.FeatureRule{
		{Mask: 1, Elements: []string{"a.one", "a.two"}},
		{Mask: 8, Elements: []string{"a.three"}, Values: []composition.AttributeValues{{AttributeID: 0x0011, Values: []uint64{1, 2}}, {AttributeID: 0x0020, Values: []uint64{2}}}},
	}}
	at := func(part string, cluster, attribute uint32) Selector {
		return Selector{PartRole: part, ClusterID: cluster, AttributeID: attribute}
	}
	for name, tc := range map[string]struct {
		elements []string
		values   map[Selector]any
		want     uint32
	}{
		"nothing":           {nil, nil, 0},
		"first element":     {[]string{"a.one"}, nil, 1},
		"second element":    {[]string{"a.two"}, nil, 1},
		"both rules":        {[]string{"a.one", "a.three"}, nil, 9},
		"value":             {nil, map[Selector]any{at("p", 0x0200, 0x0011): uint8(2)}, 8},
		"second attribute":  {nil, map[Selector]any{at("p", 0x0200, 0x0020): int64(2)}, 8},
		"another value":     {nil, map[Selector]any{at("p", 0x0200, 0x0011): uint8(3), at("p", 0x0200, 0x0020): uint8(1)}, 0},
		"another attribute": {nil, map[Selector]any{at("p", 0x0200, 0x0012): uint8(2)}, 0},
		"another cluster":   {nil, map[Selector]any{at("p", 0x0201, 0x0011): uint8(2)}, 0},
		"another part":      {nil, map[Selector]any{at("q", 0x0200, 0x0011): uint8(2)}, 0},
		"not a number":      {nil, map[Selector]any{at("p", 0x0200, 0x0011): "2"}, 0},
	} {
		admitted := func(_ Selector, element string) bool { return slices.Contains(tc.elements, element) }
		known := func(s Selector) (any, bool) { value, ok := tc.values[s]; return value, ok }
		if got := featuresOf("p", row, admitted, known); got != tc.want {
			t.Errorf("%s: %#x, want %#x", name, got, tc.want)
		}
	}
}

// Mutations caught: a limit equal to the value dropped, the wrong side of the
// value compared, a dropped limit without a declared value still served, a user
// limit not compared with the absolute limit that is left.
func TestALimitThatExcludesItsValueIsNotServed(t *testing.T) {
	at := func(attribute uint32) Selector { return Selector{ClusterID: 0x0201, AttributeID: attribute} }
	limit := func(attribute uint32, upper bool, declared any) dynamicRow {
		return dynamicRow{Selector: at(attribute), Row: composition.AttributeRow{MatterType: "temperature", Declared: declared, Limit: &composition.Limit{Of: 0x0012, Upper: upper}}}
	}
	for name, tc := range map[string]struct {
		values, want map[Selector]any
	}{
		"inside": {
			map[Selector]any{at(0x12): int16(2100), at(3): int16(500), at(4): int16(3500), at(0x15): int16(2100), at(0x16): int16(2100)},
			map[Selector]any{at(0x12): int16(2100), at(3): int16(500), at(4): int16(3500), at(0x15): int16(2100), at(0x16): int16(2100)},
		},
		"outside": {
			map[Selector]any{at(0x12): int16(2100), at(3): int16(2101), at(4): int16(2099), at(0x15): int16(2101), at(0x16): int16(2099)},
			map[Selector]any{at(0x12): int16(2100), at(3): int16(-5000), at(4): int16(15000)},
		},
		"user limits outside the absolute": {
			map[Selector]any{at(0x12): int16(2100), at(3): int16(500), at(4): int16(2500), at(0x15): int16(499), at(0x16): int16(2501)},
			map[Selector]any{at(0x12): int16(2100), at(3): int16(500), at(4): int16(2500)},
		},
		"user limits equal to the absolute": {
			map[Selector]any{at(0x12): int16(2100), at(3): int16(500), at(4): int16(2500), at(0x15): int16(500), at(0x16): int16(2500)},
			map[Selector]any{at(0x12): int16(2100), at(3): int16(500), at(4): int16(2500), at(0x15): int16(500), at(0x16): int16(2500)},
		},
		"user limits inside the declared absolute": {
			map[Selector]any{at(0x12): int16(2100), at(3): int16(2200), at(4): int16(2000), at(0x15): int16(700), at(0x16): int16(3000)},
			map[Selector]any{at(0x12): int16(2100), at(3): int16(-5000), at(4): int16(15000), at(0x15): int16(700), at(0x16): int16(3000)},
		},
		"no value": {
			map[Selector]any{at(3): int16(2101), at(0x16): int16(2099)},
			map[Selector]any{at(3): int16(2101), at(0x16): int16(2099)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			rows := &partRows{Dynamic: []dynamicRow{{Selector: at(0x12)}, limit(3, false, -5000), limit(4, true, 15000), limit(0x15, false, nil), limit(0x16, true, nil)}}
			values := maps.Clone(tc.values)
			if err := applyLimits(rows, values); err != nil {
				t.Fatal(err)
			}
			if len(values) != len(tc.want) {
				t.Fatalf("values %v, want %v", values, tc.want)
			}
			for selector, want := range tc.want {
				got, isNumber := number(values[selector])
				if expected, _ := number(want); !isNumber || got != expected {
					t.Errorf("%#x is %v, want %v", selector.AttributeID, values[selector], want)
				}
			}
			for _, user := range []uint32{0x15, 0x16} {
				_, given := tc.values[at(user)]
				_, kept := tc.want[at(user)]
				served := slices.ContainsFunc(rows.Dynamic, func(r dynamicRow) bool { return r.AttributeID == user })
				if given && served != kept {
					t.Errorf("the user limit %#x is served: %v, want %v", user, served, kept)
				}
			}
		})
	}
}

// refusingSetter is a server that refuses the values set while refuses is true.
type refusingSetter struct {
	refuses bool
	held    map[uint32]any
}

func (s *refusingSetter) SetAttributes(values map[uint32]any) error {
	if s.refuses {
		return errors.New("refused")
	}
	maps.Copy(s.held, values)
	return nil
}

// Mutation caught: a refused refresh forgets the write, so the value written
// stays after the refusal ends.
func TestARefusedRefreshKeepsTheWrite(t *testing.T) {
	setpoint := Selector{ClusterID: 0x0201, AttributeID: 0x0012}
	server := &refusingSetter{refuses: true, held: map[uint32]any{0x0012: int16(2237)}}
	mount := &Mount{Servers: map[string]map[uint32]spec.AttributeSetter{"": {0x0201: server}}}
	values := map[Selector]any{setpoint: int16(2250)}
	b := &Bridge{mounted: map[string]*entry{"r": {
		mount: mount, rows: &partRows{Dynamic: []dynamicRow{{Selector: setpoint}}}, applied: maps.Clone(values),
	}}}
	mount.markWritten("", 0x0201)
	var report Report
	b.updateValues(map[string]plan{"r": {values: values}}, &report)
	if len(report.Refused) != 1 {
		t.Fatalf("refusals %+v", report.Refused)
	}
	server.refuses = false
	b.updateValues(map[string]plan{"r": {values: values}}, &report)
	if got := server.held[0x0012]; got != int16(2250) {
		t.Errorf("the server holds %v, want the value read back", got)
	}
}

func joinedBy(definition, from, to string) graph.LensRelation {
	return graph.LensRelation{
		Definition: semreg.PackElement(semreg.DefinitionRef{ID: semreg.DefinitionID(definition)}), From: semreg.ResourceID(from), To: semreg.ResourceID(to),
		InPlane: true, CoreType: graph.CoreGroups, Orientation: graph.OrientationAsCore,
	}
}

func contains(from, to string) graph.LensRelation {
	out := joinedBy("a.contains", from, to)
	out.CoreType = graph.CoreContains
	return out
}

// Each part of the sign reference and of the quality reasons is varied alone.
// Mutations caught: a value without a stated direction kept, only the first
// reason read, another reason taken for it, export kept or import negated, the
// candidate of the lens changed in place.
func TestTheSignOfAValueFollowsItsStatedDirection(t *testing.T) {
	row := composition.AttributeRow{Sign: &composition.Sign{Import: []string{"a.supplies"}, Export: []string{"a.generates"}}}
	along := func(id string) *graph.LensSign {
		ref := semreg.PackElement(semreg.DefinitionRef{ID: semreg.DefinitionID(id)})
		return &graph.LensSign{Relation: &ref}
	}
	unstated := []semreg.DefinitionID{semreg.ReasonDirectionUnstated}
	power := quantity("1500", 0, "unit.watt")
	for name, tc := range map[string]struct {
		row     composition.AttributeRow
		sign    *graph.LensSign
		value   semreg.Value
		want    string
		err     error
		reasons []semreg.DefinitionID
	}{
		"no rule":          {composition.AttributeRow{}, nil, power, "1500", nil, nil},
		"import":           {row, along("a.supplies"), power, "1500", nil, nil},
		"export":           {row, along("a.generates"), power, "-1500", nil, nil},
		"negative export":  {row, along("a.generates"), quantity("-2", 0, "unit.watt"), "2", nil, nil},
		"zero":             {row, along("a.generates"), quantity("0", 0, "unit.watt"), "0", nil, nil},
		"another relation": {row, along("a.other"), power, "", ErrSign, nil},
		"unstated import":  {row, along("a.supplies"), power, "", ErrSign, unstated},
		"unstated export":  {row, along("a.generates"), power, "", ErrSign, unstated},
		"unstated second":  {row, along("a.supplies"), power, "", ErrSign, []semreg.DefinitionID{"quality.reason.other", semreg.ReasonDirectionUnstated}},
		"another reason":   {row, along("a.supplies"), power, "1500", nil, []semreg.DefinitionID{"quality.reason.other"}},
		"no relation":      {row, &graph.LensSign{}, power, "", ErrSign, nil},
		"no reference":     {row, nil, power, "", ErrSign, nil},
		"not a quantity":   {row, along("a.generates"), boolean(true), "", ErrKind, nil},
		"not a number":     {row, along("a.generates"), quantity("x", 0, "unit.watt"), "", ErrNumber, nil},
	} {
		value := tc.value
		got, err := signed(tc.row, graph.LensFact{Sign: tc.sign}, semreg.FactCandidate{Value: &value, Quality: semreg.Quality{Reasons: tc.reasons}})
		if !errors.Is(err, tc.err) || (err == nil && got.Value.Quantity.Number.Coefficient != tc.want) {
			t.Errorf("%s: %+v, %v; want %s, %v", name, got.Value, err, tc.want, tc.err)
		}
		if !reflect.DeepEqual(value, tc.value) {
			t.Errorf("%s: the value of the lens changed", name)
		}
	}
}

// Mutations caught: the length of a text counted in characters, an exclusive
// bound, another clock taken, a time before or after the epoch wrapped.
func TestTextsAndTimesHaveBounds(t *testing.T) {
	text := composition.AttributeRow{Encoder: encoderText, Round: &composition.Range{Minimum: 1, Maximum: 4}}
	unbounded := composition.AttributeRow{Encoder: encoderText}
	epoch := composition.AttributeRow{Encoder: encoderEpochSecond}
	at := func(when time.Time, nanoseconds int64) semreg.Value {
		held := point(when)
		held.UnixNanoseconds = semreg.Int64(strconv.FormatInt(when.Unix()*int64(time.Second)+nanoseconds, 10))
		return semreg.Value{Kind: semreg.ValueTime, Time: &held}
	}
	other := at(matterEpoch, 0)
	other.Time.ClockID = "clock.other"
	last := matterEpoch.Add(math.MaxUint32 * time.Second)
	for name, tc := range map[string]struct {
		row   composition.AttributeRow
		value semreg.Value
		want  any
		err   error
	}{
		"text":              {text, plainText("AAA"), "AAA", nil},
		"longest text":      {text, plainText("AAAA"), "AAAA", nil},
		"too long":          {text, plainText("AAAAA"), nil, ErrBounds},
		"too many bytes":    {text, plainText("ééé"), nil, ErrBounds},
		"empty":             {text, plainText(""), nil, ErrBounds},
		"no bounds":         {unbounded, plainText(""), "", nil},
		"not a text":        {text, boolean(true), nil, ErrKind},
		"epoch":             {epoch, at(matterEpoch, 0), int64(0), nil},
		"nearest below":     {epoch, at(matterEpoch, 5_400_000_000), int64(5), nil},
		"nearest above":     {epoch, at(matterEpoch, 5_600_000_000), int64(6), nil},
		"last second":       {epoch, at(last, 0), int64(math.MaxUint32), nil},
		"after the last":    {epoch, at(last, int64(time.Second)), nil, ErrClock},
		"before the epoch":  {epoch, at(matterEpoch, -int64(time.Second)), nil, ErrClock},
		"another clock":     {epoch, other, nil, ErrClock},
		"not a time":        {epoch, boolean(true), nil, ErrKind},
		"a text, not a set": {epoch, plainText("5"), nil, ErrKind},
	} {
		got, err := encode(tc.row, tc.value)
		if !errors.Is(err, tc.err) || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, %v; want %v, %v", name, got, err, tc.want, tc.err)
		}
	}
	when := matterEpoch.Add(90 * time.Second)
	got, err := facts{}.encodeCandidate(composition.AttributeRow{Encoder: encoderObservationTime}, semreg.FactCandidate{Times: semreg.Times{ReceivedAt: point(when)}})
	if err != nil || got != int64(90) {
		t.Errorf("the time of an observation without a zone: %v, %v", got, err)
	}
}

// Every member of a hop and of the relation is varied alone. Mutations caught:
// another definition or direction followed, a relation outside the plane
// followed, one of several resources chosen on the way, Sole ignored.
func TestAPathFollowsOneRelationAtATime(t *testing.T) {
	outside := joinedBy("a.meter", "grid", "hidden")
	outside.InPlane = false
	s := newSite(graph.LensResult{Relations: []graph.LensRelation{
		joinedBy("a.meter", "grid", "meter"), joinedBy("a.meter", "grid", "meter"), outside,
		joinedBy("a.feeder", "grid", "feeder"), joinedBy("a.circuit", "feeder", "one"), joinedBy("a.circuit", "feeder", "two"), joinedBy("a.phase", "one", "phase"),
		joinedBy("a.system", "system", "left"), joinedBy("a.system", "system", "right"), joinedBy("a.system", "single", "alone"),
	}}, graph.LensResult{})
	hop := func(relation string) composition.Hop { return composition.Hop{Relation: relation} }
	back := composition.Hop{Relation: "a.system", Back: true}
	sole := composition.Hop{Relation: "a.system", Back: true, Sole: true}
	for name, tc := range map[string]struct {
		from string
		hops []composition.Hop
		ends []string
		path []string
	}{
		"one":               {"grid", []composition.Hop{hop("a.meter")}, []string{"meter"}, nil},
		"another relation":  {"grid", []composition.Hop{hop("a.other")}, nil, nil},
		"another start":     {"feeder", []composition.Hop{hop("a.meter")}, nil, nil},
		"the wrong way":     {"meter", []composition.Hop{hop("a.meter")}, nil, nil},
		"back":              {"left", []composition.Hop{back}, []string{"system"}, nil},
		"back, not alone":   {"left", []composition.Hop{sole}, nil, nil},
		"back, alone":       {"alone", []composition.Hop{sole}, []string{"single"}, nil},
		"several at an end": {"grid", []composition.Hop{hop("a.feeder"), hop("a.circuit")}, []string{"one", "two"}, []string{"a.feeder:grid>feeder"}},
		"several on a way":  {"grid", []composition.Hop{hop("a.feeder"), hop("a.circuit"), hop("a.phase")}, nil, nil},
	} {
		ends, path := s.follow(tc.from, tc.hops)
		var got []string
		for _, end := range ends {
			got = append(got, end.id)
		}
		if !slices.Equal(got, tc.ends) || !slices.Equal(path, tc.path) {
			t.Errorf("%s: %v by %v, want %v by %v", name, got, path, tc.ends, tc.path)
		}
	}
}

// Mutations caught: the contained resources and those of the path added up, a
// resource of another kind taken, the walk stopped at the first level, a cycle
// followed for ever, a part for a resource without a fact, the facts of one
// phase read for another.
func TestARepeatedPartStandsForEachResourceOfItsKind(t *testing.T) {
	kinds := func(pairs ...string) (out []graph.LensResource) {
		for i := 0; i < len(pairs); i += 2 {
			out = append(out, graph.LensResource{Resource: semreg.Resource{ResourceID: semreg.ResourceID(pairs[i]), Kind: semreg.DefinitionID(pairs[i+1])}})
		}
		return out
	}
	resources := kinds("grid", "k.grid", "box", "k.box", "inner", "k.phase", "outer", "k.phase", "empty", "k.phase")
	power := func(id string) graph.LensFact { return stated(id, "a.power", boolean(true)) }
	profile := composition.Profile{Parts: []composition.PartSpec{{
		Role: "phase", Each: &composition.Each{Kind: "k.phase", Path: []composition.Hop{{Relation: "a.phase"}}},
		Attributes: []composition.AttributeRow{{Origin: composition.OriginSemreg, Element: "a.power", Own: true}},
	}}}
	containing := []graph.LensRelation{contains("grid", "box"), contains("box", "inner"), contains("inner", "grid"), contains("box", "empty")}
	related := []graph.LensRelation{joinedBy("a.phase", "grid", "outer"), joinedBy("a.phase", "grid", "box")}
	for name, tc := range map[string]struct {
		relations []graph.LensRelation
		facts     []graph.LensFact
		roles     []string
		path      []string
	}{
		"contained":           {containing, []graph.LensFact{power("inner"), power("box")}, []string{"phase:inner"}, []string{"a.contains:grid>box", "a.contains:box>inner"}},
		"contained first":     {slices.Concat(containing, related), []graph.LensFact{power("inner"), power("outer")}, []string{"phase:inner"}, []string{"a.contains:grid>box", "a.contains:box>inner"}},
		"related":             {related, []graph.LensFact{power("outer"), power("box")}, []string{"phase:outer"}, []string{"a.phase:grid>outer"}},
		"none states a value": {containing, []graph.LensFact{stated("inner", "a.other", boolean(true))}, nil, nil},
		"no relation":         {nil, []graph.LensFact{power("inner")}, nil, nil},
	} {
		s := newSite(graph.LensResult{Resources: resources, Relations: tc.relations, Facts: tc.facts}, graph.LensResult{})
		e := s.expand("grid", profile)
		var roles []string
		for _, part := range e.profile.Parts {
			roles = append(roles, part.Role)
			subject := strings.TrimPrefix(part.Role, "phase:")
			if part.Each != nil || len(e.parts[part.Role]) != 1 || string(e.parts[part.Role][0].Subject) != subject || !e.used[subject]["a.power"] {
				t.Errorf("%s: part %+v with %+v", name, part, e.parts[part.Role])
			}
		}
		if !slices.Equal(roles, tc.roles) || !slices.Equal(e.relations, tc.path) {
			t.Errorf("%s: %v by %v, want %v by %v", name, roles, e.relations, tc.roles, tc.path)
		}
	}
	if len(profile.Parts) != 1 || profile.Parts[0].Each == nil {
		t.Fatalf("the profile of the kind changed: %+v", profile.Parts)
	}
}

// Mutations caught: a row with hops read from the resource itself or from what
// it contains, a repeated part read from the resource of the profile.
func TestARowWithHopsReadsOnlyTheirEnd(t *testing.T) {
	via := composition.AttributeRow{Origin: composition.OriginSemreg, Element: "a.power", Via: []composition.Hop{{Relation: "a.meter"}}}
	mine, theirs := stated("r", "a.power", boolean(true)), stated("meter", "a.power", boolean(false))
	f := facts{own: []graph.LensFact{mine}, contained: []graph.LensFact{mine}, via: map[string][]graph.LensFact{hopsKey(via.Via): {theirs}}}
	if found, usable := f.stating(via); !usable || len(found) != 1 || found[0].Subject != "meter" {
		t.Errorf("read %+v", found)
	}
	other := via
	other.Via = []composition.Hop{{Relation: "a.meter", Back: true}}
	if found, usable := f.stating(other); !usable || len(found) != 0 {
		t.Errorf("other hops read %+v", found)
	}
	if names(composition.Profile{Attributes: []composition.AttributeRow{via}}, mine.Key) {
		t.Error("a row with hops names the fact of a contained resource")
	}
	f.parts = map[string][]graph.LensFact{"phase:one": {theirs}}
	if at := f.at("phase:one"); len(at.own) != 1 || at.own[0].Subject != "meter" || at.contained != nil {
		t.Errorf("a repeated part reads %+v and %+v", at.own, at.contained)
	}
	if at := f.at("sensor"); at.own[0].Subject != "r" || len(at.contained) != 1 {
		t.Errorf("another part reads %+v", at.own)
	}
}

// Mutations caught: an optional part served without a fact, one fed only by
// another resource, a repeated part served as it stands, a part below another
// one not looked at.
func TestAnOptionalPartNeedsAFactOfItsOwn(t *testing.T) {
	row := func(element string, hops ...composition.Hop) composition.AttributeRow {
		return composition.AttributeRow{ClusterID: 0x0090, AttributeID: 8, Name: "ActivePower", Origin: composition.OriginSemreg, Element: element, Nullable: true, Via: hops}
	}
	part := func(role string, optional bool, rows ...composition.AttributeRow) composition.PartSpec {
		return composition.PartSpec{Role: role, DeviceTypeID: 0x0510, Revision: 1, Count: 1, Optional: optional, Attributes: rows}
	}
	repeated := part("repeated", false, row("a.known"))
	repeated.Each = &composition.Each{Kind: "k"}
	outer := part("outer", false)
	outer.Children = []composition.PartSpec{part("inner-known", true, row("a.known")), part("inner-unknown", true, row("a.unknown"))}
	parts, err := classifyParts([]composition.PartSpec{
		part("known", true, row("a.known")), part("unknown", true, row("a.unknown")), part("required", false, row("a.unknown")),
		part("elsewhere", true, row("a.known", composition.Hop{Relation: "a.meter"})), repeated, outer,
	}, func(_ Selector, element string) bool { return element == "a.known" }, nothingKnown)
	if err != nil {
		t.Fatal(err)
	}
	var roles []string
	for _, one := range parts {
		roles = append(roles, one.Role)
		for _, child := range one.Children {
			roles = append(roles, child.Role)
		}
	}
	if want := []string{"known", "required", "outer", "inner-known"}; !slices.Equal(roles, want) {
		t.Fatalf("parts %v, want %v", roles, want)
	}
}

// Mutations caught: a single part numbered, parts of two device types numbered
// together, a part without an ordinal row numbered, the order of the profile
// used, the parts below a part left out.
func TestPartsOfOneDeviceTypeAreNumbered(t *testing.T) {
	part := func(role string, deviceType uint32, ordinal bool) *partRows {
		return &partRows{Role: role, DeviceTypeID: deviceType, HasOrdinal: ordinal, TagNamespace: 7}
	}
	root := &partRows{Children: []*partRows{part("c", 1, true), part("a", 1, true), part("b", 1, false), part("d", 2, true)}}
	root.Children[3].Children = []*partRows{part("e", 1, true), part("f", 1, true)}
	numberParts(root)
	got := map[string][]uint8{}
	var walk func([]*partRows)
	walk = func(parts []*partRows) {
		for _, one := range parts {
			got[one.Role] = nil
			for _, tag := range one.Tags {
				if tag.NamespaceId != 7 {
					t.Errorf("%s: namespace %d", one.Role, tag.NamespaceId)
				}
				got[one.Role] = append(got[one.Role], tag.Tag)
			}
			walk(one.Children)
		}
	}
	walk(root.Children)
	if want := map[string][]uint8{"a": {1}, "b": nil, "c": {2}, "d": nil, "e": {1}, "f": {2}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("numbers %v, want %v", got, want)
	}
}

// Mutations caught: a group not required, one element of a group not enough, a
// group counted without an element of the rule.
func TestAFeatureNeedsOneElementOfEachGroup(t *testing.T) {
	row := composition.AttributeRow{ClusterID: 0x0201, Features: []composition.FeatureRule{
		{Mask: 4, Elements: []string{"a.one", "a.two"}, And: [][]string{{"a.three"}, {"a.four", "a.five"}}},
	}}
	for name, tc := range map[string]struct {
		elements []string
		want     uint32
	}{
		"first of each":             {[]string{"a.one", "a.three", "a.four"}, 4},
		"second element and member": {[]string{"a.two", "a.three", "a.five"}, 4},
		"no element of the rule":    {[]string{"a.three", "a.four"}, 0},
		"no first group":            {[]string{"a.one", "a.four"}, 0},
		"no second group":           {[]string{"a.one", "a.three"}, 0},
	} {
		admitted := func(_ Selector, element string) bool { return slices.Contains(tc.elements, element) }
		if got := featuresOf("", row, admitted, func(Selector) (any, bool) { return nil, false }); got != tc.want {
			t.Errorf("%s: %#x, want %#x", name, got, tc.want)
		}
	}
}
