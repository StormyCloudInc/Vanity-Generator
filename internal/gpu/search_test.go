package gpu

import (
	"crypto/sha256"
	"encoding/binary"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// randomTemplate builds a search template the way destination.SearchTemplate
// does, from random bytes, and returns a function giving the real hash for a
// counter.
func randomTemplate(rng *rand.Rand) ([40]uint32, func(counter uint64) [32]byte) {
	const size, tail, counterAt = 391, 320, 344
	raw := make([]byte, size)
	rng.Read(raw)

	var tmpl [40]uint32
	h := sha256.New()
	h.Write(raw[:tail])
	state, _ := h.(interface{ MarshalBinary() ([]byte, error) }).MarshalBinary()
	for i := 0; i < 8; i++ {
		tmpl[i] = binary.BigEndian.Uint32(state[4+i*4:])
	}
	var padded [128]byte
	n := copy(padded[:], raw[tail:])
	padded[n] = 0x80
	binary.BigEndian.PutUint64(padded[120:], size*8)
	for i := 0; i < 32; i++ {
		tmpl[8+i] = binary.BigEndian.Uint32(padded[i*4:])
	}

	return tmpl, func(counter uint64) [32]byte {
		binary.BigEndian.PutUint64(raw[counterAt:], counter)
		return sha256.Sum256(raw)
	}
}

// emulate computes the leading two hash words the way the kernel does, from
// the same parameters.
func (s *search) emulate(p *[paramsLength]uint32, n uint32) (uint32, uint32) {
	var st [8]uint32
	copy(st[:], p[paramState:paramState+8])
	st[0] += n
	st[4] += n

	var w, kw [64]uint32
	copy(kw[8:21], p[paramKW:])
	kw[21] = p[paramKW21]
	w[22] = p[paramW22] + smallSigma0(n)
	w[23] = p[paramW23] + n
	for t := 24; t <= 27; t++ {
		w[t] = smallSigma1(w[t-2]) + p[paramW24+t-24]
	}
	w[28] = smallSigma1(w[26]) + p[paramW28]
	for t := 29; t <= 35; t++ {
		w[t] = smallSigma1(w[t-2]) + w[t-7] + p[paramW29+t-29]
	}
	w[36] = smallSigma1(w[34]) + w[29] + p[paramW36]
	w[37] = smallSigma1(w[35]) + w[30] + smallSigma0(w[22]) + p[paramW37]
	for t := 38; t < 64; t++ {
		w[t] = smallSigma1(w[t-2]) + w[t-7] + smallSigma0(w[t-15]) + w[t-16]
	}
	for t := 22; t < 64; t++ {
		kw[t] = k256[t] + w[t]
	}
	for t := 8; t < 64; t++ {
		round(&st, kw[t])
	}

	var w2 [64]uint32
	copy(w2[:16], s.last[:])
	for t := 16; t < 64; t++ {
		w2[t] = smallSigma1(w2[t-2]) + w2[t-7] + smallSigma0(w2[t-15]) + w2[t-16]
	}
	for i := range st {
		st[i] += p[paramMid+i]
	}
	out := st
	for t := 0; t < 64; t++ {
		round(&out, k256[t]+w2[t])
	}
	return st[0] + out[0], st[1] + out[1]
}

// The precomputed constants must lead to the real SHA-256 of the destination.
func TestPrecomputeMatchesSHA256(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 20; i++ {
		tmpl, hash := randomTemplate(rng)
		s, err := newSearch(tmpl, "")
		if err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 50; j++ {
			counter := rng.Uint64()
			p := s.batchParams(uint32(counter >> 32))
			h0, h1 := s.emulate(&p, uint32(counter))
			want := hash(counter)
			if h0 != binary.BigEndian.Uint32(want[:]) || h1 != binary.BigEndian.Uint32(want[4:]) {
				t.Fatalf("counter %#x: got %08x%08x, want %x", counter, h0, h1, want[:8])
			}
		}
	}
}

func TestPrefixTarget(t *testing.T) {
	var tmpl [40]uint32
	for _, tc := range []struct {
		prefix     string
		want, mask [2]uint32
	}{
		{"", [2]uint32{}, [2]uint32{}},
		{"a", [2]uint32{}, [2]uint32{0xf8000000, 0}},
		{"7", [2]uint32{0xf8000000, 0}, [2]uint32{0xf8000000, 0}},
		{"b7", [2]uint32{0x0fc00000, 0}, [2]uint32{0xffc00000, 0}},
		{"7777777", [2]uint32{0xffffffff, 0xe0000000}, [2]uint32{0xffffffff, 0xe0000000}},
		{strings.Repeat("7", 20), [2]uint32{0xffffffff, 0xffffffff}, [2]uint32{0xffffffff, 0xffffffff}},
	} {
		s, err := newSearch(tmpl, tc.prefix)
		if err != nil {
			t.Fatal(err)
		}
		p := s.params[paramTarget:]
		want, mask := [2]uint32{p[0], p[2]}, [2]uint32{p[1], p[3]}
		if want != tc.want || mask != tc.mask {
			t.Errorf("prefix %q: want/mask %08x/%08x, expected %08x/%08x", tc.prefix, want, mask, tc.want, tc.mask)
		}
	}
	if _, err := newSearch(tmpl, "a1"); err == nil {
		t.Error("prefix with an invalid character was accepted")
	}
}

// The GPU must report a match in a batch exactly when one exists, and the
// counter it reports must be a real match.
func TestGPUMatchesCPU(t *testing.T) {
	if !Available() {
		t.Skip("no GPU device")
	}
	rng := rand.New(rand.NewSource(2))
	b32 := func(h [32]byte, n int) string {
		var sb strings.Builder
		for i := 0; i < n; i++ {
			bit := i * 5
			v := (uint16(h[bit/8])<<8 | uint16(h[bit/8+1])) >> (11 - bit%8) & 31
			sb.WriteByte(b32Alphabet[v])
		}
		return sb.String()
	}

	// Small batches straddling a change of the counter's high half
	const batchSize, batches = 512, 40
	const first = uint64(1<<32 - batches/2*batchSize)

	// Seven characters reach into the second hash word
	for _, prefix := range []string{"q", "zz", "abc", "aaaaaaa"} {
		tmpl, hash := randomTemplate(rng)
		if len(prefix) > 2 {
			// Too rare to stumble on, so aim at a known hash
			prefix = b32(hash(1<<32+0x123), len(prefix))
		}
		w, err := NewWorker(WorkerConfig{Template: tmpl, Prefix: prefix})
		if err != nil {
			t.Fatal(err)
		}
		w.size, w.fixedSize = batchSize, true

		counter := first
		found := 0
		for batch := 0; batch < batches; batch++ {
			res, err := w.RunBatch(counter)
			if err != nil {
				t.Fatal(err)
			}
			want := false
			for c := counter; c < counter+res.Checked; c++ {
				want = want || b32(hash(c), len(prefix)) == prefix
			}
			if res.Found != want {
				t.Fatalf("prefix %q, batch at %#x: GPU found = %v, CPU found = %v", prefix, counter, res.Found, want)
			}
			if res.Found {
				found++
				if res.MatchCounter < counter || res.MatchCounter >= counter+res.Checked {
					t.Fatalf("prefix %q: match %#x outside batch at %#x", prefix, res.MatchCounter, counter)
				}
				if got := b32(hash(res.MatchCounter), len(prefix)); got != prefix {
					t.Fatalf("prefix %q: GPU match %#x has address %s", prefix, res.MatchCounter, got)
				}
			}
			counter += res.Checked
		}
		w.Close()
		if found == 0 {
			t.Errorf("prefix %q: no batch had a match", prefix)
		}
	}
}

// Run with -run GPUSpeed -v to print the search speed of the default device.
func TestGPUSpeed(t *testing.T) {
	if !Available() || !testing.Verbose() {
		t.Skip("needs a GPU device and -v")
	}
	tmpl, _ := randomTemplate(rand.New(rand.NewSource(3)))
	w, err := NewWorker(WorkerConfig{Template: tmpl, Prefix: "zzzzzzzzzzzz"})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	var counter, checked uint64
	var start time.Time
	for begin := time.Now(); time.Since(begin) < 5*time.Second; {
		res, err := w.RunBatch(counter)
		if err != nil {
			t.Fatal(err)
		}
		counter += res.Checked
		// Leave out the first second, while the batch size settles
		if start.IsZero() && time.Since(begin) > time.Second {
			start = time.Now()
		} else if !start.IsZero() {
			checked += res.Checked
		}
	}
	t.Logf("%.1f M hashes/sec, batch size 2^%d", float64(checked)/time.Since(start).Seconds()/1e6, bitLen(w.size)-1)
}

func bitLen(n uint64) int {
	l := 0
	for ; n > 0; n >>= 1 {
		l++
	}
	return l
}
