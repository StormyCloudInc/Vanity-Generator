//go:build darwin

#import <Metal/Metal.h>
#import <Foundation/Foundation.h>
#include <stdlib.h>
#include <string.h>
#include "metal_bridge.h"

// Embedded Metal shader source (unrolled 16-word register SHA-256 + multi-prefix bitmasks)
static NSString* const shaderSource = @"\n"
"#include <metal_stdlib>\n"
"using namespace metal;\n"
"\n"
"#define ITERS_PER_THREAD 64\n"
"constant uint K[64] = {\n"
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
"inline uint rotr(uint x, uint n) { return rotate(x, 32u - n); }\n"
"inline uint ch(uint x, uint y, uint z) { return (x & y) ^ (~x & z); }\n"
"inline uint maj(uint x, uint y, uint z) { return (x & y) ^ (x & z) ^ (y & z); }\n"
"inline uint ep0(uint x) { return rotr(x, 2) ^ rotr(x, 13) ^ rotr(x, 22); }\n"
"inline uint ep1(uint x) { return rotr(x, 6) ^ rotr(x, 11) ^ rotr(x, 25); }\n"
"inline uint sig0(uint x) { return rotr(x, 7) ^ rotr(x, 18) ^ (x >> 3); }\n"
"inline uint sig1(uint x) { return rotr(x, 17) ^ rotr(x, 19) ^ (x >> 10); }\n"
"inline uint bswap32(uint x) {\n"
"    return (x >> 24) | ((x >> 8) & 0xff00u) | ((x << 8) & 0xff0000u) | (x << 24);\n"
"}\n"
"\n"
"#define RND(a,b,c,d,e,f,g,h,kw) do { \\\n"
"    uint t1 = (h) + ep1(e) + ch(e, f, g) + (kw); \\\n"
"    uint t2 = ep0(a) + maj(a, b, c); \\\n"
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
"#define EXP(i) (w[(i)&15] += sig1(w[((i)-2)&15]) + w[((i)-7)&15] + sig0(w[((i)-15)&15]))\n"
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
"struct VanityParams {\n"
"    ulong counter_base;\n"
"    uint num_prefixes;\n"
"};\n"
"\n"
"kernel void vanity_search(\n"
"    constant const uint* tmpl [[buffer(0)]],\n"
"    constant const uint* block2_kw [[buffer(1)]],\n"
"    constant const VanityParams& params [[buffer(2)]],\n"
"    constant const uint* want_words [[buffer(3)]],\n"
"    constant const uint* mask_words [[buffer(4)]],\n"
"    constant const uint* prefix_words [[buffer(5)]],\n"
"    device atomic_int* match_found [[buffer(6)]],\n"
"    device ulong* match_counter [[buffer(7)]],\n"
"    uint gid [[thread_position_in_grid]]\n"
") {\n"
"    if (atomic_load_explicit(match_found, memory_order_relaxed) != 0) return;\n"
"\n"
"    ulong base = params.counter_base + (ulong)gid * (ulong)ITERS_PER_THREAD;\n"
"    uint mh0 = tmpl[0], mh1 = tmpl[1], mh2 = tmpl[2], mh3 = tmpl[3];\n"
"    uint mh4 = tmpl[4], mh5 = tmpl[5], mh6 = tmpl[6], mh7 = tmpl[7];\n"
"\n"
"    for (uint iter = 0; iter < ITERS_PER_THREAD; iter++) {\n"
"        ulong counter = base + (ulong)iter;\n"
"\n"
"        uint w[16];\n"
"        w[0] = bswap32((uint)counter);\n"
"        w[1] = bswap32((uint)(counter >> 32));\n"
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
"        a = h0; b = h1; c = h2; d = h3;\n"
"        e = h4; f = h5; g = h6; h = h7;\n"
"        R8_B2(0);  R8_B2(8);  R8_B2(16); R8_B2(24);\n"
"        R8_B2(32); R8_B2(40); R8_B2(48); R8_B2(56);\n"
"        h0 += a;\n"
"\n"
"        for (uint p = 0; p < params.num_prefixes; p++) {\n"
"            uint off = p * 8;\n"
"            if ((h0 & mask_words[off]) != want_words[off]) continue;\n"
"            uint nw = prefix_words[p];\n"
"            if (nw > 1) {\n"
"                uint st[8] = { h0, h1 + b, h2 + c, h3 + d, h4 + e, h5 + f, h6 + g, h7 + h };\n"
"                bool ok = true;\n"
"                for (uint k = 1; k < nw; k++) {\n"
"                    if ((st[k] & mask_words[off + k]) != want_words[off + k]) {\n"
"                        ok = false;\n"
"                        break;\n"
"                    }\n"
"                }\n"
"                if (!ok) continue;\n"
"            }\n"
"            int expected = 0;\n"
"            if (atomic_compare_exchange_weak_explicit(match_found, &expected, 1,\n"
"                    memory_order_relaxed, memory_order_relaxed)) {\n"
"                *match_counter = counter;\n"
"            }\n"
"            return;\n"
"        }\n"
"    }\n"
"}\n";

// ---- Bridge implementation ----

typedef struct {
    id<MTLDevice> device;
    id<MTLCommandQueue> queue;
    id<MTLComputePipelineState> pipeline;
    id<MTLBuffer> destBuf;
    id<MTLBuffer> block2Buf;
    id<MTLBuffer> paramsBuf;
    id<MTLBuffer> wantBuf;
    id<MTLBuffer> maskBuf;
    id<MTLBuffer> wordsBuf;
    id<MTLBuffer> matchFoundBuf;
    id<MTLBuffer> matchCounterBuf;
    NSUInteger maxThreadsPerGroup;
} MetalWorker;

typedef struct __attribute__((packed)) {
    uint64_t counter_base;
    uint32_t num_prefixes;
} VanityParams;

int metalAvailable(void) {
    @autoreleasepool {
        id<MTLDevice> dev = MTLCreateSystemDefaultDevice();
        return dev != nil ? 1 : 0;
    }
}

char** metalListDevices(int* count) {
    @autoreleasepool {
        NSArray<id<MTLDevice>>* devices = MTLCopyAllDevices();
        if (devices == nil || [devices count] == 0) {
            // Fall back to default device
            id<MTLDevice> dev = MTLCreateSystemDefaultDevice();
            if (dev == nil) {
                *count = 0;
                return NULL;
            }
            *count = 1;
            char** names = (char**)malloc(sizeof(char*));
            const char* name = [[dev name] UTF8String];
            names[0] = strdup(name);
            return names;
        }

        int n = (int)[devices count];
        *count = n;
        char** names = (char**)malloc(sizeof(char*) * n);
        for (int i = 0; i < n; i++) {
            const char* name = [[devices[i] name] UTF8String];
            names[i] = strdup(name);
        }
        return names;
    }
}

void* metalNewWorker(int deviceIndex, const unsigned char* destTemplate,
                     const unsigned int* block2KW,
                     int numPrefixes, const unsigned int* wantWords,
                     const unsigned int* maskWords, const unsigned int* prefixWords) {
    @autoreleasepool {
        if (numPrefixes <= 0) return NULL;
        // Get device
        id<MTLDevice> device = nil;
        NSArray<id<MTLDevice>>* devices = MTLCopyAllDevices();
        if (devices != nil && [devices count] > 0 && deviceIndex < (int)[devices count]) {
            device = devices[deviceIndex];
        } else {
            device = MTLCreateSystemDefaultDevice();
        }
        if (device == nil) return NULL;

        // Compile shader
        NSError* error = nil;
        MTLCompileOptions* options = [[MTLCompileOptions alloc] init];
        options.fastMathEnabled = YES;
        id<MTLLibrary> library = [device newLibraryWithSource:shaderSource options:options error:&error];
        if (library == nil) {
            NSLog(@"Metal shader compile error: %@", error);
            return NULL;
        }

        id<MTLFunction> function = [library newFunctionWithName:@"vanity_search"];
        if (function == nil) {
            NSLog(@"Metal function 'vanity_search' not found");
            return NULL;
        }

        id<MTLComputePipelineState> pipeline = [device newComputePipelineStateWithFunction:function error:&error];
        if (pipeline == nil) {
            NSLog(@"Metal pipeline error: %@", error);
            return NULL;
        }

        // Create command queue
        id<MTLCommandQueue> queue = [device newCommandQueue];
        if (queue == nil) return NULL;

        // Create buffers (newBufferWithBytes returns +1 owned in non-ARC)
        id<MTLBuffer> destBuf = [device newBufferWithBytes:destTemplate
                                                    length:160
                                                   options:MTLResourceStorageModeShared];
        id<MTLBuffer> block2Buf = [device newBufferWithBytes:block2KW
                                                      length:64 * sizeof(uint32_t)
                                                     options:MTLResourceStorageModeShared];

        VanityParams params;
        params.counter_base = 0;
        params.num_prefixes = (uint32_t)numPrefixes;

        id<MTLBuffer> paramsBuf = [device newBufferWithBytes:&params
                                                      length:sizeof(VanityParams)
                                                     options:MTLResourceStorageModeShared];
        id<MTLBuffer> wantBuf = [device newBufferWithBytes:wantWords
                                                    length:(NSUInteger)numPrefixes * 8 * sizeof(uint32_t)
                                                   options:MTLResourceStorageModeShared];
        id<MTLBuffer> maskBuf = [device newBufferWithBytes:maskWords
                                                    length:(NSUInteger)numPrefixes * 8 * sizeof(uint32_t)
                                                   options:MTLResourceStorageModeShared];
        id<MTLBuffer> wordsBuf = [device newBufferWithBytes:prefixWords
                                                     length:(NSUInteger)numPrefixes * sizeof(uint32_t)
                                                    options:MTLResourceStorageModeShared];

        int32_t zero = 0;
        id<MTLBuffer> matchFoundBuf = [device newBufferWithBytes:&zero
                                                          length:sizeof(int32_t)
                                                         options:MTLResourceStorageModeShared];

        uint64_t zeroCounter = 0;
        id<MTLBuffer> matchCounterBuf = [device newBufferWithBytes:&zeroCounter
                                                            length:sizeof(uint64_t)
                                                           options:MTLResourceStorageModeShared];

        if (!destBuf || !block2Buf || !paramsBuf || !wantBuf || !maskBuf || !wordsBuf || !matchFoundBuf || !matchCounterBuf) {
            if (matchCounterBuf) CFRelease((__bridge CFTypeRef)matchCounterBuf);
            if (matchFoundBuf) CFRelease((__bridge CFTypeRef)matchFoundBuf);
            if (wordsBuf) CFRelease((__bridge CFTypeRef)wordsBuf);
            if (maskBuf) CFRelease((__bridge CFTypeRef)maskBuf);
            if (wantBuf) CFRelease((__bridge CFTypeRef)wantBuf);
            if (paramsBuf) CFRelease((__bridge CFTypeRef)paramsBuf);
            if (block2Buf) CFRelease((__bridge CFTypeRef)block2Buf);
            if (destBuf) CFRelease((__bridge CFTypeRef)destBuf);
            return NULL;
        }

        // Allocate worker struct
        MetalWorker* worker = (MetalWorker*)calloc(1, sizeof(MetalWorker));
        worker->device = device;
        worker->queue = queue;
        worker->pipeline = pipeline;
        worker->destBuf = destBuf;
        worker->block2Buf = block2Buf;
        worker->paramsBuf = paramsBuf;
        worker->wantBuf = wantBuf;
        worker->maskBuf = maskBuf;
        worker->wordsBuf = wordsBuf;
        worker->matchFoundBuf = matchFoundBuf;
        worker->matchCounterBuf = matchCounterBuf;
        worker->maxThreadsPerGroup = [pipeline maxTotalThreadsPerThreadgroup];

        // Retain device (not +1 owned); queue, pipeline, and buffers are already +1 owned
        CFRetain((__bridge CFTypeRef)device);
        CFRetain((__bridge CFTypeRef)queue);
        CFRetain((__bridge CFTypeRef)pipeline);

        return worker;
    }
}

unsigned long metalRunBatch(void* handle, unsigned long counterStart, unsigned long batchSize,
                            int* matchFound, unsigned long* matchCounter) {
    @autoreleasepool {
        MetalWorker* worker = (MetalWorker*)handle;
        if (!worker) return 0;

        NSUInteger numThreads = (NSUInteger)(batchSize / 64);
        if (numThreads == 0) numThreads = 1;
        unsigned long actualBatch = (unsigned long)numThreads * 64UL;

        // Update params with new counter_base
        VanityParams* params = (VanityParams*)[worker->paramsBuf contents];
        params->counter_base = (uint64_t)counterStart;

        // Reset match_found to 0
        int32_t* found = (int32_t*)[worker->matchFoundBuf contents];
        *found = 0;

        // Create command buffer and encoder
        id<MTLCommandBuffer> cmdBuf = [worker->queue commandBuffer];
        if (cmdBuf == nil) return 0;

        id<MTLComputeCommandEncoder> encoder = [cmdBuf computeCommandEncoder];
        if (encoder == nil) return 0;

        [encoder setComputePipelineState:worker->pipeline];
        [encoder setBuffer:worker->destBuf offset:0 atIndex:0];
        [encoder setBuffer:worker->block2Buf offset:0 atIndex:1];
        [encoder setBuffer:worker->paramsBuf offset:0 atIndex:2];
        [encoder setBuffer:worker->wantBuf offset:0 atIndex:3];
        [encoder setBuffer:worker->maskBuf offset:0 atIndex:4];
        [encoder setBuffer:worker->wordsBuf offset:0 atIndex:5];
        [encoder setBuffer:worker->matchFoundBuf offset:0 atIndex:6];
        [encoder setBuffer:worker->matchCounterBuf offset:0 atIndex:7];

        // Calculate grid size
        NSUInteger threadGroupSize = worker->maxThreadsPerGroup;
        if (threadGroupSize > 256) threadGroupSize = 256;
        MTLSize gridSize = MTLSizeMake(numThreads, 1, 1);
        MTLSize groupSize = MTLSizeMake(threadGroupSize, 1, 1);

        [encoder dispatchThreads:gridSize threadsPerThreadgroup:groupSize];
        [encoder endEncoding];

        [cmdBuf commit];
        [cmdBuf waitUntilCompleted];

        if ([cmdBuf status] == MTLCommandBufferStatusError) {
            NSLog(@"Metal command buffer error: %@", [cmdBuf error]);
            return 0;
        }

        // Read results
        *matchFound = *(int32_t*)[worker->matchFoundBuf contents];
        *matchCounter = *(uint64_t*)[worker->matchCounterBuf contents];

        return actualBatch;
    }
}

void metalFreeWorker(void* handle) {
    @autoreleasepool {
        MetalWorker* worker = (MetalWorker*)handle;
        if (!worker) return;

        CFRelease((__bridge CFTypeRef)worker->matchCounterBuf);
        CFRelease((__bridge CFTypeRef)worker->matchFoundBuf);
        CFRelease((__bridge CFTypeRef)worker->wordsBuf);
        CFRelease((__bridge CFTypeRef)worker->maskBuf);
        CFRelease((__bridge CFTypeRef)worker->wantBuf);
        CFRelease((__bridge CFTypeRef)worker->paramsBuf);
        CFRelease((__bridge CFTypeRef)worker->block2Buf);
        CFRelease((__bridge CFTypeRef)worker->destBuf);
        CFRelease((__bridge CFTypeRef)worker->pipeline);
        CFRelease((__bridge CFTypeRef)worker->queue);
        CFRelease((__bridge CFTypeRef)worker->device);
        free(worker);
    }
}
