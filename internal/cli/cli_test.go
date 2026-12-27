package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/base32"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-i2p/i2p-vanitygen/internal/gpu"
)

// Listing GPUs can run this binary again to probe a device, as it does the app
func TestMain(m *testing.M) {
	if idx, ok := os.LookupEnv(gpu.ProbeEnv); ok {
		os.Exit(gpu.ProbeMain(idx))
	}
	os.Exit(m.Run())
}

func TestWanted(t *testing.T) {
	tests := []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"-psn_0_12345"}, false}, // what a launcher may add
		{[]string{"somefile"}, false},
		{[]string{"-cli"}, true},
		{[]string{"-prefix", "hello"}, true},
		{[]string{"--prefix=hello"}, true},
		{[]string{"-network", "torv3"}, true},
		{[]string{"-h"}, true},
		{[]string{"--help"}, true},
		{[]string{"-version"}, true},
	}
	for _, tt := range tests {
		if got := Wanted(tt.args); got != tt.want {
			t.Errorf("Wanted(%q) = %v, want %v", tt.args, got, tt.want)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	tests := []struct {
		args string
		want string // part of the message
	}{
		{"-cli", "no prefix given"},
		{"-prefix ,", "no prefix given"},
		{"-prefix hello -network bogus", "unknown network"},
		{"-prefix hell0", `invalid prefix "hell0"`},
		{"-prefix ok,n0", `invalid prefix "n0"`},
		{"-prefix hello world", `unexpected argument "world"`},
		{"-prefix hello -cores -1", "cannot be negative"},
		{"-prefix hello -cores 0 -gpu=false", "nothing to search with"},
		{"-prefix hello -cores 0 -network torv3 -gpu=false", "nothing to search with"},
		{"-prefix hello -network torv3 -gpu=false -gpu-device 0", "-gpu-device needs"},
		{"-suffix ,", "no suffix given"},
		{"-prefix hello -suffix alpha", "only one of"},
		{"-suffix hello", `invalid suffix "hello": these addresses only end in a or q`},
		{"-suffix alpha,hello -network torv3", `invalid suffix "alpha": these addresses only end in ad, id, qd or yd`},
		{"-contains he11o", `invalid word "he11o"`},
		{"-contains hello -gpu-device 0", "-gpu-device needs"},
		{"-contains hello -cores 0", "nothing to search with"},
		{"-prefix hello -gpu-device 99", "no usable GPU with index 99"},
		{"-prefix hello -nosuchflag", "flag provided but not defined"},
	}
	for _, tt := range tests {
		var stdout, stderr bytes.Buffer
		code := Run(strings.Fields(tt.args), &stdout, &stderr)
		if code != exitUsage || !strings.Contains(stderr.String(), tt.want) || stdout.Len() != 0 {
			t.Errorf("%q: exit code %d, stdout %q, stderr %q; want code %d and %q",
				tt.args, code, stdout.String(), stderr.String(), exitUsage, tt.want)
		}
	}
}

func TestHelpAndVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"-h"}, &stdout, &stderr); code != 0 || !strings.Contains(stderr.String(), "-prefix") {
		t.Errorf("-h: exit code %d, stderr %q", code, stderr.String())
	}
	stdout.Reset()
	if code := Run([]string{"-version"}, &stdout, &stderr); code != 0 || stdout.String() != "dev\n" {
		t.Errorf("-version: exit code %d, stdout %q", code, stdout.String())
	}
}

func TestSearchOtherModes(t *testing.T) {
	tests := []struct{ network, option, pattern string }{
		{"i2p", "-suffix", "xa"},
		{"i2p", "-contains", "xyz"},
		{"torv3", "-suffix", "xad"},
		{"torv3", "-contains", "xyz"},
	}
	for _, tt := range tests {
		var stdout, stderr bytes.Buffer
		code := Run([]string{"-network", tt.network, tt.option, tt.pattern, "-cores", "2", "-out", t.TempDir()}, &stdout, &stderr)
		addr, _, _ := strings.Cut(stdout.String(), "\t")
		addr, _, _ = strings.Cut(addr, ".")
		if tt.option == "-suffix" && !strings.HasSuffix(addr, tt.pattern) || !strings.Contains(addr, tt.pattern) || code != exitFound {
			t.Errorf("%v: exit code %d, address %q, stderr %q", tt, code, addr, stderr.String())
		}
		if strings.Contains(stderr.String(), "GPU") {
			t.Errorf("%v: a GPU is mentioned, but cannot do this search: %q", tt, stderr.String())
		}
	}
}

// A search on the CPU must save keys for the address it prints.
func TestSearch(t *testing.T) {
	tests := []struct {
		network string
		prefix  string
		files   []string // in the saved path, "" for the path itself
	}{
		{"i2p", "ab,yz", []string{""}},
		{"torv3", "AB yz", []string{"hostname", "hs_ed25519_secret_key", "hs_ed25519_public_key"}},
	}
	for _, tt := range tests {
		dir := filepath.Join(t.TempDir(), "keys")
		var stdout, stderr bytes.Buffer
		code := Run([]string{"-network", tt.network, "-prefix", tt.prefix, "-cores", "2", "-gpu=false", "-out", dir}, &stdout, &stderr)
		if code != exitFound {
			t.Fatalf("%s: exit code %d, stderr %q", tt.network, code, stderr.String())
		}

		// One line: the address, a tab, the path
		addr, path, ok := strings.Cut(strings.TrimSuffix(stdout.String(), "\n"), "\t")
		if !ok || strings.Contains(path, "\n") {
			t.Fatalf("%s: stdout %q", tt.network, stdout.String())
		}
		if !strings.HasPrefix(addr, "ab") && !strings.HasPrefix(addr, "yz") {
			t.Errorf("%s: address %s has neither prefix", tt.network, addr)
		}
		if filepath.Dir(path) != dir || !strings.HasPrefix(filepath.Base(path), addr) {
			t.Errorf("%s: address %s saved to %s, want it in %s", tt.network, addr, path, dir)
		}
		for _, name := range tt.files {
			info, err := os.Stat(filepath.Join(path, name))
			if err != nil {
				t.Errorf("%s: %v", tt.network, err)
			} else if info.Mode().Perm()&0077 != 0 {
				t.Errorf("%s: %s has mode %v, readable by others", tt.network, info.Name(), info.Mode())
			}
		}
		if tt.network == "i2p" {
			// The file starts with the 391-byte destination the address is the hash of
			keys, _ := os.ReadFile(path)
			if len(keys) < 391 {
				t.Fatalf("i2p: key file of %d bytes", len(keys))
			}
			hash := sha256.Sum256(keys[:391])
			if want := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(hash[:])) + ".b32.i2p"; addr != want {
				t.Errorf("i2p: printed %s, the saved keys are for %s", addr, want)
			}
		}
		if tt.network == "torv3" {
			if host, _ := os.ReadFile(filepath.Join(path, "hostname")); strings.TrimSpace(string(host)) != addr {
				t.Errorf("torv3: hostname file has %q, want %s", host, addr)
			}
		}
	}
}

func TestFormatCount(t *testing.T) {
	tests := []struct {
		n    float64
		want string
	}{
		{0, "0"},
		{999, "999"},
		{1500, "1.5 K"},
		{2_340_000, "2.34 M"},
		{7_880_000_000, "7.88 B"},
		{3.2e12, "3.20 T"},
	}
	for _, tt := range tests {
		if got := formatCount(tt.n); got != tt.want {
			t.Errorf("formatCount(%v) = %q, want %q", tt.n, got, tt.want)
		}
	}
}
