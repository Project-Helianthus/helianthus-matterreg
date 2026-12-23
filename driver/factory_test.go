package driver

import (
	"context"
	"encoding/json"
	"flag"
	"go/parser"
	"go/token"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	semdriver "github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	"thingfabric.dev/go-fabric/fabrictest"
	gfnode "thingfabric.dev/go-fabric/node"

	"github.com/Project-Helianthus/helianthus-matterreg/node"
	"github.com/Project-Helianthus/helianthus-matterreg/node/nodetest"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/catalog"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

type session struct {
	semdriver.Session
	input semdriver.SemanticInput
	ops   *scopedOps
}

func (s session) SemanticInput() semdriver.SemanticInput { return s.input }

func (s session) ScopedOperations() semdriver.ScopedOperations {
	s.ops.reads++
	return s.ops
}

// scopedOps counts how often the session's scoped operations were read; the
// bridge holds what it was given.
type scopedOps struct{ reads int }

func (*scopedOps) Invoke(context.Context, semdriver.OperationRequest) (semdriver.OperationResult, error) {
	return semdriver.OperationResult{}, nil
}

func (*scopedOps) InvokeCallBound(context.Context, semdriver.OperationRequest) (semdriver.OperationResult, error) {
	return semdriver.OperationResult{}, nil
}

func options(t *testing.T, store string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(Options{EndpointStore: store})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestBindFlagsRegistersBothOptionsWithTheFalseDefault(t *testing.T) {
	fs := flag.NewFlagSet("host", flag.ContinueOnError)
	read := NewFactory().BindFlags(fs)
	enabledFlag := fs.Lookup(FlagEnabled)
	if enabledFlag == nil || enabledFlag.Name != "matter-library-enabled" || enabledFlag.DefValue != "false" {
		t.Fatalf("enabled flag: %+v", enabledFlag)
	}
	storeFlag := fs.Lookup(FlagEndpointStore)
	if storeFlag == nil || storeFlag.Name != "matter-endpoint-store" {
		t.Fatalf("store flag: %+v", storeFlag)
	}
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	enabled, cfg := read()
	if enabled || cfg.Enabled {
		t.Fatal("the library is enabled by default")
	}
	plans, err := NewFactory().Plan(cfg)
	if err != nil || plans != nil {
		t.Fatalf("disabled plan = %v, %v", plans, err)
	}
}

func TestExplicitEnablementAndTheSelectedStoreReachPlanAfterParse(t *testing.T) {
	dir := t.TempDir()
	fs := flag.NewFlagSet("host", flag.ContinueOnError)
	factory := NewFactory()
	read := factory.BindFlags(fs)
	if err := fs.Parse([]string{"-matter-library-enabled", "-matter-endpoint-store", dir}); err != nil {
		t.Fatal(err)
	}
	enabled, cfg := read()
	if !enabled || !cfg.Enabled {
		t.Fatal("explicit enablement is not read")
	}
	plans, err := factory.Plan(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 1 || plans[0].Driver != Kind || plans[0].Instance != DefaultInstance {
		t.Fatalf("plans = %+v", plans)
	}
	if len(plans[0].Transports) != 1 || plans[0].Transports[0].ConfigKey != dir {
		t.Fatalf("the selected store did not reach the plan: %+v", plans[0].Transports)
	}
}

func TestASecondHostPassesTheSameOptionsWithoutFlags(t *testing.T) {
	dir := t.TempDir()
	cfg := semdriver.Config{Instance: "second", Enabled: true, Options: options(t, dir)}
	plans, err := NewFactory().Plan(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 1 || plans[0].Instance != "second" || plans[0].Transports[0].ConfigKey != dir {
		t.Fatalf("plans = %+v", plans)
	}
	instance, err := NewFactory().Construct(context.Background(), plans[0])
	if err != nil || instance == nil {
		t.Fatalf("construct: %v", err)
	}
}

func TestPlanIsPureAndRefusesBadOptions(t *testing.T) {
	factory := NewFactory()
	dir := t.TempDir()
	cfg := semdriver.Config{Instance: "one", Enabled: true, Options: options(t, filepath.Join(dir, "absent")), SecretRef: "ref"}
	first, err := factory.Plan(cfg)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := factory.Plan(cfg)
	if !reflect.DeepEqual(first, second) {
		t.Fatal("plan differs between calls")
	}
	if _, err := os.Stat(filepath.Join(dir, "absent")); !os.IsNotExist(err) {
		t.Fatal("plan touched the filesystem")
	}
	if strings.Contains(string(mustJSON(t, first)), "ref") {
		t.Fatal("plan carries the secret reference")
	}
	for name, raw := range map[string]string{
		"empty store":   `{"endpoint_store":""}`,
		"unknown field": `{"endpoint_store":"x","other":1}`,
		"trailing":      `{"endpoint_store":"x"} {}`,
		"absent":        ``,
	} {
		if _, err := factory.Plan(semdriver.Config{Instance: "one", Enabled: true, Options: json.RawMessage(raw)}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := factory.Plan(semdriver.Config{Enabled: true, Options: options(t, "x")}); err == nil {
		t.Error("empty instance key planned")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestDescriptorDeclaresMatterKindAndNoFamily(t *testing.T) {
	d := NewFactory().Descriptor()
	if !reflect.DeepEqual(d.Kinds, []semdriver.DriverKind{Kind}) || len(d.Families) != 0 || d.Validate() != nil {
		t.Fatalf("descriptor = %+v", d)
	}
}

func TestConstructRefusesAPlanOfAnotherShape(t *testing.T) {
	factory := NewFactory()
	for name, plan := range map[string]semdriver.InstancePlan{
		"other driver": {Driver: "other", Instance: "i"},
		"no transport": {Driver: Kind, Instance: "i"},
	} {
		if _, err := factory.Construct(context.Background(), plan); err == nil {
			t.Errorf("%s constructed", name)
		}
	}
}

func TestStartTakesTheSessionInputAndStopClosesIt(t *testing.T) {
	dir := t.TempDir()
	factory := NewFactory()
	plans, err := factory.Plan(semdriver.Config{Instance: "one", Enabled: true, Options: options(t, dir)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	instance, err := factory.Construct(ctx, plans[0])
	if err != nil {
		t.Fatal(err)
	}
	input := nodetest.NewInput()
	input.Publish(nil, nil)
	ops := &scopedOps{}
	if err := instance.Start(ctx, session{input: input, ops: ops}); err != nil {
		t.Fatal(err)
	}
	if ops.reads != 1 {
		t.Fatalf("the session's scoped operations were read %d times", ops.reads)
	}
	if input.Captures != 1 {
		t.Fatalf("the session input was captured %d times", input.Captures)
	}
	if _, err := os.Stat(filepath.Join(dir, node.StoreFile)); err != nil {
		t.Fatalf("the store file is not in the selected directory: %v", err)
	}
	if err := instance.Start(ctx, session{input: input, ops: ops}); err == nil {
		t.Fatal("second start accepted")
	}
	instance.FenceWithdrawal()
	if report := instance.Stop(ctx); !report.Confirmed || report.Err != nil {
		t.Fatalf("stop = %+v", report)
	}
	if report := instance.Stop(ctx); !report.Confirmed {
		t.Fatalf("second stop = %+v", report)
	}
}

// The roster names the element of every row and its fallback once. Mutation
// caught: a fallback left out, so that the publication rule withholds the fact
// of a zone that publishes no other heating setpoint.
func TestTheRosterNamesTheFallbackOfARow(t *testing.T) {
	row := composition.AttributeRow{Origin: composition.OriginSemreg, Element: "a.first", Fallback: "a.second"}
	declared := composition.AttributeRow{Origin: composition.OriginDeclared, Element: "a.third"}
	inner := composition.AttributeRow{Origin: composition.OriginSemreg, Element: "a.second", Fallback: "a.fourth"}
	var got []string
	for _, item := range rosterOf([]composition.Profile{{
		Attributes: []composition.AttributeRow{row, declared},
		Parts:      []composition.PartSpec{{Role: "part", Attributes: []composition.AttributeRow{inner}}},
	}}) {
		got = append(got, item.Element)
	}
	if want := []string{"a.first", "a.fourth", "a.second"}; !slices.Equal(got, want) {
		t.Fatalf("roster %v, want %v", got, want)
	}
}

// TestFactoryUsesTheProfileOfEveryDeviceKind publishes one resource of each
// catalog kind with one mapped fact. A battery pack, a charger, a heat
// generator, an inverter and a grid connection have a null or a declared value,
// or no part, for every fact they lack; each other kind is refused by its
// missing rows and none for want of a profile.
func TestFactoryUsesTheProfileOfEveryDeviceKind(t *testing.T) {
	source, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	var items []nodetest.Item
	for _, profile := range source.Profiles() {
		items = append(items, nodetest.Item{ID: "synthetic." + profile.Kind, Kind: profile.Kind, Facts: []nodetest.Fact{{Element: "evse.ac.current"}}})
	}
	items = append(items, nodetest.Item{ID: "synthetic.unmapped", Kind: "resource.unmapped", Facts: []nodetest.Fact{{Element: "evse.ac.current"}}})
	raw, err := json.Marshal(Options{EndpointStore: t.TempDir(), Listen: "127.0.0.1:0", AnnounceOff: true})
	if err != nil {
		t.Fatal(err)
	}
	factory := NewFactory()
	plans, err := factory.Plan(semdriver.Config{Instance: "one", Enabled: true, Options: raw})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	constructed, err := factory.Construct(ctx, plans[0])
	if err != nil {
		t.Fatal(err)
	}
	input := nodetest.NewInput()
	input.Publish(items, nil)
	if err := constructed.Start(ctx, session{input: input, ops: &scopedOps{}}); err != nil {
		t.Fatal(err)
	}
	report := constructed.(*instance).bridge.Report()
	if stopped := constructed.Stop(ctx); !stopped.Confirmed {
		t.Fatalf("stop = %+v", stopped)
	}
	var served []string
	for _, endpoint := range report.Endpoints {
		served = append(served, endpoint.Kind)
	}
	slices.Sort(served)
	want := []string{"resource.battery_pack", "resource.evse", "resource.grid_connection", "resource.heat_generator", "resource.inverter"}
	if !slices.Equal(served, want) || len(report.Refused) != len(items)-len(served) {
		t.Fatalf("%d resources, served %v, refused %+v", len(items), served, report.Refused)
	}
	for _, refusal := range report.Refused {
		if refusal.ResourceID == "synthetic.unmapped" {
			if refusal.Reason != "no composition profile for kind resource.unmapped" {
				t.Errorf("unmapped kind: %+v", refusal)
			}
		} else if len(refusal.Missing) == 0 {
			t.Errorf("%s is refused without a missing row: %s", refusal.ResourceID, refusal.Reason)
		}
	}
}

func TestDriverImportsNeitherTheHostNorTheRuntime(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no source files")
	}
	for _, name := range files {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range file.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			if strings.Contains(path, "semreg/host") || strings.Contains(path, "semreg/runtime") || strings.Contains(path, "sdkfabric") {
				t.Errorf("%s imports %s", name, path)
			}
		}
	}
}

// networkCases varies each network member of Options alone and then all of them,
// with the flags that select the same options and the SDK network configuration
// they must become.
var networkCases = []struct {
	name    string
	options Options
	flags   []string
	want    gfnode.Network
}{
	{name: "none"},
	{
		name: "listen", options: Options{Listen: "127.0.0.1:15540"},
		flags: []string{"-matter-listen", "127.0.0.1:15540"},
		want:  gfnode.Network{Listen: "127.0.0.1:15540"},
	},
	{
		name: "other listen", options: Options{Listen: "[::1]:15541"},
		flags: []string{"-matter-listen", "[::1]:15541"},
		want:  gfnode.Network{Listen: "[::1]:15541"},
	},
	{
		name: "announcement off", options: Options{AnnounceOff: true},
		flags: []string{"-matter-announce-off"},
		want:  gfnode.Network{MDNS: gfnode.MDNS{Off: true}},
	},
	{
		name: "host name", options: Options{AnnounceHostName: "synthetic-host"},
		flags: []string{"-matter-announce-host-name", "synthetic-host"},
		want:  gfnode.Network{MDNS: gfnode.MDNS{HostName: "synthetic-host"}},
	},
	{
		name: "interfaces", options: Options{AnnounceInterfaces: []string{"synth1", "synth0"}},
		flags: []string{"-matter-announce-interfaces", "synth1,synth0"},
		want:  gfnode.Network{MDNS: gfnode.MDNS{Interfaces: []string{"synth1", "synth0"}}},
	},
	{
		name: "all",
		options: Options{
			Listen: "127.0.0.1:15542", AnnounceOff: true, AnnounceHostName: "other-host",
			AnnounceInterfaces: []string{"synth2"},
		},
		flags: []string{
			"-matter-listen", "127.0.0.1:15542", "-matter-announce-off",
			"-matter-announce-host-name", "other-host", "-matter-announce-interfaces", "synth2",
		},
		want: gfnode.Network{
			Listen: "127.0.0.1:15542",
			MDNS:   gfnode.MDNS{Off: true, HostName: "other-host", Interfaces: []string{"synth2"}},
		},
	},
}

// recordingLauncher keeps the configuration the SDK is given.
type recordingLauncher struct {
	node.Launcher
	got []gfnode.Config
}

func (l *recordingLauncher) Launch(ctx context.Context, cfg gfnode.Config) (node.Running, error) {
	l.got = append(l.got, cfg)
	return l.Launcher.Launch(ctx, cfg)
}

func sdkNetwork(t *testing.T, config semdriver.Config) gfnode.Network {
	t.Helper()
	plans, err := NewFactory().Plan(config)
	if err != nil || len(plans) != 1 {
		t.Fatalf("plan = %+v, %v", plans, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	built, err := NewFactory().Construct(ctx, plans[0])
	if err != nil {
		t.Fatal(err)
	}
	configured := built.(*instance)
	input := nodetest.NewInput()
	input.Publish(nil, nil)
	launcher := &recordingLauncher{Launcher: &nodetest.SiteLauncher{Site: fabrictest.NewSite(t, fabrictest.Options{})}}
	if err := configured.start(ctx, session{input: input, ops: &scopedOps{}}, launcher); err != nil {
		t.Fatal(err)
	}
	if report := configured.Stop(ctx); !report.Confirmed || report.Err != nil {
		t.Fatalf("stop = %+v", report)
	}
	if len(launcher.got) != 1 {
		t.Fatalf("the SDK was configured %d times", len(launcher.got))
	}
	return launcher.got[0].Network
}

func TestSDKReceivesTheOptionsAsItsNetworkConfiguration(t *testing.T) {
	for _, tc := range networkCases {
		t.Run(tc.name, func(t *testing.T) {
			selected := tc.options
			selected.EndpointStore = t.TempDir()
			raw, err := json.Marshal(selected)
			if err != nil {
				t.Fatal(err)
			}
			got := sdkNetwork(t, semdriver.Config{Instance: "one", Enabled: true, Options: raw})
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("network = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestFlagsReachTheSDKNetworkConfiguration(t *testing.T) {
	for _, tc := range networkCases {
		t.Run(tc.name, func(t *testing.T) {
			fs := flag.NewFlagSet("host", flag.ContinueOnError)
			read := NewFactory().BindFlags(fs)
			args := append([]string{"-matter-library-enabled", "-matter-endpoint-store", t.TempDir()}, tc.flags...)
			if err := fs.Parse(args); err != nil {
				t.Fatal(err)
			}
			_, cfg := read()
			if got := sdkNetwork(t, cfg); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("network = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestNetworkFlagsDefaultToNoChoice(t *testing.T) {
	fs := flag.NewFlagSet("host", flag.ContinueOnError)
	read := NewFactory().BindFlags(fs)
	for name, def := range map[string]string{
		"matter-listen": "", "matter-announce-off": "false",
		"matter-announce-host-name": "", "matter-announce-interfaces": "",
	} {
		if got := fs.Lookup(name); got == nil || got.DefValue != def {
			t.Errorf("flag %s: %+v", name, got)
		}
	}
	dir := t.TempDir()
	if err := fs.Parse([]string{"-matter-library-enabled", "-matter-endpoint-store", dir}); err != nil {
		t.Fatal(err)
	}
	_, cfg := read()
	if string(cfg.Options) != string(options(t, dir)) {
		t.Fatalf("options = %s", cfg.Options)
	}
	plans, err := NewFactory().Plan(cfg)
	if err != nil || len(plans) != 1 || len(plans[0].Transports) != 1 {
		t.Fatalf("plan without a network option = %+v, %v", plans, err)
	}
}

func TestNetworkClaimConflictsOnlyWithTheSameStore(t *testing.T) {
	claims := func(store string) []semdriver.TransportClaim {
		raw, err := json.Marshal(Options{EndpointStore: store, Listen: "127.0.0.1:0", AnnounceOff: true})
		if err != nil {
			t.Fatal(err)
		}
		plans, err := NewFactory().Plan(semdriver.Config{Instance: "one", Enabled: true, Options: raw})
		if err != nil || len(plans) != 1 || len(plans[0].Transports) != 2 {
			t.Fatalf("plan = %+v, %v", plans, err)
		}
		if plans[0].Transports[0].ConfigKey != store {
			t.Fatalf("store claim = %+v", plans[0].Transports[0])
		}
		return plans[0].Transports
	}
	dir := t.TempDir()
	first, second := claims(filepath.Join(dir, "a")), claims(filepath.Join(dir, "b"))
	if first[1].ConfigKey == second[1].ConfigKey {
		t.Fatalf("two stores share the network claim key %q", first[1].ConfigKey)
	}
	for name, transports := range map[string][]semdriver.TransportClaim{
		"other second claim": {first[0], first[0]},
		"two network claims": {first[0], first[1], first[1]},
		"network claim only": {first[1]},
	} {
		plan := semdriver.InstancePlan{Driver: Kind, Instance: "one", Transports: transports}
		if _, err := NewFactory().Construct(context.Background(), plan); err == nil {
			t.Errorf("%s constructed", name)
		}
	}
}

// freeLoopbackPorts returns n distinct UDP ports that are free on 127.0.0.1.
func freeLoopbackPorts(t *testing.T, n int) []int {
	t.Helper()
	ports := make([]int, n)
	for i := range ports {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		ports[i] = conn.LocalAddr().(*net.UDPAddr).Port
	}
	return ports
}

func TestTwoBridgesListenOnTheirOwnLoopbackAddresses(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	factory := NewFactory()
	ports := freeLoopbackPorts(t, 2)
	bridges := make([]*instance, len(ports))
	for i, port := range ports {
		raw, err := json.Marshal(Options{
			EndpointStore: t.TempDir(), Listen: net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), AnnounceOff: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		plans, err := factory.Plan(semdriver.Config{Instance: "bridge-" + strconv.Itoa(i), Enabled: true, Options: raw})
		if err != nil || len(plans) != 1 {
			t.Fatalf("plan = %+v, %v", plans, err)
		}
		built, err := factory.Construct(ctx, plans[0])
		if err != nil {
			t.Fatal(err)
		}
		bridges[i] = built.(*instance)
		input := nodetest.NewInput()
		input.Publish(nil, nil)
		if err := bridges[i].Start(ctx, session{input: input, ops: &scopedOps{}}); err != nil {
			t.Fatalf("bridge %d: %v", i, err)
		}
		t.Cleanup(func() {
			if report := built.Stop(context.Background()); !report.Confirmed || report.Err != nil {
				t.Errorf("stop = %+v", report)
			}
		})
	}
	for i, port := range ports {
		sdk := bridges[i].bridge.Node()
		if got, want := sdk.LocalAddr(), net.JoinHostPort("127.0.0.1", strconv.Itoa(port)); got != want {
			t.Errorf("bridge %d listens on %s, want %s", i, got, want)
		}
		if sdk.MDNSEnabled() {
			t.Errorf("bridge %d announces", i)
		}
		if conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}); err == nil {
			conn.Close()
			t.Errorf("port %d is not held on 127.0.0.1", port)
		}
		// A wildcard listener would hold the port on every other address too.
		conn, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback, Port: port})
		if err != nil {
			t.Errorf("port %d is held beyond 127.0.0.1: %v", port, err)
			continue
		}
		conn.Close()
	}
}
