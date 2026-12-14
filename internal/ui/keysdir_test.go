package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/go-i2p/i2p-vanitygen/internal/address"
	"github.com/go-i2p/i2p-vanitygen/internal/generator"
)

func TestInAppBundle(t *testing.T) {
	for dir, want := range map[string]bool{
		"/Applications/Vanity Domain Generator.app/Contents/MacOS": true,
		"/Users/me/Downloads/Renamed.app/Contents/MacOS":           true,
		"/Users/me/git/Vanity-Generator":                           false,
		"/usr/local/bin":                                           false,
		"/Users/me/Some.app/Contents/Resources":                    false,
	} {
		if got := inAppBundle(dir); got != want {
			t.Errorf("inAppBundle(%q) = %t, want %t", dir, got, want)
		}
	}
}

func TestDefaultKeysDir(t *testing.T) {
	// The test program is not in an app bundle, so keys go next to it
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	got, err := defaultKeysDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Dir(exe); got != want {
		t.Errorf("the default keys folder is %q, want %q", got, want)
	}
	if got, _ := (&state{}).keysFolder(); got != filepath.Dir(exe) {
		t.Errorf("with no folder chosen, keys go to %q", got)
	}
}

func TestDisplayPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the home folder comes from other variables on Windows")
	}
	t.Setenv("HOME", "/Users/me")
	for dir, want := range map[string]string{
		"/Users/me":             "~",
		"/Users/me/Vanity Keys": "~/Vanity Keys",
		"/Users/meg/keys":       "/Users/meg/keys",
		"/Volumes/Stick/keys":   "/Volumes/Stick/keys",
	} {
		if got := displayPath(dir); got != want {
			t.Errorf("displayPath(%q) = %q, want %q", dir, got, want)
		}
	}
}

func TestShorten(t *testing.T) {
	for text, want := range map[string]string{
		"Vanity Keys":        "Vanity Keys",
		"exactly 14 chr":     "exactly 14 chr",
		"a much longer name": "a much longer…",
		"schlüssel für i2p":  "schlüssel für…",
	} {
		if got := shorten(text, 14); got != want {
			t.Errorf("shorten(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestSaveToChosenFolder(t *testing.T) {
	// The chosen folder does not exist yet: saving creates it
	dir := filepath.Join(t.TempDir(), "my keys")
	for network, scheme := range map[address.Network]address.Scheme{
		address.NetworkI2P:   address.I2PScheme{},
		address.NetworkTorV3: address.TorV3Scheme{},
	} {
		candidate, err := scheme.NewCandidate()
		if err != nil {
			t.Fatal(err)
		}
		s := &state{network: network, keysDir: dir, results: []generator.Result{{Candidate: candidate}}}
		s.save()
		if !s.saved {
			t.Fatalf("%v keys were not saved: %s", network, s.status)
		}
		if !strings.Contains(s.status, "my keys") {
			t.Errorf("the status does not say where the keys went: %q", s.status)
		}
		name := candidate.FullAddress()
		if network == address.NetworkI2P {
			name += ".dat"
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%v keys are not in the chosen folder: %v", network, err)
		}
	}
	if info, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0700 {
		t.Errorf("the keys folder is open to others: %v", info.Mode().Perm())
	}
}

func TestSaveToFolderThatCannotBeMade(t *testing.T) {
	// A file is in the way of the folder
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0600); err != nil {
		t.Fatal(err)
	}
	candidate, err := address.I2PScheme{}.NewCandidate()
	if err != nil {
		t.Fatal(err)
	}
	s := &state{keysDir: filepath.Join(blocked, "keys"), results: []generator.Result{{Candidate: candidate}}}
	s.save()
	if s.saved || !strings.HasPrefix(s.status, "Save error: ") {
		t.Errorf("saving under a file: saved = %t, status = %q", s.saved, s.status)
	}
}
