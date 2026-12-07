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

// metalKernelHead opens the Metal Shading Language source; the shared kernel
// body follows it.
const metalKernelHead = `#include <metal_stdlib>
using namespace metal;
#define ROTR(x, n) rotate((x), (uint)(32 - (n)))
` + kernelMacros + `
kernel void vanity_search(
    device const uint* p [[buffer(0)]],
    device uint* out [[buffer(1)]],
    uint gid [[thread_position_in_grid]]
) {
`

// NewWorker creates a GPU worker using Metal compute shaders.
func NewWorker(cfg WorkerConfig) (*Worker, error) {
	if !Available() {
		return nil, fmt.Errorf("no Metal GPU available")
	}

	return newWorker(cfg, func(kernelBody string) (workerImpl, error) {
		cSource := C.CString(metalKernelHead + kernelBody + "}\n")
		defer C.free(unsafe.Pointer(cSource))

		handle := C.metalNewWorker(C.int(cfg.DeviceIndex), cSource)
		if handle == nil {
			return nil, fmt.Errorf("failed to create Metal compute pipeline")
		}
		return &metalWorker{handle: handle}, nil
	})
}

type metalWorker struct {
	handle unsafe.Pointer
}

func (w *metalWorker) runBatch(params *[paramsLength]uint32, threads uint32) (bool, uint32, error) {
	var found, nonce C.uint

	if C.metalRunBatch(w.handle, (*C.uint)(unsafe.Pointer(&params[0])), C.uint(threads), &found, &nonce) == 0 {
		return false, 0, fmt.Errorf("Metal kernel execution failed")
	}
	return found != 0, uint32(nonce), nil
}

func (w *metalWorker) close() {
	if w.handle != nil {
		C.metalFreeWorker(w.handle)
		w.handle = nil
	}
}
