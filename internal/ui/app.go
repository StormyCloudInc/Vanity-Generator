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
	"sync/atomic"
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
	longest       string // estimate for the longest prefix alone, set for an endless search
	result        string
	results       []generator.Result // all found results (endless mode)
	lastResult    *generator.Result
	endless      bool // keep searching after first match
	soundEnabled bool // play notification sound when a match is found
	autoSave     bool // save keys as soon as they are found
	saved        bool // true after results have been saved
	cancel        context.CancelFunc
	gen           *generator.Generator
	searchDone    chan struct{} // closed when the search has handled its last match

	// Unsaved results warning
	showSavePrompt   bool
	savePromptAction string // "close", "switch_i2p", "switch_tor"

	// Network & match mode
	network   address.Network
	scheme    address.Scheme
	matchMode address.MatchMode
	resMode   address.MatchMode // mode the current results were searched with

	// Folder keys are saved in; "" means the default one (see defaultKeysDir)
	keysDir        string
	choosingFolder atomic.Bool // the dialog to choose it is open

	// GPU
	gpuAvailable bool
	gpuDevices   []gpu.Device
	useGPU       bool
	gpuDevice    int
	gpuFailed    bool // the GPU stopped during this search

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

	// Start with the settings of the last run
	last := loadSettings(cfg, maxCores)
	c.coreSlider.Value = coresSlider(last.cores, maxCores)
	c.gpuToggle.Value = last.useGPU
	c.endlessToggle.Value = last.endless
	c.soundToggle.Value = last.sound
	c.autoSaveToggle.Value = last.autoSave

	var initScheme address.Scheme
	switch last.network {
	case address.NetworkTorV3:
		initScheme = address.TorV3Scheme{}
	default:
		initScheme = address.I2PScheme{}
	}

	s := &state{
		cores:        last.cores,
		network:      last.network,
		scheme:       initScheme,
		matchMode:    last.match,
		endless:      last.endless,
		soundEnabled: last.sound,
		autoSave:     last.autoSave,
		keysDir:      last.keysDir,
		status:       "Idle",
		estimate:     "Awaiting input...",
		speeds:       map[string]float64{},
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
			s.useGPU = last.useGPU
			s.mu.Unlock()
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

	// saveConfig writes the config with the settings as they are now
	saveConfig := func() {
		if winW >= 300 && winH >= 300 {
			cfg.WindowWidth = winW
			cfg.WindowHeight = winH
		}
		s.settings(last).store(cfg, maxCores)
		s.mu.Lock()
		defer s.mu.Unlock()
		cfg.Speeds = s.speeds
		config.Save(cfg)
	}
	stored := last // the settings in the config file

	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			s.stop()
			s.waitForSearch() // a match may still be on its way to disk
			// Auto-save unsaved results on close
			if s.hasUnsavedResults() {
				s.save()
			}
			saveConfig()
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
					cfg.SkippedVersion = tag
					saveConfig()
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
					saveConfig() // Restart exits without closing the window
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
			// Once the keys are saved, the button shows where they are
			if c.saveBtn.Clicked(gtx) {
				if s.hasUnsavedResults() {
					s.save()
				} else {
					s.openKeysFolder()
				}
			}

			// Handle match mode selector (Prefix / Suffix / Contains)
			if !s.running {
				for i := range c.modeBtns {
					if mode := address.MatchMode(i); c.modeBtns[i].Clicked(gtx) && s.matchMode != mode {
						s.mu.Lock()
						s.matchMode = mode
						s.mu.Unlock()
						s.updateEstimate()
					}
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
				if newCores := sliderCores(c.coreSlider.Value, maxCores); newCores != s.cores {
					s.cores = newCores
					s.updateEstimate()
				}
			}

			// Sync GPU toggle (only relevant for GPU-capable schemes)
			if !s.running && s.gpuAvailable && address.SupportsGPU(s.scheme, s.matchMode) && c.gpuToggle.Value != s.useGPU {
				s.useGPU = c.gpuToggle.Value
				s.updateEstimate()
			}

			// Sync endless toggle
			if !s.running && c.endlessToggle.Value != s.endless {
				s.endless = c.endlessToggle.Value
				s.updateEstimate()
			}

			// Sync sound toggle
			if !s.running && c.soundToggle.Value != s.soundEnabled {
				s.soundEnabled = c.soundToggle.Value
			}

			// Sync auto-save toggle. It is in the menu, which stays open to a
			// running search: matches found from then on are saved, and so
			// are the ones already on screen.
			if c.autoSaveToggle.Value != s.autoSave {
				s.mu.Lock()
				s.autoSave = c.autoSaveToggle.Value
				s.mu.Unlock()
				if s.autoSave && s.hasUnsavedResults() {
					s.save()
				}
			}

			// Store the settings as soon as one changes. Waiting for the window
			// to close would lose them: Quit on macOS ends the program without
			// a DestroyEvent.
			if now := s.settings(last); now != stored {
				stored = now
				saveConfig()
			}

			newPrefix := strings.ToLower(c.prefixEditor.Text())
			if newPrefix != s.prefix {
				s.prefix = newPrefix
				s.prefixes = address.ParsePrefixes(newPrefix)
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
				if c.menuKeysDirBtn.Clicked(gtx) {
					// The dialog blocks until it is closed, so keep it off this loop
					go s.chooseKeysFolder(w)
					c.menuOpen = false
				}
				if c.menuOpenKeysBtn.Clicked(gtx) {
					s.openKeysFolder()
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

// validate returns why the search cannot find an address for pattern, or nil.
func (s *state) validate(pattern string) error {
	return address.ValidatePattern(s.scheme, pattern, s.matchMode)
}

// combinedAttempts returns the expected number of attempts to match ANY of the
// configured valid patterns, accounting for their combined hit probability and
// excluding patterns already covered by a shorter one.
func (s *state) combinedAttempts() float64 {
	var valid []string
	for _, p := range s.prefixes {
		if s.validate(p) == nil {
			valid = append(valid, p)
		}
	}
	totalProb := 0.0
	for _, p := range valid {
		covered := false
		for _, other := range valid {
			if len(other) < len(p) && s.matchMode.Index(p, other) >= 0 {
				covered = true
				break
			}
		}
		if covered {
			continue
		}
		a := address.EstimateAttempts(s.scheme, p, s.matchMode)
		if a > 0 {
			totalProb += 1.0 / a
		}
	}
	if totalProb <= 0 {
		return 0
	}
	attempts := 1.0 / totalProb
	if attempts < 1 {
		return 1
	}
	return attempts
}

func formatEstSeconds(seconds float64) string {
	if seconds < 1 {
		return "< 1s"
	}
	// Format >= 1 year directly in years to avoid overflowing time.Duration (~292 years).
	const secondsPerYear = 365.25 * 86400
	if seconds >= secondsPerYear {
		years := seconds / secondsPerYear
		if years >= 1e6 {
			return fmt.Sprintf("~%.1e yrs", years)
		}
		if years >= 1000 {
			return fmt.Sprintf("~%s yrs", formatNumber(years))
		}
		return fmt.Sprintf("~%.1f yrs", years)
	}
	return "~" + formatDuration(time.Duration(seconds*float64(time.Second)))
}

func (s *state) updateEstimate() {
	anyAttempts := s.combinedAttempts()
	if anyAttempts == 0 {
		s.mu.Lock()
		s.estimate = "Awaiting input..."
		s.longest = ""
		s.mu.Unlock()
		return
	}

	maxAttempts := 0.0
	for _, p := range s.prefixes {
		if s.validate(p) == nil {
			if a := address.EstimateAttempts(s.scheme, p, s.matchMode); a > maxAttempts {
				maxAttempts = a
			}
		}
	}

	// Prefer the speed this machine actually reached with the same setup
	s.mu.Lock()
	keysPerSec := s.speeds[s.speedKey()]
	if keysPerSec == 0 {
		keysPerSec = s.defaultSpeed()
	}
	s.mu.Unlock()

	// A search stops at its first match, so that is the wait to show. An
	// endless search goes on, and the longest prefix is the last to turn up.
	est := formatEstSeconds(anyAttempts / keysPerSec)
	longest := ""
	if maxEst := formatEstSeconds(maxAttempts / keysPerSec); s.endless && maxEst != est {
		longest = maxEst
	}
	s.mu.Lock()
	s.estimate = est
	s.longest = longest
	s.mu.Unlock()
}

// gpuOn reports whether the GPU takes part in the running search or, if there is
// none, whether it will in the next one, which tries it again after a failure.
func (s *state) gpuOn() bool {
	return s.useGPU && s.gpuAvailable && address.SupportsGPU(s.scheme, s.matchMode) && !(s.running && s.gpuFailed)
}

// speedKey identifies a search setup for remembering its measured speed.
func (s *state) speedKey() string {
	if s.matchMode != address.MatchPrefix {
		return fmt.Sprintf("%s/%d/%s", s.scheme.Network(), s.cores, s.matchMode)
	}
	return fmt.Sprintf("%s/%d/%t", s.scheme.Network(), s.cores, s.gpuOn())
}

// defaultSpeed guesses keys/sec for a setup that has not been measured yet.
// The figures come from an Apple M4 (4 performance + 6 efficiency cores).
func (s *state) defaultSpeed() float64 {
	perCore := map[address.Network]map[address.MatchMode]float64{
		address.NetworkI2P: {
			address.MatchPrefix:   21_000_000,
			address.MatchSuffix:   8_000_000,
			address.MatchContains: 6_500_000,
		},
		address.NetworkTorV3: {
			address.MatchPrefix:   4_200_000,
			address.MatchSuffix:   1_800_000,
			address.MatchContains: 3_300_000,
		},
	}
	network := s.scheme.Network()
	speed := perCore[network][s.matchMode] * float64(s.cores)
	if s.gpuOn() && network == address.NetworkTorV3 {
		speed += 140_000_000
	} else if s.gpuOn() {
		speed += 490_000_000
	}
	return speed
}

func (s *state) start(w *app.Window) {
	// Validate all patterns
	if len(s.prefixes) == 0 {
		return
	}
	for _, p := range s.prefixes {
		if s.validate(p) != nil {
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
	s.saved = false
	s.gpuFailed = false // it gets another chance
	s.gen = nil         // what the last search still sends no longer counts
	s.matchPrefixes = append([]string(nil), s.prefixes...)
	s.resMode = s.matchMode
	s.mu.Unlock()
	s.updateEstimate()

	// s.gpuDevice is a position in the filtered device list; the generator
	// needs the backend's raw device index.
	gpuDeviceIndex := s.gpuDevice
	if s.gpuDevice >= 0 && s.gpuDevice < len(s.gpuDevices) {
		gpuDeviceIndex = s.gpuDevices[s.gpuDevice].Index
	}
	gen := generator.New(s.scheme, s.prefixes, s.matchMode, s.cores, s.useGPU, gpuDeviceIndex)
	speedKey := s.speedKey()
	soundEnabled := s.soundEnabled
	network := s.network
	ctx, cancel := context.WithCancel(context.Background())

	searchDone := make(chan struct{})
	s.mu.Lock()
	s.gen = gen
	s.cancel = cancel
	s.searchDone = searchDone
	s.mu.Unlock()

	started := time.Now()
	resultCh, statsCh := gen.Start(ctx)

	go func() {
		// The speed is an average over the last 2 seconds
		settledAt := 2 * time.Second
		gpuFailed := false
		for stats := range statsCh {
			s.mu.Lock()
			if s.gen != gen {
				s.mu.Unlock()
				continue
			}
			if err := gen.GPUError(); err != nil && !gpuFailed && s.running {
				gpuFailed = true
				s.gpuFailed = true
				s.status = "Searching on the CPU only, the GPU stopped: " + err.Error()
				// What comes next is the speed of another setup, once the
				// average no longer includes the GPU
				speedKey = s.speedKey()
				settledAt = time.Since(started) + 2*time.Second
			}
			s.speed = formatNumber(stats.KeysPerSec)
			s.elapsed = formatDuration(stats.Elapsed)
			s.checked = formatUint(stats.Checked)
			// Once the average has settled, remember it for the estimate
			settled := stats.Elapsed >= settledAt && stats.KeysPerSec > 0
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
		defer close(searchDone)
		var lastSound time.Time
		for result := range resultCh {
			over := s.found(result, network)
			if soundEnabled && time.Since(lastSound) >= 2*time.Second {
				lastSound = time.Now()
				go playMatchSound()
			}
			if over {
				cancel()
				s.updateEstimate()
			}
			w.Invalidate()
		}
		s.ended(ctx, gen.GPUError())
		w.Invalidate()
	}()
}

// ended handles the end of the search that ctx belongs to. Nothing is left to do
// if it was stopped; it ends by itself only if all its workers have failed.
func (s *state) ended(ctx context.Context, gpuErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	s.running = false
	s.status = "The search failed"
	if gpuErr != nil {
		s.status += ": " + gpuErr.Error()
	}
}

// found adds a match to the results, first saving its keys if auto-save is
// on. It reports whether the search is over: after the first match, or in an
// endless search once the list is full.
func (s *state) found(result generator.Result, network address.Network) (over bool) {
	const maxResults = 100

	s.mu.Lock()
	autoSave := s.autoSave
	s.mu.Unlock()
	var dir string
	var saveErr error
	if autoSave {
		if dir, saveErr = s.makeKeysFolder(); saveErr == nil {
			saveErr = saveKeys(dir, network, result)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.results = append(s.results, result)
	s.lastResult = &s.results[len(s.results)-1]
	s.result = result.Address
	count := len(s.results)
	// Saved means all of them: one that failed earlier still needs saving
	s.saved = autoSave && saveErr == nil && (count == 1 || s.saved)

	over = !s.endless || count >= maxResults
	if s.endless && over {
		s.status = fmt.Sprintf("Limit reached — %d matches found", count)
	} else {
		s.status = fmt.Sprintf("Found %d match(es) in %s", count, formatDuration(result.Duration))
		if s.gpuFailed && !over {
			s.status += ", the GPU stopped"
		}
	}
	switch {
	case saveErr != nil:
		s.status += ", not saved: " + saveErr.Error()
	case s.saved:
		s.status += ", saved to " + displayPath(dir)
	}
	if over {
		s.running = false
	}
	return over
}

// waitForSearch returns once a stopped search has handled its last match. It
// gives up after a few seconds, so that a search that hangs cannot keep the
// program from closing.
func (s *state) waitForSearch() {
	s.mu.Lock()
	done := s.searchDone
	s.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
}

// saveKeys writes the keys of a match into dir: a .dat file for I2P, a hidden
// service directory for Tor.
func saveKeys(dir string, network address.Network, r generator.Result) error {
	name := r.Candidate.FullAddress()
	if network != address.NetworkTorV3 {
		name += ".dat"
	}
	return r.Candidate.SaveKeys(filepath.Join(dir, name))
}

func (s *state) stop() {
	s.mu.Lock()
	s.running = false
	count := len(s.results)
	if count > 0 && s.saved {
		s.status = fmt.Sprintf("Stopped — %d match(es) saved", count)
	} else if count > 0 {
		s.status = fmt.Sprintf("Stopped — %d match(es) found", count)
	} else {
		s.status = "Stopped"
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	s.updateEstimate()
}

func (s *state) save() {
	s.mu.Lock()
	results := make([]generator.Result, len(s.results))
	copy(results, s.results)
	network := s.network
	s.mu.Unlock()
	if len(results) == 0 {
		return
	}

	dir, err := s.makeKeysFolder()
	if err != nil {
		s.mu.Lock()
		s.status = "Save error: " + err.Error()
		s.mu.Unlock()
		return
	}

	saved := 0
	var lastErr string
	for _, r := range results {
		if err := saveKeys(dir, network, r); err != nil {
			lastErr = err.Error()
			continue
		}
		saved++
	}

	s.mu.Lock()
	if lastErr != "" && saved == 0 {
		s.status = "Save error: " + lastErr
	} else if lastErr != "" {
		s.status = fmt.Sprintf("%d of %d keys saved to %s (some failed)", saved, len(results), displayPath(dir))
	} else {
		if saved == 1 {
			s.status = "Keys saved to " + displayPath(dir)
		} else {
			s.status = fmt.Sprintf("%d keys saved to %s", saved, displayPath(dir))
		}
		// A match that arrived in the meantime is not among them
		s.saved = len(s.results) == len(results)
	}
	s.mu.Unlock()
}

// sliderCores is the number of cores the core slider selects at a position
// from 0 to 1.
func sliderCores(value float32, maxCores int) int {
	cores := int(value*float32(maxCores-1)+0.5) + 1
	return min(max(cores, 1), maxCores)
}

// coresSlider is the slider position that selects the given number of cores.
func coresSlider(cores, maxCores int) float32 {
	if maxCores <= 1 {
		return 1
	}
	return float32(cores-1) / float32(maxCores-1)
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
