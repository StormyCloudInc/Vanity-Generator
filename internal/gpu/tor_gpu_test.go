package gpu

import (
	"math/big"
	"slices"
	"strings"
	"testing"

	"filippo.io/edwards25519"
)

// The limbs of a field element must add up to its value modulo 2^255-19.
func TestFeFromBytes(t *testing.T) {
	p := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(19))
	point := edwards25519.NewGeneratorPoint()
	for range 200 {
		X, Y, Z, T := point.ExtendedCoordinates()
		for _, b := range [][]byte{X.Bytes(), Y.Bytes(), Z.Bytes(), T.Bytes()} {
			got := new(big.Int)
			for i, limb := range feFromBytes(b) {
				// Limb i has the weight 2^ceil(25.5*i)
				got.Add(got, new(big.Int).Lsh(big.NewInt(int64(limb)), uint(51*i+1)/2))
				if limb < -1<<25 || limb > 1<<25 {
					t.Fatalf("limb %d of %x is %d, more than 26 bits", i, b, limb)
				}
			}
			le := slices.Clone(b)
			slices.Reverse(le)
			if want := new(big.Int).SetBytes(le); got.Mod(got, p).Cmp(want) != 0 {
				t.Fatalf("limbs of %x add up to %x", b, got)
			}
		}
		point.Add(point, point).Add(point, edwards25519.NewGeneratorPoint())
	}
}

func TestTorPrefixMasks(t *testing.T) {
	// "b7" is 00001 11111, and a prefix past 49 characters is cut there
	want, mask, words, err := torPrefixMasks([]string{"b7", strings.Repeat("7", 56)})
	if err != nil {
		t.Fatal(err)
	}
	if want[0] != 0x0fc00000 || mask[0] != 0xffc00000 || words[0] != 1 {
		t.Errorf("b7: want %08x, mask %08x, %d words", want[0], mask[0], words[0])
	}
	if len(want) != 16 || len(mask) != 16 || words[1] != 8 || mask[14] != 0xffffffff || mask[15] != 0xfffff800 {
		t.Errorf("56 characters: mask %08x, %d words", mask[8:], words[1])
	}
	if _, _, _, err := torPrefixMasks(nil); err == nil {
		t.Error("a search without a prefix was accepted")
	}
	if _, _, _, err := torPrefixMasks([]string{"ab", "a1"}); err == nil {
		t.Error("prefix with an invalid character was accepted")
	}
}
