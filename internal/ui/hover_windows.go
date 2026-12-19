//go:build windows

package ui

import (
	"fmt"
	"image"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"cp-self/internal/imgcodec"
	"cp-self/internal/model"
	"cp-self/internal/win32"
)

const hoverClassName = "CpSelfHoverTipWnd"

type hoverTipState struct {
	hwnd   uintptr
	clip   model.Clip
	text   string
	meta   string
	img    *image.NRGBA
}

var (
	hoverClassOnce sync.Once
	curHoverTip    *hoverTipState
)

func (a *App) openHoverTooltip(rowIdx int) {
	if rowIdx < 0 || rowIdx >= len(a.results) || a.theme == nil {
		return
	}
	clip := a.results[rowIdx].Clip

	// Skip trivial short single-line text clips that already display completely in the row
	// unless they have extra metadata worth showing.
	var bodyText string
	var img *image.NRGBA
	if clip.Kind == model.KindImage {
		if rawPNG, err := a.store.ReadFormatBlob(&clip, model.FormatPNG); err == nil && len(rawPNG) > 0 && len(rawPNG) <= 4*1024*1024 {
			img, _ = imgcodec.DecodePNG(rawPNG)
		}
		if img == nil {
			img = a.thumbs.getOrLoad(a.store, &clip)
		}
	} else {
		full, _ := a.store.ReadFullText(&clip)
		if full == "" {
			full = clip.Description
		}
		bodyText = trimHoverText(full, 1200, 14)
		if len([]rune(full)) <= 50 && !strings.ContainsAny(full, "\r\n") && clip.QuickPasteTag == "" && clip.SourceApp == "" {
			return
		}
	}

	var metaParts []string
	if clip.Kind == model.KindImage {
		metaParts = append(metaParts, fmt.Sprintf("%dx%d", clip.ImageWidth, clip.ImageHeight))
	}
	metaParts = append(metaParts, model.FormatByteSize(clip.PrimarySize()))
	if clip.SourceApp != "" {
		metaParts = append(metaParts, clip.SourceApp)
	}
	if clip.QuickPasteTag != "" {
		metaParts = append(metaParts, "#"+clip.QuickPasteTag)
	}
	metaParts = append(metaParts, time.UnixMilli(clip.CreatedAt).Format("01-02 15:04"))
	metaParts = append(metaParts, "F3 预览")

	st := &hoverTipState{
		clip: clip,
		text: bodyText,
		meta: strings.Join(metaParts, " · "),
		img:  img,
	}

	hoverClassOnce.Do(func() {
		clsPtr, _ := syscall.UTF16PtrFromString(hoverClassName)
		wc := win32.WNDCLASSEXW{
			CbSize:        uint32(unsafe.Sizeof(win32.WNDCLASSEXW{})),
			Style:         win32.CS_HREDRAW | win32.CS_VREDRAW,
			LpfnWndProc:   syscall.NewCallback(hoverTipWndProc),
			HInstance:     a.hInst,
			HCursor:       win32.LoadCursor(win32.IDC_ARROW),
			LpszClassName: clsPtr,
		}
		_, _ = win32.RegisterClassEx(&wc)
	})

	a.closeHoverTooltip()

	t := a.theme
	pad := t.Scale(10)
	footerH := t.Scale(22)
	var tipW, tipH int32

	if clip.Kind == model.KindImage && img != nil {
		b := img.Bounds()
		fw, fh := imgcodec.FitDimensions(b.Dx(), b.Dy(), int(t.Scale(340)), int(t.Scale(220)))
		if fw < int(t.Scale(160)) {
			fw = int(t.Scale(160))
		}
		if fh < int(t.Scale(90)) {
			fh = int(t.Scale(90))
		}
		tipW = int32(fw) + pad*2
		tipH = int32(fh) + pad*2 + footerH
	} else {
		tipW = t.Scale(380)
		lines := countWrappedLines(bodyText, 48)
		if lines < 2 {
			lines = 2
		}
		if lines > 14 {
			lines = 14
		}
		lineStep := t.LineHeightUI
		if lineStep <= 0 {
			lineStep = t.Scale(19)
		}
		tipH = int32(lines)*lineStep + pad*2 + footerH
		if tipH > t.Scale(280) {
			tipH = t.Scale(280)
		}
	}

	mainRc := win32.GetWindowRect(a.hwnd)
	rowYClient := a.listRect.Top + int32(rowIdx-a.scrollTop)*a.rowHeight()
	rowScreen := win32.ClientToScreen(a.hwnd, win32.POINT{X: 0, Y: rowYClient})
	work := win32.GetMonitorWorkArea(win32.POINT{X: mainRc.Left + 10, Y: rowScreen.Y})

	gap := t.Scale(6)
	x := mainRc.Right + gap
	if x+tipW > work.Right {
		x = mainRc.Left - tipW - gap
	}
	if x < work.Left {
		x = work.Left
	}
	y := rowScreen.Y
	if y+tipH > work.Bottom {
		y = work.Bottom - tipH
	}
	if y < work.Top {
		y = work.Top
	}

	curHoverTip = st
	hwnd, err := win32.CreateWindowEx(
		win32.WS_EX_TOPMOST|win32.WS_EX_TOOLWINDOW|win32.WS_EX_NOACTIVATE,
		hoverClassName,
		"",
		win32.WS_POPUP,
		x, y, tipW, tipH,
		a.hwnd, 0, a.hInst, 0,
	)
	if err != nil {
		curHoverTip = nil
		return
	}
	st.hwnd = hwnd
	a.hoverTooltipHwnd = hwnd
	win32.ShowWindow(hwnd, win32.SW_SHOWNOACTIVATE)
	win32.InvalidateRect(hwnd, nil, true)
}

func (a *App) closeHoverTooltip() {
	if curHoverTip != nil && curHoverTip.hwnd != 0 {
		hwnd := curHoverTip.hwnd
		curHoverTip = nil
		a.hoverTooltipHwnd = 0
		win32.DestroyWindow(hwnd)
	}
}

func hoverTipWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	a := activeApp
	st := curHoverTip
	if a == nil || st == nil {
		return win32.DefWindowProc(hwnd, msg, wp, lp)
	}
	switch msg {
	case win32.WM_MOUSEACTIVATE:
		return win32.MA_NOACTIVATE
	case win32.WM_ERASEBKGND:
		return 1
	case win32.WM_PAINT:
		paintHoverTip(hwnd, a, st)
		return 0
	case win32.WM_DESTROY:
		if curHoverTip != nil && curHoverTip.hwnd == hwnd {
			curHoverTip = nil
			a.hoverTooltipHwnd = 0
		}
		return 0
	}
	return win32.DefWindowProc(hwnd, msg, wp, lp)
}

func paintHoverTip(hwnd uintptr, a *App, st *hoverTipState) {
	var ps win32.PAINTSTRUCT
	hdc := win32.BeginPaint(hwnd, &ps)
	defer win32.EndPaint(hwnd, &ps)

	cr := win32.GetClientRect(hwnd)
	w := cr.Right - cr.Left
	h := cr.Bottom - cr.Top
	if w <= 0 || h <= 0 {
		return
	}

	memDC := win32.CreateCompatibleDC(hdc)
	bmp := win32.CreateCompatibleBitmap(hdc, w, h)
	oldBmp := win32.SelectObject(memDC, bmp)
	defer func() {
		win32.SelectObject(memDC, oldBmp)
		win32.DeleteObject(bmp)
		win32.DeleteDC(memDC)
	}()

	t := a.theme
	win32.FillRect(memDC, &cr, t.BrBgMain)

	pad := t.Scale(10)
	footerH := t.Scale(22)
	bodyBot := h - footerH

	if st.img != nil {
		b := st.img.Bounds()
		availW := int(w - pad*2)
		availH := int(bodyBot - pad*2)
		if availW > 10 && availH > 10 {
			dw, dh := imgcodec.FitDimensions(b.Dx(), b.Dy(), availW, availH)
			dx := pad + int32(availW-dw)/2
			dy := pad + int32(availH-dh)/2
			bgra := imgcodec.CompositeBGRA32BottomUp(st.img, t.RowBgR, t.RowBgG, t.RowBgB)
			win32.StretchBGRA32BottomUp(memDC, dx, dy, int32(dw), int32(dh), int32(b.Dx()), int32(b.Dy()), bgra)
		}
	} else {
		win32.SetBkMode(memDC, win32.TRANSPARENT)
		win32.SelectObject(memDC, t.FontUI)
		win32.SetTextColor(memDC, t.TextPrimary)
		textRc := win32.RECT{Left: pad, Top: pad, Right: w - pad, Bottom: bodyBot - t.Scale(4)}
		win32.DrawText(memDC, st.text, &textRc, win32.DT_LEFT|win32.DT_WORDBREAK|win32.DT_EDITCONTROL|win32.DT_END_ELLIPSIS|win32.DT_NOPREFIX)
	}

	// Footer metadata strip
	footerRc := win32.RECT{Left: 1, Top: bodyBot, Right: w - 1, Bottom: h - 1}
	win32.FillRect(memDC, &footerRc, t.BrBgSurface)
	oldPen := win32.SelectObject(memDC, t.PenSubtle)
	win32.DrawLine(memDC, 1, bodyBot, w-1, bodyBot)
	win32.SelectObject(memDC, oldPen)

	win32.SetBkMode(memDC, win32.TRANSPARENT)
	win32.SelectObject(memDC, t.FontSmall)
	win32.SetTextColor(memDC, t.TextMuted)
	metaRc := win32.RECT{Left: t.Scale(8), Top: bodyBot, Right: w - t.Scale(8), Bottom: h - 1}
	win32.DrawText(memDC, st.meta, &metaRc, win32.DT_LEFT|win32.DT_VCENTER|win32.DT_SINGLELINE|win32.DT_END_ELLIPSIS|win32.DT_NOPREFIX)

	win32.FrameRect(memDC, &cr, t.BrBorder)
	win32.BitBlt(hdc, 0, 0, w, h, memDC, 0, 0, win32.SRCCOPY)
}

func trimHoverText(s string, maxRunes, maxLines int) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	truncated := false
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		truncated = true
	}
	joined := strings.Join(lines, "\n")
	runes := []rune(joined)
	if len(runes) > maxRunes {
		joined = string(runes[:maxRunes])
		truncated = true
	}
	if truncated {
		joined += " …"
	}
	return joined
}

func countWrappedLines(s string, charsPerLine int) int {
	if charsPerLine <= 0 {
		charsPerLine = 48
	}
	total := 0
	for _, line := range strings.Split(s, "\n") {
		n := len([]rune(line))
		if n == 0 {
			total++
		} else {
			total += (n + charsPerLine - 1) / charsPerLine
		}
	}
	return total
}
