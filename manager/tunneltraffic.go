package manager

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/ipc/namedpipe"
	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/amnezia-vpn/amneziawg-windows/v3/services"
	"golang.org/x/sys/windows"
)

const tunnelTrafficInterval = 2 * time.Second

var trafficClockStart = time.Now()
var tunnelTraffic = tunnelTrafficCache{
	running: make(map[string]*TunnelTrafficSample),
	reading: make(map[string]bool),
}

// TunnelTrafficSample carries only the information the interface needs.
// At is elapsed monotonic time in milliseconds since the manager started.
type TunnelTrafficSample struct {
	At         int64
	RxBytes    uint64
	TxBytes    uint64
	ProfileKey string
	Handshake  string
}

type tunnelTrafficCache struct {
	readers sync.WaitGroup
	mu      sync.Mutex
	running map[string]*TunnelTrafficSample
	reading map[string]bool
}

func (c *tunnelTrafficCache) poll(states map[string]TunnelState, read func(string) (TunnelTrafficSample, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for name := range c.running {
		if states[name] != TunnelStarted {
			delete(c.running, name)
		}
	}
	for name, state := range states {
		if state != TunnelStarted || c.reading[name] {
			continue
		}
		entry := c.running[name]
		if entry == nil {
			entry = &TunnelTrafficSample{}
			c.running[name] = entry
		}
		c.reading[name] = true
		c.readers.Go(func() {
			sample, err := read(name)
			c.mu.Lock()
			defer c.mu.Unlock()
			delete(c.reading, name)
			// A stopped or restarted tunnel must not get a delayed sample.
			if err == nil && c.running[name] == entry {
				*entry = sample
			}
		})
	}
}

func (c *tunnelTrafficCache) forget(name string) {
	c.mu.Lock()
	delete(c.running, name)
	c.mu.Unlock()
}

func (c *tunnelTrafficCache) snapshot() map[string]TunnelTrafficSample {
	c.mu.Lock()
	defer c.mu.Unlock()
	samples := make(map[string]TunnelTrafficSample, len(c.running))
	for name, sample := range c.running {
		if sample.ProfileKey != "" {
			samples[name] = *sample
		}
	}
	return samples
}

func monitorTunnelTraffic(ctx context.Context) {
	// Only this loop starts readers; wait after the final poll.
	defer tunnelTraffic.readers.Wait()
	ticker := time.NewTicker(tunnelTrafficInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		trackedTunnelsLock.Lock()
		tunnelTraffic.poll(trackedTunnels, func(name string) (TunnelTrafficSample, error) {
			return readTunnelTraffic(ctx, name)
		})
		trackedTunnelsLock.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func readTunnelTraffic(parent context.Context, name string) (TunnelTrafficSample, error) {
	path, err := services.PipePathOfTunnel(name)
	if err != nil {
		return TunnelTrafficSample{}, err
	}
	localSystem, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return TunnelTrafficSample{}, err
	}
	config := namedpipe.DialConfig{ExpectedOwner: localSystem}
	deadline := time.Now().Add(tunnelTrafficInterval)
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	pipe, err := config.DialContext(ctx, path)
	if err != nil {
		return TunnelTrafficSample{}, err
	}
	defer pipe.Close()
	if err := pipe.SetDeadline(deadline); err != nil {
		return TunnelTrafficSample{}, err
	}
	if _, err := pipe.Write([]byte("get=1\n\n")); err != nil {
		return TunnelTrafficSample{}, err
	}
	live, err := conf.FromUAPI(pipe, &conf.Config{Name: name})
	if err != nil {
		return TunnelTrafficSample{}, err
	}
	if live.Interface.PrivateKey.IsZero() || len(live.Peers) == 0 {
		return TunnelTrafficSample{}, errors.New("tunnel has no active key or peers")
	}

	sample := TunnelTrafficSample{
		At:         time.Since(trafficClockStart).Milliseconds(),
		ProfileKey: live.Interface.PrivateKey.Public().String(),
	}
	if handshake := live.Peers[0].LastHandshakeTime; !handshake.IsEmpty() {
		sample.Handshake = handshake.String()
	}
	for _, peer := range live.Peers {
		sample.TxBytes += uint64(peer.TxBytes)
		sample.RxBytes += uint64(peer.RxBytes)
	}
	return sample, nil
}
