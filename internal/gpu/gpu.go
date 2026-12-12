package gpu

import "github.com/go-i2p/i2p-vanitygen/internal/destination"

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
	Prefix      string     // target base32 prefix
	BatchSize   uint64     // hashes per kernel dispatch (e.g. 1<<22)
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
