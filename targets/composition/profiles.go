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
)

// CommandRow is one mapped attribute or request command.
// PartKey is empty for the root endpoint.
type CommandRow struct {
	PartKey        string
	ClusterID      uint32
	ElementID      uint32
	Operation      string
	Capability     string
	InverseEncoder string
}

// ServerRow is one cluster served at a part.
type ServerRow struct {
	ClusterID uint32
	Name      string
	Revision  uint32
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
type PartSpec struct {
	Role         string
	DeviceTypeID uint32
	Revision     uint32
	Count        int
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
	out.Commands = append([]CommandRow(nil), profile.Commands...)
	out.Parts = cloneParts(profile.Parts)
	out.Folds = cloneFolds(profile.Folds)
	return out
}

func cloneAttributes(rows []AttributeRow) []AttributeRow {
	out := append([]AttributeRow(nil), rows...)
	for i := range out {
		out[i].Declared = cloneValue(rows[i].Declared)
		out[i].Symbols = maps.Clone(rows[i].Symbols)
	}
	return out
}

func cloneParts(parts []PartSpec) []PartSpec {
	out := append([]PartSpec(nil), parts...)
	for i := range out {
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
