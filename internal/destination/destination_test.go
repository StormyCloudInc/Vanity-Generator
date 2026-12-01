package destination

import (
	"crypto/sha256"
	"encoding/binary"
	"math/bits"
	"strings"
	"testing"
)

// The searcher must agree with hashing the whole destination.
func TestSearcherMatchesFullHash(t *testing.T) {
	d, err := NewRandom()
	if err != nil {
		t.Fatal(err)
	}
	prefixes := []string{"a", "7", "qq", "b2"}
	s := d.NewSearcher(prefixes)

	matches := 0
	for counter := uint64(0); counter < 20000; counter++ {
		got := s.Check(counter)

		addr := d.B32Address()
		want := false
		for _, p := range prefixes {
			want = want || strings.HasPrefix(addr, p)
		}
		if got != want {
			t.Fatalf("counter %d: Check = %v, address %s", counter, got, addr)
		}
		if got {
			matches++
		}
	}
	if matches == 0 {
		t.Fatal("no matches in 20000 attempts; expected about 1300")
	}
}

func TestPrefixBits(t *testing.T) {
	d, err := NewRandom()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(d.Raw[:])
	addr := d.B32Address()

	// Every prefix of the real address matches, at any length
	for n := 1; n <= len(addr); n++ {
		p := NewPrefixBits(addr[:n])
		if !p.Match(sum[:]) {
			t.Fatalf("prefix %q of %s did not match", addr[:n], addr)
		}
	}

	// Changing any one character stops it matching
	for i := 0; i < len(addr); i++ {
		other := byte('a')
		if addr[i] == 'a' {
			other = 'b'
		}
		p := NewPrefixBits(addr[:i] + string(other))
		if p.Match(sum[:]) {
			t.Fatalf("prefix with wrong character at %d matched", i)
		}
	}

	if p := NewPrefixBits("a1"); p.Match(sum[:]) || !p.never {
		t.Fatal("prefix with an invalid character should never match")
	}
}

// The GPU template must reproduce the destination hash when the last two
// blocks are compressed onto the midstate.
func TestSearchTemplate(t *testing.T) {
	d, err := NewRandom()
	if err != nil {
		t.Fatal(err)
	}
	for _, counter := range []uint64{0, 1, 0x0123456789abcdef} {
		d.SetCounter(counter)
		tmpl := d.SearchTemplate()

		// The counter is the first two message words, byte-swapped
		if tmpl[8] != bits.ReverseBytes32(uint32(counter)) || tmpl[9] != bits.ReverseBytes32(uint32(counter>>32)) {
			t.Fatalf("counter %#x not at the start of the template tail", counter)
		}

		var state [8]uint32
		copy(state[:], tmpl[:8])
		compress(&state, tmpl[8:24])
		compress(&state, tmpl[24:40])

		var got [32]byte
		for i, w := range state {
			binary.BigEndian.PutUint32(got[i*4:], w)
		}
		if want := sha256.Sum256(d.Raw[:]); got != want {
			t.Fatalf("counter %#x: template hash %x, want %x", counter, got, want)
		}
	}
}

// compress is a reference SHA-256 block function, as the GPU kernels implement it.
func compress(h *[8]uint32, block []uint32) {
	var k [64]uint32
	// Round constants: fractional parts of the cube roots of the first 64 primes
	for i, n := 0, 2; i < 64; n++ {
		prime := true
		for d := 2; d*d <= n; d++ {
			if n%d == 0 {
				prime = false
				break
			}
		}
		if prime {
			k[i] = cbrtFrac(uint64(n))
			i++
		}
	}

	var w [64]uint32
	copy(w[:], block)
	for i := 16; i < 64; i++ {
		s0 := bits.RotateLeft32(w[i-15], -7) ^ bits.RotateLeft32(w[i-15], -18) ^ (w[i-15] >> 3)
		s1 := bits.RotateLeft32(w[i-2], -17) ^ bits.RotateLeft32(w[i-2], -19) ^ (w[i-2] >> 10)
		w[i] = w[i-16] + s0 + w[i-7] + s1
	}
	a, b, c, d, e, f, g, hh := h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7]
	for i := 0; i < 64; i++ {
		s1 := bits.RotateLeft32(e, -6) ^ bits.RotateLeft32(e, -11) ^ bits.RotateLeft32(e, -25)
		t1 := hh + s1 + ((e & f) ^ (^e & g)) + k[i] + w[i]
		s0 := bits.RotateLeft32(a, -2) ^ bits.RotateLeft32(a, -13) ^ bits.RotateLeft32(a, -22)
		t2 := s0 + ((a & b) ^ (a & c) ^ (b & c))
		hh, g, f, e, d, c, b, a = g, f, e, d+t1, c, b, a, t1+t2
	}
	h[0] += a
	h[1] += b
	h[2] += c
	h[3] += d
	h[4] += e
	h[5] += f
	h[6] += g
	h[7] += hh
}

// cbrtFrac returns the first 32 fractional bits of the cube root of n.
func cbrtFrac(n uint64) uint32 {
	// Largest x with x^3 <= n * 2^96, found bit by bit; x = cbrt(n) * 2^32
	var x uint64
	for bit := 34; bit >= 0; bit-- {
		c := x | 1<<bit
		hi, lo := bits.Mul64(c, c)
		// c^3 as a 192-bit number (c < 2^35, so c^2 < 2^70 and c^3 < 2^105)
		h2, l2 := bits.Mul64(lo, c)
		h2 += hi * c
		// Compare against n << 96, i.e. high word n<<32, low word 0
		if h2 < n<<32 || (h2 == n<<32 && l2 == 0) {
			x = c
		}
	}
	return uint32(x)
}
