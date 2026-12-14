//go:build windows

package ui

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	ole32                        = syscall.NewLazyDLL("ole32.dll")
	pCoInitializeEx              = ole32.NewProc("CoInitializeEx")
	pCoUninitialize              = ole32.NewProc("CoUninitialize")
	pCoCreateInstance            = ole32.NewProc("CoCreateInstance")
	pCoTaskMemFree               = ole32.NewProc("CoTaskMemFree")
	pSHCreateItemFromParsingName = syscall.NewLazyDLL("shell32.dll").NewProc("SHCreateItemFromParsingName")

	clsidFileOpenDialog = syscall.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iidFileOpenDialog   = syscall.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
	iidShellItem        = syscall.GUID{Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee, Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
)

const (
	coinitApartmentThreaded = 0x2
	coinitDisableOLE1DDE    = 0x4
	clsctxInprocServer      = 0x1
	fosPickFolders          = 0x20
	fosForceFileSystem      = 0x40
	sigdnFileSysPath        = 0x80058000
	hresultCancelled        = 0x800704c7

	// Positions in the method tables of IFileOpenDialog and IShellItem
	comRelease         = 2
	dialogShow         = 3
	dialogSetOptions   = 9
	dialogGetOptions   = 10
	dialogSetFolder    = 12
	dialogSetTitle     = 17
	dialogGetResult    = 20
	itemGetDisplayName = 5
)

// comObject is a COM interface pointer: it points at a pointer to the table
// of the interface's methods.
type comObject struct {
	methods *[32]uintptr
}

// call runs the method at a position in the object's method table and
// returns its HRESULT.
func (o *comObject) call(method int, args ...uintptr) uint32 {
	args = append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)
	hr, _, _ := syscall.SyscallN(o.methods[method], args...)
	return uint32(hr)
}

func failed(hr uint32) bool { return int32(hr) < 0 }

// chooseFolder asks for a folder with the system's dialog, starting in start.
// It returns "" when the dialog was cancelled.
func chooseFolder(title, start string) (string, error) {
	// COM is set up per thread, so stay on this one
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := pCoInitializeEx.Call(0, coinitApartmentThreaded|coinitDisableOLE1DDE); !failed(uint32(hr)) {
		defer pCoUninitialize.Call()
	}

	var dialog *comObject
	hr, _, _ := pCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&dialog)))
	if failed(uint32(hr)) || dialog == nil {
		return "", fmt.Errorf("the folder dialog did not open (%#x)", uint32(hr))
	}
	defer dialog.call(comRelease)

	var options uint32
	dialog.call(dialogGetOptions, uintptr(unsafe.Pointer(&options)))
	dialog.call(dialogSetOptions, uintptr(options|fosPickFolders|fosForceFileSystem))
	if titlePtr, err := syscall.UTF16PtrFromString(title); err == nil {
		dialog.call(dialogSetTitle, uintptr(unsafe.Pointer(titlePtr)))
		runtime.KeepAlive(titlePtr)
	}
	if startPtr, err := syscall.UTF16PtrFromString(start); err == nil && start != "" {
		var folder *comObject
		hr, _, _ := pSHCreateItemFromParsingName.Call(
			uintptr(unsafe.Pointer(startPtr)), 0,
			uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&folder)))
		if !failed(uint32(hr)) && folder != nil {
			dialog.call(dialogSetFolder, uintptr(unsafe.Pointer(folder)))
			folder.call(comRelease)
		}
	}

	// Open it over the app's window
	var owner uintptr
	if windowTitle, err := syscall.UTF16PtrFromString("Vanity Domain Generator"); err == nil {
		owner, _, _ = pFindWindowW.Call(0, uintptr(unsafe.Pointer(windowTitle)))
	}
	switch hr := dialog.call(dialogShow, owner); {
	case hr == hresultCancelled:
		return "", nil
	case failed(hr):
		return "", fmt.Errorf("the folder dialog failed (%#x)", hr)
	}

	var chosen *comObject
	if hr := dialog.call(dialogGetResult, uintptr(unsafe.Pointer(&chosen))); failed(hr) || chosen == nil {
		return "", fmt.Errorf("the folder dialog gave no folder (%#x)", hr)
	}
	defer chosen.call(comRelease)

	var path *uint16
	if hr := chosen.call(itemGetDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&path))); failed(hr) || path == nil {
		return "", fmt.Errorf("the chosen folder has no path (%#x)", hr)
	}
	defer pCoTaskMemFree.Call(uintptr(unsafe.Pointer(path)))

	// The path ends at the first zero
	var chars []uint16
	for p := path; *p != 0; p = (*uint16)(unsafe.Add(unsafe.Pointer(p), 2)) {
		chars = append(chars, *p)
	}
	return syscall.UTF16ToString(chars), nil
}
