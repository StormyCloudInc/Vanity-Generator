#ifndef METAL_BRIDGE_H
#define METAL_BRIDGE_H

#include <stdint.h>

// Returns 1 if a Metal GPU device is available, 0 otherwise.
int metalAvailable(void);

// Returns an array of device name strings. Sets *count to the number of devices.
// Caller must free each string and the array itself.
char** metalListDevices(int* count);

// Number of 32-bit words in the parameter buffer passed with every batch.
#define METAL_PARAM_WORDS 52

// Creates a new Metal compute worker. Returns an opaque handle, or NULL on failure.
// source: Metal Shading Language source defining the kernel "vanity_search",
//   which takes the parameter buffer (buffer 0) and a two-word result buffer
//   (buffer 1: found flag, matching nonce)
void* metalNewWorker(int deviceIndex, const char* source);

// Runs count kernel threads with the given METAL_PARAM_WORDS parameters.
// Sets *found to nonzero if a thread matched and *nonce to its nonce.
// Returns 1 on success, 0 on error.
int metalRunBatch(void* handle, const unsigned int* params, unsigned int count,
                  unsigned int* found, unsigned int* nonce);

// Releases all GPU resources.
void metalFreeWorker(void* handle);

#endif
