// Package driver is the public SemReg driver factory of the Matter bridge. A
// host that links it calls NewFactory, binds the factory's options on its
// flag set (or passes the same options directly) and hands the factory to
// SemReg. The factory delegates the node to package node and imports neither
// the SemReg host nor its runtime. It builds without any build tag.
package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	semdriver "github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"
	gfnode "thingfabric.dev/go-fabric/node"

	"github.com/Project-Helianthus/helianthus-matterreg/node"
	"github.com/Project-Helianthus/helianthus-matterreg/publication"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/catalog"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

const (
	// Kind is the driver kind of the bridge.
	Kind semdriver.DriverKind = "matter"
	// FlagEnabled is the flag that enables the library.
	FlagEnabled = "matter-library-enabled"
	// FlagEndpointStore is the flag that names the store directory.
	FlagEndpointStore = "matter-endpoint-store"
	// FlagListen is the flag that names the UDP listen address.
	FlagListen = "matter-listen"
	// FlagAnnounceOff is the flag that turns the announcement off.
	FlagAnnounceOff = "matter-announce-off"
	// FlagAnnounceHostName is the flag that names the announced host name.
	FlagAnnounceHostName = "matter-announce-host-name"
	// FlagAnnounceInterfaces is the flag that lists the announced interfaces,
	// separated by commas.
	FlagAnnounceInterfaces = "matter-announce-interfaces"
	// DefaultInstance is the instance key BindFlags gives its options.
	DefaultInstance semdriver.InstanceKey = "matter"

	storeProvider     = "matter.endpoint-store"
	storeAccessDomain = "filesystem"

	networkProvider     = "matter.network"
	networkAccessDomain = "udp"

	developmentPasscode      uint32 = 20202021
	developmentDiscriminator uint16 = 3840
	developmentIterations    uint32 = 1000
)

// Errors of planning and construction.
var (
	ErrOptions = errors.New("driver: invalid options")
	ErrPlan    = errors.New("driver: plan does not describe one bridge instance")
)

// Options is the content of Config.Options. The network members are handed to
// the SDK's network configuration unchanged; the zero value of each leaves the
// SDK's own behaviour.
type Options struct {
	// EndpointStore is the directory that holds the bridge's durable store.
	EndpointStore string `json:"endpoint_store"`
	// Listen is the UDP listen address.
	Listen string `json:"listen,omitempty"`
	// AnnounceOff turns the announcement off.
	AnnounceOff bool `json:"announce_off,omitempty"`
	// AnnounceHostName is the announced host name.
	AnnounceHostName string `json:"announce_host_name,omitempty"`
	// AnnounceInterfaces are the announced interfaces.
	AnnounceInterfaces []string `json:"announce_interfaces,omitempty"`
}

func (o Options) hasNetwork() bool {
	return o.Listen != "" || o.AnnounceOff || o.AnnounceHostName != "" || len(o.AnnounceInterfaces) > 0
}

type factory struct {
	profiles []composition.Profile
	roster   []publication.Row
	loadErr  error
}

var _ semdriver.Factory = (*factory)(nil)

// NewFactory returns the factory. It loads the composition profile of every
// mapped device kind once, here.
func NewFactory() *factory {
	f := &factory{}
	f.profiles, f.roster, f.loadErr = load()
	return f
}

func load() ([]composition.Profile, []publication.Row, error) {
	source, err := catalog.Load()
	if err != nil {
		return nil, nil, err
	}
	profiles := source.Profiles()
	return profiles, rosterOf(profiles), nil
}

func rosterOf(profiles []composition.Profile) []publication.Row {
	seen := map[string]struct{}{}
	var add func(rows []composition.AttributeRow)
	add = func(rows []composition.AttributeRow) {
		for _, row := range rows {
			if row.Origin != composition.OriginSemreg {
				continue
			}
			for _, element := range []string{row.Element, row.Fallback} {
				if element != "" {
					seen[element] = struct{}{}
				}
			}
		}
	}
	var walk func(parts []composition.PartSpec)
	walk = func(parts []composition.PartSpec) {
		for _, part := range parts {
			add(part.Attributes)
			walk(part.Children)
		}
	}
	for _, profile := range profiles {
		add(profile.Attributes)
		walk(profile.Parts)
	}
	elements := make([]string, 0, len(seen))
	for element := range seen {
		elements = append(elements, element)
	}
	sort.Strings(elements)
	rows := make([]publication.Row, len(elements))
	for i, element := range elements {
		rows[i] = publication.Row{Element: element, Kind: "attribute", Disposition: publication.Transformed}
	}
	return rows
}

// BindFlags installs the factory's options on fs. The returned closure,
// read after fs is parsed, yields the enabled state and the opaque options for
// Plan. No flag state is kept outside fs.
func (f *factory) BindFlags(fs *flag.FlagSet) func() (enabled bool, options semdriver.Config) {
	enabled := fs.Bool(FlagEnabled, false, "enable the Matter library bridge")
	store := fs.String(FlagEndpointStore, "", "directory of the Matter bridge's durable endpoint and fabric store")
	listen := fs.String(FlagListen, "", "UDP listen address of the Matter bridge; empty is the SDK's default")
	announceOff := fs.Bool(FlagAnnounceOff, false, "do not announce the Matter bridge")
	hostName := fs.String(FlagAnnounceHostName, "", "host name the Matter bridge announces; empty is the SDK's default")
	interfaces := fs.String(FlagAnnounceInterfaces, "", "comma-separated interfaces the Matter bridge announces on; empty is the SDK's default")
	return func() (bool, semdriver.Config) {
		options := Options{
			EndpointStore: *store, Listen: *listen,
			AnnounceOff: *announceOff, AnnounceHostName: *hostName,
		}
		if *interfaces != "" {
			options.AnnounceInterfaces = strings.Split(*interfaces, ",")
		}
		raw, _ := json.Marshal(options)
		return *enabled, semdriver.Config{Instance: string(DefaultInstance), Enabled: *enabled, Options: raw}
	}
}

// Descriptor declares the Matter kind for host selection. The northbound
// bridge publishes no family into SemReg.
func (f *factory) Descriptor() semdriver.Descriptor {
	return semdriver.Descriptor{Kinds: []semdriver.DriverKind{Kind}}
}

// Plan is pure. A disabled instance plans nothing; an enabled one plans one
// instance whose first transport claim names the store directory. With a
// network option a second claim carries the options to Construct; its key holds
// the store directory too, so it conflicts only where the first one does.
func (f *factory) Plan(cfg semdriver.Config) ([]semdriver.InstancePlan, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	options, err := decodeOptions(cfg.Options)
	if err != nil {
		return nil, err
	}
	plan := semdriver.InstancePlan{
		Driver:   Kind,
		Instance: semdriver.InstanceKey(cfg.Instance),
		Transports: []semdriver.TransportClaim{{
			Provider: storeProvider, ConfigKey: options.EndpointStore,
			AccessDomain: storeAccessDomain, Share: semdriver.ShareExclusive,
		}},
	}
	if options.hasNetwork() {
		key, err := json.Marshal(options)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrOptions, err)
		}
		plan.Transports = append(plan.Transports, semdriver.TransportClaim{
			Provider: networkProvider, ConfigKey: string(key),
			AccessDomain: networkAccessDomain, Share: semdriver.ShareExclusive,
		})
	}
	if err := plan.Validate(); err != nil {
		return nil, err
	}
	return []semdriver.InstancePlan{plan}, nil
}

func decodeOptions(raw json.RawMessage) (Options, error) {
	var options Options
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&options); err != nil {
		return Options{}, fmt.Errorf("%w: %v", ErrOptions, err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return Options{}, fmt.Errorf("%w: trailing content", ErrOptions)
	}
	if options.EndpointStore == "" {
		return Options{}, fmt.Errorf("%w: endpoint_store is empty", ErrOptions)
	}
	return options, nil
}

// Construct builds the instance of one planned bridge. It starts nothing.
func (f *factory) Construct(_ context.Context, plan semdriver.InstancePlan) (semdriver.Instance, error) {
	if f.loadErr != nil {
		return nil, f.loadErr
	}
	if plan.Driver != Kind || len(plan.Transports) == 0 || plan.Transports[0].Provider != storeProvider {
		return nil, ErrPlan
	}
	network, err := networkOf(plan.Transports[1:])
	if err != nil {
		return nil, err
	}
	lens, joined := Lenses()
	cfg := node.Config{
		StoreDir: plan.Transports[0].ConfigKey,
		Lens:     lens,
		Join:     joined,
		Profiles: f.profiles,
		Roster:   f.roster,
		Listen:   network.Listen,
		MDNS: gfnode.MDNS{
			Off: network.AnnounceOff, HostName: network.AnnounceHostName, Interfaces: network.AnnounceInterfaces,
		},
		ProductDescription: gfnode.ProductDescription{
			VendorID: node.DevelopmentVendorID, ProductID: node.ProductID,
		},
		Commissioning: gfnode.Commissioning{
			Passcode: developmentPasscode, Discriminator: developmentDiscriminator,
			PBKDFIterations: developmentIterations, Salt: []byte("SPAKE2P Key Salt"),
		},
		BasicInformation: gfnode.BasicInformation{
			VendorName: "Helianthus", ProductName: "Helianthus Matter bridge", NodeLabel: "Helianthus",
			SerialNumber: "development", HardwareVersion: 1, HardwareVersionString: "1",
			SoftwareVersion: 1, SoftwareVersionString: "1",
		},
	}
	if _, err := node.New(cfg); err != nil {
		return nil, err
	}
	return &instance{cfg: cfg}, nil
}

// Lenses returns the lens requests of every bridge the factory constructs: the
// installation hierarchy and the lenses joined to it. The request of the
// hierarchy must also work on an empty site.
func Lenses() (hierarchy graph.LensRequest, joined []graph.LensRequest) {
	return graph.LensRequest{
		Lens: "lens.installation_hierarchy", Entry: graph.EntryPoint{Kind: graph.EntryLensRoots},
		Direction: graph.DirectionBoth, Depth: 16, PageSize: 50,
	}, joinedLenses()
}

// joinedLenses are the lenses that add facts to the resources of the
// installation hierarchy. lens.thermal serves the energy and hydraulic planes,
// with the energy facts of the heat generators and the ratings of the pumps.
// lens.provenance serves the time zone of the unit of a meter, from which the
// start of the metered day follows. lens.energy_flow serves the electrical values
// of inverters, packs, chargers and grid connections with the relations to their
// meters, and lens.equipment_composition their states and faults. The roots of
// these two do not lead to every such device, so they are also read from each
// device they have not reached. From a device of the cut that the installation
// hierarchy does not reach, the node reads each of these lenses.
func joinedLenses() []graph.LensRequest {
	request := func(lens semreg.DefinitionID, entry graph.EntryKind, depth int) graph.LensRequest {
		return graph.LensRequest{
			Lens: lens, Entry: graph.EntryPoint{Kind: entry}, Direction: graph.DirectionBoth, Depth: depth, PageSize: 50,
		}
	}
	return []graph.LensRequest{
		request("lens.thermal", graph.EntryLensRoots, 8), request("lens.provenance", graph.EntryLensRoots, 8),
		request("lens.energy_flow", graph.EntryLensRoots, 16), request("lens.energy_flow", graph.EntryResource, 16),
		request("lens.equipment_composition", graph.EntryLensRoots, 8), request("lens.equipment_composition", graph.EntryResource, 8),
	}
}

// networkOf reads the network options from the claims after the store claim.
// No claim is no network option.
func networkOf(claims []semdriver.TransportClaim) (Options, error) {
	switch {
	case len(claims) == 0:
		return Options{}, nil
	case len(claims) > 1 || claims[0].Provider != networkProvider:
		return Options{}, ErrPlan
	}
	return decodeOptions(json.RawMessage(claims[0].ConfigKey))
}

type instance struct {
	cfg node.Config

	mu           sync.Mutex
	bridge       *node.Bridge
	subscription atomic.Pointer[semanticSubscription]
}

type semanticSubscription struct {
	cancel context.CancelFunc
	done   chan struct{}
	failed chan struct{}
}

// Start opens the Matter node, applies the current capture and then follows
// SemReg commits in the background.
func (i *instance) Start(ctx context.Context, session semdriver.Session) error {
	return i.start(ctx, session, nil)
}

func (i *instance) start(ctx context.Context, session semdriver.Session, launcher node.Launcher) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.bridge != nil {
		return node.ErrStarted
	}
	cfg := i.cfg
	cfg.Input = session.SemanticInput()
	bridge, err := node.NewWith(cfg, launcher)
	if err != nil {
		return err
	}
	bridge.SetOperations(session.ScopedOperations())
	feedCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	sub := &semanticSubscription{cancel: cancel, done: make(chan struct{}), failed: make(chan struct{})}
	i.subscription.Store(sub)
	startCtx, cancelStart := context.WithCancel(ctx)
	stopCancelStart := context.AfterFunc(feedCtx, cancelStart)
	defer stopCancelStart()
	defer cancelStart()
	if err := bridge.Start(startCtx); err != nil {
		cancel()
		i.subscription.Store(nil)
		return err
	}
	if err := bridge.InitializeFeed(startCtx); err != nil {
		cancel()
		close(sub.done)
		if closeErr := bridge.Stop(context.WithoutCancel(ctx)); closeErr != nil {
			i.bridge = bridge
			return errors.Join(err, closeErr)
		}
		i.subscription.Store(nil)
		return err
	}
	i.bridge = bridge
	go sub.follow(feedCtx, bridge)
	return nil
}

func (s *semanticSubscription) follow(ctx context.Context, bridge *node.Bridge) {
	defer close(s.done)
	for ctx.Err() == nil {
		if _, err := bridge.Refresh(ctx); err != nil {
			if ctx.Err() == nil {
				close(s.failed)
			}
			return
		}
	}
}

// TerminalFailure gives the host the subscription failure signal for this instance.
func (i *instance) TerminalFailure() <-chan struct{} {
	if sub := i.subscription.Load(); sub != nil {
		return sub.failed
	}
	return nil
}

// FenceWithdrawal cancels the subscription without waiting for it to drain.
func (i *instance) FenceWithdrawal() {
	if sub := i.subscription.Load(); sub != nil {
		sub.cancel()
	}
}

// Stop drains the subscription before closing the bridge.
func (i *instance) Stop(ctx context.Context) semdriver.CloseReport {
	i.FenceWithdrawal()
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.bridge == nil {
		return semdriver.CloseReport{Confirmed: true}
	}
	sub := i.subscription.Load()
	sub.cancel()
	select {
	case <-sub.done:
	case <-ctx.Done():
		return semdriver.CloseReport{Err: ctx.Err()}
	}
	if err := i.bridge.Stop(ctx); err != nil {
		return semdriver.CloseReport{Err: err}
	}
	i.bridge = nil
	i.subscription.Store(nil)
	return semdriver.CloseReport{Confirmed: true}
}
