package gpu

import (
	"encoding/binary"
	"filippo.io/edwards25519"
	"filippo.io/edwards25519/field"
)

// TorWorkerConfig configures a GPU Tor v3 vanity search worker.
type TorWorkerConfig struct {
	DeviceIndex int
	StartPoint  *edwards25519.Point // starting public key point P0
	Prefixes    []string            // lowercase patterns to match
	Contains    bool                // false = prefix mode, true = contains mode
}

// TorBatchResult holds the outcome of one Tor v3 GPU batch.
type TorBatchResult struct {
	Found       bool
	MatchOffset uint64 // scalar offset from StartPoint (reconstruct via AdvanceBy)
	Checked     uint64
}

// TorWorker represents an active Tor v3 GPU compute session.
type TorWorker struct {
	impl torWorkerImpl
}

func (w *TorWorker) RunBatch() (TorBatchResult, error) { return w.impl.runBatch() }
func (w *TorWorker) Close()                            { w.impl.close() }

type torWorkerImpl interface {
	runBatch() (TorBatchResult, error)
	close()
}

// FeFromBytes converts a 32-byte little-endian field element into ref10's
// 10-limb radix-2^25.5 signed representation.
func FeFromBytes(s []byte) [10]int32 {
	load4 := func(in []byte) int64 { return int64(binary.LittleEndian.Uint32(in)) }
	load3 := func(in []byte) int64 {
		return int64(in[0]) | (int64(in[1]) << 8) | (int64(in[2]) << 16)
	}
	h0 := load4(s[0:4])
	h1 := load3(s[4:7]) << 6
	h2 := load3(s[7:10]) << 5
	h3 := load3(s[10:13]) << 3
	h4 := load3(s[13:16]) << 2
	h5 := load4(s[16:20])
	h6 := load3(s[20:23]) << 7
	h7 := load3(s[23:26]) << 5
	h8 := load3(s[26:29]) << 4
	h9 := (load3(s[29:32]) & 0x7fffff) << 2

	carry0 := (h0 + (1 << 25)) >> 26
	h1 += carry0
	h0 -= carry0 << 26
	carry4 := (h4 + (1 << 25)) >> 26
	h5 += carry4
	h4 -= carry4 << 26

	carry1 := (h1 + (1 << 24)) >> 25
	h2 += carry1
	h1 -= carry1 << 25
	carry5 := (h5 + (1 << 24)) >> 25
	h6 += carry5
	h5 -= carry5 << 25

	carry2 := (h2 + (1 << 25)) >> 26
	h3 += carry2
	h2 -= carry2 << 26
	carry6 := (h6 + (1 << 25)) >> 26
	h7 += carry6
	h6 -= carry6 << 26

	carry3 := (h3 + (1 << 24)) >> 25
	h4 += carry3
	h3 -= carry3 << 25
	carry7 := (h7 + (1 << 24)) >> 25
	h8 += carry7
	h7 -= carry7 << 25

	carry4 = (h4 + (1 << 25)) >> 26
	h5 += carry4
	h4 -= carry4 << 26
	carry8 := (h8 + (1 << 25)) >> 26
	h9 += carry8
	h8 -= carry8 << 26

	carry9 := (h9 + (1 << 24)) >> 25
	h0 += carry9 * 19
	h9 -= carry9 << 25

	carry0 = (h0 + (1 << 25)) >> 26
	h1 += carry0
	h0 -= carry0 << 26

	return [10]int32{
		int32(h0), int32(h1), int32(h2), int32(h3), int32(h4),
		int32(h5), int32(h6), int32(h7), int32(h8), int32(h9),
	}
}

// torPointCoords extracts extended coordinates (X, Y, Z, T) as 40 ref10 int32 limbs.
func torPointCoords(p *edwards25519.Point) [40]int32 {
	X, Y, Z, T := p.ExtendedCoordinates()
	var out [40]int32
	fx := FeFromBytes(X.Bytes())
	fy := FeFromBytes(Y.Bytes())
	fz := FeFromBytes(Z.Bytes())
	ft := FeFromBytes(T.Bytes())
	copy(out[0:10], fx[:])
	copy(out[10:20], fy[:])
	copy(out[20:30], fz[:])
	copy(out[30:40], ft[:])
	return out
}

// torGenPrecomp returns (y+x, y-x, 2*d*x*y) for the Ed25519 generator point G
// as 30 ref10 int32 limbs for mixed addition (madd-2008-hwcd-3).
func torGenPrecomp() [30]int32 {
	X, Y, Z, _ := edwards25519.NewGeneratorPoint().ExtendedCoordinates()
	var zinv, x, y, d, t, ypx, ymx, xy2d field.Element
	zinv.Invert(Z)
	x.Multiply(X, &zinv)
	y.Multiply(Y, &zinv)

	d.Mult32(d.One(), 121665)
	t.Mult32(t.One(), 121666)
	d.Multiply(d.Negate(&d), t.Invert(&t))

	ypx.Add(&y, &x)
	ymx.Subtract(&y, &x)
	xy2d.Multiply(&x, &y)
	xy2d.Multiply(&xy2d, &d)
	xy2d.Add(&xy2d, &xy2d)

	var out [30]int32
	a := FeFromBytes(ypx.Bytes())
	b := FeFromBytes(ymx.Bytes())
	c := FeFromBytes(xy2d.Bytes())
	copy(out[0:10], a[:])
	copy(out[10:20], b[:])
	copy(out[20:30], c[:])
	return out
}
