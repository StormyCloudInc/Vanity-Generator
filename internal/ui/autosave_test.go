package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-i2p/i2p-vanitygen/internal/address"
	"github.com/go-i2p/i2p-vanitygen/internal/generator"
)

// newMatch returns a result as a search for the network would deliver it, and
// the name its keys are saved under.
func newMatch(t *testing.T, network address.Network) (generator.Result, string) {
	t.Helper()
	var scheme address.Scheme = address.I2PScheme{}
	if network == address.NetworkTorV3 {
		scheme = address.TorV3Scheme{}
	}
	candidate, err := scheme.NewCandidate()
	if err != nil {
		t.Fatal(err)
	}
	name := candidate.FullAddress()
	if network != address.NetworkTorV3 {
		name += ".dat"
	}
	return generator.Result{Candidate: candidate, Address: candidate.FullAddress()}, name
}

func TestAutoSave(t *testing.T) {
	// The keys folder does not exist yet: the first match creates it
	dir := filepath.Join(t.TempDir(), "my keys")
	for _, network := range []address.Network{address.NetworkI2P, address.NetworkTorV3} {
		match, name := newMatch(t, network)
		s := &state{network: network, keysDir: dir, autoSave: true, running: true}
		if !s.found(match, network) {
			t.Errorf("%v: the search goes on after its only match", network)
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%v keys are not in the keys folder: %v", network, err)
		}
		if !s.saved || s.hasUnsavedResults() || len(s.results) != 1 || s.running {
			t.Errorf("%v: saved = %t, %d results, running = %t", network, s.saved, len(s.results), s.running)
		}
		if !strings.HasSuffix(s.status, ", saved to "+displayPath(dir)) {
			t.Errorf("the status does not say where the keys went: %q", s.status)
		}
	}
}

func TestAutoSaveOff(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my keys")
	match, _ := newMatch(t, address.NetworkI2P)
	s := &state{keysDir: dir, running: true}
	s.found(match, address.NetworkI2P)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("a match was saved without being asked to: %v", err)
	}
	if !s.hasUnsavedResults() || strings.Contains(s.status, "saved") {
		t.Errorf("saved = %t, status = %q", s.saved, s.status)
	}
}

func TestAutoSaveFailure(t *testing.T) {
	// A file is in the way of the keys folder, then the folder is changed
	// to one that works
	tmp := t.TempDir()
	blocked := filepath.Join(tmp, "file")
	if err := os.WriteFile(blocked, nil, 0600); err != nil {
		t.Fatal(err)
	}
	first, firstName := newMatch(t, address.NetworkI2P)
	second, secondName := newMatch(t, address.NetworkI2P)
	s := &state{keysDir: filepath.Join(blocked, "keys"), autoSave: true, endless: true, running: true}

	if s.found(first, address.NetworkI2P) {
		t.Error("an endless search stopped at its first match")
	}
	if len(s.results) != 1 || s.saved || !strings.Contains(s.status, ", not saved: ") {
		t.Fatalf("after a failed save: %d results, saved = %t, status = %q", len(s.results), s.saved, s.status)
	}

	// The second match is saved, but the first still is not
	s.keysDir = filepath.Join(tmp, "keys")
	s.found(second, address.NetworkI2P)
	if _, err := os.Stat(filepath.Join(s.keysDir, secondName)); err != nil {
		t.Errorf("the second match was not saved: %v", err)
	}
	if !s.hasUnsavedResults() || strings.Contains(s.status, "saved") {
		t.Errorf("one match is unsaved, but saved = %t and the status is %q", s.saved, s.status)
	}
	s.stop()
	if s.status != "Stopped — 2 match(es) found" {
		t.Errorf("status after stopping = %q", s.status)
	}

	// Saving by hand catches up
	s.save()
	if _, err := os.Stat(filepath.Join(s.keysDir, firstName)); err != nil || s.hasUnsavedResults() {
		t.Errorf("the first match is still unsaved: %v", err)
	}
}

func TestAutoSaveEndless(t *testing.T) {
	s := &state{keysDir: t.TempDir(), autoSave: true, endless: true, running: true}
	for range 3 {
		match, _ := newMatch(t, address.NetworkI2P)
		if s.found(match, address.NetworkI2P) {
			t.Fatal("an endless search stopped before its limit")
		}
	}
	if files, _ := os.ReadDir(s.keysDir); len(files) != 3 || !s.saved || !s.running {
		t.Errorf("%d files for 3 matches, saved = %t, running = %t", len(files), s.saved, s.running)
	}
	s.stop()
	if s.status != "Stopped — 3 match(es) saved" {
		t.Errorf("status after stopping = %q", s.status)
	}

	// The list is full at 100 matches
	match, _ := newMatch(t, address.NetworkI2P)
	s.results = append(s.results, make([]generator.Result, 96)...)
	if !s.found(match, address.NetworkI2P) || !strings.HasPrefix(s.status, "Limit reached — 100 matches found") {
		t.Errorf("the search goes on with a full list: %q", s.status)
	}
}

func TestWaitForSearch(t *testing.T) {
	s := &state{}
	s.waitForSearch() // nothing was ever searched for
	s.searchDone = make(chan struct{})
	close(s.searchDone)
	s.waitForSearch()
}
