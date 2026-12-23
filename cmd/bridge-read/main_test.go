package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/im"
	gfnode "thingfabric.dev/go-fabric/node"
	"thingfabric.dev/go-fabric/tlv"

	"github.com/Project-Helianthus/helianthus-matterreg/node"
	"github.com/Project-Helianthus/helianthus-matterreg/node/nodetest"
	"github.com/Project-Helianthus/helianthus-matterreg/publication"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/catalog"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/solarpower"
)

// asProgram makes the test binary run as the program, so that the tests start
// it as a separate process.
const asProgram = "BRIDGE_READ_AS_PROGRAM"

const (
	powerElement = "pv.ac.aggregate_active_power"
	// The inverter publishes 4200 W that leave it: milliwatts, import positive.
	publishedPower = "-4200000"

	activePower = "ElectricalPowerMeasurement/ActivePower"
	// voltage is given by number; the inverter publishes none.
	voltageByNumber = "0x0090/4"
)

func TestMain(m *testing.M) {
	if os.Getenv(asProgram) != "" {
		main()
	}
	os.Exit(m.Run())
}

// startBridge starts a bridge of this repository with the Solar Power profile on
// a loopback port and publishes one inverter. It returns the bridge's address.
func startBridge(t *testing.T) string {
	t.Helper()
	return startBridgeOn(t, "127.0.0.1:0")
}

func startBridgeOn(t *testing.T, listen string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	source, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg := nodetest.Config(t.TempDir())
	cfg.Profiles = source.Profiles()
	cfg.Roster = []publication.Row{{Element: powerElement, Kind: "attribute", Disposition: publication.Transformed}}
	cfg.Listen, cfg.MDNS = listen, gfnode.MDNS{Off: true}
	bridge, err := node.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := bridge.Stop(context.Background()); err != nil {
			t.Errorf("stop the bridge: %v", err)
		}
	})
	power := node.Selector{PartRole: solarpower.RoleElectricalSensor, ClusterID: 0x0090, AttributeID: 0x0008}
	report, err := bridge.Apply(ctx, []node.Resource{{
		ID: "inverter", Kind: "resource.inverter", Elements: []string{powerElement},
		Values: map[node.Selector]node.Value{power: {Value: int64(-4200000)}},
	}})
	if err != nil || len(report.Endpoints) != 1 || len(report.Refused) != 0 {
		t.Fatalf("publish the inverter: %v, %+v", err, report)
	}
	return bridge.Node().LocalAddr()
}

type result struct {
	code           int
	stdout, stderr string
}

// program runs the program as a separate process whose temporary, home and
// working directories are empty, and checks that they are empty afterwards.
func program(t *testing.T, args ...string) result {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	temporary, home, work := t.TempDir(), t.TempDir(), t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, self, args...)
	command.Env = append(os.Environ(), asProgram+"=1", "TMPDIR="+temporary, "HOME="+home)
	command.Dir = work
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err = command.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	for _, dir := range []string{temporary, home, work} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Errorf("the program left %v in %s", entries, dir)
		}
	}
	return result{command.ProcessState.ExitCode(), stdout.String(), stderr.String()}
}

func callArgs(address string, passcode uint32, more ...string) []string {
	return append([]string{"-address", address, "-passcode", strconv.FormatUint(uint64(passcode), 10)}, more...)
}

func decode(t *testing.T, stdout string) []line {
	t.Helper()
	var lines []line
	decoder := json.NewDecoder(strings.NewReader(stdout))
	for {
		var l line
		if err := decoder.Decode(&l); errors.Is(err, io.EOF) {
			return lines
		} else if err != nil {
			t.Fatalf("%v in %q", err, stdout)
		}
		lines = append(lines, l)
	}
}

func holds(types []deviceType, id uint32, name string) bool {
	return slices.Contains(types, deviceType{ID: id, Name: name})
}

func TestTheProgramPrintsTheDeviceTypeAndThePublishedPower(t *testing.T) {
	address := startBridge(t)
	got := program(t, callArgs(address, fabrictest.DefaultPasscode, "-discriminator", "3840", "-timeout", "1m",
		"-device-type", "SolarPower", "-attribute", activePower, "-attribute", voltageByNumber)...)
	if got.code != 0 || got.stderr != "" {
		t.Fatalf("exit %d, stderr %q, stdout %q", got.code, got.stderr, got.stdout)
	}
	t.Log(got.stdout)
	if n := strings.Count(got.stdout, "\n"); n != 2 {
		t.Fatalf("%d lines, want one for the power and one for the voltage:\n%s", n, got.stdout)
	}
	// The raw text proves that null is printed and not left out.
	if !strings.Contains(got.stdout, `"attribute":"Voltage","attribute_id":4,"value":null}`) {
		t.Errorf("the voltage is not printed as null:\n%s", got.stdout)
	}
	power := decode(t, got.stdout)[0]
	if power.Attribute != "ActivePower" || power.Cluster != "ElectricalPowerMeasurement" || string(power.Value) != publishedPower {
		t.Errorf("power line %+v value %s", power, power.Value)
	}
	if !holds(power.DeviceTypes, 0x0510, "ElectricalSensor") {
		t.Errorf("device types %+v, want ElectricalSensor", power.DeviceTypes)
	}
	if power.PartOf == nil || power.PartOf.Endpoint == power.Endpoint || !holds(power.PartOf.DeviceTypes, 0x0017, "SolarPower") {
		t.Errorf("part of %+v, want the Solar Power endpoint", power.PartOf)
	}
}

// relay listens on a loopback port and relays between one program and the
// bridge; drop says which of the program's datagrams are lost.
func relay(t *testing.T, bridge string, drop func([]byte) bool) string {
	t.Helper()
	target, err := net.ResolveUDPAddr("udp4", bridge)
	if err != nil {
		t.Fatal(err)
	}
	listen := func() *net.UDPConn {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	front, back := listen(), listen()
	var program atomic.Pointer[net.UDPAddr]
	go func() {
		buffer := make([]byte, 2048)
		for {
			n, from, err := front.ReadFromUDP(buffer)
			if err != nil {
				return
			}
			program.Store(from)
			if !drop(buffer[:n]) {
				_, _ = back.WriteToUDP(buffer[:n], target)
			}
		}
	}()
	go func() {
		buffer := make([]byte, 2048)
		for {
			n, _, err := back.ReadFromUDP(buffer)
			if err != nil {
				return
			}
			if to := program.Load(); to != nil {
				_, _ = front.WriteToUDP(buffer[:n], to)
			}
		}
	}()
	return front.LocalAddr().String()
}

// firstOfCASE reports the first message of a CASE handshake: an unsecured
// message with the opcode Sigma1.
func firstOfCASE(datagram []byte) bool {
	opcode := 9
	if len(datagram) > 0 && datagram[0]&0x04 != 0 {
		opcode += 8 // the header carries a source node id
	}
	return len(datagram) > opcode && datagram[1] == 0 && datagram[2] == 0 && datagram[opcode] == 0x30
}

// messages records the messages of a log.
type messages struct {
	slog.Handler
	mu   sync.Mutex
	list []string
}

func (m *messages) Enabled(context.Context, slog.Level) bool { return true }
func (m *messages) WithAttrs([]slog.Attr) slog.Handler       { return m }
func (m *messages) WithGroup(string) slog.Handler            { return m }

func (m *messages) Handle(_ context.Context, r slog.Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.list = append(m.list, r.Message)
	return nil
}

// An operational session that is slow to open makes the SDK's commissioner try
// the network addresses a device reports. The program must not get that far.
func TestASlowSessionTriesNoOtherAddress(t *testing.T) {
	var dropped atomic.Int32
	var until atomic.Pointer[time.Time]
	address := relay(t, startBridge(t), func(datagram []byte) bool {
		if !firstOfCASE(datagram) {
			return false
		}
		deadline := time.Now().Add(3 * time.Second)
		until.CompareAndSwap(nil, &deadline)
		if time.Now().Before(*until.Load()) {
			dropped.Add(1)
			return true
		}
		return false
	})
	log := &messages{}
	sdkLog = log
	t.Cleanup(func() { sdkLog = slog.DiscardHandler })
	var stdout, stderr bytes.Buffer
	code := run(t.Context(), callArgs(address, fabrictest.DefaultPasscode, "-timeout", "1m", "-attribute", activePower), &stdout, &stderr)
	if code != 0 || dropped.Load() == 0 {
		t.Fatalf("exit %d after %d dropped messages, stderr %q", code, dropped.Load(), stderr.String())
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	if len(log.list) == 0 {
		t.Fatal("the SDK's log is empty, so it proves nothing")
	}
	for _, message := range log.list {
		if strings.Contains(message, "address_hinted") || strings.Contains(message, "reconnect_probe") {
			t.Errorf("the SDK logged %s", message)
		}
	}
}

func TestABridgeOnTheIPv6LoopbackAddressIsRead(t *testing.T) {
	got := program(t, callArgs(startBridgeOn(t, "[::1]:0"), fabrictest.DefaultPasscode, "-attribute", activePower)...)
	if got.code != 0 {
		t.Fatalf("exit %d, stderr %q", got.code, got.stderr)
	}
	if lines := decode(t, got.stdout); len(lines) != 1 || string(lines[0].Value) != publishedPower {
		t.Errorf("lines %s", got.stdout)
	}
}

// A check that stops the program must not leave its store behind.
func TestAnInterruptedProgramRemovesItsDirectory(t *testing.T) {
	silentPort, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = silentPort.Close() })
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	temporary := t.TempDir()
	command := exec.CommandContext(ctx, self, callArgs(silentPort.LocalAddr().String(), fabrictest.DefaultPasscode)...)
	command.Env = append(os.Environ(), asProgram+"=1", "TMPDIR="+temporary)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	// The first datagram shows that the program is joining, with its store made
	// and its signal handler in place.
	if err := silentPort.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := silentPort.ReadFromUDP(make([]byte, 2048)); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(temporary); err != nil || len(entries) != 1 {
		t.Fatalf("the program's directory: %v, %v", entries, err)
	}
	if err := command.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := command.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("wait: %v", err)
	}
	if entries, err := os.ReadDir(temporary); err != nil || len(entries) != 0 {
		t.Errorf("the program left %v, %v", entries, err)
	}
}

// The SDK gives one unanswered join up after about 15 seconds. The relay stays
// silent for longer, and the whole session, the operational one too, goes
// through the address of the call.
func TestABridgeThatAnswersLateWithinTheTimeLimitIsJoined(t *testing.T) {
	bridge := startBridge(t)
	answering := time.Now().Add(17 * time.Second)
	address := relay(t, bridge, func([]byte) bool { return time.Now().Before(answering) })
	got := program(t, callArgs(address, fabrictest.DefaultPasscode, "-timeout", "90s", "-attribute", activePower)...)
	if got.code != 0 {
		t.Fatalf("exit %d, stderr %q", got.code, got.stderr)
	}
	if lines := decode(t, got.stdout); len(lines) != 1 || string(lines[0].Value) != publishedPower {
		t.Errorf("lines %s", got.stdout)
	}
}

// lateNode answers as a joined node whose endpoint gets the attribute only
// from its second read of it on.
type lateNode struct{ reads int }

func (n *lateNode) Read(_ context.Context, request client.ReadRequest) (*client.Report, error) {
	report := &client.Report{}
	add := func(path client.AttributePath, value client.Value) {
		report.Attributes = append(report.Attributes, client.AttributeData{
			Path:  im.ConcreteAttributePath{Endpoint: 3, Cluster: path.Cluster, Attribute: path.Attribute, HasEndpoint: true, HasCluster: true, HasAttribute: true},
			Value: value,
		})
	}
	for _, path := range request.Attributes {
		switch {
		case path.Cluster == 0x001D:
			add(path, client.Value{El: tlv.Element{Type: tlv.TypeArray, IsContainer: true}})
		default:
			if n.reads++; n.reads > 1 {
				add(path, client.Value{El: tlv.Element{Type: tlv.TypeNull, IsNull: true}})
			}
		}
	}
	return report, nil
}

func TestAnAttributeThatAppearsWithinTheTimeLimitIsRead(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	node := &lateNode{}
	lines, err := await(ctx, node, options{timeout: time.Minute, attributes: []attribute{{0x0090, 0x0008}}})
	if err != nil || node.reads != 2 || len(lines) != 1 || lines[0].Endpoint != 3 || string(lines[0].Value) != "null" {
		t.Errorf("after %d reads: %v, %+v", node.reads, err, lines)
	}
}

func TestACallWithoutAnAttributePrintsTheEndpoints(t *testing.T) {
	address := startBridge(t)
	got := program(t, callArgs(address, fabrictest.DefaultPasscode, "-device-type", "0x0017")...)
	if got.code != 0 {
		t.Fatalf("exit %d, stderr %q", got.code, got.stderr)
	}
	var found []uint32
	for _, l := range decode(t, got.stdout) {
		if l.Attribute != "" || l.Value != nil {
			t.Errorf("unexpected value in %+v", l)
		}
		found = append(found, l.DeviceTypes[0].ID)
	}
	slices.Sort(found)
	// The inverter, its power source and its electrical sensor.
	if want := []uint32{0x0011, 0x0017, 0x0510}; !slices.Equal(found, want) {
		t.Errorf("device types %v, want %v:\n%s", found, want, got.stdout)
	}
}

func TestTheProgramFailsWithAMessage(t *testing.T) {
	// A port that receives and never answers.
	silentPort, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = silentPort.Close() })
	for _, c := range []struct {
		name    string
		address func(*testing.T) string
		args    []string
		want    []string
	}{
		{
			name:    "no answer",
			address: func(*testing.T) string { return silentPort.LocalAddr().String() },
			args:    []string{"-timeout", "3s", "-attribute", activePower},
			want:    []string{"did not answer within 3s"},
		},
		{
			name:    "refused passcode",
			address: startBridge,
			args:    []string{"-passcode", "20202022", "-attribute", activePower},
			want:    []string{"join the bridge at"},
		},
		{
			name:    "no endpoint with the attribute",
			address: startBridge,
			args:    []string{"-timeout", "10s", "-attribute", activePower, "-attribute", "OnOff/OnOff"},
			want:    []string{"no endpoint with OnOff/OnOff within 10s"},
		},
		{
			name:    "no endpoint of the device type",
			address: startBridge,
			args:    []string{"-timeout", "10s", "-device-type", "Pump", "-attribute", activePower},
			want:    []string{"no endpoint of device type Pump within 10s"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			// A later -passcode replaces the first one.
			started := time.Now()
			got := program(t, callArgs(c.address(t), fabrictest.DefaultPasscode, c.args...)...)
			t.Logf("after %s: %s", time.Since(started).Round(time.Millisecond), got.stderr)
			if got.code != 1 || got.stdout != "" {
				t.Fatalf("exit %d, stdout %q, stderr %q", got.code, got.stdout, got.stderr)
			}
			for _, want := range append(c.want, "bridge-read: ") {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("stderr %q does not hold %q", got.stderr, want)
				}
			}
		})
	}
}

func TestTheProgramRefusesACall(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"no address", []string{"-passcode", "20202021"}, "-address"},
		{"a remote address", callArgs("192.0.2.1:5540", 20202021), "not a loopback address"},
		{"a remote IPv6 address", callArgs("[2001:db8::1]:5540", 20202021), "not a loopback address"},
		{"an unspecified address", callArgs("0.0.0.0:5540", 20202021), "not a loopback address"},
		{"a host name", callArgs("localhost:5540", 20202021), "IP address and a port"},
		{"no port", callArgs("127.0.0.1:0", 20202021), "needs a port"},
		{"no passcode", []string{"-address", "127.0.0.1:5540"}, "-passcode"},
		{"a long discriminator", callArgs("127.0.0.1:5540", 20202021, "-discriminator", "4096"), "-discriminator"},
		{"no time", callArgs("127.0.0.1:5540", 20202021, "-timeout", "0s"), "-timeout"},
		{"an unknown cluster", callArgs("127.0.0.1:5540", 20202021, "-attribute", "Nothing/ActivePower"), `unknown cluster "Nothing"`},
		{"an unknown attribute", callArgs("127.0.0.1:5540", 20202021, "-attribute", "OnOff/Nothing"), `unknown attribute "Nothing"`},
		{"an attribute without a cluster", callArgs("127.0.0.1:5540", 20202021, "-attribute", "ActivePower"), "cluster/attribute"},
		{"an unknown device type", callArgs("127.0.0.1:5540", 20202021, "-device-type", "Nothing"), `unknown device type "Nothing"`},
		{"an argument", callArgs("127.0.0.1:5540", 20202021, "extra"), `unexpected argument "extra"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(t.Context(), c.args, &stdout, &stderr); code != 2 || stdout.Len() != 0 {
				t.Errorf("exit %d, stdout %q", code, stdout.String())
			}
			if !strings.Contains(stderr.String(), c.want) {
				t.Errorf("stderr %q does not hold %q", stderr.String(), c.want)
			}
		})
	}
}
