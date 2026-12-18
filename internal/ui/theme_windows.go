//go:build windows

package ui

import (
	"cp-self/internal/config"
	"cp-self/internal/win32"
)

// Theme holds colors and reusable GDI resources for Dark or Light mode at a given DPI.
type Theme struct {
	Mode config.ThemeMode
	DPI  uint32

	// Colors (COLORREF)
	BgMain      uint32
	BgSurface   uint32
	BgInput     uint32
	BgRowAlt    uint32
	BgRowHover  uint32
	BgRowSel    uint32
	BgBadge     uint32
	BgPinBadge  uint32
	BgTagBadge  uint32
	BgHighlight uint32
	Border      uint32
	Accent      uint32
	TextPrimary uint32
	TextMuted   uint32
	TextSel     uint32
	TextHi      uint32
	TextError   uint32
	TextAccent  uint32

	// RGB tuples for alpha-compositing transparent PNG thumbnails onto row backgrounds
	RowBgR, RowBgG, RowBgB       uint8
	RowSelR, RowSelG, RowSelB    uint8
	RowHovR, RowHovG, RowHovB    uint8

	// Reusable GDI objects
	BrBgMain      uintptr
	BrBgSurface   uintptr
	BrBgInput     uintptr
	BrRowHover    uintptr
	BrRowSel      uintptr
	BrBadge       uintptr
	BrPinBadge    uintptr
	BrTagBadge    uintptr
	BrHighlight   uintptr
	BrAccent      uintptr
	BrBorder      uintptr
	PenBorder     uintptr
	PenAccent     uintptr
	FontUI        uintptr
	FontUIBold    uintptr
	FontSmall     uintptr
	FontMono      uintptr
}

func NewTheme(mode config.ThemeMode, dpi uint32) *Theme {
	if dpi < 96 {
		dpi = 96
	}
	t := &Theme{Mode: mode, DPI: dpi}
	if mode == config.ThemeLight {
		t.BgMain = win32.RGB(248, 249, 251)
		t.BgSurface = win32.RGB(238, 241, 246)
		t.BgInput = win32.RGB(255, 255, 255)
		t.BgRowAlt = win32.RGB(252, 253, 255)
		t.BgRowHover = win32.RGB(232, 239, 249)
		t.BgRowSel = win32.RGB(212, 229, 252)
		t.BgBadge = win32.RGB(224, 230, 240)
		t.BgPinBadge = win32.RGB(255, 236, 179)
		t.BgTagBadge = win32.RGB(213, 240, 226)
		t.BgHighlight = win32.RGB(255, 235, 130)
		t.Border = win32.RGB(210, 216, 226)
		t.Accent = win32.RGB(26, 102, 229)
		t.TextPrimary = win32.RGB(26, 32, 44)
		t.TextMuted = win32.RGB(100, 116, 139)
		t.TextSel = win32.RGB(15, 23, 42)
		t.TextHi = win32.RGB(15, 23, 42)
		t.TextError = win32.RGB(198, 40, 40)
		t.TextAccent = win32.RGB(255, 255, 255)

		t.RowBgR, t.RowBgG, t.RowBgB = 248, 249, 251
		t.RowSelR, t.RowSelG, t.RowSelB = 212, 229, 252
		t.RowHovR, t.RowHovG, t.RowHovB = 232, 239, 249
	} else {
		t.Mode = config.ThemeDark
		t.BgMain = win32.RGB(30, 31, 34)
		t.BgSurface = win32.RGB(43, 45, 48)
		t.BgInput = win32.RGB(35, 37, 41)
		t.BgRowAlt = win32.RGB(34, 36, 40)
		t.BgRowHover = win32.RGB(48, 51, 58)
		t.BgRowSel = win32.RGB(46, 67, 110)
		t.BgBadge = win32.RGB(56, 60, 68)
		t.BgPinBadge = win32.RGB(102, 76, 22)
		t.BgTagBadge = win32.RGB(34, 82, 62)
		t.BgHighlight = win32.RGB(130, 96, 12)
		t.Border = win32.RGB(62, 66, 74)
		t.Accent = win32.RGB(76, 141, 255)
		t.TextPrimary = win32.RGB(232, 235, 240)
		t.TextMuted = win32.RGB(150, 158, 172)
		t.TextSel = win32.RGB(255, 255, 255)
		t.TextHi = win32.RGB(255, 244, 184)
		t.TextError = win32.RGB(255, 110, 110)
		t.TextAccent = win32.RGB(255, 255, 255)

		t.RowBgR, t.RowBgG, t.RowBgB = 30, 31, 34
		t.RowSelR, t.RowSelG, t.RowSelB = 46, 67, 110
		t.RowHovR, t.RowHovG, t.RowHovB = 48, 51, 58
	}

	t.BrBgMain = win32.CreateSolidBrush(t.BgMain)
	t.BrBgSurface = win32.CreateSolidBrush(t.BgSurface)
	t.BrBgInput = win32.CreateSolidBrush(t.BgInput)
	t.BrRowHover = win32.CreateSolidBrush(t.BgRowHover)
	t.BrRowSel = win32.CreateSolidBrush(t.BgRowSel)
	t.BrBadge = win32.CreateSolidBrush(t.BgBadge)
	t.BrPinBadge = win32.CreateSolidBrush(t.BgPinBadge)
	t.BrTagBadge = win32.CreateSolidBrush(t.BgTagBadge)
	t.BrHighlight = win32.CreateSolidBrush(t.BgHighlight)
	t.BrAccent = win32.CreateSolidBrush(t.Accent)
	t.BrBorder = win32.CreateSolidBrush(t.Border)
	t.PenBorder = win32.CreatePen(win32.PS_SOLID, 1, t.Border)
	t.PenAccent = win32.CreatePen(win32.PS_SOLID, 1, t.Accent)

	t.FontUI = win32.CreateFont("Microsoft YaHei UI", t.Scale(15), win32.FW_NORMAL)
	t.FontUIBold = win32.CreateFont("Microsoft YaHei UI", t.Scale(15), win32.FW_SEMIBOLD)
	t.FontSmall = win32.CreateFont("Microsoft YaHei UI", t.Scale(12), win32.FW_NORMAL)
	t.FontMono = win32.CreateFont("Consolas", t.Scale(14), win32.FW_NORMAL)
	return t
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
		t.BrBgMain, t.BrBgSurface, t.BrBgInput, t.BrRowHover, t.BrRowSel,
		t.BrBadge, t.BrPinBadge, t.BrTagBadge, t.BrHighlight, t.BrAccent,
		t.BrBorder, t.PenBorder, t.PenAccent,
		t.FontUI, t.FontUIBold, t.FontSmall, t.FontMono,
	}
	for _, o := range objs {
		win32.DeleteObject(o)
	}
}
