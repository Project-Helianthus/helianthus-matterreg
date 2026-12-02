package driver

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	semdriver "github.com/Project-Helianthus/helianthus-semreg/semreg/v1/driver"

	"github.com/Project-Helianthus/helianthus-matterreg/node/nodetest"
)

type subscriptionSession struct {
	semdriver.Session
	input semdriver.SemanticInput
}

func (s subscriptionSession) SemanticInput() semdriver.SemanticInput       { return s.input }
func (s subscriptionSession) ScopedOperations() semdriver.ScopedOperations { return nil }

type blockingInput struct {
	*nodetest.Input
	waiting chan semdriver.Cursor
	commits chan struct{}
}

func (in blockingInput) Resume(ctx context.Context, cursor semdriver.Cursor, filter semdriver.Filter) (semdriver.Changes, error) {
	select {
	case in.waiting <- cursor:
	case <-ctx.Done():
		return semdriver.Changes{}, ctx.Err()
	}
	select {
	case <-in.commits:
		return in.Input.Resume(ctx, cursor, filter)
	case <-ctx.Done():
		return semdriver.Changes{}, ctx.Err()
	}
}

func TestStartSubscribesAfterInitialCapture(t *testing.T) {
	factory := NewFactory()
	fixture := nodetest.NewFixture(t)
	rawOptions, err := json.Marshal(Options{EndpointStore: fixture.Dir})
	if err != nil {
		t.Fatal(err)
	}
	plans, err := factory.Plan(semdriver.Config{Instance: "one", Enabled: true, Options: rawOptions})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	driverInstance, err := factory.Construct(ctx, plans[0])
	if err != nil {
		t.Fatal(err)
	}
	instance := driverInstance.(*instance)
	input := blockingInput{Input: nodetest.NewInput(), waiting: make(chan semdriver.Cursor, 1), commits: make(chan struct{}, 1)}
	input.Publish(nil, nil)
	startCtx, cancelStart := context.WithCancel(ctx)
	err = instance.start(startCtx, subscriptionSession{input: input}, fixture.Launcher)
	cancelStart()
	if err != nil {
		t.Fatalf("Start waited for a future commit: %v", err)
	}
	t.Cleanup(func() { instance.Stop(context.Background()) })
	wait := func() semdriver.Cursor {
		t.Helper()
		select {
		case cursor := <-input.waiting:
			return cursor
		case <-ctx.Done():
			t.Fatal("no pending SemReg Resume")
			return semdriver.Cursor{}
		}
	}
	if got := wait(); got != (semdriver.Cursor{}) {
		t.Fatalf("initial Resume cursor = %+v, want the capture position", got)
	}
	input.Publish(nil, nil)
	input.commits <- struct{}{}
	if got := wait(); got == (semdriver.Cursor{}) {
		t.Fatal("Resume did not advance to the received commit")
	}
	terminalFailure := instance.TerminalFailure()
	instance.FenceWithdrawal()
	if result := instance.Stop(ctx); !result.Confirmed || result.Err != nil {
		t.Fatalf("stop while awaiting a commit = %+v", result)
	}
	select {
	case <-terminalFailure:
		t.Fatal("cancellation was reported as terminal failure")
	default:
	}
}
