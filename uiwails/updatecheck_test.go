package uiwails

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"deepskaskad/windows/version"
)

// waiters reports how many callers are blocked on the shared request. The test
// uses it instead of sleeping for a fixed time.
func (group *updateCheckGroup) waiters() int {
	group.mu.Lock()
	defer group.mu.Unlock()
	return group.waiting
}

func waitForWaiters(t *testing.T, group *updateCheckGroup, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for group.waiters() != want {
		if time.Now().After(deadline) {
			t.Fatalf("waiters = %d, want %d", group.waiters(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestUpdateCheckSharesOneRequest(t *testing.T) {
	var group updateCheckGroup
	var calls atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	check := func(context.Context) (version.Update, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-release
		return version.Update{Tag: "v0.7.0"}, nil
	}

	results := make(chan version.Update, 2)
	for range 2 {
		go func() {
			update, _ := group.do(context.Background(), check)
			results <- update
		}()
	}
	<-entered
	waitForWaiters(t, &group, 1)
	close(release)
	for range 2 {
		if update := <-results; update.Tag != "v0.7.0" {
			t.Fatalf("update = %+v", update)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("GitHub was asked %d times, want 1", got)
	}
}

func TestUpdateCheckRetriesAfterCancelledLeader(t *testing.T) {
	var group updateCheckGroup
	var calls atomic.Int32
	entered := make(chan struct{})
	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	defer cancelLeader()
	check := func(ctx context.Context) (version.Update, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-ctx.Done()
			return version.Update{}, ctx.Err()
		}
		return version.Update{Tag: "v0.7.0"}, nil
	}

	leaderDone := make(chan error, 1)
	go func() {
		_, err := group.do(leaderCtx, check)
		leaderDone <- err
	}()
	<-entered

	type result struct {
		update version.Update
		err    error
	}
	waiterDone := make(chan result, 1)
	go func() {
		update, err := group.do(context.Background(), check)
		waiterDone <- result{update, err}
	}()
	waitForWaiters(t, &group, 1)
	cancelLeader()

	if err := <-leaderDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("leader error = %v, want cancellation", err)
	}
	if got := <-waiterDone; got.err != nil || got.update.Tag != "v0.7.0" {
		t.Fatalf("waiter = %+v", got)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("checks = %d, want 2", got)
	}
}

func TestUpdateCheckRejectsCancelledCaller(t *testing.T) {
	var group updateCheckGroup
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var calls atomic.Int32
	check := func(context.Context) (version.Update, error) {
		calls.Add(1)
		return version.Update{}, nil
	}
	if _, err := group.do(ctx, check); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want cancellation", err)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("a cancelled caller started %d requests", got)
	}
}

func TestUpdateCheckWaiterCanStopWaiting(t *testing.T) {
	var group updateCheckGroup
	var calls atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	check := func(context.Context) (version.Update, error) {
		calls.Add(1)
		close(entered)
		<-release
		return version.Update{Tag: "v0.7.0"}, nil
	}
	leaderDone := make(chan struct{})
	go func() {
		_, _ = group.do(context.Background(), check)
		close(leaderDone)
	}()
	<-entered

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waiterDone := make(chan error, 1)
	go func() {
		_, err := group.do(ctx, check)
		waiterDone <- err
	}()
	waitForWaiters(t, &group, 1)
	cancel()
	if err := <-waiterDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter error = %v, want cancellation", err)
	}
	close(release)
	<-leaderDone
	if got := calls.Load(); got != 1 {
		t.Fatalf("a cancelled waiter started another request: %d checks", got)
	}
}
