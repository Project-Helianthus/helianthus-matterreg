package composition

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/pilot"
)

func TestLoadAcceptedPilot(t *testing.T) {
	source, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	profile, ok := source.Lookup(pilot.ResourceKind)
	if !ok {
		t.Fatal("pilot kind is not loaded")
	}
	if _, ok := source.Lookup("resource.other"); ok {
		t.Fatal("unknown kind fell back to a profile")
	}
	onDisk, err := os.ReadFile(filepath.Join("..", "pilot", "profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(profile.Document, bytes.TrimSpace(onDisk)) || !bytes.Equal(profile.Document, bytes.TrimSpace(pilot.Document())) {
		t.Fatal("loaded document is not the pilot entry")
	}
	mandatory := 0
	for _, row := range profile.Attributes {
		if row.Mandatory {
			mandatory++
		}
	}
	if mandatory == 0 {
		t.Fatal("pilot mandatory rows are empty")
	}
	if len(profile.Commands) != 0 || len(profile.Parts) != 0 || profile.PartKey != "" {
		t.Fatalf("pilot commands %#v parts %#v", profile.Commands, profile.Parts)
	}
	profile.Commands = append(profile.Commands, CommandRow{ClusterID: 1, ElementID: 2, Operation: "mutated"})
	again, ok := source.Lookup(pilot.ResourceKind)
	if !ok || len(again.Commands) != 0 {
		t.Fatal("lookup shares command storage")
	}
	if _, err := NewSource([]Profile{profile, profile}); err == nil {
		t.Fatal("duplicate resource kind accepted")
	}
}

func TestProfileStructure(t *testing.T) {
	source, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	base, ok := source.Lookup(pilot.ResourceKind)
	if !ok {
		t.Fatal(err)
	}
	cases := map[string]func(*Profile){
		"duplicate part role": func(p *Profile) {
			p.Parts = []PartSpec{{Role: "sensor", DeviceTypeID: 0x0510, Count: 1}, {Role: "sensor", DeviceTypeID: 0x0510, Count: 1}}
		},
		"empty part role": func(p *Profile) {
			p.Parts = []PartSpec{{Role: "", DeviceTypeID: 0x0510, Count: 1}}
		},
		"wrong part selector": func(p *Profile) {
			p.Commands = []CommandRow{{PartKey: "missing", ClusterID: 0x0090, ElementID: 0x0005}}
		},
		"duplicate command selector": func(p *Profile) {
			p.Parts = []PartSpec{{Role: "sensor", DeviceTypeID: 0x0510, Count: 1}}
			p.Commands = []CommandRow{
				{PartKey: "sensor", ClusterID: 0x0090, ElementID: 0x0005, Operation: "semreg.operation.one", Capability: "semreg.capability.one", InverseEncoder: "encoder.one"},
				{PartKey: "sensor", ClusterID: 0x0090, ElementID: 0x0005, Operation: "semreg.operation.two", Capability: "semreg.capability.two", InverseEncoder: "encoder.two"},
			}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			profile := base
			profile.Parts = nil
			profile.Commands = nil
			mutate(&profile)
			if err := validateProfile(profile); err == nil {
				t.Fatalf("accepted %s", name)
			}
		})
	}
	if err := validateProfile(base); err != nil {
		t.Fatal(err)
	}
}

func TestPilotKindResolvesOnceWithComposedIdentity(t *testing.T) {
	raw, err := os.ReadFile("profiles.json")
	if err != nil {
		t.Fatal(err)
	}
	var fileDoc struct {
		SchemaVersion int              `json:"schema_version"`
		Profiles      []map[string]any `json:"profiles"`
	}
	if err := json.Unmarshal(raw, &fileDoc); err != nil {
		t.Fatal(err)
	}
	if fileDoc.SchemaVersion != 1 || len(fileDoc.Profiles) != 1 {
		t.Fatalf("composition file %d entries", len(fileDoc.Profiles))
	}
	lockRaw, err := os.ReadFile(filepath.Join("..", "..", "sdk", "matter-sdk.lock.json"))
	if err != nil {
		t.Fatal(err)
	}
	var lock struct {
		SDK     map[string]any `json:"sdk"`
		Mapping map[string]any `json:"mapping"`
	}
	if err := json.Unmarshal(lockRaw, &lock); err != nil {
		t.Fatal(err)
	}
	entry := fileDoc.Profiles[0]
	for _, field := range []string{"module", "release_tag", "checksum"} {
		if entry[field] != lock.SDK[field] {
			t.Fatalf("entry %s %v differs from the lock", field, entry[field])
		}
	}
	if !reflect.DeepEqual(entry["mapping"], lock.Mapping) {
		t.Fatal("entry mapping differs from the lock")
	}
	pilotFile, err := os.ReadFile(filepath.Join("..", "pilot", "profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pilotEntry map[string]any
	if err := json.Unmarshal(pilotFile, &pilotEntry); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(entry, pilotEntry) {
		t.Fatal("composition entry differs in content from the pilot profile")
	}
	source, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(source.byKind) != 1 {
		t.Fatalf("loaded %d kinds", len(source.byKind))
	}
	profile, ok := source.Lookup(pilot.ResourceKind)
	if !ok {
		t.Fatal("pilot kind is not loaded")
	}
	var loaded map[string]any
	if err := json.Unmarshal(profile.Document, &loaded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(loaded, entry) {
		t.Fatal("pilot kind does not resolve to the composition entry")
	}
}

func TestProfilesReturnsEveryKindWithoutSharingRows(t *testing.T) {
	source, err := NewSource([]Profile{
		{Kind: "synthetic.z", Attributes: []AttributeRow{{Name: "last"}}},
		{
			Kind: "synthetic.a",
			Attributes: []AttributeRow{{
				Name: "first", Symbols: map[string]uint64{"one": 1}, Via: []Hop{{Relation: "one"}}, Sign: &Sign{Import: []string{"one"}, Export: []string{"one"}},
			}},
			Parts: []PartSpec{{Role: "part", DeviceTypeID: 0x0510, Count: 1, Each: &Each{Kind: "one", Path: []Hop{{Relation: "one"}}}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	profiles := source.Profiles()
	if len(profiles) != 2 || profiles[0].Kind != "synthetic.a" || profiles[1].Kind != "synthetic.z" {
		t.Fatalf("profiles = %+v, want both kinds in order", profiles)
	}
	profiles[0].Attributes[0].Name = "changed"
	row, each := &profiles[0].Attributes[0], profiles[0].Parts[0].Each
	row.Symbols["one"] = 2
	row.Via[0].Relation, row.Sign.Import[0], row.Sign.Export[0] = "changed", "changed", "changed"
	each.Kind, each.Path[0].Relation = "changed", "changed"
	profile, ok := source.Lookup("synthetic.a")
	if !ok || profile.Attributes[0].Name != "first" || profile.Attributes[0].Symbols["one"] != 1 {
		t.Fatalf("profile enumeration shared attribute storage: %+v", profile)
	}
	row, each = &profile.Attributes[0], profile.Parts[0].Each
	if row.Via[0].Relation != "one" || row.Sign.Import[0] != "one" || row.Sign.Export[0] != "one" || each.Kind != "one" || each.Path[0].Relation != "one" {
		t.Fatalf("profile enumeration shared the storage of a rule: %+v %+v %+v", row.Via, row.Sign, each)
	}
}

// targetDocumentSHA256 is the SHA-256 of the bytes of the merged Matter target
// document: api/v1/targets/matter-1.6.1-v1.json in the public repository
// Project-Helianthus/helianthus-docs-semantic, at the fixed revision that the owner
// decision on issue #202 of this repository links. It was computed from that
// document and not copied from the lock. It changes only when the target moves, and
// is then computed again in the same way.
const targetDocumentSHA256 = "18374093512e448b1c9c3a1ef05d6f92f7d138f577f0b7b0824511cc2cdb817b"

// Mutation caught: a wrong target digest written to the lock and to both profile
// files alike, with the composition digest computed again. The test is offline and
// does not read the document, which is not in this repository: it compares the three
// files with the constant above. Whether the constant is the digest of the document
// is checked against the document when the constant changes.
func TestTheMappingPinsTheMergedTargetDocument(t *testing.T) {
	type pinned struct {
		Mapping struct {
			SHA256 string `json:"sha256"`
		} `json:"mapping"`
	}
	read := func(into any, path ...string) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(path...))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, into); err != nil {
			t.Fatal(err)
		}
	}
	var lock, pilotFile pinned
	var composed struct {
		Profiles []pinned `json:"profiles"`
	}
	read(&lock, "..", "..", "sdk", "matter-sdk.lock.json")
	read(&pilotFile, "..", "pilot", "profile.json")
	read(&composed, "profiles.json")
	for i, entry := range append([]pinned{lock, pilotFile}, composed.Profiles...) {
		if entry.Mapping.SHA256 != targetDocumentSHA256 {
			t.Errorf("mapping %d (lock, pilot, composition) pins %s, want %s", i, entry.Mapping.SHA256, targetDocumentSHA256)
		}
	}
}
