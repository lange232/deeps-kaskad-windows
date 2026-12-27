package tunnel_test

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestOrderingStallStopsWorkers(t *testing.T) {
	start := time.Unix(1, 0)
	forward := &orderingProgress{direction: "UDP to Wintun", lastChange: start}
	reverse := &orderingProgress{direction: "Wintun to UDP", lastChange: start}
	forward.verified.Store(packetsPerTest)
	reverse.written.Store(123)
	ticks := make(chan time.Time, 1)
	ticks <- start.Add(orderingStall)
	failures := make(chan error)
	closed := make(chan struct{})
	go func() {
		<-closed
		failures <- errors.New("socket closed")
		close(failures)
	}()
	result := make(chan error, 1)
	go func() {
		result <- monitorOrdering(ticks, failures, func() { close(closed) }, forward, reverse)
	}()
	select {
	case err := <-result:
		if err == nil || !strings.Contains(err.Error(), "Wintun to UDP: no verified packets") ||
			!strings.Contains(err.Error(), "written=123 read=0 verified=0/") {
			t.Fatalf("unexpected diagnostics: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("monitor did not stop the blocked worker")
	}
}

func TestOrderingStall(t *testing.T) {
	var forward, reverse orderingProgress
	start := time.Unix(1, 0)
	if forward.stalled(start) || reverse.stalled(start) {
		t.Fatal("premature timeout")
	}
	forward.verified.Add(1)
	reverse.written.Add(100)
	reverse.read.Add(10)
	now := start.Add(orderingStall)
	if forward.stalled(now) || !reverse.stalled(now) {
		t.Fatal("only the direction without verified packets should time out")
	}
	forward.verified.Store(packetsPerTest)
	if forward.stalled(now.Add(orderingStall)) {
		t.Fatal("completed direction timed out")
	}
}
