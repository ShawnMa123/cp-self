//go:build windows

package ui

import (
	"cp-self/internal/config"
	"cp-self/internal/win32"
)

// Theme holds colors and reusable GDI resources for Light or Dark mode at a given DPI.
type Theme struct {
	Mode config.ThemeMode
	DPI  uint32

	// Colors (COLORREF)
	BgMain        uint32
	BgSurface     uint32
	BgSidebar     uint32
	BgInput       uint32
	BgRowAlt      uint32
	BgRowHover    uint32
	BgRowSel      uint32
	BgCloseHover  uint32
	BgBadge       uint32
	BgPinBadge    uint32
	BgTagBadge    uint32
	BgHighlight   uint32
	BgScrollThumb uint32
	Border        uint32
	BorderSubtle  uint32
	Accent        uint32
	TextPrimary   uint32
	TextMuted     uint32
	TextIndex     uint32
	TextSel       uint32
	TextHi        uint32
	TextError     uint32
	TextAccent    uint32

	// RGB tuples for alpha-compositing transparent PNG thumbnails onto row backgrounds
	RowBgR, RowBgG, RowBgB    uint8
	RowAltR, RowAltG, RowAltB uint8
	RowSelR, RowSelG, RowSelB uint8
	RowHovR, RowHovG, RowHovB uint8

	// Reusable GDI objects
	BrBgMain      uintptr
	BrBgSurface   uintptr
	BrBgSidebar   uintptr
	BrBgInput     uintptr
	BrRowAlt      uintptr
	BrRowHover    uintptr
	BrRowSel      uintptr
	BrCloseHover  uintptr
	BrBadge       uintptr
	BrPinBadge    uintptr
	BrTagBadge    uintptr
	BrHighlight   uintptr
	BrScrollThumb uintptr
	BrAccent      uintptr
	BrBorder      uintptr
	PenBorder     uintptr
	PenSubtle     uintptr
	PenAccent     uintptr
	FontUI        uintptr
	FontUIBold    uintptr
	FontSmall     uintptr
	FontTiny      uintptr
	FontVert      uintptr
	FontMono      uintptr

	// Measured GDI cell heights for current DPI to prevent descender clipping (g/p/q/y).
	LineHeightUI    int32
	LineHeightSmall int32
}

func NewTheme(mode config.ThemeMode, dpi uint32) *Theme {
	if dpi < 96 {
		dpi = 96
	}
	t := &Theme{Mode: mode, DPI: dpi}
	if mode == config.ThemeDark {
		t.BgMain = win32.RGB(30, 31, 34)
		t.BgRowAlt = win32.RGB(37, 38, 43)
		t.BgSurface = win32.RGB(35, 37, 42)
		t.BgSidebar = win32.RGB(40, 42, 48)
		t.BgInput = win32.RGB(35, 37, 42)
		t.BgRowHover = win32.RGB(46, 49, 56)
		t.BgRowSel = win32.RGB(45, 66, 99)
		t.BgCloseHover = win32.RGB(196, 62, 62)
		t.BgBadge = win32.RGB(56, 60, 68)
		t.BgPinBadge = win32.RGB(102, 76, 22)
		t.BgTagBadge = win32.RGB(34, 82, 62)
		t.BgHighlight = win32.RGB(122, 91, 10)
		t.BgScrollThumb = win32.RGB(82, 87, 99)
		t.Border = win32.RGB(62, 66, 75)
		t.BorderSubtle = win32.RGB(49, 52, 60)
		t.Accent = win32.RGB(76, 141, 255)
		t.TextPrimary = win32.RGB(228, 230, 235)
		t.TextMuted = win32.RGB(142, 149, 162)
		t.TextIndex = win32.RGB(108, 114, 128)
		t.TextSel = win32.RGB(255, 255, 255)
		t.TextHi = win32.RGB(255, 245, 192)
		t.TextError = win32.RGB(255, 110, 110)
		t.TextAccent = win32.RGB(255, 255, 255)

		t.RowBgR, t.RowBgG, t.RowBgB = 30, 31, 34
		t.RowAltR, t.RowAltG, t.RowAltB = 37, 38, 43
		t.RowSelR, t.RowSelG, t.RowSelB = 45, 66, 99
		t.RowHovR, t.RowHovG, t.RowHovB = 46, 49, 56
	} else {
		t.Mode = config.ThemeLight
		t.BgMain = win32.RGB(255, 255, 255)
		t.BgRowAlt = win32.RGB(243, 243, 243)
		t.BgSurface = win32.RGB(240, 240, 240)
		t.BgSidebar = win32.RGB(238, 238, 238)
		t.BgInput = win32.RGB(240, 240, 240)
		t.BgRowHover = win32.RGB(232, 232, 232)
		t.BgRowSel = win32.RGB(204, 204, 204)
		t.BgCloseHover = win32.RGB(216, 72, 72)
		t.BgBadge = win32.RGB(224, 224, 224)
		t.BgPinBadge = win32.RGB(254, 240, 199)
		t.BgTagBadge = win32.RGB(214, 240, 224)
		t.BgHighlight = win32.RGB(255, 238, 150)
		t.BgScrollThumb = win32.RGB(180, 180, 180)
		t.Border = win32.RGB(204, 204, 204)
		t.BorderSubtle = win32.RGB(224, 224, 224)
		t.Accent = win32.RGB(0, 120, 215)
		t.TextPrimary = win32.RGB(0, 0, 0)
		t.TextMuted = win32.RGB(127, 127, 127)
		t.TextIndex = win32.RGB(180, 180, 180)
		t.TextSel = win32.RGB(0, 0, 0)
		t.TextHi = win32.RGB(0, 0, 0)
		t.TextError = win32.RGB(198, 40, 40)
		t.TextAccent = win32.RGB(255, 255, 255)

		t.RowBgR, t.RowBgG, t.RowBgB = 255, 255, 255
		t.RowAltR, t.RowAltG, t.RowAltB = 243, 243, 243
		t.RowSelR, t.RowSelG, t.RowSelB = 204, 204, 204
		t.RowHovR, t.RowHovG, t.RowHovB = 232, 232, 232
	}

	t.BrBgMain = win32.CreateSolidBrush(t.BgMain)
	t.BrBgSurface = win32.CreateSolidBrush(t.BgSurface)
	t.BrBgSidebar = win32.CreateSolidBrush(t.BgSidebar)
	t.BrBgInput = win32.CreateSolidBrush(t.BgInput)
	t.BrRowAlt = win32.CreateSolidBrush(t.BgRowAlt)
	t.BrRowHover = win32.CreateSolidBrush(t.BgRowHover)
	t.BrRowSel = win32.CreateSolidBrush(t.BgRowSel)
	t.BrCloseHover = win32.CreateSolidBrush(t.BgCloseHover)
	t.BrBadge = win32.CreateSolidBrush(t.BgBadge)
	t.BrPinBadge = win32.CreateSolidBrush(t.BgPinBadge)
	t.BrTagBadge = win32.CreateSolidBrush(t.BgTagBadge)
	t.BrHighlight = win32.CreateSolidBrush(t.BgHighlight)
	t.BrScrollThumb = win32.CreateSolidBrush(t.BgScrollThumb)
	t.BrAccent = win32.CreateSolidBrush(t.Accent)
	t.BrBorder = win32.CreateSolidBrush(t.Border)
	t.PenBorder = win32.CreatePen(win32.PS_SOLID, 1, t.Border)
	t.PenSubtle = win32.CreatePen(win32.PS_SOLID, 1, t.BorderSubtle)
	t.PenAccent = win32.CreatePen(win32.PS_SOLID, 1, t.Accent)

	t.FontUI = win32.CreateFont("Microsoft YaHei UI", t.Scale(13), win32.FW_NORMAL)
	t.FontUIBold = win32.CreateFont("Microsoft YaHei UI", t.Scale(13), win32.FW_SEMIBOLD)
	t.FontSmall = win32.CreateFont("Microsoft YaHei UI", t.Scale(11), win32.FW_NORMAL)
	t.FontTiny = win32.CreateFont("Segoe UI", t.Scale(10), win32.FW_NORMAL)
	t.FontVert = win32.CreateFontRotated("Segoe UI", t.Scale(12), win32.FW_SEMIBOLD, 2700)
	t.FontMono = win32.CreateFont("Consolas", t.Scale(13), win32.FW_NORMAL)

	t.LineHeightUI = measureFontLineHeight(t.FontUI, t.Scale(19))
	t.LineHeightSmall = measureFontLineHeight(t.FontSmall, t.Scale(16))
	return t
}

func measureFontLineHeight(hFont uintptr, fallback int32) int32 {
	hdc := win32.GetDC(0)
	if hdc == 0 {
		return fallback
	}
	defer win32.ReleaseDC(0, hdc)
	old := win32.SelectObject(hdc, hFont)
	sz := win32.GetTextExtent(hdc, "Agpqy国中")
	win32.SelectObject(hdc, old)
	if sz.CY <= 0 {
		return fallback
	}
	return sz.CY
}

func (t *Theme) Scale(px int32) int32 {
	if t == nil || t.DPI <= 96 {
		return px
	}
	return int32(int64(px) * int64(t.DPI) / 96)
}

func (t *Theme) Destroy() {
	if t == nil {
		return
	}
	objs := []uintptr{
		t.BrBgMain, t.BrBgSurface, t.BrBgSidebar, t.BrBgInput, t.BrRowAlt,
		t.BrRowHover, t.BrRowSel, t.BrCloseHover, t.BrBadge, t.BrPinBadge,
		t.BrTagBadge, t.BrHighlight, t.BrScrollThumb, t.BrAccent, t.BrBorder,
		t.PenBorder, t.PenSubtle, t.PenAccent,
		t.FontUI, t.FontUIBold, t.FontSmall, t.FontTiny, t.FontVert, t.FontMono,
	}
	for _, o := range objs {
		win32.DeleteObject(o)
	}
}
