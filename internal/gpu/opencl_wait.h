#ifndef OPENCL_WAIT_H
#define OPENCL_WAIT_H

#include <time.h>

// NVIDIA's driver keeps a CPU core busy for as long as it waits for the GPU.
// Sleeping for most of the time a batch is expected to take leaves that core
// to the CPU search. Not on Windows, where a sleep can last 15 ms too long.
#ifdef _WIN32
static double nowNs(void) { return 0; }
static void sleepNs(double ns) { (void)ns; }
#else
static double nowNs(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return t.tv_sec * 1e9 + t.tv_nsec;
}

static void sleepNs(double ns) {
    if (ns < 1e6) return;
    struct timespec t = {(time_t)(ns / 1e9), 0};
    t.tv_nsec = (long)(ns - t.tv_sec * 1e9);
    nanosleep(&t, NULL);
}
#endif

#endif
