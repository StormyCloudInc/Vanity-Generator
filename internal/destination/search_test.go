package destination

import (
	"crypto/sha256"
	"encoding/binary"
	"testing"
)

func BenchmarkI2PSearch(b *testing.B) {
	d, err := NewRandom()
	if err != nil {
		b.Fatal(err)
	}
	s := d.NewSearcher([]string{"zzzzzzzzzzzz"})
	b.ResetTimer()
	s.Find(0, b.N)
}

// checkHeads compares batches with hashing the whole destination, some of
// them across a change of the counter's high half or the end of its range.
func checkHeads(t *testing.T, newHash func(d *Destination) func(start uint64, out *heads)) {
	t.Helper()
	for range 5 {
		d, err := NewRandom()
		if err != nil {
			t.Fatal(err)
		}
		hash := newHash(d)
		for _, start := range []uint64{
			0, 1, batchSize, 1 << 32, 5<<48 + 7, 0x123456789abcdef0,
			1<<32 - batchSize - 1, 1<<32 - batchSize, 1<<32 - batchSize + 1, 1<<32 - 1,
			1<<64 - batchSize, 1<<64 - batchSize + 1, 1<<64 - 1,
		} {
			var got heads
			hash(start, &got)
			for i := range uint64(batchSize) {
				d.SetCounter(start + i)
				want := sha256.Sum256(d.Raw[:])
				if got.h0[i] != binary.BigEndian.Uint32(want[:]) || got.h1[i] != binary.BigEndian.Uint32(want[4:]) {
					t.Fatalf("counter %#x: got %08x%08x, want %x", start+i, got.h0[i], got.h1[i], want[:8])
				}
			}
		}
	}
}

func TestSearchHash(t *testing.T) {
	checkHeads(t, func(d *Destination) func(uint64, *heads) {
		var h searchHash
		h.init(d)
		return h.heads
	})
}

func TestStdHash(t *testing.T) {
	checkHeads(t, func(d *Destination) func(uint64, *heads) {
		var h stdHash
		h.init(d)
		return h.heads
	})
}
