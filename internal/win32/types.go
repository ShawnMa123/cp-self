//go:build windows

package win32

import "unsafe"

// Standard Win32 constants.
const (
	// Window styles
	WS_OVERLAPPED       = 0x00000000
	WS_POPUP            = 0x80000000
	WS_CHILD            = 0x40000000
	WS_MINIMIZE         = 0x20000000
	WS_VISIBLE          = 0x10000000
	WS_DISABLED         = 0x08000000
	WS_CLIPSIBLINGS     = 0x04000000
	WS_CLIPCHILDREN     = 0x02000000
	WS_CAPTION          = 0x00C00000
	WS_BORDER           = 0x00800000
	WS_DLGFRAME         = 0x00400000
	WS_VSCROLL          = 0x00200000
	WS_HSCROLL          = 0x00100000
	WS_SYSMENU          = 0x00080000
	WS_THICKFRAME       = 0x00040000
	WS_TABSTOP          = 0x00010000
	WS_OVERLAPPEDWINDOW = WS_OVERLAPPED | WS_CAPTION | WS_SYSMENU | WS_THICKFRAME | 0x00020000 | 0x00010000

	// Extended window styles
	WS_EX_TOPMOST    = 0x00000008
	WS_EX_TOOLWINDOW = 0x00000080
	WS_EX_WINDOWEDGE = 0x00000100
	WS_EX_CLIENTEDGE = 0x00000200
	WS_EX_APPWINDOW  = 0x00040000
	WS_EX_NOACTIVATE = 0x08000000

	// Edit & Button styles
	ES_LEFT        = 0x0000
	ES_MULTILINE   = 0x0004
	ES_AUTOVSCROLL = 0x0040
	ES_AUTOHSCROLL = 0x0080
	ES_READONLY    = 0x0800
	ES_WANTRETURN  = 0x1000
	BS_PUSHBUTTON  = 0x00000000
	BS_DEFPUSHBTN  = 0x00000001
	BS_AUTOCHECK   = 0x00000003
	SS_LEFT        = 0x00000000
	CBS_DROPDOWNLIST = 0x0003

	// Class styles
	CS_VREDRAW = 0x0001
	CS_HREDRAW = 0x0002
	CS_DBLCLKS = 0x0008

	// Window messages
	WM_CREATE          = 0x0001
	WM_DESTROY         = 0x0002
	WM_MOVE            = 0x0003
	WM_SIZE            = 0x0005
	WM_ACTIVATE        = 0x0006
	WM_SETFOCUS        = 0x0007
	WM_KILLFOCUS       = 0x0008
	WM_SETREDRAW       = 0x000B
	WM_SETTEXT         = 0x000C
	WM_GETTEXT         = 0x000D
	WM_GETTEXTLENGTH   = 0x000E
	WM_PAINT           = 0x000F
	WM_CLOSE           = 0x0010
	WM_QUIT            = 0x0012
	WM_ERASEBKGND      = 0x0014
	WM_ENDSESSION      = 0x0016
	WM_SHOWWINDOW      = 0x0018
	WM_ACTIVATEAPP     = 0x001C
	WM_SETCURSOR       = 0x0020
	WM_MOUSEACTIVATE   = 0x0021
	WM_GETMINMAXINFO   = 0x0024
	WM_SETFONT         = 0x0030
	WM_NCCALCSIZE      = 0x0083
	WM_NCHITTEST       = 0x0084
	WM_KEYDOWN         = 0x0100
	WM_KEYUP           = 0x0101
	WM_CHAR            = 0x0102
	WM_SYSKEYDOWN      = 0x0104
	WM_SYSKEYUP        = 0x0105
	WM_COMMAND         = 0x0111
	WM_SYSCOMMAND      = 0x0112
	WM_TIMER           = 0x0113
	WM_VSCROLL         = 0x0115
	WM_CTLCOLOREDIT    = 0x0133
	WM_CTLCOLORSTATIC  = 0x0138
	WM_MOUSEMOVE       = 0x0200
	WM_LBUTTONDOWN     = 0x0201
	WM_LBUTTONUP       = 0x0202
	WM_LBUTTONDBLCLK   = 0x0203
	WM_RBUTTONDOWN     = 0x0204
	WM_RBUTTONUP       = 0x0205
	WM_MOUSEWHEEL      = 0x020A
	WM_CAPTURECHANGED  = 0x0215
	WM_MOUSELEAVE      = 0x02A3
	WM_DPICHANGED      = 0x02E0
	WM_HOTKEY          = 0x0312
	WM_CLIPBOARDUPDATE = 0x031D
	WM_USER            = 0x0400
	WM_APP             = 0x8000

	// Edit control notifications & messages
	EN_CHANGE      = 0x0300
	EM_GETSEL      = 0x00B0
	EM_SETSEL      = 0x00B1
	EM_CANUNDO     = 0x00C6
	EM_SETCUEBANNER = 0x1501

	// Button & ComboBox messages
	BM_GETCHECK  = 0x00F0
	BM_SETCHECK  = 0x00F1
	BST_UNCHECKED = 0
	BST_CHECKED   = 1
	CB_ADDSTRING = 0x0143
	CB_GETCURSEL = 0x0147
	CB_SETCURSEL = 0x014E

	// ShowWindow commands
	SW_HIDE           = 0
	SW_SHOWNORMAL     = 1
	SW_SHOWNOACTIVATE = 4
	SW_SHOW           = 5
	SW_RESTORE        = 9

	// WM_MOUSEACTIVATE
	MA_NOACTIVATE = 3

	// SetWindowPos flags & special HWND
	HWND_TOP       = uintptr(0)
	HWND_TOPMOST   = ^uintptr(0) // -1
	HWND_NOTOPMOST = ^uintptr(1) // -2
	HWND_MESSAGE   = ^uintptr(2) // -3
	HWND_BROADCAST = uintptr(0xFFFF)

	SWP_NOSIZE     = 0x0001
	SWP_NOMOVE     = 0x0002
	SWP_NOZORDER   = 0x0004
	SWP_NOACTIVATE = 0x0010
	SWP_SHOWWINDOW = 0x0040

	// Activate states
	WA_INACTIVE = 0

	// Clipboard standard formats
	CF_TEXT        = 1
	CF_DIB         = 8
	CF_UNICODETEXT = 13
	CF_HDROP       = 15
	CF_DIBV5       = 17

	// GlobalAlloc flags
	GMEM_MOVEABLE = 0x0002
	GMEM_ZEROINIT = 0x0040

	// SendInput constants
	INPUT_KEYBOARD  = 1
	KEYEVENTF_KEYUP = 0x0002
	KEYEVENTF_EXTENDEDKEY = 0x0001

	// DrawText flags
	DT_LEFT         = 0x00000000
	DT_CENTER       = 0x00000001
	DT_RIGHT        = 0x00000002
	DT_VCENTER      = 0x00000004
	DT_SINGLELINE   = 0x00000020
	DT_CALCRECT     = 0x00000400
	DT_NOPREFIX     = 0x00000800
	DT_WORDBREAK    = 0x00000010
	DT_END_ELLIPSIS = 0x00008000
	DT_EDITCONTROL  = 0x00002000

	// GDI constants
	TRANSPARENT     = 1
	OPAQUE          = 2
	SRCCOPY         = 0x00CC0020
	DIB_RGB_COLORS  = 0
	BI_RGB          = 0
	HALFTONE        = 4
	COLORONCOLOR    = 3
	PS_SOLID        = 0
	DEFAULT_CHARSET = 1
	CLEARTYPE_QUALITY = 5
	FW_NORMAL       = 400
	FW_SEMIBOLD     = 600
	FW_BOLD         = 700
	NULL_PEN        = 8

	// Scrollbar
	SB_VERT          = 1
	SB_LINEUP        = 0
	SB_LINEDOWN      = 1
	SB_PAGEUP        = 2
	SB_PAGEDOWN      = 3
	SB_THUMBTRACK    = 5
	SIF_RANGE        = 0x0001
	SIF_PAGE         = 0x0002
	SIF_POS          = 0x0004
	SIF_TRACKPOS     = 0x0010
	SIF_ALL          = SIF_RANGE | SIF_PAGE | SIF_POS | SIF_TRACKPOS

	// Cursors & Icons
	IDC_ARROW       = 32512
	IDC_HAND        = 32649
	IDI_APPLICATION = 32512

	// Menu flags
	MF_STRING    = 0x00000000
	MF_GRAYED    = 0x00000001
	MF_CHECKED   = 0x00000008
	MF_POPUP     = 0x00000010
	MF_SEPARATOR = 0x00000800
	TPM_LEFTALIGN   = 0x0000
	TPM_RIGHTBUTTON = 0x0002
	TPM_RETURNCMD   = 0x0100

	// Tray icon (Shell_NotifyIconW)
	NIM_ADD        = 0x00000000
	NIM_MODIFY     = 0x00000001
	NIM_DELETE     = 0x00000002
	NIF_MESSAGE    = 0x00000001
	NIF_ICON       = 0x00000002
	NIF_TIP        = 0x00000004
	NIF_INFO       = 0x00000010
	NIIF_INFO      = 0x00000001
	NIIF_WARNING   = 0x00000002

	// MonitorFromPoint / SystemParametersInfo / DWM
	MONITOR_DEFAULTTONEAREST    = 0x00000002
	SPI_SETFOREGROUNDLOCKTIMEOUT = 0x2001
	DWMWA_USE_IMMERSIVE_DARK_MODE = 20

	// MessageBox flags & return values
	MB_OK              = 0x00000000
	MB_YESNO           = 0x00000004
	MB_ICONERROR       = 0x00000010
	MB_ICONWARNING     = 0x00000030
	MB_ICONINFORMATION = 0x00000040
	IDYES              = 6

	// Process access
	PROCESS_QUERY_LIMITED_INFORMATION = 0x1000

	// Win32 error codes
	ERROR_ALREADY_EXISTS          = 183
	ERROR_HOTKEY_ALREADY_REGISTERED = 1409

	// GetWindowLongPtr / SetWindowLongPtr
	GWL_STYLE   = -16
	GWL_EXSTYLE = -20
	GWLP_WNDPROC = -4

	// TrackMouseEvent
	TME_LEAVE = 0x00000002

	// OpenFileName flags
	OFN_OVERWRITEPROMPT = 0x00000002
	OFN_PATHMUSTEXIST   = 0x00000800
	OFN_FILEMUSTEXIST   = 0x00001000
	OFN_NOCHANGEDIR     = 0x00000008

	// WM_NCHITTEST hit results
	HTCLIENT      = 1
	HTCAPTION     = 2
	HTLEFT        = 10
	HTRIGHT       = 11
	HTTOP         = 12
	HTTOPLEFT     = 13
	HTTOPRIGHT    = 14
	HTBOTTOM      = 15
	HTBOTTOMLEFT  = 16
	HTBOTTOMRIGHT = 17

	// SystemMetrics
	SM_CXSCREEN = 0
	SM_CYSCREEN = 1
	SM_CXICON   = 11
	SM_CXSMICON = 49

	// DPI awareness context (-4 = PER_MONITOR_AWARE_V2)
	DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = ^uintptr(3)
)

type RECT struct {
	Left, Top, Right, Bottom int32
}

type POINT struct {
	X, Y int32
}

type SIZE struct {
	CX, CY int32
}

type MSG struct {
	Hwnd     uintptr
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       POINT
	LPrivate uint32
}

type WNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type PAINTSTRUCT struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     RECT
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

type SCROLLINFO struct {
	CbSize    uint32
	FMask     uint32
	NMin      int32
	NMax      int32
	NPage     uint32
	NPos      int32
	NTrackPos int32
}

type MONITORINFO struct {
	CbSize    uint32
	RcMonitor RECT
	RcWork    RECT
	DwFlags   uint32
}

type BITMAPINFOHEADER struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type BITMAPINFO struct {
	BmiHeader BITMAPINFOHEADER
	BmiColors [1]uint32
}

type LOGFONTW struct {
	LfHeight         int32
	LfWidth          int32
	LfEscapement     int32
	LfOrientation    int32
	LfWeight         int32
	LfItalic         byte
	LfUnderline      byte
	LfStrikeOut      byte
	LfCharSet        byte
	LfOutPrecision   byte
	LfClipPrecision  byte
	LfQuality        byte
	LfPitchAndFamily byte
	LfFaceName       [32]uint16
}

// KeyInput matches the 64-bit Windows INPUT struct layout (40 bytes total) for INPUT_KEYBOARD.
type KeyInput struct {
	Type        uint32
	_           uint32
	WVk         uint16
	WScan       uint16
	DwFlags     uint32
	Time        uint32
	_           uint32
	DwExtraInfo uintptr
	_           [8]byte
}

type NOTIFYICONDATAW struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         [16]byte
	HBalloonIcon     uintptr
}

type OPENFILENAMEW struct {
	LStructSize       uint32
	HwndOwner         uintptr
	HInstance         uintptr
	LpstrFilter       *uint16
	LpstrCustomFilter *uint16
	NMaxCustFilter    uint32
	NFilterIndex      uint32
	LpstrFile         *uint16
	NMaxFile          uint32
	LpstrFileTitle    *uint16
	NMaxFileTitle     uint32
	LpstrInitialDir   *uint16
	LpstrTitle        *uint16
	Flags             uint32
	NFileOffset       uint16
	NFileExtension    uint16
	LpstrDefExt       *uint16
	LCustData         uintptr
	LpfnHook          uintptr
	LpTemplateName    *uint16
	PvReserved        uintptr
	DwReserved        uint32
	FlagsEx           uint32
}

type GUITHREADINFO struct {
	CbSize        uint32
	Flags         uint32
	HwndActive    uintptr
	HwndFocus     uintptr
	HwndCapture   uintptr
	HwndMenuOwner uintptr
	HwndMoveSize  uintptr
	HwndCaret     uintptr
	RcCaret       RECT
}

type TRACKMOUSEEVENT struct {
	CbSize      uint32
	DwFlags     uint32
	HwndTrack   uintptr
	DwHoverTime uint32
	_           uint32
}

type MINMAXINFO struct {
	PtReserved     POINT
	PtMaxSize      POINT
	PtMaxPosition  POINT
	PtMinTrackSize POINT
	PtMaxTrackSize POINT
}

type MARGINS struct {
	CxLeftWidth    int32
	CxRightWidth   int32
	CyTopHeight    int32
	CyBottomHeight int32
}

// Compile-time check for KeyInput ABI size on amd64.
var _ [40]byte = [unsafe.Sizeof(KeyInput{})]byte{}

func RGB(r, g, b uint8) uint32 {
	return uint32(r) | (uint32(g) << 8) | (uint32(b) << 16)
}

func LOWORD(v uintptr) uint16 {
	return uint16(v & 0xFFFF)
}

func HIWORD(v uintptr) uint16 {
	return uint16((v >> 16) & 0xFFFF)
}

func GET_X_LPARAM(lp uintptr) int32 {
	return int32(int16(lp & 0xFFFF))
}

func GET_Y_LPARAM(lp uintptr) int32 {
	return int32(int16((lp >> 16) & 0xFFFF))
}

func GET_WHEEL_DELTA_WPARAM(wp uintptr) int16 {
	return int16((wp >> 16) & 0xFFFF)
}
