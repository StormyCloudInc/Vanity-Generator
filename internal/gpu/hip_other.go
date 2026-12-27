//go:build !linux || !cgo

package gpu

import "errors"

var errNoHIP = errors.New("HIP is only supported on Linux")

// ListHIPDevices reports that HIP is not supported on this platform.
func ListHIPDevices() ([]Device, error) { return nil, errNoHIP }

// NewHIPWorker reports that HIP is not supported on this platform.
func NewHIPWorker(cfg WorkerConfig) (*Worker, error) { return nil, errNoHIP }
