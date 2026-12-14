package ui

import (
	"slices"
	"testing"

	"github.com/go-i2p/i2p-vanitygen/internal/address"
)

func TestParsePatterns(t *testing.T) {
	tests := []struct {
		raw  string
		want []string
	}{
		{"", nil},
		{" ,; ", nil},
		{"storm", []string{"storm"}},
		{"storm,", []string{"storm"}},
		{"Storm, cloudy;rain  snow\nstorm", []string{"storm", "cloudy", "rain", "snow"}},
	}
	for _, tt := range tests {
		if got := parsePatterns(tt.raw); !slices.Equal(got, tt.want) {
			t.Errorf("parsePatterns(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}

func TestCombinedAttempts(t *testing.T) {
	tests := []struct {
		prefixes []string
		want     float64
	}{
		{nil, 0},
		{[]string{"a1"}, 0}, // not base32
		{[]string{"ab"}, 1024},
		{[]string{"ab", "cd"}, 512},
		{[]string{"ab", "a1"}, 1024},
		{[]string{"ab", "abc"}, 1024}, // every "abc" is already an "ab"
		{[]string{"abc", "ab"}, 1024},
	}
	for _, scheme := range []address.Scheme{address.I2PScheme{}, address.TorV3Scheme{}} {
		for _, tt := range tests {
			s := &state{scheme: scheme, prefixes: tt.prefixes}
			if got := s.combinedAttempts(); got != tt.want {
				t.Errorf("%v %q: combinedAttempts() = %v, want %v", scheme.Network(), tt.prefixes, got, tt.want)
			}
		}
	}
}

func TestFormatEstSeconds(t *testing.T) {
	tests := []struct {
		seconds float64
		want    string
	}{
		{0.5, "< 1s"},
		{59, "~59s"},
		{3600, "~1h 0m 0s"},
		{400 * 86400, "~1.1 yrs"},
		{1e12, "~31.7K yrs"}, // past what a time.Duration holds
		{1e15, "~3.2e+07 yrs"},
	}
	for _, tt := range tests {
		if got := formatEstSeconds(tt.seconds); got != tt.want {
			t.Errorf("formatEstSeconds(%v) = %q, want %q", tt.seconds, got, tt.want)
		}
	}
}

func TestUpdateEstimate(t *testing.T) {
	tests := []struct {
		prefixes []string
		endless  bool
		estimate string
		longest  string
	}{
		{nil, false, "Awaiting input...", ""},
		{[]string{"abcdefgh"}, true, "~1h 0m 0s", ""},
		{[]string{"abcdefgh", "abcdefghi"}, false, "~1h 0m 0s", ""},
		{[]string{"abcdefgh", "abcdefghi"}, true, "~1h 0m 0s", "~1d 8h 0m"},
		{[]string{"abcdefgh", "ijklmnop"}, true, "~30m 0s", "~1h 0m 0s"},
	}
	for _, tt := range tests {
		s := &state{scheme: address.TorV3Scheme{}, cores: 1, prefixes: tt.prefixes, endless: tt.endless}
		// An 8 character prefix takes an hour at this speed
		s.speeds = map[string]float64{s.speedKey(): 32 * 32 * 32 * 32 * 32 * 32 * 32 * 32 / 3600.0}
		s.updateEstimate()
		if s.estimate != tt.estimate || s.longest != tt.longest {
			t.Errorf("%q endless=%v: estimate %q, longest %q, want %q, %q",
				tt.prefixes, tt.endless, s.estimate, s.longest, tt.estimate, tt.longest)
		}
	}
}
