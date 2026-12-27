package destination

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"os"
	"strings"
)

const (
	EncryptionKeySize  = 256
	SigningKeyPadding   = 96
	SigningKeySize      = 128
	Ed25519PubKeySize  = 32
	CertificateSize    = 7
	DestinationSize    = EncryptionKeySize + SigningKeySize + CertificateSize // 391

	CertTypeKeyCert         = 5
	CertPayloadLength       = 4
	SigTypeEdDSASHA512Ed25519 = 7
	CryptoTypeElGamal       = 0

	// tailOffset is the start of the sixth SHA-256 block. Everything before it
	// stays fixed during a search, so those five blocks are hashed only once.
	tailOffset = 320

	// CounterOffset is where the search counter is stored: the last 8 bytes of
	// the signing key padding. Sitting as late in the sixth block as it can,
	// it lets a GPU search also skip the first rounds of that block.
	CounterOffset = EncryptionKeySize + SigningKeyPadding - 8 // 344
)

const b32Alphabet = "abcdefghijklmnopqrstuvwxyz234567"

var b32Encoding = base32.NewEncoding(b32Alphabet).WithPadding(base32.NoPadding)

// Destination represents an I2P destination with its associated keys.
type Destination struct {
	// The 391-byte destination (encryption pubkey + signing pubkey area + certificate)
	Raw [DestinationSize]byte

	// Ed25519 private key (64 bytes: seed + public key)
	SigningPrivateKey ed25519.PrivateKey

	// 256-byte encryption private key placeholder
	EncryptionPrivateKey [EncryptionKeySize]byte
}

// NewRandom generates a new random I2P destination with Ed25519 signing keys.
func NewRandom() (*Destination, error) {
	d := &Destination{}

	// Generate Ed25519 signing keypair
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generating Ed25519 key: %w", err)
	}
	d.SigningPrivateKey = priv

	// Fill encryption public key with random bytes (ElGamal placeholder)
	if _, err := rand.Read(d.Raw[:EncryptionKeySize]); err != nil {
		return nil, fmt.Errorf("generating encryption key: %w", err)
	}

	// Fill encryption private key with random bytes
	if _, err := rand.Read(d.EncryptionPrivateKey[:]); err != nil {
		return nil, fmt.Errorf("generating encryption private key: %w", err)
	}

	// Signing public key area: 96 bytes zero padding + 32 bytes Ed25519 public key
	// Zero padding is already zero from array initialization
	copy(d.Raw[EncryptionKeySize+SigningKeyPadding:], pub)

	// Certificate: type(1) + length(2) + sigtype(2) + cryptotype(2) = 7 bytes
	certOffset := EncryptionKeySize + SigningKeySize
	d.Raw[certOffset] = CertTypeKeyCert
	// Length as big-endian uint16 = 4
	d.Raw[certOffset+1] = 0
	d.Raw[certOffset+2] = CertPayloadLength
	// Signing key type as big-endian uint16
	d.Raw[certOffset+3] = 0
	d.Raw[certOffset+4] = SigTypeEdDSASHA512Ed25519
	// Crypto type as big-endian uint16
	d.Raw[certOffset+5] = 0
	d.Raw[certOffset+6] = CryptoTypeElGamal

	return d, nil
}

// B32Address returns the 52-character base32 address (without .b32.i2p suffix).
func (d *Destination) B32Address() string {
	hash := sha256.Sum256(d.Raw[:])
	return b32Encoding.EncodeToString(hash[:])
}

// FullB32Address returns the complete .b32.i2p address.
func (d *Destination) FullB32Address() string {
	return d.B32Address() + ".b32.i2p"
}

// SetCounter embeds a counter into the signing key padding to produce a
// different destination hash without regenerating the Ed25519 signing key.
func (d *Destination) SetCounter(counter uint64) {
	binary.BigEndian.PutUint64(d.Raw[CounterOffset:CounterOffset+8], counter)
}

// SearchTemplate describes the destination for a GPU search: the SHA-256 state
// after the first five blocks (8 words), then the remaining two blocks, padded,
// as big-endian message words (32 words). The counter is message words 6 and
// 7, high half first.
func (d *Destination) SearchTemplate() [40]uint32 {
	var t [40]uint32

	// The marshaled state is a 4-byte magic followed by the eight state words
	state := d.midstate()
	for i := 0; i < 8; i++ {
		t[i] = binary.BigEndian.Uint32(state[4+i*4:])
	}

	// SHA-256 padding: 0x80, zeros, then the message length in bits
	var tail [128]byte
	n := copy(tail[:], d.Raw[tailOffset:])
	tail[n] = 0x80
	binary.BigEndian.PutUint64(tail[120:], DestinationSize*8)
	for i := 0; i < 32; i++ {
		t[8+i] = binary.BigEndian.Uint32(tail[i*4:])
	}
	return t
}

// midstate returns the marshaled SHA-256 state after the bytes before tailOffset.
func (d *Destination) midstate() []byte {
	h := sha256.New()
	h.Write(d.Raw[:tailOffset])
	state, err := h.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		panic("destination: marshaling SHA-256 state: " + err.Error())
	}
	return state
}

// Searcher checks counters against a set of prefixes. It hashes them in
// batches, and the part of the destination before the counter only once.
type Searcher struct {
	dest     *Destination
	hash     searchHash
	heads    heads
	prefixes []PrefixBits
	leading  []leadingBits

	// One bit for each value of the first 15 bits of a hash, three characters
	// of the address, set if an address with one of the prefixes can have it.
	// It rules out nearly all hashes with one lookup.
	filter [1 << 15 / 32]uint32
}

// leadingBits is the part of a prefix within the first 64 bits of the hash.
type leadingBits struct {
	want, mask uint64
}

// NewSearcher prepares a search of d for any of the given lowercase prefixes.
// The bytes of d outside the counter must not change while it is in use.
func (d *Destination) NewSearcher(prefixes []string) *Searcher {
	s := &Searcher{dest: d}
	s.hash.init(d)
	for _, prefix := range prefixes {
		p := NewPrefixBits(prefix)
		if p.never {
			continue
		}
		l := leadingBits{binary.BigEndian.Uint64(p.want[:]), binary.BigEndian.Uint64(p.mask[:])}
		s.prefixes = append(s.prefixes, p)
		s.leading = append(s.leading, l)
		for key := l.want >> 49; key <= (l.want|^l.mask)>>49; key++ {
			s.filter[key/32] |= 1 << (key % 32)
		}
	}
	return s
}

// Find checks n counters from start on. If one gives an address that starts
// with one of the prefixes, it returns the first such counter and leaves the
// destination set to it.
func (s *Searcher) Find(start uint64, n int) (counter uint64, found bool) {
	for done := 0; done < n; done += batchSize {
		first := start + uint64(done)
		s.hash.heads(first, &s.heads)
		for i := range min(n-done, batchSize) {
			h0 := s.heads.h0[i]
			if s.filter[h0>>22]>>(h0>>17&31)&1 == 0 {
				continue
			}
			head := uint64(h0)<<32 | uint64(s.heads.h1[i])
			for _, l := range s.leading {
				if head&l.mask == l.want && s.confirm(first+uint64(i)) {
					return first + uint64(i), true
				}
			}
		}
	}
	return 0, false
}

// confirm sets the destination to counter and compares its whole hash with
// the prefixes.
func (s *Searcher) confirm(counter uint64) bool {
	s.dest.SetCounter(counter)
	sum := sha256.Sum256(s.dest.Raw[:])
	for i := range s.prefixes {
		if s.prefixes[i].Match(sum[:]) {
			return true
		}
	}
	return false
}

// AddressSearcher checks the whole address of each counter, for searches that
// are not about how it starts. It is a good deal slower than Searcher.
type AddressSearcher struct {
	dest  *Destination
	hash  stdHash
	match func(addr []byte) bool
	addr  [addressLen]byte
}

const addressLen = (sha256.Size*8 + 4) / 5

// NewAddressSearcher prepares a search of d for addresses that match accepts.
// The bytes of d outside the counter must not change while it is in use.
func (d *Destination) NewAddressSearcher(match func(addr []byte) bool) *AddressSearcher {
	s := &AddressSearcher{dest: d, match: match}
	s.hash.init(d)
	return s
}

// Find is like Searcher.Find.
func (s *AddressSearcher) Find(start uint64, n int) (counter uint64, found bool) {
	for i := range uint64(n) {
		b32Encoding.Encode(s.addr[:], s.hash.full(start+i))
		if s.match(s.addr[:]) {
			s.dest.SetCounter(start + i)
			return start + i, true
		}
	}
	return 0, false
}

// PrefixBits is a base32 prefix as a bit pattern over the leading bytes of the
// encoded data, so those bytes can be tested without encoding them. It covers
// up to 32 bytes.
type PrefixBits struct {
	want, mask [sha256.Size]byte
	n          int  // number of leading bytes the prefix covers
	never      bool // the prefix cannot occur in an address
}

// NewPrefixBits converts a lowercase base32 prefix to its bit pattern.
func NewPrefixBits(prefix string) PrefixBits {
	var p PrefixBits
	for i := 0; i < len(prefix); i++ {
		v := strings.IndexByte(b32Alphabet, prefix[i])
		if v < 0 {
			p.never = true
			break
		}
		// Each character is 5 bits, most significant first
		for b := 0; b < 5; b++ {
			set := v>>(4-b)&1 != 0
			bit := i*5 + b
			if bit >= sha256.Size*8 {
				// Past 32 bytes an I2P address is zero padding
				p.never = p.never || set
				continue
			}
			p.mask[bit/8] |= 0x80 >> (bit % 8)
			if set {
				p.want[bit/8] |= 0x80 >> (bit % 8)
			}
		}
	}
	p.n = min((len(prefix)*5+7)/8, sha256.Size)
	return p
}

// Match reports whether base32-encoding data would start with the prefix.
func (p *PrefixBits) Match(data []byte) bool {
	if p.never {
		return false
	}
	for i := 0; i < p.n; i++ {
		if data[i]&p.mask[i] != p.want[i] {
			return false
		}
	}
	return true
}

// Words returns the prefix bit pattern as big-endian uint32 words suitable for
// comparing directly against 32-bit state/pubkey words on a GPU.
func (p *PrefixBits) Words() (want [8]uint32, mask [8]uint32, words uint32, never bool) {
	if p.never {
		return want, mask, 0, true
	}
	for i := 0; i < 8; i++ {
		want[i] = binary.BigEndian.Uint32(p.want[i*4 : i*4+4])
		mask[i] = binary.BigEndian.Uint32(p.mask[i*4 : i*4+4])
	}
	words = uint32((p.n + 3) / 4)
	if words == 0 {
		words = 1
	}
	return want, mask, words, false
}

// SaveKeys writes the destination and private keys to a file.
// Format: destination (391) + encryption private key (256) + Ed25519 private seed (32) = 679 bytes
func (d *Destination) SaveKeys(path string) error {
	buf := make([]byte, 0, DestinationSize+EncryptionKeySize+ed25519.SeedSize)
	buf = append(buf, d.Raw[:]...)
	buf = append(buf, d.EncryptionPrivateKey[:]...)
	buf = append(buf, d.SigningPrivateKey.Seed()...)
	return os.WriteFile(path, buf, 0600)
}

// ValidatePrefix checks that a vanity prefix contains only valid base32 characters.
func ValidatePrefix(prefix string) error {
	if len(prefix) == 0 {
		return fmt.Errorf("prefix cannot be empty")
	}
	if len(prefix) > 52 {
		return fmt.Errorf("prefix cannot exceed 52 characters")
	}
	prefix = strings.ToLower(prefix)
	for i, c := range prefix {
		if !((c >= 'a' && c <= 'z') || (c >= '2' && c <= '7')) {
			return fmt.Errorf("invalid character '%c' at position %d (allowed: a-z, 2-7)", c, i)
		}
	}
	return nil
}

// EstimateAttempts returns the average number of attempts needed to find a prefix of the given length.
func EstimateAttempts(prefixLen int) float64 {
	if prefixLen <= 0 {
		return 1
	}
	// Each attempt matches with probability 1/32^n, so the average is 32^n
	attempts := 1.0
	for i := 0; i < prefixLen; i++ {
		attempts *= 32
	}
	return attempts
}
