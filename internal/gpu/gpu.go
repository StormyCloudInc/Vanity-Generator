package gpu

import (
	"math/bits"

	"github.com/go-i2p/i2p-vanitygen/internal/destination"
)

// SHA-256 round constants K[0..63].
var sha256K = [64]uint32{
	0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5,
	0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
	0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3,
	0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
	0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc,
	0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
	0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7,
	0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
	0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13,
	0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
	0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3,
	0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
	0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5,
	0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
	0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208,
	0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
}

// PrecomputeBlock2KW expands the constant second SHA-256 block from tmpl[24:40]
// and adds the SHA-256 round constants K[i], so GPU threads skip block-2
// message-schedule expansion entirely.
func PrecomputeBlock2KW(tmpl [40]uint32) [64]uint32 {
	var w [64]uint32
	copy(w[:16], tmpl[24:40])
	for i := 16; i < 64; i++ {
		s0 := bits.RotateLeft32(w[i-15], -7) ^ bits.RotateLeft32(w[i-15], -18) ^ (w[i-15] >> 3)
		s1 := bits.RotateLeft32(w[i-2], -17) ^ bits.RotateLeft32(w[i-2], -19) ^ (w[i-2] >> 10)
		w[i] = w[i-16] + s0 + w[i-7] + s1
	}
	var kw [64]uint32
	for i := 0; i < 64; i++ {
		kw[i] = sha256K[i] + w[i]
	}
	return kw
}

// CompilePrefixMasks converts lowercase base32 prefixes into flat uint32 arrays
// for fast bitmask matching directly against SHA-256 state words h0..h7.
func CompilePrefixMasks(prefixes []string) (want []uint32, mask []uint32, words []uint32) {
	for _, p := range prefixes {
		pb := destination.NewPrefixBits(p)
		w, m, nw, never := pb.Words()
		if never {
			continue
		}
		want = append(want, w[:]...)
		mask = append(mask, m[:]...)
		words = append(words, nw)
	}
	return want, mask, words
}

// Device represents a detected GPU compute device.
type Device struct {
	Name          string
	Vendor        string
	MaxWorkGroups int
	Backend       string // "Metal" or "OpenCL"
	Index         int    // backend device index, pass as WorkerConfig.DeviceIndex
}

// ProbeEnv is the environment variable that switches the binary into GPU
// probe mode: the process compiles and runs a tiny kernel on the given device
// index, then exits. Run as a subprocess so that a driver whose compiler
// crashes (e.g. Mesa r600 aborts on global atomics) cannot take down the app.
const ProbeEnv = "VANITYGEN_GPU_PROBE"

// WorkerConfig configures a GPU vanity search worker.
type WorkerConfig struct {
	DeviceIndex int
	Template    [40]uint32 // from destination.SearchTemplate: SHA-256 midstate + last two blocks
	Prefix      string     // target base32 prefix (fallback for single-prefix backends)
	Prefixes    []string   // all target base32 prefixes (used by multi-prefix backends)
	BatchSize   uint64     // initial hashes per kernel dispatch (e.g. 1<<22)
}

// BatchResult holds the outcome of one GPU batch.
type BatchResult struct {
	Found        bool
	MatchCounter uint64 // counter value that produced the matching prefix
	Checked      uint64 // number of hashes computed in this batch
}

// Worker represents an active GPU compute session.
// Created by NewWorker, must be closed with Close.
type Worker struct {
	impl workerImpl
}

// RunBatch dispatches one batch of work to the GPU starting at counterStart.
// Blocks until the GPU finishes.
func (w *Worker) RunBatch(counterStart uint64) (BatchResult, error) {
	return w.impl.runBatch(counterStart)
}

// Close releases all GPU resources.
func (w *Worker) Close() {
	w.impl.close()
}

// workerImpl is the platform-specific backend interface.
type workerImpl interface {
	runBatch(counterStart uint64) (BatchResult, error)
	close()
}
