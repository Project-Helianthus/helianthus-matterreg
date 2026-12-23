// Command bridge-read joins one Matter bridge at a loopback address with its
// setup passcode, reads its endpoints with their device types and the
// attributes the call names, and prints one JSON line for each value. It is
// for the checks of a host that runs a bridge on the same computer.
//
//	bridge-read -address 127.0.0.1:5540 -passcode 20202021 \
//	    -device-type SolarPower -attribute ElectricalPowerMeasurement/ActivePower
//
// It joins as a new controller of its own fabric, with the SDK's test
// attestation trust, and keeps that fabric in a temporary directory that it
// removes when it ends.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// errUsage is a call the program refuses before it does anything.
var errUsage = errors.New("usage")

type options struct {
	address    netip.AddrPort
	passcode   uint32
	timeout    time.Duration
	deviceType *uint32
	attributes []attribute
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is the program: 0 when every value was printed, 2 for a call it
// refuses, 1 for every other error.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	opts, err := parse(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err == nil {
		err = readBridge(ctx, opts, stdout)
	}
	if err == nil {
		return 0
	}
	_, _ = fmt.Fprintf(stderr, "bridge-read: %v\n", err)
	if errors.Is(err, errUsage) {
		return 2
	}
	return 1
}

func parse(args []string, stderr io.Writer) (options, error) {
	var opts options
	fs := flag.NewFlagSet("bridge-read", flag.ContinueOnError)
	fs.SetOutput(stderr)
	address := fs.String("address", "", "loopback IP address and UDP port of the bridge, as 127.0.0.1:5540 or [::1]:5540 (required)")
	passcode := fs.Uint("passcode", 0, "setup passcode of the bridge (required)")
	discriminator := fs.Uint("discriminator", 0, "discriminator of the bridge, 0 to 4095; a join by address does not compare it")
	fs.DurationVar(&opts.timeout, "timeout", time.Minute, "time limit of the whole call")
	deviceType := fs.String("device-type", "", "read only the endpoints of this device type, by name or number, and their parts")
	fs.Func("attribute", "attribute to read as cluster/attribute, each by name or number; repeat for more than one", func(text string) error {
		a, err := parseAttribute(text)
		opts.attributes = append(opts.attributes, a)
		return err
	})
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return opts, err
		}
		return opts, fmt.Errorf("%w: %w", errUsage, err)
	}
	if fs.NArg() > 0 {
		return opts, fmt.Errorf("%w: unexpected argument %q", errUsage, fs.Arg(0))
	}
	var err error
	if opts.address, err = parseAddress(*address); err != nil {
		return opts, err
	}
	if *passcode == 0 || uint64(*passcode) > 99999998 {
		return opts, fmt.Errorf("%w: -passcode must be the setup passcode, 1 to 99999998", errUsage)
	}
	opts.passcode = uint32(*passcode)
	if *discriminator > 0x0FFF {
		return opts, fmt.Errorf("%w: -discriminator must be 0 to 4095", errUsage)
	}
	if opts.timeout <= 0 {
		return opts, fmt.Errorf("%w: -timeout must be positive", errUsage)
	}
	if *deviceType != "" {
		id, err := parseDeviceType(*deviceType)
		if err != nil {
			return opts, fmt.Errorf("%w: -device-type: %w", errUsage, err)
		}
		opts.deviceType = &id
	}
	return opts, nil
}

// parseAddress takes an IP literal and a port. A host name is refused, so that
// nothing is resolved, and so is every address that is not a loopback address.
func parseAddress(text string) (netip.AddrPort, error) {
	address, err := netip.ParseAddrPort(text)
	if err != nil {
		return netip.AddrPort{}, fmt.Errorf("%w: -address must be an IP address and a port: %w", errUsage, err)
	}
	ip := address.Addr().Unmap()
	if !ip.IsLoopback() {
		return netip.AddrPort{}, fmt.Errorf("%w: -address %s is not a loopback address", errUsage, ip)
	}
	if address.Port() == 0 {
		return netip.AddrPort{}, fmt.Errorf("%w: -address needs a port", errUsage)
	}
	return netip.AddrPortFrom(ip, address.Port()), nil
}

// readBridge joins the bridge and prints its values within the time limit.
func readBridge(ctx context.Context, opts options, stdout io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, opts.timeout)
	defer cancel()
	lines, err := join(ctx, opts, func(ctx context.Context, node reader) ([]line, error) {
		return await(ctx, node, opts)
	})
	if err != nil {
		return err
	}
	out := json.NewEncoder(stdout)
	for _, l := range lines {
		if err := out.Encode(l); err != nil {
			return err
		}
	}
	return nil
}
