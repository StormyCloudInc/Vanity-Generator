package generator

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-i2p/i2p-vanitygen/internal/address"
)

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

			gen := NewWithOptions(tc.scheme, []string{tc.pattern}, tc.mode, 2, false, nil)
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
