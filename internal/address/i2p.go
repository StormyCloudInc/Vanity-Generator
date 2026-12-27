package address

import (
	"crypto/ed25519"

	"github.com/go-i2p/i2p-vanitygen/internal/destination"
)

// I2PScheme implements Scheme for I2P .b32.i2p addresses.
type I2PScheme struct{}

func (I2PScheme) Network() Network                        { return NetworkI2P }
func (I2PScheme) Suffix() string                          { return ".b32.i2p" }
func (I2PScheme) ValidatePrefix(prefix string) error      { return destination.ValidatePrefix(prefix) }
func (I2PScheme) EstimateAttempts(n int) float64           { return destination.EstimateAttempts(n) }
func (I2PScheme) MaxPrefixLen() int                        { return 52 }
func (I2PScheme) SupportsGPU() bool                        { return true }

// Endings follows from the length of the hash: 256 bits are 51 characters and
// one more bit, padded with zeros.
func (I2PScheme) Endings() []string { return []string{"a", "q"} }

func (I2PScheme) NewCandidate() (Candidate, error) {
	d, err := destination.NewRandom()
	if err != nil {
		return nil, err
	}
	return &I2PCandidate{Dest: d}, nil
}

// I2PCandidate wraps a destination.Destination to implement Candidate.
type I2PCandidate struct {
	Dest *destination.Destination
}

func (c *I2PCandidate) Address() string     { return c.Dest.B32Address() }
func (c *I2PCandidate) FullAddress() string { return c.Dest.FullB32Address() }
func (c *I2PCandidate) SaveKeys(path string) error { return c.Dest.SaveKeys(path) }

// I2PSearcher checks the addresses that different counters give a candidate.
type I2PSearcher interface {
	// Find checks n counters from start on. If one gives a matching address,
	// it returns the first such counter and leaves the candidate set to it.
	Find(start uint64, n int) (counter uint64, found bool)
}

// NewSearcher prepares a search for any of the given lowercase patterns.
func (c *I2PCandidate) NewSearcher(patterns []string, mode MatchMode) I2PSearcher {
	if mode == MatchPrefix {
		return c.Dest.NewSearcher(patterns)
	}
	return c.Dest.NewAddressSearcher(mode.matcher(patterns))
}

// Clone returns a deep copy of the candidate, safe to send across goroutines.
func (c *I2PCandidate) Clone() *I2PCandidate {
	newDest := *c.Dest
	newDest.SigningPrivateKey = make(ed25519.PrivateKey, len(c.Dest.SigningPrivateKey))
	copy(newDest.SigningPrivateKey, c.Dest.SigningPrivateKey)
	return &I2PCandidate{Dest: &newDest}
}

