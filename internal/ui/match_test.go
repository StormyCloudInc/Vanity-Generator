package ui

import (
	"math"
	"strings"
	"testing"

	"gioui.org/app"

	"github.com/go-i2p/i2p-vanitygen/internal/address"
)

func TestAttemptsByMode(t *testing.T) {
	tests := []struct {
		mode     address.MatchMode
		patterns []string
		want     float64
	}{
		{address.MatchSuffix, []string{"hello"}, 0}, // no address ends like that
		{address.MatchSuffix, []string{"abad"}, 4096},
		{address.MatchSuffix, []string{"abad", "bad"}, 128}, // every "abad" is already a "bad"
		{address.MatchSuffix, []string{"abad", "aba"}, 4096},
		{address.MatchContains, []string{"abcdef"}, 1 << 30 / 43.0},
		{address.MatchContains, []string{"abcdef", "bcde"}, 1 << 20 / 45.0},
	}
	for _, tt := range tests {
		s := &state{scheme: address.TorV3Scheme{}, matchMode: tt.mode, prefixes: tt.patterns}
		if got := s.combinedAttempts(); math.Abs(got-tt.want) > tt.want/1000 {
			t.Errorf("%v %q: %v attempts, want %v", tt.mode, tt.patterns, got, tt.want)
		}
	}
}

func TestHintByMode(t *testing.T) {
	tests := []struct {
		mode     address.MatchMode
		patterns []string
		want     string // part of the hint
		isErr    bool
	}{
		{address.MatchPrefix, nil, "Separate multiple prefixes", false},
		{address.MatchSuffix, nil, "Addresses always end in ad, id, qd, yd", false},
		{address.MatchSuffix, []string{"hello"}, `"hello": these addresses only end in ad, id, qd or yd`, true},
		{address.MatchSuffix, []string{"squad", "druid"}, "2 suffixes", false},
		{address.MatchContains, []string{"hello", "world"}, "2 words", false},
	}
	for _, tt := range tests {
		s := &state{scheme: address.TorV3Scheme{}, matchMode: tt.mode, prefixes: tt.patterns}
		if got, isErr := prefixHint(s); !strings.HasPrefix(got, tt.want) || isErr != tt.isErr {
			t.Errorf("%v %q: hint %q, error %t; want %q, %t", tt.mode, tt.patterns, got, isErr, tt.want, tt.isErr)
		}
	}
}

// Speeds measured by earlier versions were for prefixes and keep their keys.
func TestSpeedKeyByMode(t *testing.T) {
	s := &state{scheme: address.I2PScheme{}, cores: 4, useGPU: true, gpuAvailable: true}
	for mode, want := range map[address.MatchMode]string{
		address.MatchPrefix:   "i2p/4/true",
		address.MatchSuffix:   "i2p/4/suffix",
		address.MatchContains: "i2p/4/contains",
	} {
		s.matchMode = mode
		if got := s.speedKey(); got != want {
			t.Errorf("%v: key %q, want %q", mode, got, want)
		}
		if s.gpuOn() != (mode == address.MatchPrefix) {
			t.Errorf("%v: GPU on = %t", mode, s.gpuOn())
		}
	}
}

func TestImpossibleSuffixDoesNotStart(t *testing.T) {
	s := &state{scheme: address.TorV3Scheme{}, cores: 1, matchMode: address.MatchSuffix, prefixes: []string{"squad", "hello"}, speeds: map[string]float64{}}
	s.start(new(app.Window))
	if s.running {
		s.stop()
		t.Error("a search began that can never find one of its suffixes")
	}
}

func TestMatchRange(t *testing.T) {
	const addr, suffix = "helloabcxyzhelload", ".onion"
	tests := []struct {
		mode       address.MatchMode
		patterns   []string
		start, end int
	}{
		{address.MatchPrefix, []string{"he", "hello", "abc"}, 0, 5},
		{address.MatchSuffix, []string{"ad", "load", "hello"}, 14, 18},
		{address.MatchContains, []string{"xyz", "abc"}, 8, 11},
		{address.MatchContains, []string{"hello"}, 0, 5},
		{address.MatchContains, []string{"onion"}, 0, 0}, // not part of the address
	}
	for _, tt := range tests {
		if start, end := matchRange(addr+suffix, suffix, tt.patterns, tt.mode); start != tt.start || end != tt.end {
			t.Errorf("%v %q: %d to %d, want %d to %d", tt.mode, tt.patterns, start, end, tt.start, tt.end)
		}
	}
}
