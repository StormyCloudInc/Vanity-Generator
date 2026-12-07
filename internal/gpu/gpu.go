package gpu

import "time"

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
	Prefix      string     // target base32 prefix, lowercase
}

// BatchResult holds the outcome of one GPU batch.
type BatchResult struct {
	Found        bool
	MatchCounter uint64 // counter value that produced the matching prefix
	Checked      uint64 // number of hashes computed in this batch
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
}

// newWorker prepares the search and hands its kernel body to the backend.
func newWorker(cfg WorkerConfig, start func(kernelBody string) (workerImpl, error)) (*Worker, error) {
	s, err := newSearch(cfg.Template, cfg.Prefix)
	if err != nil {
		return nil, err
	}
	impl, err := start(kernelBody(s.last))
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
	found, nonce, err := w.impl.runBatch(&w.params, uint32(count/hashesPerThread))
	if err != nil {
		return BatchResult{}, err
	}
	if elapsed := time.Since(start); !w.fixedSize && count == w.size {
		if elapsed < targetBatchTime/2 && w.size < maxBatchSize {
			w.size *= 2
		} else if elapsed > targetBatchTime*2 && w.size > minBatchSize {
			w.size /= 2
		}
	}

	return BatchResult{
		Found:        found,
		MatchCounter: uint64(hi)<<32 | uint64(nonce),
		Checked:      count,
	}, nil
}

// Close releases all GPU resources.
func (w *Worker) Close() {
	w.impl.close()
}

// workerImpl is the platform-specific backend interface.
type workerImpl interface {
	// runBatch runs the kernel on the given number of threads and reports
	// whether one of them matched, and its nonce.
	runBatch(params *[paramsLength]uint32, threads uint32) (found bool, nonce uint32, err error)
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
