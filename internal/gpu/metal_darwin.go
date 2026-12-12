//go:build darwin

package gpu

/*
#cgo LDFLAGS: -framework Metal -framework Foundation -framework CoreGraphics
#include <stdlib.h>
#include "metal_bridge.h"
*/
import "C"
import (
	"fmt"
	"time"
	"unsafe"
)

// Available returns true if at least one Metal GPU device is detected.
func Available() bool {
	return C.metalAvailable() != 0
}

// ListDevices enumerates Metal GPU devices.
func ListDevices() ([]Device, error) {
	var count C.int
	names := C.metalListDevices(&count)
	if count == 0 {
		return nil, nil
	}
	defer C.free(unsafe.Pointer(names))

	// names is a C array of C strings, count entries
	nameSlice := unsafe.Slice((**C.char)(unsafe.Pointer(names)), int(count))
	devices := make([]Device, int(count))
	for i := 0; i < int(count); i++ {
		devices[i] = Device{
			Name:    C.GoString(nameSlice[i]),
			Backend: "Metal",
			Index:   i,
		}
		C.free(unsafe.Pointer(nameSlice[i]))
	}
	return devices, nil
}

// ProbeMain is a no-op on Metal; device probing is only needed for OpenCL.
func ProbeMain(string) int { return 0 }

// NewWorker creates a GPU worker using Metal compute shaders.
func NewWorker(cfg WorkerConfig) (*Worker, error) {
	if !Available() {
		return nil, fmt.Errorf("no Metal GPU available")
	}

	prefixes := cfg.Prefixes
	if len(prefixes) == 0 && cfg.Prefix != "" {
		prefixes = []string{cfg.Prefix}
	}
	want, mask, words := CompilePrefixMasks(prefixes)
	if len(words) == 0 {
		return nil, fmt.Errorf("no valid prefixes for Metal worker")
	}
	block2KW := PrecomputeBlock2KW(cfg.Template)

	handle := C.metalNewWorker(
		C.int(cfg.DeviceIndex),
		(*C.uchar)(unsafe.Pointer(&cfg.Template[0])),
		(*C.uint)(unsafe.Pointer(&block2KW[0])),
		C.int(len(words)),
		(*C.uint)(unsafe.Pointer(&want[0])),
		(*C.uint)(unsafe.Pointer(&mask[0])),
		(*C.uint)(unsafe.Pointer(&words[0])),
	)
	if handle == nil {
		return nil, fmt.Errorf("failed to create Metal compute pipeline")
	}

	bs := cfg.BatchSize
	if bs < 1<<24 {
		bs = 1 << 25
	}
	return &Worker{
		impl: &metalWorker{handle: handle, batchSize: bs},
	}, nil
}

type metalWorker struct {
	handle    unsafe.Pointer
	batchSize uint64
}

func (w *metalWorker) runBatch(counterStart uint64) (BatchResult, error) {
	var matchFound C.int
	var matchCounter C.ulong

	t0 := time.Now()
	checked := C.metalRunBatch(w.handle, C.ulong(counterStart), C.ulong(w.batchSize), &matchFound, &matchCounter)
	if checked == 0 {
		return BatchResult{}, fmt.Errorf("Metal kernel execution failed")
	}
	elapsed := time.Since(t0)

	if matchFound == 0 {
		if elapsed < 40*time.Millisecond && w.batchSize < (1<<28) {
			w.batchSize <<= 1
		} else if elapsed > 200*time.Millisecond && w.batchSize > (1<<21) {
			w.batchSize >>= 1
		}
	}

	return BatchResult{
		Found:        matchFound != 0,
		MatchCounter: uint64(matchCounter),
		Checked:      uint64(checked),
	}, nil
}

func (w *metalWorker) close() {
	if w.handle != nil {
		C.metalFreeWorker(w.handle)
		w.handle = nil
	}
}
