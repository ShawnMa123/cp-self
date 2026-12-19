//go:build windows

package win32

import (
	"encoding/binary"
	"syscall"
	"unsafe"
)

var (
	user32                           = syscall.NewLazyDLL("user32.dll")
	procRegisterClassExW             = user32.NewProc("RegisterClassExW")
	procCreateWindowExW              = user32.NewProc("CreateWindowExW")
	procDestroyWindow                = user32.NewProc("DestroyWindow")
	procDefWindowProcW               = user32.NewProc("DefWindowProcW")
	procCallWindowProcW              = user32.NewProc("CallWindowProcW")
	procGetMessageW                  = user32.NewProc("GetMessageW")
	procTranslateMessage             = user32.NewProc("TranslateMessage")
	procDispatchMessageW             = user32.NewProc("DispatchMessageW")
	procPostQuitMessage              = user32.NewProc("PostQuitMessage")
	procPostMessageW                 = user32.NewProc("PostMessageW")
	procSendMessageW                 = user32.NewProc("SendMessageW")
	procRegisterWindowMessageW       = user32.NewProc("RegisterWindowMessageW")
	procShowWindow                   = user32.NewProc("ShowWindow")
	procUpdateWindow                 = user32.NewProc("UpdateWindow")
	procIsWindowVisible              = user32.NewProc("IsWindowVisible")
	procIsWindow                     = user32.NewProc("IsWindow")
	procSetWindowPos                 = user32.NewProc("SetWindowPos")
	procMoveWindow                   = user32.NewProc("MoveWindow")
	procGetWindowRect                = user32.NewProc("GetWindowRect")
	procGetClientRect                = user32.NewProc("GetClientRect")
	procInvalidateRect               = user32.NewProc("InvalidateRect")
	procBeginPaint                   = user32.NewProc("BeginPaint")
	procEndPaint                     = user32.NewProc("EndPaint")
	procGetDC                        = user32.NewProc("GetDC")
	procReleaseDC                    = user32.NewProc("ReleaseDC")
	procFillRect                     = user32.NewProc("FillRect")
	procFrameRect                    = user32.NewProc("FrameRect")
	procDrawTextW                    = user32.NewProc("DrawTextW")
	procSetTimer                     = user32.NewProc("SetTimer")
	procKillTimer                    = user32.NewProc("KillTimer")
	procLoadCursorW                  = user32.NewProc("LoadCursorW")
	procLoadIconW                    = user32.NewProc("LoadIconW")
	procCreateIconFromResourceEx     = user32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon                  = user32.NewProc("DestroyIcon")
	procSetCursor                    = user32.NewProc("SetCursor")
	procGetCursorPos                 = user32.NewProc("GetCursorPos")
	procSetFocus                     = user32.NewProc("SetFocus")
	procGetFocus                     = user32.NewProc("GetFocus")
	procSetForegroundWindow          = user32.NewProc("SetForegroundWindow")
	procGetForegroundWindow          = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId     = user32.NewProc("GetWindowThreadProcessId")
	procAttachThreadInput            = user32.NewProc("AttachThreadInput")
	procGetGUIThreadInfo             = user32.NewProc("GetGUIThreadInfo")
	procGetWindowTextW               = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW         = user32.NewProc("GetWindowTextLengthW")
	procSetWindowTextW               = user32.NewProc("SetWindowTextW")
	procGetClassNameW                = user32.NewProc("GetClassNameW")
	procRegisterHotKey               = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey             = user32.NewProc("UnregisterHotKey")
	procAddClipboardFormatListener   = user32.NewProc("AddClipboardFormatListener")
	procRemoveClipboardFormatListener = user32.NewProc("RemoveClipboardFormatListener")
	procRegisterClipboardFormatW     = user32.NewProc("RegisterClipboardFormatW")
	procOpenClipboard                = user32.NewProc("OpenClipboard")
	procCloseClipboard               = user32.NewProc("CloseClipboard")
	procEmptyClipboard               = user32.NewProc("EmptyClipboard")
	procGetClipboardData             = user32.NewProc("GetClipboardData")
	procSetClipboardData             = user32.NewProc("SetClipboardData")
	procIsClipboardFormatAvailable   = user32.NewProc("IsClipboardFormatAvailable")
	procGetClipboardOwner            = user32.NewProc("GetClipboardOwner")
	procGetClipboardSequenceNumber   = user32.NewProc("GetClipboardSequenceNumber")
	procSendInput                    = user32.NewProc("SendInput")
	procGetAsyncKeyState             = user32.NewProc("GetAsyncKeyState")
	procGetKeyState                  = user32.NewProc("GetKeyState")
	procMapVirtualKeyW               = user32.NewProc("MapVirtualKeyW")
	procCreatePopupMenu              = user32.NewProc("CreatePopupMenu")
	procAppendMenuW                  = user32.NewProc("AppendMenuW")
	procTrackPopupMenu               = user32.NewProc("TrackPopupMenu")
	procDestroyMenu                  = user32.NewProc("DestroyMenu")
	procMonitorFromPoint             = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW              = user32.NewProc("GetMonitorInfoW")
	procGetSystemMetrics             = user32.NewProc("GetSystemMetrics")
	procSystemParametersInfoW        = user32.NewProc("SystemParametersInfoW")
	procSetScrollInfo                = user32.NewProc("SetScrollInfo")
	procGetScrollInfo                = user32.NewProc("GetScrollInfo")
	procMessageBoxW                  = user32.NewProc("MessageBoxW")
	procSetWindowLongPtrW            = user32.NewProc("SetWindowLongPtrW")
	procGetWindowLongPtrW            = user32.NewProc("GetWindowLongPtrW")
	procTrackMouseEvent              = user32.NewProc("TrackMouseEvent")
	procSetProcessDpiAwarenessCtx    = user32.NewProc("SetProcessDpiAwarenessContext")
	procGetDpiForWindow              = user32.NewProc("GetDpiForWindow")
	procEnableWindow                 = user32.NewProc("EnableWindow")
	procSetCapture                   = user32.NewProc("SetCapture")
	procReleaseCapture               = user32.NewProc("ReleaseCapture")
	procClientToScreen               = user32.NewProc("ClientToScreen")
)

func EnablePerMonitorDPI() {
	if procSetProcessDpiAwarenessCtx.Find() == nil {
		procSetProcessDpiAwarenessCtx.Call(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)
	}
}

func GetDpiForWindow(hwnd uintptr) uint32 {
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		r, _, _ := procGetDpiForWindow.Call(hwnd)
		if r > 0 {
			return uint32(r)
		}
	}
	return 96
}

func RegisterClassEx(wc *WNDCLASSEXW) (uint16, error) {
	r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(wc)))
	if r == 0 {
		return 0, err
	}
	return uint16(r), nil
}

func CreateWindowEx(exStyle uint32, className, windowName string, style uint32, x, y, w, h int32, parent, menu, instance, param uintptr) (uintptr, error) {
	clsPtr, err := syscall.UTF16PtrFromString(className)
	if err != nil {
		return 0, err
	}
	var titlePtr *uint16
	if windowName != "" {
		titlePtr, err = syscall.UTF16PtrFromString(windowName)
		if err != nil {
			return 0, err
		}
	}
	r, _, callErr := procCreateWindowExW.Call(
		uintptr(exStyle),
		uintptr(unsafe.Pointer(clsPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		uintptr(style),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		parent, menu, instance, param,
	)
	if r == 0 {
		return 0, callErr
	}
	return r, nil
}

func DestroyWindow(hwnd uintptr) {
	if hwnd != 0 {
		procDestroyWindow.Call(hwnd)
	}
}

func DefWindowProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

func CallWindowProc(prev uintptr, hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := procCallWindowProcW.Call(prev, hwnd, uintptr(msg), wp, lp)
	return r
}

func GetMessage(m *MSG, hwnd uintptr, minMsg, maxMsg uint32) int32 {
	r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(m)), hwnd, uintptr(minMsg), uintptr(maxMsg))
	return int32(r)
}

func TranslateMessage(m *MSG) {
	procTranslateMessage.Call(uintptr(unsafe.Pointer(m)))
}

func DispatchMessage(m *MSG) {
	procDispatchMessageW.Call(uintptr(unsafe.Pointer(m)))
}

func PostQuitMessage(code int32) {
	procPostQuitMessage.Call(uintptr(code))
}

func PostMessage(hwnd uintptr, msg uint32, wp, lp uintptr) bool {
	r, _, _ := procPostMessageW.Call(hwnd, uintptr(msg), wp, lp)
	return r != 0
}

func SendMessage(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := procSendMessageW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

func RegisterWindowMessage(name string) uint32 {
	ptr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0
	}
	r, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(ptr)))
	return uint32(r)
}

func ShowWindow(hwnd uintptr, cmd int32) {
	procShowWindow.Call(hwnd, uintptr(cmd))
}

func UpdateWindow(hwnd uintptr) {
	procUpdateWindow.Call(hwnd)
}

func IsWindowVisible(hwnd uintptr) bool {
	r, _, _ := procIsWindowVisible.Call(hwnd)
	return r != 0
}

func IsWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procIsWindow.Call(hwnd)
	return r != 0
}

func SetWindowPos(hwnd, insertAfter uintptr, x, y, cx, cy int32, flags uint32) bool {
	r, _, _ := procSetWindowPos.Call(hwnd, insertAfter, uintptr(x), uintptr(y), uintptr(cx), uintptr(cy), uintptr(flags))
	return r != 0
}

func MoveWindow(hwnd uintptr, x, y, w, h int32, repaint bool) {
	var rep uintptr
	if repaint {
		rep = 1
	}
	procMoveWindow.Call(hwnd, uintptr(x), uintptr(y), uintptr(w), uintptr(h), rep)
}

func GetWindowRect(hwnd uintptr) RECT {
	var rc RECT
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	return rc
}

func GetClientRect(hwnd uintptr) RECT {
	var rc RECT
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	return rc
}

func InvalidateRect(hwnd uintptr, rc *RECT, erase bool) {
	var e uintptr
	if erase {
		e = 1
	}
	procInvalidateRect.Call(hwnd, uintptr(unsafe.Pointer(rc)), e)
}

func BeginPaint(hwnd uintptr, ps *PAINTSTRUCT) uintptr {
	r, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(ps)))
	return r
}

func EndPaint(hwnd uintptr, ps *PAINTSTRUCT) {
	procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(ps)))
}

func GetDC(hwnd uintptr) uintptr {
	r, _, _ := procGetDC.Call(hwnd)
	return r
}

func ReleaseDC(hwnd, hdc uintptr) {
	procReleaseDC.Call(hwnd, hdc)
}

func FillRect(hdc uintptr, rc *RECT, brush uintptr) {
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(rc)), brush)
}

func FrameRect(hdc uintptr, rc *RECT, brush uintptr) {
	procFrameRect.Call(hdc, uintptr(unsafe.Pointer(rc)), brush)
}

func DrawText(hdc uintptr, text string, rc *RECT, format uint32) int32 {
	if text == "" {
		return 0
	}
	u16, err := syscall.UTF16FromString(text)
	if err != nil || len(u16) <= 1 {
		return 0
	}
	r, _, _ := procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(rc)), uintptr(format))
	return int32(r)
}

func SetTimer(hwnd, id uintptr, elapseMS uint32) {
	procSetTimer.Call(hwnd, id, uintptr(elapseMS), 0)
}

func KillTimer(hwnd, id uintptr) {
	procKillTimer.Call(hwnd, id)
}

func LoadCursor(id uintptr) uintptr {
	r, _, _ := procLoadCursorW.Call(0, id)
	return r
}

func LoadIcon(id uintptr) uintptr {
	r, _, _ := procLoadIconW.Call(0, id)
	return r
}

func DestroyIcon(hIcon uintptr) {
	if hIcon != 0 {
		procDestroyIcon.Call(hIcon)
	}
}

// CreateIconFromICO selects the best-matching resolution frame from a standard
// Windows .ico buffer and creates an HICON scaled to desiredPx x desiredPx.
func CreateIconFromICO(ico []byte, desiredPx int32) uintptr {
	if len(ico) < 6 || binary.LittleEndian.Uint16(ico[0:2]) != 0 || binary.LittleEndian.Uint16(ico[2:4]) != 1 {
		return 0
	}
	count := int(binary.LittleEndian.Uint16(ico[4:6]))
	if count == 0 || len(ico) < 6+count*16 {
		return 0
	}
	if desiredPx <= 0 {
		desiredPx = 32
	}

	bestIdx := -1
	bestDim := int32(0)
	for i := 0; i < count; i++ {
		off := 6 + i*16
		dim := int32(ico[off])
		if dim == 0 {
			dim = 256
		}
		bytesInRes := int(binary.LittleEndian.Uint32(ico[off+8 : off+12]))
		imgOff := int(binary.LittleEndian.Uint32(ico[off+12 : off+16]))
		if bytesInRes <= 0 || imgOff < 0 || imgOff+bytesInRes > len(ico) {
			continue
		}
		if bestIdx < 0 {
			bestIdx = i
			bestDim = dim
			continue
		}
		// Prefer exact match, else smallest size >= desiredPx, else largest available.
		if dim == desiredPx {
			bestIdx = i
			bestDim = dim
			break
		}
		if bestDim < desiredPx {
			if dim > bestDim {
				bestIdx = i
				bestDim = dim
			}
		} else if dim >= desiredPx && dim < bestDim {
			bestIdx = i
			bestDim = dim
		}
	}
	if bestIdx < 0 {
		return 0
	}

	entryOff := 6 + bestIdx*16
	size := binary.LittleEndian.Uint32(ico[entryOff+8 : entryOff+12])
	imgOff := binary.LittleEndian.Uint32(ico[entryOff+12 : entryOff+16])
	payload := ico[imgOff : imgOff+size]
	r, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&payload[0])),
		uintptr(len(payload)),
		1,          // fIcon = TRUE
		0x00030000, // dwVer
		uintptr(desiredPx),
		uintptr(desiredPx),
		0, // LR_DEFAULTCOLOR
	)
	return r
}

func SetCursor(hCursor uintptr) {
	procSetCursor.Call(hCursor)
}

func GetCursorPos() POINT {
	var pt POINT
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return pt
}

func SetFocus(hwnd uintptr) uintptr {
	r, _, _ := procSetFocus.Call(hwnd)
	return r
}

func GetFocus() uintptr {
	r, _, _ := procGetFocus.Call()
	return r
}

func SetForegroundWindow(hwnd uintptr) bool {
	r, _, _ := procSetForegroundWindow.Call(hwnd)
	return r != 0
}

func GetForegroundWindow() uintptr {
	r, _, _ := procGetForegroundWindow.Call()
	return r
}

func GetWindowThreadProcessId(hwnd uintptr) (threadID, processID uint32) {
	var pid uint32
	tid, _, _ := procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return uint32(tid), pid
}

func AttachThreadInput(idAttach, idAttachTo uint32, attach bool) bool {
	var f uintptr
	if attach {
		f = 1
	}
	r, _, _ := procAttachThreadInput.Call(uintptr(idAttach), uintptr(idAttachTo), f)
	return r != 0
}

func GetGUIThreadInfo(threadID uint32) (GUITHREADINFO, bool) {
	var info GUITHREADINFO
	info.CbSize = uint32(unsafe.Sizeof(info))
	r, _, _ := procGetGUIThreadInfo.Call(uintptr(threadID), uintptr(unsafe.Pointer(&info)))
	return info, r != 0
}

func GetWindowText(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf)
}

func SetWindowText(hwnd uintptr, text string) {
	ptr, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(ptr)))
}

func GetClassName(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func RegisterHotKey(hwnd uintptr, id int, modifiers, vk uint32) error {
	r, _, err := procRegisterHotKey.Call(hwnd, uintptr(id), uintptr(modifiers), uintptr(vk))
	if r == 0 {
		return err
	}
	return nil
}

func UnregisterHotKey(hwnd uintptr, id int) {
	procUnregisterHotKey.Call(hwnd, uintptr(id))
}

func AddClipboardFormatListener(hwnd uintptr) bool {
	r, _, _ := procAddClipboardFormatListener.Call(hwnd)
	return r != 0
}

func RemoveClipboardFormatListener(hwnd uintptr) {
	procRemoveClipboardFormatListener.Call(hwnd)
}

func RegisterClipboardFormat(name string) uint32 {
	ptr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0
	}
	r, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(ptr)))
	return uint32(r)
}

func OpenClipboard(hwnd uintptr) bool {
	r, _, _ := procOpenClipboard.Call(hwnd)
	return r != 0
}

func CloseClipboard() {
	procCloseClipboard.Call()
}

func EmptyClipboard() bool {
	r, _, _ := procEmptyClipboard.Call()
	return r != 0
}

func GetClipboardData(format uint32) uintptr {
	r, _, _ := procGetClipboardData.Call(uintptr(format))
	return r
}

func SetClipboardData(format uint32, hMem uintptr) uintptr {
	r, _, _ := procSetClipboardData.Call(uintptr(format), hMem)
	return r
}

func IsClipboardFormatAvailable(format uint32) bool {
	r, _, _ := procIsClipboardFormatAvailable.Call(uintptr(format))
	return r != 0
}

func GetClipboardOwner() uintptr {
	r, _, _ := procGetClipboardOwner.Call()
	return r
}

func GetClipboardSequenceNumber() uint32 {
	r, _, _ := procGetClipboardSequenceNumber.Call()
	return uint32(r)
}

func SendKeyInputs(inputs []KeyInput) uint32 {
	if len(inputs) == 0 {
		return 0
	}
	r, _, _ := procSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&inputs[0])),
		unsafe.Sizeof(KeyInput{}),
	)
	return uint32(r)
}

func GetAsyncKeyState(vk uint32) int16 {
	r, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return int16(r)
}

func GetKeyState(vk uint32) int16 {
	r, _, _ := procGetKeyState.Call(uintptr(vk))
	return int16(r)
}

func MapVirtualKey(code, mapType uint32) uint32 {
	r, _, _ := procMapVirtualKeyW.Call(uintptr(code), uintptr(mapType))
	return uint32(r)
}

func CreatePopupMenu() uintptr {
	r, _, _ := procCreatePopupMenu.Call()
	return r
}

func AppendMenu(hMenu uintptr, flags uint32, id uintptr, text string) {
	var ptr *uint16
	if text != "" {
		ptr, _ = syscall.UTF16PtrFromString(text)
	}
	procAppendMenuW.Call(hMenu, uintptr(flags), id, uintptr(unsafe.Pointer(ptr)))
}

func TrackPopupMenu(hMenu uintptr, flags uint32, x, y int32, hwnd uintptr) uint32 {
	r, _, _ := procTrackPopupMenu.Call(hMenu, uintptr(flags), uintptr(x), uintptr(y), 0, hwnd, 0)
	return uint32(r)
}

func DestroyMenu(hMenu uintptr) {
	if hMenu != 0 {
		procDestroyMenu.Call(hMenu)
	}
}

func GetMonitorWorkArea(pt POINT) RECT {
	packed := uintptr(uint32(pt.X)) | (uintptr(uint32(pt.Y)) << 32)
	hMon, _, _ := procMonitorFromPoint.Call(packed, MONITOR_DEFAULTTONEAREST)
	if hMon != 0 {
		var mi MONITORINFO
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
		if r != 0 {
			return mi.RcWork
		}
	}
	return RECT{
		Left:   0,
		Top:    0,
		Right:  GetSystemMetrics(SM_CXSCREEN),
		Bottom: GetSystemMetrics(SM_CYSCREEN),
	}
}

func GetSystemMetrics(idx int32) int32 {
	r, _, _ := procGetSystemMetrics.Call(uintptr(idx))
	return int32(r)
}

func ClearForegroundLockTimeout() {
	procSystemParametersInfoW.Call(SPI_SETFOREGROUNDLOCKTIMEOUT, 0, 0, 0)
}

func SetScrollInfo(hwnd uintptr, bar int32, si *SCROLLINFO, redraw bool) int32 {
	var r uintptr
	if redraw {
		r = 1
	}
	ret, _, _ := procSetScrollInfo.Call(hwnd, uintptr(bar), uintptr(unsafe.Pointer(si)), r)
	return int32(ret)
}

func GetScrollInfo(hwnd uintptr, bar int32, si *SCROLLINFO) bool {
	r, _, _ := procGetScrollInfo.Call(hwnd, uintptr(bar), uintptr(unsafe.Pointer(si)))
	return r != 0
}

func MessageBox(hwnd uintptr, text, caption string, flags uint32) int32 {
	tPtr, _ := syscall.UTF16PtrFromString(text)
	cPtr, _ := syscall.UTF16PtrFromString(caption)
	r, _, _ := procMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(tPtr)), uintptr(unsafe.Pointer(cPtr)), uintptr(flags))
	return int32(r)
}

func SetWindowLongPtr(hwnd uintptr, index int32, newVal uintptr) uintptr {
	r, _, _ := procSetWindowLongPtrW.Call(hwnd, uintptr(index), newVal)
	return r
}

func GetWindowLongPtr(hwnd uintptr, index int32) uintptr {
	r, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(index))
	return r
}

func TrackMouseLeave(hwnd uintptr) {
	tme := TRACKMOUSEEVENT{
		CbSize:    uint32(unsafe.Sizeof(TRACKMOUSEEVENT{})),
		DwFlags:   TME_LEAVE,
		HwndTrack: hwnd,
	}
	procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
}

func EnableWindow(hwnd uintptr, enable bool) {
	var v uintptr
	if enable {
		v = 1
	}
	procEnableWindow.Call(hwnd, v)
}

func SetCapture(hwnd uintptr) uintptr {
	r, _, _ := procSetCapture.Call(hwnd)
	return r
}

func ReleaseCapture() {
	procReleaseCapture.Call()
}

func ClientToScreen(hwnd uintptr, pt POINT) POINT {
	procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
	return pt
}

// GetWindowProcessAndTitle resolves the owning executable name and title for hwnd.
func GetWindowProcessAndTitle(hwnd uintptr) (procName, title string) {
	if hwnd == 0 {
		return "", ""
	}
	_, pid := GetWindowThreadProcessId(hwnd)
	procName = QueryProcessName(pid)
	title = GetWindowText(hwnd)
	return procName, title
}
