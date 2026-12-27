package address

import (
	"bytes"
	"fmt"
	"math"
	"strings"
)

// MatchMode is where in an address a pattern has to be.
type MatchMode int

const (
	MatchPrefix MatchMode = iota
	MatchSuffix
	MatchContains
)

func (m MatchMode) String() string {
	switch m {
	case MatchSuffix:
		return "suffix"
	case MatchContains:
		return "contains"
	default:
		return "prefix"
	}
}

// ParseMatchMode converts a persisted string back to a MatchMode.
func ParseMatchMode(s string) MatchMode {
	switch s {
	case "suffix":
		return MatchSuffix
	case "contains":
		return MatchContains
	default:
		return MatchPrefix
	}
}

// Pattern is what to call something searched for in this mode.
func (m MatchMode) Pattern() string {
	if m == MatchContains {
		return "word"
	}
	return m.String()
}

// Index returns where addr, without the network's suffix, has pattern in the
// place the mode asks for, or -1 if it does not.
func (m MatchMode) Index(addr, pattern string) int {
	switch m {
	case MatchSuffix:
		if strings.HasSuffix(addr, pattern) {
			return len(addr) - len(pattern)
		}
	case MatchContains:
		return strings.Index(addr, pattern)
	default:
		if strings.HasPrefix(addr, pattern) {
			return 0
		}
	}
	return -1
}

// matcher returns a function that reports whether the encoded address has one
// of the patterns at its end, or anywhere for MatchContains.
func (m MatchMode) matcher(patterns []string) func(addr []byte) bool {
	test := bytes.Contains
	if m == MatchSuffix {
		test = bytes.HasSuffix
	}
	var pats [][]byte
	for _, p := range patterns {
		pats = append(pats, []byte(p))
	}
	return func(addr []byte) bool {
		for _, p := range pats {
			if test(addr, p) {
				return true
			}
		}
		return false
	}
}

// SupportsGPU reports whether the GPU can do the search. Its kernels only
// compare the start of an address.
func SupportsGPU(s Scheme, mode MatchMode) bool {
	return mode == MatchPrefix && s.SupportsGPU()
}

// searchedLen is how much of an address a MatchContains search looks at.
func searchedLen(s Scheme) int {
	if s.Network() == NetworkTorV3 {
		return torV3ContainsLen
	}
	return s.MaxPrefixLen()
}

// ValidatePattern returns an error if no address can have the pattern where
// the mode asks for it.
func ValidatePattern(s Scheme, pattern string, mode MatchMode) error {
	if mode == MatchPrefix {
		return s.ValidatePrefix(pattern)
	}
	maxLen := s.MaxPrefixLen()
	if mode == MatchContains {
		maxLen = searchedLen(s)
	}
	if len(pattern) > maxLen {
		return fmt.Errorf("cannot exceed %d characters", maxLen)
	}
	if err := s.ValidatePrefix(pattern); err != nil {
		return err
	}
	if mode == MatchSuffix && possibleEndings(s, pattern) == 0 {
		e := s.Endings()
		last := len(e) - 1
		return fmt.Errorf("these addresses only end in %s or %s", strings.Join(e[:last], ", "), e[last])
	}
	return nil
}

// possibleEndings counts the endings of the scheme's addresses that pattern
// agrees with as a suffix.
func possibleEndings(s Scheme, pattern string) int {
	n := 0
	for _, e := range s.Endings() {
		if strings.HasSuffix(pattern, e) || strings.HasSuffix(e, pattern) {
			n++
		}
	}
	return n
}

// EstimateAttempts returns the average number of attempts needed to find a
// valid pattern.
func EstimateAttempts(s Scheme, pattern string, mode MatchMode) float64 {
	switch mode {
	case MatchSuffix:
		// The ending is one of a few, all as likely, and the characters
		// before it can be anything
		endings := s.Endings()
		free := max(len(pattern)-len(endings[0]), 0)
		return s.EstimateAttempts(free) * float64(len(endings)) / float64(max(possibleEndings(s, pattern), 1))
	case MatchContains:
		// The chance that not every place it could be in has something else
		places := float64(searchedLen(s) - len(pattern) + 1)
		return -1 / math.Expm1(places*math.Log1p(-1/s.EstimateAttempts(len(pattern))))
	default:
		return s.EstimateAttempts(len(pattern))
	}
}
