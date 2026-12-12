package gpu

import (
	"crypto/sha256"
	"encoding/binary"
	"testing"

	"github.com/go-i2p/i2p-vanitygen/internal/destination"
)

func TestPrecomputeBlock2KWAndCompilePrefixMasks(t *testing.T) {
	d, err := destination.NewRandom()
	if err != nil {
		t.Fatal(err)
	}
	d.SetCounter(42)
	tmpl := d.SearchTemplate()
	kw := PrecomputeBlock2KW(tmpl)
	if kw == ([64]uint32{}) {
		t.Fatal("PrecomputeBlock2KW returned all zeros")
	}

	addr := d.B32Address()
	sum := sha256.Sum256(d.Raw[:])
	var h [8]uint32
	for i := 0; i < 8; i++ {
		h[i] = binary.BigEndian.Uint32(sum[i*4 : i*4+4])
	}

	want, mask, words := CompilePrefixMasks([]string{"zzzzz", addr[:7]})
	if len(words) != 2 {
		t.Fatalf("expected 2 compiled prefixes, got %d", len(words))
	}

	// Prefix 1 ("zzzzz") should not match unless addr starts with zzzzz; prefix 2 (addr[:7]) must match
	matched := false
	for p := 0; p < len(words); p++ {
		off := p * 8
		ok := true
		for k := uint32(0); k < words[p]; k++ {
			if (h[k] & mask[off+int(k)]) != want[off+int(k)] {
				ok = false
				break
			}
		}
		if p == 1 && !ok {
			t.Fatalf("compiled mask for %q failed to match hash of %s", addr[:7], addr)
		}
		if ok {
			matched = true
		}
	}
	if !matched {
		t.Fatal("expected at least one prefix mask match")
	}
}
