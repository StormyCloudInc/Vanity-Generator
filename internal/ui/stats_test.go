package ui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanExportStatsInDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "jud3", "prefix"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "jud3", "contains", "abcjud3xyz.onion"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "jud3", "prefix", "jud3test.b32.i2p.dat"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}

	stats := scanExportStatsInDir(dir, []string{"jud3", "empty"})
	if len(stats) != 2 {
		t.Fatalf("expected 2 stats, got %d", len(stats))
	}
	if stats[0].i2p.prefix != 1 || stats[0].tor.contains != 1 {
		t.Fatalf("unexpected jud3 stats: %+v", stats[0])
	}
	if stats[1].i2p != (modeCounts{}) || stats[1].tor != (modeCounts{}) {
		t.Fatalf("expected zero stats for empty, got %+v", stats[1])
	}
}
