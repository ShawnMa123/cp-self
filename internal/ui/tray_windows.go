//go:build windows

package ui

import (
	"syscall"
	"unsafe"

	"cp-self/internal/win32"
)

const (
	wmTrayCallback   = win32.WM_APP + 10
	wmImportDone     = win32.WM_APP + 11
	wmSearchDone     = win32.WM_APP + 12
	wmImportProgress = win32.WM_APP + 13
	trayIconID       = 1

	trayMenuOpen     = 4001
	trayMenuSettings = 4002
	trayMenuImportDB = 4007
	trayMenuPause    = 4003
	trayMenuPause5m  = 4008
	trayMenuTheme    = 4004
	trayMenuDataDir  = 4005
	trayMenuExit     = 4006
)

// TrayIcon wraps the Windows taskbar notification area icon and balloon notifications.
type TrayIcon struct {
	hwnd  uintptr
	hIcon uintptr
	added bool
}

func NewTrayIcon(hwnd uintptr) *TrayIcon {
	return &TrayIcon{
		hwnd:  hwnd,
		hIcon: win32.LoadIcon(win32.IDI_APPLICATION),
	}
}

func (t *TrayIcon) Add(tooltip string) bool {
	nid := t.baseNID()
	nid.UFlags = win32.NIF_MESSAGE | win32.NIF_ICON | win32.NIF_TIP
	nid.UCallbackMessage = wmTrayCallback
	copyUTF16(nid.SzTip[:], tooltip)
	if win32.ShellNotifyIcon(win32.NIM_ADD, &nid) {
		t.added = true
		return true
	}
	return false
}

func (t *TrayIcon) UpdateTooltip(tooltip string) {
	if !t.added {
		return
	}
	nid := t.baseNID()
	nid.UFlags = win32.NIF_TIP
	copyUTF16(nid.SzTip[:], tooltip)
	win32.ShellNotifyIcon(win32.NIM_MODIFY, &nid)
}

func (t *TrayIcon) ShowBalloon(title, msg string, warning bool) {
	if !t.added {
		return
	}
	nid := t.baseNID()
	nid.UFlags = win32.NIF_INFO
	copyUTF16(nid.SzInfoTitle[:], title)
	copyUTF16(nid.SzInfo[:], msg)
	if warning {
		nid.DwInfoFlags = win32.NIIF_WARNING
	} else {
		nid.DwInfoFlags = win32.NIIF_INFO
	}
	win32.ShellNotifyIcon(win32.NIM_MODIFY, &nid)
}

func (t *TrayIcon) Remove() {
	if !t.added {
		return
	}
	nid := t.baseNID()
	win32.ShellNotifyIcon(win32.NIM_DELETE, &nid)
	t.added = false
}

func (t *TrayIcon) baseNID() win32.NOTIFYICONDATAW {
	return win32.NOTIFYICONDATAW{
		CbSize: uint32(unsafe.Sizeof(win32.NOTIFYICONDATAW{})),
		HWnd:   t.hwnd,
		UID:    trayIconID,
		HIcon:  t.hIcon,
	}
}

func copyUTF16(dst []uint16, s string) {
	if len(dst) == 0 {
		return
	}
	u16, err := syscall.UTF16FromString(s)
	if err != nil {
		dst[0] = 0
		return
	}
	n := copy(dst, u16)
	if n == len(dst) {
		dst[len(dst)-1] = 0
	}
}
