package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"gioui.org/app"
	"gioui.org/unit"

	"github.com/go-i2p/i2p-vanitygen/internal/address"
	"github.com/go-i2p/i2p-vanitygen/internal/config"
	"github.com/go-i2p/i2p-vanitygen/internal/generator"
	"github.com/go-i2p/i2p-vanitygen/internal/gpu"
	"github.com/go-i2p/i2p-vanitygen/internal/ui"
	"github.com/go-i2p/i2p-vanitygen/internal/updater"
)

func main() {
	// GPU probe subprocess mode: compile/run a test kernel on one device and
	// exit. Isolates driver compiler crashes from the main app.
	if idx, ok := os.LookupEnv(gpu.ProbeEnv); ok {
		os.Exit(gpu.ProbeMain(idx))
	}

	cliMode := flag.Bool("cli", false, "run in headless CLI mode without GUI")
	netFlag := flag.String("network", "i2p", "target network: i2p or torv3")
	prefixFlag := flag.String("prefix", "", "comma- or space-separated vanity prefix(es) to search for (enables CLI mode)")
	coresFlag := flag.Int("cores", runtime.NumCPU(), "number of CPU worker cores")
	gpuFlag := flag.Bool("gpu", true, "use GPU acceleration for I2P searches if available")
	endlessFlag := flag.Bool("endless", false, "keep searching after finding a match")
	outFlag := flag.String("out", "", "output directory for exported keys (default: exports/ next to executable)")
	flag.Parse()

	if *cliMode || *prefixFlag != "" {
		os.Exit(runCLI(*netFlag, *prefixFlag, *coresFlag, *gpuFlag, *endlessFlag, *outFlag))
	}

	updater.Cleanup()

	go func() {
		w := new(app.Window)
		w.Option(app.Title("Vanity Domain Generator"))
		// Restore the last window size; the OS clamps it to the screen if
		// needed, so small displays keep whatever fits.
		width, height := unit.Dp(480), unit.Dp(840)
		if cfg := config.Load(); cfg.WindowWidth >= 300 && cfg.WindowHeight >= 300 {
			width, height = unit.Dp(cfg.WindowWidth), unit.Dp(cfg.WindowHeight)
		}
		w.Option(app.Size(width, height))
		if err := ui.Run(w); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}()
	app.Main()
}

func runCLI(networkName, rawPrefixes string, cores int, useGPU, endless bool, outDir string) int {
	net := address.ParseNetwork(strings.ToLower(networkName))
	var scheme address.Scheme
	switch net {
	case address.NetworkTorV3:
		scheme = address.TorV3Scheme{}
	default:
		scheme = address.I2PScheme{}
	}

	fields := strings.FieldsFunc(strings.ToLower(rawPrefixes), func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	seen := make(map[string]struct{}, len(fields))
	var patterns []string
	for _, p := range fields {
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		patterns = append(patterns, p)
	}
	if len(patterns) == 0 {
		fmt.Fprintln(os.Stderr, "error: -prefix is required in CLI mode (e.g. -prefix hello)")
		return 2
	}
	for _, p := range patterns {
		if err := scheme.ValidatePrefix(p); err != nil {
			fmt.Fprintf(os.Stderr, "error: invalid prefix %q: %v\n", p, err)
			return 2
		}
	}
	if cores < 1 {
		cores = 1
	}

	if outDir == "" {
		exePath, err := os.Executable()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		outDir = filepath.Join(filepath.Dir(exePath), "exports")
	}
	if err := os.MkdirAll(outDir, 0700); err != nil {
		fmt.Fprintf(os.Stderr, "error creating output directory: %v\n", err)
		return 1
	}

	gpuDevice := 0
	gpuActive := false
	if useGPU && scheme.SupportsGPU() && gpu.Available() {
		if devs, err := gpu.ListDevices(); err == nil && len(devs) > 0 {
			gpuDevice = devs[0].Index
			gpuActive = true
		}
	}

	fmt.Fprintf(os.Stderr, "Searching %s for %v with %d CPU core(s) (gpu=%t)...\n",
		net, patterns, cores, gpuActive)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	gen := generator.New(scheme, patterns, cores, gpuActive, gpuDevice)
	resultCh, statsCh := gen.Start(ctx)

	go func() {
		for st := range statsCh {
			fmt.Fprintf(os.Stderr, "\rSpeed: %.2fM keys/s | Checked: %d | Elapsed: %s   ",
				st.KeysPerSec/1e6, st.Checked, st.Elapsed.Round(time.Second))
		}
	}()

	found := 0
	for res := range resultCh {
		found++
		targetDir := outDir
		base := strings.TrimSuffix(strings.TrimSuffix(res.Address, ".b32.i2p"), ".onion")
		bestPat := ""
		for _, p := range patterns {
			if len(p) > len(bestPat) && strings.HasPrefix(base, p) {
				bestPat = p
			}
		}
		if bestPat != "" {
			targetDir = filepath.Join(outDir, bestPat)
			_ = os.MkdirAll(targetDir, 0700)
		}
		var savePath string
		if net == address.NetworkTorV3 {
			savePath = filepath.Join(targetDir, res.Address)
		} else {
			savePath = filepath.Join(targetDir, res.Address+".dat")
		}
		if err := res.Candidate.SaveKeys(savePath); err != nil {
			fmt.Fprintf(os.Stderr, "\nerror saving %s: %v\n", res.Address, err)
		} else {
			fmt.Fprintf(os.Stdout, "%s -> %s (attempts=%d, duration=%s)\n",
				res.Address, savePath, res.Attempts, res.Duration.Round(time.Millisecond))
		}
		if !endless {
			stop()
			break
		}
	}
	fmt.Fprintln(os.Stderr)
	if found == 0 {
		return 1
	}
	return 0
}
