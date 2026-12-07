package gpu

import (
	"fmt"
	"math/bits"
	"strings"
)

// The GPU search hashes the last two SHA-256 blocks of an I2P destination for
// every counter value. Most of that work does not depend on the counter, so it
// is done here once and handed to the kernel as constants:
//
//   - The counter is words 6 and 7 of the first block. A dispatch only varies
//     word 7 (the nonce), so rounds 0-6 are run here and round 7 is reduced to
//     an addition.
//   - Message schedule words 16-21 of the first block do not involve the
//     nonce, and words 22-37 only partly do; the fixed parts are summed here.
//   - The last block is the same for every counter, so its whole message
//     schedule is expanded here and merged with the round constants.
//
// The last block is also the same for every destination of one key type, so
// its constants are written into the kernel source and that source stays the
// same from search to search. Everything else goes into the parameter buffer
// passed with every dispatch.

const b32Alphabet = "abcdefghijklmnopqrstuvwxyz234567"

// hashesPerThread is how many consecutive nonces one kernel thread checks.
// Starting a thread costs about as much as a hash on some GPUs, so each one
// is given a run of them. A power of two.
const hashesPerThread = 64

// Layout of the parameter buffer, in 32-bit words. The first group follows
// the counter's high half; the rest holds for the whole search.
const (
	paramState = 0  // 8 words: state entering round 8, less the nonce
	paramKW21  = 8  // round constant plus schedule word 21
	paramW22   = 9  // schedule word 22 without its nonce term
	paramW23   = 10 // schedule word 23 without its nonce term
	paramW28   = 11 // fixed part of schedule word 28
	paramW36   = 12 // fixed part of schedule word 36
	paramW37   = 13 // fixed part of schedule word 37
	paramNonce = 14 // nonce of the first thread

	paramMid    = 16 // 8 words: state entering the first block
	paramKW     = 24 // 13 words: round constant plus schedule word, rounds 8-20
	paramW24    = 37 // 4 words: fixed parts of schedule words 24-27
	paramW29    = 41 // 7 words: fixed parts of schedule words 29-35
	paramTarget = 48 // 4 words: wanted bits and mask for hash word 0, then word 1

	paramsLength = 52
)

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

func bigSigma0(x uint32) uint32 {
	return bits.RotateLeft32(x, -2) ^ bits.RotateLeft32(x, -13) ^ bits.RotateLeft32(x, -22)
}

func bigSigma1(x uint32) uint32 {
	return bits.RotateLeft32(x, -6) ^ bits.RotateLeft32(x, -11) ^ bits.RotateLeft32(x, -25)
}

func smallSigma0(x uint32) uint32 {
	return bits.RotateLeft32(x, -7) ^ bits.RotateLeft32(x, -18) ^ (x >> 3)
}

func smallSigma1(x uint32) uint32 {
	return bits.RotateLeft32(x, -17) ^ bits.RotateLeft32(x, -19) ^ (x >> 10)
}

func ch(x, y, z uint32) uint32  { return z ^ (x & (y ^ z)) }
func maj(x, y, z uint32) uint32 { return (x & y) | (z & (x | y)) }

// round applies one SHA-256 round to st, where kw is the round constant plus
// the message schedule word.
func round(st *[8]uint32, kw uint32) {
	t1 := st[7] + bigSigma1(st[4]) + ch(st[4], st[5], st[6]) + kw
	t2 := bigSigma0(st[0]) + maj(st[0], st[1], st[2])
	copy(st[1:], st[:7])
	st[0] = t1 + t2
	st[4] += t1
}

// search holds everything about a GPU search that does not change with the counter.
type search struct {
	w      [21]uint32           // schedule of the first block up to word 20; words 6 and 7 are the counter
	pre    [8]uint32            // state after rounds 0-5 of the first block
	params [paramsLength]uint32 // parameter buffer with the search-wide part filled in
	last   [16]uint32           // the last block
}

// newSearch prepares a search from a destination template (see
// destination.SearchTemplate) and a lowercase base32 prefix.
func newSearch(tmpl [40]uint32, prefix string) (*search, error) {
	s := &search{}
	p, w := &s.params, &s.w
	copy(p[paramMid:paramMid+8], tmpl[:8])
	copy(s.last[:], tmpl[24:40])

	copy(w[:16], tmpl[8:24])
	w[6], w[7] = 0, 0
	for t := 16; t <= 20; t++ {
		w[t] = smallSigma1(w[t-2]) + w[t-7] + smallSigma0(w[t-15]) + w[t-16]
	}

	copy(s.pre[:], tmpl[:8])
	for t := 0; t < 6; t++ {
		round(&s.pre, k256[t]+w[t])
	}

	for t := 8; t <= 20; t++ {
		p[paramKW+t-8] = k256[t] + w[t]
	}
	for t := 24; t <= 27; t++ {
		p[paramW24+t-24] = w[t-7] + smallSigma0(w[t-15]) + w[t-16]
	}
	for t := 29; t <= 35; t++ {
		p[paramW29+t-29] = smallSigma0(w[t-15]) + w[t-16]
	}

	// Each character is 5 bits of the hash, most significant first. Anything
	// past 64 bits is left for the caller to check.
	for i := 0; i < len(prefix); i++ {
		v := strings.IndexByte(b32Alphabet, prefix[i])
		if v < 0 {
			return nil, fmt.Errorf("invalid prefix character %q", prefix[i])
		}
		for b := 0; b < 5; b++ {
			bit := i*5 + b
			if bit >= 64 {
				break
			}
			word := paramTarget + bit/32*2
			p[word+1] |= 1 << (31 - bit%32)
			if v>>(4-b)&1 != 0 {
				p[word] |= 1 << (31 - bit%32)
			}
		}
	}
	return s, nil
}

// batchParams returns the kernel parameters for counters whose high half is
// hi. The caller sets the starting nonce.
func (s *search) batchParams(hi uint32) [paramsLength]uint32 {
	p := s.params
	w := &s.w

	// Round 6 takes the counter's high half. Round 7 takes the nonce, which
	// only adds to the two words the round produces.
	st := s.pre
	round(&st, k256[6]+hi)
	t1 := st[7] + bigSigma1(st[4]) + ch(st[4], st[5], st[6]) + k256[7]
	t2 := bigSigma0(st[0]) + maj(st[0], st[1], st[2])
	p[paramState+0] = t1 + t2
	p[paramState+1] = st[0]
	p[paramState+2] = st[1]
	p[paramState+3] = st[2]
	p[paramState+4] = st[3] + t1
	p[paramState+5] = st[4]
	p[paramState+6] = st[5]
	p[paramState+7] = st[6]

	w21 := smallSigma1(w[19]) + w[14] + smallSigma0(hi) + w[5]
	p[paramKW21] = k256[21] + w21
	p[paramW22] = smallSigma1(w[20]) + w[15] + hi
	p[paramW23] = smallSigma1(w21) + w[16] + smallSigma0(w[8])
	p[paramW28] = w21 + smallSigma0(w[13]) + w[12]
	p[paramW36] = smallSigma0(w21) + w[20]
	p[paramW37] = w21
	return p
}

// kernelBody returns the body of the search kernel for destinations ending in
// the given last block, in the C subset shared by OpenCL C and the Metal
// Shading Language. It expects `p` (the parameter buffer), `out` (two words:
// found flag, matching nonce) and `gid` (thread index) in scope, and the
// macros S0, S1, G0, G1, CH and MAJ. Thread gid checks hashesPerThread nonces
// starting at p[paramNonce] + gid*hashesPerThread.
func kernelBody(last [16]uint32) string {
	var b strings.Builder

	// Read each parameter once, ahead of the loop
	used := make(map[int]bool)
	param := func(i int) string {
		used[i] = true
		return fmt.Sprintf("q%d", i)
	}
	var loop strings.Builder

	// The eight working variables swap roles every round instead of moving
	vars := [8]string{"a", "b", "c", "d", "e", "f", "g", "h"}
	emitRound := func(t int, kw string) {
		v := func(role int) string { return vars[(role-t%8+8)%8] }
		fmt.Fprintf(&loop, "        %s += S1(%s) + CH(%s, %s, %s) + %s; %s += %s; %s += S0(%s) + MAJ(%s, %s, %s);\n",
			v(7), v(4), v(4), v(5), v(6), kw, v(3), v(7), v(7), v(0), v(0), v(1), v(2))
	}

	// First block, entered at round 8
	fmt.Fprintf(&loop, "        uint a = %s + n, b = %s, c = %s, d = %s;\n",
		param(paramState), param(paramState+1), param(paramState+2), param(paramState+3))
	fmt.Fprintf(&loop, "        uint e = %s + n, f = %s, g = %s, h = %s;\n",
		param(paramState+4), param(paramState+5), param(paramState+6), param(paramState+7))
	for t := 8; t < 64; t++ {
		switch {
		case t <= 20:
			emitRound(t, param(paramKW+t-8))
			continue
		case t == 21:
			emitRound(t, param(paramKW21))
			continue
		case t == 22:
			fmt.Fprintf(&loop, "        uint w22 = %s + G0(n);\n", param(paramW22))
		case t == 23:
			fmt.Fprintf(&loop, "        uint w23 = %s + n;\n", param(paramW23))
		case t <= 27:
			fmt.Fprintf(&loop, "        uint w%d = G1(w%d) + %s;\n", t, t-2, param(paramW24+t-24))
		case t == 28:
			fmt.Fprintf(&loop, "        uint w28 = G1(w26) + %s;\n", param(paramW28))
		case t <= 35:
			fmt.Fprintf(&loop, "        uint w%d = G1(w%d) + w%d + %s;\n", t, t-2, t-7, param(paramW29+t-29))
		case t == 36:
			fmt.Fprintf(&loop, "        uint w36 = G1(w34) + w29 + %s;\n", param(paramW36))
		case t == 37:
			fmt.Fprintf(&loop, "        uint w37 = G1(w35) + w30 + G0(w22) + %s;\n", param(paramW37))
		default:
			fmt.Fprintf(&loop, "        uint w%d = G1(w%d) + w%d + G0(w%d) + w%d;\n", t, t-2, t-7, t-15, t-16)
		}
		emitRound(t, fmt.Sprintf("0x%08xu + w%d", k256[t], t))
	}

	// Last block: its message is fixed, so every round takes a literal
	for i, v := range vars {
		fmt.Fprintf(&loop, "        uint s%d = %s + %s; %s = s%d;\n", i, param(paramMid+i), v, v, i)
	}
	var w2 [64]uint32
	copy(w2[:16], last[:])
	for t := 16; t < 64; t++ {
		w2[t] = smallSigma1(w2[t-2]) + w2[t-7] + smallSigma0(w2[t-15]) + w2[t-16]
	}
	for t := 0; t < 64; t++ {
		emitRound(t, fmt.Sprintf("0x%08xu", k256[t]+w2[t]))
	}

	// Only the two leading hash words are compared
	fmt.Fprintf(&loop, "        if (((((s0 + a) ^ %s) & %s) | (((s1 + b) ^ %s) & %s)) == 0u) { out[0] = 1u; out[1] = n; }\n",
		param(paramTarget), param(paramTarget+1), param(paramTarget+2), param(paramTarget+3))

	for i := 0; i < paramsLength; i++ {
		if used[i] {
			fmt.Fprintf(&b, "    const uint q%d = p[%d];\n", i, i)
		}
	}
	fmt.Fprintf(&b, "    const uint first = p[%d] + gid * %du;\n", paramNonce, hashesPerThread)
	fmt.Fprintf(&b, "    for (uint i = 0u; i < %du; i++) {\n", hashesPerThread)
	b.WriteString("        uint n = first + i;\n")
	b.WriteString(loop.String())
	b.WriteString("    }\n")
	return b.String()
}
