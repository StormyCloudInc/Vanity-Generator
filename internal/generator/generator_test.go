package generator

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-i2p/i2p-vanitygen/internal/address"
)

// brokenGPU is a scheme whose GPU search fails on every machine, together with
// noDevice: either there is no such search or there is no such device.
type brokenGPU struct{ address.TorV3Scheme }

func (brokenGPU) SupportsGPU() bool { return true }

const noDevice = 99

func TestGPUFailureEndsSearch(t *testing.T) {
	g := New(brokenGPU{}, []string{"zzzzzzzzzzzz"}, address.MatchPrefix, 0, true, noDevice)
	results, _ := g.Start(context.Background())
	select {
	case _, ok := <-results:
		if ok {
			t.Fatal("got a result without any worker")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the search goes on without any worker")
	}
	if g.GPUError() == nil {
		t.Error("the search ended without a reason")
	}
}

func TestGPUFailureLeavesCPU(t *testing.T) {
	g := New(brokenGPU{}, []string{"zzzzzzzzzzzz"}, address.MatchPrefix, 1, true, noDevice)
	results, stats := g.Start(context.Background())
	deadline := time.After(20 * time.Second)
	var checked uint64
	for more := 0; more < 2; {
		select {
		case <-results:
			t.Fatal("the search ended although a CPU worker was left")
		case st := <-stats:
			if g.GPUError() != nil && st.Checked > checked {
				more++
			}
			checked = st.Checked
		case <-deadline:
			t.Fatalf("GPU error %v, %d keys checked", g.GPUError(), checked)
		}
	}
	g.Stop()
	for range results {
	}
}

func TestNoGPUError(t *testing.T) {
	g := New(address.TorV3Scheme{}, []string{"a"}, address.MatchPrefix, 1, false, 0)
	results, _ := g.Start(context.Background())
	<-results
	g.Stop()
	for range results {
	}
	if err := g.GPUError(); err != nil {
		t.Errorf("a search without the GPU reports a GPU error: %v", err)
	}
}

func TestGeneratorMatchModes(t *testing.T) {
	cases := []struct {
		name    string
		scheme  address.Scheme
		mode    address.MatchMode
		pattern string
		check   func(base, pat string) bool
	}{
		{"I2P/Prefix", address.I2PScheme{}, address.MatchPrefix, "a", strings.HasPrefix},
		{"I2P/Suffix", address.I2PScheme{}, address.MatchSuffix, "a", strings.HasSuffix},
		{"I2P/Contains", address.I2PScheme{}, address.MatchContains, "ab", strings.Contains},
		{"TorV3/Prefix", address.TorV3Scheme{}, address.MatchPrefix, "a", strings.HasPrefix},
		{"TorV3/Suffix", address.TorV3Scheme{}, address.MatchSuffix, "ad", strings.HasSuffix},
		{"TorV3/Contains", address.TorV3Scheme{}, address.MatchContains, "ab", strings.Contains},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			gen := New(tc.scheme, []string{tc.pattern}, tc.mode, 2, false, 0)
			resCh, _ := gen.Start(ctx)

			select {
			case res, ok := <-resCh:
				if !ok {
					t.Fatal("result channel closed without a match")
				}
				cancel()
				base := strings.TrimSuffix(res.Address, tc.scheme.Suffix())
				if !tc.check(base, tc.pattern) {
					t.Fatalf("address %s did not match %s(%q)", res.Address, tc.mode, tc.pattern)
				}
			case <-ctx.Done():
				t.Fatalf("timed out waiting for %s match", tc.name)
			}
		})
	}
}

// The GPU only looks at the start of addresses and must stay out of other
// searches, whatever the settings say.
func TestGPUOnlyForPrefixes(t *testing.T) {
	for _, mode := range []address.MatchMode{address.MatchSuffix, address.MatchContains} {
		g := New(brokenGPU{}, []string{"zzzzzzzzzzad"}, mode, 0, true, noDevice)
		results, _ := g.Start(context.Background())
		if _, ok := <-results; ok || g.GPUError() != nil {
			t.Errorf("%v: result %t, GPU error %v; want no worker at all", mode, ok, g.GPUError())
		}
	}
}
