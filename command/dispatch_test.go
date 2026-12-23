package command_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"
	"thingfabric.dev/go-fabric/cluster/spec"
	"thingfabric.dev/go-fabric/cluster/spec/deviceenergymanagement"
	"thingfabric.dev/go-fabric/cluster/spec/energyevse"
	"thingfabric.dev/go-fabric/cluster/spec/thermostat"
	"thingfabric.dev/go-fabric/cluster/spec/waterheatermanagement"
	"thingfabric.dev/go-fabric/im"

	"github.com/Project-Helianthus/helianthus-matterreg/command"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/zone"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

const (
	operationID  = "thermal.operation.set_temperature"
	capabilityID = "thermal.capability.set_temperature"
)

var node = driver.NodeRef{Bridge: "bridge.synthetic", ID: "zone-a"}

var row = composition.CommandRow{
	ClusterID: 0x0201, ElementID: 0x0012, Operation: operationID, Capability: capabilityID,
	InverseEncoder: command.InverseCentiCelsiusToKelvin,
}

type input struct {
	cut   driver.SemanticCut
	after func()
}

func (i *input) Capture(context.Context, driver.Filter) (driver.SemanticCut, error) {
	if i.after != nil {
		i.after()
	}
	return i.cut, nil
}

func (*input) Resume(context.Context, driver.Cursor, driver.Filter) (driver.Changes, error) {
	return driver.Changes{}, errors.New("not used")
}

func (*input) RetrieveLens(context.Context, graph.CutRef, graph.LensRequest) (graph.LensResult, error) {
	return graph.LensResult{}, errors.New("not used")
}

func (*input) SumMembers(context.Context, graph.CutRef, graph.LensRequest, semreg.DefinitionRef, semreg.ResourceID) (graph.MemberSum, error) {
	return graph.MemberSum{}, errors.New("not used")
}

type call struct {
	bound    bool
	request  driver.OperationRequest
	deadline time.Time
	has      bool
	ctxErr   error
}

type ops struct {
	mu     sync.Mutex
	calls  []call
	result driver.OperationResult
	err    error
}

func (o *ops) record(ctx context.Context, bound bool, r driver.OperationRequest) (driver.OperationResult, error) {
	deadline, has := ctx.Deadline()
	o.mu.Lock()
	defer o.mu.Unlock()
	o.calls = append(o.calls, call{bound: bound, request: r, deadline: deadline, has: has, ctxErr: ctx.Err()})
	return o.result, o.err
}

func (o *ops) Invoke(ctx context.Context, r driver.OperationRequest) (driver.OperationResult, error) {
	return o.record(ctx, false, r)
}

func (o *ops) InvokeCallBound(ctx context.Context, r driver.OperationRequest) (driver.OperationResult, error) {
	return o.record(ctx, true, r)
}

func ptr[T any](v T) *T { return &v }

func cut() driver.SemanticCut {
	pack := semreg.PackRef{ID: "helianthus.pack.thermal", Version: "1.0.0"}
	service := semreg.ServiceInstance{
		InstanceID: "service.a", AssetID: "asset.a", BindingID: "binding.a", SourceEpochID: "epoch.a",
		DriverGeneration: "2", Resource: ptr(semreg.ResourceID("zone-a")), Revision: "3",
	}
	capability := semreg.CapabilityInstance{
		InstanceID: "capability.a", AssetID: "asset.a", ServiceInstance: "service.a",
		Definition: semreg.DefinitionRef{Pack: pack, ID: capabilityID, Version: "1.0.0"},
		BindingID:  "binding.a", SourceEpochID: "epoch.a", DriverGeneration: "2", Revision: "4",
	}
	route := driver.SettingRoute{
		For:       driver.Element{Subject: node, Key: semreg.FactKey{FactID: "thermal.setpoint.temperature_setpoint"}},
		Operation: semreg.DefinitionRef{Pack: pack, ID: operationID, Version: "1.0.0"},
	}
	route.Route.CapabilityInstance, route.Route.ServiceInstance = "capability.a", "service.a"
	route.Route.BindingID, route.Route.SourceEpochID, route.Route.DriverGeneration = "binding.a", "epoch.a", "2"
	return driver.SemanticCut{
		Snapshots: []semreg.Snapshot{{
			AssetID: "asset.a", Revisions: semreg.RevisionVector{Semantic: "7", Capabilities: "5"},
			Services: []semreg.ServiceInstance{service}, Capabilities: []semreg.CapabilityInstance{capability},
		}},
		SettingRoutes: []driver.SettingRoute{route},
	}
}

func confirmed() driver.OperationResult {
	return driver.OperationResult{Status: command.StatusReadbackConfirmed}
}

func TestConfirmedWriteSucceedsAndFillsTheRequestFromTheCut(t *testing.T) {
	o := &ops{result: confirmed()}
	if err := command.New(node, &input{cut: cut()}, o).Write(context.Background(), row, int16(2100)); err != nil {
		t.Fatal(err)
	}
	if len(o.calls) != 1 || !o.calls[0].bound {
		t.Fatalf("calls %+v", o.calls)
	}
	r := o.calls[0].request
	want := driver.OperationRequest{
		AssetID: "asset.a", BindingID: "binding.a", CapabilityInstanceID: "capability.a", Operation: cut().SettingRoutes[0].Operation,
		ExpectedSemanticRevision: "7", ExpectedCapabilityRevision: "5", ExpectedCapabilityInstanceRevision: "4",
		ExpectedDriverGeneration: "2", ExpectedSourceEpochID: "epoch.a",
	}
	if r.AssetID != want.AssetID || r.BindingID != want.BindingID || r.CapabilityInstanceID != want.CapabilityInstanceID ||
		r.Operation != want.Operation || r.ExpectedSemanticRevision != want.ExpectedSemanticRevision ||
		r.ExpectedCapabilityRevision != want.ExpectedCapabilityRevision || r.ExpectedCapabilityInstanceRevision != want.ExpectedCapabilityInstanceRevision ||
		r.ExpectedDriverGeneration != want.ExpectedDriverGeneration || r.ExpectedSourceEpochID != want.ExpectedSourceEpochID {
		t.Fatalf("request %+v", r)
	}
	if r.Preconditions == nil || len(r.Preconditions) != 0 || r.Timeout != 0 {
		t.Fatalf("preconditions %v timeout %v", r.Preconditions, r.Timeout)
	}
}

// Every field of the route identity is varied alone. Each mutation of the
// production match that stops comparing the field makes its case send a call.
func TestEachFieldOfTheRouteIdentityIsRequired(t *testing.T) {
	cases := map[string]struct {
		field string
		edit  func(*driver.SemanticCut)
	}{
		"route subject":            {"route.For.Subject (resource ref)", func(c *driver.SemanticCut) { c.SettingRoutes[0].For.Subject.ID = "zone-b" }},
		"route subject bridge":     {"route.For.Subject.Bridge", func(c *driver.SemanticCut) { c.SettingRoutes[0].For.Subject.Bridge = "bridge.other" }},
		"route operation":          {"route.Operation.ID", func(c *driver.SemanticCut) { c.SettingRoutes[0].Operation.ID = "thermal.operation.other" }},
		"route capability":         {"route.Route.CapabilityInstance", func(c *driver.SemanticCut) { c.SettingRoutes[0].Route.CapabilityInstance = "capability.b" }},
		"route service":            {"route.Route.ServiceInstance", func(c *driver.SemanticCut) { c.SettingRoutes[0].Route.ServiceInstance = "service.b" }},
		"route binding":            {"route.Route.BindingID", func(c *driver.SemanticCut) { c.SettingRoutes[0].Route.BindingID = "binding.b" }},
		"route epoch":              {"route.Route.SourceEpochID", func(c *driver.SemanticCut) { c.SettingRoutes[0].Route.SourceEpochID = "epoch.b" }},
		"route generation":         {"route.Route.DriverGeneration", func(c *driver.SemanticCut) { c.SettingRoutes[0].Route.DriverGeneration = "3" }},
		"capability definition":    {"capability.Definition.ID", func(c *driver.SemanticCut) { c.Snapshots[0].Capabilities[0].Definition.ID = "thermal.capability.read" }},
		"capability asset":         {"capability.AssetID", func(c *driver.SemanticCut) { c.Snapshots[0].Capabilities[0].AssetID = "asset.b" }},
		"capability service":       {"capability.ServiceInstance", func(c *driver.SemanticCut) { c.Snapshots[0].Capabilities[0].ServiceInstance = "service.b" }},
		"capability binding":       {"capability.BindingID", func(c *driver.SemanticCut) { c.Snapshots[0].Capabilities[0].BindingID = "binding.b" }},
		"capability epoch":         {"capability.SourceEpochID", func(c *driver.SemanticCut) { c.Snapshots[0].Capabilities[0].SourceEpochID = "epoch.b" }},
		"capability generation":    {"capability.DriverGeneration", func(c *driver.SemanticCut) { c.Snapshots[0].Capabilities[0].DriverGeneration = "1" }},
		"service resource":         {"service.Resource", func(c *driver.SemanticCut) { c.Snapshots[0].Services[0].Resource = ptr(semreg.ResourceID("zone-b")) }},
		"service without resource": {"service.Resource nil", func(c *driver.SemanticCut) { c.Snapshots[0].Services[0].Resource = nil }},
		"service asset":            {"service.AssetID", func(c *driver.SemanticCut) { c.Snapshots[0].Services[0].AssetID = "asset.b" }},
		"service binding":          {"service.BindingID", func(c *driver.SemanticCut) { c.Snapshots[0].Services[0].BindingID = "binding.b" }},
		"service epoch":            {"service.SourceEpochID", func(c *driver.SemanticCut) { c.Snapshots[0].Services[0].SourceEpochID = "epoch.b" }},
		"service generation":       {"service.DriverGeneration", func(c *driver.SemanticCut) { c.Snapshots[0].Services[0].DriverGeneration = "1" }},
		"no route":                 {"route list empty", func(c *driver.SemanticCut) { c.SettingRoutes = nil }},
		"two routes":               {"route list holds the route twice", func(c *driver.SemanticCut) { c.SettingRoutes = append(c.SettingRoutes, c.SettingRoutes[0]) }},
		"no snapshot":              {"snapshot list empty", func(c *driver.SemanticCut) { c.Snapshots = nil }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := cut()
			tc.edit(&c)
			o := &ops{result: confirmed()}
			err := command.New(node, &input{cut: c}, o).Write(context.Background(), row, int16(2100))
			if !errors.Is(err, command.ErrNoRoute) {
				t.Fatalf("%s: %v", tc.field, err)
			}
			if len(o.calls) != 0 {
				t.Fatalf("%s: %d calls", tc.field, len(o.calls))
			}
		})
	}
}

func TestRowFieldsOfOperationAndCapabilityAreRequired(t *testing.T) {
	for name, edit := range map[string]func(*composition.CommandRow){
		"operation":  func(r *composition.CommandRow) { r.Operation = "thermal.operation.other" },
		"capability": func(r *composition.CommandRow) { r.Capability = "thermal.capability.other" },
	} {
		t.Run(name, func(t *testing.T) {
			r := row
			edit(&r)
			o := &ops{result: confirmed()}
			if err := command.New(node, &input{cut: cut()}, o).Write(context.Background(), r, int16(2100)); !errors.Is(err, command.ErrNoRoute) || len(o.calls) != 0 {
				t.Fatalf("%v, %d calls", err, len(o.calls))
			}
		})
	}
}

func TestOnlyReadbackConfirmedIsSuccess(t *testing.T) {
	for _, status := range []driver.OperationStatus{command.StatusAccepted, command.StatusProtocolAck, command.StatusFailed, command.StatusUnknown, "UNAVAILABLE", ""} {
		o := &ops{result: driver.OperationResult{Status: status}}
		err := command.New(node, &input{cut: cut()}, o).Write(context.Background(), row, int16(2100))
		if !errors.Is(err, command.ErrNotConfirmed) {
			t.Fatalf("status %q: %v", status, err)
		}
	}
	o := &ops{result: confirmed(), err: errors.New("router failure")}
	if err := command.New(node, &input{cut: cut()}, o).Write(context.Background(), row, int16(2100)); err == nil {
		t.Fatal("an error from the call was success")
	}
}

func TestAbsoluteDeadlineUsesTheFiniteEntryWithTheRemainingBudget(t *testing.T) {
	for _, budget := range []time.Duration{20 * time.Millisecond, 72 * time.Hour} {
		o := &ops{result: confirmed()}
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		err := command.New(node, &input{cut: cut()}, o).Write(ctx, row, int16(2100))
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		c := o.calls[0]
		if c.bound || !c.has {
			t.Fatalf("entry %+v", c)
		}
		if c.request.Timeout <= 0 || c.request.Timeout > budget || budget-c.request.Timeout > 5*time.Second {
			t.Fatalf("budget %v passed as %v", budget, c.request.Timeout)
		}
	}
}

func TestExpiredDeadlineIsPassedUnchangedToTheFiniteEntry(t *testing.T) {
	o := &ops{result: driver.OperationResult{Status: command.StatusFailed}}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if err := command.New(node, &input{cut: cut()}, o).Write(ctx, row, int16(2100)); err == nil {
		t.Fatal("a refused call was success")
	}
	if len(o.calls) != 1 || o.calls[0].bound || o.calls[0].request.Timeout > 0 {
		t.Fatalf("calls %+v", o.calls)
	}
}

func TestCallBoundChildIsCancelledOnReturnAndFollowsTheCallback(t *testing.T) {
	var seen context.Context
	o := &ops{result: confirmed()}
	probe := &probeOps{ops: o, seen: &seen}
	if err := command.New(node, &input{cut: cut()}, probe).Write(context.Background(), row, int16(2100)); err != nil {
		t.Fatal(err)
	}
	if seen.Err() == nil {
		t.Fatal("the child of the callback was not cancelled on return")
	}
	parent, cancel := context.WithCancel(context.Background())
	in := &input{cut: cut(), after: cancel}
	o = &ops{result: driver.OperationResult{Status: command.StatusFailed}}
	err := command.New(node, in, o).Write(parent, row, int16(2100))
	if err == nil || len(o.calls) != 1 || !errors.Is(o.calls[0].ctxErr, context.Canceled) {
		t.Fatalf("cancellation before the call: err %v calls %+v", err, o.calls)
	}
}

func TestCancellationAfterAPossibleSendIsNotSuccessAndIsNotReplayed(t *testing.T) {
	o := &ops{result: driver.OperationResult{Status: command.StatusUnknown}, err: context.Canceled}
	err := command.New(node, &input{cut: cut()}, o).Write(context.Background(), row, int16(2100))
	if err == nil {
		t.Fatalf("err %v", err)
	}
	if len(o.calls) != 1 {
		t.Fatalf("%d calls", len(o.calls))
	}
}

type probeOps struct {
	*ops
	seen *context.Context
}

func (p *probeOps) InvokeCallBound(ctx context.Context, r driver.OperationRequest) (driver.OperationResult, error) {
	*p.seen = ctx
	return p.ops.InvokeCallBound(ctx, r)
}

func TestNothingIsCalledWithoutPortsOrInverseOrValue(t *testing.T) {
	o := &ops{result: confirmed()}
	if err := command.New(node, nil, o).Write(context.Background(), row, int16(1)); !errors.Is(err, command.ErrNoPorts) {
		t.Fatal(err)
	}
	if err := command.New(node, &input{cut: cut()}, nil).Write(context.Background(), row, int16(1)); !errors.Is(err, command.ErrNoPorts) {
		t.Fatal(err)
	}
	var none *command.Dispatcher
	if err := none.Write(context.Background(), row, int16(1)); !errors.Is(err, command.ErrNoPorts) {
		t.Fatal(err)
	}
	unknown := row
	unknown.InverseEncoder = "no_such_inverse"
	if err := command.New(node, &input{cut: cut()}, o).Write(context.Background(), unknown, int16(1)); !errors.Is(err, command.ErrNoInverse) {
		t.Fatal(err)
	}
	for _, value := range []any{nil, "text", struct{ A, B int8 }{1, 2}, struct{}{}, (*int16)(nil), uint64(1 << 63)} {
		if err := command.New(node, &input{cut: cut()}, o).Write(context.Background(), row, value); err == nil {
			t.Fatalf("value %#v was dispatched", value)
		}
	}
	if len(o.calls) != 0 {
		t.Fatalf("%d calls", len(o.calls))
	}
}

func TestInversesAreExactDecimals(t *testing.T) {
	cases := []struct {
		inverse, argument, unit, coefficient string
		exponent                             int32
		value                                any
	}{
		{command.InverseCentiCelsiusToKelvin, "thermal.setpoint.temperature_setpoint", "unit.kelvin", "29415", -2, int16(2100)},
		{command.InverseCentiCelsiusToKelvin, "thermal.setpoint.temperature_setpoint", "unit.kelvin", "27315", -2, int16(0)},
		{command.InverseCentiCelsiusToKelvin, "thermal.setpoint.temperature_setpoint", "unit.kelvin", "26315", -2, int16(-1000)},
		{command.InverseMilliampereToAmpere, "evse.limit.allocated_current", "unit.ampere", "16", 0, int64(16000)},
		{command.InverseMilliampereToAmpere, "evse.limit.allocated_current", "unit.ampere", "6", 0, struct{ MaximumChargeCurrent uint16 }{6000}},
	}
	for _, tc := range cases {
		o := &ops{result: confirmed()}
		r := row
		r.InverseEncoder = tc.inverse
		if err := command.New(node, &input{cut: cut()}, o).Write(context.Background(), r, tc.value); err != nil {
			t.Fatal(err)
		}
		argument := o.calls[0].request.Arguments[0]
		quantity := argument.Value.Quantity
		if string(argument.ID) != tc.argument || argument.Value.Kind != semreg.ValueQuantity || string(quantity.Unit) != tc.unit ||
			quantity.Number.Coefficient != tc.coefficient || quantity.Number.Exponent10 != tc.exponent {
			t.Fatalf("%s %v: %+v", tc.inverse, tc.value, argument)
		}
	}
}

// The session names no bridge for a mounted resource, so the mount carries
// none and the route is matched by the resource id; a second route of the same
// resource id under another bridge is a second match and gives no write.
func TestAMountWithoutABridgeMatchesTheRouteByResourceID(t *testing.T) {
	bare := driver.NodeRef{ID: node.ID}
	o := &ops{result: confirmed()}
	if err := command.New(bare, &input{cut: cut()}, o).Write(context.Background(), row, int16(2100)); err != nil {
		t.Fatal(err)
	}
	if len(o.calls) != 1 {
		t.Fatalf("calls %d", len(o.calls))
	}
	twice := cut()
	other := twice.SettingRoutes[0]
	other.For.Subject.Bridge = "bridge.other"
	twice.SettingRoutes = append(twice.SettingRoutes, other)
	o = &ops{result: confirmed()}
	if err := command.New(bare, &input{cut: twice}, o).Write(context.Background(), row, int16(2100)); !errors.Is(err, command.ErrNoRoute) || len(o.calls) != 0 {
		t.Fatalf("%v, %d calls", err, len(o.calls))
	}
	elsewhere := cut()
	elsewhere.SettingRoutes[0].For.Subject.ID = "zone-b"
	o = &ops{result: confirmed()}
	if err := command.New(bare, &input{cut: elsewhere}, o).Write(context.Background(), row, int16(2100)); !errors.Is(err, command.ErrNoRoute) || len(o.calls) != 0 {
		t.Fatalf("%v, %d calls", err, len(o.calls))
	}
}

// attributeKey is an attribute of a part. seen is what an endpoint shows: its
// attribute values, and the usable facts of the resource by element.
type attributeKey struct {
	part               string
	cluster, attribute uint32
}

type seen struct {
	values map[attributeKey]any
	facts  map[string]semreg.Value
}

func (s seen) Value(part string, cluster, attribute uint32) (any, bool) {
	value, ok := s.values[attributeKey{part, cluster, attribute}]
	return value, ok
}

func (s seen) Published(element string) bool { _, ok := s.facts[element]; return ok }

func (s seen) Fact(element string) (semreg.Value, bool) {
	value, ok := s.facts[element]
	return value, ok && value.Kind != ""
}

func (s seen) on(context.Context, graph.CutRef) (command.Observed, error) { return s, nil }

func symbolValue(element string, tokens ...string) semreg.Value {
	symbols := make([]semreg.Symbol, len(tokens))
	for i, token := range tokens {
		symbols[i] = semreg.Symbol{Namespace: semreg.DefinitionID(element), Token: element + "." + token, Known: true}
	}
	if len(symbols) == 1 {
		return semreg.Value{Kind: semreg.ValueSymbol, Symbol: &symbols[0]}
	}
	return semreg.Value{Kind: semreg.ValueSymbols, Symbols: symbols}
}

func quantity(coefficient string, exponent int32, unit semreg.DefinitionID) semreg.Value {
	return semreg.Value{Kind: semreg.ValueQuantity, Quantity: &semreg.Quantity{Number: semreg.Decimal{Coefficient: coefficient, Exponent10: exponent}, Unit: unit}}
}

// thermostatOf shows the setpoint and limits of a thermostat, in the order
// setpoint, absolute minimum, absolute maximum, minimum, maximum; the user
// limits are left out where they are not given.
func thermostatOf(part string, values ...int16) seen {
	attributes := []uint32{thermostat.AttrOccupiedHeatingSetpoint, thermostat.AttrAbsMinHeatSetpointLimit, thermostat.AttrAbsMaxHeatSetpointLimit,
		thermostat.AttrMinHeatSetpointLimit, thermostat.AttrMaxHeatSetpointLimit}
	out := seen{values: map[attributeKey]any{}, facts: map[string]semreg.Value{setpointElement: quantity("29415", -2, "unit.kelvin")}}
	for i, value := range values {
		out.values[attributeKey{part, thermostat.ClusterID, attributes[i]}] = value
	}
	return out
}

const (
	setpointElement = "thermal.setpoint.occupied_heating"
	modeElement     = "thermal.mode.dhw"
	offeredElement  = "thermal.mode.dhw_supported"
	runningElement  = "thermal.status.pump_running"
	boostElement    = "thermal.dhw.boost_state"
	powerElement    = "energy.esa.requested_power"
)

func argumentText(fields []semreg.TypedField) string {
	out := make([]string, len(fields))
	for i, field := range fields {
		value := field.Value
		switch {
		case value.Quantity != nil:
			out[i] = fmt.Sprintf("%s=%se%d %s", field.ID, value.Quantity.Number.Coefficient, value.Quantity.Number.Exponent10, value.Quantity.Unit)
		case value.Symbol != nil:
			out[i] = fmt.Sprintf("%s=%s", field.ID, value.Symbol.Token)
		case value.Boolean != nil:
			out[i] = fmt.Sprintf("%s=%v", field.ID, *value.Boolean)
		case value.Time != nil:
			out[i] = fmt.Sprintf("%s=%s %s", field.ID, value.Time.UnixNanoseconds, value.Time.ClockID)
		}
	}
	return strings.Join(out, "; ")
}

type ruleCase struct {
	name  string
	row   composition.CommandRow
	value any
	seen  seen
	// want is the arguments of the one request; without it the value is refused
	// with status, or with err where the refusal states no status.
	want   string
	status im.StatusCode
	err    error
}

func runRules(t *testing.T, cases []ruleCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.row.Operation, tc.row.Capability = operationID, capabilityID
			o := &ops{result: confirmed()}
			err := command.NewObserving(node, &input{cut: cut()}, o, tc.seen.on).Write(context.Background(), tc.row, tc.value)
			if tc.want != "" {
				if err != nil || len(o.calls) != 1 {
					t.Fatalf("%v, %d calls", err, len(o.calls))
				}
				if got := argumentText(o.calls[0].request.Arguments); got != tc.want {
					t.Fatalf("arguments %s, want %s", got, tc.want)
				}
				for _, field := range o.calls[0].request.Arguments {
					if err := field.Validate(); err != nil {
						t.Fatalf("%s: %v", field.ID, err)
					}
				}
				return
			}
			if err == nil || len(o.calls) != 0 {
				t.Fatalf("%v, %d calls", err, len(o.calls))
			}
			if tc.err != nil && !errors.Is(err, tc.err) {
				t.Fatalf("%v, want %v", err, tc.err)
			}
			if tc.status != 0 && spec.StatusOf(err) != tc.status {
				t.Fatalf("status %v of %v, want %v", spec.StatusOf(err), err, tc.status)
			}
		})
	}
}

func setpointRow(inverse, part string) composition.CommandRow {
	return composition.CommandRow{PartKey: part, ClusterID: thermostat.ClusterID, InverseEncoder: inverse, Argument: setpointElement}
}

// Mutations caught: a check against the absolute limit where a user limit is
// reported, an exclusive bound, a limit of another part, a missing limit taken
// as no limit.
func TestASetpointStaysInsideTheReportedLimits(t *testing.T) {
	write := setpointRow(command.InverseSetpoint, "")
	user := thermostatOf("", 2100, 500, 3500, 1000, 3000)
	runRules(t, []ruleCase{
		{name: "inside", row: write, value: int16(2150), seen: user, want: setpointElement + "=29465e-2 unit.kelvin"},
		{name: "no trailing zero", row: write, value: int16(2685), seen: user, want: setpointElement + "=3e2 unit.kelvin"},
		{name: "at the minimum", row: write, value: int16(1000), seen: user, want: setpointElement + "=28315e-2 unit.kelvin"},
		{name: "at the maximum", row: write, value: int16(3000), seen: user, want: setpointElement + "=30315e-2 unit.kelvin"},
		{name: "below the user limit", row: write, value: int16(999), seen: user, status: im.StatusConstraintError},
		{name: "above the user limit", row: write, value: int16(3001), seen: user, status: im.StatusConstraintError},
		{name: "absolute minimum", row: write, value: int16(500), seen: thermostatOf("", 2100, 500, 3500), want: setpointElement + "=27815e-2 unit.kelvin"},
		{name: "below the absolute limit", row: write, value: int16(499), seen: thermostatOf("", 2100, 500, 3500), status: im.StatusConstraintError},
		{name: "above the absolute limit", row: write, value: int16(3501), seen: thermostatOf("", 2100, 500, 3500), status: im.StatusConstraintError},
		{name: "no limits", row: write, value: int16(2100), seen: thermostatOf("", 2100), err: command.ErrUnobserved},
		{name: "no maximum", row: write, value: int16(2100), seen: thermostatOf("", 2100, 500), err: command.ErrUnobserved},
		{name: "limits of another part", row: write, value: int16(2100), seen: thermostatOf("other", 2100, 500, 3500), err: command.ErrUnobserved},
		{name: "null", row: write, value: (*int16)(nil), seen: user},
	})
}

// Mutations caught: a wrong step, a step past a limit, the cooling setpoint
// moved, a step from a value the cut does not hold.
func TestAStepMovesTheObservedSetpoint(t *testing.T) {
	step := setpointRow(command.InverseSetpointStep, "")
	move := func(mode thermostat.SetpointRaiseLowerModeEnum, amount int8) thermostat.SetpointRaiseLowerRequest {
		return thermostat.SetpointRaiseLowerRequest{Mode: mode, Amount: amount}
	}
	shown := thermostatOf("", 2100, 500, 3500, 1000, 3000)
	stale := thermostatOf("", 2100, 500, 3500)
	stale.facts[setpointElement] = semreg.Value{}
	unset := thermostatOf("", 2100, 500, 3500)
	delete(unset.values, attributeKey{"", thermostat.ClusterID, thermostat.AttrOccupiedHeatingSetpoint})
	request := move(thermostat.SetpointRaiseLowerModeHeat, 5)
	runRules(t, []ruleCase{
		{name: "raise", row: step, value: &request, seen: shown, want: setpointElement + "=29465e-2 unit.kelvin"},
		{name: "lower both", row: step, value: move(thermostat.SetpointRaiseLowerModeBoth, -5), seen: shown, want: setpointElement + "=29365e-2 unit.kelvin"},
		{name: "raise to the limit", row: step, value: move(thermostat.SetpointRaiseLowerModeHeat, 127), seen: shown, want: setpointElement + "=30315e-2 unit.kelvin"},
		{name: "lower to the limit", row: step, value: move(thermostat.SetpointRaiseLowerModeHeat, -128), seen: shown, want: setpointElement + "=28315e-2 unit.kelvin"},
		{name: "cooling", row: step, value: move(thermostat.SetpointRaiseLowerModeCool, 5), seen: shown, err: command.ErrRefused},
		{name: "another request", row: step, value: int16(5), seen: shown, err: command.ErrRefused},
		{name: "no usable fact", row: step, value: request, seen: stale, err: command.ErrUnobserved},
		{name: "no setpoint", row: step, value: request, seen: unset, err: command.ErrUnobserved},
		{name: "no limits", row: step, value: request, seen: thermostatOf("", 2100), err: command.ErrUnobserved},
	})
}

// Mutations caught: the user limit of one side held to the wrong limits, or to
// the absolute limit of the other side where a user limit is reported.
func TestAUserLimitStaysBetweenItsNeighbours(t *testing.T) {
	minimum, maximum := setpointRow(command.InverseMinimumLimit, ""), setpointRow(command.InverseMaximumLimit, "")
	user, absolute := thermostatOf("", 2100, 500, 3500, 1000, 3000), thermostatOf("", 2100, 500, 3500)
	kelvin := func(coefficient string) string { return setpointElement + "=" + coefficient + "e-2 unit.kelvin" }
	runRules(t, []ruleCase{
		{name: "minimum at the absolute", row: minimum, value: int16(500), seen: user, want: kelvin("27815")},
		{name: "minimum at the maximum", row: minimum, value: int16(3000), seen: user, want: kelvin("30315")},
		{name: "minimum below the absolute", row: minimum, value: int16(499), seen: user, status: im.StatusConstraintError},
		{name: "minimum above the maximum", row: minimum, value: int16(3001), seen: user, status: im.StatusConstraintError},
		{name: "minimum without a user maximum", row: minimum, value: int16(3500), seen: absolute, want: kelvin("30815")},
		{name: "maximum at the absolute", row: maximum, value: int16(3500), seen: user, want: kelvin("30815")},
		{name: "maximum at the minimum", row: maximum, value: int16(1000), seen: user, want: kelvin("28315")},
		{name: "maximum above the absolute", row: maximum, value: int16(3501), seen: user, status: im.StatusConstraintError},
		{name: "maximum below the minimum", row: maximum, value: int16(999), seen: user, status: im.StatusConstraintError},
		{name: "maximum without a user minimum", row: maximum, value: int16(500), seen: absolute, want: kelvin("27815")},
		{name: "no absolute limit", row: minimum, value: int16(1000), seen: thermostatOf("", 2100), err: command.ErrUnobserved},
	})
}

// Mutations caught: the first symbol sent though the resource offers the
// second, a mode sent that is not offered, a mode sent without the feature it
// needs, the status of an unknown mode number.
func TestACodeIsTheSymbolTheResourceTakes(t *testing.T) {
	symbols := map[uint64][]string{0: {"off"}, 1: {"auto"}, 3: {"manual", "on"}}
	free := composition.CommandRow{ClusterID: 0x0200, InverseEncoder: command.InverseSymbol, Argument: modeElement, Symbols: symbols, Needs: map[uint64]uint32{1: 8}}
	chosen := composition.CommandRow{ClusterID: 0x009E, InverseEncoder: command.InverseSymbol, Argument: modeElement, Symbols: symbols, Choices: offeredElement}
	offers := func(tokens ...string) seen {
		return seen{facts: map[string]semreg.Value{offeredElement: symbolValue(offeredElement, tokens...)}}
	}
	features := func(value any) seen {
		return seen{values: map[attributeKey]any{{"", 0x0200, 0xFFFC}: value}}
	}
	unknown := offers("off", "auto")
	unknown.facts[offeredElement].Symbols[1].Known = false
	runRules(t, []ruleCase{
		{name: "code", row: free, value: uint8(0), want: modeElement + "=off"},
		{name: "code with its feature", row: free, value: uint8(1), seen: features(uint32(9)), want: modeElement + "=auto"},
		{name: "code without its feature", row: free, value: uint8(1), seen: features(uint32(1)), err: command.ErrRefused},
		{name: "code without a feature map", row: free, value: uint8(1), err: command.ErrRefused},
		{name: "no such code", row: free, value: uint8(2), err: command.ErrRefused},
		{name: "negative code", row: free, value: int8(-1), err: command.ErrRefused},
		{name: "first offered", row: chosen, value: uint8(3), seen: offers("on", "manual"), want: modeElement + "=manual"},
		{name: "second offered", row: chosen, value: uint8(3), seen: offers("off", "on"), want: modeElement + "=on"},
		{name: "not offered", row: chosen, value: uint8(1), seen: offers("off", "on"), err: command.ErrNotOffered},
		{name: "offered as an unknown symbol", row: chosen, value: uint8(1), seen: unknown, err: command.ErrNotOffered},
		{name: "no such mode", row: chosen, value: uint8(9), seen: offers("off", "on"), err: command.ErrNotOffered},
		{name: "no choices on the cut", row: chosen, value: uint8(0), err: command.ErrUnobserved},
	})
}

// Mutations caught: a toggle that keeps the observed state, a toggle of a state
// the cut does not hold.
func TestFixedAndOtherSymbols(t *testing.T) {
	on := composition.CommandRow{ClusterID: 0x0006, InverseEncoder: command.InverseFixedSymbol, Argument: runningElement, Symbol: "on"}
	toggle := composition.CommandRow{ClusterID: 0x0006, InverseEncoder: command.InverseOtherSymbol, Argument: runningElement,
		Symbols: map[uint64][]string{0: {"off"}, 1: {"on"}}}
	state := func(token string, known bool) seen {
		value := symbolValue(runningElement, token)
		value.Symbol.Known = known
		return seen{facts: map[string]semreg.Value{runningElement: value}}
	}
	runRules(t, []ruleCase{
		{name: "fixed", row: on, want: runningElement + "=on"},
		{name: "off to on", row: toggle, seen: state("off", true), want: runningElement + "=on"},
		{name: "on to off", row: toggle, seen: state("on", true), want: runningElement + "=off"},
		{name: "unknown state", row: toggle, seen: state("on", false), err: command.ErrUnobserved},
		{name: "no state", row: toggle, err: command.ErrUnobserved},
	})
}

// Each field of BoostInfo is sent as its argument, or refused. Mutations
// caught: a field dropped without a word, arguments out of order.
func TestABoostCarriesItsParameters(t *testing.T) {
	row := composition.CommandRow{ClusterID: waterheatermanagement.ClusterID, InverseEncoder: command.InverseBoost, Argument: boostElement, Symbol: "active"}
	shown := thermostatOf("", 5000, 3000, 6500)
	info := func(edit func(*waterheatermanagement.WaterHeaterBoostInfoStruct)) waterheatermanagement.BoostRequest {
		request := waterheatermanagement.BoostRequest{BoostInfo: waterheatermanagement.WaterHeaterBoostInfoStruct{Duration: 1800}}
		edit(&request.BoostInfo)
		return request
	}
	type boostInfo = waterheatermanagement.WaterHeaterBoostInfoStruct
	const start = "thermal.dhw.boost_duration=18e2 unit.second; "
	runRules(t, []ruleCase{
		{name: "duration", row: row, value: info(func(*boostInfo) {}), seen: shown, want: start + boostElement + "=active"},
		{name: "every parameter", row: row, value: info(func(b *boostInfo) {
			b.OneShot, b.EmergencyBoost, b.TemporarySetpoint = ptr(true), ptr(false), ptr(int16(6000))
		}), seen: shown, want: start + "thermal.dhw.boost_emergency=false; thermal.dhw.boost_one_shot=true; " + boostElement +
			"=active; thermal.dhw.boost_temporary_setpoint=33315e-2 unit.kelvin"},
		{name: "temporary setpoint outside the limits", row: row, value: info(func(b *boostInfo) { b.TemporarySetpoint = ptr(int16(6501)) }), seen: shown, status: im.StatusConstraintError},
		{name: "no duration", row: row, value: info(func(b *boostInfo) { b.Duration = 0 }), seen: shown, err: command.ErrRefused},
		{name: "target percentage", row: row, value: info(func(b *boostInfo) { b.TargetPercentage = ptr(uint8(80)) }), seen: shown, err: command.ErrRefused},
		{name: "target reheat", row: row, value: info(func(b *boostInfo) { b.TargetReheat = ptr(uint8(40)) }), seen: shown, err: command.ErrRefused},
		{name: "another request", row: row, value: uint8(1), seen: shown, err: command.ErrRefused},
	})
}

// Each member of the request is varied alone, with the ends of its range.
// Mutations caught: the two currents exchanged, a null end time sent as the start
// of the epoch, the epoch of the other clock, a negative current sent.
func TestEnablingChargingCarriesItsLimits(t *testing.T) {
	const supply, untilElement = "evse.status.supply", "evse.limit.charging_enabled_until"
	row := composition.CommandRow{ClusterID: energyevse.ClusterID, InverseEncoder: command.InverseEnableCharging, Argument: supply, Symbol: "charging_enabled"}
	request := func(until spec.Nullable[uint32], minimum, maximum int64) energyevse.EnableChargingRequest {
		return energyevse.EnableChargingRequest{ChargingEnabledUntil: until, MinimumChargeCurrent: minimum, MaximumChargeCurrent: maximum}
	}
	text := func(minimum, maximum, until string) string {
		out := "evse.limit.allocated_current=" + maximum + " unit.ampere; "
		if until != "" {
			out += untilElement + "=" + until + " clock.utc; "
		}
		return out + "evse.limit.minimum_charge_current=" + minimum + " unit.ampere; " + supply + "=charging_enabled"
	}
	null := spec.NullOf[uint32]()
	other := row
	other.Symbol = "enabled"
	runRules(t, []ruleCase{
		{name: "no end time", row: row, value: request(null, 6000, 16000), want: text("6e0", "16e0", "")},
		{name: "another minimum", row: row, value: request(null, 7500, 16000), want: text("75e-1", "16e0", "")},
		{name: "another maximum", row: row, value: request(null, 6000, 0), want: text("6e0", "0e0", "")},
		{name: "the start of the epoch", row: row, value: request(spec.ValueOf(uint32(0)), 6000, 16000), want: text("6e0", "16e0", "946684800000000000")},
		{name: "the end of the epoch", row: row, value: request(spec.ValueOf(uint32(4294967295)), 6000, 16000), want: text("6e0", "16e0", "5241652095000000000")},
		{name: "another symbol", row: other, value: request(null, 6000, 16000), want: strings.Replace(text("6e0", "16e0", ""), "charging_enabled", "enabled", 1)},
		{name: "a negative minimum", row: row, value: request(null, -1, 16000), status: im.StatusConstraintError},
		{name: "a negative maximum", row: row, value: request(null, 6000, -1), status: im.StatusConstraintError},
		{name: "another request", row: row, value: uint8(1), err: command.ErrRefused},
	})
}

// Mutations caught: a negative current sent, the current sent as milliamperes.
func TestAUserMaximumIsACurrent(t *testing.T) {
	const element = "evse.limit.user_maximum_charge_current"
	row := composition.CommandRow{ClusterID: energyevse.ClusterID, InverseEncoder: command.InverseChargeCurrent, Argument: element}
	runRules(t, []ruleCase{
		{name: "milliamperes", row: row, value: int64(16125), want: element + "=16125e-3 unit.ampere"},
		{name: "zero", row: row, value: int64(0), want: element + "=0e0 unit.ampere"},
		{name: "negative", row: row, value: int64(-1), status: im.StatusConstraintError},
	})
}

func appliance(state deviceenergymanagement.ESAStateEnum, optOut deviceenergymanagement.OptOutStateEnum, entries ...deviceenergymanagement.PowerAdjustStruct) seen {
	const part = "energy"
	capability := deviceenergymanagement.PowerAdjustCapabilityStruct{PowerAdjustCapability: spec.NullOf[[]deviceenergymanagement.PowerAdjustStruct]()}
	if len(entries) > 0 {
		capability.PowerAdjustCapability = spec.ValueOf(entries)
	}
	return seen{
		values: map[attributeKey]any{
			{part, deviceenergymanagement.ClusterID, deviceenergymanagement.AttrEsaState}:                  state,
			{part, deviceenergymanagement.ClusterID, deviceenergymanagement.AttrOptOutState}:               optOut,
			{part, deviceenergymanagement.ClusterID, deviceenergymanagement.AttrPowerAdjustmentCapability}: capability,
		},
		facts: map[string]semreg.Value{powerElement: quantity("15", 2, "unit.watt")},
	}
}

// Every bound of an adjustment, every opt-out state with each cause and every
// state of the appliance is varied alone. Mutations caught: the power of one
// entry admitted with the duration of another, an exclusive bound, a cause sent
// though its side opted out.
func TestAPowerAdjustmentIsOneTheApplianceAdmits(t *testing.T) {
	row := composition.CommandRow{PartKey: "energy", ClusterID: deviceenergymanagement.ClusterID, InverseEncoder: command.InversePower, Argument: powerElement}
	short := deviceenergymanagement.PowerAdjustStruct{MinPower: 1_000_000, MaxPower: 2_000_000, MinDuration: 60, MaxDuration: 600}
	long := deviceenergymanagement.PowerAdjustStruct{MinPower: 2_500_000, MaxPower: 3_000_000, MinDuration: 900, MaxDuration: 3600}
	const online, none = deviceenergymanagement.ESAStateOnline, deviceenergymanagement.OptOutStateNoOptOut
	const local, grid = deviceenergymanagement.AdjustmentCauseLocalOptimization, deviceenergymanagement.AdjustmentCauseGridOptimization
	ready := appliance(online, none, short, long)
	ask := func(power int64, duration uint32, cause deviceenergymanagement.AdjustmentCauseEnum) deviceenergymanagement.PowerAdjustRequestRequest {
		return deviceenergymanagement.PowerAdjustRequestRequest{Power: power, Duration: duration, Cause: cause}
	}
	text := func(cause, duration, power string) string {
		return "energy.esa.request_cause=" + cause + "; energy.esa.requested_duration=" + duration + " unit.second; " + powerElement + "=" + power + " unit.watt"
	}
	cases := []ruleCase{
		{name: "lower bounds", row: row, value: ask(1_000_000, 60, local), seen: ready, want: text("local_optimization", "6e1", "1e3")},
		{name: "upper bounds", row: row, value: ask(2_000_000, 600, grid), seen: ready, want: text("grid_optimization", "6e2", "2e3")},
		{name: "second entry", row: row, value: ask(2_500_001, 900, local), seen: ready, want: text("local_optimization", "9e2", "2500001e-3")},
		{name: "power too low", row: row, value: ask(999_999, 60, local), seen: ready, status: im.StatusConstraintError},
		{name: "power too high", row: row, value: ask(2_000_001, 60, local), seen: ready, status: im.StatusConstraintError},
		{name: "duration too short", row: row, value: ask(1_000_000, 59, local), seen: ready, status: im.StatusConstraintError},
		{name: "duration too long", row: row, value: ask(1_000_000, 601, local), seen: ready, status: im.StatusConstraintError},
		{name: "power of one entry with the duration of the other", row: row, value: ask(1_000_000, 900, local), seen: ready, status: im.StatusConstraintError},
		{name: "no adjustment", row: row, value: ask(1_000_000, 60, local), seen: appliance(online, none), status: im.StatusConstraintError},
		{name: "another request", row: row, value: uint8(1), seen: ready, err: command.ErrRefused},
	}
	refused := map[deviceenergymanagement.OptOutStateEnum]map[deviceenergymanagement.AdjustmentCauseEnum]bool{
		deviceenergymanagement.OptOutStateNoOptOut:    {},
		deviceenergymanagement.OptOutStateLocalOptOut: {local: true},
		deviceenergymanagement.OptOutStateGridOptOut:  {grid: true},
		deviceenergymanagement.OptOutStateOptOut:      {local: true, grid: true},
	}
	for optOut, causes := range refused {
		for cause, name := range map[deviceenergymanagement.AdjustmentCauseEnum]string{local: "local_optimization", grid: "grid_optimization"} {
			tc := ruleCase{name: fmt.Sprintf("opt-out %d cause %d", optOut, cause), row: row, value: ask(1_000_000, 60, cause), seen: appliance(online, optOut, short)}
			if causes[cause] {
				tc.status = im.StatusConstraintError
			} else {
				tc.want = text(name, "6e1", "1e3")
			}
			cases = append(cases, tc)
		}
	}
	for state := deviceenergymanagement.ESAStateOffline; state <= deviceenergymanagement.ESAStatePaused; state++ {
		tc := ruleCase{name: fmt.Sprintf("state %d", state), row: row, value: ask(1_000_000, 60, local), seen: appliance(state, none, short)}
		if state == online || state == deviceenergymanagement.ESAStatePowerAdjustActive {
			tc.want = text("local_optimization", "6e1", "1e3")
		} else {
			tc.status = im.StatusFailure
		}
		cases = append(cases, tc)
	}
	runRules(t, cases)
}

// Mutations caught: a cancel of no adjustment, a cancel with a duration or with
// a power other than the observed one.
func TestACancelEndsTheObservedAdjustment(t *testing.T) {
	row := composition.CommandRow{PartKey: "energy", ClusterID: deviceenergymanagement.ClusterID, InverseEncoder: command.InversePowerEnd, Argument: powerElement}
	const none = deviceenergymanagement.OptOutStateNoOptOut
	active := appliance(deviceenergymanagement.ESAStatePowerAdjustActive, none)
	unobserved := appliance(deviceenergymanagement.ESAStatePowerAdjustActive, none)
	delete(unobserved.facts, powerElement)
	runRules(t, []ruleCase{
		{name: "active", row: row, seen: active, want: "energy.esa.requested_duration=0e0 unit.second; " + powerElement + "=15e2 unit.watt"},
		{name: "online", row: row, seen: appliance(deviceenergymanagement.ESAStateOnline, none), status: im.StatusInvalidInState},
		{name: "no observed power", row: row, seen: unobserved, err: command.ErrUnobserved},
	})
}

// The fallback operation takes the place of the row's operation where the
// resource does not publish the row's fact, and only there. Each member of the
// fallback is compared. Mutations caught: the operation, the capability or the
// argument of the row kept.
func TestTheFallbackIsUsedWhereTheFactIsNotPublished(t *testing.T) {
	r := setpointRow(command.InverseSetpoint, "")
	r.Operation, r.Capability = "thermal.operation.set_occupied_heating", "thermal.capability.set_occupied_heating"
	r.Fallback = &composition.OperationRef{Operation: operationID, Capability: capabilityID, Argument: "thermal.setpoint.temperature_setpoint"}
	both := cut()
	own, capability := both.SettingRoutes[0], both.Snapshots[0].Capabilities[0]
	own.Operation.ID, own.Route.CapabilityInstance = semreg.DefinitionID(r.Operation), "capability.own"
	capability.Definition.ID, capability.InstanceID = semreg.DefinitionID(r.Capability), "capability.own"
	both.SettingRoutes = append(both.SettingRoutes, own)
	both.Snapshots[0].Capabilities = append(both.Snapshots[0].Capabilities, capability)
	published, unpublished := thermostatOf("", 2100, 500, 3500), thermostatOf("", 2100, 500, 3500)
	delete(unpublished.facts, setpointElement)
	unusable := thermostatOf("", 2100, 500, 3500)
	unusable.facts[setpointElement] = semreg.Value{}
	for name, tc := range map[string]struct {
		seen                                seen
		operation, capabilityOf, argumentID string
	}{
		"published":   {published, r.Operation, "capability.own", setpointElement},
		"unusable":    {unusable, r.Operation, "capability.own", setpointElement},
		"unpublished": {unpublished, operationID, "capability.a", "thermal.setpoint.temperature_setpoint"},
	} {
		t.Run(name, func(t *testing.T) {
			o := &ops{result: confirmed()}
			if err := command.NewObserving(node, &input{cut: both}, o, tc.seen.on).Write(context.Background(), r, int16(2150)); err != nil {
				t.Fatal(err)
			}
			got := o.calls[0].request
			if len(o.calls) != 1 || string(got.Operation.ID) != tc.operation || string(got.CapabilityInstanceID) != tc.capabilityOf || string(got.Arguments[0].ID) != tc.argumentID {
				t.Fatalf("request %+v", got)
			}
		})
	}
}

// A row that depends on what the endpoint shows reads it on the captured cut,
// and sends nothing where it cannot be read.
func TestTheEndpointIsReadOnTheCapturedCut(t *testing.T) {
	captured := cut()
	captured.Ref.CutID = "cut.synthetic"
	r := setpointRow(command.InverseSetpoint, "")
	r.Operation, r.Capability = operationID, capabilityID
	o := &ops{result: confirmed()}
	var read graph.CutRef
	observe := func(_ context.Context, ref graph.CutRef) (command.Observed, error) {
		read = ref
		return thermostatOf("", 2100, 500, 3500), nil
	}
	if err := command.NewObserving(node, &input{cut: captured}, o, observe).Write(context.Background(), r, int16(2150)); err != nil || read.CutID != captured.Ref.CutID {
		t.Fatalf("%v, read %+v", err, read)
	}
	unread := &ops{result: confirmed()}
	if err := command.New(node, &input{cut: captured}, unread).Write(context.Background(), r, int16(2150)); !errors.Is(err, command.ErrNoPorts) || len(unread.calls) != 0 {
		t.Fatalf("without a reader: %v, %d calls", err, len(unread.calls))
	}
	failure := errors.New("the lens cannot be read")
	for name, tc := range map[string]struct {
		observe command.Observe
		want    error
	}{
		"no reader": {nil, command.ErrNoPorts},
		"failure":   {func(context.Context, graph.CutRef) (command.Observed, error) { return nil, failure }, failure},
	} {
		t.Run(name, func(t *testing.T) {
			o := &ops{result: confirmed()}
			if err := command.NewObserving(node, &input{cut: captured}, o, tc.observe).Write(context.Background(), r, int16(2150)); !errors.Is(err, tc.want) || len(o.calls) != 0 {
				t.Fatalf("%v, %d calls", err, len(o.calls))
			}
		})
	}
}

// Change sends nothing for the value the captured cut shows, and sends every other
// value. Mutations caught: a value taken as shown because another part or
// attribute has it, or because the endpoint shows none.
func TestAChangeToTheShownValueSendsNothing(t *testing.T) {
	r := setpointRow(command.InverseSetpoint, "")
	r.Operation, r.Capability = operationID, capabilityID
	const setpoint, maximum = uint32(thermostat.AttrOccupiedHeatingSetpoint), uint32(thermostat.AttrMaxHeatSetpointLimit)
	for name, tc := range map[string]struct {
		attribute uint32
		value     any
		observe   command.Observe
		calls     int
		err       error
	}{
		"shown":                {setpoint, int16(2100), thermostatOf("", 2100, 500, 3500).on, 0, nil},
		"another value":        {setpoint, int16(2150), thermostatOf("", 2100, 500, 3500).on, 1, nil},
		"another attribute":    {maximum, int16(2100), thermostatOf("", 2100, 500, 3500, 700, 3000).on, 1, nil},
		"an attribute not had": {maximum, int16(2100), thermostatOf("", 2100, 500, 3500).on, 1, nil},
		"no reader":            {setpoint, int16(2100), nil, 0, command.ErrNoPorts},
	} {
		t.Run(name, func(t *testing.T) {
			o := &ops{result: confirmed()}
			err := command.NewObserving(node, &input{cut: cut()}, o, tc.observe).Change(context.Background(), r, tc.attribute, tc.value)
			if !errors.Is(err, tc.err) || len(o.calls) != tc.calls {
				t.Fatalf("%v, %d calls, want %v, %d calls", err, len(o.calls), tc.err, tc.calls)
			}
		})
	}
}

// zoneRow is the command row of the zone profile for an element.
func zoneRow(t *testing.T, element uint32) composition.CommandRow {
	t.Helper()
	for _, row := range zone.Commands() {
		if row.ElementID == element {
			return row
		}
	}
	t.Fatalf("the zone has no command row 0x%04X", element)
	return composition.CommandRow{}
}

// zoneCut is cut with a capability and a route for every operation of the zone.
func zoneCut() driver.SemanticCut {
	c := cut()
	capability, route := c.Snapshots[0].Capabilities[0], c.SettingRoutes[0]
	c.Snapshots[0].Capabilities, c.SettingRoutes = nil, nil
	seen := map[string]bool{}
	add := func(operation, name string) {
		if seen[operation] {
			return
		}
		seen[operation] = true
		capability.InstanceID, capability.Definition.ID = semreg.CapabilityInstanceID(name), semreg.DefinitionID(name)
		route.Route.CapabilityInstance, route.Operation.ID = capability.InstanceID, semreg.DefinitionID(operation)
		c.Snapshots[0].Capabilities = append(c.Snapshots[0].Capabilities, capability)
		c.SettingRoutes = append(c.SettingRoutes, route)
	}
	for _, row := range zone.Commands() {
		for side := &row; side != nil; side = side.Other {
			add(side.Operation, side.Capability)
			if side.Fallback != nil {
				add(side.Fallback.Operation, side.Fallback.Capability)
			}
		}
	}
	return c
}

const (
	coolingElement     = "thermal.setpoint.occupied_cooling"
	zoneModeElement    = "thermal.mode.zone"
	coolingModeElement = "thermal.mode.zone_cooling"
)

// zoneShown is a combined zone: heating 21 between 7 and 30, cooling 25 between
// 17 and 32, with a dead band of 2 K.
type zoneShown struct {
	features, mode, band, heating, cooling int
	heatingMode, coolingMode               string
}

func combinedZone() zoneShown {
	return zoneShown{features: 35, mode: 1, band: 20, heating: 2100, cooling: 2500, heatingMode: "auto", coolingMode: "auto"}
}

func (z zoneShown) seen() seen {
	out := seen{values: map[attributeKey]any{}, facts: map[string]semreg.Value{
		setpointElement: quantity("29415", -2, "unit.kelvin"), coolingElement: quantity("29815", -2, "unit.kelvin"),
	}}
	for attribute, value := range map[uint32]int{
		0xFFFC: z.features, thermostat.AttrSystemMode: z.mode, thermostat.AttrMinSetpointDeadBand: z.band,
		thermostat.AttrOccupiedHeatingSetpoint: z.heating, thermostat.AttrOccupiedCoolingSetpoint: z.cooling,
		thermostat.AttrMinHeatSetpointLimit: 700, thermostat.AttrMaxHeatSetpointLimit: 3000,
		thermostat.AttrMinCoolSetpointLimit: 1700, thermostat.AttrMaxCoolSetpointLimit: 3200,
		thermostat.AttrAbsMinHeatSetpointLimit: 500, thermostat.AttrAbsMaxHeatSetpointLimit: 3500,
		thermostat.AttrAbsMinCoolSetpointLimit: 1500, thermostat.AttrAbsMaxCoolSetpointLimit: 3600,
	} {
		out.values[attributeKey{"", thermostat.ClusterID, attribute}] = int64(value)
	}
	for element, token := range map[string]string{zoneModeElement: z.heatingMode, coolingModeElement: z.coolingMode} {
		if token != "" {
			value := symbolValue(element, token)
			value.Symbol.Token = token
			out.facts[element] = value
		}
	}
	return out
}

// sentText is the operations of the calls with their arguments.
func sentText(calls []call) string {
	var out []string
	for _, c := range calls {
		out = append(out, strings.TrimPrefix(string(c.request.Operation.ID), "thermal.operation.")+" "+argumentText(c.request.Arguments))
	}
	return strings.Join(out, " | ")
}

// refusing answers one operation with a status that is not a confirmation.
type refusing struct {
	ops
	operation semreg.DefinitionID
}

func (r *refusing) InvokeCallBound(ctx context.Context, request driver.OperationRequest) (driver.OperationResult, error) {
	result, err := r.ops.InvokeCallBound(ctx, request)
	if request.Operation.ID == r.operation {
		return driver.OperationResult{}, err
	}
	return result, err
}

type zoneCase struct {
	name    string
	element uint32
	value   any
	edit    func(*zoneShown)
	// sent is the operations; a status or err is that of the whole write.
	sent   string
	status im.StatusCode
	err    error
}

func runZone(t *testing.T, cases []zoneCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shown := combinedZone()
			if tc.edit != nil {
				tc.edit(&shown)
			}
			o := &ops{result: confirmed()}
			dispatcher := command.NewObserving(node, &input{cut: zoneCut()}, o, shown.seen().on)
			var err error
			if tc.element == 0 {
				err = dispatcher.Invoke(context.Background(), zoneRow(t, tc.element), tc.value)
			} else {
				err = dispatcher.Write(context.Background(), zoneRow(t, tc.element), tc.value)
			}
			if got := sentText(o.calls); got != tc.sent {
				t.Errorf("sent %q, want %q", got, tc.sent)
			}
			if (tc.err == nil && tc.status == 0) != (err == nil) || (tc.err != nil && !errors.Is(err, tc.err)) || (tc.status != 0 && spec.StatusOf(err) != tc.status) {
				t.Errorf("error %v, want %v or status %v", err, tc.err, tc.status)
			}
		})
	}
}

func heat(kelvin string) string {
	return "set_occupied_heating " + setpointElement + "=" + kelvin + " unit.kelvin"
}

func cool(kelvin string) string {
	return "set_occupied_cooling " + coolingElement + "=" + kelvin + " unit.kelvin"
}

// Mutations caught: a companion without AutoMode, a companion at a gap that
// already holds the dead band, the wrong direction, a companion outside the
// limits of its side, the dead band taken in setpoint steps.
func TestASetpointOfACombinedZoneMovesTheOtherSide(t *testing.T) {
	const heating, cooling = uint32(0x0012), uint32(0x0011)
	runZone(t, []zoneCase{
		{name: "heating inside the band", element: heating, value: int16(2300), sent: heat("29615e-2")},
		{name: "heating moves cooling", element: heating, value: int16(2400), sent: heat("29715e-2") + " | " + cool("29915e-2")},
		{name: "cooling inside the band", element: cooling, value: int16(2300), sent: cool("29615e-2")},
		{name: "cooling moves heating", element: cooling, value: int16(2200), sent: cool("29515e-2") + " | " + heat("29315e-2")},
		{name: "another dead band", element: heating, value: int16(2300), edit: func(z *zoneShown) { z.band = 30 }, sent: heat("29615e-2") + " | " + cool("29915e-2")},
		{name: "no dead band", element: heating, value: int16(2500), edit: func(z *zoneShown) { z.band = 0 }, sent: heat("29815e-2")},
		{name: "without AutoMode", element: heating, value: int16(2400), edit: func(z *zoneShown) { z.features = 1 }, sent: heat("29715e-2")},
		{name: "cooling only", element: cooling, value: int16(1800), edit: func(z *zoneShown) { z.features = 2 }, sent: cool("29115e-2")},
		{name: "companion at its limit", element: heating, value: int16(3000), sent: heat("30315e-2") + " | " + cool("30515e-2")},
		{name: "companion past its limit", element: heating, value: int16(3000), edit: func(z *zoneShown) { z.band = 30 }, status: im.StatusConstraintError},
		{name: "companion below its limits", element: cooling, value: int16(1700), edit: func(z *zoneShown) { z.band = 120 }, status: im.StatusConstraintError},
		{name: "outside its own limits", element: cooling, value: int16(1699), status: im.StatusConstraintError},
		{name: "the other side's limits do not bound it", element: cooling, value: int16(3200), sent: cool("30515e-2")},
	})
}

// Mutations caught: a side moved without its feature, one side of Both left out,
// a step past the limit the other side leaves, a companion from the old value.
func TestAStepOfACombinedZone(t *testing.T) {
	move := func(mode thermostat.SetpointRaiseLowerModeEnum, amount int8) thermostat.SetpointRaiseLowerRequest {
		return thermostat.SetpointRaiseLowerRequest{Mode: mode, Amount: amount}
	}
	const heating, cooling, both = thermostat.SetpointRaiseLowerModeHeat, thermostat.SetpointRaiseLowerModeCool, thermostat.SetpointRaiseLowerModeBoth
	coolingOnly := func(z *zoneShown) { z.features = 2 }
	heatingOnly := func(z *zoneShown) { z.features = 1 }
	runZone(t, []zoneCase{
		{name: "heat", value: move(heating, 5), sent: heat("29465e-2")},
		{name: "cool", value: move(cooling, 5), sent: cool("29865e-2")},
		{name: "both", value: move(both, 5), sent: heat("29465e-2") + " | " + cool("29865e-2")},
		{name: "heat moves cooling", value: move(heating, 30), sent: heat("29715e-2") + " | " + cool("29915e-2")},
		{name: "cool moves heating", value: move(cooling, -30), sent: cool("29515e-2") + " | " + heat("29315e-2")},
		{name: "heat stops below the cooling maximum", value: move(heating, 127), edit: func(z *zoneShown) { z.band = 30 }, sent: heat("30215e-2") + " | " + cool("30515e-2")},
		{name: "cool stops above the heating minimum", value: move(cooling, -127), edit: func(z *zoneShown) { z.band = 120 }, sent: cool("29215e-2") + " | " + heat("28015e-2")},
		{name: "both of a cooling zone", value: move(both, 5), edit: coolingOnly, sent: cool("29865e-2")},
		{name: "both of a heating zone", value: move(both, 5), edit: heatingOnly, sent: heat("29465e-2")},
		{name: "heat of a cooling zone", value: move(heating, 5), edit: coolingOnly, err: command.ErrRefused},
		{name: "cool of a heating zone", value: move(cooling, 5), edit: heatingOnly, err: command.ErrRefused},
		{name: "an unknown mode", value: move(7, 5), err: command.ErrRefused},
	})
}

// Mutations caught: a side requested that is already as written, a side left out,
// a side judged by the other side's mode, a code taken without its feature.
func TestASystemModeRequestsTheSidesItChanges(t *testing.T) {
	heatingOn, heatingOff := "set_zone_mode "+zoneModeElement+"=auto", "set_zone_mode "+zoneModeElement+"=off"
	coolingOn, coolingOff := "set_zone_cooling_mode "+coolingModeElement+"=auto", "set_zone_cooling_mode "+coolingModeElement+"=off"
	modes := func(mode int, heating, cooling string) func(*zoneShown) {
		return func(z *zoneShown) { z.mode, z.heatingMode, z.coolingMode = mode, heating, cooling }
	}
	with := func(features int, edit func(*zoneShown)) func(*zoneShown) {
		return func(z *zoneShown) { edit(z); z.features = features }
	}
	const element = uint32(0x001C)
	runZone(t, []zoneCase{
		{name: "auto to heat", element: element, value: uint8(4), sent: coolingOff},
		{name: "auto to cool", element: element, value: uint8(3), sent: heatingOff},
		{name: "auto to off", element: element, value: uint8(0), sent: heatingOff + " | " + coolingOff},
		{name: "off to auto", element: element, value: uint8(1), edit: modes(0, "off", "off"), sent: heatingOn + " | " + coolingOn},
		{name: "heat to cool", element: element, value: uint8(3), edit: modes(4, "comfort", "off"), sent: heatingOff + " | " + coolingOn},
		{name: "cool to heat", element: element, value: uint8(4), edit: modes(3, "off", "eco"), sent: heatingOn + " | " + coolingOff},
		{name: "the reported value", element: element, value: uint8(1)},
		{name: "a heating mode that is not shown", element: element, value: uint8(4), edit: modes(1, "", "auto"), sent: heatingOn + " | " + coolingOff},
		{name: "a cooling mode that is not shown", element: element, value: uint8(3), edit: modes(1, "auto", ""), sent: heatingOff + " | " + coolingOn},
		{name: "heating zone off", element: element, value: uint8(0), edit: with(1, modes(4, "auto", "")), sent: heatingOff},
		{name: "cooling zone on", element: element, value: uint8(3), edit: with(2, modes(0, "", "off")), sent: coolingOn},
		{name: "cool of a heating zone", element: element, value: uint8(3), edit: with(1, modes(4, "auto", "")), err: command.ErrRefused},
		{name: "heat of a cooling zone", element: element, value: uint8(4), edit: with(2, modes(3, "", "auto")), err: command.ErrRefused},
		{name: "auto without AutoMode", element: element, value: uint8(1), edit: with(1, modes(4, "auto", "")), err: command.ErrRefused},
		{name: "a mode without an operation", element: element, value: uint8(5), err: command.ErrRefused},
	})
}

// Mutations caught: a limit of the other side read, a limit past its neighbour.
func TestACoolingUserLimitStaysBetweenItsNeighbours(t *testing.T) {
	minimum := "set_minimum_cooling_setpoint thermal.limit.minimum_cooling_setpoint="
	maximum := "set_maximum_cooling_setpoint thermal.limit.maximum_cooling_setpoint="
	runZone(t, []zoneCase{
		{name: "minimum at the absolute", element: 0x0017, value: int16(1500), sent: minimum + "28815e-2 unit.kelvin"},
		{name: "minimum below the absolute", element: 0x0017, value: int16(1499), status: im.StatusConstraintError},
		{name: "minimum at the maximum", element: 0x0017, value: int16(3200), sent: minimum + "30515e-2 unit.kelvin"},
		{name: "minimum above the maximum", element: 0x0017, value: int16(3201), status: im.StatusConstraintError},
		{name: "maximum at the absolute", element: 0x0018, value: int16(3600), sent: maximum + "30915e-2 unit.kelvin"},
		{name: "maximum above the absolute", element: 0x0018, value: int16(3601), status: im.StatusConstraintError},
		{name: "maximum at the minimum", element: 0x0018, value: int16(1700), sent: maximum + "29015e-2 unit.kelvin"},
		{name: "maximum below the minimum", element: 0x0018, value: int16(1699), status: im.StatusConstraintError},
	})
}

// Every request has its own cut, and a refused one keeps no other back.
func TestARefusedRequestOfTwo(t *testing.T) {
	for _, operation := range []semreg.DefinitionID{"thermal.operation.set_occupied_heating", "thermal.operation.set_occupied_cooling"} {
		t.Run(string(operation), func(t *testing.T) {
			captures := 0
			o := &refusing{ops: ops{result: confirmed()}, operation: operation}
			source := &input{cut: zoneCut(), after: func() { captures++ }}
			err := command.NewObserving(node, source, o, combinedZone().seen().on).Write(context.Background(), zoneRow(t, 0x0012), int16(2400))
			if !errors.Is(err, command.ErrNotConfirmed) || len(o.calls) != 2 || captures != 2 {
				t.Fatalf("%v, %d calls, %d captures", err, len(o.calls), captures)
			}
		})
	}
}

// The heating setpoint of a companion goes to the general setpoint operation where
// the zone does not publish the occupied heating setpoint.
func TestAHeatingCompanionUsesTheFallback(t *testing.T) {
	shown := combinedZone().seen()
	delete(shown.facts, setpointElement)
	o := &ops{result: confirmed()}
	if err := command.NewObserving(node, &input{cut: zoneCut()}, o, shown.on).Write(context.Background(), zoneRow(t, 0x0011), int16(2200)); err != nil {
		t.Fatal(err)
	}
	want := cool("29515e-2") + " | set_temperature thermal.setpoint.temperature_setpoint=29315e-2 unit.kelvin"
	if got := sentText(o.calls); got != want {
		t.Fatalf("sent %q, want %q", got, want)
	}
}
