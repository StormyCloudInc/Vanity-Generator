//go:build !darwin && cgo

package gpu

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/edwards25519"
)

// torSearch is a GPU search from a random key.
type torSearch struct {
	*TorWorker
	start *edwards25519.Point
}

func randomPoint(t *testing.T) *edwards25519.Point {
	t.Helper()
	var seed [64]byte
	rand.Read(seed[:])
	s, err := edwards25519.NewScalar().SetUniformBytes(seed[:])
	if err != nil {
		t.Fatal(err)
	}
	return new(edwards25519.Point).ScalarBaseMult(s)
}

func newTorSearch(t *testing.T, start *edwards25519.Point, prefixes ...string) *torSearch {
	t.Helper()
	w, err := NewTorWorker(TorWorkerConfig{StartPoint: start, Prefixes: prefixes})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	return &torSearch{w, start}
}

// torAddress returns the first n characters, at most 49, of the address of
// the key at offset from start.
func torAddress(start *edwards25519.Point, offset uint64, n int) string {
	var buf [32]byte
	binary.LittleEndian.PutUint64(buf[:8], offset)
	s, _ := edwards25519.NewScalar().SetCanonicalBytes(buf[:])
	p := new(edwards25519.Point).ScalarBaseMult(s)
	return b32([32]byte(p.Add(p, start).Bytes()), n)
}

// find runs batches until one reports offset, and checks that every other
// match on the way has one of the prefixes too.
func (s *torSearch) find(t *testing.T, offset uint64, prefixes ...string) {
	t.Helper()
	inThread := offset % torThreadStride
	for walked := uint64(0); walked <= inThread; {
		res, err := s.RunBatch()
		if err != nil {
			t.Fatal(err)
		}
		walked += res.Checked / torThreads
		for _, m := range res.Matches {
			addr := torAddress(s.start, m, torMaxPrefix)
			if !slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(addr, p[:min(len(p), torMaxPrefix)]) }) {
				t.Fatalf("match %#x after %d keys per thread has address %s, wanted one of %q", m, walked, addr, prefixes)
			}
		}
		if slices.Contains(res.Matches, offset) {
			return
		}
	}
	t.Fatalf("key at offset %#x was not found", offset)
}

// Keys must be found wherever they are: in the first and last thread, at
// both ends of a dispatch, and many dispatches in.
func TestTorGPUFindsKey(t *testing.T) {
	if !TorGPUAvailable() {
		t.Skip("no GPU device")
	}
	for _, offset := range []uint64{
		0, 31, 32, 5*torThreadStride + 7, 20000*torThreadStride + 3199,
		(torThreads - 1) * torThreadStride, (torThreads-1)*torThreadStride + 1600,
	} {
		// A test of its own, so that its worker is closed before the next one
		t.Run(fmt.Sprintf("%#x", offset), func(t *testing.T) {
			start := randomPoint(t)
			prefix := torAddress(start, offset, 10)
			newTorSearch(t, start, prefix).find(t, offset, prefix)
		})
	}
}

// Many matches of a common prefix must not keep the GPU from finding a rare
// one, nor make it lose track of where its threads are.
func TestTorGPURareAmongCommon(t *testing.T) {
	if !TorGPUAvailable() {
		t.Skip("no GPU device")
	}
	for i := range uint64(12) {
		offset := (100+2700*i)*torThreadStride + 32*150 + i
		t.Run(fmt.Sprintf("%#x", offset), func(t *testing.T) {
			start := randomPoint(t)
			prefixes := []string{"abc", torAddress(start, offset, 9), "zzzz"}
			newTorSearch(t, start, prefixes...).find(t, offset, prefixes...)
		})
	}
}

// A prefix that begins with another one still gets matches of its own.
func TestTorGPUOverlappingPrefixes(t *testing.T) {
	if !TorGPUAvailable() {
		t.Skip("no GPU device")
	}
	s := newTorSearch(t, randomPoint(t), "ab", "abc")
	for range 5 {
		res, err := s.RunBatch()
		if err != nil {
			t.Fatal(err)
		}
		// A dispatch has about 1000 matches of "ab" and 32 of "abc"
		if !slices.ContainsFunc(res.Matches, func(m uint64) bool { return torAddress(s.start, m, 3) == "abc" }) {
			t.Fatalf("no match of the longer prefix among %#x", res.Matches)
		}
	}
}

// The GPU compares the first 49 characters and leaves the rest to the caller.
func TestTorGPULongPrefix(t *testing.T) {
	if !TorGPUAvailable() {
		t.Skip("no GPU device")
	}
	start := randomPoint(t)
	const offset = 3*torThreadStride + 40
	long := torAddress(start, offset, 49) + "7777777"
	newTorSearch(t, start, strings.Repeat("7", 56), long).find(t, offset, long)
}

// Run with -run TorGPUSpeed -v to print the search speed of the default device.
func TestTorGPUSpeed(t *testing.T) {
	if !TorGPUAvailable() || !testing.Verbose() {
		t.Skip("needs a GPU device and -v")
	}
	s := newTorSearch(t, randomPoint(t), "zzzzzzzzzzzz")
	var checked uint64
	var start time.Time
	for begin := time.Now(); time.Since(begin) < 4*time.Second; {
		res, err := s.RunBatch()
		if err != nil {
			t.Fatal(err)
		}
		// Leave out the first second, while the batch size settles
		if start.IsZero() && time.Since(begin) > time.Second {
			start = time.Now()
		} else if !start.IsZero() {
			checked += res.Checked
		}
	}
	t.Logf("%.1f M keys/sec, %d dispatches per batch", float64(checked)/time.Since(start).Seconds()/1e6, s.dispatches)
}
