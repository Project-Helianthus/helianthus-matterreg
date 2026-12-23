package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"thingfabric.dev/go-fabric/client/discovery"
	"thingfabric.dev/go-fabric/client/exchange"
	"thingfabric.dev/go-fabric/client/peer"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/attestation"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/commissioner"
	"thingfabric.dev/go-fabric/mdns"
)

const (
	// closeLimit bounds the teardown of the controller after the call's own
	// limit.
	closeLimit = 5 * time.Second
	// bridgeNodeID is the bridge's node id in the fabric of this call.
	bridgeNodeID = 1
	// stepReconnect is the SDK's name of the commissioning step that opens the
	// operational session.
	stepReconnect = "Reconnect"
)

// sdkLog takes the SDK's log. The program prints none of it: what went wrong is
// in the error of the call.
var sdkLog slog.Handler = slog.DiscardHandler

// silent is a DNS-SD connection that sends nothing and receives nothing: the
// bridge is reached at the address of the call, and no multicast group is
// joined.
type silent struct{}

func (silent) Send([]byte) error                    { return nil }
func (silent) Responses() <-chan mdns.QueryResponse { return nil }
func (silent) Close() error                         { return nil }

// developmentAttestation accepts a bridge whose chain the SDK's test trust
// store holds: the one finding it accepts says that the Certification
// Declaration is a test one. Every other finding rejects the bridge.
func developmentAttestation() attestation.Policy {
	return attestation.Policy{Decide: func(findings []attestation.Finding) (bool, string, error) {
		for _, finding := range findings {
			if finding.Check != attestation.CertificationTypeTest {
				return false, "attestation: " + finding.Message, nil
			}
		}
		return true, "", nil
	}}
}

// join commissions the bridge into a new fabric, whose store is in a temporary
// directory, and calls use with the joined node. The directory is removed
// before join returns.
func join(ctx context.Context, opts options, use func(context.Context, reader) ([]line, error)) (lines []line, err error) {
	dir, err := os.MkdirTemp("", "bridge-read-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	db, err := controller.OpenDB(filepath.Join(dir, "controller.db"))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()

	log := slog.New(sdkLog)
	// The socket is bound to the loopback address of the bridge's family, so
	// that nothing can leave the computer.
	loopback := netip.IPv6Loopback()
	if opts.address.Addr().Is4() {
		loopback = netip.AddrFrom4([4]byte{127, 0, 0, 1})
	}
	c, err := controller.New(ctx, controller.Config{
		DB: db, Attestation: attestation.TestStore(), Label: "bridge-read", Logger: log, ManualStart: true,
		Listen:        netip.AddrPortFrom(loopback, 0).String(),
		Names:         func(log *slog.Logger) (*discovery.Names, error) { return discovery.NewNames(silent{}, log), nil },
		BorderRouters: controller.BorderRouterConfig{Disabled: true},
	})
	if err != nil {
		return nil, fmt.Errorf("start the controller: %w", err)
	}
	defer func() {
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeLimit)
		defer cancel()
		// A bridge that did not answer can leave work behind that does not end
		// in time; the values or the error of the call stand.
		_ = c.Close(closing)
	}()

	bridge, err := controller.DeviceAt(net.UDPAddrFromAddrPort(opts.address))
	if err != nil {
		return nil, err
	}
	node, err := pair(ctx, c, bridge, opts)
	// The SDK gives an unanswered message up after some seconds. A bridge that
	// is still starting is asked again until the time limit of the call.
	var unanswered *exchange.PeerUnresponsiveError
	for errors.As(err, &unanswered) && ctx.Err() == nil {
		node, err = pair(ctx, c, bridge, opts)
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("the bridge at %s did not answer within %s: %w", opts.address, opts.timeout, err)
		}
		return nil, fmt.Errorf("join the bridge at %s: %w", opts.address, err)
	}
	return use(ctx, node)
}

// pair commissions the bridge: PASE, attestation, the operational certificate,
// CASE and CommissioningComplete.
//
// The SDK looks a node up over DNS-SD to open the operational session, and
// there is none here. So when the commissioner reaches that step, the peer is
// given the address of the call as its operational address and the session is
// opened there. The commissioner then finds the session open: it would
// otherwise, after two seconds without one, also try the network addresses the
// bridge reports for itself, which are not loopback addresses.
func pair(ctx context.Context, c *controller.Controller, bridge client.Device, opts options) (*client.Node, error) {
	var sessionErr error
	noSubscription := false
	node, err := c.PairDiscovered(ctx, bridge, opts.passcode, controller.PairOptions{
		AutoSubscribe:        &noSubscription,
		OnAttestationFailure: developmentAttestation(),
		Edit:                 func(o *commissioner.Options) { o.NodeID = bridgeNodeID },
		Progress: func(step controller.PairingStep) {
			if step.Name == stepReconnect && step.Phase == controller.PairingStarted {
				sessionErr = openSession(ctx, c, opts.address)
			}
		},
	})
	if err != nil {
		return nil, errors.Join(err, sessionErr)
	}
	return node, nil
}

// openSession opens the operational session with the bridge at the address.
func openSession(ctx context.Context, c *controller.Controller, address netip.AddrPort) error {
	bridge, err := c.Peers().AddKnownPeer(peer.Descriptor{
		Address:            c.Fabric().AddressOf(bridgeNodeID),
		OperationalAddress: net.UDPAddrFromAddrPort(address),
	})
	if err != nil {
		return err
	}
	_, err = bridge.Connect(ctx, peer.ConnectOptions{})
	return err
}
