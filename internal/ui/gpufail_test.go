package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gioui.org/app"

	"github.com/go-i2p/i2p-vanitygen/internal/address"
	"github.com/go-i2p/i2p-vanitygen/internal/gpu"
)

// brokenGPU is a scheme whose GPU search fails on every machine, together with
// a device index that does not exist.
type brokenGPU struct{ address.TorV3Scheme }

func (brokenGPU) SupportsGPU() bool { return true }

func newBrokenGPUState(cores int) *state {
	return &state{
		network:      address.NetworkTorV3,
		scheme:       brokenGPU{},
		prefixes:     []string{"zzzzzzzzzzzz"},
		cores:        cores,
		useGPU:       true,
		gpuAvailable: true,
		gpuDevices:   []gpu.Device{{Name: "broken", Index: 99}},
		speeds:       map[string]float64{},
	}
}

// waitUntil fails the test if cond, called with s locked, does not become true.
func waitUntil(t *testing.T, s *state, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		s.mu.Lock()
		ok, status := cond(), s.status
		s.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: still not so after 20 seconds, status %q", what, status)
		}
	}
}

// The CPU goes on alone, says so, and its speed is not taken for the GPU's.
func TestGPUFailsBesideCPU(t *testing.T) {
	s := newBrokenGPUState(1)
	withGPU := s.speedKey()
	s.start(new(app.Window))
	waitUntil(t, s, "the GPU failure is shown", func() bool {
		return strings.HasPrefix(s.status, "Searching on the CPU only, the GPU stopped: ") && s.running
	})
	waitUntil(t, s, "a speed is remembered", func() bool { return len(s.speeds) > 0 })
	s.stop()
	s.waitForSearch()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.speeds["torv3/1/false"] == 0 || s.speeds[withGPU] != 0 {
		t.Errorf("speeds %v, want one for torv3/1/false alone", s.speeds)
	}
	if s.running || s.status != "Stopped" {
		t.Errorf("after stopping: running = %t, status %q", s.running, s.status)
	}
	// The next search tries the GPU again, so that is the one to estimate
	if key := s.speedKey(); key != withGPU {
		t.Errorf("after stopping the estimate is for %s, want %s", key, withGPU)
	}
}

// Without any worker left the search is over, and can be started again.
func TestGPUFailsAlone(t *testing.T) {
	s := newBrokenGPUState(0)
	for range 2 {
		s.start(new(app.Window))
		waitUntil(t, s, "the search is over", func() bool {
			return !s.running && strings.HasPrefix(s.status, "The search failed: ")
		})
	}
}

// A search that was stopped may end after the next one has begun.
func TestEndedAfterStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := &state{running: true, status: "Searching..."}
	s.ended(ctx, errors.New("late"))
	if !s.running || s.status != "Searching..." {
		t.Errorf("a stopped search changed the next one: running = %t, status %q", s.running, s.status)
	}
}
