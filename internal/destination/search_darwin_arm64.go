//go:build cgo && !purego

package destination

/*
#include <arm_neon.h>

#define BATCH_SIZE 256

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

// Keep multiple independent hashes in flight to hide the latency of
// SHA256H/H2.
#define LANES 2
#define EACH for (int j = 0; j < LANES; j++)
#define UNROLL _Pragma("clang loop unroll(full)")
_Static_assert(BATCH_SIZE % LANES == 0, "incomplete SHA-256 batch");

// Each vector contains four consecutive schedule words, for four rounds. p is
// the search template; the counter is in the second vector of the first block.
static void hashBatch(const uint32_t *p, uint64_t start, uint32_t *h0, uint32_t *h1) {
    uint32x4_t k[16], last[16];
    for (int i = 0; i < 16; i++) k[i] = vld1q_u32(K+4*i);

    // The final block is identical for all counters. Fold in K once.
    for (int i = 0; i < 4; i++) last[i] = vld1q_u32(p+24+4*i);
    for (int i = 4; i < 16; i++)
        last[i] = vsha256su1q_u32(vsha256su0q_u32(last[i-4],last[i-3]),last[i-2],last[i-1]);
    for (int i = 0; i < 16; i++) last[i] += k[i];

    // So are the first four rounds, and the schedule up to word 19
    const uint32x4_t midA = vld1q_u32(p), midE = vld1q_u32(p+4);
    const uint32x4_t w0 = vld1q_u32(p+8), w1 = vld1q_u32(p+12), w2 = vld1q_u32(p+16), w3 = vld1q_u32(p+20);
    const uint32x4_t w4 = vsha256su1q_u32(vsha256su0q_u32(w0, w1), w2, w3);
    const uint32x4_t part6 = vsha256su0q_u32(w2, w3), part7 = vsha256su0q_u32(w3, w4);
    const uint32x4_t kw2 = w2+k[2], kw3 = w3+k[3], kw4 = w4+k[4];
    uint32x4_t startA = midA, startE = midE;
    rounds(&startA, &startE, w0+k[0]);

    for (int i = 0; i < BATCH_SIZE; i += LANES) {
        uint32x4_t a[LANES], e[LANES], w[LANES][4], save[LANES];
        UNROLL EACH {
            uint64_t n = start + i + j;
            w[j][1] = vcombine_u32(vget_low_u32(w1), vcreate_u32(n << 32 | n >> 32));
            a[j] = startA; e[j] = startE;
        }
        UNROLL EACH rounds(&a[j], &e[j], w[j][1]+k[1]);
        UNROLL EACH rounds(&a[j], &e[j], kw2);
        UNROLL EACH rounds(&a[j], &e[j], kw3);
        UNROLL EACH rounds(&a[j], &e[j], kw4);
        UNROLL EACH {
            w[j][1] = vsha256su1q_u32(vsha256su0q_u32(w[j][1], w2), w3, w4);
            rounds(&a[j], &e[j], w[j][1]+k[5]);
        }
        UNROLL EACH {
            w[j][2] = vsha256su1q_u32(part6, w4, w[j][1]);
            rounds(&a[j], &e[j], w[j][2]+k[6]);
        }
        UNROLL EACH {
            w[j][3] = vsha256su1q_u32(part7, w[j][1], w[j][2]);
            rounds(&a[j], &e[j], w[j][3]+k[7]);
            w[j][0] = w4;
        }
        // From here on expand four new words in place in the rolling schedule
        UNROLL for (int t = 8; t < 16; t++) {
            UNROLL EACH {
                uint32x4_t *v = w[j];
                uint32x4_t partial = vsha256su0q_u32(v[t%4], v[(t+1)%4]);
                v[t%4] = vsha256su1q_u32(partial, v[(t+2)%4], v[(t+3)%4]);
                rounds(&a[j], &e[j], v[t%4]+k[t]);
            }
        }

        // Only the two leading words of the result are needed
        UNROLL EACH { a[j] += midA; e[j] += midE; save[j] = a[j]; }
        UNROLL for (int t = 0; t < 15; t++)
            UNROLL EACH rounds(&a[j], &e[j], last[t]);
        UNROLL EACH {
            a[j] = vsha256hq_u32(a[j], e[j], last[15]) + save[j];
            h0[i+j] = a[j][0];
            h1[i+j] = a[j][1];
        }
    }
}
*/
import "C"

// Fails to compile if the batch sizes of the two languages differ
var _ [batchSize]struct{} = [C.BATCH_SIZE]struct{}{}

// searchHash hashes a batch with the processor's SHA-256 instructions, so
// that a search pays for one cgo call per batch.
type searchHash struct {
	tmpl [40]uint32
}

func (s *searchHash) init(d *Destination) { s.tmpl = d.SearchTemplate() }

func (s *searchHash) heads(start uint64, out *heads) {
	C.hashBatch((*C.uint32_t)(&s.tmpl[0]), C.uint64_t(start), (*C.uint32_t)(&out.h0[0]), (*C.uint32_t)(&out.h1[0]))
}
