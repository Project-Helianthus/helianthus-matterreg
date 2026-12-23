package catalog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

func hopText(hops []composition.Hop) string {
	var out []string
	for _, hop := range hops {
		step := hop.Relation
		if hop.Back {
			step += " back"
		}
		if hop.Sole {
			step += " sole"
		}
		out = append(out, step)
	}
	return strings.Join(out, " > ")
}

func jsonText(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// rowText states every source field of a row on one line.
func rowText(t *testing.T, row composition.AttributeRow) string {
	t.Helper()
	line := fmt.Sprintf("  %04X/%04X %s", row.ClusterID, row.AttributeID, row.ReportName())
	if row.Origin != composition.OriginSemreg {
		line += " = " + row.Origin
		if row.Origin == composition.OriginDeclared || row.Declared != nil {
			line += " " + jsonText(t, row.Declared)
		}
	} else {
		line += fmt.Sprintf(" < %s@%s %s [%s] %s", row.PackID, row.PackVersion, row.Element, row.Dimension, row.Encoder)
		if row.Declared != nil {
			line += " else " + jsonText(t, row.Declared)
		}
	}
	add := func(is bool, name string, value any) {
		if is {
			line += " " + name + "=" + jsonText(t, value)
		}
	}
	add(row.Own, "own", true)
	add(row.Absent != "", "absent", row.Absent)
	add(row.Round != nil, "round", row.Round)
	add(len(row.Qualifiers) != 0, "qualifiers", row.Qualifiers)
	add(len(row.Via) != 0, "via", hopText(row.Via))
	add(row.Sign != nil, "sign", row.Sign)
	add(len(row.Symbols) != 0, "symbols", row.Symbols)
	add(len(row.Entries) != 0, "entries", row.Entries)
	add(row.Each != "", "each", row.Each)
	add(row.Maximum != 0, "maximum", row.Maximum)
	add(row.Fallback != "", "fallback", row.Fallback)
	add(row.FallbackSource != nil, "fallback_source", row.FallbackSource)
	add(row.Series != nil, "series", row.Series)
	add(row.WithFeature != 0, "with_feature", row.WithFeature)
	add(len(row.Features) != 0, "features", row.Features)
	add(row.Require != 0, "require", row.Require)
	if row.While != nil {
		line += " while=" + jsonText(t, row.While.Value)
		for _, condition := range row.While.Any {
			fact := condition.Fact
			line += fmt.Sprintf(" {%s@%s %s [%s] is %s", fact.PackID, fact.PackVersion, fact.Element, fact.Dimension, jsonText(t, condition.Is))
			if fact.Own {
				line += " own"
			}
			if len(fact.Via) != 0 {
				line += " via=" + jsonText(t, hopText(fact.Via))
			}
			line += "}"
		}
	}
	return line
}

func profileText(t *testing.T, profile composition.Profile) []string {
	t.Helper()
	out := []string{profile.Kind}
	for _, row := range profile.Attributes {
		out = append(out, rowText(t, row))
	}
	var parts func([]composition.PartSpec, string)
	parts = func(specs []composition.PartSpec, above string) {
		for _, part := range specs {
			line := " part " + above + part.Role
			if part.Optional {
				line += " optional"
			}
			if part.Complete {
				line += " complete"
			}
			if part.Each != nil {
				line += " each " + part.Each.Kind + " else " + hopText(part.Each.Path)
			}
			out = append(out, line)
			for _, row := range part.Attributes {
				if row.PartKey != part.Role {
					t.Errorf("%s row %s sits at %q", part.Role, row.ReportName(), row.PartKey)
				}
				out = append(out, rowText(t, row))
			}
			parts(part.Children, above+part.Role+"/")
		}
	}
	parts(profile.Parts, "")
	for _, row := range profile.Commands {
		// A command without a symbol ends at its inverse encoder.
		out = append(out, strings.TrimRight(fmt.Sprintf(" command %q %04X/%04X %s %s %s %s %s",
			row.PartKey, row.ClusterID, row.ElementID, row.Operation, row.Capability, row.Argument, row.InverseEncoder, row.Symbol), " "))
	}
	return out
}

// The file states each row, part and command of the four electrical devices with
// every field that decides its value. Mutation caught: any change of a source,
// a unit, a bound, a sign rule, a symbol or a relation of one of them.
func TestElectricalDevicesHaveTheRowsOfTheTarget(t *testing.T) {
	source, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "electrical_rows.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, kind := range []string{"resource.inverter", "resource.battery_pack", "resource.evse", "resource.grid_connection"} {
		profile, ok := source.Lookup(kind)
		if !ok {
			t.Fatalf("no profile of %s", kind)
		}
		got = append(got, profileText(t, profile)...)
		for _, row := range profile.Attributes {
			if row.PartKey != "" {
				t.Errorf("%s: root row %s sits at %q", kind, row.ReportName(), row.PartKey)
			}
		}
	}
	want := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Fatalf("line %d\n got %s\nwant %s", i+1, got[i], want[i])
		}
	}
	if len(got) != len(want) {
		t.Fatalf("%d lines, want %d", len(got), len(want))
	}
}

// A device appears once: the kinds that contain one of the four have no profile.
// Mutation caught: a PV system listed beside its inverter.
func TestNoContainerOfAnElectricalDeviceIsPublished(t *testing.T) {
	source, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"resource.pv_system", "resource.battery", "resource.storage_system", "resource.charging_station", "resource.meter"} {
		if _, ok := source.Lookup(kind); ok {
			t.Errorf("%s has a profile", kind)
		}
	}
	if _, ok := source.Lookup("resource.electrical_circuit"); !ok {
		t.Error("the profile of a circuit is gone")
	}
	if !slices.ContainsFunc(source.Profiles(), func(p composition.Profile) bool { return p.Kind == "resource.grid_connection" }) {
		t.Error("a grid connection has no profile")
	}
}
