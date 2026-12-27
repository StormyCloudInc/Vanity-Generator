//go:build !darwin || !arm64 || !cgo || purego

package destination

import (
	"crypto/sha256"
	"encoding"
	"hash"
)

type searchHash struct {
	state   []byte
	h       hash.Hash
	restore encoding.BinaryUnmarshaler
	sum     [sha256.Size]byte
}

func (s *searchHash) init(d *Destination) {
	s.state = d.midstate()
	s.h = sha256.New()
	s.restore = s.h.(encoding.BinaryUnmarshaler)
}

func (s *searchHash) digest(d *Destination, _ uint64) []byte {
	if err := s.restore.UnmarshalBinary(s.state); err != nil {
		panic("destination: restoring SHA-256 state: " + err.Error())
	}
	s.h.Write(d.Raw[tailOffset:])
	return s.h.Sum(s.sum[:0])
}
