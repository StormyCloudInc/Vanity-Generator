//go:build !purego

package destination

import "testing"

// forEachKind runs f with each way of hashing that this processor has.
func forEachKind(f func(name string)) {
	avx512, avx2 := useAVX512, useAVX2
	defer func() { useAVX512, useAVX2 = avx512, avx2 }()
	if avx512 {
		f("avx512")
	}
	useAVX512 = false
	if avx2 {
		f("avx2")
	}
	useAVX2 = false
	f("std")
}

func TestSearchHashKinds(t *testing.T) {
	forEachKind(func(name string) { t.Run(name, TestSearchHash) })
}

func BenchmarkI2PSearchKinds(b *testing.B) {
	forEachKind(func(name string) { b.Run(name, BenchmarkI2PSearch) })
}
