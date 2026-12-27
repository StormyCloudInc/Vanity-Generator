//go:build linux && cgo

package gpu

/*
#cgo LDFLAGS: -ldl

#include <dlfcn.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

// HIP is the compute interface of AMD's ROCm. Its runtime is loaded when the
// program runs, so that the binary works on machines without it; only the
// calls used here are declared. All of them return 0 on success.
static struct {
    int (*hipInit)(unsigned int flags);
    int (*hipGetDeviceCount)(int* count);
    int (*hipDeviceGet)(int* device, int ordinal);
    int (*hipDeviceGetName)(char* name, int len, int device);
    int (*hipSetDevice)(int device);
    int (*hipDeviceSynchronize)(void);
    int (*hipMalloc)(void** ptr, size_t size);
    int (*hipFree)(void* ptr);
    int (*hipMemcpy)(void* dst, const void* src, size_t size, int kind);
    int (*hipModuleLoadData)(void** module, const void* image);
    int (*hipModuleGetFunction)(void** function, void* module, const char* name);
    int (*hipModuleLaunchKernel)(void* function,
                                 unsigned int gridX, unsigned int gridY, unsigned int gridZ,
                                 unsigned int blockX, unsigned int blockY, unsigned int blockZ,
                                 unsigned int sharedMemBytes, void* stream,
                                 void** kernelParams, void** extra);
    int (*hipModuleUnload)(void* module);

    int (*hiprtcCreateProgram)(void** prog, const char* src, const char* name,
                               int numHeaders, const char** headers, const char** includeNames);
    int (*hiprtcCompileProgram)(void* prog, int numOptions, const char** options);
    int (*hiprtcGetProgramLogSize)(void* prog, size_t* size);
    int (*hiprtcGetProgramLog)(void* prog, char* log);
    int (*hiprtcGetCodeSize)(void* prog, size_t* size);
    int (*hiprtcGetCode)(void* prog, char* code);
    int (*hiprtcDestroyProgram)(void** prog);
} hip;

#define HIP_MEMCPY_HOST_TO_DEVICE 1
#define HIP_MEMCPY_DEVICE_TO_HOST 2

// Number of 32-bit words in the parameter buffer passed with every batch.
#define HIP_PARAM_WORDS 1200

// Number of 32-bit words in the result buffer: a found flag and the matching
// nonce for each prefix the kernel can look for.
#define HIP_RESULT_WORDS 64

// Threads per block of the kernel launch
#define HIP_BLOCK_SIZE 256

// Opens the first library of the given base name that can be found, trying
// the plain name and the versions ROCm has shipped, then ROCm's own directory.
static void* hipOpen(const char* base) {
    static const char* const dirs[] = {"", "/opt/rocm/lib/"};
    static const char* const versions[] = {"", ".7", ".6", ".5"};
    char path[128];
    for (size_t d = 0; d < sizeof(dirs) / sizeof(dirs[0]); d++) {
        for (size_t v = 0; v < sizeof(versions) / sizeof(versions[0]); v++) {
            snprintf(path, sizeof(path), "%s%s.so%s", dirs[d], base, versions[v]);
            void* lib = dlopen(path, RTLD_NOW | RTLD_LOCAL);
            if (lib) return lib;
        }
    }
    return NULL;
}

// Loads the HIP runtime and its run-time compiler. Returns 1 on success;
// otherwise 0, with the reason in err.
static int hipLoad(char* err, size_t errLen) {
    void* lib = hipOpen("libamdhip64");
    if (!lib) {
        snprintf(err, errLen, "HIP runtime (libamdhip64.so) not found");
        return 0;
    }
    // The compiler has its own library in current ROCm; older versions had
    // it inside the runtime
    void* rtc = hipOpen("libhiprtc");
    if (!rtc) rtc = lib;

#define HIP_SYMBOL(from, name) \
    if (!(hip.name = dlsym(from, #name))) { \
        snprintf(err, errLen, "HIP runtime has no %s", #name); \
        return 0; \
    }
    HIP_SYMBOL(lib, hipInit)
    HIP_SYMBOL(lib, hipGetDeviceCount)
    HIP_SYMBOL(lib, hipDeviceGet)
    HIP_SYMBOL(lib, hipDeviceGetName)
    HIP_SYMBOL(lib, hipSetDevice)
    HIP_SYMBOL(lib, hipDeviceSynchronize)
    HIP_SYMBOL(lib, hipMalloc)
    HIP_SYMBOL(lib, hipFree)
    HIP_SYMBOL(lib, hipMemcpy)
    HIP_SYMBOL(lib, hipModuleLoadData)
    HIP_SYMBOL(lib, hipModuleGetFunction)
    HIP_SYMBOL(lib, hipModuleLaunchKernel)
    HIP_SYMBOL(lib, hipModuleUnload)
    HIP_SYMBOL(rtc, hiprtcCreateProgram)
    HIP_SYMBOL(rtc, hiprtcCompileProgram)
    HIP_SYMBOL(rtc, hiprtcGetProgramLogSize)
    HIP_SYMBOL(rtc, hiprtcGetProgramLog)
    HIP_SYMBOL(rtc, hiprtcGetCodeSize)
    HIP_SYMBOL(rtc, hiprtcGetCode)
    HIP_SYMBOL(rtc, hiprtcDestroyProgram)
#undef HIP_SYMBOL

    int code = hip.hipInit(0);
    if (code != 0) {
        snprintf(err, errLen, "hipInit failed (error %d)", code);
        return 0;
    }
    return 1;
}

static int hipDeviceCount(void) {
    int count = 0;
    if (hip.hipGetDeviceCount(&count) != 0) return 0;
    return count;
}

// Caller must free the result.
static char* hipDeviceName(int index) {
    char name[256] = "Unknown";
    int device = index;
    if (hip.hipDeviceGet(&device, index) == 0) {
        hip.hipDeviceGetName(name, sizeof(name), device);
        name[sizeof(name) - 1] = 0;
    }
    return strdup(name);
}

typedef struct {
    int device;
    char* code;
    void* module;
    void* function;
    void* paramsBuf;
    void* outBuf;
    int outDirty;
} HipWorker;

static void hipFreeWorker(void* handle) {
    HipWorker* w = (HipWorker*)handle;
    if (!w) return;
    hip.hipSetDevice(w->device);
    if (w->outBuf) hip.hipFree(w->outBuf);
    if (w->paramsBuf) hip.hipFree(w->paramsBuf);
    if (w->module) hip.hipModuleUnload(w->module);
    free(w->code);
    free(w);
}

// source: HIP C++ source defining the kernel "vanity_search", which takes the
// parameter buffer, the result buffer and the number of threads that have
// work.
// arch: GPU architecture to compile for (such as "gfx90a"), or an empty
// string for that of the device.
// Returns NULL on failure, with the reason in err.
static void* hipNewWorker(int device, const char* source, const char* arch, char* err, size_t errLen) {
    int code = hip.hipSetDevice(device);
    if (code != 0) {
        snprintf(err, errLen, "hipSetDevice failed (error %d)", code);
        return NULL;
    }

    void* prog = NULL;
    code = hip.hiprtcCreateProgram(&prog, source, "vanity_search.cu", 0, NULL, NULL);
    if (code != 0) {
        snprintf(err, errLen, "hiprtcCreateProgram failed (error %d)", code);
        return NULL;
    }

    char archOption[96];
    const char* options[1] = {archOption};
    int numOptions = 0;
    if (arch[0]) {
        snprintf(archOption, sizeof(archOption), "--gpu-architecture=%s", arch);
        numOptions = 1;
    }
    code = hip.hiprtcCompileProgram(prog, numOptions, options);
    if (code != 0) {
        int n = snprintf(err, errLen, "hiprtcCompileProgram failed (error %d): ", code);
        size_t logSize = 0;
        if (n > 0 && (size_t)n < errLen && hip.hiprtcGetProgramLogSize(prog, &logSize) == 0 && logSize > 1) {
            char* log = (char*)calloc(logSize + 1, 1);
            if (hip.hiprtcGetProgramLog(prog, log) == 0) snprintf(err + n, errLen - n, "%s", log);
            free(log);
        }
        hip.hiprtcDestroyProgram(&prog);
        return NULL;
    }

    HipWorker* w = (HipWorker*)calloc(1, sizeof(HipWorker));
    w->device = device;

    size_t codeSize = 0;
    code = hip.hiprtcGetCodeSize(prog, &codeSize);
    if (code == 0 && codeSize > 0) {
        w->code = (char*)malloc(codeSize);
        code = hip.hiprtcGetCode(prog, w->code);
    }
    hip.hiprtcDestroyProgram(&prog);
    if (code != 0 || codeSize == 0) {
        snprintf(err, errLen, "reading the compiled kernel failed (error %d)", code);
        hipFreeWorker(w);
        return NULL;
    }

    if ((code = hip.hipModuleLoadData(&w->module, w->code)) != 0) {
        w->module = NULL;
        snprintf(err, errLen, "hipModuleLoadData failed (error %d)", code);
        hipFreeWorker(w);
        return NULL;
    }
    if ((code = hip.hipModuleGetFunction(&w->function, w->module, "vanity_search")) != 0) {
        snprintf(err, errLen, "hipModuleGetFunction failed (error %d)", code);
        hipFreeWorker(w);
        return NULL;
    }

    unsigned int zero[HIP_RESULT_WORDS] = {0};
    if ((code = hip.hipMalloc(&w->paramsBuf, HIP_PARAM_WORDS * sizeof(unsigned int))) != 0) w->paramsBuf = NULL;
    if (code == 0 && (code = hip.hipMalloc(&w->outBuf, sizeof(zero))) != 0) w->outBuf = NULL;
    if (code == 0) code = hip.hipMemcpy(w->outBuf, zero, sizeof(zero), HIP_MEMCPY_HOST_TO_DEVICE);
    if (code != 0) {
        snprintf(err, errLen, "allocating GPU buffers failed (error %d)", code);
        hipFreeWorker(w);
        return NULL;
    }
    return w;
}

// Runs count kernel threads with the given HIP_PARAM_WORDS parameters.
// Copies the HIP_RESULT_WORDS of the result buffer to out.
// Returns 0 on success, otherwise the HIP error code.
static int hipRunBatch(void* handle, const unsigned int* params, unsigned int count,
                       unsigned int* out) {
    HipWorker* w = (HipWorker*)handle;

    // The current device belongs to the calling thread, which may differ
    // from call to call
    int code = hip.hipSetDevice(w->device);
    if (code != 0) return code;

    code = hip.hipMemcpy(w->paramsBuf, params, HIP_PARAM_WORDS * sizeof(unsigned int), HIP_MEMCPY_HOST_TO_DEVICE);
    if (code != 0) return code;

    // Reset the found flags if the last batch set one
    const size_t outSize = HIP_RESULT_WORDS * sizeof(unsigned int);
    if (w->outDirty) {
        unsigned int zero[HIP_RESULT_WORDS] = {0};
        code = hip.hipMemcpy(w->outBuf, zero, outSize, HIP_MEMCPY_HOST_TO_DEVICE);
        if (code != 0) return code;
        w->outDirty = 0;
    }

    // Dispatch; the last block may have threads without work
    unsigned int blocks = count / HIP_BLOCK_SIZE + (count % HIP_BLOCK_SIZE != 0);
    void* args[3] = {&w->paramsBuf, &w->outBuf, &count};
    code = hip.hipModuleLaunchKernel(w->function, blocks, 1, 1, HIP_BLOCK_SIZE, 1, 1, 0, NULL, args, NULL);
    if (code != 0) return code;

    // Wait for the kernel, then read results
    code = hip.hipDeviceSynchronize();
    if (code != 0) return code;
    code = hip.hipMemcpy(out, w->outBuf, outSize, HIP_MEMCPY_DEVICE_TO_HOST);
    if (code != 0) return code;

    for (int i = 0; i < HIP_RESULT_WORDS; i += 2) {
        if (out[i] != 0) w->outDirty = 1;
    }
    return 0;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"unsafe"
)

// HIPArchEnv is an environment variable naming the GPU architecture to
// compile the HIP kernel for, such as "gfx90a". Normally the HIP compiler
// works it out from the device.
const HIPArchEnv = "VANITYGEN_HIP_ARCH"

var (
	hipOnce sync.Once
	hipErr  error
)

// loadHIP loads the HIP runtime on first use.
func loadHIP() error {
	hipOnce.Do(func() {
		var msg [256]C.char
		if C.hipLoad(&msg[0], C.size_t(len(msg))) == 0 {
			hipErr = errors.New(C.GoString(&msg[0]))
		}
	})
	return hipErr
}

// ListHIPDevices enumerates the GPUs of AMD's HIP runtime (ROCm). They are
// separate from the devices of ListDevices, and are used with NewHIPWorker.
// The error says why HIP cannot be used, such as ROCm not being installed.
func ListHIPDevices() ([]Device, error) {
	if err := loadHIP(); err != nil {
		return nil, err
	}

	var devices []Device
	for i := 0; i < int(C.hipDeviceCount()); i++ {
		cName := C.hipDeviceName(C.int(i))
		devices = append(devices, Device{
			Name:    C.GoString(cName),
			Vendor:  "AMD",
			Backend: "HIP",
			Index:   i,
		})
		C.free(unsafe.Pointer(cName))
	}
	return devices, nil
}

// hipKernelHead opens the HIP C++ source; the shared kernel body follows it.
const hipKernelHead = `typedef unsigned int uint;
#define ROTR(x, n) (((x) >> (n)) | ((x) << (32 - (n))))
` + kernelMacros + `
extern "C" __global__ void vanity_search(const uint* p, uint* out, uint threads) {
    const uint gid = blockIdx.x * blockDim.x + threadIdx.x;
    if (gid >= threads) return;
`

// NewHIPWorker creates a GPU worker using HIP, on a device of ListHIPDevices.
func NewHIPWorker(cfg WorkerConfig) (*Worker, error) {
	if err := loadHIP(); err != nil {
		return nil, err
	}

	return newWorker(cfg, func(kernelBody string) (workerImpl, error) {
		cSource := C.CString(hipKernelHead + kernelBody + "}\n")
		defer C.free(unsafe.Pointer(cSource))
		cArch := C.CString(os.Getenv(HIPArchEnv))
		defer C.free(unsafe.Pointer(cArch))

		var msg [4096]C.char
		handle := C.hipNewWorker(C.int(cfg.DeviceIndex), cSource, cArch, &msg[0], C.size_t(len(msg)))
		if handle == nil {
			return nil, fmt.Errorf("failed to create HIP compute pipeline: %s", C.GoString(&msg[0]))
		}
		return &hipWorker{handle: handle}, nil
	})
}

type hipWorker struct {
	handle unsafe.Pointer
}

func (w *hipWorker) runBatch(params *[paramsLength]uint32, threads uint32, out *[resultLength]uint32) error {
	if code := C.hipRunBatch(w.handle, (*C.uint)(unsafe.Pointer(&params[0])), C.uint(threads), (*C.uint)(unsafe.Pointer(&out[0]))); code != 0 {
		return fmt.Errorf("HIP kernel execution failed (error %d)", int(code))
	}
	return nil
}

func (w *hipWorker) close() {
	if w.handle != nil {
		C.hipFreeWorker(w.handle)
		w.handle = nil
	}
}
