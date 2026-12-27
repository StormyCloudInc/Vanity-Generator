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
#include <string.h>
#include <stdio.h>
#include <time.h>

// Number of 32-bit words in the parameter buffer passed with every batch.
#define OCL_PARAM_WORDS 1200

// Number of 32-bit words in the result buffer: a found flag and the matching
// nonce for each prefix the kernel can look for.
#define OCL_RESULT_WORDS 64

typedef struct {
    cl_context context;
    cl_command_queue queue;
    cl_kernel kernel;
    cl_program program;
    cl_mem paramsBuf;
    cl_mem outBuf;
    int outDirty;
    double nsPerThread; // how long a kernel thread took in the last batch
} OpenCLWorker;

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

// Compiles and runs a tiny kernel as a check of the driver's compiler (global
// int32 atomic_cmpxchg, 64-bit integers). Returns 1 on success.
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

// source: OpenCL C source defining the kernel "vanity_search", which takes
// the parameter buffer and a two-word result buffer (found flag, matching nonce)
void* oclNewWorker(int deviceIndex, const char* source) {
    ensureInit();
    if (deviceIndex < 0 || deviceIndex >= g_deviceCount) return NULL;

    cl_device_id dev = g_devices[deviceIndex];
    cl_int err;

    cl_context ctx = clCreateContext(NULL, 1, &dev, NULL, NULL, &err);
    if (err != CL_SUCCESS) return NULL;

    cl_command_queue queue = clCreateCommandQueue(ctx, dev, 0, &err);
    if (err != CL_SUCCESS) { clReleaseContext(ctx); return NULL; }

    size_t srcLen = strlen(source);
    cl_program prog = clCreateProgramWithSource(ctx, 1, &source, &srcLen, &err);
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

    cl_int err2;
    cl_mem paramsBuf = clCreateBuffer(ctx, CL_MEM_READ_ONLY,
                                      OCL_PARAM_WORDS * sizeof(cl_uint), NULL, &err);
    cl_uint zero[OCL_RESULT_WORDS] = {0};
    cl_mem outBuf = clCreateBuffer(ctx, CL_MEM_READ_WRITE | CL_MEM_COPY_HOST_PTR,
                                   sizeof(zero), zero, &err2);
    if (err != CL_SUCCESS || err2 != CL_SUCCESS) {
        if (err == CL_SUCCESS) clReleaseMemObject(paramsBuf);
        if (err2 == CL_SUCCESS) clReleaseMemObject(outBuf);
        clReleaseKernel(kern);
        clReleaseProgram(prog);
        clReleaseCommandQueue(queue);
        clReleaseContext(ctx);
        return NULL;
    }

    clSetKernelArg(kern, 0, sizeof(cl_mem), &paramsBuf);
    clSetKernelArg(kern, 1, sizeof(cl_mem), &outBuf);

    OpenCLWorker* w = (OpenCLWorker*)calloc(1, sizeof(OpenCLWorker));
    w->context = ctx;
    w->queue = queue;
    w->kernel = kern;
    w->program = prog;
    w->paramsBuf = paramsBuf;
    w->outBuf = outBuf;
    return w;
}

// Runs count kernel threads with the given OCL_PARAM_WORDS parameters.
// Copies the OCL_RESULT_WORDS of the result buffer to out.
// Returns 1 on success, 0 on error.
int oclRunBatch(void* handle, const unsigned int* params, unsigned int count,
                unsigned int* out) {
    OpenCLWorker* w = (OpenCLWorker*)handle;
    if (!w) return 0;

    cl_int err = clEnqueueWriteBuffer(w->queue, w->paramsBuf, CL_TRUE, 0,
                                      OCL_PARAM_WORDS * sizeof(cl_uint), params, 0, NULL, NULL);
    if (err != CL_SUCCESS) return 0;

    // Reset the found flags if the last batch set one
    const size_t outSize = OCL_RESULT_WORDS * sizeof(cl_uint);
    if (w->outDirty) {
        cl_uint zero[OCL_RESULT_WORDS] = {0};
        err = clEnqueueWriteBuffer(w->queue, w->outBuf, CL_TRUE, 0, outSize, zero, 0, NULL, NULL);
        if (err != CL_SUCCESS) return 0;
        w->outDirty = 0;
    }

    // Dispatch
    const double start = nowNs();
    size_t globalSize = (size_t)count;
    err = clEnqueueNDRangeKernel(w->queue, w->kernel, 1, NULL, &globalSize, NULL, 0, NULL, NULL);
    if (err != CL_SUCCESS) return 0;

    // Without the flush the driver may not start the kernel before the read
    err = clFlush(w->queue);
    if (err != CL_SUCCESS) return 0;
    sleepNs(w->nsPerThread * count * 0.9);

    // Read results; the blocking read waits for the kernel to finish. If the
    // sleep was too long, the next one is a tenth shorter.
    err = clEnqueueReadBuffer(w->queue, w->outBuf, CL_TRUE, 0, outSize, out, 0, NULL, NULL);
    if (err != CL_SUCCESS) return 0;
    w->nsPerThread = (nowNs() - start) / count;

    for (int i = 0; i < OCL_RESULT_WORDS; i += 2) {
        if (out[i] != 0) w->outDirty = 1;
    }
    return 1;
}

void oclFreeWorker(void* handle) {
    OpenCLWorker* w = (OpenCLWorker*)handle;
    if (!w) return;
    clReleaseMemObject(w->outBuf);
    clReleaseMemObject(w->paramsBuf);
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

// openclKernelHead opens the OpenCL C source; the shared kernel body follows it.
const openclKernelHead = `#define ROTR(x, n) rotate((uint)(x), (uint)(32 - (n)))
` + kernelMacros + `
__kernel void vanity_search(__global const uint* p, __global uint* out) {
    const uint gid = (uint)get_global_id(0);
`

// NewWorker creates a GPU worker using OpenCL compute.
func NewWorker(cfg WorkerConfig) (*Worker, error) {
	if !Available() {
		return nil, fmt.Errorf("no OpenCL GPU available")
	}

	return newWorker(cfg, func(kernelBody string) (workerImpl, error) {
		cSource := C.CString(openclKernelHead + kernelBody + "}\n")
		defer C.free(unsafe.Pointer(cSource))

		handle := C.oclNewWorker(C.int(cfg.DeviceIndex), cSource)
		if handle == nil {
			return nil, fmt.Errorf("failed to create OpenCL compute pipeline")
		}
		return &openclWorker{handle: handle}, nil
	})
}

type openclWorker struct {
	handle unsafe.Pointer
}

func (w *openclWorker) runBatch(params *[paramsLength]uint32, threads uint32, out *[resultLength]uint32) error {
	if C.oclRunBatch(w.handle, (*C.uint)(unsafe.Pointer(&params[0])), C.uint(threads), (*C.uint)(unsafe.Pointer(&out[0]))) == 0 {
		return fmt.Errorf("OpenCL kernel execution failed")
	}
	return nil
}

func (w *openclWorker) close() {
	if w.handle != nil {
		C.oclFreeWorker(w.handle)
		w.handle = nil
	}
}
