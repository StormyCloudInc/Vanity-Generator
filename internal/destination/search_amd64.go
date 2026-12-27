//go:build !purego

package destination

import (
	"math/bits"

	"golang.org/x/sys/cpu"
)

var (
	useAVX512 = cpu.X86.HasAVX512F
	useAVX2   = cpu.X86.HasAVX2
)

//go:noescape
func hash16(p *laneParams, nonce uint32, h0, h1 *[16]uint32)

//go:noescape
func hash8(p *laneParams, nonce uint32, h0, h1 *[8]uint32)

// searchHash hashes many counters at once with AVX-512 or AVX2, or one at a
// time on processors with neither.
type searchHash struct {
	stdHash
	tmpl   [40]uint32
	params *laneParams // for counters whose high half is hi
	hi     uint32
}

func (s *searchHash) init(d *Destination) {
	s.stdHash.init(d)
	s.tmpl = d.SearchTemplate()
}

func (s *searchHash) heads(start uint64, out *heads) {
	hi, lo := uint32(start>>32), uint32(start)
	if !useAVX512 && !useAVX2 || lo > -batchSize&(1<<32-1) {
		// The lanes share the counter's high half, so a batch in which it
		// changes is left to the standard library too
		s.stdHash.heads(start, out)
		return
	}
	if s.params == nil || s.hi != hi {
		s.params, s.hi = newLaneParams(&s.tmpl, hi), hi
	}
	if useAVX512 {
		for i := 0; i < batchSize; i += 16 {
			hash16(s.params, lo+uint32(i), (*[16]uint32)(out.h0[i:]), (*[16]uint32)(out.h1[i:]))
		}
		return
	}
	for i := 0; i < batchSize; i += 8 {
		hash8(s.params, lo+uint32(i), (*[8]uint32)(out.h0[i:]), (*[8]uint32)(out.h1[i:]))
	}
}

// laneParams is everything about the last two blocks that is the same for all
// counters with one high half. That half is word 6 of the first block; the low
// half, the nonce, is word 7. The assembly relies on this layout.
type laneParams struct {
	state [8]uint32  // state entering round 8, less the nonce
	kw    [14]uint32 // round constant plus schedule word, rounds 8-21
	fixed [16]uint32 // schedule words 22-37 without the terms that depend on the nonce
	mid   [8]uint32  // state entering the first block
	k     [64]uint32 // round constants
	last  [64]uint32 // round constant plus schedule word of the last block
}

func newLaneParams(tmpl *[40]uint32, hi uint32) *laneParams {
	p := &laneParams{k: k256}
	copy(p.mid[:], tmpl[:8])

	var w [22]uint32
	copy(w[:16], tmpl[8:24])
	w[6], w[7] = hi, 0 // the nonce first matters in word 22
	for t := 16; t < 22; t++ {
		w[t] = sigma1(w[t-2]) + w[t-7] + sigma0(w[t-15]) + w[t-16]
	}

	// The nonce only adds to the two words that round 7 produces
	a, b, c, d, e, f, g, h := p.mid[0], p.mid[1], p.mid[2], p.mid[3], p.mid[4], p.mid[5], p.mid[6], p.mid[7]
	for t := 0; t < 8; t++ {
		t1 := h + (bits.RotateLeft32(e, -6) ^ bits.RotateLeft32(e, -11) ^ bits.RotateLeft32(e, -25)) + (g ^ e&(f^g)) + k256[t] + w[t]
		t2 := (bits.RotateLeft32(a, -2) ^ bits.RotateLeft32(a, -13) ^ bits.RotateLeft32(a, -22)) + (a&b | c&(a|b))
		a, b, c, d, e, f, g, h = t1+t2, a, b, c, d+t1, e, f, g
	}
	p.state = [8]uint32{a, b, c, d, e, f, g, h}
	for t := 8; t < 22; t++ {
		p.kw[t-8] = k256[t] + w[t]
	}

	// Word t is sigma1(t-2) + word t-7 + sigma0(t-15) + word t-16. Words 7
	// and 22 on depend on the nonce, and their terms are left to the lanes.
	for t := 22; t < 38; t++ {
		var sum uint32
		if t-2 < 22 {
			sum += sigma1(w[t-2])
		}
		if t-7 < 22 {
			sum += w[t-7]
		}
		if t-15 != 7 && t-15 < 22 {
			sum += sigma0(w[t-15])
		}
		if t-16 != 7 {
			sum += w[t-16]
		}
		p.fixed[t-22] = sum
	}

	var last [64]uint32
	copy(last[:16], tmpl[24:])
	for t := 16; t < 64; t++ {
		last[t] = sigma1(last[t-2]) + last[t-7] + sigma0(last[t-15]) + last[t-16]
	}
	for t := range last {
		p.last[t] = k256[t] + last[t]
	}
	return p
}

func sigma0(x uint32) uint32 {
	return bits.RotateLeft32(x, -7) ^ bits.RotateLeft32(x, -18) ^ x>>3
}

func sigma1(x uint32) uint32 {
	return bits.RotateLeft32(x, -17) ^ bits.RotateLeft32(x, -19) ^ x>>10
}

var k256 = [64]uint32{
	0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
	0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
	0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
	0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
	0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
	0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
	0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
	0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
}
