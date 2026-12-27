package generator

import (
	"context"
	"errors"
	"runtime"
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
	scheme    address.Scheme
	prefixes  []string
	mode      address.MatchMode
	numCores  int
	useGPU    bool
	gpuDevice int
	cancel    context.CancelFunc
	gpuErr    error // see GPUError
	mu        sync.Mutex
}

// New creates a new vanity generator in prefix mode.
func New(scheme address.Scheme, prefixes []string, numCores int, useGPU bool, gpuDevice int) *Generator {
	return NewWithOptions(scheme, prefixes, address.MatchPrefix, numCores, useGPU, []int{gpuDevice})
}

// NewWithOptions creates a new vanity generator with a configurable match mode.
func NewWithOptions(scheme address.Scheme, prefixes []string, mode address.MatchMode, numCores int, useGPU bool, gpuDevices []int) *Generator {
	lower := make([]string, len(prefixes))
	for i, p := range prefixes {
		lower[i] = strings.ToLower(p)
	}
	gpuDev := 0
	if len(gpuDevices) > 0 {
		gpuDev = gpuDevices[0]
	}
	return &Generator{
		scheme:    scheme,
		prefixes:  lower,
		mode:      mode,
		numCores:  numCores,
		useGPU:    useGPU,
		gpuDevice: gpuDev,
	}
}

// matchesAny checks if addr (without network suffix) matches any configured pattern.
func (g *Generator) matchesAny(addr string) bool {
	base := strings.TrimSuffix(addr, g.scheme.Suffix())
	for _, p := range g.prefixes {
		switch g.mode {
		case address.MatchSuffix:
			if strings.HasSuffix(base, p) {
				return true
			}
		case address.MatchContains:
			if strings.Contains(base, p) {
				return true
			}
		default:
			if strings.HasPrefix(base, p) {
				return true
			}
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
	g.gpuErr = nil
	g.mu.Unlock()

	resultCh := make(chan Result, 16)
	statsCh := make(chan Stats, 1)

	var totalChecked atomic.Uint64
	startTime := time.Now()

	var workerWg sync.WaitGroup
	var statsWg sync.WaitGroup

	// Launch GPU worker if enabled, scheme supports it, and mode is prefix
	cpuWorkerOffset := 0
	if g.useGPU && g.mode == address.MatchPrefix && g.scheme.SupportsGPU() {
		cpuWorkerOffset = 1 // reserve workerID 0 counter space for GPU
		workerWg.Add(1)
		go func() {
			defer workerWg.Done()
			search := g.gpuWorker
			if g.scheme.Network() == address.NetworkTorV3 {
				search = g.torGPUWorker
			}
			if err := search(ctx, &totalChecked, resultCh, startTime); err != nil {
				g.mu.Lock()
				g.gpuErr = err
				g.mu.Unlock()
			}
		}()
	}

	// Launch CPU worker goroutines
	for i := 0; i < g.numCores; i++ {
		workerWg.Add(1)
		go func(workerID int) {
			defer workerWg.Done()
			g.worker(ctx, workerID+cpuWorkerOffset, &totalChecked, resultCh)
		}(i)
	}

	// Stats reporter (2-second rolling window so startup/GPU-init latency doesn't
	// drag down the displayed keys/sec after Start/Restart)
	statsWg.Add(1)
	go func() {
		defer statsWg.Done()
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		type sample struct {
			at      time.Time
			checked uint64
		}
		const windowSize = 8 // 8 * 250ms = 2.0s rolling window
		var ring [windowSize]sample
		ring[0] = sample{at: startTime, checked: 0}
		count := 1
		head := 1
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				now := time.Now() // the tick is older if this goroutine had to wait
				checked := totalChecked.Load()
				elapsed := now.Sub(startTime)
				oldest := ring[0]
				if count == windowSize {
					oldest = ring[head]
				}
				ring[head] = sample{at: now, checked: checked}
				head = (head + 1) % windowSize
				if count < windowSize {
					count++
				}
				dt := now.Sub(oldest.at).Seconds()
				kps := 0.0
				if dt > 0 && checked >= oldest.checked {
					kps = float64(checked-oldest.checked) / dt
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

// GPUError returns why the GPU has stopped taking part in the search, or nil if
// it has not. The CPU workers, if there are any, go on without it.
func (g *Generator) GPUError() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.gpuErr
}

// gpuWorker searches for I2P addresses on the GPU until ctx is canceled or the
// GPU fails, and returns the error in that case.
func (g *Generator) gpuWorker(ctx context.Context, totalChecked *atomic.Uint64, resultCh chan<- Result, startTime time.Time) error {
	// This kernel needs the raw destination template of an I2P candidate
	cand, err := g.scheme.NewCandidate()
	if err != nil {
		return err
	}
	i2pCand, ok := cand.(*address.I2PCandidate)
	if !ok {
		return errors.New("no GPU search for this network")
	}

	// Save the original template — the GPU kernel uses this for all batches.
	origRaw := i2pCand.Dest.Raw

	gpuW, err := gpu.NewWorker(gpu.WorkerConfig{
		DeviceIndex: g.gpuDevice,
		Template:    i2pCand.Dest.SearchTemplate(),
		Prefixes:    g.prefixes,
	})
	if err != nil {
		return err
	}
	defer gpuW.Close()

	counter := uint64(0) // GPU uses workerID 0 counter space

	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		result, err := gpuW.RunBatch(counter)
		if err != nil {
			return err
		}

		totalChecked.Add(result.Checked)
		counter += result.Checked

		for _, match := range result.Matches {
			// Restore original template before mutating for verification,
			// keeping it aligned with the GPU kernel's baked-in template.
			i2pCand.Dest.Raw = origRaw
			i2pCand.Dest.SetCounter(match)
			addr := i2pCand.FullAddress()
			if !g.matchesAny(addr) {
				continue // the GPU only compares the first 64 bits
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

// torGPUWorker is gpuWorker for Tor v3 addresses.
func (g *Generator) torGPUWorker(ctx context.Context, totalChecked *atomic.Uint64, resultCh chan<- Result, startTime time.Time) error {
	cand, err := address.NewTorV3Candidate()
	if err != nil {
		return err
	}
	torW, err := gpu.NewTorWorker(gpu.TorWorkerConfig{
		DeviceIndex: g.gpuDevice,
		StartPoint:  cand.Point(),
		Prefixes:    g.prefixes,
	})
	if err != nil {
		return err
	}
	defer torW.Close()

	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		res, err := torW.RunBatch()
		if err != nil {
			return err
		}
		totalChecked.Add(res.Checked)
		for _, offset := range res.Matches {
			matched := cand.Clone()
			matched.AdvanceBy(offset)
			addr := matched.FullAddress()
			if !g.matchesAny(addr) {
				continue // the GPU does not compare the end of very long prefixes
			}
			sendResult(ctx, resultCh, Result{
				Candidate: matched,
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
	const batchSize = 1024
	find := search.Find
	if g.mode != address.MatchPrefix {
		find = func(start uint64, n int) (uint64, bool) {
			for c := start; c < start+uint64(n); c++ {
				i2pCand.Dest.SetCounter(c)
				if g.matchesAny(i2pCand.Address()) {
					return c, true
				}
			}
			return 0, false
		}
	}

	for batch := 1; ; batch++ {
		select {
		case <-ctx.Done():
			return
		default:
		}

		// This loop never blocks. With a worker on every core, the goroutine
		// that feeds the GPU would wait up to 10 ms for one of them each time
		// the GPU finishes, so step aside for it, but not so often that many
		// workers get in each other's way.
		if batch%16 == 0 {
			runtime.Gosched()
		}

		match, found := find(counter, batchSize)
		if !found {
			totalChecked.Add(batchSize)
			counter += batchSize
			continue
		}

		totalChecked.Add(match - counter + 1)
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
		if g.mode == address.MatchPrefix {
			find = search.Find
		}
		counter = baseCounter // reset counter for new candidate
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
	search := cand.NewSearcherWithMode(g.prefixes, g.mode)

	for batch := 1; ; batch++ {
		select {
		case <-ctx.Done():
			return
		default:
		}

		// Step aside for the goroutine that feeds the GPU, as in i2pWorker
		if batch%4 == 0 {
			runtime.Gosched()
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
