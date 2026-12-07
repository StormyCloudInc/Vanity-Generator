// Command gpubench checks and measures the I2P GPU search from a terminal,
// for machines that have a GPU but no display to run the app on.
package main

import (
	"flag"
	"fmt"
	"os"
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
	only := flag.Int("device", -1, "index of the one device to test (default: all)")
	flag.Parse()

	devices, err := gpu.ListDevices()
	if err != nil {
		fmt.Fprintln(os.Stderr, "listing devices:", err)
		os.Exit(1)
	}
	if len(devices) == 0 {
		fmt.Fprintln(os.Stderr, "no usable GPU device found")
		os.Exit(1)
	}
	for _, d := range devices {
		fmt.Printf("device %d: %s (%s)\n", d.Index, d.Name, d.Backend)
	}

	failed := false
	for _, d := range devices {
		if *only >= 0 && d.Index != *only {
			continue
		}
		fmt.Printf("\ndevice %d: %s\n", d.Index, d.Name)
		if err := verify(d.Index); err != nil {
			fmt.Println("  check FAILED:", err)
			failed = true
			continue
		}
		if err := measure(d.Index, time.Duration(*seconds)*time.Second); err != nil {
			fmt.Println("  speed FAILED:", err)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}

// verify searches for a short prefix and checks every match the GPU reports
// against the address computed on the CPU.
func verify(device int) error {
	const prefix, wanted, limit = "aaaa", 8, 1 << 30

	dest, err := destination.NewRandom()
	if err != nil {
		return err
	}
	w, err := gpu.NewWorker(gpu.WorkerConfig{DeviceIndex: device, Template: dest.SearchTemplate(), Prefix: prefix})
	if err != nil {
		return err
	}
	defer w.Close()

	// Start below a change of the counter's high half, to cover both sides
	counter := uint64(1<<32 - 1<<24)
	var checked uint64
	for matches := 0; matches < wanted; {
		if checked > limit {
			return fmt.Errorf("%d matches in %d hashes, expected about %d", matches, checked, checked>>(5*len(prefix)))
		}
		res, err := w.RunBatch(counter)
		if err != nil {
			return err
		}
		counter += res.Checked
		checked += res.Checked
		if !res.Found {
			continue
		}
		dest.SetCounter(res.MatchCounter)
		if addr := dest.B32Address(); !strings.HasPrefix(addr, prefix) {
			return fmt.Errorf("GPU match at counter %#x has address %s, wanted prefix %q", res.MatchCounter, addr, prefix)
		}
		matches++
	}
	fmt.Printf("  check ok: %d GPU matches confirmed on the CPU\n", wanted)
	return nil
}

// measure runs a search that will not finish and reports its speed.
func measure(device int, duration time.Duration) error {
	dest, err := destination.NewRandom()
	if err != nil {
		return err
	}
	w, err := gpu.NewWorker(gpu.WorkerConfig{DeviceIndex: device, Template: dest.SearchTemplate(), Prefix: "zzzzzzzzzzzz"})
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
