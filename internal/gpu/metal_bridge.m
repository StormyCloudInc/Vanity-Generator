//go:build darwin

#import <Metal/Metal.h>
#import <Foundation/Foundation.h>
#include <stdlib.h>
#include <string.h>
#include "metal_bridge.h"

// ---- Bridge implementation ----

typedef struct {
    id<MTLDevice> device;
    id<MTLCommandQueue> queue;
    id<MTLComputePipelineState> pipeline;
    id<MTLBuffer> paramsBuf;
    id<MTLBuffer> outBuf;
    NSUInteger threadsPerGroup;
} MetalWorker;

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

void* metalNewWorker(int deviceIndex, const char* source) {
    @autoreleasepool {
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
        id<MTLLibrary> library = [device newLibraryWithSource:[NSString stringWithUTF8String:source]
                                                      options:options
                                                        error:&error];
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

        // Create buffers
        id<MTLBuffer> paramsBuf = [device newBufferWithLength:METAL_PARAM_WORDS * sizeof(uint32_t)
                                                      options:MTLResourceStorageModeShared];
        id<MTLBuffer> outBuf = [device newBufferWithLength:METAL_RESULT_WORDS * sizeof(uint32_t)
                                                   options:MTLResourceStorageModeShared];
        if (paramsBuf == nil || outBuf == nil) return NULL;

        // Allocate worker struct
        MetalWorker* worker = (MetalWorker*)calloc(1, sizeof(MetalWorker));
        worker->device = device;
        worker->queue = queue;
        worker->pipeline = pipeline;
        worker->paramsBuf = paramsBuf;
        worker->outBuf = outBuf;
        worker->threadsPerGroup = [pipeline maxTotalThreadsPerThreadgroup];
        if (worker->threadsPerGroup > 256) worker->threadsPerGroup = 256;

        // Retain Objective-C objects
        CFRetain((__bridge CFTypeRef)device);
        CFRetain((__bridge CFTypeRef)queue);
        CFRetain((__bridge CFTypeRef)pipeline);
        CFRetain((__bridge CFTypeRef)paramsBuf);
        CFRetain((__bridge CFTypeRef)outBuf);

        return worker;
    }
}

int metalRunBatch(void* handle, const unsigned int* params, unsigned int count,
                  unsigned int* out) {
    @autoreleasepool {
        MetalWorker* worker = (MetalWorker*)handle;
        if (!worker) return 0;

        memcpy([worker->paramsBuf contents], params, METAL_PARAM_WORDS * sizeof(uint32_t));

        // Reset the found flags
        memset([worker->outBuf contents], 0, METAL_RESULT_WORDS * sizeof(uint32_t));

        // Create command buffer and encoder
        id<MTLCommandBuffer> cmdBuf = [worker->queue commandBuffer];
        if (cmdBuf == nil) return 0;

        id<MTLComputeCommandEncoder> encoder = [cmdBuf computeCommandEncoder];
        if (encoder == nil) return 0;

        [encoder setComputePipelineState:worker->pipeline];
        [encoder setBuffer:worker->paramsBuf offset:0 atIndex:0];
        [encoder setBuffer:worker->outBuf offset:0 atIndex:1];

        MTLSize gridSize = MTLSizeMake(count, 1, 1);
        MTLSize groupSize = MTLSizeMake(worker->threadsPerGroup, 1, 1);

        [encoder dispatchThreads:gridSize threadsPerThreadgroup:groupSize];
        [encoder endEncoding];

        [cmdBuf commit];
        [cmdBuf waitUntilCompleted];

        if ([cmdBuf status] == MTLCommandBufferStatusError) {
            NSLog(@"Metal command buffer error: %@", [cmdBuf error]);
            return 0;
        }

        // Read results
        memcpy(out, [worker->outBuf contents], METAL_RESULT_WORDS * sizeof(uint32_t));
        return 1;
    }
}

void metalFreeWorker(void* handle) {
    @autoreleasepool {
        MetalWorker* worker = (MetalWorker*)handle;
        if (!worker) return;

        CFRelease((__bridge CFTypeRef)worker->outBuf);
        CFRelease((__bridge CFTypeRef)worker->paramsBuf);
        CFRelease((__bridge CFTypeRef)worker->pipeline);
        CFRelease((__bridge CFTypeRef)worker->queue);
        CFRelease((__bridge CFTypeRef)worker->device);
        free(worker);
    }
}
