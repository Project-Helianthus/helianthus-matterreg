package publication

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// Synthetic catalog elements. The names follow device families and are not
// rows of any real roster.
const (
	current     = "synthetic.heat-pump-family.electrical-current"
	power       = "synthetic.heat-pump-family.electrical-power"
	unknown     = "synthetic.heat-generator-family.operating-status"
	excluded    = "synthetic.ventilation-family.fan-speed"
	unsupported = "synthetic.heat-generator-family.service"
	withheld    = "synthetic.heat-generator-family.contains"
	blank       = "synthetic.heat-generator-family.no-disposition"
	relation    = "synthetic.heat-pump-family.hosts"
	unmapped    = "synthetic.heat-pump-family.unmapped"

	resA = "synthetic-resource-a"
	resB = "synthetic-resource-b"
	resC = "synthetic-resource-c"
	resD = "synthetic-resource-d"
)

func syntheticRows() []Row {
	return []Row{
		{Element: current, Kind: "fact", Disposition: Transformed},
		{Element: power, Kind: "fact", Disposition: Transformed},
		{Element: unknown, Kind: "fact", Disposition: Unknown},
		{Element: excluded, Kind: "capability", Disposition: Transformed},
		{Element: unsupported, Kind: "service", Disposition: Unsupported},
		{Element: withheld, Kind: "relation", Disposition: Withheld},
		{Element: blank, Kind: "fact", Disposition: ""},
		{Element: relation, Kind: KindRelation, Disposition: Transformed},
	}
}

func exclusionDocument(elements ...string) []byte {
	if elements == nil {
		elements = []string{}
	}
	data, err := json.Marshal(map[string][]string{"elements": elements})
	if err != nil {
		panic(err)
	}
	return data
}

func mustRule(t *testing.T, rows []Row, exclusions []byte) *Rule {
	t.Helper()
	rule, err := newRule(rows, exclusions)
	if err != nil {
		t.Fatalf("newRule: %v", err)
	}
	return rule
}

// The rule publishes two resources that share one transformed element and
// withholds an unknown element, an excluded element and a resource with an
// empty id.
func TestRulePublishesTransformedElementsAndNamesTheRest(t *testing.T) {
	rule := mustRule(t, syntheticRows(), exclusionDocument(excluded))
	decision := rule.Decide([]Live{
		{ResourceID: resA, Element: current},
		{ResourceID: resB, Element: current},
		{ResourceID: resC, Element: unknown},
		{ResourceID: resD, Element: excluded},
		{ResourceID: "", Element: current},
	})
	wantPublished := []Resource{
		{ID: resA, Elements: []string{current}},
		{ID: resB, Elements: []string{current}},
	}
	if !reflect.DeepEqual(decision.Published, wantPublished) {
		t.Fatalf("published = %#v, want %#v", decision.Published, wantPublished)
	}
	wantWithheld := []Withholding{
		{ResourceID: "", Element: current, Reason: ReasonResourceID},
		{ResourceID: resC, Element: unknown, Reason: "element disposition is unknown"},
		{ResourceID: resD, Element: excluded, Reason: ReasonExcluded},
	}
	if !reflect.DeepEqual(decision.Withheld, wantWithheld) {
		t.Fatalf("withheld = %#v, want %#v", decision.Withheld, wantWithheld)
	}
}

// Several transformed facts of one resource are one endpoint, and an
// unmapped, unsupported, withheld or undisposed element or a relation is
// withheld with its named reason while the resource keeps its endpoint.
func TestOneResourceIsOneEndpointAndEveryOtherDispositionIsWithheld(t *testing.T) {
	rule := mustRule(t, syntheticRows(), exclusionDocument())
	decision := rule.Decide([]Live{
		{ResourceID: resA, Element: power},
		{ResourceID: resA, Element: current},
		{ResourceID: resA, Element: current},
		{ResourceID: resA, Element: unsupported},
		{ResourceID: resB, Element: withheld},
		{ResourceID: resB, Element: blank},
		{ResourceID: resB, Element: relation},
		{ResourceID: resC, Element: unmapped},
		{ResourceID: resC, Element: ""},
		{ResourceID: " " + resD, Element: current},
	})
	wantPublished := []Resource{{ID: resA, Elements: []string{current, power}}}
	if !reflect.DeepEqual(decision.Published, wantPublished) {
		t.Fatalf("published = %#v, want %#v", decision.Published, wantPublished)
	}
	wantWithheld := []Withholding{
		{ResourceID: " " + resD, Element: current, Reason: ReasonResourceID},
		{ResourceID: resA, Element: unsupported, Reason: "element disposition is unsupported"},
		{ResourceID: resB, Element: withheld, Reason: "element disposition is withheld"},
		{ResourceID: resB, Element: blank, Reason: ReasonNoDisposition},
		{ResourceID: resB, Element: relation, Reason: ReasonRelation},
		{ResourceID: resC, Element: "", Reason: ReasonUnmapped},
		{ResourceID: resC, Element: unmapped, Reason: ReasonUnmapped},
	}
	if !reflect.DeepEqual(decision.Withheld, wantWithheld) {
		t.Fatalf("withheld = %#v, want %#v", decision.Withheld, wantWithheld)
	}
	if got := decision.ResourceIDs(); !reflect.DeepEqual(got, []string{resA}) {
		t.Fatalf("resource ids = %#v", got)
	}
}

// Each field of a roster row and of a live resource is varied on its own.
// Element: a rule keyed by anything other than the element would publish the
// renamed row. Kind: a rule that ignores the kind would publish the relation.
// Disposition: a rule that treats any row as mapped would publish it.
// ResourceID: a rule that keys the endpoint by element would merge resources.
func TestEveryRowAndLiveFieldDecides(t *testing.T) {
	base := Row{Element: current, Kind: "fact", Disposition: Transformed}
	rows := map[string]Row{
		"element":      {Element: current + ".other", Kind: base.Kind, Disposition: base.Disposition},
		"kind":         {Element: base.Element, Kind: KindRelation, Disposition: base.Disposition},
		"disposition":  {Element: base.Element, Kind: base.Kind, Disposition: Unknown},
		"unrecognised": {Element: base.Element, Kind: base.Kind, Disposition: "proposed"},
	}
	reasons := map[string]string{
		"element":      ReasonUnmapped,
		"kind":         ReasonRelation,
		"disposition":  "element disposition is unknown",
		"unrecognised": "element disposition is not recognised",
	}
	for field, row := range rows {
		t.Run(field, func(t *testing.T) {
			rule := mustRule(t, []Row{row}, exclusionDocument())
			decision := rule.Decide([]Live{{ResourceID: resA, Element: current}})
			if len(decision.Published) != 0 {
				t.Fatalf("published %#v", decision.Published)
			}
			want := []Withholding{{ResourceID: resA, Element: current, Reason: reasons[field]}}
			if !reflect.DeepEqual(decision.Withheld, want) {
				t.Fatalf("withheld = %#v, want %#v", decision.Withheld, want)
			}
		})
	}
	t.Run("resource id", func(t *testing.T) {
		rule := mustRule(t, []Row{base}, exclusionDocument())
		decision := rule.Decide([]Live{{ResourceID: resA, Element: current}, {ResourceID: resB, Element: current}})
		if got := decision.ResourceIDs(); !reflect.DeepEqual(got, []string{resA, resB}) {
			t.Fatalf("resource ids = %#v", got)
		}
	})
	t.Run("live element", func(t *testing.T) {
		rule := mustRule(t, []Row{base}, exclusionDocument())
		decision := rule.Decide([]Live{{ResourceID: resA, Element: power}})
		want := []Withholding{{ResourceID: resA, Element: power, Reason: ReasonUnmapped}}
		if len(decision.Published) != 0 || !reflect.DeepEqual(decision.Withheld, want) {
			t.Fatalf("decision = %#v", decision)
		}
	})
}

func TestRuleRefusesAnAmbiguousRoster(t *testing.T) {
	cases := map[string][]Row{
		"duplicate element": {{Element: current, Kind: "fact", Disposition: Transformed}, {Element: current, Kind: "fact", Disposition: Unknown}},
		"empty element":     {{Element: "", Kind: "fact", Disposition: Transformed}},
		"padded element":    {{Element: " " + current, Kind: "fact", Disposition: Transformed}},
	}
	for name, rows := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := newRule(rows, exclusionDocument()); err == nil {
				t.Fatal("ambiguous roster was accepted")
			}
		})
	}
}

func TestCommittedExclusionListIsEmptyAndEmbedded(t *testing.T) {
	onDisk, err := os.ReadFile("exclusions.json")
	if err != nil {
		t.Fatalf("read exclusions.json: %v", err)
	}
	if !bytes.Equal(onDisk, exclusionsDocument) {
		t.Fatal("embedded exclusion list differs from the committed file")
	}
	elements, err := Exclusions()
	if err != nil {
		t.Fatalf("Exclusions: %v", err)
	}
	if len(elements) != 0 {
		t.Fatalf("committed exclusion list = %#v, want empty", elements)
	}
	rule, err := NewRule(syntheticRows())
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}
	decision := rule.Decide([]Live{{ResourceID: resA, Element: excluded}})
	if got := decision.ResourceIDs(); !reflect.DeepEqual(got, []string{resA}) {
		t.Fatalf("committed rule withheld an element that no list names: %#v", decision)
	}
}

func TestMalformedExclusionListIsRefused(t *testing.T) {
	cases := map[string]string{
		"not an object":     `["x"]`,
		"no elements":       `{}`,
		"null elements":     `{"elements":null}`,
		"extra field":       `{"elements":[],"resources":[]}`,
		"duplicate key":     `{"elements":[],"elements":[]}`,
		"duplicate element": `{"elements":["x","x"]}`,
		"empty element":     `{"elements":[""]}`,
		"padded element":    `{"elements":[" x"]}`,
		"not text":          `{"elements":[1]}`,
		"trailing data":     `{"elements":[]} {}`,
		"empty document":    ``,
	}
	for name, document := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := parseExclusions([]byte(document)); err == nil {
				t.Fatal("malformed exclusion list was accepted")
			}
		})
	}
}
