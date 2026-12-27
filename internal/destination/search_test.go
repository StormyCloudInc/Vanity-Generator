package destination

import (
	"bytes"
	"crypto/sha256"
	"testing"
)

func BenchmarkI2PSearch(b *testing.B) {
	d, err := NewRandom()
	if err != nil {
		b.Fatal(err)
	}
	s := d.NewSearcher([]string{"zzzzzzzzzzzz"})
	for i := 0; i < b.N; i++ {
		s.Check(uint64(i))
	}
}

func TestSearchDigest(t *testing.T) {
	d, err := NewRandom()
	if err != nil {
		t.Fatal(err)
	}
	var h searchHash
	h.init(d)
	for _, start := range []uint64{1<<32 - 63, 0, ^uint64(0) - 71, 0x123456789abcdef0, 1} {
		for i := uint64(0); i < 259; i++ {
			counter := start + i
			d.SetCounter(counter)
			want := sha256.Sum256(d.Raw[:])
			if got := h.digest(d, counter); !bytes.Equal(got, want[:]) {
				t.Fatalf("counter %#x: got %x, want %x", counter, got, want)
			}
		}
	}
}
