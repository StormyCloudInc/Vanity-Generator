// Command gpubench checks and measures the I2P GPU search from a terminal,
// for machines that have a GPU but no display to run the app on.
package main

import (
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/go-i2p/i2p-vanitygen/internal/destination"
	"github.com/go-i2p/i2p-vanitygen/internal/gpu"
)

func main() {
	// GPU probe subprocess mode, as in the app
	if idx, ok := os.LookupEnv(gpu.ProbeEnv); ok {
		os.Exit(gpu.ProbeMain(idx))
	}

	seconds := flag.Int("seconds", 10, "how long to measure each device")
	backend := flag.String("backend", "", "test only this backend: metal, opencl or hip (default: all)")
	only := flag.Int("device", -1, "index of the one device to test (default: all)")
	prefixCount := flag.Int("prefixes", 1, "number of distinct prefixes for the speed test (1-32)")
	flag.Parse()
	const alphabet = "zyxwvutsrqponmlkjihgfedcba234567"
	if *prefixCount < 1 || *prefixCount > len(alphabet) {
		fmt.Fprintln(os.Stderr, "-prefixes must be between 1 and 32")
		os.Exit(2)
	}
	prefixes := make([]string, *prefixCount)
	for i := range prefixes {
		prefixes[i] = alphabet[i:i+1] + "zzzzzzzzzzz"
	}

	// A backend that is not wanted is not started at all
	wanted := func(name string) bool {
		return *backend == "" || strings.EqualFold(*backend, name)
	}
	var targets []target
	if wanted("metal") || wanted("opencl") {
		devices, err := gpu.ListDevices()
		if err != nil {
			fmt.Fprintln(os.Stderr, "listing devices:", err)
		}
		for _, d := range devices {
			targets = append(targets, target{d, gpu.NewWorker})
		}
	}
	if wanted("hip") {
		devices, err := gpu.ListHIPDevices()
		if err != nil && strings.EqualFold(*backend, "hip") {
			fmt.Fprintln(os.Stderr, "HIP:", err)
		} else if err != nil {
			fmt.Println("HIP not used:", err)
		}
		for _, d := range devices {
			targets = append(targets, target{d, gpu.NewHIPWorker})
		}
	}
	if len(targets) == 0 {
		fmt.Fprintln(os.Stderr, "no usable GPU device found")
		os.Exit(1)
	}
	for _, t := range targets {
		fmt.Printf("%s device %d: %s\n", t.Backend, t.Index, t.Name)
	}

	failed := false
	for _, t := range targets {
		if !wanted(t.Backend) || *only >= 0 && t.Index != *only {
			continue
		}
		fmt.Printf("\n%s device %d: %s\n", t.Backend, t.Index, t.Name)
		if err := t.verify(); err != nil {
			fmt.Println("  check FAILED:", err)
			failed = true
			continue
		}
		if err := t.measure(time.Duration(*seconds)*time.Second, prefixes); err != nil {
			fmt.Println("  speed FAILED:", err)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}

// target is a device together with the backend to run it with.
type target struct {
	gpu.Device
	newWorker func(gpu.WorkerConfig) (*gpu.Worker, error)
}

// verify searches for short prefixes, one of them a lot more common than the
// other, and checks every match the GPU reports against the address computed
// on the CPU.
func (t target) verify() error {
	const wanted, limit = 8, 1 << 31
	prefixes := []string{"aaaa", "zz"}

	dest, err := destination.NewRandom()
	if err != nil {
		return err
	}
	w, err := t.newWorker(gpu.WorkerConfig{DeviceIndex: t.Index, Template: dest.SearchTemplate(), Prefixes: prefixes})
	if err != nil {
		return err
	}
	defer w.Close()

	// Start below a change of the counter's high half, to cover both sides
	counter := uint64(1<<32 - 1<<24)
	var checked uint64
	matches := make([]int, len(prefixes))
	for slices.Min(matches) < wanted {
		if checked > limit {
			return fmt.Errorf("%d matches of %q in %d hashes", matches, prefixes, checked)
		}
		res, err := w.RunBatch(counter)
		if err != nil {
			return err
		}
		counter += res.Checked
		checked += res.Checked
		for _, match := range res.Matches {
			dest.SetCounter(match)
			addr := dest.B32Address()
			i := slices.IndexFunc(prefixes, func(p string) bool { return strings.HasPrefix(addr, p) })
			if i < 0 {
				return fmt.Errorf("GPU match at counter %#x has address %s, wanted one of %q", match, addr, prefixes)
			}
			matches[i]++
		}
	}
	fmt.Printf("  check ok: %d GPU matches confirmed on the CPU\n", matches[0]+matches[1])
	return nil
}

// measure runs a search that will not finish and reports its speed.
func (t target) measure(duration time.Duration, prefixes []string) error {
	dest, err := destination.NewRandom()
	if err != nil {
		return err
	}
	w, err := t.newWorker(gpu.WorkerConfig{DeviceIndex: t.Index, Template: dest.SearchTemplate(), Prefixes: prefixes})
	if err != nil {
		return err
	}
	defer w.Close()

	// The first second is left out, while the batch size settles
	const warmup = time.Second
	var counter, checked, batch uint64
	var start time.Time
	for begin := time.Now(); time.Since(begin) < warmup+duration; {
		res, err := w.RunBatch(counter)
		if err != nil {
			return err
		}
		counter += res.Checked
		if start.IsZero() {
			if time.Since(begin) >= warmup {
				start = time.Now()
			}
			continue
		}
		checked += res.Checked
		batch = max(batch, res.Checked)
	}
	rate := float64(checked) / time.Since(start).Seconds()
	fmt.Printf("  speed: %.1f MH/s (%.3f GH/s), %d hashes per batch\n", rate/1e6, rate/1e9, batch)
	return nil
}
