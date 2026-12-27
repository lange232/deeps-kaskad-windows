package conf

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStoreListenersSelfUnregister(t *testing.T) {
	var l storeListeners
	var sub *StoreCallback
	var calls int
	sub = l.register(func() {
		calls++
		if sub != nil {
			sub.Unregister()
		}
	})
	if calls != 1 {
		t.Fatal("missing initial callback")
	}
	done := make(chan struct{})
	go func() {
		l.notify()
		l.notify()
		close(done)
	}()
	select {
	case <-done:
		if calls != 2 {
			t.Fatalf("got %d calls, want initial and first change", calls)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("unregister blocked during notification")
	}
}

func TestStoreListenersConcurrent(t *testing.T) {
	var l storeListeners
	var wg sync.WaitGroup
	var calls atomic.Int64
	start := make(chan struct{})
	for range 8 {
		wg.Go(func() {
			<-start
			for range 100 {
				sub := l.register(func() { calls.Add(1) })
				l.notify()
				sub.Unregister()
			}
		})
	}
	close(start)
	wg.Wait()
	before := calls.Load()
	l.notify()
	if before < 1600 || calls.Load() != before {
		t.Fatalf("unexpected calls before/after final notification: %d/%d", before, calls.Load())
	}
}
