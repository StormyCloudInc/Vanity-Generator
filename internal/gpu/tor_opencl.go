//go:build !darwin && cgo

package gpu

/*
#cgo linux LDFLAGS: -lOpenCL
#cgo windows LDFLAGS: -lOpenCL

#ifdef __APPLE__
#include <OpenCL/cl.h>
#else
#include "clheaders/CL/cl.h"
#endif

#include <stdlib.h>
#include <stdint.h>
#include <string.h>
#include <stdio.h>

// OpenCL Ed25519 (ref10 radix-2^25.5) + Montgomery batch inversion Tor v3 vanity kernel.
// Each thread maintains a persistent extended point (X, Y, Z, T) in VRAM and checks
// TOR_BATCH consecutive keys per dispatch using a single field inversion.
static const char* torKernelSource =
"#define TOR_BATCH 32\n"
"#define TOR_STRIDE (1UL << 32)\n"
"\n"
"typedef struct { int v[10]; } fe;\n"
"\n"
"inline void fe_add(fe* h, const fe* f, const fe* g) {\n"
"    for (int i = 0; i < 10; i++) h->v[i] = f->v[i] + g->v[i];\n"
"}\n"
"\n"
"inline void fe_sub(fe* h, const fe* f, const fe* g) {\n"
"    for (int i = 0; i < 10; i++) h->v[i] = f->v[i] - g->v[i];\n"
"}\n"
"\n"
"void fe_mul(fe* h, const fe* f, const fe* g) {\n"
"    int f0=f->v[0], f1=f->v[1], f2=f->v[2], f3=f->v[3], f4=f->v[4];\n"
"    int f5=f->v[5], f6=f->v[6], f7=f->v[7], f8=f->v[8], f9=f->v[9];\n"
"    int g0=g->v[0], g1=g->v[1], g2=g->v[2], g3=g->v[3], g4=g->v[4];\n"
"    int g5=g->v[5], g6=g->v[6], g7=g->v[7], g8=g->v[8], g9=g->v[9];\n"
"    long g1_19=19L*g1, g2_19=19L*g2, g3_19=19L*g3, g4_19=19L*g4, g5_19=19L*g5;\n"
"    long g6_19=19L*g6, g7_19=19L*g7, g8_19=19L*g8, g9_19=19L*g9;\n"
"    long f1_2=2L*f1, f3_2=2L*f3, f5_2=2L*f5, f7_2=2L*f7, f9_2=2L*f9;\n"
"    long h0 = (long)f0*g0 + (long)f1_2*g9_19 + (long)f2*g8_19 + (long)f3_2*g7_19 + (long)f4*g6_19 + (long)f5_2*g5_19 + (long)f6*g4_19 + (long)f7_2*g3_19 + (long)f8*g2_19 + (long)f9_2*g1_19;\n"
"    long h1 = (long)f0*g1 + (long)f1*g0 + (long)f2*g9_19 + (long)f3*g8_19 + (long)f4*g7_19 + (long)f5*g6_19 + (long)f6*g5_19 + (long)f7*g4_19 + (long)f8*g3_19 + (long)f9*g2_19;\n"
"    long h2 = (long)f0*g2 + (long)f1_2*g1 + (long)f2*g0 + (long)f3_2*g9_19 + (long)f4*g8_19 + (long)f5_2*g7_19 + (long)f6*g6_19 + (long)f7_2*g5_19 + (long)f8*g4_19 + (long)f9_2*g3_19;\n"
"    long h3 = (long)f0*g3 + (long)f1*g2 + (long)f2*g1 + (long)f3*g0 + (long)f4*g9_19 + (long)f5*g8_19 + (long)f6*g7_19 + (long)f7*g6_19 + (long)f8*g5_19 + (long)f9*g4_19;\n"
"    long h4 = (long)f0*g4 + (long)f1_2*g3 + (long)f2*g2 + (long)f3_2*g1 + (long)f4*g0 + (long)f5_2*g9_19 + (long)f6*g8_19 + (long)f7_2*g7_19 + (long)f8*g6_19 + (long)f9_2*g5_19;\n"
"    long h5 = (long)f0*g5 + (long)f1*g4 + (long)f2*g3 + (long)f3*g2 + (long)f4*g1 + (long)f5*g0 + (long)f6*g9_19 + (long)f7*g8_19 + (long)f8*g7_19 + (long)f9*g6_19;\n"
"    long h6 = (long)f0*g6 + (long)f1_2*g5 + (long)f2*g4 + (long)f3_2*g3 + (long)f4*g2 + (long)f5_2*g1 + (long)f6*g0 + (long)f7_2*g9_19 + (long)f8*g8_19 + (long)f9_2*g7_19;\n"
"    long h7 = (long)f0*g7 + (long)f1*g6 + (long)f2*g5 + (long)f3*g4 + (long)f4*g3 + (long)f5*g2 + (long)f6*g1 + (long)f7*g0 + (long)f8*g9_19 + (long)f9*g8_19;\n"
"    long h8 = (long)f0*g8 + (long)f1_2*g7 + (long)f2*g6 + (long)f3_2*g5 + (long)f4*g4 + (long)f5_2*g3 + (long)f6*g2 + (long)f7_2*g1 + (long)f8*g0 + (long)f9_2*g9_19;\n"
"    long h9 = (long)f0*g9 + (long)f1*g8 + (long)f2*g7 + (long)f3*g6 + (long)f4*g5 + (long)f5*g4 + (long)f6*g3 + (long)f7*g2 + (long)f8*g1 + (long)f9*g0;\n"
"    long c0 = (h0 + (1L << 25)) >> 26; h1 += c0; h0 -= c0 << 26;\n"
"    long c4 = (h4 + (1L << 25)) >> 26; h5 += c4; h4 -= c4 << 26;\n"
"    long c1 = (h1 + (1L << 24)) >> 25; h2 += c1; h1 -= c1 << 25;\n"
"    long c5 = (h5 + (1L << 24)) >> 25; h6 += c5; h5 -= c5 << 25;\n"
"    long c2 = (h2 + (1L << 25)) >> 26; h3 += c2; h2 -= c2 << 26;\n"
"    long c6 = (h6 + (1L << 25)) >> 26; h7 += c6; h6 -= c6 << 26;\n"
"    long c3 = (h3 + (1L << 24)) >> 25; h4 += c3; h3 -= c3 << 25;\n"
"    long c7 = (h7 + (1L << 24)) >> 25; h8 += c7; h7 -= c7 << 25;\n"
"    c4 = (h4 + (1L << 25)) >> 26; h5 += c4; h4 -= c4 << 26;\n"
"    long c8 = (h8 + (1L << 25)) >> 26; h9 += c8; h8 -= c8 << 26;\n"
"    long c9 = (h9 + (1L << 24)) >> 25; h0 += c9 * 19; h9 -= c9 << 25;\n"
"    c0 = (h0 + (1L << 25)) >> 26; h1 += c0; h0 -= c0 << 26;\n"
"    h->v[0]=(int)h0; h->v[1]=(int)h1; h->v[2]=(int)h2; h->v[3]=(int)h3; h->v[4]=(int)h4;\n"
"    h->v[5]=(int)h5; h->v[6]=(int)h6; h->v[7]=(int)h7; h->v[8]=(int)h8; h->v[9]=(int)h9;\n"
"}\n"
"\n"
"void fe_sq(fe* h, const fe* f) { fe_mul(h, f, f); }\n"
"\n"
"void fe_invert(fe* out, const fe* z) {\n"
"    fe t0, t1, t2, t3;\n"
"    fe_sq(&t0, z);\n"
"    fe_sq(&t1, &t0); fe_sq(&t1, &t1);\n"
"    fe_mul(&t1, z, &t1);\n"
"    fe_mul(&t0, &t0, &t1);\n"
"    fe_sq(&t2, &t0);\n"
"    fe_mul(&t1, &t1, &t2);\n"
"    fe_sq(&t2, &t1); for (int i = 1; i < 5; i++) fe_sq(&t2, &t2);\n"
"    fe_mul(&t1, &t2, &t1);\n"
"    fe_sq(&t2, &t1); for (int i = 1; i < 10; i++) fe_sq(&t2, &t2);\n"
"    fe_mul(&t2, &t2, &t1);\n"
"    fe_sq(&t3, &t2); for (int i = 1; i < 20; i++) fe_sq(&t3, &t3);\n"
"    fe_mul(&t2, &t3, &t2);\n"
"    fe_sq(&t2, &t2); for (int i = 1; i < 10; i++) fe_sq(&t2, &t2);\n"
"    fe_mul(&t1, &t2, &t1);\n"
"    fe_sq(&t2, &t1); for (int i = 1; i < 50; i++) fe_sq(&t2, &t2);\n"
"    fe_mul(&t2, &t2, &t1);\n"
"    fe_sq(&t3, &t2); for (int i = 1; i < 100; i++) fe_sq(&t3, &t3);\n"
"    fe_mul(&t2, &t3, &t2);\n"
"    fe_sq(&t2, &t2); for (int i = 1; i < 50; i++) fe_sq(&t2, &t2);\n"
"    fe_mul(&t1, &t2, &t1);\n"
"    fe_sq(&t1, &t1); for (int i = 1; i < 5; i++) fe_sq(&t1, &t1);\n"
"    fe_mul(out, &t1, &t0);\n"
"}\n"
"\n"
"void fe_tobytes(uchar s[32], const fe* h) {\n"
"    int h0=h->v[0], h1=h->v[1], h2=h->v[2], h3=h->v[3], h4=h->v[4];\n"
"    int h5=h->v[5], h6=h->v[6], h7=h->v[7], h8=h->v[8], h9=h->v[9];\n"
"    int q = (19 * h9 + (1 << 24)) >> 25;\n"
"    q = (h0 + q) >> 26;\n"
"    q = (h1 + q) >> 25;\n"
"    q = (h2 + q) >> 26;\n"
"    q = (h3 + q) >> 25;\n"
"    q = (h4 + q) >> 26;\n"
"    q = (h5 + q) >> 25;\n"
"    q = (h6 + q) >> 26;\n"
"    q = (h7 + q) >> 25;\n"
"    q = (h8 + q) >> 26;\n"
"    q = (h9 + q) >> 25;\n"
"    h0 += 19 * q;\n"
"    int c0 = h0 >> 26; h1 += c0; h0 -= c0 << 26;\n"
"    int c1 = h1 >> 25; h2 += c1; h1 -= c1 << 25;\n"
"    int c2 = h2 >> 26; h3 += c2; h2 -= c2 << 26;\n"
"    int c3 = h3 >> 25; h4 += c3; h3 -= c3 << 25;\n"
"    int c4 = h4 >> 26; h5 += c4; h4 -= c4 << 26;\n"
"    int c5 = h5 >> 25; h6 += c5; h5 -= c5 << 25;\n"
"    int c6 = h6 >> 26; h7 += c6; h6 -= c6 << 26;\n"
"    int c7 = h7 >> 25; h8 += c7; h7 -= c7 << 25;\n"
"    int c8 = h8 >> 26; h9 += c8; h8 -= c8 << 26;\n"
"    int c9 = h9 >> 25; h9 -= c9 << 25;\n"
"    s[0]  = (uchar)(h0 >> 0);  s[1]  = (uchar)(h0 >> 8);  s[2]  = (uchar)(h0 >> 16); s[3]  = (uchar)((h0 >> 24) | (h1 << 2));\n"
"    s[4]  = (uchar)(h1 >> 6);  s[5]  = (uchar)(h1 >> 14); s[6]  = (uchar)((h1 >> 22) | (h2 << 3));\n"
"    s[7]  = (uchar)(h2 >> 5);  s[8]  = (uchar)(h2 >> 13); s[9]  = (uchar)((h2 >> 21) | (h3 << 5));\n"
"    s[10] = (uchar)(h3 >> 3);  s[11] = (uchar)(h3 >> 11); s[12] = (uchar)((h3 >> 19) | (h4 << 6));\n"
"    s[13] = (uchar)(h4 >> 2);  s[14] = (uchar)(h4 >> 10); s[15] = (uchar)(h4 >> 18);\n"
"    s[16] = (uchar)(h5 >> 0);  s[17] = (uchar)(h5 >> 8);  s[18] = (uchar)(h5 >> 16); s[19] = (uchar)((h5 >> 24) | (h6 << 1));\n"
"    s[20] = (uchar)(h6 >> 7);  s[21] = (uchar)(h6 >> 15); s[22] = (uchar)((h6 >> 23) | (h7 << 3));\n"
"    s[23] = (uchar)(h7 >> 5);  s[24] = (uchar)(h7 >> 13); s[25] = (uchar)((h7 >> 21) | (h8 << 4));\n"
"    s[26] = (uchar)(h8 >> 4);  s[27] = (uchar)(h8 >> 12); s[28] = (uchar)((h8 >> 20) | (h9 << 6));\n"
"    s[29] = (uchar)(h9 >> 2);  s[30] = (uchar)(h9 >> 10); s[31] = (uchar)(h9 >> 18);\n"
"}\n"
"\n"
"inline void madd_gen(fe* X, fe* Y, fe* Z, fe* T, const fe* ypx, const fe* ymx, const fe* xy2d) {\n"
"    fe a, b, c, d, e, f, g, h, t1, t2;\n"
"    fe_sub(&t1, Y, X); fe_mul(&a, &t1, ymx);\n"
"    fe_add(&t2, Y, X); fe_mul(&b, &t2, ypx);\n"
"    fe_mul(&c, T, xy2d);\n"
"    fe_add(&d, Z, Z);\n"
"    fe_sub(&e, &b, &a);\n"
"    fe_sub(&f, &d, &c);\n"
"    fe_add(&g, &d, &c);\n"
"    fe_add(&h, &b, &a);\n"
"    fe_mul(X, &e, &f);\n"
"    fe_mul(Y, &g, &h);\n"
"    fe_mul(T, &e, &h);\n"
"    fe_mul(Z, &f, &g);\n"
"}\n"
"\n"
"__constant uchar B32L[32] = {\n"
"    'a','b','c','d','e','f','g','h','i','j','k','l','m',\n"
"    'n','o','p','q','r','s','t','u','v','w','x','y','z',\n"
"    '2','3','4','5','6','7'\n"
"};\n"
"\n"
"__kernel void tor_vanity_search(\n"
"    __global int* state_buf,\n"
"    __global int* scratch_y,\n"
"    __global int* scratch_z,\n"
"    __global int* scratch_prod,\n"
"    __constant const int* gen_precomp,\n"
"    const uint num_threads,\n"
"    const ulong batch_base,\n"
"    const uint contains_mode,\n"
"    const uint num_prefixes,\n"
"    __constant const uint* want_words,\n"
"    __constant const uint* mask_words,\n"
"    __constant const uint* prefix_words,\n"
"    __constant const uchar* pat_bytes,\n"
"    __constant const uint* pat_offsets,\n"
"    __constant const uint* pat_lens,\n"
"    __global int* match_found,\n"
"    __global ulong* match_offset\n"
") {\n"
"    uint gid = (uint)get_global_id(0);\n"
"    if (gid >= num_threads || *match_found != 0) return;\n"
"\n"
"    fe ypx, ymx, xy2d;\n"
"    for (int k = 0; k < 10; k++) {\n"
"        ypx.v[k]  = gen_precomp[k];\n"
"        ymx.v[k]  = gen_precomp[10 + k];\n"
"        xy2d.v[k] = gen_precomp[20 + k];\n"
"    }\n"
"\n"
"    fe X, Y, Z, T;\n"
"    for (int k = 0; k < 10; k++) {\n"
"        X.v[k] = state_buf[(k) * num_threads + gid];\n"
"        Y.v[k] = state_buf[(10 + k) * num_threads + gid];\n"
"        Z.v[k] = state_buf[(20 + k) * num_threads + gid];\n"
"        T.v[k] = state_buf[(30 + k) * num_threads + gid];\n"
"    }\n"
"\n"
"    fe prod;\n"
"    for (uint i = 0; i < TOR_BATCH; i++) {\n"
"        uint baseIdx = i * 10 * num_threads + gid;\n"
"        for (int k = 0; k < 10; k++) {\n"
"            scratch_y[baseIdx + k * num_threads] = Y.v[k];\n"
"            scratch_z[baseIdx + k * num_threads] = Z.v[k];\n"
"        }\n"
"        if (i == 0) {\n"
"            prod = Z;\n"
"        } else {\n"
"            fe tmp; fe_mul(&tmp, &prod, &Z); prod = tmp;\n"
"        }\n"
"        for (int k = 0; k < 10; k++) {\n"
"            scratch_prod[baseIdx + k * num_threads] = prod.v[k];\n"
"        }\n"
"        madd_gen(&X, &Y, &Z, &T, &ypx, &ymx, &xy2d);\n"
"    }\n"
"\n"
"    // Persist updated point for next batch\n"
"    for (int k = 0; k < 10; k++) {\n"
"        state_buf[(k) * num_threads + gid]      = X.v[k];\n"
"        state_buf[(10 + k) * num_threads + gid] = Y.v[k];\n"
"        state_buf[(20 + k) * num_threads + gid] = Z.v[k];\n"
"        state_buf[(30 + k) * num_threads + gid] = T.v[k];\n"
"    }\n"
"\n"
"    fe inv, zinv, yi, zi, pi, aff_y;\n"
"    fe_invert(&inv, &prod);\n"
"\n"
"    for (int i = TOR_BATCH - 1; i >= 0; i--) {\n"
"        uint baseIdx = (uint)i * 10 * num_threads + gid;\n"
"        for (int k = 0; k < 10; k++) {\n"
"            yi.v[k] = scratch_y[baseIdx + k * num_threads];\n"
"        }\n"
"        if (i > 0) {\n"
"            uint prevIdx = (uint)(i - 1) * 10 * num_threads + gid;\n"
"            for (int k = 0; k < 10; k++) {\n"
"                pi.v[k] = scratch_prod[prevIdx + k * num_threads];\n"
"                zi.v[k] = scratch_z[baseIdx + k * num_threads];\n"
"            }\n"
"            fe_mul(&zinv, &inv, &pi);\n"
"            fe tmp; fe_mul(&tmp, &inv, &zi); inv = tmp;\n"
"        } else {\n"
"            zinv = inv;\n"
"        }\n"
"\n"
"        fe_mul(&aff_y, &yi, &zinv);\n"
"        uchar pub[32];\n"
"        fe_tobytes(pub, &aff_y);\n"
"\n"
"        int matched = 0;\n"
"        if (!contains_mode) {\n"
"            uint w0 = ((uint)pub[0]<<24)|((uint)pub[1]<<16)|((uint)pub[2]<<8)|(uint)pub[3];\n"
"            for (uint p = 0; p < num_prefixes; p++) {\n"
"                uint off = p * 8;\n"
"                if ((w0 & mask_words[off]) != want_words[off]) continue;\n"
"                uint nw = prefix_words[p];\n"
"                int ok = 1;\n"
"                for (uint k = 1; k < nw; k++) {\n"
"                    uint wk = ((uint)pub[k*4]<<24)|((uint)pub[k*4+1]<<16)|((uint)pub[k*4+2]<<8)|(uint)pub[k*4+3];\n"
"                    if ((wk & mask_words[off + k]) != want_words[off + k]) { ok = 0; break; }\n"
"                }\n"
"                if (ok) { matched = 1; break; }\n"
"            }\n"
"        } else {\n"
"            uchar b32[48];\n"
"            for (int bi = 0, bj = 0; bi < 30; bi += 5, bj += 8) {\n"
"                uchar b0=pub[bi], b1=pub[bi+1], b2=pub[bi+2], b3=pub[bi+3], b4=pub[bi+4];\n"
"                b32[bj]   = B32L[b0 >> 3];\n"
"                b32[bj+1] = B32L[((b0 & 7) << 2) | (b1 >> 6)];\n"
"                b32[bj+2] = B32L[(b1 >> 1) & 31];\n"
"                b32[bj+3] = B32L[((b1 & 1) << 4) | (b2 >> 4)];\n"
"                b32[bj+4] = B32L[((b2 & 15) << 1) | (b3 >> 7)];\n"
"                b32[bj+5] = B32L[(b3 >> 2) & 31];\n"
"                b32[bj+6] = B32L[((b3 & 3) << 3) | (b4 >> 5)];\n"
"                b32[bj+7] = B32L[b4 & 31];\n"
"            }\n"
"            for (uint p = 0; p < num_prefixes && !matched; p++) {\n"
"                uint poff = pat_offsets[p];\n"
"                uint plen = pat_lens[p];\n"
"                if (plen == 0 || plen > 48) continue;\n"
"                uchar first = pat_bytes[poff];\n"
"                for (uint pos = 0; pos <= 48 - plen; pos++) {\n"
"                    if (b32[pos] != first) continue;\n"
"                    int ok = 1;\n"
"                    for (uint k = 1; k < plen; k++) {\n"
"                        if (b32[pos + k] != pat_bytes[poff + k]) { ok = 0; break; }\n"
"                    }\n"
"                    if (ok) { matched = 1; break; }\n"
"                }\n"
"            }\n"
"        }\n"
"\n"
"        if (matched) {\n"
"            if (atomic_cmpxchg(match_found, 0, 1) == 0) {\n"
"                *match_offset = (ulong)gid * TOR_STRIDE + batch_base + (ulong)i;\n"
"            }\n"
"            return;\n"
"        }\n"
"    }\n"
"}\n";

typedef struct {
    cl_context context;
    cl_command_queue queue;
    cl_kernel kernel;
    cl_program program;
    cl_mem stateBuf;
    cl_mem scratchYBuf;
    cl_mem scratchZBuf;
    cl_mem scratchProdBuf;
    cl_mem genBuf;
    cl_mem wantBuf;
    cl_mem maskBuf;
    cl_mem wordsBuf;
    cl_mem patBytesBuf;
    cl_mem patOffsetsBuf;
    cl_mem patLensBuf;
    cl_mem matchFoundBuf;
    cl_mem matchOffsetBuf;
    cl_uint numThreads;
    cl_ulong batchBase;
} OpenCLTorWorker;

extern int oclDeviceCount(void);
extern cl_device_id oclGetDevice(int index);

void* oclNewTorWorker(int deviceIndex, int numThreads, const int* initStates, const int* genPrecomp,
                      int containsMode, int numPrefixes,
                      const unsigned int* wantWords, const unsigned int* maskWords, const unsigned int* prefixWords,
                      const unsigned char* patBytes, int patBytesLen,
                      const unsigned int* patOffsets, const unsigned int* patLens) {
    if (deviceIndex < 0 || deviceIndex >= oclDeviceCount() || numThreads <= 0 || numPrefixes <= 0) return NULL;
    cl_device_id dev = oclGetDevice(deviceIndex);
    if (!dev) return NULL;

    cl_int err;
    cl_context ctx = clCreateContext(NULL, 1, &dev, NULL, NULL, &err);
    if (err != CL_SUCCESS) return NULL;
    cl_command_queue queue = clCreateCommandQueue(ctx, dev, 0, &err);
    if (err != CL_SUCCESS) { clReleaseContext(ctx); return NULL; }

    const char* src = torKernelSource;
    size_t srcLen = strlen(torKernelSource);
    cl_program prog = clCreateProgramWithSource(ctx, 1, &src, &srcLen, &err);
    if (err != CL_SUCCESS) { clReleaseCommandQueue(queue); clReleaseContext(ctx); return NULL; }

    err = clBuildProgram(prog, 1, &dev, NULL, NULL, NULL);
    if (err != CL_SUCCESS) {
        char log[8192];
        clGetProgramBuildInfo(prog, dev, CL_PROGRAM_BUILD_LOG, sizeof(log), log, NULL);
        fprintf(stderr, "OpenCL Tor build error: %s\n", log);
        clReleaseProgram(prog);
        clReleaseCommandQueue(queue);
        clReleaseContext(ctx);
        return NULL;
    }

    cl_kernel kern = clCreateKernel(prog, "tor_vanity_search", &err);
    if (err != CL_SUCCESS) {
        clReleaseProgram(prog);
        clReleaseCommandQueue(queue);
        clReleaseContext(ctx);
        return NULL;
    }

    size_t stateBytes = (size_t)numThreads * 40 * sizeof(cl_int);
    size_t scratchBytes = (size_t)numThreads * 32 * 10 * sizeof(cl_int);
    cl_mem stateBuf = clCreateBuffer(ctx, CL_MEM_READ_WRITE | CL_MEM_COPY_HOST_PTR, stateBytes, (void*)initStates, &err);
    cl_mem scratchYBuf = clCreateBuffer(ctx, CL_MEM_READ_WRITE, scratchBytes, NULL, &err);
    cl_mem scratchZBuf = clCreateBuffer(ctx, CL_MEM_READ_WRITE, scratchBytes, NULL, &err);
    cl_mem scratchProdBuf = clCreateBuffer(ctx, CL_MEM_READ_WRITE, scratchBytes, NULL, &err);
    cl_mem genBuf = clCreateBuffer(ctx, CL_MEM_READ_ONLY | CL_MEM_COPY_HOST_PTR, 30 * sizeof(cl_int), (void*)genPrecomp, &err);
    cl_mem wantBuf = clCreateBuffer(ctx, CL_MEM_READ_ONLY | CL_MEM_COPY_HOST_PTR, (size_t)numPrefixes * 8 * sizeof(cl_uint), (void*)wantWords, &err);
    cl_mem maskBuf = clCreateBuffer(ctx, CL_MEM_READ_ONLY | CL_MEM_COPY_HOST_PTR, (size_t)numPrefixes * 8 * sizeof(cl_uint), (void*)maskWords, &err);
    cl_mem wordsBuf = clCreateBuffer(ctx, CL_MEM_READ_ONLY | CL_MEM_COPY_HOST_PTR, (size_t)numPrefixes * sizeof(cl_uint), (void*)prefixWords, &err);
    if (patBytesLen < 1) patBytesLen = 1;
    cl_mem patBytesBuf = clCreateBuffer(ctx, CL_MEM_READ_ONLY | CL_MEM_COPY_HOST_PTR, (size_t)patBytesLen, (void*)patBytes, &err);
    cl_mem patOffsetsBuf = clCreateBuffer(ctx, CL_MEM_READ_ONLY | CL_MEM_COPY_HOST_PTR, (size_t)numPrefixes * sizeof(cl_uint), (void*)patOffsets, &err);
    cl_mem patLensBuf = clCreateBuffer(ctx, CL_MEM_READ_ONLY | CL_MEM_COPY_HOST_PTR, (size_t)numPrefixes * sizeof(cl_uint), (void*)patLens, &err);

    int zero = 0;
    cl_ulong zeroOff = 0;
    cl_mem matchFoundBuf = clCreateBuffer(ctx, CL_MEM_READ_WRITE | CL_MEM_COPY_HOST_PTR, sizeof(int), &zero, &err);
    cl_mem matchOffsetBuf = clCreateBuffer(ctx, CL_MEM_READ_WRITE | CL_MEM_COPY_HOST_PTR, sizeof(cl_ulong), &zeroOff, &err);

    cl_uint nt = (cl_uint)numThreads;
    cl_uint cm = (cl_uint)containsMode;
    cl_uint np = (cl_uint)numPrefixes;
    clSetKernelArg(kern, 0, sizeof(cl_mem), &stateBuf);
    clSetKernelArg(kern, 1, sizeof(cl_mem), &scratchYBuf);
    clSetKernelArg(kern, 2, sizeof(cl_mem), &scratchZBuf);
    clSetKernelArg(kern, 3, sizeof(cl_mem), &scratchProdBuf);
    clSetKernelArg(kern, 4, sizeof(cl_mem), &genBuf);
    clSetKernelArg(kern, 5, sizeof(cl_uint), &nt);
    // arg 6 (batch_base) set per batch
    clSetKernelArg(kern, 7, sizeof(cl_uint), &cm);
    clSetKernelArg(kern, 8, sizeof(cl_uint), &np);
    clSetKernelArg(kern, 9, sizeof(cl_mem), &wantBuf);
    clSetKernelArg(kern, 10, sizeof(cl_mem), &maskBuf);
    clSetKernelArg(kern, 11, sizeof(cl_mem), &wordsBuf);
    clSetKernelArg(kern, 12, sizeof(cl_mem), &patBytesBuf);
    clSetKernelArg(kern, 13, sizeof(cl_mem), &patOffsetsBuf);
    clSetKernelArg(kern, 14, sizeof(cl_mem), &patLensBuf);
    clSetKernelArg(kern, 15, sizeof(cl_mem), &matchFoundBuf);
    clSetKernelArg(kern, 16, sizeof(cl_mem), &matchOffsetBuf);

    OpenCLTorWorker* w = (OpenCLTorWorker*)calloc(1, sizeof(OpenCLTorWorker));
    w->context = ctx;
    w->queue = queue;
    w->kernel = kern;
    w->program = prog;
    w->stateBuf = stateBuf;
    w->scratchYBuf = scratchYBuf;
    w->scratchZBuf = scratchZBuf;
    w->scratchProdBuf = scratchProdBuf;
    w->genBuf = genBuf;
    w->wantBuf = wantBuf;
    w->maskBuf = maskBuf;
    w->wordsBuf = wordsBuf;
    w->patBytesBuf = patBytesBuf;
    w->patOffsetsBuf = patOffsetsBuf;
    w->patLensBuf = patLensBuf;
    w->matchFoundBuf = matchFoundBuf;
    w->matchOffsetBuf = matchOffsetBuf;
    w->numThreads = nt;
    w->batchBase = 0;
    return w;
}

uint64_t oclRunTorBatch(void* handle, int* matchFound, uint64_t* matchOffset) {
    OpenCLTorWorker* w = (OpenCLTorWorker*)handle;
    if (!w) return 0;

    int zero = 0;
    clEnqueueWriteBuffer(w->queue, w->matchFoundBuf, CL_TRUE, 0, sizeof(int), &zero, 0, NULL, NULL);

    cl_ulong bb = w->batchBase;
    clSetKernelArg(w->kernel, 6, sizeof(cl_ulong), &bb);

    size_t globalSize = (size_t)w->numThreads;
    cl_int err = clEnqueueNDRangeKernel(w->queue, w->kernel, 1, NULL, &globalSize, NULL, 0, NULL, NULL);
    if (err != CL_SUCCESS) return 0;

    clFinish(w->queue);

    int mf = 0;
    cl_ulong mo = 0;
    clEnqueueReadBuffer(w->queue, w->matchFoundBuf, CL_TRUE, 0, sizeof(int), &mf, 0, NULL, NULL);
    if (mf != 0) {
        clEnqueueReadBuffer(w->queue, w->matchOffsetBuf, CL_TRUE, 0, sizeof(cl_ulong), &mo, 0, NULL, NULL);
    }

    w->batchBase += 32ULL;
    *matchFound = mf;
    *matchOffset = (uint64_t)mo;
    return (uint64_t)w->numThreads * 32ULL;
}

void oclFreeTorWorker(void* handle) {
    OpenCLTorWorker* w = (OpenCLTorWorker*)handle;
    if (!w) return;
    clReleaseMemObject(w->matchOffsetBuf);
    clReleaseMemObject(w->matchFoundBuf);
    clReleaseMemObject(w->patLensBuf);
    clReleaseMemObject(w->patOffsetsBuf);
    clReleaseMemObject(w->patBytesBuf);
    clReleaseMemObject(w->wordsBuf);
    clReleaseMemObject(w->maskBuf);
    clReleaseMemObject(w->wantBuf);
    clReleaseMemObject(w->genBuf);
    clReleaseMemObject(w->scratchProdBuf);
    clReleaseMemObject(w->scratchZBuf);
    clReleaseMemObject(w->scratchYBuf);
    clReleaseMemObject(w->stateBuf);
    clReleaseKernel(w->kernel);
    clReleaseProgram(w->program);
    clReleaseCommandQueue(w->queue);
    clReleaseContext(w->context);
    free(w);
}
*/
import "C"
import (
	"encoding/binary"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"filippo.io/edwards25519"
)

const torNumThreads = 32768
const torThreadStride = uint64(1) << 32

// TorGPUAvailable reports whether Tor v3 OpenCL GPU acceleration is available.
func TorGPUAvailable() bool {
	return Available()
}

// NewTorWorker creates a Tor v3 GPU worker using OpenCL Ed25519 curve arithmetic.
func NewTorWorker(cfg TorWorkerConfig) (*TorWorker, error) {
	if !Available() {
		return nil, fmt.Errorf("no OpenCL GPU available")
	}
	if cfg.StartPoint == nil || len(cfg.Prefixes) == 0 {
		return nil, fmt.Errorf("invalid Tor GPU worker config")
	}

	// Build SoA initial extended coordinates for all threads in parallel:
	// thread gid starts at StartPoint + gid * torThreadStride * G.
	var strideBuf [32]byte
	binary.LittleEndian.PutUint64(strideBuf[:8], torThreadStride)
	strideScalar, _ := edwards25519.NewScalar().SetCanonicalBytes(strideBuf[:])
	stridePoint := new(edwards25519.Point).ScalarBaseMult(strideScalar)

	initStates := make([]int32, torNumThreads*40)
	workers := runtime.NumCPU()
	if workers < 1 {
		workers = 1
	}
	if workers > 16 {
		workers = 16
	}
	chunk := (torNumThreads + workers - 1) / workers
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		startGid := w * chunk
		if startGid >= torNumThreads {
			break
		}
		endGid := min(startGid+chunk, torNumThreads)
		wg.Add(1)
		go func(from, to int) {
			defer wg.Done()
			var offBuf [32]byte
			binary.LittleEndian.PutUint64(offBuf[:8], uint64(from)*torThreadStride)
			offScalar, _ := edwards25519.NewScalar().SetCanonicalBytes(offBuf[:])
			cur := new(edwards25519.Point).ScalarBaseMult(offScalar)
			cur.Add(cur, cfg.StartPoint)
			for gid := from; gid < to; gid++ {
				coords := torPointCoords(cur)
				for k := 0; k < 40; k++ {
					initStates[k*torNumThreads+gid] = coords[k]
				}
				cur.Add(cur, stridePoint)
			}
		}(startGid, endGid)
	}
	wg.Wait()

	genPrecomp := torGenPrecomp()
	want, mask, words := CompilePrefixMasks(cfg.Prefixes)
	if len(words) == 0 {
		// Provide dummy mask arrays for contains-only edge cases
		want = make([]uint32, len(cfg.Prefixes)*8)
		mask = make([]uint32, len(cfg.Prefixes)*8)
		words = make([]uint32, len(cfg.Prefixes))
	}

	var patBytes []byte
	patOffsets := make([]uint32, len(cfg.Prefixes))
	patLens := make([]uint32, len(cfg.Prefixes))
	for i, p := range cfg.Prefixes {
		patOffsets[i] = uint32(len(patBytes))
		patLens[i] = uint32(len(p))
		patBytes = append(patBytes, []byte(p)...)
	}
	if len(patBytes) == 0 {
		patBytes = []byte{0}
	}

	containsFlag := 0
	if cfg.Contains {
		containsFlag = 1
	}

	handle := C.oclNewTorWorker(
		C.int(cfg.DeviceIndex),
		C.int(torNumThreads),
		(*C.int)(unsafe.Pointer(&initStates[0])),
		(*C.int)(unsafe.Pointer(&genPrecomp[0])),
		C.int(containsFlag),
		C.int(len(cfg.Prefixes)),
		(*C.uint)(unsafe.Pointer(&want[0])),
		(*C.uint)(unsafe.Pointer(&mask[0])),
		(*C.uint)(unsafe.Pointer(&words[0])),
		(*C.uchar)(unsafe.Pointer(&patBytes[0])),
		C.int(len(patBytes)),
		(*C.uint)(unsafe.Pointer(&patOffsets[0])),
		(*C.uint)(unsafe.Pointer(&patLens[0])),
	)
	if handle == nil {
		return nil, fmt.Errorf("failed to create OpenCL Tor v3 worker")
	}

	return &TorWorker{impl: &openclTorWorker{handle: handle}}, nil
}

type openclTorWorker struct {
	handle unsafe.Pointer
}

func (w *openclTorWorker) runBatch() (TorBatchResult, error) {
	var mf C.int
	var mo C.uint64_t
	checked := C.oclRunTorBatch(w.handle, &mf, &mo)
	if checked == 0 {
		return TorBatchResult{}, fmt.Errorf("OpenCL Tor kernel execution failed")
	}
	return TorBatchResult{
		Found:       mf != 0,
		MatchOffset: uint64(mo),
		Checked:     uint64(checked),
	}, nil
}

func (w *openclTorWorker) close() {
	if w.handle != nil {
		C.oclFreeTorWorker(w.handle)
		w.handle = nil
	}
}
