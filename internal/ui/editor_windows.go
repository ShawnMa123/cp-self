//go:build windows

package ui

import (
	"fmt"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"cp-self/internal/config"
	"cp-self/internal/hotkey"
	"cp-self/internal/model"
	"cp-self/internal/win32"
)

const (
	editorClassName = "CpSelfEditorWnd"

	ctrlIDEditorTag    = 6001
	ctrlIDEditorText   = 6002
	ctrlIDEditorSave   = 6003
	ctrlIDEditorCancel = 6004
)

type editorState struct {
	hwnd        uintptr
	clip        model.Clip
	origText    string
	tagEdit     uintptr
	origTagWP   uintptr
	textEdit    uintptr
	origTextWP  uintptr
	saveBtn     uintptr
	cancelBtn   uintptr
}

var (
	editorClassOnce sync.Once
	editorFieldCB   uintptr
	curEditor       *editorState
)

func (a *App) openEditorDialog(clip *model.Clip) {
	if clip == nil || curEditor != nil {
		return
	}
	a.closePreview()

	editorClassOnce.Do(func() {
		clsPtr, _ := syscall.UTF16PtrFromString(editorClassName)
		bigIcon, smIcon := getAppIcons()
		wc := win32.WNDCLASSEXW{
			CbSize:        uint32(unsafe.Sizeof(win32.WNDCLASSEXW{})),
			Style:         win32.CS_HREDRAW | win32.CS_VREDRAW,
			LpfnWndProc:   syscall.NewCallback(editorWndProc),
			HInstance:     a.hInst,
			HIcon:         bigIcon,
			HIconSm:       smIcon,
			HCursor:       win32.LoadCursor(win32.IDC_ARROW),
			LpszClassName: clsPtr,
		}
		_, _ = win32.RegisterClassEx(&wc)
		editorFieldCB = syscall.NewCallback(editorFieldWndProc)
	})

	t := a.theme
	isText := clip.Kind == model.KindText
	winW := t.Scale(520)
	winH := t.Scale(210)
	title := "编辑图片 / 文件备注标签 - cp-self"
	if isText {
		winH = t.Scale(420)
		title = "编辑文本内容与备注标签 - cp-self"
	}

	pt := win32.GetCursorPos()
	work := win32.GetMonitorWorkArea(pt)
	x := work.Left + (work.Right-work.Left-winW)/2
	y := work.Top + (work.Bottom-work.Top-winH)/2

	st := &editorState{clip: clip.Clone()}
	curEditor = st
	a.inModal = true
	win32.EnableWindow(a.hwnd, false)

	hwnd, err := win32.CreateWindowEx(
		win32.WS_EX_TOPMOST|win32.WS_EX_TOOLWINDOW,
		editorClassName,
		title,
		win32.WS_OVERLAPPED|win32.WS_CAPTION|win32.WS_SYSMENU|win32.WS_CLIPCHILDREN,
		x, y, winW, winH,
		a.hwnd, 0, a.hInst, 0,
	)
	if err != nil {
		curEditor = nil
		a.inModal = false
		win32.EnableWindow(a.hwnd, true)
		return
	}
	st.hwnd = hwnd
	a.editorHwnd = hwnd
	win32.SetWindowDarkTitleBar(hwnd, t.Mode == config.ThemeDark)

	cr := win32.GetClientRect(hwnd)
	cw := cr.Right - cr.Left
	ch := cr.Bottom - cr.Top
	pad := t.Scale(14)

	// Tag label & input
	lblTag, _ := win32.CreateWindowEx(0, "STATIC", "备注标签 (QuickPasteTag，支持 /q 及正则搜图):",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.SS_LEFT,
		pad, pad, cw-pad*2, t.Scale(20), hwnd, 0, a.hInst, 0)
	win32.SendMessage(lblTag, win32.WM_SETFONT, t.FontSmall, 1)

	st.tagEdit, _ = win32.CreateWindowEx(win32.WS_EX_CLIENTEDGE, "EDIT", clip.QuickPasteTag,
		win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.ES_LEFT|win32.ES_AUTOHSCROLL,
		pad, pad+t.Scale(24), cw-pad*2, t.Scale(28), hwnd, ctrlIDEditorTag, a.hInst, 0)
	win32.SendMessage(st.tagEdit, win32.WM_SETFONT, t.FontUI, 1)
	st.origTagWP = win32.SetWindowLongPtr(st.tagEdit, win32.GWLP_WNDPROC, editorFieldCB)

	btnY := ch - pad - t.Scale(30)
	if isText {
		fullText, _ := a.store.ReadFullText(clip)
		st.origText = fullText
		normalized := strings.ReplaceAll(strings.ReplaceAll(fullText, "\r\n", "\n"), "\n", "\r\n")

		lblTxt, _ := win32.CreateWindowEx(0, "STATIC", "正文内容 (保存后将作为纯文本更新):",
			win32.WS_CHILD|win32.WS_VISIBLE|win32.SS_LEFT,
			pad, pad+t.Scale(62), cw-pad*2, t.Scale(20), hwnd, 0, a.hInst, 0)
		win32.SendMessage(lblTxt, win32.WM_SETFONT, t.FontSmall, 1)

		txtTop := pad + t.Scale(86)
		txtH := btnY - txtTop - t.Scale(12)
		st.textEdit, _ = win32.CreateWindowEx(win32.WS_EX_CLIENTEDGE, "EDIT", normalized,
			win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.WS_VSCROLL|win32.WS_HSCROLL|
				win32.ES_MULTILINE|win32.ES_AUTOVSCROLL|win32.ES_AUTOHSCROLL|win32.ES_WANTRETURN,
			pad, txtTop, cw-pad*2, txtH, hwnd, ctrlIDEditorText, a.hInst, 0)
		win32.SendMessage(st.textEdit, win32.WM_SETFONT, t.FontMono, 1)
		st.origTextWP = win32.SetWindowLongPtr(st.textEdit, win32.GWLP_WNDPROC, editorFieldCB)
	} else {
		summary := fmt.Sprintf("条目摘要: %s  |  来源: %s", clip.Description, clip.SourceApp)
		lblInfo, _ := win32.CreateWindowEx(0, "STATIC", summary,
			win32.WS_CHILD|win32.WS_VISIBLE|win32.SS_LEFT,
			pad, pad+t.Scale(66), cw-pad*2, t.Scale(42), hwnd, 0, a.hInst, 0)
		win32.SendMessage(lblInfo, win32.WM_SETFONT, t.FontSmall, 1)
	}

	btnW := t.Scale(92)
	btnH := t.Scale(30)
	st.saveBtn, _ = win32.CreateWindowEx(0, "BUTTON", "保存",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.BS_DEFPUSHBTN,
		cw-pad-btnW*2-t.Scale(8), btnY, btnW, btnH, hwnd, ctrlIDEditorSave, a.hInst, 0)
	win32.SendMessage(st.saveBtn, win32.WM_SETFONT, t.FontUI, 1)

	st.cancelBtn, _ = win32.CreateWindowEx(0, "BUTTON", "取消",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.BS_PUSHBUTTON,
		cw-pad-btnW, btnY, btnW, btnH, hwnd, ctrlIDEditorCancel, a.hInst, 0)
	win32.SendMessage(st.cancelBtn, win32.WM_SETFONT, t.FontUI, 1)

	win32.ShowWindow(hwnd, win32.SW_SHOW)
	win32.SetForegroundWindow(hwnd)
	win32.SetFocus(st.tagEdit)
	win32.SendMessage(st.tagEdit, win32.EM_SETSEL, 0, ^uintptr(0))
}

func (a *App) closeEditorDialog() {
	if curEditor != nil && curEditor.hwnd != 0 {
		hwnd := curEditor.hwnd
		curEditor = nil
		a.editorHwnd = 0
		win32.EnableWindow(a.hwnd, true)
		win32.DestroyWindow(hwnd)
		a.inModal = false
		if win32.IsWindowVisible(a.hwnd) {
			win32.SetForegroundWindow(a.hwnd)
			if a.searchEdit != 0 {
				win32.SetFocus(a.searchEdit)
			}
		}
	}
}

func editorWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	a := activeApp
	st := curEditor
	if a == nil || st == nil {
		return win32.DefWindowProc(hwnd, msg, wp, lp)
	}

	switch msg {
	case win32.WM_ERASEBKGND:
		cr := win32.GetClientRect(hwnd)
		win32.FillRect(wp, &cr, a.theme.BrBgMain)
		return 1

	case win32.WM_CTLCOLORSTATIC:
		win32.SetTextColor(wp, a.theme.TextMuted)
		win32.SetBkColor(wp, a.theme.BgMain)
		return a.theme.BrBgMain

	case win32.WM_CTLCOLOREDIT:
		win32.SetTextColor(wp, a.theme.TextPrimary)
		win32.SetBkColor(wp, a.theme.BgInput)
		return a.theme.BrBgInput

	case win32.WM_COMMAND:
		switch win32.LOWORD(wp) {
		case ctrlIDEditorSave:
			newTag := strings.TrimSpace(win32.GetWindowText(st.tagEdit))
			_ = a.store.UpdateTag(st.clip.ID, newTag)
			if st.textEdit != 0 {
				raw := win32.GetWindowText(st.textEdit)
				normNew := strings.ReplaceAll(raw, "\r\n", "\n")
				normOrig := strings.ReplaceAll(st.origText, "\r\n", "\n")
				if normNew != normOrig {
					_, _ = a.store.UpdateText(st.clip.ID, raw)
				}
			}
			a.closeEditorDialog()
			a.refreshResults(false)
			return 0

		case ctrlIDEditorCancel:
			a.closeEditorDialog()
			return 0
		}

	case win32.WM_KEYDOWN:
		if uint32(wp) == hotkey.VKEscape {
			a.closeEditorDialog()
			return 0
		}

	case win32.WM_CLOSE:
		a.closeEditorDialog()
		return 0
	}

	return win32.DefWindowProc(hwnd, msg, wp, lp)
}

func editorFieldWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	a := activeApp
	st := curEditor
	if a == nil || st == nil {
		return win32.DefWindowProc(hwnd, msg, wp, lp)
	}
	orig := st.origTagWP
	if hwnd == st.textEdit {
		orig = st.origTextWP
	}
	if msg == win32.WM_KEYDOWN {
		vk := uint32(wp)
		ctrl := win32.GetKeyState(hotkey.VKControl)&-32768 != 0
		if vk == hotkey.VKEscape {
			a.closeEditorDialog()
			return 0
		}
		if ctrl && vk == 'A' {
			win32.SendMessage(hwnd, win32.EM_SETSEL, 0, ^uintptr(0))
			return 0
		}
		if vk == hotkey.VKReturn && (hwnd == st.tagEdit || ctrl) {
			win32.PostMessage(st.hwnd, win32.WM_COMMAND, ctrlIDEditorSave, 0)
			return 0
		}
	}
	if msg == win32.WM_CHAR {
		ch := uint32(wp)
		if ch == hotkey.VKEscape || ch == 0x01 || (ch == hotkey.VKReturn && hwnd == st.tagEdit) {
			return 0
		}
	}
	return win32.CallWindowProc(orig, hwnd, msg, wp, lp)
}
