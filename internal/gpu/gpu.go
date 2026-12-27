package gpu

import (
	"time"

	"github.com/go-i2p/i2p-vanitygen/internal/destination"
)

// CompilePrefixMasks converts lowercase base32 prefixes into flat uint32 arrays
// for fast bitmask matching on a GPU.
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
	Prefixes    []string   // target base32 prefixes, lowercase; the longest past 32 are not searched for
}

// BatchResult holds the outcome of one GPU batch.
type BatchResult struct {
	Matches []uint64 // counter values that produced a matching prefix, at most one for each prefix
	Checked uint64   // number of hashes computed in this batch
}

const (
	// A batch should be long enough that the cost of dispatching it does not
	// matter, and short enough that the search stops promptly and the desktop
	// stays responsive. Its size is adjusted to keep it near this duration.
	targetBatchTime = 40 * time.Millisecond

	initialBatchSize = 1 << 20
	minBatchSize     = 1 << 16
	maxBatchSize     = 1 << 30
)

// Worker represents an active GPU compute session.
// Created by NewWorker, must be closed with Close.
type Worker struct {
	impl   workerImpl
	search *search

	size      uint64 // hashes per dispatch, a power of two
	fixedSize bool   // leave size alone

	params  [paramsLength]uint32
	hi      uint32 // high half of the counter that params were computed for
	hasHigh bool
	out     [resultLength]uint32
}

// newWorker prepares the search and hands its kernel body to the backend.
func newWorker(cfg WorkerConfig, start func(kernelBody string) (workerImpl, error)) (*Worker, error) {
	s, err := newSearch(cfg.Template, cfg.Prefixes)
	if err != nil {
		return nil, err
	}
	impl, err := start(kernelBody(s.last, s.targets))
	if err != nil {
		return nil, err
	}
	return &Worker{impl: impl, search: s, size: initialBatchSize}, nil
}

// RunBatch dispatches one batch of work to the GPU starting at counterStart,
// which must be a multiple of 64 (as it is when each batch starts where the
// last one ended). Blocks until the GPU finishes. The batch size is the
// worker's choice; the result says how many counters were covered.
func (w *Worker) RunBatch(counterStart uint64) (BatchResult, error) {
	hi, lo := uint32(counterStart>>32), uint32(counterStart)
	if !w.hasHigh || hi != w.hi {
		w.params = w.search.batchParams(hi)
		w.hi, w.hasHigh = hi, true
	}
	w.params[paramNonce] = lo

	// The kernel only varies the low half of the counter, so a batch ends
	// where that half would wrap
	count := min(w.size, 1<<32-uint64(lo))

	start := time.Now()
	if err := w.impl.runBatch(&w.params, uint32(count/hashesPerThread()), &w.out); err != nil {
		return BatchResult{}, err
	}
	if elapsed := time.Since(start); !w.fixedSize && count == w.size {
		if elapsed < targetBatchTime/2 && w.size < maxBatchSize {
			w.size *= 2
		} else if elapsed > targetBatchTime*2 && w.size > minBatchSize {
			w.size /= 2
		}
	}

	res := BatchResult{Checked: count}
	for i := 0; i < w.search.targets; i++ {
		if w.out[2*i] != 0 {
			res.Matches = append(res.Matches, uint64(hi)<<32|uint64(w.out[2*i+1]))
		}
	}
	return res, nil
}

// Close releases all GPU resources.
func (w *Worker) Close() {
	w.impl.close()
}

// workerImpl is the platform-specific backend interface.
type workerImpl interface {
	// runBatch runs the kernel on the given number of threads and copies
	// the result buffer to out.
	runBatch(params *[paramsLength]uint32, threads uint32, out *[resultLength]uint32) error
	close()
}

// kernelMacros are the SHA-256 functions the kernel body uses, on top of the
// ROTR macro each backend defines.
const kernelMacros = `
#define S0(x) (ROTR(x, 2) ^ ROTR(x, 13) ^ ROTR(x, 22))
#define S1(x) (ROTR(x, 6) ^ ROTR(x, 11) ^ ROTR(x, 25))
#define G0(x) (ROTR(x, 7) ^ ROTR(x, 18) ^ ((x) >> 3))
#define G1(x) (ROTR(x, 17) ^ ROTR(x, 19) ^ ((x) >> 10))
#define CH(x, y, z) ((z) ^ ((x) & ((y) ^ (z))))
#define MAJ(x, y, z) (((x) & (y)) | ((z) & ((x) | (y))))
`
