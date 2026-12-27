// Package cli runs a search from the command line, without the window, for
// servers and scripts.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/go-i2p/i2p-vanitygen/internal/address"
	"github.com/go-i2p/i2p-vanitygen/internal/generator"
	"github.com/go-i2p/i2p-vanitygen/internal/gpu"
	"github.com/go-i2p/i2p-vanitygen/internal/version"
)

// Exit codes
const (
	exitFound   = 0
	exitNoMatch = 1 // stopped before a match, or a match could not be saved
	exitUsage   = 2
)

type options struct {
	cli       bool
	network   string
	prefix    string
	suffix    string
	contains  string
	cores     int
	gpu       bool
	gpuDevice int
	listGPUs  bool
	endless   bool
	out       string
	version   bool
}

func newFlags(stderr io.Writer) (*flag.FlagSet, *options) {
	o := &options{}
	fs := flag.NewFlagSet("vanitygenerator", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.BoolVar(&o.cli, "cli", false, "run without the window (any other option does the same)")
	fs.StringVar(&o.network, "network", "i2p", "network to search: i2p or torv3")
	fs.StringVar(&o.prefix, "prefix", "", "prefix to search for; several can be given, separated by commas or spaces")
	fs.StringVar(&o.suffix, "suffix", "", "suffix to search for instead; addresses only end in a or q for i2p, and in ad, id, qd or yd for torv3")
	fs.StringVar(&o.contains, "contains", "", "word to search for anywhere in the address instead")
	fs.IntVar(&o.cores, "cores", runtime.NumCPU(), "number of CPU cores to use; 0 searches on the GPU alone")
	fs.BoolVar(&o.gpu, "gpu", true, "use the GPU if there is one that can do the search")
	fs.IntVar(&o.gpuDevice, "gpu-device", -1, "index of the GPU to use, as -list-gpus shows it; -1 takes the first one")
	fs.BoolVar(&o.listGPUs, "list-gpus", false, "list the usable GPUs and exit")
	fs.BoolVar(&o.endless, "endless", false, "keep searching after the first match, until interrupted")
	fs.StringVar(&o.out, "out", ".", "directory to save the keys in")
	fs.BoolVar(&o.version, "version", false, "print the version and exit")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: vanitygenerator -prefix <prefix> [options]")
		fmt.Fprintln(stderr, "       vanitygenerator -suffix <suffix> [options]")
		fmt.Fprintln(stderr, "       vanitygenerator -contains <word> [options]")
		fmt.Fprintln(stderr, "Without options the app opens its window.")
		fmt.Fprintln(stderr)
		fs.PrintDefaults()
	}
	return fs, o
}

// Wanted reports whether the arguments ask for a command-line run: one of
// the options is among them. Anything else is left to the window, which
// ignores its arguments.
func Wanted(args []string) bool {
	fs, _ := newFlags(io.Discard)
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if name == "h" || name == "help" || fs.Lookup(name) != nil {
			return true
		}
	}
	return false
}

// Main runs the command line on the process's own output streams and
// returns the exit code.
func Main(args []string) int {
	attachConsole()
	return Run(args, os.Stdout, os.Stderr)
}

// Run searches as the arguments say. Matches go to stdout, one per line: the
// address, a tab, and the path its keys were saved to. Everything else goes
// to stderr. Returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	fs, o := newFlags(stderr)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitFound
		}
		return exitUsage
	}
	usage := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "error: "+format+"\n", a...)
		return exitUsage
	}
	if fs.NArg() > 0 {
		return usage("unexpected argument %q (several prefixes go in one -prefix, separated by commas)", fs.Arg(0))
	}
	if o.version {
		fmt.Fprintln(stdout, version.Version)
		return exitFound
	}
	if o.listGPUs {
		return listGPUs(stdout, stderr)
	}

	var scheme address.Scheme
	switch strings.ToLower(o.network) {
	case "i2p":
		scheme = address.I2PScheme{}
	case "torv3", "tor":
		scheme = address.TorV3Scheme{}
	default:
		return usage("unknown network %q (i2p or torv3)", o.network)
	}

	mode, text, given := address.MatchPrefix, o.prefix, 0
	for m, t := range map[address.MatchMode]string{
		address.MatchPrefix:   o.prefix,
		address.MatchSuffix:   o.suffix,
		address.MatchContains: o.contains,
	} {
		if t != "" {
			mode, text = m, t
			given++
		}
	}
	if given > 1 {
		return usage("only one of -prefix, -suffix and -contains can be used at a time")
	}
	patterns := address.ParsePrefixes(text)
	if len(patterns) == 0 {
		return usage("no %s given (for example -prefix hello)", mode.Pattern())
	}
	for _, p := range patterns {
		if err := address.ValidatePattern(scheme, p, mode); err != nil {
			return usage("invalid %s %q: %v", mode.Pattern(), p, err)
		}
	}
	if o.cores < 0 {
		return usage("-cores cannot be negative")
	}

	// Pick the GPU. Not having one is only an error when it was asked for
	// by index, or when it would be the only worker.
	var device *gpu.Device
	useGPU := o.gpu && address.SupportsGPU(scheme, mode)
	if o.gpuDevice >= 0 && !useGPU {
		return usage("-gpu-device needs a search that can use the GPU, with the GPU on")
	}
	if useGPU {
		devices, err := gpu.ListDevices()
		if err != nil {
			fmt.Fprintf(stderr, "listing GPUs: %v\n", err)
		}
		for i, d := range devices {
			if d.Index == o.gpuDevice || o.gpuDevice < 0 && i == 0 {
				device = &devices[i]
			}
		}
		if device == nil && o.gpuDevice >= 0 {
			return usage("no usable GPU with index %d (see -list-gpus)", o.gpuDevice)
		}
	}
	if o.cores == 0 && device == nil {
		return usage("-cores 0 leaves nothing to search with: no GPU is in use")
	}

	if err := os.MkdirAll(o.out, 0700); err != nil {
		fmt.Fprintf(stderr, "error: creating the output directory: %v\n", err)
		return exitNoMatch
	}

	workers := fmt.Sprintf("%d CPU core(s)", o.cores)
	gpuIndex := 0
	if device != nil {
		workers += ", GPU " + device.Name
		gpuIndex = device.Index
	}
	what := strings.Join(patterns, ", ")
	switch mode {
	case address.MatchSuffix:
		what = "addresses ending in " + what
	case address.MatchContains:
		what = "addresses containing " + what
	}
	fmt.Fprintf(stderr, "Searching %s for %s with %s\n", scheme.Network(), what, workers)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	gen := generator.New(scheme, patterns, mode, o.cores, device != nil, gpuIndex)
	results, stats := gen.Start(ctx)
	defer gen.Stop()

	status := newProgress(stderr)
	found, failed, gpuFailed := 0, false, false
	checkGPU := func() {
		if err := gen.GPUError(); err != nil && !gpuFailed && o.cores > 0 {
			gpuFailed = true
			status.clear()
			fmt.Fprintf(stderr, "warning: the GPU stopped, searching on the CPU only: %v\n", err)
		}
	}
search:
	for {
		select {
		case st, ok := <-stats:
			if !ok {
				stats = nil
				continue
			}
			checkGPU()
			status.update(st)
		case res, ok := <-results:
			status.clear()
			if !ok && ctx.Err() == nil {
				// Only workers that have all failed end the search by themselves
				if err := gen.GPUError(); err != nil {
					fmt.Fprintf(stderr, "error: the search stopped: %v\n", err)
				} else {
					fmt.Fprintln(stderr, "error: the search stopped: no worker could run")
				}
				failed = true
				break search
			}
			if !ok {
				fmt.Fprintf(stderr, "Stopped with %d match(es)\n", found)
				break search
			}
			checkGPU() // this match may come before the next stats
			path := filepath.Join(o.out, res.Address)
			if scheme.Network() == address.NetworkI2P {
				path += ".dat"
			}
			if err := res.Candidate.SaveKeys(path); err != nil {
				fmt.Fprintf(stderr, "error: saving %s: %v\n", res.Address, err)
				failed = true
			} else {
				found++
				fmt.Fprintf(stdout, "%s\t%s\n", res.Address, path)
				fmt.Fprintf(stderr, "Found after %s keys in %s\n", formatCount(float64(res.Attempts)), res.Duration.Round(time.Millisecond))
			}
			if !o.endless {
				break search
			}
		}
	}

	if found == 0 || failed {
		return exitNoMatch
	}
	return exitFound
}

func listGPUs(stdout, stderr io.Writer) int {
	devices, err := gpu.ListDevices()
	if err != nil {
		fmt.Fprintf(stderr, "error: listing GPUs: %v\n", err)
		return exitNoMatch
	}
	if len(devices) == 0 {
		fmt.Fprintln(stderr, "no usable GPU found")
		return exitNoMatch
	}
	for _, d := range devices {
		fmt.Fprintf(stdout, "%d\t%s\t%s\n", d.Index, d.Backend, d.Name)
	}
	return exitFound
}

// progress prints the state of the search. On a terminal it rewrites one
// line; anywhere else, such as a log file, it adds a line now and then.
type progress struct {
	w        io.Writer
	terminal bool
	shown    bool      // a line is on the terminal
	last     time.Time // when a line was last added
}

// logInterval is how often a line is added where the output is not a terminal.
const logInterval = 30 * time.Second

func newProgress(w io.Writer) *progress {
	p := &progress{w: w, last: time.Now()}
	if f, ok := w.(*os.File); ok {
		if info, err := f.Stat(); err == nil {
			p.terminal = info.Mode()&os.ModeCharDevice != 0
		}
	}
	return p
}

func (p *progress) update(st generator.Stats) {
	line := fmt.Sprintf("%s keys/sec, %s checked, %s",
		formatCount(st.KeysPerSec), formatCount(float64(st.Checked)), st.Elapsed.Round(time.Second))
	switch {
	case p.terminal:
		fmt.Fprintf(p.w, "\r%-60s", line)
		p.shown = true
	case time.Since(p.last) >= logInterval:
		fmt.Fprintln(p.w, line)
		p.last = time.Now()
	}
}

// clear removes the line from the terminal, to make room for a message.
func (p *progress) clear() {
	if p.shown {
		fmt.Fprintf(p.w, "\r%-60s\r", "")
		p.shown = false
	}
}

func formatCount(n float64) string {
	switch {
	case n >= 1e12:
		return fmt.Sprintf("%.2f T", n/1e12)
	case n >= 1e9:
		return fmt.Sprintf("%.2f B", n/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.2f M", n/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.1f K", n/1e3)
	}
	return fmt.Sprintf("%.0f", n)
}
