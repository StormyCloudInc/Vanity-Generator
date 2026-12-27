#ifndef METAL_BRIDGE_H
#define METAL_BRIDGE_H

#include <stdint.h>

// Returns 1 if a Metal GPU device is available, 0 otherwise.
int metalAvailable(void);

// Returns an array of device name strings. Sets *count to the number of devices.
// Caller must free each string and the array itself.
char** metalListDevices(int* count);

// Number of 32-bit words in the parameter buffer passed with every batch.
#define METAL_PARAM_WORDS 1200

// Number of 32-bit words in the result buffer: a found flag and the matching
// nonce for each prefix the kernel can look for.
#define METAL_RESULT_WORDS 64

// Creates a new Metal compute worker. Returns an opaque handle, or NULL on failure.
// source: Metal Shading Language source defining the kernel "vanity_search",
//   which takes the parameter buffer (buffer 0) and the result buffer
//   (buffer 1)
void* metalNewWorker(int deviceIndex, const char* source);

// Runs count kernel threads with the given METAL_PARAM_WORDS parameters.
// Copies the METAL_RESULT_WORDS of the result buffer to out.
// Returns 1 on success, 0 on error.
int metalRunBatch(void* handle, const unsigned int* params, unsigned int count,
                  unsigned int* out);

// Releases all GPU resources.
void metalFreeWorker(void* handle);

#endif
