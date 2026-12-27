//go:build darwin || !cgo

package gpu

import "fmt"

// TorGPUAvailable reports whether the GPU can search for Tor v3 addresses.
// There is only an OpenCL kernel for them, not a Metal one.
func TorGPUAvailable() bool { return false }

// NewTorWorker returns an error when Tor v3 OpenCL GPU support is not compiled in.
func NewTorWorker(cfg TorWorkerConfig) (*TorWorker, error) {
	return nil, fmt.Errorf("Tor v3 GPU support not available")
}
