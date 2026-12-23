package node

import (
	"context"
	"errors"
	"fmt"
	"slices"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"
	"thingfabric.dev/go-fabric/cluster/spec"
	"thingfabric.dev/go-fabric/cluster/spec/energyevsemode"
	"thingfabric.dev/go-fabric/cluster/spec/thermostat"
	"thingfabric.dev/go-fabric/cluster/spec/waterheatermode"
	"thingfabric.dev/go-fabric/contract"

	"github.com/Project-Helianthus/helianthus-matterreg/command"
	"github.com/Project-Helianthus/helianthus-matterreg/publication"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// CommandPorts are the session's ports the command dispatch acts through.
// Observe reads what the endpoint of a mount shows on a cut; without it a
// command whose argument depends on that dispatches nothing.
type CommandPorts struct {
	Bridge     driver.BridgeID
	Input      driver.SemanticInput
	Operations driver.ScopedOperations
	Observe    func(ctx context.Context, ref graph.CutRef, mount *Mount) (command.Observed, error)
}

// Command errors; neither carries an Interaction Model status.
var (
	ErrUnmapped  = errors.New("node: the attribute has no command row")
	ErrNoVeto    = errors.New("node: the cluster server takes no write veto")
	errNoHandler = errors.New("node: the cluster server takes no command handlers")
	errNotServed = errors.New("node: the resource has no endpoint on the cut")
)

// mountCommands installs on one cluster server the one write veto and a handler
// for each request command that has a row. rows are the rows of that part and
// cluster. Without the ports of the mount the veto and the handlers dispatch
// nothing.
func mountCommands(ref driver.NodeRef, srv contract.ClusterServer, rows []composition.CommandRow, mount *Mount) error {
	var dispatcher *command.Dispatcher
	if ports := mount.ports; ports != nil {
		var observe command.Observe
		if ports.Observe != nil {
			observe = func(ctx context.Context, cut graph.CutRef) (command.Observed, error) {
				return ports.Observe(ctx, cut, mount)
			}
		}
		dispatcher = command.NewObserving(ref, ports.Input, ports.Operations, observe)
	}
	byID := make(map[uint32]composition.CommandRow, len(rows))
	for _, row := range rows {
		byID[row.ElementID] = row
	}
	veto, ok := srv.(spec.BeforeWriteSetter)
	if !ok {
		return fmt.Errorf("%w: %T", ErrNoVeto, srv)
	}
	write := func(row composition.CommandRow, err error) error {
		if err == nil {
			mount.markWritten(row.PartKey, row.ClusterID)
		}
		return err
	}
	begin := func() {}
	if len(rows) > 0 {
		begin = mount.settleWrites(srv, Selector{PartRole: rows[0].PartKey, ClusterID: rows[0].ClusterID})
	}
	veto.SetBeforeWrite(func(ctx context.Context, attrID uint32, value any) error {
		mark, ok := ctx.Value(vetoed{}).(*vetoMark)
		if !ok {
			mark = &vetoMark{}
		}
		mark.asked = true
		if srv.MatterClusterID() == thermostat.ClusterID &&
			(attrID == thermostat.AttrControlSequenceOfOperation || attrID == thermostat.AttrMinSetpointDeadBand) {
			// The server takes a write of any valid value and keeps its own. No
			// operation sets the dead band.
			return nil
		}
		row, ok := byID[attrID]
		if !ok {
			return ErrUnmapped
		}
		begin()
		dispatch := dispatcher.Write
		if server, ok := srv.(*thermostatServer); ok && server.holds(attrID) {
			// The SDK's server compares a write with a value it does not serve.
			dispatch = func(ctx context.Context, row composition.CommandRow, value any) error {
				return dispatcher.Change(ctx, row, attrID, value)
			}
		}
		err := write(row, dispatch(ctx, row, value))
		mark.confirmed = err == nil
		return err
	})
	if server, ok := srv.(interface{ repeats() *repeats }); ok && mount.observes() {
		server.repeats().dispatch = func(ctx context.Context, attrID uint32, value any) error {
			row, ok := byID[attrID]
			if !ok {
				return nil
			}
			return write(row, dispatcher.Change(ctx, row, attrID, value))
		}
	}
	chargerMode := srv.MatterClusterID() == energyevsemode.ClusterID
	if len(rows) == 0 && !chargerMode {
		return nil
	}
	registrar, ok := srv.(spec.CommandRegistrar)
	if !ok {
		return fmt.Errorf("%w: %T", errNoHandler, srv)
	}
	if chargerMode {
		return registrar.Handle(energyevsemode.CmdChangeToMode, keepMode(srv))
	}
	for _, row := range rows {
		handler := func(ctx context.Context, fields any) (any, error) { return nil, dispatcher.Invoke(ctx, row, fields) }
		if row.ClusterID == waterheatermode.ClusterID && row.ElementID == waterheatermode.CmdChangeToMode {
			handler = changeToMode(func(ctx context.Context, fields any) error {
				return dispatcher.Change(ctx, row, waterheatermode.AttrCurrentMode, fields)
			})
		}
		if err := registrar.Handle(row.ElementID, handler); err != nil && !errors.Is(err, spec.ErrNotAccepted) {
			return err
		}
	}
	return nil
}

// vetoed is the context key of the vetoMark of one write.
type vetoed struct{}

// vetoMark is what the write veto did in one write: it ran, and its operation was
// confirmed.
type vetoMark struct{ asked, confirmed bool }

// repeats dispatches the writes the SDK's servers answer without their veto: those
// of the value a server holds. After a confirmed operation the server holds the
// value from before it until the next refresh, or the value written instead of the
// value read back, so the cut decides whether the value is the present one.
// dispatch is nil without the ports of the mount.
type repeats struct {
	dispatch func(ctx context.Context, attrID uint32, value any) error
}

// write runs a server's write and dispatches the value if the veto did not run.
// A confirmed operation is a success whatever the server answers after it: the
// server checks the value again, against limits that can be older than the cut
// the operation was checked against. A value it does not store comes with the next
// refresh.
func (r *repeats) write(ctx context.Context, attrID uint32, value any, store func(context.Context) error) error {
	var mark vetoMark
	err := store(context.WithValue(ctx, vetoed{}, &mark))
	if mark.confirmed {
		return nil
	}
	if err != nil || mark.asked || r.dispatch == nil {
		return err
	}
	return r.dispatch(ctx, attrID, value)
}

// changeToMode answers ChangeToMode with its response. A request for the mode the
// cut holds is a success without an operation.
func changeToMode(change func(ctx context.Context, fields any) error) spec.CommandHandler {
	return func(ctx context.Context, fields any) (any, error) {
		err := change(ctx, fields)
		switch {
		case err == nil:
			return waterheatermode.ChangeToModeResponse{Status: waterheatermode.ModeChangeStatusSuccess}, nil
		case errors.Is(err, command.ErrNotOffered):
			return waterheatermode.ChangeToModeResponse{Status: waterheatermode.ModeChangeStatusUnsupportedMode, StatusText: "the mode is not offered"}, nil
		}
		return waterheatermode.ChangeToModeResponse{Status: waterheatermode.ModeChangeStatusGenericFailure, StatusText: "the mode was not changed"}, nil
	}
}

// keepMode answers ChangeToMode of a charger, whose mode no operation changes. A
// request for the present mode is a success, one for another mode the charger has
// is not possible now, and any other is not supported.
func keepMode(srv contract.ClusterServer) spec.CommandHandler {
	return func(_ context.Context, fields any) (any, error) {
		request, ok := spec.RequestOf[energyevsemode.ChangeToModeRequest](fields)
		if !ok {
			return nil, fmt.Errorf("node: ChangeToMode of %T", fields)
		}
		present, _ := srv.MatterRead(energyevsemode.AttrCurrentMode)
		if mode, ok := number(present); ok && mode == int64(request.NewMode) {
			return energyevsemode.ChangeToModeResponse{Status: energyevsemode.ModeChangeStatusSuccess}, nil
		}
		supported, _ := srv.MatterRead(energyevsemode.AttrSupportedModes)
		modes, _ := supported.(spec.List[energyevsemode.ModeOptionStruct])
		if slices.ContainsFunc(modes, func(option energyevsemode.ModeOptionStruct) bool { return option.Mode == request.NewMode }) {
			return energyevsemode.ChangeToModeResponse{Status: energyevsemode.ModeChangeStatusInvalidInMode, StatusText: "no charging target can be followed"}, nil
		}
		return energyevsemode.ChangeToModeResponse{Status: energyevsemode.ModeChangeStatusUnsupportedMode, StatusText: "the mode is not offered"}, nil
	}
}

// observed is what an endpoint shows on one cut.
type observed struct {
	facts facts
	rows  map[string]*partRows
	plan  plan
}

// Value implements command.Observed.
func (o observed) Value(part string, cluster, attribute uint32) (any, bool) {
	rows, ok := o.rows[part]
	if !ok {
		return nil, false
	}
	if attribute == attrFeatureMap {
		return rows.Features[cluster], rows.HasFeatures[cluster]
	}
	if value, ok := o.plan.values[Selector{PartRole: part, ClusterID: cluster, AttributeID: attribute}]; ok {
		return value, value != nil
	}
	value, ok := rows.Declared[cluster][attribute]
	return value, ok
}

// Published implements command.Observed.
func (o observed) Published(element string) bool { return o.facts.published(element) }

// Fact implements command.Observed.
func (o observed) Fact(element string) (semreg.Value, bool) { return o.facts.value(element) }

// observe plans the endpoint of a mount from a cut as Apply does and returns
// what it would show. It takes no lock of the bridge: a command can run while the
// bridge is being refreshed.
func (b *Bridge) observe(ctx context.Context, ref graph.CutRef, mount *Mount) (command.Observed, error) {
	// The device of the mount is read from itself where the roots of the
	// configured lens do not lead to it.
	resources, err := b.readResources(ctx, b.cfg.Input, ref, []semreg.ResourceID{semreg.ResourceID(mount.Ref)})
	if err != nil {
		return nil, err
	}
	var live []publication.Live
	for _, r := range resources {
		for _, element := range r.Elements {
			live = append(live, publication.Live{ResourceID: r.ID, Element: element})
		}
	}
	admitted := admittedOf(b.rule.Decide(live))
	for _, r := range resources {
		set, ok := admitted[r.ID]
		if r.ID != mount.Ref || !ok {
			continue
		}
		p, refusal := b.planFrom(r, set, mount.lastServed(), &Report{})
		if refusal != nil {
			return nil, fmt.Errorf("%w: %s", errNotServed, refusal.Reason)
		}
		out := observed{facts: r.facts, plan: p, rows: map[string]*partRows{}}
		var walk func(*partRows)
		walk = func(rows *partRows) {
			out.rows[rows.Role] = rows
			for _, child := range rows.Children {
				walk(child)
			}
		}
		walk(p.rows)
		return out, nil
	}
	return nil, errNotServed
}

// rowsOf returns the rows of one part and cluster.
func rowsOf(commands map[Selector][]composition.CommandRow, role string, cluster uint32) []composition.CommandRow {
	var out []composition.CommandRow
	for selector, rows := range commands {
		if selector.PartRole == role && selector.ClusterID == cluster {
			out = append(out, rows...)
		}
	}
	return out
}
