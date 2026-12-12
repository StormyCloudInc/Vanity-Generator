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

// SHA-256 + multi-prefix bitmask OpenCL kernel
// Uses __constant memory for template/block2/masks, 16-word register ringbuffer
// with unrolled 8-round groups (zero local memory spills), and 64 counters/thread.
static const char* kernelSource =
"#define ITERS_PER_THREAD 64\n"
"__constant uint K[64] = {\n"
"    0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5,\n"
"    0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,\n"
"    0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3,\n"
"    0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,\n"
"    0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc,\n"
"    0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,\n"
"    0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7,\n"
"    0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,\n"
"    0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13,\n"
"    0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,\n"
"    0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3,\n"
"    0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,\n"
"    0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5,\n"
"    0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,\n"
"    0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208,\n"
"    0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2\n"
"};\n"
"\n"
"inline uint rotr_u(uint x, uint n) { return rotate(x, (uint)(32 - n)); }\n"
"inline uint ch_u(uint x, uint y, uint z) { return bitselect(z, y, x); }\n"
"inline uint maj_u(uint x, uint y, uint z) { return bitselect(x, y, x ^ z); }\n"
"inline uint ep0_u(uint x) { return rotr_u(x, 2) ^ rotr_u(x, 13) ^ rotr_u(x, 22); }\n"
"inline uint ep1_u(uint x) { return rotr_u(x, 6) ^ rotr_u(x, 11) ^ rotr_u(x, 25); }\n"
"inline uint sig0_u(uint x) { return rotr_u(x, 7) ^ rotr_u(x, 18) ^ (x >> 3); }\n"
"inline uint sig1_u(uint x) { return rotr_u(x, 17) ^ rotr_u(x, 19) ^ (x >> 10); }\n"
"inline uint bswap32_u(uint x) {\n"
"    return (x >> 24) | ((x >> 8) & 0xff00u) | ((x << 8) & 0xff0000u) | (x << 24);\n"
"}\n"
"\n"
"#define RND(a,b,c,d,e,f,g,h,kw) do { \\\n"
"    uint t1 = (h) + ep1_u(e) + ch_u(e, f, g) + (kw); \\\n"
"    uint t2 = ep0_u(a) + maj_u(a, b, c); \\\n"
"    (d) += t1; \\\n"
"    (h) = t1 + t2; \\\n"
"} while (0)\n"
"\n"
"#define R8_B1_INIT(base) \\\n"
"    RND(a,b,c,d,e,f,g,h, K[(base)+0] + w[(base)+0]); \\\n"
"    RND(h,a,b,c,d,e,f,g, K[(base)+1] + w[(base)+1]); \\\n"
"    RND(g,h,a,b,c,d,e,f, K[(base)+2] + w[(base)+2]); \\\n"
"    RND(f,g,h,a,b,c,d,e, K[(base)+3] + w[(base)+3]); \\\n"
"    RND(e,f,g,h,a,b,c,d, K[(base)+4] + w[(base)+4]); \\\n"
"    RND(d,e,f,g,h,a,b,c, K[(base)+5] + w[(base)+5]); \\\n"
"    RND(c,d,e,f,g,h,a,b, K[(base)+6] + w[(base)+6]); \\\n"
"    RND(b,c,d,e,f,g,h,a, K[(base)+7] + w[(base)+7])\n"
"\n"
"#define EXP(i) (w[(i)&15] += sig1_u(w[((i)-2)&15]) + w[((i)-7)&15] + sig0_u(w[((i)-15)&15]))\n"
"\n"
"#define R8_B1_EXP(base) \\\n"
"    RND(a,b,c,d,e,f,g,h, K[(base)+0] + EXP((base)+0)); \\\n"
"    RND(h,a,b,c,d,e,f,g, K[(base)+1] + EXP((base)+1)); \\\n"
"    RND(g,h,a,b,c,d,e,f, K[(base)+2] + EXP((base)+2)); \\\n"
"    RND(f,g,h,a,b,c,d,e, K[(base)+3] + EXP((base)+3)); \\\n"
"    RND(e,f,g,h,a,b,c,d, K[(base)+4] + EXP((base)+4)); \\\n"
"    RND(d,e,f,g,h,a,b,c, K[(base)+5] + EXP((base)+5)); \\\n"
"    RND(c,d,e,f,g,h,a,b, K[(base)+6] + EXP((base)+6)); \\\n"
"    RND(b,c,d,e,f,g,h,a, K[(base)+7] + EXP((base)+7))\n"
"\n"
"#define R8_B2(base) \\\n"
"    RND(a,b,c,d,e,f,g,h, block2_kw[(base)+0]); \\\n"
"    RND(h,a,b,c,d,e,f,g, block2_kw[(base)+1]); \\\n"
"    RND(g,h,a,b,c,d,e,f, block2_kw[(base)+2]); \\\n"
"    RND(f,g,h,a,b,c,d,e, block2_kw[(base)+3]); \\\n"
"    RND(e,f,g,h,a,b,c,d, block2_kw[(base)+4]); \\\n"
"    RND(d,e,f,g,h,a,b,c, block2_kw[(base)+5]); \\\n"
"    RND(c,d,e,f,g,h,a,b, block2_kw[(base)+6]); \\\n"
"    RND(b,c,d,e,f,g,h,a, block2_kw[(base)+7])\n"
"\n"
"__kernel void vanity_search(\n"
"    __constant const uint* tmpl,\n"
"    __constant const uint* block2_kw,\n"
"    const ulong counter_base,\n"
"    const uint num_prefixes,\n"
"    __constant const uint* want_words,\n"
"    __constant const uint* mask_words,\n"
"    __constant const uint* prefix_words,\n"
"    __global int* match_found,\n"
"    __global ulong* match_counter\n"
") {\n"
"    if (*match_found != 0) return;\n"
"\n"
"    ulong gid = get_global_id(0);\n"
"    ulong base = counter_base + gid * (ulong)ITERS_PER_THREAD;\n"
"\n"
"    uint mh0 = tmpl[0], mh1 = tmpl[1], mh2 = tmpl[2], mh3 = tmpl[3];\n"
"    uint mh4 = tmpl[4], mh5 = tmpl[5], mh6 = tmpl[6], mh7 = tmpl[7];\n"
"\n"
"    for (uint iter = 0; iter < ITERS_PER_THREAD; iter++) {\n"
"        ulong counter = base + (ulong)iter;\n"
"\n"
"        uint w[16];\n"
"        w[0] = bswap32_u((uint)counter);\n"
"        w[1] = bswap32_u((uint)(counter >> 32));\n"
"        w[2] = tmpl[10]; w[3] = tmpl[11]; w[4] = tmpl[12]; w[5] = tmpl[13];\n"
"        w[6] = tmpl[14]; w[7] = tmpl[15]; w[8] = tmpl[16]; w[9] = tmpl[17];\n"
"        w[10] = tmpl[18]; w[11] = tmpl[19]; w[12] = tmpl[20]; w[13] = tmpl[21];\n"
"        w[14] = tmpl[22]; w[15] = tmpl[23];\n"
"\n"
"        uint a = mh0, b = mh1, c = mh2, d = mh3;\n"
"        uint e = mh4, f = mh5, g = mh6, h = mh7;\n"
"        R8_B1_INIT(0);  R8_B1_INIT(8);\n"
"        R8_B1_EXP(16);  R8_B1_EXP(24);  R8_B1_EXP(32);\n"
"        R8_B1_EXP(40);  R8_B1_EXP(48);  R8_B1_EXP(56);\n"
"        uint h0 = mh0 + a, h1 = mh1 + b, h2 = mh2 + c, h3 = mh3 + d;\n"
"        uint h4 = mh4 + e, h5 = mh5 + f, h6 = mh6 + g, h7 = mh7 + h;\n"
"\n"
"        // Block 2: message schedule + K[i] precomputed in __constant memory\n"
"        a = h0; b = h1; c = h2; d = h3;\n"
"        e = h4; f = h5; g = h6; h = h7;\n"
"        R8_B2(0);  R8_B2(8);  R8_B2(16); R8_B2(24);\n"
"        R8_B2(32); R8_B2(40); R8_B2(48); R8_B2(56);\n"
"        h0 += a;\n"
"\n"
"        for (uint p = 0; p < num_prefixes; p++) {\n"
"            uint off = p * 8;\n"
"            if ((h0 & mask_words[off]) != want_words[off]) continue;\n"
"            uint nw = prefix_words[p];\n"
"            if (nw > 1) {\n"
"                uint st[8] = { h0, h1 + b, h2 + c, h3 + d, h4 + e, h5 + f, h6 + g, h7 + h };\n"
"                int ok = 1;\n"
"                for (uint k = 1; k < nw; k++) {\n"
"                    if ((st[k] & mask_words[off + k]) != want_words[off + k]) {\n"
"                        ok = 0;\n"
"                        break;\n"
"                    }\n"
"                }\n"
"                if (!ok) continue;\n"
"            }\n"
"            if (atomic_cmpxchg(match_found, 0, 1) == 0) {\n"
"                *match_counter = counter;\n"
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
    cl_mem destBuf;
    cl_mem block2Buf;
    cl_mem wantBuf;
    cl_mem maskBuf;
    cl_mem wordsBuf;
    cl_mem matchFoundBuf;
    cl_mem matchCounterBuf;
} OpenCLWorker;

static cl_device_id* g_devices = NULL;
static int g_deviceCount = 0;
static int g_initialized = 0;

static void ensureInit(void) {
    if (g_initialized) return;
    g_initialized = 1;

    cl_uint numPlatforms = 0;
    cl_int err = clGetPlatformIDs(0, NULL, &numPlatforms);
    if (err != CL_SUCCESS || numPlatforms == 0) {
        fprintf(stderr, "[gpu] no OpenCL platforms found (err=%d): no OpenCL runtime/driver (ICD) is installed\n", err);
#ifdef __linux__
        fprintf(stderr, "[gpu] AMD on Linux: install an OpenCL ICD, e.g. 'sudo apt install mesa-opencl-icd' (Debian/Ubuntu) or ROCm, then verify with 'clinfo'\n");
        fprintf(stderr, "[gpu] NVIDIA on Linux: the proprietary driver provides OpenCL (package 'nvidia-opencl-icd' on Debian)\n");
#endif
        return;
    }

    cl_platform_id* platforms = (cl_platform_id*)malloc(sizeof(cl_platform_id) * numPlatforms);
    clGetPlatformIDs(numPlatforms, platforms, NULL);

    // Count all GPU devices across platforms
    int total = 0;
    for (cl_uint p = 0; p < numPlatforms; p++) {
        char pname[256] = "?", pver[256] = "?";
        clGetPlatformInfo(platforms[p], CL_PLATFORM_NAME, sizeof(pname), pname, NULL);
        clGetPlatformInfo(platforms[p], CL_PLATFORM_VERSION, sizeof(pver), pver, NULL);
        cl_uint nd = 0;
        err = clGetDeviceIDs(platforms[p], CL_DEVICE_TYPE_GPU, 0, NULL, &nd);
        if (err != CL_SUCCESS && err != CL_DEVICE_NOT_FOUND)
            fprintf(stderr, "[gpu] platform %u \"%s\" (%s): clGetDeviceIDs error %d\n", p, pname, pver, err);
        else
            fprintf(stderr, "[gpu] platform %u \"%s\" (%s): %u GPU device(s)\n", p, pname, pver, nd);
        total += nd;
    }
    if (total == 0) {
        fprintf(stderr, "[gpu] OpenCL is installed but no platform exposes a GPU device; GPU acceleration disabled\n");
        free(platforms);
        return;
    }

    g_devices = (cl_device_id*)malloc(sizeof(cl_device_id) * total);
    int idx = 0;
    for (cl_uint p = 0; p < numPlatforms; p++) {
        cl_uint nd = 0;
        clGetDeviceIDs(platforms[p], CL_DEVICE_TYPE_GPU, 0, NULL, &nd);
        if (nd > 0) {
            clGetDeviceIDs(platforms[p], CL_DEVICE_TYPE_GPU, nd, g_devices + idx, NULL);
            idx += nd;
        }
    }
    g_deviceCount = idx;
    for (int i = 0; i < g_deviceCount; i++) {
        char dname[256] = "?", dvendor[256] = "?", dver[256] = "?";
        clGetDeviceInfo(g_devices[i], CL_DEVICE_NAME, sizeof(dname), dname, NULL);
        clGetDeviceInfo(g_devices[i], CL_DEVICE_VENDOR, sizeof(dvendor), dvendor, NULL);
        clGetDeviceInfo(g_devices[i], CL_DEVICE_VERSION, sizeof(dver), dver, NULL);
        fprintf(stderr, "[gpu] device %d: %s (%s, %s)\n", i, dname, dvendor, dver);
    }
    free(platforms);
}

int oclAvailable(void) {
    ensureInit();
    return g_deviceCount > 0 ? 1 : 0;
}

int oclDeviceCount(void) {
    ensureInit();
    return g_deviceCount;
}

cl_device_id oclGetDevice(int index) {
    ensureInit();
    if (index < 0 || index >= g_deviceCount) return NULL;
    return g_devices[index];
}

char* oclDeviceName(int index) {
    ensureInit();
    if (index < 0 || index >= g_deviceCount) return strdup("Unknown");
    char name[256];
    clGetDeviceInfo(g_devices[index], CL_DEVICE_NAME, sizeof(name), name, NULL);
    return strdup(name);
}

char* oclDeviceVendor(int index) {
    ensureInit();
    if (index < 0 || index >= g_deviceCount) return strdup("Unknown");
    char vendor[256];
    clGetDeviceInfo(g_devices[index], CL_DEVICE_VENDOR, sizeof(vendor), vendor, NULL);
    return strdup(vendor);
}

// Compiles and runs a tiny kernel exercising the features the real kernels
// need (global int32 atomic_cmpxchg, 64-bit integers). Returns 1 on success.
// Run from a disposable subprocess: broken driver compilers (e.g. Mesa r600)
// abort() instead of returning a build error, killing the calling process.
int oclProbeDevice(int index) {
    ensureInit();
    if (index < 0 || index >= g_deviceCount) return 0;

    cl_device_id dev = g_devices[index];
    cl_int err;
    const char* src =
        "__kernel void probe(__global int* flag, __global ulong* out) {\n"
        "    ulong gid = get_global_id(0);\n"
        "    if (atomic_cmpxchg(flag, 0, 1) == 0) { out[0] = gid + 1; }\n"
        "}\n";

    cl_context ctx = clCreateContext(NULL, 1, &dev, NULL, NULL, &err);
    if (err != CL_SUCCESS) return 0;
    cl_command_queue q = clCreateCommandQueue(ctx, dev, 0, &err);
    if (err != CL_SUCCESS) { clReleaseContext(ctx); return 0; }

    int ok = 0;
    size_t len = strlen(src);
    cl_program prog = clCreateProgramWithSource(ctx, 1, &src, &len, &err);
    if (err == CL_SUCCESS) {
        err = clBuildProgram(prog, 1, &dev, NULL, NULL, NULL);
        if (err != CL_SUCCESS) {
            char log[2048];
            clGetProgramBuildInfo(prog, dev, CL_PROGRAM_BUILD_LOG, sizeof(log), log, NULL);
            fprintf(stderr, "[gpu] probe build failed on device %d: %s\n", index, log);
        } else {
            cl_kernel k = clCreateKernel(prog, "probe", &err);
            if (err == CL_SUCCESS) {
                int zero = 0;
                cl_ulong outv = 0;
                cl_mem flag = clCreateBuffer(ctx, CL_MEM_READ_WRITE | CL_MEM_COPY_HOST_PTR,
                                             sizeof(int), &zero, &err);
                cl_mem out = clCreateBuffer(ctx, CL_MEM_READ_WRITE | CL_MEM_COPY_HOST_PTR,
                                            sizeof(cl_ulong), &outv, &err);
                clSetKernelArg(k, 0, sizeof(cl_mem), &flag);
                clSetKernelArg(k, 1, sizeof(cl_mem), &out);
                size_t gs = 64;
                if (clEnqueueNDRangeKernel(q, k, 1, NULL, &gs, NULL, 0, NULL, NULL) == CL_SUCCESS &&
                    clFinish(q) == CL_SUCCESS) {
                    cl_ulong res = 0;
                    if (clEnqueueReadBuffer(q, out, CL_TRUE, 0, sizeof(cl_ulong), &res,
                                            0, NULL, NULL) == CL_SUCCESS && res != 0)
                        ok = 1;
                }
                clReleaseMemObject(out);
                clReleaseMemObject(flag);
                clReleaseKernel(k);
            }
        }
        clReleaseProgram(prog);
    }
    clReleaseCommandQueue(q);
    clReleaseContext(ctx);
    return ok;
}

void* oclNewWorker(int deviceIndex, const unsigned char* destTemplate,
                   const unsigned int* block2KW,
                   int numPrefixes, const unsigned int* wantWords,
                   const unsigned int* maskWords, const unsigned int* prefixWords) {
    ensureInit();
    if (deviceIndex < 0 || deviceIndex >= g_deviceCount || numPrefixes <= 0) return NULL;

    cl_device_id dev = g_devices[deviceIndex];
    cl_int err;

    cl_context ctx = clCreateContext(NULL, 1, &dev, NULL, NULL, &err);
    if (err != CL_SUCCESS) return NULL;

    cl_command_queue queue = clCreateCommandQueue(ctx, dev, 0, &err);
    if (err != CL_SUCCESS) { clReleaseContext(ctx); return NULL; }

    const char* src = kernelSource;
    size_t srcLen = strlen(kernelSource);
    cl_program prog = clCreateProgramWithSource(ctx, 1, &src, &srcLen, &err);
    if (err != CL_SUCCESS) { clReleaseCommandQueue(queue); clReleaseContext(ctx); return NULL; }

    err = clBuildProgram(prog, 1, &dev, NULL, NULL, NULL);
    if (err != CL_SUCCESS) {
        char log[4096];
        clGetProgramBuildInfo(prog, dev, CL_PROGRAM_BUILD_LOG, sizeof(log), log, NULL);
        fprintf(stderr, "OpenCL build error: %s\n", log);
        clReleaseProgram(prog);
        clReleaseCommandQueue(queue);
        clReleaseContext(ctx);
        return NULL;
    }

    cl_kernel kern = clCreateKernel(prog, "vanity_search", &err);
    if (err != CL_SUCCESS) {
        clReleaseProgram(prog);
        clReleaseCommandQueue(queue);
        clReleaseContext(ctx);
        return NULL;
    }

    cl_mem destBuf = NULL, block2Buf = NULL, wantBuf = NULL, maskBuf = NULL, wordsBuf = NULL;
    cl_mem matchFoundBuf = NULL, matchCounterBuf = NULL;
    int zero = 0;
    cl_ulong zeroCounter = 0;
    cl_uint np = (cl_uint)numPrefixes;

    destBuf = clCreateBuffer(ctx, CL_MEM_READ_ONLY | CL_MEM_COPY_HOST_PTR, 160, (void*)destTemplate, &err);
    if (err != CL_SUCCESS || !destBuf) goto fail;
    block2Buf = clCreateBuffer(ctx, CL_MEM_READ_ONLY | CL_MEM_COPY_HOST_PTR, 64 * sizeof(cl_uint), (void*)block2KW, &err);
    if (err != CL_SUCCESS || !block2Buf) goto fail;
    wantBuf = clCreateBuffer(ctx, CL_MEM_READ_ONLY | CL_MEM_COPY_HOST_PTR, (size_t)numPrefixes * 8 * sizeof(cl_uint), (void*)wantWords, &err);
    if (err != CL_SUCCESS || !wantBuf) goto fail;
    maskBuf = clCreateBuffer(ctx, CL_MEM_READ_ONLY | CL_MEM_COPY_HOST_PTR, (size_t)numPrefixes * 8 * sizeof(cl_uint), (void*)maskWords, &err);
    if (err != CL_SUCCESS || !maskBuf) goto fail;
    wordsBuf = clCreateBuffer(ctx, CL_MEM_READ_ONLY | CL_MEM_COPY_HOST_PTR, (size_t)numPrefixes * sizeof(cl_uint), (void*)prefixWords, &err);
    if (err != CL_SUCCESS || !wordsBuf) goto fail;
    matchFoundBuf = clCreateBuffer(ctx, CL_MEM_READ_WRITE | CL_MEM_COPY_HOST_PTR, sizeof(int), &zero, &err);
    if (err != CL_SUCCESS || !matchFoundBuf) goto fail;
    matchCounterBuf = clCreateBuffer(ctx, CL_MEM_READ_WRITE | CL_MEM_COPY_HOST_PTR, sizeof(cl_ulong), &zeroCounter, &err);
    if (err != CL_SUCCESS || !matchCounterBuf) goto fail;

    // Set static kernel args
    if (clSetKernelArg(kern, 0, sizeof(cl_mem), &destBuf) != CL_SUCCESS) goto fail;
    if (clSetKernelArg(kern, 1, sizeof(cl_mem), &block2Buf) != CL_SUCCESS) goto fail;
    // arg 2 (counter_base) set per batch
    if (clSetKernelArg(kern, 3, sizeof(cl_uint), &np) != CL_SUCCESS) goto fail;
    if (clSetKernelArg(kern, 4, sizeof(cl_mem), &wantBuf) != CL_SUCCESS) goto fail;
    if (clSetKernelArg(kern, 5, sizeof(cl_mem), &maskBuf) != CL_SUCCESS) goto fail;
    if (clSetKernelArg(kern, 6, sizeof(cl_mem), &wordsBuf) != CL_SUCCESS) goto fail;
    if (clSetKernelArg(kern, 7, sizeof(cl_mem), &matchFoundBuf) != CL_SUCCESS) goto fail;
    if (clSetKernelArg(kern, 8, sizeof(cl_mem), &matchCounterBuf) != CL_SUCCESS) goto fail;

    OpenCLWorker* w = (OpenCLWorker*)calloc(1, sizeof(OpenCLWorker));
    if (!w) goto fail;
    w->context = ctx;
    w->queue = queue;
    w->kernel = kern;
    w->program = prog;
    w->destBuf = destBuf;
    w->block2Buf = block2Buf;
    w->wantBuf = wantBuf;
    w->maskBuf = maskBuf;
    w->wordsBuf = wordsBuf;
    w->matchFoundBuf = matchFoundBuf;
    w->matchCounterBuf = matchCounterBuf;
    return w;

fail:
    if (matchCounterBuf) clReleaseMemObject(matchCounterBuf);
    if (matchFoundBuf) clReleaseMemObject(matchFoundBuf);
    if (wordsBuf) clReleaseMemObject(wordsBuf);
    if (maskBuf) clReleaseMemObject(maskBuf);
    if (wantBuf) clReleaseMemObject(wantBuf);
    if (block2Buf) clReleaseMemObject(block2Buf);
    if (destBuf) clReleaseMemObject(destBuf);
    clReleaseKernel(kern);
    clReleaseProgram(prog);
    clReleaseCommandQueue(queue);
    clReleaseContext(ctx);
    return NULL;
}

uint64_t oclRunBatch(void* handle, uint64_t counterStart, uint64_t batchSize,
                     int* matchFound, uint64_t* matchCounter) {
    OpenCLWorker* w = (OpenCLWorker*)handle;
    if (!w) return 0;

    // Each thread checks 64 consecutive counters
    size_t globalSize = (size_t)(batchSize / 64);
    if (globalSize == 0) globalSize = 1;
    uint64_t actualBatch = (uint64_t)globalSize * 64ULL;

    // Reset match_found
    int zero = 0;
    clEnqueueWriteBuffer(w->queue, w->matchFoundBuf, CL_TRUE, 0, sizeof(int), &zero, 0, NULL, NULL);

    // Set counter_base arg
    cl_ulong cb = (cl_ulong)counterStart;
    clSetKernelArg(w->kernel, 2, sizeof(cl_ulong), &cb);

    // Dispatch
    cl_int err = clEnqueueNDRangeKernel(w->queue, w->kernel, 1, NULL, &globalSize, NULL, 0, NULL, NULL);
    if (err != CL_SUCCESS) return 0;

    clFinish(w->queue);

    // Read results
    int mf = 0;
    cl_ulong mc = 0;
    clEnqueueReadBuffer(w->queue, w->matchFoundBuf, CL_TRUE, 0, sizeof(int), &mf, 0, NULL, NULL);
    if (mf != 0) {
        clEnqueueReadBuffer(w->queue, w->matchCounterBuf, CL_TRUE, 0, sizeof(cl_ulong), &mc, 0, NULL, NULL);
    }

    *matchFound = mf;
    *matchCounter = (uint64_t)mc;
    return actualBatch;
}

void oclFreeWorker(void* handle) {
    OpenCLWorker* w = (OpenCLWorker*)handle;
    if (!w) return;
    clReleaseMemObject(w->matchCounterBuf);
    clReleaseMemObject(w->matchFoundBuf);
    clReleaseMemObject(w->wordsBuf);
    clReleaseMemObject(w->maskBuf);
    clReleaseMemObject(w->wantBuf);
    clReleaseMemObject(w->block2Buf);
    clReleaseMemObject(w->destBuf);
    clReleaseKernel(w->kernel);
    clReleaseProgram(w->program);
    clReleaseCommandQueue(w->queue);
    clReleaseContext(w->context);
    free(w);
}
*/
import "C"
import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"
	"unsafe"
)

// Available returns true if at least one OpenCL GPU device is detected.
func Available() bool {
	return C.oclAvailable() != 0
}

// ListDevices enumerates OpenCL GPU devices and filters out devices whose
// driver cannot compile/run our kernels. Each candidate is probed in a
// subprocess because broken driver compilers (e.g. Mesa r600 on old AMD APUs)
// abort() instead of returning an error, which would kill the app.
func ListDevices() ([]Device, error) {
	count := int(C.oclDeviceCount())
	if count == 0 {
		return nil, nil
	}

	exe, exeErr := os.Executable()

	var devices []Device
	for i := 0; i < count; i++ {
		cName := C.oclDeviceName(C.int(i))
		cVendor := C.oclDeviceVendor(C.int(i))
		d := Device{
			Name:    C.GoString(cName),
			Vendor:  C.GoString(cVendor),
			Backend: "OpenCL",
			Index:   i,
		}
		C.free(unsafe.Pointer(cName))
		C.free(unsafe.Pointer(cVendor))

		if exeErr == nil && !probeDeviceSubprocess(exe, i) {
			fmt.Fprintf(os.Stderr, "[gpu] device %d (%s) failed compute probe; excluding\n", i, d.Name)
			continue
		}
		devices = append(devices, d)
	}
	return devices, nil
}

// probeDeviceSubprocess re-executes this binary in probe mode against one
// device. Any failure — nonzero exit, driver abort(), or hang past the
// timeout — marks the device unusable.
func probeDeviceSubprocess(exe string, index int) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe)
	cmd.Env = append(os.Environ(), ProbeEnv+"="+strconv.Itoa(index))
	cmd.Stderr = os.Stderr
	return cmd.Run() == nil
}

// ProbeMain is the subprocess entry point for probe mode (see ProbeEnv).
func ProbeMain(arg string) int {
	idx, err := strconv.Atoi(arg)
	if err != nil {
		return 2
	}
	if C.oclProbeDevice(C.int(idx)) != 0 {
		return 0
	}
	return 1
}

// NewWorker creates a GPU worker using OpenCL compute.
func NewWorker(cfg WorkerConfig) (*Worker, error) {
	if !Available() {
		return nil, fmt.Errorf("no OpenCL GPU available")
	}

	prefixes := cfg.Prefixes
	if len(prefixes) == 0 && cfg.Prefix != "" {
		prefixes = []string{cfg.Prefix}
	}
	want, mask, words := CompilePrefixMasks(prefixes)
	if len(words) == 0 {
		return nil, fmt.Errorf("no valid prefixes for OpenCL worker")
	}
	block2KW := PrecomputeBlock2KW(cfg.Template)

	handle := C.oclNewWorker(
		C.int(cfg.DeviceIndex),
		(*C.uchar)(unsafe.Pointer(&cfg.Template[0])),
		(*C.uint)(unsafe.Pointer(&block2KW[0])),
		C.int(len(words)),
		(*C.uint)(unsafe.Pointer(&want[0])),
		(*C.uint)(unsafe.Pointer(&mask[0])),
		(*C.uint)(unsafe.Pointer(&words[0])),
	)
	if handle == nil {
		return nil, fmt.Errorf("failed to create OpenCL compute pipeline")
	}

	bs := cfg.BatchSize
	if bs < 1<<24 {
		bs = 1 << 25 // start at ~33.5M hashes to saturate modern GPUs immediately
	}
	return &Worker{
		impl: &openclWorker{handle: handle, batchSize: bs},
	}, nil
}

type openclWorker struct {
	handle    unsafe.Pointer
	batchSize uint64
}

func (w *openclWorker) runBatch(counterStart uint64) (BatchResult, error) {
	var matchFound C.int
	var matchCounter C.uint64_t

	t0 := time.Now()
	checked := C.oclRunBatch(w.handle, C.uint64_t(counterStart), C.uint64_t(w.batchSize), &matchFound, &matchCounter)
	if checked == 0 {
		return BatchResult{}, fmt.Errorf("OpenCL kernel execution failed")
	}
	elapsed := time.Since(t0)

	// Dynamically tune batch size to target ~50-180ms per dispatch
	if matchFound == 0 {
		if elapsed < 40*time.Millisecond && w.batchSize < (1<<28) {
			w.batchSize <<= 1
		} else if elapsed > 200*time.Millisecond && w.batchSize > (1<<21) {
			w.batchSize >>= 1
		}
	}

	return BatchResult{
		Found:        matchFound != 0,
		MatchCounter: uint64(matchCounter),
		Checked:      uint64(checked),
	}, nil
}

func (w *openclWorker) close() {
	if w.handle != nil {
		C.oclFreeWorker(w.handle)
		w.handle = nil
	}
}
