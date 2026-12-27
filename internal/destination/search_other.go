//go:build purego || (!amd64 && (!darwin || !arm64 || !cgo))

package destination

// searchHash hashes one counter at a time with the standard library.
type searchHash = stdHash
