package manager

import (
	"context"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

func awaitShutdown(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown timed out")
	}
}

func TestServiceWorkersDrain(t *testing.T) {
	w := newServiceWorkers()
	cancelled, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	w.start(func(ctx context.Context) {
		<-ctx.Done()
		close(cancelled)
		<-release
	})
	go func() { w.stop(); close(done) }()
	awaitShutdown(t, cancelled)
	if w.start(func(context.Context) {}) {
		t.Error("accepted a task during shutdown")
	}
	w.callback(func() { t.Error("accepted a store change during shutdown") })()
	select {
	case <-done:
		t.Error("stop did not join the active task")
	default:
	}
	close(release)
	awaitShutdown(t, done)
	w.stop()
}

func TestServiceStopDoesNotUninstall(t *testing.T) {
	for _, action := range []string{"stop", "closed", "quit"} {
		t.Run(action, func(t *testing.T) {
			commands := make(chan svc.ChangeRequest)
			status := make(chan svc.Status)
			quit := make(chan struct{})
			done := make(chan bool, 1)
			go func() { done <- handleServiceRequests(&uiSessions{}, commands, status, quit) }()
			current := <-status
			if current.State != svc.Running || current.Accepts != svc.AcceptStop|svc.AcceptSessionChange {
				t.Fatalf("status: %v", current)
			}
			commands <- svc.ChangeRequest{Cmd: svc.Interrogate, CurrentStatus: current}
			if (<-status).State != svc.Running {
				t.Fatal("interrogate changed status")
			}
			switch action {
			case "stop":
				commands <- svc.ChangeRequest{Cmd: svc.Stop}
			case "closed":
				close(commands)
			case "quit":
				close(quit)
			}
			select {
			case uninstall := <-done:
				if uninstall != (action == "quit") {
					t.Fatalf("uninstall=%v", uninstall)
				}
			case <-time.After(time.Second):
				t.Fatal("control loop did not stop")
			}
		})
	}
}

func TestSessionNotification(t *testing.T) {
	if _, ok := sessionID(0); ok {
		t.Fatal("null event accepted")
	}
	event := &windows.WTSSESSION_NOTIFICATION{SessionID: 17}
	if _, ok := sessionID(uintptr(unsafe.Pointer(event))); ok {
		t.Fatal("short event accepted")
	}
	event.Size = uint32(unsafe.Sizeof(*event))
	if id, ok := sessionID(uintptr(unsafe.Pointer(event))); !ok || id != 17 {
		t.Fatalf("session=%d ok=%v", id, ok)
	}
	runtime.KeepAlive(event)
}

func TestSessionReuseAndStop(t *testing.T) {
	u := &uiSessions{active: make(map[uint32]*uiSession)}
	old, release, next := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var launches atomic.Int32
	u.startWith(1, func(_ uint32, slot *uiSession) {
		launches.Add(1)
		<-slot.done
		close(old)
		<-release
	})
	duplicate := func(uint32, *uiSession) { t.Error("unexpected extra launcher") }
	u.startWith(1, duplicate)
	u.logoff(1)
	awaitShutdown(t, old)
	u.startWith(1, func(_ uint32, slot *uiSession) {
		launches.Add(1)
		close(next)
		<-slot.done
	})
	awaitShutdown(t, next)
	close(release)
	done := make(chan struct{})
	go func() { u.stop(); close(done) }()
	awaitShutdown(t, done)
	u.startWith(2, duplicate)
	u.stop()
	if launches.Load() != 2 || len(u.active) != 0 {
		t.Fatal("session survived shutdown")
	}
}

func TestSubscriptionFinishesOnce(t *testing.T) {
	var calls atomic.Int32
	state := serviceSubscriptionState{done: make(chan struct{}), cb: func(uint32) bool { calls.Add(1); return true }}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() { state.notify(1) })
	}
	wg.Wait()
	awaitShutdown(t, state.done)
	if calls.Load() != 1 {
		t.Fatal("terminal callback invoked more than once")
	}
}

func TestIPCShutdownWithNotifications(t *testing.T) {
	pipe := func() (*os.File, *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close(); w.Close() })
		return r, w
	}
	r, send := pipe()
	_, w := pipe()
	recv, events := pipe()
	done := IPCServerListen(r, w, events, false)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(IPCServerNotifyTunnelsChange)
	}
	send.Close()
	recv.Close()
	wg.Wait()
	awaitShutdown(t, done)
	managerServicesLock.RLock()
	defer managerServicesLock.RUnlock()
	if len(managerServices) != 0 {
		t.Fatal("closed connection still registered")
	}
}

func TestTrafficShutdownWaitsForReaders(t *testing.T) {
	c := tunnelTrafficCache{running: make(map[string]*TunnelTrafficSample), reading: make(map[string]bool)}
	started, release := make(chan struct{}), make(chan struct{})
	c.poll(map[string]TunnelState{"test": TunnelStarted}, func(string) (TunnelTrafficSample, error) {
		close(started)
		<-release
		return TunnelTrafficSample{ProfileKey: "old"}, nil
	})
	awaitShutdown(t, started)
	c.forget("test")
	close(release)
	c.readers.Wait()
	if len(c.reading) != 0 || len(c.snapshot()) != 0 {
		t.Fatal("traffic reader outlived tunnel")
	}
}
