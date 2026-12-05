package manager

import (
	"encoding/gob"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestTunnelTrafficDoesNotBlockControl(t *testing.T) {
	const primary, hidden = "TrafficTestPrimary", "TrafficTestHidden"
	t.Cleanup(func() {
		tunnelTraffic.forget(primary)
		tunnelTraffic.forget(hidden)
		deadline := time.Now().Add(time.Second)
		for {
			tunnelTraffic.mu.Lock()
			reading := tunnelTraffic.reading[primary] || tunnelTraffic.reading[hidden]
			tunnelTraffic.mu.Unlock()
			if !reading {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("a traffic reader did not stop after the test")
			}
			time.Sleep(time.Millisecond)
		}
	})
	states := map[string]TunnelState{primary: TunnelStarted, hidden: TunnelStarted}
	hiddenStarted, hiddenDone := make(chan struct{}), make(chan struct{})
	cancel := make(chan struct{})
	defer close(cancel)
	var primaryReads, hiddenReads atomic.Int64
	read := func(name string) (TunnelTrafficSample, error) {
		if name == primary {
			return TunnelTrafficSample{At: primaryReads.Add(1), ProfileKey: "primary"}, nil
		}
		if hiddenReads.Add(1) > 1 {
			return TunnelTrafficSample{}, errors.New("overlapping hidden tunnel read")
		}
		close(hiddenStarted)
		defer close(hiddenDone)
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-cancel:
		}
		return TunnelTrafficSample{}, errors.New("simulated timeout")
	}
	tunnelTraffic.poll(states, read)
	select {
	case <-hiddenStarted:
	case <-time.After(time.Second):
		t.Fatal("hidden tunnel reader didn't start")
	}
	started := time.Now()
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	if err := client.SetDeadline(started.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	go (&ManagerService{}).ServeConn(server, server)
	encoder, decoder := gob.NewEncoder(client), gob.NewDecoder(client)

	// Use a deliberately invalid tunnel name so the real stop handler can
	// acknowledge the request without opening or changing a Windows service.
	if encoder.Encode(StopMethodType) != nil || encoder.Encode("") != nil || encoder.Encode("") != nil {
		t.Fatal("couldn't send stop request to manager")
	}
	var reply string
	if err := decoder.Decode(&reply); err != nil || reply != "invalid tunnel name" {
		t.Fatalf("stop reply = %q, error = %v", reply, err)
	}
	controlTime := time.Since(started)

	// Poll again while the hidden read is pending. The primary should still
	// publish its next sample and the hidden tunnel must not get another read.
	for {
		if err := encoder.Encode(TunnelTrafficMethodType); err != nil {
			t.Fatal(err)
		}
		var samples map[string]TunnelTrafficSample
		if err := decoder.Decode(&samples); err != nil {
			t.Fatal(err)
		}
		if samples[primary].At >= 2 {
			if _, ok := samples[hidden]; ok {
				t.Fatal("unexpected sample for the stalled tunnel")
			}
			break
		}
		tunnelTraffic.poll(states, read)
		time.Sleep(time.Millisecond)
	}
	select {
	case <-hiddenDone:
		t.Fatal("stop and traffic requests waited for the hidden tunnel")
	default:
	}
	if count := hiddenReads.Load(); count != 1 {
		t.Fatalf("read the stalled tunnel %d times", count)
	}
	t.Logf("Stop reached manager in %v, primary received its next sample in %v",
		controlTime.Round(time.Millisecond), time.Since(started).Round(time.Millisecond))
}
