package destination

import (
	"crypto/sha256"
	"encoding"
	"encoding/binary"
	"hash"
)

// batchSize is how many counters are hashed at once.
const batchSize = 256

// heads holds the two leading words of the hash for each counter of a batch.
type heads struct {
	h0, h1 [batchSize]uint32
}

// stdHash computes them with the standard library.
type stdHash struct {
	tail    [DestinationSize - tailOffset]byte
	state   []byte
	h       hash.Hash
	restore encoding.BinaryUnmarshaler
	sum     [sha256.Size]byte
}

func (s *stdHash) init(d *Destination) {
	copy(s.tail[:], d.Raw[tailOffset:])
	s.state = d.midstate()
	s.h = sha256.New()
	s.restore = s.h.(encoding.BinaryUnmarshaler)
}

// heads hashes batchSize counters from start on. Past the last counter it
// continues from zero.
func (s *stdHash) heads(start uint64, out *heads) {
	for i := range out.h0 {
		binary.BigEndian.PutUint64(s.tail[CounterOffset-tailOffset:], start+uint64(i))
		if err := s.restore.UnmarshalBinary(s.state); err != nil {
			panic("destination: restoring SHA-256 state: " + err.Error())
		}
		s.h.Write(s.tail[:])
		sum := s.h.Sum(s.sum[:0])
		out.h0[i] = binary.BigEndian.Uint32(sum)
		out.h1[i] = binary.BigEndian.Uint32(sum[4:])
	}
}
