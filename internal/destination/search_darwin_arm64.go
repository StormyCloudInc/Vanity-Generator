//go:build cgo && !purego

package destination

/*
#include <arm_neon.h>

// SHA-256 round constants.
static const uint32_t K[64] = {
	0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
	0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
	0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
	0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
	0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
	0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
	0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
	0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
};

static inline void rounds(uint32x4_t *a, uint32x4_t *e, uint32x4_t kw) {
    uint32x4_t prev = *a;
    *a = vsha256hq_u32(prev, *e, kw);
    *e = vsha256h2q_u32(*e, prev, kw);
}

// Each vector contains four consecutive schedule words. Keep multiple
// independent hashes in flight to hide the latency of SHA256H/H2.
#define LANES 2
#define BATCH_SIZE 128
_Static_assert(BATCH_SIZE % LANES == 0, "incomplete SHA-256 batch");

static void hashBatch(const uint32_t *p, uint64_t start, uint8_t *out) {
    // The final block is identical for all counters. Fold in K once.
    uint32x4_t last[16];
    for (int i = 0; i < 4; i++) last[i] = vld1q_u32(p+24+4*i);
    for (int i = 4; i < 16; i++)
        last[i] = vsha256su1q_u32(vsha256su0q_u32(last[i-4],last[i-3]),last[i-2],last[i-1]);
    for (int i = 0; i < 16; i++) last[i] += vld1q_u32(K+4*i);

    uint32x4_t midA = vld1q_u32(p), midE = vld1q_u32(p+4);
    for (int i = 0; i < BATCH_SIZE; i += LANES) {
        uint32x4_t a[LANES], e[LANES], w[LANES][4], saveA[LANES], saveE[LANES];
        for (int j = 0; j < LANES; j++) {
            a[j] = midA; e[j] = midE;
            for (int t = 0; t < 4; t++) w[j][t] = vld1q_u32(p+8+4*t);
            uint64_t n = start + i + j;
            w[j][1][2] = n >> 32;
            w[j][1][3] = (uint32_t)n;
        }
        #pragma clang loop unroll(full)
        for (int t = 0; t < 16; t++) {
            for (int j = 0; j < LANES; j++) {
                uint32x4_t *v = w[j];
                // Expand four new words in place in the rolling schedule.
                if (t >= 4) {
                    uint32x4_t partial = vsha256su0q_u32(v[t%4], v[(t+1)%4]);
                    v[t%4] = vsha256su1q_u32(partial, v[(t+2)%4], v[(t+3)%4]);
                }
                rounds(&a[j], &e[j], v[t%4]+vld1q_u32(K+4*t));
            }
        }
        for (int j = 0; j < LANES; j++) {
            a[j] += midA; e[j] += midE;
            saveA[j] = a[j]; saveE[j] = e[j];
        }
        #pragma clang loop unroll(full)
        for (int t = 0; t < 16; t++)
            for (int j = 0; j < LANES; j++) rounds(&a[j], &e[j], last[t]);
        for (int j = 0; j < LANES; j++) {
            vst1q_u8(out+32*(i+j), vrev32q_u8(vreinterpretq_u8_u32(a[j]+saveA[j])));
            vst1q_u8(out+32*(i+j)+16, vrev32q_u8(vreinterpretq_u8_u32(e[j]+saveE[j])));
        }
    }
}
*/
import "C"

// A sequential search pays for one cgo call per batch. Unsigned subtraction
// in digest also handles a batch spanning the end of the counter range.
type searchHash struct {
	tmpl  [40]uint32
	first uint64
	ready bool
	sums  [C.BATCH_SIZE][32]byte
}

func (s *searchHash) init(d *Destination) { s.tmpl = d.SearchTemplate() }

func (s *searchHash) digest(_ *Destination, counter uint64) []byte {
	if !s.ready || counter-s.first >= uint64(len(s.sums)) {
		s.first, s.ready = counter, true
		C.hashBatch((*C.uint32_t)(&s.tmpl[0]), C.uint64_t(counter), (*C.uint8_t)(&s.sums[0][0]))
	}
	return s.sums[counter-s.first][:]
}
