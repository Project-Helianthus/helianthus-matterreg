// Package composition holds the typed composition profile and loads the accepted
// composition file. One source is keyed by resource kind. Callers receive a
// copy. Package targets/catalog joins the profiles of the device kinds.
package composition

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/pilot"
)

//go:embed profiles.json
var file []byte

// Origin values match the pilot table.
const (
	OriginSemreg   = string(pilot.OriginSemreg)
	OriginDeclared = string(pilot.OriginDeclared)
	OriginMissing  = string(pilot.OriginMissing)
	// OriginFields marks a list or structure attribute whose value is built
	// from the rows of the same attribute that name a Field.
	OriginFields = "fields"
	// OriginFeatures marks a FeatureMap whose bits follow the row's Features.
	OriginFeatures = "features"
	// OriginEndpoints marks a list of endpoint numbers: the root endpoint of the
	// resource and all its parts, with the numbers the node allocated.
	OriginEndpoints = "endpoints"
	// OriginOrdinal marks a TagList that numbers the endpoints of one device type.
	// Declared is the tag namespace. A single endpoint carries no tag.
	OriginOrdinal = "ordinal"
	// OriginSides marks an enumeration built from the field rows of the same
	// attribute, one for each side. A side counts where the cluster has the
	// feature of its WithFeature. The code 0 of a side says that it is off; the
	// attribute is 0 with every side off, the code of the one side that is not,
	// and Both with more than one.
	OriginSides = "sides"
)

// AbsentNull is the Absent value of a nullable attribute that is null where the
// resource publishes no fact for it.
const AbsentNull = "null"

// CommandRow is one mapped attribute or request command.
// PartKey is empty for the root endpoint.
//
// Argument is the fact the operation sets. Fallback is the operation that takes
// its place where the resource publishes no such fact. Symbol is the symbol a
// command without a value requests. Symbols gives the symbols of each Matter
// value; the first one that the resource lists in Choices is requested, and
// without Choices the first one. Needs gives the FeatureMap bits of which a
// Matter value needs one.
//
// Other is the operation of the other side of a row that can reach both: the
// other setpoint of a setpoint write, and the cooling side of the raise or lower
// command and of the system mode, whose own operation is the heating one.
type CommandRow struct {
	PartKey        string
	ClusterID      uint32
	ElementID      uint32
	Operation      string
	Capability     string
	InverseEncoder string

	Argument string
	Fallback *OperationRef
	Symbol   string
	Symbols  map[uint64][]string
	Choices  string
	Needs    map[uint64]uint32
	Other    *CommandRow
}

// OperationRef is one operation, its capability and its argument.
type OperationRef struct {
	Operation  string
	Capability string
	Argument   string
}

// Qualifier is a dimension a fact key must carry and its value: the token of a
// symbol or the decimal text of an integer.
type Qualifier struct{ Dimension, Value string }

// Range bounds an encoded value, both ends included.
type Range struct{ Minimum, Maximum int64 }

// FeatureRule sets the bits of Mask where the resource publishes one of the
// Elements, or where one of the attributes of the same cluster has one of the
// values given for it. With And, the resource must also publish one element of
// each of its groups. With At, an element counts only where the part itself has
// a fact of it for that attribute of the same cluster.
type FeatureRule struct {
	Mask     uint32
	Elements []string
	Values   []AttributeValues
	And      [][]string
	At       uint32
}

// AttributeValues names an attribute of the same cluster and some of its values.
type AttributeValues struct {
	AttributeID uint32
	Values      []uint64
}

// Limit says that the row is a limit of the attribute Of of the same cluster. A
// limit that would exclude that value counts as not published.
type Limit struct {
	Of    uint32
	Upper bool
}

// Record selects one of several records of a resource, told apart by the
// Dimension: the one whose fact Element has the encoded value of the attribute
// Equals of the same cluster. With no such record, or with more than one, the
// row counts as not published.
type Record struct {
	Dimension string
	Element   string
	Equals    uint32
}

// Entry is one entry of a list built from a symbol set. It is in the list where
// the set holds one of the Symbols.
type Entry struct {
	Symbols []string
	Value   any
}

// ServerRow is one cluster served at a part.
type ServerRow struct {
	ClusterID uint32
	Name      string
	Revision  uint32
}

// Hop is one step from a resource to another one along the instances of one
// relation definition: from its first end to its second, or back. With Sole the
// resource reached must have no other instance of that definition.
type Hop struct {
	Relation string
	Back     bool
	Sole     bool
}

// Sign tells how the sign of a source is taken to that of the attribute, in which
// import is positive. A fact whose sign reference is one of the relations of
// Import stays, one with a relation of Export is negated, and any other fact has
// no usable value.
type Sign struct{ Import, Export []string }

// Each makes one part of every resource of Kind that the resource of the profile
// contains. Where it contains none, they are those at the end of Path. Every hop
// of the path but the last must lead to exactly one resource.
type Each struct {
	Kind string
	Path []Hop
}

// FactSource is the pack, version and subject dimension of the facts of an
// element. Via are the hops from the resource of the profile to their subject,
// none where it is that resource.
type FactSource struct {
	PackID, PackVersion, Dimension string
	Via                            []Hop
}

// While is the value a row has where the resource publishes no fact for it and
// one of the conditions of Any holds. Without one the row has its declared value.
type While struct {
	Value any
	Any   []Condition
}

// Condition holds where the one usable fact that Fact names is Is: a symbol by
// its full name, or an integer in the unit of the fact. Fact states the element,
// the pack, the dimension and the way to the subject, as a row does.
type Condition struct {
	Fact AttributeRow
	Is   any
}

// Series is a list with one entry for each value of the dimension Each of its
// row. Index names the member of an entry that holds that value, which is inside
// Minimum and Maximum, and Value the member that holds the fact.
type Series struct {
	Index, Value     string
	Minimum, Maximum int64
}

// AttributeRow is one typed attribute source, or the source of one member of a
// list or structure attribute.
//
// Field names the member by its path: member names separated by a dot, a list
// entry by its index in brackets, as in "[0].AccuracyRanges[0].RangeMin". The
// members make the value only when the attribute's own row, the one without a
// Field, has the origin OriginFields.
//
// DimensionValue, when set, is the token of the symbol the fact's Dimension
// must carry. Symbols gives the Matter value of each symbol of an enumeration
// by the symbol's full name, its namespace and token joined by a dot.
//
// A row from SemReg can also state:
//   - Own: only a fact of the resource itself feeds the row, never one of a
//     resource it contains.
//   - Fallback: the element that feeds the row where the resource publishes no
//     fact of Element. It is a fact of the same pack and dimension, or of those
//     of FallbackSource.
//   - Series: the attribute is a list built from the facts of one element, at
//     most Maximum entries; see the type. It is null where none of them has a
//     usable value.
//   - Qualifiers: further dimensions the fact key must carry.
//   - Round: the value is taken to the nearest step, a tie to the even one, and
//     refused outside these bounds. Without it only an exact value is encoded.
//   - Declared: the value that stands in where the resource publishes no fact. A
//     member of a structure also has it where the fact has no usable value.
//   - While: the value that comes before Declared under its conditions. A
//     published fact of the row always comes first. Where a condition cannot be
//     decided and none holds, the attribute keeps the value served last, and has
//     the declared one where none was served.
//   - Via: the row is fed by the one resource at the end of these hops from the
//     resource of the profile. With none or several, no fact is published.
//   - Sign: see the type.
//   - Absent: AbsentNull makes the attribute null in that case.
//   - WithFeature: the attribute is served only with one of these FeatureMap bits.
//   - Limit and Record: see the types.
//   - Choices: the element whose symbol set must hold the symbol of the fact.
//   - Entries and Minimum: the list entries of a symbol set and how many it needs.
//   - Each and Maximum: the row is a member of a list with one entry for each
//     value of the dimension Each, in ascending order, and at most Maximum. The
//     Field then has "[]" in place of an index. An entry needs all its members.
//   - Zone: the element that names the time zone of the meter of the resource.
//
// A row of OriginFeatures has the bits of Declared and those its Features set,
// and needs one of the bits of Require. A declared row with
// ByFeatures has the value given for the FeatureMap of its cluster. Both is the
// value of a row of OriginSides with more than one side on.
type AttributeRow struct {
	PartKey     string
	ClusterID   uint32
	ClusterName string
	AttributeID uint32
	Name        string
	MatterType  string
	Nullable    bool
	Mandatory   bool
	Field       string
	Origin      string
	PackID      string
	PackVersion string
	Element     string
	Dimension   string
	Encoder     string
	Reason      string
	Declared    any
	Detail      string

	DimensionValue string
	Symbols        map[string]uint64

	Own            bool
	Fallback       string
	FallbackSource *FactSource
	Series         *Series
	Qualifiers     []Qualifier
	Round          *Range
	Absent         string
	WithFeature    uint32
	Limit          *Limit
	Record         *Record
	Choices        string
	Entries        []Entry
	Minimum        int
	Each           string
	Maximum        int
	Zone           string
	Via            []Hop
	Sign           *Sign
	While          *While
	Features       []FeatureRule
	Require        uint32
	ByFeatures     map[uint32]any
	Both           uint64
}

// FromFallback returns the row as its Fallback element feeds it.
func (r AttributeRow) FromFallback() AttributeRow {
	r.Element = r.Fallback
	if source := r.FallbackSource; source != nil {
		r.PackID, r.PackVersion, r.Dimension = source.PackID, source.PackVersion, source.Dimension
		r.Via, r.Own = source.Via, len(source.Via) == 0
	}
	return r
}

// ReportName names a missing mandatory row.
func (r AttributeRow) ReportName() string {
	name := r.ClusterName + "." + r.Name
	switch {
	case r.Field == "":
	case r.Field[0] == '[':
		name += r.Field
	default:
		name += "." + r.Field
	}
	return name
}

// PartSpec is one composed part and the rows that belong to it.
//
// An Optional part is there only while the resource itself publishes a fact of
// one of its rows. A Complete part is there only while every one of its mandatory
// rows has a value. A part with Each is there once for every such resource that
// publishes one, whose own facts then feed its rows. It has no parts of its own.
//
// A Measured part has one row that a fact feeds, a nullable one of the resource
// itself. It is there from the first usable value of that fact until the
// measurement or the resource is withdrawn or the source path of the last usable
// value ends, and a missing value in between is null. Such a fact brings no other
// part: once a Measured part has been there, the others come with the first value
// that a published fact gives one of them and stay while a published fact feeds one
// of them. Others that were there before it stay on the same terms: a null they
// served is no value. Only parts of the root can be Measured.
type PartSpec struct {
	Role         string
	DeviceTypeID uint32
	Revision     uint32
	Count        int
	Optional     bool
	Complete     bool
	Measured     bool
	Each         *Each
	Children     []PartSpec
	Attributes   []AttributeRow
	Servers      []ServerRow
}

// Fold is a declared loss of a component into the endpoint.
type Fold struct {
	Name        string
	Kind        string
	SourceItems []string
	Description string
	Declared    bool
}

// Profile is the accepted document and its typed rows for one resource kind.
type Profile struct {
	Kind       string
	PartKey    string
	Document   []byte
	Attributes []AttributeRow
	Commands   []CommandRow
	Parts      []PartSpec
	Folds      []Fold
}

// Source is the single kind index. Lookup of an unknown kind is false.
type Source struct {
	byKind map[string]Profile
}

// Load reads the embedded composition file. It does not open a path and it
// does not consult another index.
func Load() (Source, error) {
	var parsed struct {
		SchemaVersion int               `json:"schema_version"`
		Profiles      []json.RawMessage `json:"profiles"`
	}
	if err := json.Unmarshal(file, &parsed); err != nil {
		return Source{}, fmt.Errorf("composition file: %w", err)
	}
	if parsed.SchemaVersion != 1 || len(parsed.Profiles) == 0 {
		return Source{}, fmt.Errorf("composition file has no supported profile entries")
	}
	var pilotID struct {
		ProfileID string `json:"profile_id"`
	}
	if err := json.Unmarshal(pilot.Document(), &pilotID); err != nil {
		return Source{}, err
	}
	profiles := make([]Profile, 0, len(parsed.Profiles))
	for _, entry := range parsed.Profiles {
		var identity struct {
			ProfileID string `json:"profile_id"`
		}
		if err := json.Unmarshal(entry, &identity); err != nil {
			return Source{}, fmt.Errorf("composition entry: %w", err)
		}
		if identity.ProfileID != pilotID.ProfileID {
			return Source{}, fmt.Errorf("composition entry %q has no row table", identity.ProfileID)
		}
		profile, err := pilotProfile()
		if err != nil {
			return Source{}, err
		}
		profile.Document = bytes.Clone(entry)
		profiles = append(profiles, profile)
	}
	return NewSource(profiles)
}

// Lookup returns a copy of the profile for kind.
func (s Source) Lookup(kind string) (Profile, bool) {
	profile, ok := s.byKind[kind]
	if !ok {
		return Profile{}, false
	}
	return cloneProfile(profile), true
}

// Profiles returns independent copies of all loaded profiles, ordered by kind.
func (s Source) Profiles() []Profile {
	profiles := make([]Profile, 0, len(s.byKind))
	for _, kind := range slices.Sorted(maps.Keys(s.byKind)) {
		profiles = append(profiles, cloneProfile(s.byKind[kind]))
	}
	return profiles
}

// NewSource indexes the profiles by resource kind. A malformed profile, an empty
// kind and a kind that has two profiles are refused.
func NewSource(profiles []Profile) (Source, error) {
	source := Source{byKind: make(map[string]Profile, len(profiles))}
	for _, profile := range profiles {
		if err := validateProfile(profile); err != nil {
			return Source{}, err
		}
		if profile.Kind == "" {
			return Source{}, fmt.Errorf("composition profile kind is empty")
		}
		if _, exists := source.byKind[profile.Kind]; exists {
			return Source{}, fmt.Errorf("composition profile kind %s is duplicated", profile.Kind)
		}
		source.byKind[profile.Kind] = profile
	}
	return source, nil
}

func validateProfile(profile Profile) error {
	roles := map[string]struct{}{}
	var walk func([]PartSpec) error
	walk = func(parts []PartSpec) error {
		for _, part := range parts {
			if part.Role == "" {
				return fmt.Errorf("composition part role is empty")
			}
			if _, exists := roles[part.Role]; exists {
				return fmt.Errorf("composition part role %s is duplicated", part.Role)
			}
			roles[part.Role] = struct{}{}
			if err := walk(part.Children); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(profile.Parts); err != nil {
		return err
	}
	seen := map[string]struct{}{}
	for _, command := range profile.Commands {
		if command.PartKey != "" {
			if _, ok := roles[command.PartKey]; !ok {
				return fmt.Errorf("composition command part %s is not a part role", command.PartKey)
			}
		}
		key := fmt.Sprintf("%s\x00%d\x00%d", command.PartKey, command.ClusterID, command.ElementID)
		if _, exists := seen[key]; exists {
			return fmt.Errorf("composition command selector %s %d %d is duplicated", command.PartKey, command.ClusterID, command.ElementID)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func pilotProfile() (Profile, error) {
	return Profile{
		Kind: pilot.ResourceKind, Document: pilot.Document(), Attributes: FromPilotRows(pilot.Rows()),
		Commands: []CommandRow{}, Parts: []PartSpec{}, Folds: FromPilotFolds(pilot.Folds()),
	}, nil
}

// FromPilotRows returns rows stated in the pilot table's form as profile rows.
func FromPilotRows(rows []pilot.AttributeRow) []AttributeRow {
	out := make([]AttributeRow, len(rows))
	for i, row := range rows {
		out[i] = AttributeRow{
			ClusterID: row.ClusterID, ClusterName: row.ClusterName, AttributeID: row.AttributeID,
			Name: row.Name, MatterType: row.MatterType, Nullable: row.Nullable, Mandatory: row.Mandatory,
			Field: row.Field, Origin: string(row.Origin), PackID: row.PackID, PackVersion: row.PackVersion,
			Element: row.Element, Dimension: row.Dimension, Encoder: row.Encoder, Reason: row.Reason,
			Declared: cloneValue(row.Declared), Detail: row.Detail,
		}
	}
	return out
}

// FromPilotFolds returns folds stated in the pilot's form as profile folds.
func FromPilotFolds(folds []pilot.Fold) []Fold {
	out := make([]Fold, len(folds))
	for i, fold := range folds {
		out[i] = Fold{Name: fold.Name, Kind: fold.Kind, SourceItems: append([]string(nil), fold.SourceItems...), Description: fold.Description, Declared: fold.Declared}
	}
	return out
}

func cloneProfile(profile Profile) Profile {
	out := profile
	out.Document = append([]byte(nil), profile.Document...)
	out.Attributes = cloneAttributes(profile.Attributes)
	out.Commands = cloneCommands(profile.Commands)
	out.Parts = cloneParts(profile.Parts)
	out.Folds = cloneFolds(profile.Folds)
	return out
}

func cloneCommands(rows []CommandRow) []CommandRow {
	out := append([]CommandRow(nil), rows...)
	for i := range out {
		out[i].Fallback = clonePointer(rows[i].Fallback)
		out[i].Needs = maps.Clone(rows[i].Needs)
		out[i].Symbols = maps.Clone(rows[i].Symbols)
		for value, symbols := range out[i].Symbols {
			out[i].Symbols[value] = slices.Clone(symbols)
		}
		if other := rows[i].Other; other != nil {
			out[i].Other = &cloneCommands([]CommandRow{*other})[0]
		}
	}
	return out
}

func clonePointer[T any](p *T) *T {
	if p == nil {
		return nil
	}
	out := *p
	return &out
}

func cloneAttributes(rows []AttributeRow) []AttributeRow {
	out := append([]AttributeRow(nil), rows...)
	for i := range out {
		out[i].Declared = cloneValue(rows[i].Declared)
		out[i].Symbols = maps.Clone(rows[i].Symbols)
		out[i].ByFeatures = maps.Clone(rows[i].ByFeatures)
		out[i].Qualifiers = slices.Clone(rows[i].Qualifiers)
		if source := clonePointer(rows[i].FallbackSource); source != nil {
			source.Via = slices.Clone(source.Via)
			out[i].FallbackSource = source
		}
		if while := rows[i].While; while != nil {
			conditions := slices.Clone(while.Any)
			for j := range conditions {
				conditions[j].Fact = cloneAttributes([]AttributeRow{conditions[j].Fact})[0]
			}
			out[i].While = &While{Value: cloneValue(while.Value), Any: conditions}
		}
		out[i].Series = clonePointer(rows[i].Series)
		out[i].Round = clonePointer(rows[i].Round)
		out[i].Limit = clonePointer(rows[i].Limit)
		out[i].Record = clonePointer(rows[i].Record)
		out[i].Via = slices.Clone(rows[i].Via)
		if sign := rows[i].Sign; sign != nil {
			out[i].Sign = &Sign{Import: slices.Clone(sign.Import), Export: slices.Clone(sign.Export)}
		}
		out[i].Entries = slices.Clone(rows[i].Entries)
		for j := range out[i].Entries {
			out[i].Entries[j].Symbols = slices.Clone(rows[i].Entries[j].Symbols)
			out[i].Entries[j].Value = cloneValue(rows[i].Entries[j].Value)
		}
		out[i].Features = slices.Clone(rows[i].Features)
		for j := range out[i].Features {
			out[i].Features[j].Elements = slices.Clone(rows[i].Features[j].Elements)
			out[i].Features[j].And = slices.Clone(rows[i].Features[j].And)
			for k := range out[i].Features[j].And {
				out[i].Features[j].And[k] = slices.Clone(rows[i].Features[j].And[k])
			}
			out[i].Features[j].Values = slices.Clone(rows[i].Features[j].Values)
			for k := range out[i].Features[j].Values {
				out[i].Features[j].Values[k].Values = slices.Clone(rows[i].Features[j].Values[k].Values)
			}
		}
	}
	return out
}

func cloneParts(parts []PartSpec) []PartSpec {
	out := append([]PartSpec(nil), parts...)
	for i := range out {
		if each := parts[i].Each; each != nil {
			out[i].Each = &Each{Kind: each.Kind, Path: slices.Clone(each.Path)}
		}
		out[i].Children = cloneParts(parts[i].Children)
		out[i].Attributes = cloneAttributes(parts[i].Attributes)
		out[i].Servers = append([]ServerRow(nil), parts[i].Servers...)
	}
	return out
}

func cloneFolds(folds []Fold) []Fold {
	out := append([]Fold(nil), folds...)
	for i := range out {
		out[i].SourceItems = append([]string(nil), folds[i].SourceItems...)
	}
	return out
}

func cloneValue(v any) any {
	switch n := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(n))
		for key, item := range n {
			out[key] = cloneValue(item)
		}
		return out
	case []any:
		out := make([]any, len(n))
		for i := range n {
			out[i] = cloneValue(n[i])
		}
		return out
	default:
		return v
	}
}
