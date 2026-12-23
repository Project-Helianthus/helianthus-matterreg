package node

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"sync"
	"sync/atomic"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	"thingfabric.dev/go-fabric/cluster"
	"thingfabric.dev/go-fabric/cluster/spec"
	"thingfabric.dev/go-fabric/cluster/spec/energyevse"
	"thingfabric.dev/go-fabric/cluster/spec/groups"
	"thingfabric.dev/go-fabric/cluster/spec/identify"
	"thingfabric.dev/go-fabric/cluster/spec/pumpconfigurationandcontrol"
	"thingfabric.dev/go-fabric/cluster/spec/thermostat"
	"thingfabric.dev/go-fabric/cluster/thermo"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/endpoint"
	"thingfabric.dev/go-fabric/im"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// partKeySeparator cannot occur in a resource id: a resource id never holds a
// line break.
const partKeySeparator = "\npart\n"

// RootKey is the endpoint stable key of a resource: its admitted resource id.
func RootKey(resourceID string) device.SourceKey { return device.StringKey(resourceID) }

// PartKey is the stable key of a protocol part: the exact resource id and the
// typed profile role of the part.
func PartKey(resourceID, role string) device.SourceKey {
	return device.StringKey(resourceID + partKeySeparator + role)
}

// Mount is what composeEndpoint hands the aggregator for one resource: the
// stable resource id, the servers and the profile command rows of the mount
// point. A command layer installs its handlers on the servers before the
// endpoint is added.
type Mount struct {
	Ref      string
	Commands map[Selector][]composition.CommandRow
	Servers  map[string]map[uint32]spec.AttributeSetter
	root     *device.Device
	// below are the parts of the root that its device type does not name.
	below []*device.Device
	ports *CommandPorts

	mu      sync.Mutex
	written map[Selector]bool
	served  map[Selector]any

	// setting is held while values are set on the servers, so that a refresh and
	// the end of a write do not mix. refreshes counts the refreshes applied.
	setting   sync.Mutex
	refreshes uint64
}

// observes reports whether the mount can carry out an operation and read what its
// endpoint shows on a cut.
func (m *Mount) observes() bool {
	return m.ports != nil && m.ports.Input != nil && m.ports.Operations != nil && m.ports.Observe != nil
}

// markWritten records that a controller's write of a cluster was carried out:
// the server then holds the value written, and its related attributes can have
// moved with it, until the next refresh sets what was read back.
func (m *Mount) markWritten(part string, cluster uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.written == nil {
		m.written = map[Selector]bool{}
	}
	m.written[Selector{PartRole: part, ClusterID: cluster}] = true
}

// takeWritten returns the clusters written since the last call.
func (m *Mount) takeWritten() map[Selector]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	written := m.written
	m.written = nil
	return written
}

// setServed records the values the endpoint serves, which a command is checked
// against where the cut has no usable value of its own.
func (m *Mount) setServed(values map[Selector]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.served = maps.Clone(values)
}

func (m *Mount) lastServed() map[Selector]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.served
}

func (m *Mount) refreshCount() uint64 {
	m.setting.Lock()
	defer m.setting.Unlock()
	return m.refreshes
}

// settle ends a write of a cluster that began at the given count of refreshes. A
// refresh applied since then can have set the value read back before the server
// stored the value written, so the values of the last refresh are set again.
// Without such a refresh the value read back is still to come.
func (m *Mount) settle(cluster Selector, since uint64) {
	m.setting.Lock()
	defer m.setting.Unlock()
	if m.refreshes == since {
		return
	}
	values := map[uint32]any{}
	for selector, value := range m.lastServed() {
		if selector.PartRole == cluster.PartRole && selector.ClusterID == cluster.ClusterID {
			values[selector.AttributeID] = value
		}
	}
	setter, ok := m.Servers[cluster.PartRole][cluster.ClusterID]
	if !ok || setter.SetAttributes(values) != nil {
		m.markWritten(cluster.PartRole, cluster.ClusterID)
	}
}

// settleWrites settles every write of a server after the server stored it. The
// returned function is called at the start of the write veto.
func (m *Mount) settleWrites(srv contract.ClusterServer, cluster Selector) (begin func()) {
	if thermostat, ok := srv.(*thermostatServer); ok {
		thermostat.settling = func() func() {
			since := m.refreshCount()
			return func() { m.settle(cluster, since) }
		}
		return func() {}
	}
	notifier, ok := srv.(contract.AttributeChangeNotifier)
	if !ok {
		return func() {}
	}
	// The SDK's generic server runs the veto and the store of one write before the
	// veto of the next, and tells its listeners after both. A write that begins
	// therefore settles the one before it, whose listener may not have run yet.
	var since atomic.Uint64
	notifier.OnAttributeChange(func(change contract.Change) {
		if change.Origin == contract.OriginControllerWrite {
			m.settle(cluster, since.Load())
		}
	})
	return func() {
		m.settle(cluster, since.Load())
		since.Store(m.refreshCount())
	}
}

// Spec implements the SDK's node.Endpoint.
func (m *Mount) Spec() endpoint.Spec {
	spec := m.root.Spec()
	for _, part := range m.below {
		spec.Parts = append(spec.Parts, part.Spec())
	}
	return spec
}

// composeEndpoint builds the endpoint for one resource from the classified
// rows of its profile: the root and, recursively, the typed parts.
// ports are the session's command ports; without them the mounted servers
// dispatch nothing.
func composeEndpoint(resourceID string, rows *partRows, initial map[Selector]Value, commands map[Selector][]composition.CommandRow, ports ...*CommandPorts) (*Mount, error) {
	mount := &Mount{Ref: resourceID, Commands: commands, Servers: map[string]map[uint32]spec.AttributeSetter{}}
	if len(ports) > 0 {
		mount.ports = ports[0]
	}
	root, err := composePart(resourceID, rows, initial, mount)
	if err != nil {
		return nil, err
	}
	mount.root = root
	return mount, nil
}

func composePart(resourceID string, rows *partRows, initial map[Selector]Value, mount *Mount) (*device.Device, error) {
	deviceType, ok := device.Lookup(rows.DeviceTypeID)
	if !ok {
		return nil, fmt.Errorf("device type 0x%04X is not in the SDK", rows.DeviceTypeID)
	}
	key := RootKey(resourceID)
	if rows.Role != "" {
		key = PartKey(resourceID, rows.Role)
	}
	declarations, err := declarations(rows, initial)
	if err != nil {
		return nil, err
	}
	built, err := device.New(deviceType, device.Options{
		StableKey: key, Name: resourceID, DeviceAddress: resourceID,
	}, declarations...)
	if err != nil {
		return nil, fmt.Errorf("device type 0x%04X: %w", rows.DeviceTypeID, err)
	}
	servers := map[uint32]spec.AttributeSetter{}
	ref := driver.NodeRef{ID: semreg.ResourceID(resourceID)}
	if mount.ports != nil {
		ref.Bridge = mount.ports.Bridge
	}
	for _, id := range rows.Servers {
		srv := built.Server(id)
		if srv == nil {
			continue
		}
		if err := mountCommands(ref, srv, rowsOf(mount.Commands, rows.Role, id), mount); err != nil {
			return nil, fmt.Errorf("cluster 0x%04X: %w", id, err)
		}
		if setter, ok := srv.(spec.AttributeSetter); ok {
			servers[id] = setter
		}
	}
	mount.Servers[rows.Role] = servers
	for _, child := range rows.Children {
		part, err := composePart(resourceID, child, initial, mount)
		if err != nil {
			return nil, err
		}
		// The root of a resource is also a bridged node, which can have parts of any
		// device type. A device does not know that of itself and refuses a sensor
		// below a sensor.
		if rows.Role == "" && child.DeviceTypeID == rows.DeviceTypeID {
			mount.below = append(mount.below, part)
			continue
		}
		if err := built.AddPart(part); err != nil {
			return nil, err
		}
	}
	return built, nil
}

type clusterDeclaration struct{ decl spec.ClusterDeclaration }

func (c clusterDeclaration) ClusterID() uint32 { return c.decl.Cluster }

func (c clusterDeclaration) ClusterDeclaration() spec.ClusterDeclaration { return c.decl }

func declarations(rows *partRows, initial map[Selector]Value) ([]device.Declaration, error) {
	byCluster := map[uint32]map[uint32]any{}
	for cluster, attributes := range rows.Declared {
		byCluster[cluster] = map[uint32]any{}
		for id, value := range attributes {
			byCluster[cluster][id] = value
		}
	}
	for _, row := range rows.Dynamic {
		value, ok := initial[row.Selector]
		if !ok {
			if row.Row.Nullable {
				value = Value{Null: true}
			} else {
				continue
			}
		}
		stored, err := stored(row.Row.MatterType, row.Row.Nullable, value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", row.Row.ReportName(), err)
		}
		if byCluster[row.ClusterID] == nil {
			byCluster[row.ClusterID] = map[uint32]any{}
		}
		byCluster[row.ClusterID][row.AttributeID] = stored
	}
	var out []device.Declaration
	for _, id := range rows.Servers {
		switch id {
		case identify.ClusterID:
			// The endpoint assembler mounts Identify itself and takes no value for it.
			continue
		case groups.ClusterID:
			// So it does with Groups, for an endpoint that opts in.
			out = append(out, clusterDeclaration{spec.ClusterDeclaration{Cluster: id}})
			continue
		case thermostat.ClusterID:
			srv, err := newThermostat(rows.Features[id], byCluster[id])
			if err != nil {
				return nil, err
			}
			out = append(out, device.HostServer(srv))
			continue
		case pumpconfigurationandcontrol.ClusterID, energyevse.ClusterID:
			srv, err := newRepeating(spec.Lookup(id), rows.Features[id], byCluster[id])
			if err != nil {
				return nil, err
			}
			out = append(out, device.HostServer(srv))
			continue
		}
		decl := spec.ClusterDeclaration{Cluster: id, Initial: byCluster[id]}
		if rows.HasFeatures[id] {
			decl.Features, decl.HasFeatures = rows.Features[id], true
		}
		out = append(out, clusterDeclaration{decl})
	}
	return out, nil
}

func stored(matterType string, nullable bool, value Value) (any, error) {
	if value.Null {
		if !nullable {
			return nil, fmt.Errorf("attribute is not nullable")
		}
		return nil, nil
	}
	return convert(matterType, value.Value)
}

// limitOf names the absolute limit that takes the place of a user limit of a
// setpoint.
var limitOf = map[uint32]uint32{
	thermostat.AttrMinHeatSetpointLimit: thermostat.AttrAbsMinHeatSetpointLimit,
	thermostat.AttrMaxHeatSetpointLimit: thermostat.AttrAbsMaxHeatSetpointLimit,
	thermostat.AttrMinCoolSetpointLimit: thermostat.AttrAbsMinCoolSetpointLimit,
	thermostat.AttrMaxCoolSetpointLimit: thermostat.AttrAbsMaxCoolSetpointLimit,
}

// pairedAttributes are the setpoints, their limits and the dead band, which the
// SDK's server holds to each other across the two sides of AutoMode.
var pairedAttributes = []uint32{
	thermostat.AttrAbsMinHeatSetpointLimit, thermostat.AttrAbsMaxHeatSetpointLimit,
	thermostat.AttrAbsMinCoolSetpointLimit, thermostat.AttrAbsMaxCoolSetpointLimit,
	thermostat.AttrOccupiedCoolingSetpoint, thermostat.AttrOccupiedHeatingSetpoint,
	thermostat.AttrMinHeatSetpointLimit, thermostat.AttrMaxHeatSetpointLimit,
	thermostat.AttrMinCoolSetpointLimit, thermostat.AttrMaxCoolSetpointLimit,
	thermostat.AttrMinSetpointDeadBand,
}

// pairedWrites are the pairedAttributes a controller writes.
var pairedWrites = []uint32{
	thermostat.AttrOccupiedCoolingSetpoint, thermostat.AttrOccupiedHeatingSetpoint,
	thermostat.AttrMinHeatSetpointLimit, thermostat.AttrMaxHeatSetpointLimit,
	thermostat.AttrMinCoolSetpointLimit, thermostat.AttrMaxCoolSetpointLimit,
}

// thermostatServer is the SDK's thermostat without the optional attributes no
// row states. The SDK's server always has the setpoint limits and the
// calibration of the temperature.
//
// With AutoMode the SDK's server moves a setpoint or a limit of one side to keep
// the dead band from the other. That rule is for a write of a controller; a
// published pair is served as it is, so the values of pairedAttributes are held
// here and not in the SDK's server, which would also check a write against the
// values it holds. A write of one of them reaches the write veto alone.
type thermostatServer struct {
	*thermo.ThermostatServer
	repeated repeats
	hidden   map[uint32]bool
	// settling begins a write and returns what ends it; nil without command rows.
	settling func() func()

	mu sync.RWMutex
	// published holds the values served for pairedAttributes; nil without
	// AutoMode.
	published map[uint32]any
	changes   cluster.AttributeChanges
	veto      func(context.Context, uint32, any) error
}

// SetBeforeWrite implements spec.BeforeWriteSetter.
func (s *thermostatServer) SetBeforeWrite(veto func(context.Context, uint32, any) error) {
	s.veto = veto
	s.ThermostatServer.SetBeforeWrite(veto)
}

func newThermostat(features uint32, initial map[uint32]any) (*thermostatServer, error) {
	// The cluster's own defaults, until the values of the rows are set.
	server, err := thermo.New(thermo.ThermostatConfig{
		Features: features, InitialHeatingSetpoint: 2000, AbsMinHeatSetpointLimit: 700, AbsMaxHeatSetpointLimit: 3000,
		InitialCoolingSetpoint: 2600, AbsMinCoolSetpointLimit: 1600, AbsMaxCoolSetpointLimit: 3200,
	})
	if err != nil {
		return nil, err
	}
	out := &thermostatServer{ThermostatServer: server, hidden: map[uint32]bool{}}
	if features&featureAutoMode != 0 {
		out.published = map[uint32]any{}
	}
	for _, id := range []uint32{
		thermostat.AttrAbsMinHeatSetpointLimit, thermostat.AttrAbsMaxHeatSetpointLimit,
		thermostat.AttrMinHeatSetpointLimit, thermostat.AttrMaxHeatSetpointLimit,
		thermostat.AttrAbsMinCoolSetpointLimit, thermostat.AttrAbsMaxCoolSetpointLimit,
		thermostat.AttrMinCoolSetpointLimit, thermostat.AttrMaxCoolSetpointLimit,
		thermostat.AttrLocalTemperatureCalibration,
	} {
		if _, stated := initial[id]; !stated {
			out.hidden[id] = true
		}
	}
	if err := out.SetAttributes(initial); err != nil {
		return nil, fmt.Errorf("thermostat: %w", err)
	}
	return out, nil
}

// SetAttributes implements spec.AttributeSetter. A user limit the endpoint does
// not have follows the absolute one, which takes its place.
func (s *thermostatServer) SetAttributes(values map[uint32]any) error {
	values = maps.Clone(values)
	for user, absolute := range limitOf {
		if value, ok := values[absolute]; ok && s.hidden[user] {
			values[user] = value
		}
	}
	if s.published == nil {
		return s.ThermostatServer.SetAttributes(values)
	}
	paired := map[uint32]any{}
	for _, id := range pairedAttributes {
		value, ok := values[id]
		if !ok {
			continue
		}
		n, isNumber := number(value)
		if !isNumber {
			return fmt.Errorf("thermostat: attribute 0x%04X takes no %T", id, value)
		}
		if id == thermostat.AttrMinSetpointDeadBand {
			paired[id] = int8(n)
		} else {
			paired[id] = int16(n)
		}
		delete(values, id)
	}
	if err := s.ThermostatServer.SetAttributes(values); err != nil {
		return err
	}
	s.publish(paired)
	return nil
}

// publish serves the values and reports the attributes they change.
func (s *thermostatServer) publish(values map[uint32]any) {
	var changed []uint32
	s.mu.Lock()
	for _, id := range slices.Sorted(maps.Keys(values)) {
		if old, had := s.published[id]; !had || old != values[id] {
			s.published[id] = values[id]
			if !s.hidden[id] {
				changed = append(changed, id)
			}
		}
	}
	s.mu.Unlock()
	if len(changed) > 0 {
		s.changes.NotifyFrom(contract.OriginHostSet, changed...)
	}
}

// holds reports whether the value served for an attribute is held here.
func (s *thermostatServer) holds(id uint32) bool {
	return s.published != nil && slices.Contains(pairedAttributes, id)
}

func (s *thermostatServer) without(ids []uint32) []uint32 {
	return slices.DeleteFunc(slices.Clone(ids), func(id uint32) bool { return s.hidden[id] })
}

// MatterAttributes implements contract.ClusterAttributeLister.
func (s *thermostatServer) MatterAttributes() []uint32 {
	return s.without(s.ThermostatServer.MatterAttributes())
}

// MatterRead implements contract.ClusterServer.
func (s *thermostatServer) MatterRead(id uint32) (any, bool) {
	if s.hidden[id] {
		return nil, false
	}
	if s.holds(id) {
		s.mu.RLock()
		value, ok := s.published[id]
		s.mu.RUnlock()
		if ok {
			return value, true
		}
	}
	return s.ThermostatServer.MatterRead(id)
}

// MatterWrite implements contract.ClusterServer.
func (s *thermostatServer) MatterWrite(ctx context.Context, id uint32, value any) error {
	_, err := s.MatterWriteChanged(ctx, id, value)
	return err
}

// MatterWriteChanged is MatterWrite that reports whether an attribute changed.
func (s *thermostatServer) MatterWriteChanged(ctx context.Context, id uint32, value any) (bool, error) {
	if s.hidden[id] {
		return false, spec.Errorf(im.StatusUnsupportedAttribute, "thermostat: attribute 0x%04X is not served", id)
	}
	if s.settling != nil {
		defer s.settling()()
	}
	changed := false
	err := s.repeated.write(ctx, id, value, func(ctx context.Context) (err error) {
		if s.holds(id) && s.veto != nil && slices.Contains(pairedWrites, id) {
			// The value changes with the one read back.
			if n, ok := number(value); !ok || n < math.MinInt16 || n > math.MaxInt16 {
				return spec.Errorf(im.StatusConstraintError, "thermostat: attribute 0x%04X takes a temperature", id)
			}
			return s.veto(ctx, id, value)
		}
		changed, err = s.ThermostatServer.MatterWriteChanged(ctx, id, value)
		return err
	})
	return changed, err
}

func (s *thermostatServer) repeats() *repeats { return &s.repeated }

// OnAttributeChange implements contract.AttributeChangeNotifier.
func (s *thermostatServer) OnAttributeChange(report func(contract.Change)) func() {
	own := s.changes.OnAttributeChange(report)
	server := s.ThermostatServer.OnAttributeChange(func(change contract.Change) {
		if change.Attributes = s.without(change.Attributes); len(change.Attributes) > 0 {
			report(change)
		}
	})
	return func() {
		own()
		server()
	}
}

// repeatingServer is the SDK's generic server of a cluster with an attribute a
// controller writes: the operation mode of a pump or the user's limit of a
// charger. A command without a handler is not accepted.
type repeatingServer struct {
	*spec.Server
	repeated repeats
}

func newRepeating(definition *spec.Cluster, features uint32, initial map[uint32]any) (*repeatingServer, error) {
	server, err := spec.NewServer(definition, spec.Options{
		Features: features, Attributes: slices.Sorted(maps.Keys(initial)),
	}, spec.ServerConfig{Initial: initial, Unimplemented: true})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", definition.Name, err)
	}
	return &repeatingServer{Server: server}, nil
}

func (s *repeatingServer) repeats() *repeats { return &s.repeated }

// MatterWrite implements contract.ClusterServer.
func (s *repeatingServer) MatterWrite(ctx context.Context, id uint32, value any) error {
	_, err := s.MatterWriteCommit(ctx, id, value)
	return err
}

// MatterWriteChanged is MatterWrite that reports whether an attribute changed.
func (s *repeatingServer) MatterWriteChanged(ctx context.Context, id uint32, value any) (bool, error) {
	changed, err := s.MatterWriteCommit(ctx, id, value)
	return len(changed) > 0, err
}

// MatterWriteCommit is MatterWrite that names the attributes that changed.
func (s *repeatingServer) MatterWriteCommit(ctx context.Context, id uint32, value any) ([]uint32, error) {
	var changed []uint32
	err := s.repeated.write(ctx, id, value, func(ctx context.Context) (err error) {
		changed, err = s.Server.MatterWriteCommit(ctx, id, value)
		return err
	})
	return changed, err
}
