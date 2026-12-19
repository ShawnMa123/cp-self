//go:build windows

package win32

import (
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	kernel32                      = syscall.NewLazyDLL("kernel32.dll")
	procGetModuleHandleW          = kernel32.NewProc("GetModuleHandleW")
	procGetCurrentThreadId        = kernel32.NewProc("GetCurrentThreadId")
	procCreateMutexW              = kernel32.NewProc("CreateMutexW")
	procCloseHandle               = kernel32.NewProc("CloseHandle")
	procGlobalAlloc               = kernel32.NewProc("GlobalAlloc")
	procGlobalFree                = kernel32.NewProc("GlobalFree")
	procGlobalLock                = kernel32.NewProc("GlobalLock")
	procGlobalUnlock              = kernel32.NewProc("GlobalUnlock")
	procGlobalSize                = kernel32.NewProc("GlobalSize")
	procRtlMoveMemory             = kernel32.NewProc("RtlMoveMemory")
	procOpenProcess               = kernel32.NewProc("OpenProcess")
	procQueryFullProcessImageName = kernel32.NewProc("QueryFullProcessImageNameW")
)

func GetModuleHandle() uintptr {
	r, _, _ := procGetModuleHandleW.Call(0)
	return r
}

func GetCurrentThreadId() uint32 {
	r, _, _ := procGetCurrentThreadId.Call()
	return uint32(r)
}

func CreateMutex(name string) (handle uintptr, alreadyExists bool, err error) {
	ptr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, false, err
	}
	r, _, callErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(ptr)))
	if r == 0 {
		return 0, false, callErr
	}
	if errno, ok := callErr.(syscall.Errno); ok && errno == ERROR_ALREADY_EXISTS {
		return r, true, nil
	}
	return r, false, nil
}

func CloseHandle(h uintptr) {
	if h != 0 {
		procCloseHandle.Call(h)
	}
}

func GlobalAlloc(flags uint32, size uintptr) uintptr {
	r, _, _ := procGlobalAlloc.Call(uintptr(flags), size)
	return r
}

func GlobalFree(hMem uintptr) {
	if hMem != 0 {
		procGlobalFree.Call(hMem)
	}
}

func GlobalLock(hMem uintptr) uintptr {
	r, _, _ := procGlobalLock.Call(hMem)
	return r
}

func GlobalUnlock(hMem uintptr) {
	procGlobalUnlock.Call(hMem)
}

func GlobalSize(hMem uintptr) uintptr {
	r, _, _ := procGlobalSize.Call(hMem)
	return r
}

// CopyToHGlobal allocates movable global memory and copies src bytes into it.
func CopyToHGlobal(src []byte) uintptr {
	if len(src) == 0 {
		return 0
	}
	hMem := GlobalAlloc(GMEM_MOVEABLE, uintptr(len(src)))
	if hMem == 0 {
		return 0
	}
	ptr := GlobalLock(hMem)
	if ptr == 0 {
		GlobalFree(hMem)
		return 0
	}
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&src[0])), uintptr(len(src)))
	GlobalUnlock(hMem)
	return hMem
}

// ReadFromHGlobal copies all bytes out of a global memory handle.
func ReadFromHGlobal(hMem uintptr) []byte {
	if hMem == 0 {
		return nil
	}
	size := GlobalSize(hMem)
	if size == 0 {
		return nil
	}
	ptr := GlobalLock(hMem)
	if ptr == 0 {
		return nil
	}
	defer GlobalUnlock(hMem)
	out := make([]byte, size)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&out[0])), ptr, size)
	return out
}

// CopyMemory copies src bytes directly into a native destination pointer via RtlMoveMemory.
func CopyMemory(dst uintptr, src []byte) {
	if dst == 0 || len(src) == 0 {
		return
	}
	procRtlMoveMemory.Call(dst, uintptr(unsafe.Pointer(&src[0])), uintptr(len(src)))
}

// WriteMinMaxTrackSize updates PtMinTrackSize on an OS-provided MINMAXINFO pointer (WM_GETMINMAXINFO lParam).
func WriteMinMaxTrackSize(lp uintptr, minW, minH int32) {
	if lp == 0 {
		return
	}
	var mmi MINMAXINFO
	sz := unsafe.Sizeof(mmi)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&mmi)), lp, sz)
	mmi.PtMinTrackSize.X = minW
	mmi.PtMinTrackSize.Y = minH
	procRtlMoveMemory.Call(lp, uintptr(unsafe.Pointer(&mmi)), sz)
}

// ReadRectPtr safely copies a RECT from an OS-provided lParam pointer (e.g., WM_DPICHANGED).
func ReadRectPtr(lp uintptr) RECT {
	var rc RECT
	if lp == 0 {
		return rc
	}
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&rc)), lp, unsafe.Sizeof(rc))
	return rc
}

// QueryProcessName returns the executable basename (e.g. "code.exe") for pid.
func QueryProcessName(pid uint32) string {
	if pid == 0 {
		return ""
	}
	hProc, _, _ := procOpenProcess.Call(PROCESS_QUERY_LIMITED_INFORMATION, 0, uintptr(pid))
	if hProc == 0 {
		return ""
	}
	defer CloseHandle(hProc)

	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	r, _, _ := procQueryFullProcessImageName.Call(
		hProc,
		0,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if r == 0 || size == 0 {
		return ""
	}
	fullPath := syscall.UTF16ToString(buf[:size])
	return filepath.Base(fullPath)
}
