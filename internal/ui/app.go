package ui

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget/material"

	"github.com/go-i2p/i2p-vanitygen/internal/address"
	"github.com/go-i2p/i2p-vanitygen/internal/config"
	"github.com/go-i2p/i2p-vanitygen/internal/generator"
	"github.com/go-i2p/i2p-vanitygen/internal/gpu"
	"github.com/go-i2p/i2p-vanitygen/internal/updater"
	"github.com/go-i2p/i2p-vanitygen/internal/version"
)

type state struct {
	mu            sync.Mutex
	running       bool
	prefix        string   // raw input text
	prefixes      []string // parsed individual prefixes
	matchPrefixes []string // prefixes the current results were searched with
	cores         int
	status        string
	speed         string
	elapsed       string
	checked       string
	estimate      string
	result        string
	results       []generator.Result // all found results (endless mode)
	lastResult    *generator.Result
	endless       bool // keep searching after first match
	saved         bool // true when all current results have been saved
	cancel        context.CancelFunc
	resultDone    chan struct{} // closed when the active result consumer exits
	gen           *generator.Generator

	// Unsaved results warning
	showSavePrompt   bool
	savePromptAction string // "close", "switch_i2p", "switch_tor"

	// Network
	network address.Network
	scheme  address.Scheme

	// GPU
	gpuAvailable bool
	gpuDevices   []gpu.Device
	useGPU       bool
	gpuDevice    int

	// Measured keys/sec per search setup (see speedKey), persisted in the config
	speeds map[string]float64

	// Auto-update
	updateAvailable   bool
	updateRelease     *updater.Release
	showUpdateOverlay bool
	updateDownloading bool
	updateProgress    float64 // 0.0–1.0
	updateDone        bool
	updateDoneError   string
	updateCancel      context.CancelFunc
}

func Run(w *app.Window) error {
	th := material.NewTheme()
	applyDarkTheme(th)
	maxCores := runtime.NumCPU()

	cfg := config.Load()

	c := &controls{maxCores: maxCores}
	c.scrollList.Axis = layout.Vertical
	c.prefixEditor.SingleLine = true
	c.coreSlider.Value = 1.0 // Start at max cores

	initNetwork := address.ParseNetwork(cfg.Network)
	var initScheme address.Scheme
	switch initNetwork {
	case address.NetworkTorV3:
		initScheme = address.TorV3Scheme{}
	default:
		initScheme = address.I2PScheme{}
	}

	s := &state{
		cores:    maxCores,
		network:  initNetwork,
		scheme:   initScheme,
		status:   "Idle",
		estimate: "Awaiting input...",
		speeds:   map[string]float64{},
	}
	for k, v := range cfg.Speeds {
		s.speeds[k] = v
	}

	// Detect GPU devices in background to avoid blocking UI startup
	go func() {
		if devices, err := gpu.ListDevices(); err == nil && len(devices) > 0 {
			s.mu.Lock()
			s.gpuAvailable = true
			s.gpuDevices = devices
			s.useGPU = true
			s.mu.Unlock()
			c.gpuToggle.Value = true
			w.Invalidate()
		}
	}()

	// Set the window icon (Windows title bar)
	go func() {
		time.Sleep(200 * time.Millisecond)
		setWindowIcon("Vanity Domain Generator")
	}()

	// Background update check
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		rel, err := updater.Check(ctx)
		if err != nil || rel == nil {
			return
		}

		// Respect skipped version
		if cfg.SkippedVersion != "" && !updater.IsNewer(rel.TagName, cfg.SkippedVersion) {
			return
		}

		s.mu.Lock()
		s.updateAvailable = true
		s.updateRelease = rel
		s.mu.Unlock()
		w.Invalidate()
	}()

	var ops op.Ops
	var winW, winH int // last window size in dp, persisted on close
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			s.stop()
			s.waitResults()
			// Auto-save unsaved results on close
			if s.hasUnsavedResults() {
				s.save()
			}
			if winW >= 300 && winH >= 300 {
				cfg.WindowWidth = winW
				cfg.WindowHeight = winH
			}
			s.mu.Lock()
			cfg.Speeds = s.speeds
			config.Save(cfg)
			s.mu.Unlock()
			return e.Err
		case app.FrameEvent:
			winW = int(e.Metric.PxToDp(e.Size.X) + 0.5)
			winH = int(e.Metric.PxToDp(e.Size.Y) + 0.5)
			gtx := app.NewContext(&ops, e)

			// Handle update banner buttons
			if c.updateBannerBtn.Clicked(gtx) {
				s.mu.Lock()
				s.showUpdateOverlay = true
				s.mu.Unlock()
			}
			if c.updateDismissBtn.Clicked(gtx) {
				s.mu.Lock()
				tag := ""
				if s.updateRelease != nil {
					tag = s.updateRelease.TagName
				}
				s.updateAvailable = false
				s.mu.Unlock()
				if tag != "" {
					// Mutate the loaded config so other preferences survive
					cfg.SkippedVersion = tag
					cfgCopy := *cfg
					go config.Save(&cfgCopy)
				}
			}

			// Handle update overlay buttons
			if c.updateInstallBtn.Clicked(gtx) {
				s.mu.Lock()
				done := s.updateDone
				downloading := s.updateDownloading
				rel := s.updateRelease
				s.mu.Unlock()

				if done {
					updater.Restart()
				} else if !downloading && rel != nil {
					s.mu.Lock()
					s.updateDownloading = true
					s.updateProgress = 0
					s.updateDoneError = ""
					s.mu.Unlock()

					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
					s.mu.Lock()
					s.updateCancel = cancel
					s.mu.Unlock()

					go func() {
						progressCh := make(chan updater.DownloadProgress, 1)
						go func() {
							for p := range progressCh {
								s.mu.Lock()
								if p.TotalBytes > 0 {
									s.updateProgress = float64(p.BytesRead) / float64(p.TotalBytes)
								}
								s.mu.Unlock()
								w.Invalidate()
							}
						}()

						tmpPath, err := updater.Download(ctx, rel, progressCh)
						close(progressCh)
						cancel()
						if err != nil {
							s.mu.Lock()
							s.updateDownloading = false
							s.updateDoneError = "Download failed: " + err.Error()
							s.mu.Unlock()
							w.Invalidate()
							return
						}

						if err := updater.Apply(tmpPath); err != nil {
							os.Remove(tmpPath)
							s.mu.Lock()
							s.updateDownloading = false
							s.updateDoneError = "Install failed: " + err.Error()
							s.mu.Unlock()
							w.Invalidate()
							return
						}

						s.mu.Lock()
						s.updateDownloading = false
						s.updateDone = true
						s.mu.Unlock()
						w.Invalidate()
					}()
				}
			}
			if c.updateCancelBtn.Clicked(gtx) {
				s.mu.Lock()
				if s.updateCancel != nil {
					s.updateCancel()
				}
				s.showUpdateOverlay = false
				s.updateDownloading = false
				s.updateProgress = 0
				s.updateDoneError = ""
				s.mu.Unlock()
			}

			if c.startBtn.Clicked(gtx) {
				if s.running {
					s.stop()
				} else {
					s.start(w)
				}
			}
			if c.saveBtn.Clicked(gtx) {
				s.save()
			}
			if c.openExportsBtn.Clicked(gtx) {
				if dir, err := exportDir(); err == nil {
					openURL(dir)
				}
			}

			// Handle network selector
			if !s.running {
				if c.netI2PBtn.Clicked(gtx) && s.network != address.NetworkI2P {
					if s.hasUnsavedResults() {
						s.showSavePrompt = true
						s.savePromptAction = "switch_i2p"
					} else {
						s.switchNetwork(address.NetworkI2P)
					}
				}
				if c.netTorBtn.Clicked(gtx) && s.network != address.NetworkTorV3 {
					if s.hasUnsavedResults() {
						s.showSavePrompt = true
						s.savePromptAction = "switch_tor"
					} else {
						s.switchNetwork(address.NetworkTorV3)
					}
				}
			}

			// Handle save prompt buttons
			if s.showSavePrompt {
				if c.savePromptSave.Clicked(gtx) {
					s.save()
					s.showSavePrompt = false
					if s.saved {
						s.executeSavePromptAction()
					}
				}
				if c.savePromptDiscard.Clicked(gtx) {
					s.showSavePrompt = false
					s.executeSavePromptAction()
				}
			}

			// Sync slider to core count
			if !s.running {
				newCores := int(c.coreSlider.Value*float32(maxCores-1)+0.5) + 1
				if newCores < 1 {
					newCores = 1
				}
				if newCores > maxCores {
					newCores = maxCores
				}
				if newCores != s.cores {
					s.cores = newCores
					s.updateEstimate()
				}
			}

			// Sync GPU toggle (only relevant for GPU-capable schemes)
			if !s.running && s.gpuAvailable && s.scheme.SupportsGPU() && c.gpuToggle.Value != s.useGPU {
				s.useGPU = c.gpuToggle.Value
				s.updateEstimate()
			}

			// Sync endless toggle
			if !s.running && c.endlessToggle.Value != s.endless {
				s.endless = c.endlessToggle.Value
			}

			newPrefix := strings.ToLower(c.prefixEditor.Text())
			if newPrefix != s.prefix {
				s.prefix = newPrefix
				// Parse comma-separated prefixes
				var parsed []string
				for _, p := range strings.Split(newPrefix, ",") {
					p = strings.TrimSpace(p)
					if p != "" {
						parsed = append(parsed, p)
					}
				}
				s.prefixes = parsed
				s.updateEstimate()
			}

			// Handle menu
			if c.menuBtn.Clicked(gtx) {
				c.menuOpen = !c.menuOpen
			}
			if c.menuOpen {
				if c.menuScrim.Clicked(gtx) {
					c.menuOpen = false
				}
				if c.menuExportsBtn.Clicked(gtx) {
					if dir, err := exportDir(); err == nil {
						openURL(dir)
					}
					c.menuOpen = false
				}
				if c.menuReleaseBtn.Clicked(gtx) {
					openURL("https://github.com/StormyCloudInc/Vanity-Generator/releases/tag/" + version.Version)
					c.menuOpen = false
				}
				if c.menuSiteBtn.Clicked(gtx) {
					openURL("https://stormycloud.org")
					c.menuOpen = false
				}
				if c.menuDonateBtn.Clicked(gtx) {
					openURL("https://stormycloud.org/donate")
					c.menuOpen = false
				}
			}

			if c.copyBtn.Clicked(gtx) {
				if addrs := s.resultText(); addrs != "" {
					gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(addrs))})
					c.copiedAt = gtx.Now
				}
			}

			layoutFrame(gtx, th, s, c)

			e.Frame(gtx.Ops)

			s.mu.Lock()
			needInvalidate := s.running || s.updateDownloading
			s.mu.Unlock()
			if needInvalidate {
				w.Invalidate()
			}
		}
	}
}

// --- State methods ---

func (s *state) updateEstimate() {
	// Find shortest valid prefix for estimate
	shortestLen := 0
	for _, p := range s.prefixes {
		if s.scheme.ValidatePrefix(p) == nil {
			if shortestLen == 0 || len(p) < shortestLen {
				shortestLen = len(p)
			}
		}
	}
	if shortestLen == 0 {
		s.mu.Lock()
		s.estimate = "Awaiting input..."
		s.mu.Unlock()
		return
	}
	attempts := s.scheme.EstimateAttempts(shortestLen)

	// Prefer the speed this machine actually reached with the same setup
	s.mu.Lock()
	keysPerSec := s.speeds[s.speedKey()]
	s.mu.Unlock()
	if keysPerSec == 0 {
		keysPerSec = s.defaultSpeed()
	}

	seconds := attempts / keysPerSec
	s.mu.Lock()
	if seconds < 1 {
		s.estimate = "< 1 second"
	} else {
		s.estimate = "~" + formatDuration(time.Duration(seconds*float64(time.Second)))
	}
	s.mu.Unlock()
}

// speedKey identifies a search setup for remembering its measured speed.
func (s *state) speedKey() string {
	gpuOn := s.useGPU && s.gpuAvailable && s.scheme.SupportsGPU()
	return fmt.Sprintf("%s/%d/%t", s.scheme.Network(), s.cores, gpuOn)
}

// defaultSpeed guesses keys/sec for a setup that has not been measured yet.
// The figures come from an Apple M4 (4 performance + 6 efficiency cores).
func (s *state) defaultSpeed() float64 {
	gpuOn := s.useGPU && s.gpuAvailable && s.scheme.SupportsGPU()
	cores := float64(s.cores)
	switch s.scheme.Network() {
	case address.NetworkTorV3:
		return 4_200_000 * cores
	default:
		speed := 13_000_000 * cores
		if gpuOn {
			speed += 250_000_000
		}
		return speed
	}
}

func (s *state) start(w *app.Window) {
	// Validate all prefixes
	if len(s.prefixes) == 0 {
		return
	}
	for _, p := range s.prefixes {
		if s.scheme.ValidatePrefix(p) != nil {
			return
		}
	}

	s.mu.Lock()
	s.running = true
	s.status = "Searching..."
	s.speed = ""
	s.elapsed = ""
	s.checked = ""
	s.result = ""
	s.results = nil
	s.lastResult = nil
	s.saved = true // no unsaved results yet
	s.matchPrefixes = append([]string(nil), s.prefixes...)
	s.mu.Unlock()

	// s.gpuDevice is a position in the filtered device list; the generator
	// needs the backend's raw device index.
	gpuDeviceIndex := s.gpuDevice
	if s.gpuDevice >= 0 && s.gpuDevice < len(s.gpuDevices) {
		gpuDeviceIndex = s.gpuDevices[s.gpuDevice].Index
	}
	gen := generator.New(s.scheme, s.prefixes, s.cores, s.useGPU, gpuDeviceIndex)
	speedKey := s.speedKey()
	network := s.network
	patterns := append([]string(nil), s.prefixes...)
	ctx, cancel := context.WithCancel(context.Background())

	doneCh := make(chan struct{})
	s.mu.Lock()
	s.gen = gen
	s.cancel = cancel
	s.resultDone = doneCh
	s.mu.Unlock()

	resultCh, statsCh := gen.Start(ctx)

	go func() {
		for stats := range statsCh {
			s.mu.Lock()
			s.speed = formatNumber(stats.KeysPerSec)
			s.elapsed = formatDuration(stats.Elapsed)
			s.checked = formatUint(stats.Checked)
			// Once the average has settled, remember it for the estimate
			settled := stats.Elapsed >= 2*time.Second && stats.KeysPerSec > 0
			if settled {
				s.speeds[speedKey] = stats.KeysPerSec
			}
			s.mu.Unlock()
			if settled {
				s.updateEstimate()
			}
			w.Invalidate()
		}
	}()

	go func() {
		defer close(doneCh)
		const maxResults = 100
		cachedExportsDir, cachedExportsErr := exportDir()
		madeDirs := map[string]bool{}
		var lastInv time.Time
		for result := range resultCh {
			pat := matchedPattern(result.Address, patterns)
			var saveErr error
			if cachedExportsErr != nil {
				saveErr = cachedExportsErr
			} else {
				targetDir := cachedExportsDir
				if pat != "" {
					targetDir = filepath.Join(cachedExportsDir, pat)
					if !madeDirs[targetDir] {
						if err := os.MkdirAll(targetDir, 0700); err != nil {
							saveErr = err
						} else {
							madeDirs[targetDir] = true
						}
					}
				}
				if saveErr == nil {
					addr := result.Candidate.FullAddress()
					if network == address.NetworkTorV3 {
						saveErr = result.Candidate.SaveKeys(filepath.Join(targetDir, addr))
					} else {
						saveErr = result.Candidate.SaveKeys(filepath.Join(targetDir, addr+".dat"))
					}
				}
			}

			s.mu.Lock()
			s.results = append(s.results, result)
			s.lastResult = &s.results[len(s.results)-1]
			s.result = result.Address
			if saveErr != nil {
				s.saved = false
			}
			allSaved := s.saved
			count := len(s.results)
			endless := s.endless
			hitLimit := endless && count >= maxResults
			if hitLimit {
				if allSaved {
					s.status = fmt.Sprintf("Limit reached — %d matches saved to exports", count)
				} else if saveErr != nil {
					s.status = fmt.Sprintf("Limit reached — %d matches found (save error: %s)", count, saveErr)
				} else {
					s.status = fmt.Sprintf("Limit reached — %d matches found (some earlier saves failed)", count)
				}
				s.running = false
			} else {
				if saveErr != nil {
					s.status = fmt.Sprintf("Found %d match(es) — save error: %s", count, saveErr)
				} else if allSaved {
					if pat != "" {
						s.status = fmt.Sprintf("Found %d match(es) in %s — saved to exports/%s", count, formatDuration(result.Duration), pat)
					} else {
						s.status = fmt.Sprintf("Found %d match(es) in %s — saved to exports", count, formatDuration(result.Duration))
					}
				} else {
					s.status = fmt.Sprintf("Found %d match(es) in %s (some earlier saves failed)", count, formatDuration(result.Duration))
				}
				if !endless {
					s.running = false
				}
			}
			s.mu.Unlock()
			if !endless || hitLimit {
				cancel()
				s.updateEstimate()
				w.Invalidate()
				continue
			}
			if time.Since(lastInv) >= 50*time.Millisecond {
				lastInv = time.Now()
				w.Invalidate()
			}
		}
	}()
}

func (s *state) waitResults() {
	s.mu.Lock()
	ch := s.resultDone
	s.mu.Unlock()
	if ch != nil {
		<-ch
	}
}

func (s *state) stop() {
	s.mu.Lock()
	s.running = false
	count := len(s.results)
	if count > 0 {
		if s.saved {
			s.status = fmt.Sprintf("Stopped — %d match(es) saved to exports", count)
		} else {
			s.status = fmt.Sprintf("Stopped — %d match(es) found", count)
		}
	} else {
		s.status = "Stopped"
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	s.updateEstimate()
}

func exportDir() (string, error) {
	// Save into an "exports" folder next to the executable, not the working directory
	exePath, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(filepath.Dir(exePath), "exports")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return dir, nil
}

// matchedPattern returns the longest prefix in patterns that addr starts with
// (used as the subfolder name inside exports/).
func matchedPattern(addr string, patterns []string) string {
	base := strings.TrimSuffix(strings.TrimSuffix(addr, ".b32.i2p"), ".onion")
	best := ""
	for _, p := range patterns {
		if len(p) > len(best) && strings.HasPrefix(base, p) {
			best = p
		}
	}
	return best
}

func saveResult(exportsDir string, network address.Network, r generator.Result, pattern string) error {
	targetDir := exportsDir
	if pattern != "" {
		targetDir = filepath.Join(exportsDir, pattern)
		if err := os.MkdirAll(targetDir, 0700); err != nil {
			return err
		}
	}
	addr := r.Candidate.FullAddress()
	switch network {
	case address.NetworkTorV3:
		return r.Candidate.SaveKeys(filepath.Join(targetDir, addr))
	default:
		return r.Candidate.SaveKeys(filepath.Join(targetDir, addr+".dat"))
	}
}

func (s *state) save() {
	s.mu.Lock()
	results := make([]generator.Result, len(s.results))
	copy(results, s.results)
	network := s.network
	patterns := append([]string(nil), s.matchPrefixes...)
	s.mu.Unlock()
	if len(results) == 0 {
		return
	}

	exportsDir, err := exportDir()
	if err != nil {
		s.mu.Lock()
		s.saved = false
		s.status = "Save error: " + err.Error()
		s.mu.Unlock()
		return
	}

	saved := 0
	var lastErr string
	for _, r := range results {
		pat := matchedPattern(r.Address, patterns)
		if err := saveResult(exportsDir, network, r, pat); err != nil {
			lastErr = err.Error()
			continue
		}
		saved++
	}

	s.mu.Lock()
	if lastErr != "" && saved == 0 {
		s.saved = false
		s.status = "Save error: " + lastErr
	} else if lastErr != "" {
		s.saved = false
		s.status = fmt.Sprintf("%d of %d keys saved to %s (some failed)", saved, len(results), exportsDir)
	} else if saved == 1 {
		s.status = "Keys saved to " + exportsDir
		s.saved = true
	} else {
		s.status = fmt.Sprintf("%d keys saved to %s", saved, exportsDir)
		s.saved = true
	}
	s.mu.Unlock()
}

func (s *state) hasUnsavedResults() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.results) > 0 && !s.saved
}

// resultText returns the found addresses, most recent first, one per line.
func (s *state) resultText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	addrs := make([]string, 0, len(s.results))
	for i := len(s.results) - 1; i >= 0; i-- {
		addrs = append(addrs, s.results[i].Address)
	}
	return strings.Join(addrs, "\n")
}

func (s *state) switchNetwork(n address.Network) {
	switch n {
	case address.NetworkI2P:
		s.network = address.NetworkI2P
		s.scheme = address.I2PScheme{}
	case address.NetworkTorV3:
		s.network = address.NetworkTorV3
		s.scheme = address.TorV3Scheme{}
	}
	s.result = ""
	s.results = nil
	s.lastResult = nil
	s.saved = false
	s.updateEstimate()
}

func (s *state) executeSavePromptAction() {
	switch s.savePromptAction {
	case "switch_i2p":
		s.switchNetwork(address.NetworkI2P)
	case "switch_tor":
		s.switchNetwork(address.NetworkTorV3)
	}
	s.savePromptAction = ""
}

func formatNumber(n float64) string {
	if n >= 1_000_000 {
		return fmt.Sprintf("%.2fM", n/1_000_000)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.1fK", n/1_000)
	}
	return fmt.Sprintf("%.0f", n)
}

// formatAttempts renders an expected attempt count in words, e.g. "1.1 trillion".
func formatAttempts(n float64) string {
	units := []struct {
		size float64
		name string
	}{
		{1e18, "quintillion"},
		{1e15, "quadrillion"},
		{1e12, "trillion"},
		{1e9, "billion"},
		{1e6, "million"},
	}
	if n >= 1e21 {
		return fmt.Sprintf("%.1e", n)
	}
	for _, u := range units {
		if n >= u.size {
			return fmt.Sprintf("%.1f %s", n/u.size, u.name)
		}
	}
	return formatNumber(n)
}

func formatUint(n uint64) string {
	if n >= 1_000_000_000 {
		return fmt.Sprintf("%.2fB", float64(n)/1_000_000_000)
	}
	if n >= 1_000_000 {
		return fmt.Sprintf("%.2fM", float64(n)/1_000_000)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.1fK", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
}

func openURL(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Start()
}

func formatDuration(d time.Duration) string {
	if d < time.Second {
		return "< 1s"
	}
	d = d.Round(time.Second)
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	sec := int(d.Seconds()) % 60

	if h > 24 {
		days := h / 24
		h = h % 24
		return fmt.Sprintf("%dd %dh %dm", days, h, m)
	}
	if h > 0 {
		return fmt.Sprintf("%dh %dm %ds", h, m, sec)
	}
	if m > 0 {
		return fmt.Sprintf("%dm %ds", m, sec)
	}
	return fmt.Sprintf("%ds", sec)
}
