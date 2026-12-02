package driver

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	semdriver "github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"
	gfnode "thingfabric.dev/go-fabric/node"

	"github.com/Project-Helianthus/helianthus-matterreg/node"
	"github.com/Project-Helianthus/helianthus-matterreg/node/nodetest"
)

var (
	errUnconfirmedStop = errors.New("test SDK close did not finish")
	errInitialCapture  = errors.New("test SemReg capture failed")
)

type retryLauncher struct {
	node.Launcher
	running *retryRunning
}

func (l *retryLauncher) Launch(ctx context.Context, cfg gfnode.Config) (node.Running, error) {
	running, err := l.Launcher.Launch(ctx, cfg)
	if err != nil {
		return nil, err
	}
	l.running = &retryRunning{Running: running}
	return l.running, nil
}

type retryRunning struct {
	node.Running
	calls int
}

func (r *retryRunning) Stop(ctx context.Context) error {
	r.calls++
	if r.calls == 1 {
		return errUnconfirmedStop
	}
	return r.Running.Stop(ctx)
}

type refusedCapture struct{ semdriver.SemanticInput }

func (refusedCapture) Capture(context.Context, semdriver.Filter) (semdriver.SemanticCut, error) {
	return semdriver.SemanticCut{}, errInitialCapture
}

func TestStopRetriesUnconfirmedSDKClose(t *testing.T) {
	for _, initialCaptureFails := range []bool{false, true} {
		name := "after_admission"
		if initialCaptureFails {
			name = "during_start_cleanup"
		}
		t.Run(name, func(t *testing.T) {
			ctx := nodetest.Bounded(t)
			fixture := nodetest.NewFixture(t)
			launcher := &retryLauncher{Launcher: fixture.Launcher}
			factory := NewFactory()
			raw, err := json.Marshal(Options{EndpointStore: fixture.Dir})
			if err != nil {
				t.Fatal(err)
			}
			plans, err := factory.Plan(semdriver.Config{Instance: "retry", Enabled: true, Options: raw})
			if err != nil {
				t.Fatal(err)
			}
			constructed, err := factory.Construct(ctx, plans[0])
			if err != nil {
				t.Fatal(err)
			}
			instance := constructed.(*instance)
			input := blockingInput{Input: nodetest.NewInput(), waiting: make(chan semdriver.Cursor, 1)}
			input.Publish(nil, nil)
			var semanticInput semdriver.SemanticInput = input
			if initialCaptureFails {
				semanticInput = refusedCapture{SemanticInput: input}
			}
			session := subscriptionSession{input: semanticInput}
			err = instance.start(ctx, session, launcher)
			if initialCaptureFails {
				if !errors.Is(err, errInitialCapture) || !errors.Is(err, errUnconfirmedStop) {
					t.Fatalf("Start = %v, want both capture and SDK close errors", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				report := instance.Stop(ctx)
				if report.Confirmed || !errors.Is(report.Err, errUnconfirmedStop) {
					t.Fatalf("first Stop = %+v, want unconfirmed SDK close", report)
				}
			}
			if report := instance.Stop(ctx); !report.Confirmed || report.Err != nil {
				t.Fatalf("retry Stop = %+v, want confirmed close", report)
			}
			if launcher.running.calls != 2 {
				t.Fatalf("SDK Stop called %d times, want 2", launcher.running.calls)
			}
		})
	}
}
