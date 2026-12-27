//go:build windows

package uiwails

import (
	"log/slog"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func TestTrayRetriesUntilRegistered(t *testing.T) {
	tray := &trayController{
		holder: &windowHolder{},
		logger: slog.New(slog.DiscardHandler),
		failed: &atomic.Bool{},
	}
	tray.failed.Store(true)
	attempts := 0
	var delays []time.Duration
	tray.watchRegistration(func() {
		attempts++
		if attempts > 7 || tray.failed.Load() || tray.holder.trayReady.Load() {
			t.Fatalf("unexpected registration state on attempt %d", attempts)
		}
		if attempts < 7 {
			tray.failed.Store(true)
		}
	}, func(delay time.Duration) bool {
		if tray.holder.trayReady.Load() {
			if attempts != 7 || delay != trayWatchInterval {
				t.Fatalf("tray marked ready after %d attempts, delay %v", attempts, delay)
			}
			return false
		}
		if delay != 3*time.Second {
			delays = append(delays, delay)
		}
		return true
	})
	want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, time.Minute, time.Minute}
	if !slices.Equal(delays, want) {
		t.Fatalf("retry delays = %v, want %v", delays, want)
	}
}
