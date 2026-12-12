package generator

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-i2p/i2p-vanitygen/internal/address"
	"github.com/go-i2p/i2p-vanitygen/internal/gpu"
)

// Result holds a successfully found vanity address.
type Result struct {
	Candidate address.Candidate
	Address   string
	Attempts  uint64
	Duration  time.Duration
}

// Stats holds progress information for the search.
type Stats struct {
	Checked    uint64
	KeysPerSec float64
	Elapsed    time.Duration
}

// Generator coordinates parallel vanity address searching.
type Generator struct {
	scheme     address.Scheme
	prefixes   []string
	numCores   int
	useGPU     bool
	gpuDevices []int
	cancel     context.CancelFunc
	mu         sync.Mutex
}

// New creates a new vanity generator for a single GPU device.
func New(scheme address.Scheme, prefixes []string, numCores int, useGPU bool, gpuDevice int) *Generator {
	var devices []int
	if useGPU {
		devices = []int{gpuDevice}
	}
	return NewMultiGPU(scheme, prefixes, numCores, useGPU, devices)
}

// NewMultiGPU creates a new vanity generator that can utilize multiple GPU devices in parallel.
func NewMultiGPU(scheme address.Scheme, prefixes []string, numCores int, useGPU bool, gpuDevices []int) *Generator {
	lower := make([]string, len(prefixes))
	for i, p := range prefixes {
		lower[i] = strings.ToLower(p)
	}
	var devs []int
	if useGPU && len(gpuDevices) > 0 {
		devs = append([]int(nil), gpuDevices...)
	}
	return &Generator{
		scheme:     scheme,
		prefixes:   lower,
		numCores:   numCores,
		useGPU:     useGPU,
		gpuDevices: devs,
	}
}

// shortestPrefix returns the shortest prefix from the set (used for GPU filtering).
func (g *Generator) shortestPrefix() string {
	if len(g.prefixes) == 0 {
		return ""
	}
	shortest := g.prefixes[0]
	for _, p := range g.prefixes[1:] {
		if len(p) < len(shortest) {
			shortest = p
		}
	}
	return shortest
}

// matchesAny checks if addr starts with any of the configured prefixes.
func (g *Generator) matchesAny(addr string) bool {
	for _, p := range g.prefixes {
		if strings.HasPrefix(addr, p) {
			return true
		}
	}
	return false
}

// sendResult attempts to send a result without blocking. Returns true if sent.
func sendResult(ctx context.Context, resultCh chan<- Result, r Result) bool {
	select {
	case resultCh <- r:
		return true
	case <-ctx.Done():
		return false
	}
}

// Start begins the parallel vanity search. Returns channels for results and stats.
// The generator runs until the context is canceled — it does NOT stop on finding
// a match. The caller decides when to cancel (after first result, or never for
// endless mode).
func (g *Generator) Start(ctx context.Context) (<-chan Result, <-chan Stats) {
	ctx, cancel := context.WithCancel(ctx)
	g.mu.Lock()
	g.cancel = cancel
	g.mu.Unlock()

	resultCh := make(chan Result, 16)
	statsCh := make(chan Stats, 1)

	var totalChecked atomic.Uint64
	startTime := time.Now()

	var workerWg sync.WaitGroup
	var statsWg sync.WaitGroup

	// Launch GPU worker(s) if enabled and scheme supports it
	cpuWorkerOffset := 0
	if g.useGPU && g.scheme.SupportsGPU() && gpu.Available() && len(g.gpuDevices) > 0 {
		cpuWorkerOffset = len(g.gpuDevices)
		for slot, devIdx := range g.gpuDevices {
			workerWg.Add(1)
			go func(workerSlot, deviceIndex int) {
				defer workerWg.Done()
				g.gpuWorker(ctx, workerSlot, deviceIndex, &totalChecked, resultCh, startTime)
			}(slot, devIdx)
		}
	}

	// Launch CPU worker goroutines
	for i := 0; i < g.numCores; i++ {
		workerWg.Add(1)
		go func(workerID int) {
			defer workerWg.Done()
			g.worker(ctx, workerID+cpuWorkerOffset, &totalChecked, resultCh)
		}(i)
	}

	// Stats reporter
	statsWg.Add(1)
	go func() {
		defer statsWg.Done()
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				checked := totalChecked.Load()
				elapsed := time.Since(startTime)
				kps := 0.0
				if elapsed.Seconds() > 0 {
					kps = float64(checked) / elapsed.Seconds()
				}
				select {
				case statsCh <- Stats{
					Checked:    checked,
					KeysPerSec: kps,
					Elapsed:    elapsed,
				}:
				default:
				}
			}
		}
	}()

	// Cleanup: wait for workers, cancel context, wait for stats, then close channels
	go func() {
		workerWg.Wait()
		cancel()
		statsWg.Wait()
		close(resultCh)
		close(statsCh)
	}()

	return resultCh, statsCh
}

// Stop cancels the running search.
func (g *Generator) Stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cancel != nil {
		g.cancel()
	}
}

func (g *Generator) gpuWorker(ctx context.Context, workerSlot, deviceIndex int, totalChecked *atomic.Uint64, resultCh chan<- Result, startTime time.Time) {
	// GPU only works with I2P scheme (needs the raw destination template)
	cand, err := g.scheme.NewCandidate()
	if err != nil {
		return
	}
	i2pCand, ok := cand.(*address.I2PCandidate)
	if !ok {
		return // GPU not supported for this scheme
	}

	// Save the original template — the GPU kernel uses this for all batches.
	origRaw := i2pCand.Dest.Raw

	batchSize := uint64(1 << 22) // initial ~4M hashes per dispatch (auto-tuned in OpenCL)
	gpuW, err := gpu.NewWorker(gpu.WorkerConfig{
		DeviceIndex: deviceIndex,
		Template:    i2pCand.Dest.SearchTemplate(),
		Prefix:      g.shortestPrefix(),
		Prefixes:    g.prefixes,
		BatchSize:   batchSize,
	})
	if err != nil {
		return // GPU unavailable, CPU workers continue
	}
	defer gpuW.Close()

	counter := uint64(workerSlot) << 48 // dedicated counter space per GPU worker

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		result, err := gpuW.RunBatch(counter)
		if err != nil {
			return // GPU error, stop GPU worker
		}

		totalChecked.Add(result.Checked)
		counter += result.Checked

		if result.Found {
			// Restore original template before mutating for verification,
			// keeping it aligned with the GPU kernel's baked-in template.
			i2pCand.Dest.Raw = origRaw
			i2pCand.Dest.SetCounter(result.MatchCounter)
			addr := i2pCand.FullAddress()
			if !g.matchesAny(addr) {
				continue // false positive from shorter GPU prefix
			}
			// Clone so continued mutations don't corrupt the sent result
			snapshot := i2pCand.Clone()
			sendResult(ctx, resultCh, Result{
				Candidate: snapshot,
				Address:   addr,
				Attempts:  totalChecked.Load(),
				Duration:  time.Since(startTime),
			})
		}
	}
}

func (g *Generator) worker(ctx context.Context, workerID int, totalChecked *atomic.Uint64, resultCh chan<- Result) {
	startTime := time.Now()

	switch g.scheme.Network() {
	case address.NetworkI2P:
		g.i2pWorker(ctx, workerID, totalChecked, resultCh, startTime)
	case address.NetworkTorV3:
		g.torV3Worker(ctx, workerID, totalChecked, resultCh, startTime)
	}
}

func (g *Generator) i2pWorker(ctx context.Context, workerID int, totalChecked *atomic.Uint64, resultCh chan<- Result, startTime time.Time) {
	cand, err := g.scheme.NewCandidate()
	if err != nil {
		return
	}
	i2pCand := cand.(*address.I2PCandidate)
	search := i2pCand.Dest.NewSearcher(g.prefixes)

	baseCounter := uint64(workerID) << 48
	counter := baseCounter
	batchSize := uint64(1024)
	localChecked := uint64(0)

	for {
		if localChecked%batchSize == 0 {
			totalChecked.Add(localChecked)
			localChecked = 0
			select {
			case <-ctx.Done():
				return
			default:
			}
		}

		if search.Check(counter) {
			totalChecked.Add(localChecked + 1)
			localChecked = 0
			sendResult(ctx, resultCh, Result{
				Candidate: i2pCand,
				Address:   i2pCand.FullAddress(),
				Attempts:  totalChecked.Load(),
				Duration:  time.Since(startTime),
			})
			// Generate fresh candidate for next match
			newCand, err := g.scheme.NewCandidate()
			if err != nil {
				return
			}
			i2pCand = newCand.(*address.I2PCandidate)
			search = i2pCand.Dest.NewSearcher(g.prefixes)
			counter = baseCounter // reset counter for new candidate
			continue
		}

		counter++
		localChecked++
	}
}

func (g *Generator) torV3Worker(ctx context.Context, workerID int, totalChecked *atomic.Uint64, resultCh chan<- Result, startTime time.Time) {
	cand, err := address.NewTorV3Candidate()
	if err != nil {
		return
	}

	// Each worker starts at a different offset to avoid overlap
	if workerID > 0 {
		cand.AdvanceBy(uint64(workerID) << 48)
	}
	search := cand.NewSearcher(g.prefixes)

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		matches := search.Next()
		totalChecked.Add(address.TorV3BatchSize)
		for _, m := range matches {
			sendResult(ctx, resultCh, Result{
				Candidate: m,
				Address:   m.FullAddress(),
				Attempts:  totalChecked.Load(),
				Duration:  time.Since(startTime),
			})
		}
	}
}
