package address

import (
	"math"
	"slices"
	"strings"
	"testing"
)

var schemes = []Scheme{I2PScheme{}, TorV3Scheme{}}

func newAddress(t testing.TB, s Scheme) string {
	c, err := s.NewCandidate()
	if err != nil {
		t.Fatal(err)
	}
	return c.Address()
}

func TestMatchModeStrings(t *testing.T) {
	for _, m := range []MatchMode{MatchPrefix, MatchSuffix, MatchContains} {
		if got := ParseMatchMode(m.String()); got != m {
			t.Errorf("%v is read back as %v", m, got)
		}
	}
	if got := ParseMatchMode(""); got != MatchPrefix {
		t.Errorf("no stored mode is read as %v", got)
	}
}

func TestMatchModeIndex(t *testing.T) {
	tests := []struct {
		mode    MatchMode
		pattern string
		want    int
	}{
		{MatchPrefix, "abc", 0},
		{MatchPrefix, "bca", -1},
		{MatchSuffix, "bcd", 4},
		{MatchSuffix, "abc", -1},
		{MatchContains, "abc", 0},
		{MatchContains, "cab", 2},
		{MatchContains, "bcd", 4},
		{MatchContains, "dab", -1},
	}
	for _, tt := range tests {
		if got := tt.mode.Index("abcabcd", tt.pattern); got != tt.want {
			t.Errorf("%v %q in abcabcd: %d, want %d", tt.mode, tt.pattern, got, tt.want)
		}
	}
}

// Every address has one of the endings, and each of them occurs.
func TestEndings(t *testing.T) {
	for _, s := range schemes {
		endings := s.Endings()
		count := map[string]int{}
		const n = 2000
		for range n {
			addr := newAddress(t, s)
			count[addr[len(addr)-len(endings[0]):]]++
		}
		if len(count) != len(endings) {
			t.Errorf("%v: endings %v, want just %q", s.Network(), count, endings)
		}
		for _, e := range endings {
			if want := n / len(endings); count[e] < want*3/4 || count[e] > want*5/4 {
				t.Errorf("%v: %d of %d addresses end in %s, want about %d", s.Network(), count[e], n, e, want)
			}
		}
	}
}

func TestValidatePattern(t *testing.T) {
	tests := []struct {
		scheme  Scheme
		mode    MatchMode
		pattern string
		err     string // part of the message, "" if it is valid
	}{
		{TorV3Scheme{}, MatchSuffix, "squad", ""},
		{TorV3Scheme{}, MatchSuffix, "ad", ""},
		{TorV3Scheme{}, MatchSuffix, "d", ""},
		{TorV3Scheme{}, MatchSuffix, "a", "only end in ad, id, qd or yd"},
		{TorV3Scheme{}, MatchSuffix, "bd", "only end in"},
		{TorV3Scheme{}, MatchSuffix, "hello", "only end in"},
		{TorV3Scheme{}, MatchSuffix, "he11o", "invalid character"},
		{TorV3Scheme{}, MatchSuffix, "", "empty"},
		{TorV3Scheme{}, MatchSuffix, strings.Repeat("a", 57), "56 characters"},
		{TorV3Scheme{}, MatchContains, "hello", ""},
		{TorV3Scheme{}, MatchContains, strings.Repeat("a", 48), ""},
		{TorV3Scheme{}, MatchContains, strings.Repeat("a", 49), "48 characters"},
		{TorV3Scheme{}, MatchPrefix, "hello", ""},
		{I2PScheme{}, MatchSuffix, "alpha", ""},
		{I2PScheme{}, MatchSuffix, "q", ""},
		{I2PScheme{}, MatchSuffix, "squad", "only end in a or q"},
		{I2PScheme{}, MatchContains, "squad", ""},
		{I2PScheme{}, MatchContains, "squad1", "invalid character"},
	}
	for _, tt := range tests {
		err := ValidatePattern(tt.scheme, tt.pattern, tt.mode)
		if (err == nil) != (tt.err == "") || err != nil && !strings.Contains(err.Error(), tt.err) {
			t.Errorf("%v %v %q: error %v, want %q", tt.scheme.Network(), tt.mode, tt.pattern, err, tt.err)
		}
	}
}

func TestEstimateAttempts(t *testing.T) {
	const k = 1024.0
	tests := []struct {
		scheme  Scheme
		mode    MatchMode
		pattern string
		want    float64
	}{
		{TorV3Scheme{}, MatchPrefix, "abcd", k * k},
		{TorV3Scheme{}, MatchSuffix, "d", 1},
		{TorV3Scheme{}, MatchSuffix, "ad", 4},
		{TorV3Scheme{}, MatchSuffix, "squad", 4 * 32 * k},
		{TorV3Scheme{}, MatchContains, "abcdef", k * k * k / 43},
		{I2PScheme{}, MatchSuffix, "a", 2},
		{I2PScheme{}, MatchSuffix, "alpha", 2 * k * k},
		{I2PScheme{}, MatchContains, "abcdef", k * k * k / 47},
	}
	for _, tt := range tests {
		got := EstimateAttempts(tt.scheme, tt.pattern, tt.mode)
		if math.Abs(got/tt.want-1) > 1e-3 {
			t.Errorf("%v %v %q: %v attempts, want %v", tt.scheme.Network(), tt.mode, tt.pattern, got, tt.want)
		}
	}
}

// The estimates must agree with how often real addresses match.
func TestEstimateAgainstAddresses(t *testing.T) {
	const n = 20000
	patterns := map[MatchMode][]string{
		MatchPrefix:   {"a", "zz"},
		MatchSuffix:   {"a", "d", "ad", "xa", "xqd"},
		MatchContains: {"ab", "xyz"},
	}
	for _, s := range schemes {
		addrs := make([]string, n)
		for i := range addrs {
			addrs[i] = newAddress(t, s)
		}
		for mode, ps := range patterns {
			for _, p := range ps {
				if ValidatePattern(s, p, mode) != nil {
					continue
				}
				got := 0
				for _, a := range addrs {
					if mode == MatchContains {
						a = a[:searchedLen(s)]
					}
					if mode.Index(a, p) >= 0 {
						got++
					}
				}
				want := n / EstimateAttempts(s, p, mode)
				if math.Abs(float64(got)-want) > 5*math.Sqrt(want)+1 {
					t.Errorf("%v %v %q: %d of %d addresses, want about %.0f", s.Network(), mode, p, got, n, want)
				}
			}
		}
	}
}

// A search must find exactly the keys that a walk over all of them finds.
func TestSearchersAgainstWalk(t *testing.T) {
	const n = 40 * TorV3BatchSize
	patterns := map[MatchMode][]string{
		MatchPrefix:   {"ab", "xyz", "q7"},
		MatchSuffix:   {"zq", "za", "zad", "7yd", "b2id"},
		MatchContains: {"abc", "xyz", "q72"},
	}
	for mode, ps := range patterns {
		matches := func(addr string) bool {
			return slices.ContainsFunc(ps, func(p string) bool { return mode.Index(addr, p) >= 0 })
		}

		cand, err := I2PScheme{}.NewCandidate()
		if err != nil {
			t.Fatal(err)
		}
		i2p := cand.(*I2PCandidate)
		var want, got []uint64
		for c := range uint64(n) {
			i2p.Dest.SetCounter(c)
			if matches(i2p.Address()) {
				want = append(want, c)
			}
		}
		s := i2p.NewSearcher(ps, mode)
		for c := uint64(0); c < n; {
			match, found := s.Find(c, int(n-c))
			if !found {
				break
			}
			if !matches(i2p.Address()) {
				t.Fatalf("i2p %v: the candidate is left at %s", mode, i2p.Address())
			}
			got = append(got, match)
			c = match + 1
		}
		if len(want) == 0 || !slices.Equal(got, want) {
			t.Errorf("i2p %v: matches %d, want %d", mode, got, want)
		}

		tor, err := NewTorV3Candidate()
		if err != nil {
			t.Fatal(err)
		}
		walk := tor.Clone()
		var wantAddrs, gotAddrs []string
		for range n {
			addr := walk.Address()
			if mode == MatchContains && matches(addr[:torV3ContainsLen]) || mode != MatchContains && matches(addr) {
				wantAddrs = append(wantAddrs, addr)
			}
			walk.Advance()
		}
		for ts := tor.NewSearcher(ps, mode); tor.counter < n; {
			for _, m := range ts.Next() {
				gotAddrs = append(gotAddrs, m.Address())
			}
		}
		if len(wantAddrs) == 0 || !slices.Equal(gotAddrs, wantAddrs) {
			t.Errorf("torv3 %v: matches %q, want %q", mode, gotAddrs, wantAddrs)
		}
	}
}

func BenchmarkSearch(b *testing.B) {
	for _, mode := range []MatchMode{MatchPrefix, MatchSuffix, MatchContains} {
		b.Run("i2p/"+mode.String(), func(b *testing.B) {
			c, err := I2PScheme{}.NewCandidate()
			if err != nil {
				b.Fatal(err)
			}
			s := c.(*I2PCandidate).NewSearcher([]string{"zzzzzzzzzzza"}, mode)
			b.ResetTimer()
			s.Find(0, b.N)
		})
		b.Run("torv3/"+mode.String(), func(b *testing.B) {
			c, err := NewTorV3Candidate()
			if err != nil {
				b.Fatal(err)
			}
			s := c.NewSearcher([]string{"zzzzzzzzzzad"}, mode)
			b.ResetTimer()
			for i := 0; i < b.N; i += TorV3BatchSize {
				s.Next()
			}
		})
	}
}
