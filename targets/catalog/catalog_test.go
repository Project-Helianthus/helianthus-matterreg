package catalog

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// namedKinds reads the resource kinds from the source of the packages under
// targets/clusters, so a package the catalog does not list is seen too.
func namedKinds(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "clusters", "*", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("cluster sources: %d files, %v", len(files), err)
	}
	var kinds []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			literal, ok := n.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			if value, err := strconv.Unquote(literal.Value); err == nil && strings.HasPrefix(value, "resource.") {
				kinds = append(kinds, value)
			}
			return true
		})
	}
	return kinds
}

func TestCatalogHoldsOneProfileForEachNamedKind(t *testing.T) {
	source, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	named := namedKinds(t)
	slices.Sort(named)
	if unique := slices.Compact(slices.Clone(named)); len(named) == 0 || len(unique) != len(named) {
		t.Fatalf("kinds named by the cluster packages %v", named)
	}
	var held []string
	for _, profile := range source.Profiles() {
		held = append(held, profile.Kind)
	}
	slices.Sort(held)
	if !slices.Equal(held, named) {
		t.Fatalf("catalog kinds %v\nnamed kinds %v", held, named)
	}
}

func TestCatalogProfilesDeclareTheirRootDeviceType(t *testing.T) {
	source, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range source.Profiles() {
		if !slices.ContainsFunc(profile.Attributes, func(row composition.AttributeRow) bool {
			return row.ClusterID == 0x001D && row.AttributeID == 0 && row.Origin == composition.OriginDeclared
		}) {
			t.Errorf("%s declares no root device type", profile.Kind)
		}
	}
}

func TestCatalogCallersDoNotShareRows(t *testing.T) {
	source, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	first := source.Profiles()[0]
	first.Attributes[0].Name = "changed"
	if again, ok := source.Lookup(first.Kind); !ok || again.Attributes[0].Name == "changed" {
		t.Fatal("a caller changed the catalog")
	}
}

// Every command of a profile names a part and a cluster the profile mounts, and
// the kinds the target maps an operation for have commands. Mutation caught: a
// kind whose commands the catalog drops.
func TestCatalogCommandsSitAtMountedClusters(t *testing.T) {
	source, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	commands := map[string]int{}
	for _, profile := range source.Profiles() {
		mounted := map[string][]uint32{}
		for _, row := range profile.Attributes {
			mounted[row.PartKey] = append(mounted[row.PartKey], row.ClusterID)
		}
		for _, part := range profile.Parts {
			for _, row := range part.Attributes {
				mounted[part.Role] = append(mounted[part.Role], row.ClusterID)
			}
		}
		for _, row := range profile.Commands {
			if !slices.Contains(mounted[row.PartKey], row.ClusterID) {
				t.Errorf("%s has a command at %q cluster %#x, which it does not mount", profile.Kind, row.PartKey, row.ClusterID)
			}
			commands[profile.Kind]++
		}
	}
	for kind, want := range map[string]int{
		"resource.zone": 8, "resource.domestic_hot_water": 6, "resource.pump": 4, "resource.heat_generator": 2,
		"resource.evse": 6, "resource.battery_pack": 2,
	} {
		if commands[kind] != want {
			t.Errorf("%s has %d commands, want %d", kind, commands[kind], want)
		}
	}
}

// Mutations caught: the operation of the other side, the groups of a feature
// rule or the values by features shared between callers.
func TestCatalogCallersDoNotShareTheSides(t *testing.T) {
	source, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	change := func(profile composition.Profile) {
		for i := range profile.Commands {
			if other := profile.Commands[i].Other; other != nil {
				other.Operation = "changed"
				for value := range other.Symbols {
					other.Symbols[value][0] = "changed"
				}
			}
		}
		for i := range profile.Attributes {
			for key := range profile.Attributes[i].ByFeatures {
				profile.Attributes[i].ByFeatures[key] = "changed"
			}
			for _, rule := range profile.Attributes[i].Features {
				for _, group := range rule.And {
					group[0] = "changed"
				}
			}
		}
	}
	want, ok := source.Lookup("resource.zone")
	if !ok {
		t.Fatal("no zone profile")
	}
	first, _ := source.Lookup("resource.zone")
	change(first)
	again, _ := source.Lookup("resource.zone")
	if reflect.DeepEqual(first, want) || !reflect.DeepEqual(again, want) {
		t.Fatal("a caller changed the catalog")
	}
}

// Mutations caught: the conditions of a rule or the hops to the subject of one
// shared between callers.
func TestCatalogCallersDoNotShareTheRules(t *testing.T) {
	source, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	var conditions, hops int
	change := func(rows []composition.AttributeRow) {
		for _, row := range rows {
			if row.While == nil {
				continue
			}
			for i := range row.While.Any {
				condition := &row.While.Any[i]
				condition.Is, conditions = "changed", conditions+1
				for j := range condition.Fact.Via {
					condition.Fact.Via[j].Relation, hops = "changed", hops+1
				}
			}
			row.While.Value = "changed"
		}
	}
	for _, kind := range []string{"resource.evse", "resource.battery_pack"} {
		want, ok := source.Lookup(kind)
		if !ok {
			t.Fatal("no profile of " + kind)
		}
		first, _ := source.Lookup(kind)
		change(first.Attributes)
		for _, part := range first.Parts {
			change(part.Attributes)
		}
		again, _ := source.Lookup(kind)
		if reflect.DeepEqual(first, want) || !reflect.DeepEqual(again, want) {
			t.Errorf("a caller changed the catalog of %s", kind)
		}
	}
	if conditions == 0 || hops == 0 {
		t.Fatalf("%d conditions and %d hops changed", conditions, hops)
	}
}
