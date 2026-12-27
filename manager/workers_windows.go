package manager

import (
	"context"
	"sync"
)

// The manager runs once per process. Windows callbacks and IPC handlers
// may still try to start work while the service is shutting down.
var managerWorkers = newServiceWorkers()

type serviceWorkers struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func newServiceWorkers() *serviceWorkers {
	ctx, cancel := context.WithCancel(context.Background())
	return &serviceWorkers{ctx: ctx, cancel: cancel}
}

func (w *serviceWorkers) begin() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ctx.Err() != nil {
		return false
	}
	w.wg.Add(1)
	return true
}

func (w *serviceWorkers) start(run func(context.Context)) bool {
	if !w.begin() {
		return false
	}
	go func() {
		defer w.wg.Done()
		run(w.ctx)
	}()
	return true
}

// Keep synchronous callbacks synchronous, including the initial store scan.
func (w *serviceWorkers) callback(run func()) func() {
	return func() {
		if !w.begin() {
			return
		}
		defer w.wg.Done()
		run()
	}
}

func (w *serviceWorkers) stop() {
	w.mu.Lock()
	w.cancel()
	w.mu.Unlock()
	w.wg.Wait()
}
