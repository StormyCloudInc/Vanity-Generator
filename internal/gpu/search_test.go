package gpu

import (
	"crypto/sha256"
	"encoding/binary"
	"maps"
	"math/rand"
	"slices"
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
		s, err := newSearch(tmpl, []string{""})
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
		s, err := newSearch(tmpl, []string{tc.prefix})
		if err != nil {
			t.Fatal(err)
		}
		p := s.params[paramTarget:]
		want, mask := [2]uint32{p[0], p[2]}, [2]uint32{p[1], p[3]}
		if want != tc.want || mask != tc.mask {
			t.Errorf("prefix %q: want/mask %08x/%08x, expected %08x/%08x", tc.prefix, want, mask, tc.want, tc.mask)
		}
	}
	if _, err := newSearch(tmpl, []string{"a1"}); err == nil {
		t.Error("prefix with an invalid character was accepted")
	}
	if _, err := newSearch(tmpl, nil); err == nil {
		t.Error("a search without a prefix was accepted")
	}
}

func TestTargets(t *testing.T) {
	// Shortest first, without repeats and without what a shorter prefix covers
	targets, err := newTargets([]string{"storm", "ab", "abc", "storm", "cd", "stor7"})
	if err != nil {
		t.Fatal(err)
	}
	var want []target
	for _, prefix := range []string{"ab", "cd", "storm", "stor7"} {
		tg, _ := newTarget(prefix)
		want = append(want, tg)
	}
	if !slices.Equal(targets, want) {
		t.Errorf("targets %08x, expected %08x", targets, want)
	}

	// Past 64 bits two prefixes can look the same
	long := strings.Repeat("a", 13)
	if targets, _ := newTargets([]string{long + "b", long + "c"}); len(targets) != 1 {
		t.Errorf("%d targets for prefixes with the same first 64 bits", len(targets))
	}

	// The shortest are kept when there are too many
	var many []string
	for _, c := range b32Alphabet {
		many = append(many, "aaa"+string(c), "bb"+string(c))
	}
	targets, _ = newTargets(many)
	if len(targets) != maxTargets || targets[maxTargets-1].bits() != 15 {
		t.Errorf("%d targets, the last of %d bits", len(targets), targets[len(targets)-1].bits())
	}
}

// b32 returns the first n characters of the address with the given hash.
func b32(h [32]byte, n int) string {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		bit := i * 5
		v := (uint16(h[bit/8])<<8 | uint16(h[bit/8+1])) >> (11 - bit%8) & 31
		sb.WriteByte(b32Alphabet[v])
	}
	return sb.String()
}

// The GPU must report a match in a batch exactly when one exists, and the
// counter it reports must be a real match.
func TestGPUMatchesCPU(t *testing.T) {
	if !Available() {
		t.Skip("no GPU device")
	}
	rng := rand.New(rand.NewSource(2))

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
		w, err := NewWorker(WorkerConfig{Template: tmpl, Prefixes: []string{prefix}})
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
			if len(res.Matches) > 1 || (len(res.Matches) == 1) != want {
				t.Fatalf("prefix %q, batch at %#x: GPU matches %#x, CPU found = %v", prefix, counter, res.Matches, want)
			}
			for _, match := range res.Matches {
				found++
				if match < counter || match >= counter+res.Checked {
					t.Fatalf("prefix %q: match %#x outside batch at %#x", prefix, match, counter)
				}
				if got := b32(hash(match), len(prefix)); got != prefix {
					t.Fatalf("prefix %q: GPU match %#x has address %s", prefix, match, got)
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

// With several prefixes the GPU must report a match for each one that has a
// match in the batch, however many matches the others have.
func TestGPUSeveralPrefixes(t *testing.T) {
	if !Available() {
		t.Skip("no GPU device")
	}
	rng := rand.New(rand.NewSource(4))

	// A batch has about 64 matches of "zz" and 2 of "qqq"
	const batchSize, rounds = 1 << 16, 8
	const rareAt = uint64(5<<32 + 3*batchSize + 0x123)

	for i := 0; i < rounds; i++ {
		tmpl, hash := randomTemplate(rng)
		rare := b32(hash(rareAt), 7)
		prefixes := []string{"zz", rare, "qqq", "zzz"} // the GPU leaves "zzz" to "zz"
		w, err := NewWorker(WorkerConfig{Template: tmpl, Prefixes: prefixes})
		if err != nil {
			t.Fatal(err)
		}
		w.size, w.fixedSize = batchSize, true

		// The batch before the rare match, then the one that has it
		for counter := rareAt&^(batchSize-1) - batchSize; counter < rareAt; counter += batchSize {
			res, err := w.RunBatch(counter)
			if err != nil {
				t.Fatal(err)
			}
			want := make(map[string]bool)
			for c := counter; c < counter+res.Checked; c++ {
				addr := b32(hash(c), 7)
				for _, p := range prefixes[:3] {
					if strings.HasPrefix(addr, p) {
						want[p] = true
					}
				}
			}
			got := make(map[string]bool)
			for _, match := range res.Matches {
				if match < counter || match >= counter+res.Checked {
					t.Fatalf("match %#x outside batch at %#x", match, counter)
				}
				addr := b32(hash(match), 7)
				i := slices.IndexFunc(prefixes, func(p string) bool { return strings.HasPrefix(addr, p) })
				if i < 0 || got[prefixes[i]] {
					t.Fatalf("batch at %#x: match %#x has address %s, among matches %#x", counter, match, addr, res.Matches)
				}
				got[prefixes[i]] = true
			}
			if !maps.Equal(got, want) {
				t.Fatalf("batch at %#x: GPU matched %v, CPU matched %v", counter, got, want)
			}
			if rareAt < counter+res.Checked && !slices.Contains(res.Matches, rareAt) {
				t.Fatalf("batch at %#x: matches %#x without the rare one at %#x", counter, res.Matches, rareAt)
			}
		}
		w.Close()
	}
}

// Run with -run GPUSpeed -v to print the search speed of the default device.
func TestGPUSpeed(t *testing.T) {
	if !Available() || !testing.Verbose() {
		t.Skip("needs a GPU device and -v")
	}
	tmpl, _ := randomTemplate(rand.New(rand.NewSource(3)))
	w, err := NewWorker(WorkerConfig{Template: tmpl, Prefixes: []string{"zzzzzzzzzzzz"}})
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

// Check every filter bit, including partial prefixes, shared buckets and
// the final bit of the final word.
func TestPrefixFilter(t *testing.T) {
	prefixes := []string{"a", "bc", "defghi", "defj", "777"}
	for _, c := range b32Alphabet[:maxTargets-len(prefixes)] {
		prefixes = append(prefixes, "z"+string(c)+"xyz")
	}
	s, err := newSearch([40]uint32{}, prefixes)
	if err != nil {
		t.Fatal(err)
	}
	for key := 0; key < 1<<15; key++ {
		head := string([]byte{b32Alphabet[key>>10], b32Alphabet[(key>>5)&31], b32Alphabet[key&31]})
		want := slices.ContainsFunc(prefixes, func(p string) bool {
			return strings.HasPrefix(p, head) || strings.HasPrefix(head, p)
		})
		got := s.params[paramFilter+key/32]&(1<<(key%32)) != 0
		if got != want {
			t.Fatalf("filter for %q = %t, want %t", head, got, want)
		}
	}
}

// Plant a match for every output slot, including the first and last
// counters of a batch ending at the low-word wrap.
func TestGPUFullPrefixList(t *testing.T) {
	if !Available() {
		t.Skip("no GPU device")
	}
	tmpl, hash := randomTemplate(rand.New(rand.NewSource(5)))
	const count = 1 << 16
	const start = 1<<32 - count
	var prefixes []string
	var want []uint64
	for i := 0; i < maxTargets; i++ {
		c := uint64(start) + uint64(i*(count-1)/(maxTargets-1))
		prefixes = append(prefixes, b32(hash(c), 12))
		want = append(want, c)
	}
	w, err := NewWorker(WorkerConfig{Template: tmpl, Prefixes: prefixes})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.size = count
	res, err := w.RunBatch(start)
	if err != nil {
		t.Fatal(err)
	}
	if res.Checked != count || !slices.Equal(res.Matches, want) {
		t.Fatalf("checked %d, matches %x, want %x", res.Checked, res.Matches, want)
	}
}
