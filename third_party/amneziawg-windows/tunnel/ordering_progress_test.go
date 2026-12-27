package tunnel_test

import (
	"fmt"
	"sync/atomic"
	"time"
)

const (
	packetsPerTest = 1 << 21
	orderingStall  = 15 * time.Second
)

// A successful Wintun write can still drop a packet on ring overflow.
// Only verified, ordered packets count towards the target.
type orderingProgress struct {
	direction string
	written   atomic.Uint64
	read      atomic.Uint64
	verified  atomic.Uint64

	// Only the monitoring goroutine updates these fields.
	lastCount  uint64
	lastChange time.Time
}

func (p *orderingProgress) String() string {
	return fmt.Sprintf("%s: written=%d read=%d verified=%d/%d",
		p.direction, p.written.Load(), p.read.Load(), p.verified.Load(), packetsPerTest)
}

func (p *orderingProgress) stalled(now time.Time) bool {
	n := p.verified.Load()
	if n >= packetsPerTest {
		return false
	}
	if p.lastChange.IsZero() || n != p.lastCount {
		p.lastCount, p.lastChange = n, now
		return false
	}
	return now.Sub(p.lastChange) >= orderingStall
}

// Workers send at most one error each. The last worker closes failures
// through the waiter, so a closed channel also confirms cleanup.
func monitorOrdering(ticks <-chan time.Time, failures <-chan error, stop func(), forward, reverse *orderingProgress) error {
	for {
		var failure error
		select {
		case failure = <-failures:
			if failure == nil {
				return nil
			}
		case now := <-ticks:
			for _, p := range []*orderingProgress{forward, reverse} {
				if p.stalled(now) {
					failure = fmt.Errorf("%s: no verified packets for %s", p.direction, orderingStall)
					break
				}
			}
			if failure == nil {
				continue
			}
		}
		stop()
		// Closing sockets can cause secondary errors. Preserve the initial one.
		for range failures {
		}
		return fmt.Errorf("%w; %s; %s", failure, forward, reverse)
	}
}
