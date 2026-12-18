//go:build windows

package win32

import (
	"syscall"
	"unsafe"
)

var (
	shell32             = syscall.NewLazyDLL("shell32.dll")
	procShellNotifyIcon = shell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW   = shell32.NewProc("ShellExecuteW")
	procDragQueryFileW  = shell32.NewProc("DragQueryFileW")

	comdlg32            = syscall.NewLazyDLL("comdlg32.dll")
	procGetSaveFileName = comdlg32.NewProc("GetSaveFileNameW")
	procGetOpenFileName = comdlg32.NewProc("GetOpenFileNameW")

	dwmapi                           = syscall.NewLazyDLL("dwmapi.dll")
	procDwmSetWindowAttribute        = dwmapi.NewProc("DwmSetWindowAttribute")
	procDwmExtendFrameIntoClientArea = dwmapi.NewProc("DwmExtendFrameIntoClientArea")
)

func ShellNotifyIcon(msg uint32, nid *NOTIFYICONDATAW) bool {
	r, _, _ := procShellNotifyIcon.Call(uintptr(msg), uintptr(unsafe.Pointer(nid)))
	return r != 0
}

func ShellOpenFolder(path string) {
	verb, _ := syscall.UTF16PtrFromString("open")
	file, _ := syscall.UTF16PtrFromString(path)
	procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), 0, 0, SW_SHOWNORMAL)
}

// DragQueryFiles extracts file paths from an HDROP handle.
func DragQueryFiles(hDrop uintptr) []string {
	if hDrop == 0 {
		return nil
	}
	count, _, _ := procDragQueryFileW.Call(hDrop, 0xFFFFFFFF, 0, 0)
	if count == 0 {
		return nil
	}
	paths := make([]string, 0, count)
	for i := uintptr(0); i < count; i++ {
		n, _, _ := procDragQueryFileW.Call(hDrop, i, 0, 0)
		if n == 0 {
			continue
		}
		buf := make([]uint16, n+1)
		procDragQueryFileW.Call(hDrop, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		paths = append(paths, syscall.UTF16ToString(buf))
	}
	return paths
}

// ShowSavePNGDialog opens the native Windows Save As dialog filtered for PNG files.
func ShowSavePNGDialog(owner uintptr, defaultName string) (string, bool) {
	fileBuf := make([]uint16, 1024)
	if defaultName != "" {
		u16, _ := syscall.UTF16FromString(defaultName)
		copy(fileBuf, u16)
	}
	// Filter string uses embedded NULs: "PNG Image (*.png)\0*.png\0All Files (*.*)\0*.*\0\0"
	filter := utf16DoubleNull([]string{"PNG Image (*.png)", "*.png", "All Files (*.*)", "*.*"})
	defExt, _ := syscall.UTF16PtrFromString("png")
	title, _ := syscall.UTF16PtrFromString("另存图片为 PNG - cp-self")

	ofn := OPENFILENAMEW{
		LStructSize: uint32(unsafe.Sizeof(OPENFILENAMEW{})),
		HwndOwner:   owner,
		LpstrFilter: &filter[0],
		NFilterIndex: 1,
		LpstrFile:   &fileBuf[0],
		NMaxFile:    uint32(len(fileBuf)),
		LpstrTitle:  title,
		LpstrDefExt: defExt,
		Flags:       OFN_OVERWRITEPROMPT | OFN_PATHMUSTEXIST | OFN_NOCHANGEDIR,
	}
	r, _, _ := procGetSaveFileName.Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		return "", false
	}
	return syscall.UTF16ToString(fileBuf), true
}

// ShowOpenDBDialog opens the native Windows Open File dialog filtered for SQLite history databases.
func ShowOpenDBDialog(owner uintptr) (string, bool) {
	fileBuf := make([]uint16, 1024)
	filter := utf16DoubleNull([]string{
		"SQLite Database (*.db;*.sqlite;*.sqlite3)", "*.db;*.sqlite;*.sqlite3",
		"All Files (*.*)", "*.*",
	})
	title, _ := syscall.UTF16PtrFromString("选择要导入的 SQLite 历史数据库 - cp-self")

	ofn := OPENFILENAMEW{
		LStructSize:  uint32(unsafe.Sizeof(OPENFILENAMEW{})),
		HwndOwner:    owner,
		LpstrFilter:  &filter[0],
		NFilterIndex: 1,
		LpstrFile:    &fileBuf[0],
		NMaxFile:     uint32(len(fileBuf)),
		LpstrTitle:   title,
		Flags:        OFN_FILEMUSTEXIST | OFN_PATHMUSTEXIST | OFN_NOCHANGEDIR,
	}
	r, _, _ := procGetOpenFileName.Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		return "", false
	}
	return syscall.UTF16ToString(fileBuf), true
}

func utf16DoubleNull(parts []string) []uint16 {
	var out []uint16
	for _, p := range parts {
		u16, _ := syscall.UTF16FromString(p)
		out = append(out, u16...)
	}
	out = append(out, 0)
	return out
}

// SetWindowDarkTitleBar toggles Windows 10/11 dark window title bar frame when supported.
func SetWindowDarkTitleBar(hwnd uintptr, dark bool) {
	if hwnd == 0 || procDwmSetWindowAttribute.Find() != nil {
		return
	}
	var val int32
	if dark {
		val = 1
	}
	procDwmSetWindowAttribute.Call(
		hwnd,
		DWMWA_USE_IMMERSIVE_DARK_MODE,
		uintptr(unsafe.Pointer(&val)),
		unsafe.Sizeof(val),
	)
}

// EnableWindowShadow adds a subtle native DWM drop shadow to frameless popup windows.
func EnableWindowShadow(hwnd uintptr) {
	if hwnd == 0 || procDwmExtendFrameIntoClientArea.Find() != nil {
		return
	}
	m := MARGINS{CxLeftWidth: 0, CxRightWidth: 0, CyTopHeight: 0, CyBottomHeight: 1}
	procDwmExtendFrameIntoClientArea.Call(hwnd, uintptr(unsafe.Pointer(&m)))
}
