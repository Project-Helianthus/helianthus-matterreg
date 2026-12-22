package catalog

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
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
