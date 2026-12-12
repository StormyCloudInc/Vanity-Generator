package address

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/edwards25519"
	"filippo.io/edwards25519/field"
	"golang.org/x/crypto/sha3"

	"github.com/go-i2p/i2p-vanitygen/internal/destination"
)

var onionEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// TorV3Scheme implements Scheme for Tor v3 .onion addresses.
type TorV3Scheme struct{}

func (TorV3Scheme) Network() Network   { return NetworkTorV3 }
func (TorV3Scheme) Suffix() string     { return ".onion" }
func (TorV3Scheme) MaxPrefixLen() int  { return 56 }

// SupportsGPU is false: the search is bound by curve arithmetic, which runs on
// the CPU, and hashing candidates on a GPU does not speed it up.
func (TorV3Scheme) SupportsGPU() bool { return false }

func (TorV3Scheme) ValidatePrefix(prefix string) error {
	if len(prefix) == 0 {
		return fmt.Errorf("prefix cannot be empty")
	}
	if len(prefix) > 56 {
		return fmt.Errorf("prefix cannot exceed 56 characters")
	}
	prefix = strings.ToLower(prefix)
	for i, c := range prefix {
		if !((c >= 'a' && c <= 'z') || (c >= '2' && c <= '7')) {
			return fmt.Errorf("invalid character '%c' at position %d (allowed: a-z, 2-7)", c, i)
		}
	}
	return nil
}

func (TorV3Scheme) EstimateAttempts(prefixLen int) float64 {
	if prefixLen <= 0 {
		return 1
	}
	attempts := 1.0
	for i := 0; i < prefixLen; i++ {
		attempts *= 32
	}
	return attempts
}

func (TorV3Scheme) NewCandidate() (Candidate, error) {
	return NewTorV3Candidate()
}

// TorV3Candidate holds Ed25519 key material for Tor v3 vanity generation.
// It supports fast iteration via scalar/point addition on the curve.
type TorV3Candidate struct {
	// Base key material (from initial keygen)
	seed        [32]byte // original Ed25519 seed
	hashSuffix  [32]byte // second half of SHA-512(seed), needed for Tor key file

	// Current derived key (updated each iteration)
	scalar *edwards25519.Scalar // current private scalar
	point  *edwards25519.Point  // current public key point
	counter uint64

	// Precomputed
	oneScalar *edwards25519.Scalar // scalar = 1
	genPoint  *edwards25519.Point  // generator point G
}

// NewTorV3Candidate creates a new candidate with a random Ed25519 keypair.
func NewTorV3Candidate() (*TorV3Candidate, error) {
	// Generate random seed
	var seed [32]byte
	if _, err := rand.Read(seed[:]); err != nil {
		return nil, fmt.Errorf("generating random seed: %w", err)
	}

	// Derive Ed25519 scalar via SHA-512 + clamping (RFC 8032)
	h := sha512.Sum512(seed[:])

	scalar, err := edwards25519.NewScalar().SetBytesWithClamping(h[:32])
	if err != nil {
		return nil, fmt.Errorf("deriving scalar: %w", err)
	}

	// Compute public key point = scalar * G
	point := new(edwards25519.Point).ScalarBaseMult(scalar)

	// Precompute scalar(1) and generator point G
	var oneBuf [32]byte
	oneBuf[0] = 1
	oneScalar, _ := edwards25519.NewScalar().SetCanonicalBytes(oneBuf[:])

	c := &TorV3Candidate{
		seed:      seed,
		scalar:    scalar,
		point:     point,
		oneScalar: oneScalar,
		genPoint:  edwards25519.NewGeneratorPoint(),
	}
	copy(c.hashSuffix[:], h[32:])

	return c, nil
}

// Address returns the 56-character base32 onion address (without .onion suffix).
func (c *TorV3Candidate) Address() string {
	pubBytes := c.point.Bytes()

	// Build the 35-byte onion address payload:
	// pubkey (32) | checksum (2) | version (1)
	var payload [35]byte
	copy(payload[:32], pubBytes)

	// Checksum = SHA3-256(".onion checksum" | pubkey | version)[:2]
	checksum := torV3Checksum(pubBytes)
	payload[32] = checksum[0]
	payload[33] = checksum[1]
	payload[34] = 0x03 // version

	return strings.ToLower(onionEncoding.EncodeToString(payload[:]))
}

// FullAddress returns the complete .onion address.
func (c *TorV3Candidate) FullAddress() string {
	return c.Address() + ".onion"
}

// Advance increments the key by 1 (adds G to the point and 1 to the scalar).
func (c *TorV3Candidate) Advance() {
	c.point.Add(c.point, c.genPoint)
	c.scalar.Add(c.scalar, c.oneScalar)
	c.counter++
}

// AdvanceBy jumps the key forward by n steps.
func (c *TorV3Candidate) AdvanceBy(n uint64) {
	var buf [32]byte
	binary.LittleEndian.PutUint64(buf[:8], n)
	nScalar, _ := edwards25519.NewScalar().SetCanonicalBytes(buf[:])

	nG := new(edwards25519.Point).ScalarBaseMult(nScalar)
	c.point.Add(c.point, nG)
	c.scalar.Add(c.scalar, nScalar)
	c.counter += n
}

// TorV3BatchSize is the number of consecutive keys a TorV3Searcher checks per call.
const TorV3BatchSize = 512

// maxFastPrefix is the longest prefix decided by the public key's y coordinate
// alone: 49 characters cover 245 bits, short of the sign bit (bit 248 of the
// base32 stream) and the checksum.
const maxFastPrefix = 49

// TorV3Searcher walks consecutive keys from a candidate, checking each against
// a set of prefixes.
//
// Turning a curve point into public key bytes needs a field inversion, which
// costs far more than stepping to the next point. The searcher steps through a
// whole batch first and then inverts all of the points' Z coordinates with a
// single inversion (Montgomery's trick).
type TorV3Searcher struct {
	cand     *TorV3Candidate
	prefixes []string
	mode     MatchMode
	fast     []destination.PrefixBits // prefixes cut to maxFastPrefix characters

	batchScalar *edwards25519.Scalar // scalar = TorV3BatchSize

	// Per-batch scratch: each point's X, Y and Z, and the running product of the Zs
	x, y, z, prod [TorV3BatchSize]field.Element
	hits          []int
}

// NewSearcher prepares a prefix search from c's current key for any of the given
// lowercase prefixes. The searcher advances c as it goes.
func (c *TorV3Candidate) NewSearcher(prefixes []string) *TorV3Searcher {
	return c.NewSearcherWithMode(prefixes, MatchPrefix)
}

// NewSearcherWithMode prepares a search from c's current key using the given
// MatchMode (prefix, suffix, or contains). The searcher advances c as it goes.
func (c *TorV3Candidate) NewSearcherWithMode(patterns []string, mode MatchMode) *TorV3Searcher {
	s := &TorV3Searcher{cand: c, prefixes: patterns, mode: mode}
	if mode == MatchPrefix {
		for _, p := range patterns {
			s.fast = append(s.fast, destination.NewPrefixBits(p[:min(len(p), maxFastPrefix)]))
		}
	}
	var buf [32]byte
	binary.LittleEndian.PutUint64(buf[:8], TorV3BatchSize)
	s.batchScalar, _ = edwards25519.NewScalar().SetCanonicalBytes(buf[:])
	return s
}

// Next checks the next TorV3BatchSize keys and advances the candidate past
// them. It returns an independent candidate for each key whose address matches
// one of the patterns according to the configured MatchMode.
func (s *TorV3Searcher) Next() []*TorV3Candidate {
	c := s.cand
	start := *c
	startPoint, startScalar := *c.point, *c.scalar
	needX := s.mode != MatchPrefix

	// Step through the batch, recording each point before moving on
	X, Y, Z, T := c.point.ExtendedCoordinates()
	for i := 0; i < TorV3BatchSize; i++ {
		if needX {
			s.x[i].Set(X)
		}
		s.y[i].Set(Y)
		s.z[i].Set(Z)
		if i == 0 {
			s.prod[i].Set(Z)
		} else {
			s.prod[i].Multiply(&s.prod[i-1], Z)
		}
		addGenerator(X, Y, Z, T)
	}

	// Walk back, peeling one 1/Z off the inverted product at a time
	s.hits = s.hits[:0]
	var inv, zinv, x, y field.Element
	var payload [35]byte
	payload[34] = 0x03
	inv.Invert(&s.prod[TorV3BatchSize-1])
	for i := TorV3BatchSize - 1; i >= 0; i-- {
		if i > 0 {
			zinv.Multiply(&inv, &s.prod[i-1])
			inv.Multiply(&inv, &s.z[i])
		} else {
			zinv.Set(&inv)
		}
		if s.mode == MatchPrefix {
			// The public key is the affine y with x's sign in the top bit of the
			// last byte, which no fast prefix reaches
			pub := y.Multiply(&s.y[i], &zinv).Bytes()
			for j := range s.fast {
				if s.fast[j].Match(pub) {
					s.hits = append(s.hits, i)
					break
				}
			}
		} else {
			pub := y.Multiply(&s.y[i], &zinv).Bytes()
			x.Multiply(&s.x[i], &zinv)
			pub[31] |= byte(x.IsNegative() << 7)
			copy(payload[:32], pub)
			checksum := torV3Checksum(pub)
			payload[32] = checksum[0]
			payload[33] = checksum[1]
			addr := strings.ToLower(onionEncoding.EncodeToString(payload[:]))
			if matchPatterns(addr, s.prefixes, s.mode) {
				s.hits = append(s.hits, i)
			}
		}
	}

	if _, err := c.point.SetExtendedCoordinates(X, Y, Z, T); err != nil {
		panic("address: batch walk left the curve: " + err.Error())
	}
	c.scalar.Add(c.scalar, s.batchScalar)
	c.counter += TorV3BatchSize

	// Rebuild each hit from the start of the batch and confirm the full address
	var matches []*TorV3Candidate
	for k := len(s.hits) - 1; k >= 0; k-- {
		m := start
		m.point = new(edwards25519.Point).Set(&startPoint)
		m.scalar = edwards25519.NewScalar().Set(&startScalar)
		m.AdvanceBy(uint64(s.hits[k]))
		addr := m.Address()
		if matchPatterns(addr, s.prefixes, s.mode) {
			matches = append(matches, &m)
		}
	}
	return matches
}

func matchPatterns(addr string, patterns []string, mode MatchMode) bool {
	for _, p := range patterns {
		switch mode {
		case MatchSuffix:
			if strings.HasSuffix(addr, p) {
				return true
			}
		case MatchContains:
			if strings.Contains(addr, p) {
				return true
			}
		default:
			if strings.HasPrefix(addr, p) {
				return true
			}
		}
	}
	return false
}

// The generator point in the form mixed addition wants: y+x, y-x and 2dxy.
var genYPlusX, genYMinusX, genXY2D = func() (ypx, ymx, xy2d field.Element) {
	X, Y, Z, _ := edwards25519.NewGeneratorPoint().ExtendedCoordinates()
	var zinv, x, y, d, t field.Element
	zinv.Invert(Z)
	x.Multiply(X, &zinv)
	y.Multiply(Y, &zinv)

	// d = -121665/121666
	d.Mult32(d.One(), 121665)
	t.Mult32(t.One(), 121666)
	d.Multiply(d.Negate(&d), t.Invert(&t))

	ypx.Add(&y, &x)
	ymx.Subtract(&y, &x)
	xy2d.Multiply(&x, &y)
	xy2d.Multiply(&xy2d, &d)
	xy2d.Add(&xy2d, &xy2d)
	return
}()

// addGenerator adds the generator to the point (X:Y:Z:T) in place, using the
// mixed addition formulas for extended twisted Edwards coordinates
// (Hisil-Wong-Carter-Dawson 2008, "madd-2008-hwcd-3").
func addGenerator(X, Y, Z, T *field.Element) {
	var a, b, c, d, e, f, g, h field.Element
	a.Multiply(a.Subtract(Y, X), &genYMinusX)
	b.Multiply(b.Add(Y, X), &genYPlusX)
	c.Multiply(T, &genXY2D)
	d.Add(Z, Z)
	e.Subtract(&b, &a)
	f.Subtract(&d, &c)
	g.Add(&d, &c)
	h.Add(&b, &a)
	X.Multiply(&e, &f)
	Y.Multiply(&g, &h)
	T.Multiply(&e, &h)
	Z.Multiply(&f, &g)
}

// SaveKeys writes the Tor hidden service key files to a directory.
// Creates: hs_ed25519_secret_key, hs_ed25519_public_key, hostname
func (c *TorV3Candidate) SaveKeys(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("creating directory: %w", err)
	}

	pubBytes := c.point.Bytes()

	// hs_ed25519_secret_key: 32-byte header + 64-byte expanded key
	// The expanded key is: clamped scalar (32) + nonce hash suffix (32)
	secretHeader := []byte("== ed25519v1-secret: type0 ==\x00\x00\x00")
	secretKey := make([]byte, 0, len(secretHeader)+64)
	secretKey = append(secretKey, secretHeader...)
	secretKey = append(secretKey, c.scalar.Bytes()...)
	secretKey = append(secretKey, c.hashSuffix[:]...)

	if err := os.WriteFile(filepath.Join(dir, "hs_ed25519_secret_key"), secretKey, 0600); err != nil {
		return fmt.Errorf("writing secret key: %w", err)
	}

	// hs_ed25519_public_key: 32-byte header + 32-byte public key
	pubHeader := []byte("== ed25519v1-public: type0 ==\x00\x00\x00")
	pubKey := make([]byte, 0, len(pubHeader)+32)
	pubKey = append(pubKey, pubHeader...)
	pubKey = append(pubKey, pubBytes...)

	if err := os.WriteFile(filepath.Join(dir, "hs_ed25519_public_key"), pubKey, 0600); err != nil {
		return fmt.Errorf("writing public key: %w", err)
	}

	// hostname
	hostname := c.FullAddress() + "\n"
	if err := os.WriteFile(filepath.Join(dir, "hostname"), []byte(hostname), 0600); err != nil {
		return fmt.Errorf("writing hostname: %w", err)
	}

	return nil
}

// PublicKeyBytes returns the current 32-byte public key.
func (c *TorV3Candidate) PublicKeyBytes() []byte {
	return c.point.Bytes()
}

// Clone creates a deep copy of the candidate, preserving the current scalar/point
// state. The clone can be advanced independently of the original.
func (c *TorV3Candidate) Clone() *TorV3Candidate {
	clone := &TorV3Candidate{
		seed:      c.seed,
		counter:   c.counter,
		oneScalar: c.oneScalar, // shared, immutable
		genPoint:  c.genPoint,  // shared, immutable
	}
	copy(clone.hashSuffix[:], c.hashSuffix[:])
	// Deep copy mutable scalar and point
	clone.scalar, _ = edwards25519.NewScalar().SetCanonicalBytes(c.scalar.Bytes())
	clone.point, _ = new(edwards25519.Point).SetBytes(c.point.Bytes())
	return clone
}

// ExpandedPrivateKey returns a 64-byte expanded Ed25519 private key
// compatible with crypto/ed25519 signing (scalar + public key).
func (c *TorV3Candidate) ExpandedPrivateKey() ed25519.PrivateKey {
	priv := make(ed25519.PrivateKey, ed25519.PrivateKeySize)
	copy(priv[:32], c.scalar.Bytes())
	copy(priv[32:], c.point.Bytes())
	return priv
}

// torV3Checksum computes the 2-byte checksum for a Tor v3 onion address.
func torV3Checksum(pubkey []byte) [2]byte {
	// SHA3-256(".onion checksum" | pubkey | version)
	h := sha3.New256()
	h.Write([]byte(".onion checksum"))
	h.Write(pubkey[:32])
	h.Write([]byte{0x03})
	sum := h.Sum(nil)
	return [2]byte{sum[0], sum[1]}
}
