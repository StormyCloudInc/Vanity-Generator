package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-i2p/i2p-vanitygen/internal/address"
	"github.com/go-i2p/i2p-vanitygen/internal/generator"
)

func TestSaveResultToExports(t *testing.T) {
	exportsDir := filepath.Join(t.TempDir(), "exports")
	if err := os.MkdirAll(exportsDir, 0700); err != nil {
		t.Fatalf("mkdir exports: %v", err)
	}

	t.Run("I2P", func(t *testing.T) {
		cand, err := (address.I2PScheme{}).NewCandidate()
		if err != nil {
			t.Fatalf("NewCandidate: %v", err)
		}
		res := generator.Result{Candidate: cand, Address: cand.FullAddress()}
		pat := cand.Address()[:4]
		if err := saveResult(exportsDir, address.NetworkI2P, res, pat); err != nil {
			t.Fatalf("saveResult: %v", err)
		}
		expected := filepath.Join(exportsDir, pat, cand.FullAddress()+".dat")
		info, err := os.Stat(expected)
		if err != nil {
			t.Fatalf("expected file %s: %v", expected, err)
		}
		if info.Size() == 0 {
			t.Fatalf("expected non-empty file %s", expected)
		}
	})

	t.Run("TorV3", func(t *testing.T) {
		cand, err := (address.TorV3Scheme{}).NewCandidate()
		if err != nil {
			t.Fatalf("NewCandidate: %v", err)
		}
		res := generator.Result{Candidate: cand, Address: cand.FullAddress()}
		pat := cand.Address()[:4]
		if err := saveResult(exportsDir, address.NetworkTorV3, res, pat); err != nil {
			t.Fatalf("saveResult: %v", err)
		}
		expectedDir := filepath.Join(exportsDir, pat, cand.FullAddress())
		for _, name := range []string{"hs_ed25519_secret_key", "hs_ed25519_public_key", "hostname"} {
			p := filepath.Join(expectedDir, name)
			info, err := os.Stat(p)
			if err != nil {
				t.Fatalf("expected file %s: %v", p, err)
			}
			if info.Size() == 0 {
				t.Fatalf("expected non-empty file %s", p)
			}
		}
	})
}
