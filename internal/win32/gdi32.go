//go:build windows

package win32

import (
	"runtime"
	"syscall"
	"unsafe"
)

var (
	gdi32                     = syscall.NewLazyDLL("gdi32.dll")
	procCreateCompatibleDC    = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC              = gdi32.NewProc("DeleteDC")
	procCreateCompatibleBmp   = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject          = gdi32.NewProc("SelectObject")
	procDeleteObject          = gdi32.NewProc("DeleteObject")
	procBitBlt                = gdi32.NewProc("BitBlt")
	procStretchBlt            = gdi32.NewProc("StretchBlt")
	procCreateDIBSection      = gdi32.NewProc("CreateDIBSection")
	procCreateSolidBrush      = gdi32.NewProc("CreateSolidBrush")
	procCreatePen             = gdi32.NewProc("CreatePen")
	procCreateFontIndirectW   = gdi32.NewProc("CreateFontIndirectW")
	procSetBkMode             = gdi32.NewProc("SetBkMode")
	procSetBkColor            = gdi32.NewProc("SetBkColor")
	procSetTextColor          = gdi32.NewProc("SetTextColor")
	procGetTextExtentPoint32W = gdi32.NewProc("GetTextExtentPoint32W")
	procTextOutW              = gdi32.NewProc("TextOutW")
	procRoundRect             = gdi32.NewProc("RoundRect")
	procMoveToEx              = gdi32.NewProc("MoveToEx")
	procLineTo                = gdi32.NewProc("LineTo")
	procSetStretchBltMode     = gdi32.NewProc("SetStretchBltMode")
	procSetBrushOrgEx         = gdi32.NewProc("SetBrushOrgEx")
	procStretchDIBits         = gdi32.NewProc("StretchDIBits")
	procGetStockObject        = gdi32.NewProc("GetStockObject")
)

func CreateCompatibleDC(hdc uintptr) uintptr {
	r, _, _ := procCreateCompatibleDC.Call(hdc)
	return r
}

func DeleteDC(hdc uintptr) {
	if hdc != 0 {
		procDeleteDC.Call(hdc)
	}
}

func CreateCompatibleBitmap(hdc uintptr, w, h int32) uintptr {
	r, _, _ := procCreateCompatibleBmp.Call(hdc, uintptr(w), uintptr(h))
	return r
}

func SelectObject(hdc, obj uintptr) uintptr {
	r, _, _ := procSelectObject.Call(hdc, obj)
	return r
}

func DeleteObject(obj uintptr) {
	if obj != 0 {
		procDeleteObject.Call(obj)
	}
}

func BitBlt(dstDC uintptr, x, y, w, h int32, srcDC uintptr, sx, sy int32, rop uint32) {
	procBitBlt.Call(dstDC, uintptr(x), uintptr(y), uintptr(w), uintptr(h), srcDC, uintptr(sx), uintptr(sy), uintptr(rop))
}

func CreateSolidBrush(colorRef uint32) uintptr {
	r, _, _ := procCreateSolidBrush.Call(uintptr(colorRef))
	return r
}

func CreatePen(style, width int32, colorRef uint32) uintptr {
	r, _, _ := procCreatePen.Call(uintptr(style), uintptr(width), uintptr(colorRef))
	return r
}

func GetStockObject(obj int32) uintptr {
	r, _, _ := procGetStockObject.Call(uintptr(obj))
	return r
}

func CreateFont(faceName string, heightPx, weight int32) uintptr {
	return CreateFontRotated(faceName, heightPx, weight, 0)
}

func CreateFontRotated(faceName string, heightPx, weight, escapementTenthsDeg int32) uintptr {
	var lf LOGFONTW
	lf.LfHeight = -heightPx
	lf.LfWeight = weight
	lf.LfEscapement = escapementTenthsDeg
	lf.LfOrientation = escapementTenthsDeg
	lf.LfCharSet = DEFAULT_CHARSET
	lf.LfQuality = CLEARTYPE_QUALITY
	u16, _ := syscall.UTF16FromString(faceName)
	copy(lf.LfFaceName[:], u16)
	r, _, _ := procCreateFontIndirectW.Call(uintptr(unsafe.Pointer(&lf)))
	return r
}

func SetBkMode(hdc uintptr, mode int32) {
	procSetBkMode.Call(hdc, uintptr(mode))
}

func SetBkColor(hdc uintptr, colorRef uint32) {
	procSetBkColor.Call(hdc, uintptr(colorRef))
}

func SetTextColor(hdc uintptr, colorRef uint32) {
	procSetTextColor.Call(hdc, uintptr(colorRef))
}

func GetTextExtent(hdc uintptr, text string) SIZE {
	if text == "" {
		return SIZE{}
	}
	u16, err := syscall.UTF16FromString(text)
	if err != nil || len(u16) <= 1 {
		return SIZE{}
	}
	var sz SIZE
	procGetTextExtentPoint32W.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(&sz)))
	return sz
}

func TextOut(hdc uintptr, x, y int32, text string) {
	if text == "" {
		return
	}
	u16, err := syscall.UTF16FromString(text)
	if err != nil || len(u16) <= 1 {
		return
	}
	procTextOutW.Call(hdc, uintptr(x), uintptr(y), uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1))
}

func RoundRect(hdc uintptr, left, top, right, bottom, rw, rh int32) {
	procRoundRect.Call(hdc, uintptr(left), uintptr(top), uintptr(right), uintptr(bottom), uintptr(rw), uintptr(rh))
}

func DrawLine(hdc uintptr, x1, y1, x2, y2 int32) {
	procMoveToEx.Call(hdc, uintptr(x1), uintptr(y1), 0)
	procLineTo.Call(hdc, uintptr(x2), uintptr(y2))
}

// StretchBGRA32BottomUp blits a 32-bit bottom-up BGRA buffer into (dx,dy,dw,dh).
// Uses a temporary GDI DIB section + BitBlt (for 1:1) or StretchBlt (for scaled)
// to avoid Windows StretchDIBits/HALFTONE failures on large 32bpp buffers.
func StretchBGRA32BottomUp(hdc uintptr, dx, dy, dw, dh, srcW, srcH int32, bgra []byte) {
	if len(bgra) == 0 || srcW <= 0 || srcH <= 0 || dw <= 0 || dh <= 0 {
		return
	}
	need := int(srcW) * int(srcH) * 4
	if len(bgra) < need {
		return
	}

	var bi BITMAPINFO
	bi.BmiHeader = BITMAPINFOHEADER{
		BiSize:        uint32(unsafe.Sizeof(BITMAPINFOHEADER{})),
		BiWidth:       srcW,
		BiHeight:      srcH, // positive = bottom-up
		BiPlanes:      1,
		BiBitCount:    32,
		BiCompression: BI_RGB,
		BiSizeImage:   uint32(need),
	}

	var bitsPtr uintptr
	hDib, _, _ := procCreateDIBSection.Call(
		hdc,
		uintptr(unsafe.Pointer(&bi)),
		DIB_RGB_COLORS,
		uintptr(unsafe.Pointer(&bitsPtr)),
		0,
		0,
	)
	if hDib != 0 && bitsPtr != 0 {
		CopyMemory(bitsPtr, bgra[:need])
		dibDC := CreateCompatibleDC(hdc)
		if dibDC != 0 {
			old := SelectObject(dibDC, hDib)
			if dw == srcW && dh == srcH {
				BitBlt(hdc, dx, dy, dw, dh, dibDC, 0, 0, SRCCOPY)
			} else {
				procSetStretchBltMode.Call(hdc, HALFTONE)
				procSetBrushOrgEx.Call(hdc, 0, 0, 0)
				r, _, _ := procStretchBlt.Call(
					hdc,
					uintptr(dx), uintptr(dy), uintptr(dw), uintptr(dh),
					dibDC,
					0, 0, uintptr(srcW), uintptr(srcH),
					SRCCOPY,
				)
				if r == 0 {
					procSetStretchBltMode.Call(hdc, COLORONCOLOR)
					procStretchBlt.Call(
						hdc,
						uintptr(dx), uintptr(dy), uintptr(dw), uintptr(dh),
						dibDC,
						0, 0, uintptr(srcW), uintptr(srcH),
						SRCCOPY,
					)
				}
			}
			SelectObject(dibDC, old)
			DeleteDC(dibDC)
		}
		DeleteObject(hDib)
		runtime.KeepAlive(bgra)
		runtime.KeepAlive(&bi)
		return
	}

	// Fallback to StretchDIBits if CreateDIBSection is unavailable.
	procSetStretchBltMode.Call(hdc, COLORONCOLOR)
	procStretchDIBits.Call(
		hdc,
		uintptr(dx), uintptr(dy), uintptr(dw), uintptr(dh),
		0, 0, uintptr(srcW), uintptr(srcH),
		uintptr(unsafe.Pointer(&bgra[0])),
		uintptr(unsafe.Pointer(&bi)),
		DIB_RGB_COLORS,
		SRCCOPY,
	)
	runtime.KeepAlive(bgra)
	runtime.KeepAlive(&bi)
}
