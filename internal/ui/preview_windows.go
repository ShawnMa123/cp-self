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

	"cp-self/internal/clipboard"
	"cp-self/internal/config"
	"cp-self/internal/hotkey"
	"cp-self/internal/imgcodec"
	"cp-self/internal/model"
	"cp-self/internal/win32"
)

const (
	previewClassName = "CpSelfPreviewWnd"
	ctrlIDPreviewTxt = 5001
)

type previewState struct {
	hwnd       uintptr
	clip       model.Clip
	img        *image.NRGBA
	cachedW    int
	cachedH    int
	cachedBGRA []byte
	textEdit   uintptr
	origEditWP uintptr
}

var (
	previewClassOnce sync.Once
	previewEditCB    uintptr
	curPreview       *previewState
)

func (a *App) openPreview(clip *model.Clip) {
	if clip == nil {
		return
	}
	a.closeHoverTooltip()
	// Toggle closed if already previewing this exact clip.
	if curPreview != nil && curPreview.hwnd != 0 && curPreview.clip.ID == clip.ID {
		a.closePreview()
		return
	}
	a.closePreview()

	previewClassOnce.Do(func() {
		clsPtr, _ := syscall.UTF16PtrFromString(previewClassName)
		bigIcon, smIcon := getAppIcons()
		wc := win32.WNDCLASSEXW{
			CbSize:        uint32(unsafe.Sizeof(win32.WNDCLASSEXW{})),
			Style:         win32.CS_HREDRAW | win32.CS_VREDRAW,
			LpfnWndProc:   syscall.NewCallback(previewWndProc),
			HInstance:     a.hInst,
			HIcon:         bigIcon,
			HIconSm:       smIcon,
			HCursor:       win32.LoadCursor(win32.IDC_ARROW),
			LpszClassName: clsPtr,
		}
		_, _ = win32.RegisterClassEx(&wc)
		previewEditCB = syscall.NewCallback(previewEditWndProc)
	})

	st := &previewState{clip: clip.Clone()}
	pt := win32.GetCursorPos()
	work := win32.GetMonitorWorkArea(pt)
	maxW := int((work.Right - work.Left) * 80 / 100)
	maxH := int((work.Bottom - work.Top) * 80 / 100)
	headerH := int(a.theme.Scale(32))

	var winW, winH int32
	var title string
	if clip.Kind == model.KindImage {
		rawPNG, err := a.store.ReadFormatBlob(clip, model.FormatPNG)
		if err != nil {
			win32.MessageBox(a.hwnd, "无法加载原图: "+err.Error(), "cp-self", win32.MB_OK|win32.MB_ICONERROR)
			return
		}
		img, err := imgcodec.DecodePNG(rawPNG)
		if err != nil {
			win32.MessageBox(a.hwnd, "图片解码失败: "+err.Error(), "cp-self", win32.MB_OK|win32.MB_ICONERROR)
			return
		}
		st.img = img
		b := img.Bounds()
		fw, fh := imgcodec.FitDimensions(b.Dx(), b.Dy(), maxW-24, maxH-headerH-48)
		if fw < 360 {
			fw = 360
		}
		if fh < 220 {
			fh = 220
		}
		winW = int32(fw + 24)
		winH = int32(fh + headerH + 48)
		title = fmt.Sprintf("图片预览 (%dx%d) - cp-self", b.Dx(), b.Dy())
	} else {
		winW = int32(min(maxW, int(a.theme.Scale(680))))
		winH = int32(min(maxH, int(a.theme.Scale(520))))
		title = "全文预览 - cp-self"
	}

	x := work.Left + (work.Right-work.Left-winW)/2
	y := work.Top + (work.Bottom-work.Top-winH)/2

	curPreview = st
	hwnd, err := win32.CreateWindowEx(
		win32.WS_EX_TOPMOST|win32.WS_EX_TOOLWINDOW,
		previewClassName,
		title,
		win32.WS_OVERLAPPED|win32.WS_CAPTION|win32.WS_SYSMENU|win32.WS_THICKFRAME|win32.WS_CLIPCHILDREN,
		x, y, winW, winH,
		a.hwnd, 0, a.hInst, 0,
	)
	if err != nil {
		curPreview = nil
		return
	}

	st.hwnd = hwnd
	a.previewHwnd = hwnd
	win32.SetWindowDarkTitleBar(hwnd, a.theme.Mode == config.ThemeDark)

	if clip.Kind != model.KindImage {
		fullText, _ := a.store.ReadFullText(clip)
		// Normalize newlines for Windows Edit control (\r\n).
		normalized := strings.ReplaceAll(strings.ReplaceAll(fullText, "\r\n", "\n"), "\n", "\r\n")
		cr := win32.GetClientRect(hwnd)
		edit, err := win32.CreateWindowEx(
			0,
			"EDIT",
			normalized,
			win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_VSCROLL|win32.WS_HSCROLL|
				win32.ES_MULTILINE|win32.ES_READONLY|win32.ES_AUTOVSCROLL|win32.ES_AUTOHSCROLL,
			0, int32(headerH), cr.Right-cr.Left, (cr.Bottom-cr.Top)-int32(headerH),
			hwnd, ctrlIDPreviewTxt, a.hInst, 0,
		)
		if err == nil {
			st.textEdit = edit
			win32.SendMessage(edit, win32.WM_SETFONT, a.theme.FontMono, 1)
			st.origEditWP = win32.SetWindowLongPtr(edit, win32.GWLP_WNDPROC, previewEditCB)
		}
	}

	win32.ShowWindow(hwnd, win32.SW_SHOW)
	win32.SetForegroundWindow(hwnd)
	if st.textEdit != 0 {
		win32.SetFocus(st.textEdit)
	} else {
		win32.SetFocus(hwnd)
	}
}

func (a *App) navigatePreview(delta int) {
	st := curPreview
	if st == nil || st.hwnd == 0 || len(a.results) == 0 {
		return
	}
	next := a.selectedIdx + delta
	if next < 0 {
		next = 0
	}
	if next >= len(a.results) {
		next = len(a.results) - 1
	}
	if next == a.selectedIdx && st.clip.ID == a.results[next].Clip.ID {
		return
	}
	a.selectedIdx = next
	a.anchorIdx = next
	a.ensureSelectedVisible()
	win32.InvalidateRect(a.hwnd, nil, false)

	clip := a.results[next].Clip.Clone()
	st.clip = clip
	st.img = nil
	st.cachedW = 0
	st.cachedH = 0
	st.cachedBGRA = nil

	headerH := a.theme.Scale(32)
	cr := win32.GetClientRect(st.hwnd)
	posLabel := fmt.Sprintf("[%d/%d]", next+1, len(a.results))

	if clip.Kind == model.KindImage {
		if st.textEdit != 0 {
			win32.ShowWindow(st.textEdit, win32.SW_HIDE)
		}
		if rawPNG, err := a.store.ReadFormatBlob(&clip, model.FormatPNG); err == nil {
			if img, decErr := imgcodec.DecodePNG(rawPNG); decErr == nil {
				st.img = img
			}
		}
		win32.SetWindowText(st.hwnd, fmt.Sprintf("图片预览 (%dx%d) %s - cp-self", clip.ImageWidth, clip.ImageHeight, posLabel))
		win32.SetFocus(st.hwnd)
	} else {
		fullText, _ := a.store.ReadFullText(&clip)
		normalized := strings.ReplaceAll(strings.ReplaceAll(fullText, "\r\n", "\n"), "\n", "\r\n")
		if st.textEdit == 0 {
			edit, err := win32.CreateWindowEx(
				0,
				"EDIT",
				normalized,
				win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_VSCROLL|win32.WS_HSCROLL|
					win32.ES_MULTILINE|win32.ES_READONLY|win32.ES_AUTOVSCROLL|win32.ES_AUTOHSCROLL,
				0, headerH, cr.Right-cr.Left, (cr.Bottom-cr.Top)-headerH,
				st.hwnd, ctrlIDPreviewTxt, a.hInst, 0,
			)
			if err == nil {
				st.textEdit = edit
				win32.SendMessage(edit, win32.WM_SETFONT, a.theme.FontMono, 1)
				st.origEditWP = win32.SetWindowLongPtr(edit, win32.GWLP_WNDPROC, previewEditCB)
			}
		} else {
			win32.SetWindowText(st.textEdit, normalized)
			win32.MoveWindow(st.textEdit, 0, headerH, cr.Right-cr.Left, (cr.Bottom-cr.Top)-headerH, true)
			win32.ShowWindow(st.textEdit, win32.SW_SHOW)
		}
		win32.SetWindowText(st.hwnd, fmt.Sprintf("全文预览 %s - cp-self", posLabel))
		if st.textEdit != 0 {
			win32.SetFocus(st.textEdit)
		}
	}
	win32.InvalidateRect(st.hwnd, nil, true)
}

func (a *App) closePreview() {
	if curPreview != nil && curPreview.hwnd != 0 {
		hwnd := curPreview.hwnd
		curPreview = nil
		a.previewHwnd = 0
		win32.DestroyWindow(hwnd)
		if a.hwnd != 0 && win32.IsWindowVisible(a.hwnd) {
			win32.SetForegroundWindow(a.hwnd)
			if a.searchEdit != 0 {
				win32.SetFocus(a.searchEdit)
			}
		}
	}
}

func previewWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	a := activeApp
	st := curPreview
	if a == nil || st == nil {
		return win32.DefWindowProc(hwnd, msg, wp, lp)
	}

	switch msg {
	case win32.WM_ERASEBKGND:
		return 1

	case win32.WM_SIZE:
		if st.textEdit != 0 {
			cr := win32.GetClientRect(hwnd)
			headerH := a.theme.Scale(32)
			win32.MoveWindow(st.textEdit, 0, headerH, cr.Right-cr.Left, (cr.Bottom-cr.Top)-headerH, true)
		}
		win32.InvalidateRect(hwnd, nil, false)
		return 0

	case win32.WM_CTLCOLORSTATIC, win32.WM_CTLCOLOREDIT:
		if a.theme != nil {
			win32.SetTextColor(wp, a.theme.TextPrimary)
			win32.SetBkColor(wp, a.theme.BgInput)
			return a.theme.BrBgInput
		}

	case win32.WM_PAINT:
		paintPreview(hwnd, a, st)
		return 0

	case win32.WM_KEYDOWN:
		vk := uint32(wp)
		ctrl := win32.GetKeyState(hotkey.VKControl)&-32768 != 0
		shift := win32.GetKeyState(hotkey.VKShift)&-32768 != 0
		switch vk {
		case hotkey.VKEscape, hotkey.VKSpace, hotkey.VKF1 + 2:
			a.closePreview()
			return 0
		case hotkey.VKUp, hotkey.VKLeft, hotkey.VKPrior:
			a.navigatePreview(-1)
			return 0
		case hotkey.VKDown, hotkey.VKRight, hotkey.VKNext:
			a.navigatePreview(1)
			return 0
		case 'C':
			if ctrl {
				_ = clipboard.Restore(a.hwnd, a.store, &st.clip, shift)
				return 0
			}
		case 'S':
			if st.clip.Kind == model.KindImage {
				clip := st.clip
				a.saveImageClipPNG(&clip)
				return 0
			}
		case hotkey.VKReturn:
			clip := st.clip
			a.closePreview()
			a.pasteClip(&clip, shift)
			return 0
		}

	case win32.WM_MOUSEWHEEL:
		if st.clip.Kind == model.KindImage {
			delta := win32.GET_WHEEL_DELTA_WPARAM(wp)
			if delta > 0 {
				a.navigatePreview(-1)
			} else {
				a.navigatePreview(1)
			}
			return 0
		}

	case win32.WM_CLOSE:
		a.closePreview()
		return 0

	case win32.WM_DESTROY:
		if curPreview != nil && curPreview.hwnd == hwnd {
			curPreview = nil
			a.previewHwnd = 0
		}
		return 0
	}

	return win32.DefWindowProc(hwnd, msg, wp, lp)
}

func previewEditWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	st := curPreview
	a := activeApp
	if st == nil || a == nil {
		return win32.DefWindowProc(hwnd, msg, wp, lp)
	}
	if msg == win32.WM_KEYDOWN || msg == win32.WM_SYSKEYDOWN {
		vk := uint32(wp)
		ctrl := win32.GetKeyState(hotkey.VKControl)&-32768 != 0
		alt := win32.GetKeyState(hotkey.VKMenu)&-32768 != 0
		shift := win32.GetKeyState(hotkey.VKShift)&-32768 != 0
		if vk == hotkey.VKEscape || vk == hotkey.VKF1+2 {
			a.closePreview()
			return 0
		}
		if (ctrl || alt) && vk == hotkey.VKUp {
			a.navigatePreview(-1)
			return 0
		}
		if (ctrl || alt) && vk == hotkey.VKDown {
			a.navigatePreview(1)
			return 0
		}
		if ctrl && vk == hotkey.VKReturn {
			clip := st.clip
			a.closePreview()
			a.pasteClip(&clip, shift)
			return 0
		}
		if ctrl && vk == 'A' {
			win32.SendMessage(hwnd, win32.EM_SETSEL, 0, ^uintptr(0))
			return 0
		}
		if ctrl && vk == 'C' {
			var selStart, selEnd uint32
			win32.SendMessage(hwnd, win32.EM_GETSEL, uintptr(unsafe.Pointer(&selStart)), uintptr(unsafe.Pointer(&selEnd)))
			if selStart == selEnd {
				clip := st.clip
				_ = clipboard.Restore(a.hwnd, a.store, &clip, shift)
				return 0
			}
		}
	}
	if msg == win32.WM_CHAR && uint32(wp) == 0x01 { // Ctrl+A
		return 0
	}
	return win32.CallWindowProc(st.origEditWP, hwnd, msg, wp, lp)
}

func paintPreview(hwnd uintptr, a *App, st *previewState) {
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

	// Top info header bar
	headerH := t.Scale(32)
	headerRc := win32.RECT{Left: 0, Top: 0, Right: w, Bottom: headerH}
	win32.FillRect(memDC, &headerRc, t.BrBgSurface)
	oldPen := win32.SelectObject(memDC, t.PenBorder)
	win32.DrawLine(memDC, 0, headerH-1, w, headerH-1)
	win32.SelectObject(memDC, oldPen)

	var parts []string
	if st.clip.Kind == model.KindImage {
		parts = append(parts, fmt.Sprintf("%dx%d · %s", st.clip.ImageWidth, st.clip.ImageHeight, model.FormatByteSize(st.clip.PrimarySize())))
	} else {
		parts = append(parts, fmt.Sprintf("%s · %s", st.clip.Kind.String(), model.FormatByteSize(st.clip.PrimarySize())))
	}
	if st.clip.SourceApp != "" {
		parts = append(parts, st.clip.SourceApp)
	}
	if st.clip.QuickPasteTag != "" {
		parts = append(parts, "#"+st.clip.QuickPasteTag)
	}
	parts = append(parts, time.UnixMilli(st.clip.CreatedAt).Format("2006-01-02 15:04:05"))
	if st.clip.Kind == model.KindImage {
		parts = append(parts, "↑/↓ 切换 · Esc 关闭 · Ctrl+C 复制 · S 另存 PNG · Enter 粘贴")
	} else {
		parts = append(parts, "Ctrl+↑/↓ 切换 · Esc/F3 关闭 · Ctrl+C 复制 · Ctrl+Enter 粘贴")
	}

	win32.SetBkMode(memDC, win32.TRANSPARENT)
	win32.SelectObject(memDC, t.FontSmall)
	win32.SetTextColor(memDC, t.TextPrimary)
	infoRc := win32.RECT{Left: t.Scale(10), Top: 0, Right: w - t.Scale(10), Bottom: headerH}
	win32.DrawText(memDC, strings.Join(parts, "  ·  "), &infoRc, win32.DT_LEFT|win32.DT_VCENTER|win32.DT_SINGLELINE|win32.DT_END_ELLIPSIS|win32.DT_NOPREFIX)

	if st.img != nil {
		pad := t.Scale(10)
		availW := int(w - pad*2)
		availH := int(h - headerH - pad*2)
		if availW > 10 && availH > 10 {
			b := st.img.Bounds()
			dw, dh := imgcodec.FitDimensions(b.Dx(), b.Dy(), availW, availH)
			dx := pad + int32(availW-dw)/2
			dy := headerH + pad + int32(availH-dh)/2
			if st.cachedW != dw || st.cachedH != dh || len(st.cachedBGRA) == 0 {
				fitted := imgcodec.ResizeFit(st.img, dw, dh)
				fb := fitted.Bounds()
				st.cachedW = fb.Dx()
				st.cachedH = fb.Dy()
				st.cachedBGRA = imgcodec.CompositeBGRA32BottomUp(fitted, t.RowBgR, t.RowBgG, t.RowBgB)
			}
			win32.StretchBGRA32BottomUp(memDC, dx, dy, int32(st.cachedW), int32(st.cachedH), int32(st.cachedW), int32(st.cachedH), st.cachedBGRA)
			frameRc := win32.RECT{Left: dx, Top: dy, Right: dx + int32(st.cachedW), Bottom: dy + int32(st.cachedH)}
			win32.FrameRect(memDC, &frameRc, t.BrBorder)
		}
	}

	win32.BitBlt(hdc, 0, 0, w, h, memDC, 0, 0, win32.SRCCOPY)
}
