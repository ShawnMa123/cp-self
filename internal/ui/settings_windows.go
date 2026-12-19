//go:build windows

package ui

import (
	"fmt"
	"strconv"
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
	settingsClassName = "CpSelfSettingsWnd"

	ctrlIDRecToggle    = 7001
	ctrlIDRecImages    = 7002
	ctrlIDRecPlain     = 7003
	ctrlIDClrToggle    = 7011
	ctrlIDClrImages    = 7012
	ctrlIDClrPlain     = 7013
	ctrlIDSearchCombo  = 7020
	ctrlIDMaxClipsEdit = 7021
	ctrlIDMaxDaysEdit  = 7024
	ctrlIDThemeCombo   = 7022
	ctrlIDPosCombo     = 7025
	ctrlIDLinesCombo   = 7026
	ctrlIDChkHideBlur  = 7027
	ctrlIDChkTopmost   = 7028
	ctrlIDChkBumpPaste = 7029
	ctrlIDChkHoverPrev = 7032
	ctrlIDStorageLbl   = 7033
	ctrlIDBtnCompact   = 7034
	ctrlIDBtnClearUnp  = 7035
	ctrlIDStatusLabel  = 7023
	ctrlIDSettingsSave = 7030
	ctrlIDSettingsExit = 7031
)

type recorderField struct {
	hwnd   uintptr
	origWP uintptr
	value  string
}

type settingsState struct {
	hwnd uintptr

	prevToggle string
	prevImages string
	prevPlain  string

	recToggle    recorderField
	recImages    recorderField
	recPlain     recorderField
	searchCombo  uintptr
	themeCombo   uintptr
	posCombo     uintptr
	linesCombo   uintptr
	chkHideBlur  uintptr
	chkTopmost   uintptr
	chkBumpPaste uintptr
	chkHoverPrev uintptr
	maxClipsEd   uintptr
	maxDaysEd    uintptr
	storageLbl   uintptr
	statusLbl    uintptr
	statusError  bool
}

var (
	settingsClassOnce sync.Once
	hotkeyRecorderCB  uintptr
	curSettings       *settingsState
)

func (a *App) openSettingsDialog() {
	if curSettings != nil {
		if curSettings.hwnd != 0 {
			win32.SetForegroundWindow(curSettings.hwnd)
		}
		return
	}
	a.closeHoverTooltip()
	a.closePreview()

	settingsClassOnce.Do(func() {
		clsPtr, _ := syscall.UTF16PtrFromString(settingsClassName)
		bigIcon, smIcon := getAppIcons()
		wc := win32.WNDCLASSEXW{
			CbSize:        uint32(unsafe.Sizeof(win32.WNDCLASSEXW{})),
			Style:         win32.CS_HREDRAW | win32.CS_VREDRAW,
			LpfnWndProc:   syscall.NewCallback(settingsWndProc),
			HInstance:     a.hInst,
			HIcon:         bigIcon,
			HIconSm:       smIcon,
			HCursor:       win32.LoadCursor(win32.IDC_ARROW),
			LpszClassName: clsPtr,
		}
		_, _ = win32.RegisterClassEx(&wc)
		hotkeyRecorderCB = syscall.NewCallback(hotkeyRecorderWndProc)
	})

	t := a.theme
	winW := t.Scale(530)
	winH := t.Scale(585)

	pt := win32.GetCursorPos()
	work := win32.GetMonitorWorkArea(pt)
	x := work.Left + (work.Right-work.Left-winW)/2
	y := work.Top + (work.Bottom-work.Top-winH)/2

	st := &settingsState{
		prevToggle: a.cfg.Hotkeys.ToggleWindow,
		prevImages: a.cfg.Hotkeys.ToggleImages,
		prevPlain:  a.cfg.Hotkeys.PastePlainLast,
	}
	st.recToggle.value = st.prevToggle
	st.recImages.value = st.prevImages
	st.recPlain.value = st.prevPlain

	// Temporarily release active OS hotkeys while recording so the user can freely
	// re-press or swap existing combinations without triggering WM_HOTKEY.
	a.hotkeys.UnregisterAll()

	curSettings = st
	a.inModal = true
	win32.EnableWindow(a.hwnd, false)

	hwnd, err := win32.CreateWindowEx(
		win32.WS_EX_TOPMOST|win32.WS_EX_TOOLWINDOW,
		settingsClassName,
		"热键与基础设置 - cp-self",
		win32.WS_OVERLAPPED|win32.WS_CAPTION|win32.WS_SYSMENU|win32.WS_CLIPCHILDREN,
		x, y, winW, winH,
		a.hwnd, 0, a.hInst, 0,
	)
	if err != nil {
		curSettings = nil
		a.inModal = false
		win32.EnableWindow(a.hwnd, true)
		_ = a.hotkeys.ApplyAll(st.prevToggle, st.prevImages, st.prevPlain)
		return
	}
	st.hwnd = hwnd
	a.settingsHwnd = hwnd
	win32.SetWindowDarkTitleBar(hwnd, t.Mode == config.ThemeDark)

	cr := win32.GetClientRect(hwnd)
	cw := cr.Right - cr.Left
	pad := t.Scale(14)
	labelW := t.Scale(150)
	clearW := t.Scale(54)
	fieldX := pad + labelW + t.Scale(8)
	fullFieldW := cw - fieldX - pad
	recW := fullFieldW - clearW - t.Scale(6)
	rowH := t.Scale(26)
	rowStep := t.Scale(34)
	yCur := pad

	makeLabel := func(text string, yPos int32) {
		lbl, _ := win32.CreateWindowEx(0, "STATIC", text,
			win32.WS_CHILD|win32.WS_VISIBLE|win32.SS_LEFT,
			pad, yPos+t.Scale(4), labelW, t.Scale(20), hwnd, 0, a.hInst, 0)
		win32.SendMessage(lbl, win32.WM_SETFONT, t.FontUI, 1)
	}

	makeRecorder := func(label string, field *recorderField, recID, clrID uintptr, yPos int32) {
		makeLabel(label, yPos)
		display := field.value
		if display == "" {
			display = "(未设置，点击后直接按键录制)"
		}
		ed, _ := win32.CreateWindowEx(win32.WS_EX_CLIENTEDGE, "EDIT", display,
			win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.ES_LEFT|win32.ES_READONLY,
			fieldX, yPos, recW, rowH, hwnd, recID, a.hInst, 0)
		win32.SendMessage(ed, win32.WM_SETFONT, t.FontUIBold, 1)
		field.hwnd = ed
		field.origWP = win32.SetWindowLongPtr(ed, win32.GWLP_WNDPROC, hotkeyRecorderCB)

		clr, _ := win32.CreateWindowEx(0, "BUTTON", "清除",
			win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.BS_PUSHBUTTON,
			fieldX+recW+t.Scale(6), yPos, clearW, rowH, hwnd, clrID, a.hInst, 0)
		win32.SendMessage(clr, win32.WM_SETFONT, t.FontSmall, 1)
	}

	makeRecorder("主呼出热键:", &st.recToggle, ctrlIDRecToggle, ctrlIDClrToggle, yCur)
	yCur += rowStep
	makeRecorder("图片列表热键 (可选):", &st.recImages, ctrlIDRecImages, ctrlIDClrImages, yCur)
	yCur += rowStep
	makeRecorder("纯文本贴最新 (可选):", &st.recPlain, ctrlIDRecPlain, ctrlIDClrPlain, yCur)
	yCur += rowStep + t.Scale(4)

	// Default search mode
	makeLabel("默认搜索模式:", yCur)
	st.searchCombo, _ = win32.CreateWindowEx(0, "COMBOBOX", "",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.CBS_DROPDOWNLIST,
		fieldX, yCur, fullFieldW, t.Scale(140), hwnd, ctrlIDSearchCombo, a.hInst, 0)
	win32.SendMessage(st.searchCombo, win32.WM_SETFONT, t.FontUI, 1)
	addComboItem(st.searchCombo, "通配符布尔 (Wildcard: AND/OR/!/*)")
	addComboItem(st.searchCombo, "纯子串包含 (Contains)")
	addComboItem(st.searchCombo, "正则表达式 (RegEx)")
	selMode := 0
	switch a.cfg.Search.DefaultMode {
	case config.SearchModeContains:
		selMode = 1
	case config.SearchModeRegex:
		selMode = 2
	}
	win32.SendMessage(st.searchCombo, win32.CB_SETCURSEL, uintptr(selMode), 0)
	yCur += rowStep

	// Theme mode
	makeLabel("界面主题:", yCur)
	st.themeCombo, _ = win32.CreateWindowEx(0, "COMBOBOX", "",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.CBS_DROPDOWNLIST,
		fieldX, yCur, fullFieldW, t.Scale(120), hwnd, ctrlIDThemeCombo, a.hInst, 0)
	win32.SendMessage(st.themeCombo, win32.WM_SETFONT, t.FontUI, 1)
	addComboItem(st.themeCombo, "浅色主题 (Light)")
	addComboItem(st.themeCombo, "深色主题 (Dark)")
	selTheme := 0
	if a.cfg.UI.Theme == config.ThemeDark {
		selTheme = 1
	}
	win32.SendMessage(st.themeCombo, win32.CB_SETCURSEL, uintptr(selTheme), 0)
	yCur += rowStep

	// Popup position
	makeLabel("窗口弹出位置:", yCur)
	st.posCombo, _ = win32.CreateWindowEx(0, "COMBOBOX", "",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.CBS_DROPDOWNLIST,
		fieldX, yCur, fullFieldW, t.Scale(130), hwnd, ctrlIDPosCombo, a.hInst, 0)
	win32.SendMessage(st.posCombo, win32.WM_SETFONT, t.FontUI, 1)
	addComboItem(st.posCombo, "跟随鼠标光标 (Cursor)")
	addComboItem(st.posCombo, "当前屏幕居中 (Center)")
	addComboItem(st.posCombo, "记忆上次位置 (Last)")
	selPos := 0
	switch a.cfg.UI.Geometry.PositionMode {
	case config.PositionCenter:
		selPos = 1
	case config.PositionLast:
		selPos = 2
	}
	win32.SendMessage(st.posCombo, win32.CB_SETCURSEL, uintptr(selPos), 0)
	yCur += rowStep

	// Lines per row
	makeLabel("列表每行显示:", yCur)
	st.linesCombo, _ = win32.CreateWindowEx(0, "COMBOBOX", "",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.CBS_DROPDOWNLIST,
		fieldX, yCur, fullFieldW, t.Scale(130), hwnd, ctrlIDLinesCombo, a.hInst, 0)
	win32.SendMessage(st.linesCombo, win32.WM_SETFONT, t.FontUI, 1)
	addComboItem(st.linesCombo, "1 行 (极简高密度)")
	addComboItem(st.linesCombo, "2 行 (推荐默认)")
	addComboItem(st.linesCombo, "3 行 (长文本友好)")
	selLines := a.cfg.UI.LinesPerRow - 1
	if selLines < 0 {
		selLines = 0
	} else if selLines > 2 {
		selLines = 2
	}
	win32.SendMessage(st.linesCombo, win32.CB_SETCURSEL, uintptr(selLines), 0)
	yCur += rowStep + t.Scale(2)

	// Behavior checkboxes (2x2 grid)
	halfW := (cw - pad*2 - t.Scale(10)) / 2
	makeCheck := func(text string, id uintptr, xPos, yPos int32, checked bool) uintptr {
		cb, _ := win32.CreateWindowEx(0, "BUTTON", text,
			win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.BS_AUTOCHECK,
			xPos, yPos, halfW, t.Scale(22), hwnd, id, a.hInst, 0)
		win32.SendMessage(cb, win32.WM_SETFONT, t.FontUI, 1)
		if checked {
			win32.SendMessage(cb, win32.BM_SETCHECK, win32.BST_CHECKED, 0)
		}
		return cb
	}
	st.chkHideBlur = makeCheck("失焦自动隐藏窗口", ctrlIDChkHideBlur, pad, yCur, a.cfg.UI.HideOnBlur)
	st.chkTopmost = makeCheck("窗口始终置顶显示", ctrlIDChkTopmost, pad+halfW+t.Scale(10), yCur, a.cfg.UI.AlwaysOnTop)
	yCur += t.Scale(28)
	st.chkBumpPaste = makeCheck("粘贴后将条目移至顶部", ctrlIDChkBumpPaste, pad, yCur, a.cfg.Paste.UpdateTimestampOnPaste)
	st.chkHoverPrev = makeCheck("鼠标悬停显示速览浮窗", ctrlIDChkHoverPrev, pad+halfW+t.Scale(10), yCur, a.cfg.UI.HoverPreview)
	yCur += t.Scale(34)

	// Storage limits: MaxClips & MaxDays on one compact row
	makeLabel("保留条数 / 天数:", yCur)
	st.maxClipsEd, _ = win32.CreateWindowEx(win32.WS_EX_CLIENTEDGE, "EDIT", strconv.Itoa(a.cfg.Storage.MaxClips),
		win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.ES_LEFT|win32.ES_AUTOHSCROLL,
		fieldX, yCur, t.Scale(96), rowH, hwnd, ctrlIDMaxClipsEdit, a.hInst, 0)
	win32.SendMessage(st.maxClipsEd, win32.WM_SETFONT, t.FontUI, 1)

	daysLbl, _ := win32.CreateWindowEx(0, "STATIC", "条    天数(0不限):",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.SS_LEFT,
		fieldX+t.Scale(102), yCur+t.Scale(4), t.Scale(116), t.Scale(20), hwnd, 0, a.hInst, 0)
	win32.SendMessage(daysLbl, win32.WM_SETFONT, t.FontSmall, 1)

	st.maxDaysEd, _ = win32.CreateWindowEx(win32.WS_EX_CLIENTEDGE, "EDIT", strconv.Itoa(a.cfg.Storage.MaxDays),
		win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.ES_LEFT|win32.ES_AUTOHSCROLL,
		fieldX+t.Scale(222), yCur, t.Scale(72), rowH, hwnd, ctrlIDMaxDaysEdit, a.hInst, 0)
	win32.SendMessage(st.maxDaysEd, win32.WM_SETFONT, t.FontUI, 1)
	yCur += rowStep

	// Live storage stats & maintenance buttons
	st.storageLbl, _ = win32.CreateWindowEx(0, "STATIC", a.formatStorageStats(),
		win32.WS_CHILD|win32.WS_VISIBLE|win32.SS_LEFT,
		pad, yCur+t.Scale(4), cw-pad*2, t.Scale(20), hwnd, ctrlIDStorageLbl, a.hInst, 0)
	win32.SendMessage(st.storageLbl, win32.WM_SETFONT, t.FontSmall, 1)
	yCur += t.Scale(28)

	compactBtn, _ := win32.CreateWindowEx(0, "BUTTON", "立即压缩并清理过期",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.BS_PUSHBUTTON,
		pad, yCur, t.Scale(160), t.Scale(26), hwnd, ctrlIDBtnCompact, a.hInst, 0)
	win32.SendMessage(compactBtn, win32.WM_SETFONT, t.FontSmall, 1)

	clearUnpBtn, _ := win32.CreateWindowEx(0, "BUTTON", "清空全部非置顶记录...",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.BS_PUSHBUTTON,
		pad+t.Scale(168), yCur, t.Scale(160), t.Scale(26), hwnd, ctrlIDBtnClearUnp, a.hInst, 0)
	win32.SendMessage(clearUnpBtn, win32.WM_SETFONT, t.FontSmall, 1)
	yCur += t.Scale(36)

	// Status / conflict feedback label
	st.statusLbl, _ = win32.CreateWindowEx(0, "STATIC", "提示: 点击热键框后直接按下组合键即可录制，支持实时生效无需重启。",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.SS_LEFT,
		pad, yCur, cw-pad*2, t.Scale(36), hwnd, ctrlIDStatusLabel, a.hInst, 0)
	win32.SendMessage(st.statusLbl, win32.WM_SETFONT, t.FontSmall, 1)

	btnW := t.Scale(106)
	btnH := t.Scale(30)
	btnY := cr.Bottom - pad - btnH
	saveBtn, _ := win32.CreateWindowEx(0, "BUTTON", "保存并生效",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.BS_DEFPUSHBTN,
		cw-pad-btnW-t.Scale(96)-t.Scale(8), btnY, btnW, btnH, hwnd, ctrlIDSettingsSave, a.hInst, 0)
	win32.SendMessage(saveBtn, win32.WM_SETFONT, t.FontUI, 1)

	cancelBtn, _ := win32.CreateWindowEx(0, "BUTTON", "取消",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.BS_PUSHBUTTON,
		cw-pad-t.Scale(96), btnY, t.Scale(96), btnH, hwnd, ctrlIDSettingsExit, a.hInst, 0)
	win32.SendMessage(cancelBtn, win32.WM_SETFONT, t.FontUI, 1)

	win32.ShowWindow(hwnd, win32.SW_SHOW)
	win32.SetForegroundWindow(hwnd)
	win32.SetFocus(st.recToggle.hwnd)
}

func (a *App) formatStorageStats() string {
	s := a.store.Stats()
	return fmt.Sprintf("便携数据目录: 共 %d 条（置顶 %d / 普通 %d） · 磁盘占用 %s",
		s.TotalClips, s.PinnedClips, s.UnpinnedClips, model.FormatByteSize(s.TotalBytes))
}

func addComboItem(combo uintptr, text string) {
	ptr, err := syscall.UTF16PtrFromString(text)
	if err == nil {
		win32.SendMessage(combo, win32.CB_ADDSTRING, 0, uintptr(unsafe.Pointer(ptr)))
	}
}

func isChecked(hwnd uintptr) bool {
	return win32.SendMessage(hwnd, win32.BM_GETCHECK, 0, 0) == win32.BST_CHECKED
}

func (st *settingsState) setStatus(msg string, isErr bool) {
	st.statusError = isErr
	win32.SetWindowText(st.statusLbl, msg)
	win32.InvalidateRect(st.statusLbl, nil, true)
}

func (st *settingsState) findRecorder(hwnd uintptr) *recorderField {
	switch hwnd {
	case st.recToggle.hwnd:
		return &st.recToggle
	case st.recImages.hwnd:
		return &st.recImages
	case st.recPlain.hwnd:
		return &st.recPlain
	default:
		return nil
	}
}

func (a *App) closeSettingsDialog(restorePrevHotkeys bool) {
	st := curSettings
	if st == nil {
		return
	}
	hwnd := st.hwnd
	prevToggle, prevImages, prevPlain := st.prevToggle, st.prevImages, st.prevPlain
	curSettings = nil
	a.settingsHwnd = 0

	if restorePrevHotkeys {
		_ = a.hotkeys.ApplyAll(prevToggle, prevImages, prevPlain)
	}
	win32.EnableWindow(a.hwnd, true)
	if hwnd != 0 {
		win32.DestroyWindow(hwnd)
	}
	a.inModal = false
	if win32.IsWindowVisible(a.hwnd) {
		win32.SetForegroundWindow(a.hwnd)
		if a.searchEdit != 0 {
			win32.SetFocus(a.searchEdit)
		}
	}
}

func (a *App) saveSettings(st *settingsState) {
	if strings.TrimSpace(st.recToggle.value) == "" {
		st.setStatus("错误: 主呼出热键不能为空，请按下组合键录制（例如 Alt+2）。", true)
		return
	}

	maxClips, err := strconv.Atoi(strings.TrimSpace(win32.GetWindowText(st.maxClipsEd)))
	if err != nil || maxClips < 100 || maxClips > 100000 {
		st.setStatus("错误: 最大历史条数需为 100 ~ 100000 之间的整数。", true)
		return
	}
	maxDays, err := strconv.Atoi(strings.TrimSpace(win32.GetWindowText(st.maxDaysEd)))
	if err != nil || maxDays < 0 || maxDays > 3650 {
		st.setStatus("错误: 保留天数需为 0 ~ 3650 之间的整数（0 表示不限）。", true)
		return
	}

	// Attempt live OS hotkey registration first. On conflict, ApplyAll rolls back automatically.
	if err := a.hotkeys.ApplyAll(st.recToggle.value, st.recImages.value, st.recPlain.value); err != nil {
		// Unregister again so user can immediately continue recording inside the open dialog.
		a.hotkeys.UnregisterAll()
		st.setStatus("热键冲突 / 无效: "+err.Error()+"（原热键已保留）", true)
		return
	}

	// Registration succeeded! Commit configuration to memory and disk.
	a.cfg.Hotkeys.ToggleWindow = st.recToggle.value
	a.cfg.Hotkeys.ToggleImages = st.recImages.value
	a.cfg.Hotkeys.PastePlainLast = st.recPlain.value

	switch int(win32.SendMessage(st.searchCombo, win32.CB_GETCURSEL, 0, 0)) {
	case 1:
		a.cfg.Search.DefaultMode = config.SearchModeContains
	case 2:
		a.cfg.Search.DefaultMode = config.SearchModeRegex
	default:
		a.cfg.Search.DefaultMode = config.SearchModeWildcard
	}
	a.searchMode = a.cfg.Search.DefaultMode

	newTheme := config.ThemeLight
	if int(win32.SendMessage(st.themeCombo, win32.CB_GETCURSEL, 0, 0)) == 1 {
		newTheme = config.ThemeDark
	}
	themeChanged := newTheme != a.cfg.UI.Theme
	a.cfg.UI.Theme = newTheme

	switch int(win32.SendMessage(st.posCombo, win32.CB_GETCURSEL, 0, 0)) {
	case 1:
		a.cfg.UI.Geometry.PositionMode = config.PositionCenter
	case 2:
		a.cfg.UI.Geometry.PositionMode = config.PositionLast
	default:
		a.cfg.UI.Geometry.PositionMode = config.PositionCursor
	}

	linesSel := int(win32.SendMessage(st.linesCombo, win32.CB_GETCURSEL, 0, 0))
	if linesSel < 0 || linesSel > 2 {
		linesSel = 1
	}
	a.cfg.UI.LinesPerRow = linesSel + 1

	a.cfg.UI.HideOnBlur = isChecked(st.chkHideBlur)
	a.cfg.UI.AlwaysOnTop = isChecked(st.chkTopmost)
	a.cfg.Paste.UpdateTimestampOnPaste = isChecked(st.chkBumpPaste)
	a.cfg.UI.HoverPreview = isChecked(st.chkHoverPrev)
	if !a.cfg.UI.HoverPreview {
		a.closeHoverTooltip()
	}

	a.cfg.Storage.MaxClips = maxClips
	a.cfg.Storage.MaxDays = maxDays
	a.store.SetLimits(a.cfg.Storage.MaxClips, a.cfg.Storage.MaxDays, a.cfg.Storage.MaxBlobMB)

	if err := config.Save(a.configPath, a.cfg); err != nil {
		st.setStatus("保存 config.json 失败: "+err.Error(), true)
		return
	}

	a.tray.UpdateTooltip(a.trayTooltip())
	a.closeSettingsDialog(false)

	insertAfter := win32.HWND_NOTOPMOST
	if a.cfg.UI.AlwaysOnTop {
		insertAfter = win32.HWND_TOPMOST
	}
	win32.SetWindowPos(a.hwnd, insertAfter, 0, 0, 0, 0, win32.SWP_NOMOVE|win32.SWP_NOSIZE|win32.SWP_NOACTIVATE)

	if themeChanged {
		a.applyTheme(a.cfg.UI.Theme)
	} else {
		a.layout()
	}
	a.refreshResults(false)
}

func settingsWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	a := activeApp
	st := curSettings
	if a == nil || st == nil {
		return win32.DefWindowProc(hwnd, msg, wp, lp)
	}

	switch msg {
	case win32.WM_ERASEBKGND:
		cr := win32.GetClientRect(hwnd)
		win32.FillRect(wp, &cr, a.theme.BrBgMain)
		return 1

	case win32.WM_CTLCOLORSTATIC:
		if st.findRecorder(lp) != nil {
			win32.SetTextColor(wp, a.theme.TextPrimary)
			win32.SetBkColor(wp, a.theme.BgInput)
			return a.theme.BrBgInput
		}
		if lp == st.statusLbl && st.statusError {
			win32.SetTextColor(wp, a.theme.TextError)
		} else if lp == st.storageLbl {
			win32.SetTextColor(wp, a.theme.TextMuted)
		} else {
			win32.SetTextColor(wp, a.theme.TextPrimary)
		}
		win32.SetBkColor(wp, a.theme.BgMain)
		return a.theme.BrBgMain

	case win32.WM_CTLCOLOREDIT:
		win32.SetTextColor(wp, a.theme.TextPrimary)
		win32.SetBkColor(wp, a.theme.BgInput)
		return a.theme.BrBgInput

	case win32.WM_COMMAND:
		switch win32.LOWORD(wp) {
		case ctrlIDClrToggle:
			st.recToggle.value = ""
			win32.SetWindowText(st.recToggle.hwnd, "(未设置，点击后直接按键录制)")
			return 0
		case ctrlIDClrImages:
			st.recImages.value = ""
			win32.SetWindowText(st.recImages.hwnd, "(未设置，点击后直接按键录制)")
			return 0
		case ctrlIDClrPlain:
			st.recPlain.value = ""
			win32.SetWindowText(st.recPlain.hwnd, "(未设置，点击后直接按键录制)")
			return 0
		case ctrlIDBtnCompact:
			removed, pErr := a.store.Prune()
			cErr := a.store.Compact()
			win32.SetWindowText(st.storageLbl, a.formatStorageStats())
			a.refreshResults(false)
			if pErr != nil || cErr != nil {
				st.setStatus("压缩清理遇到错误，请重试。", true)
			} else {
				st.setStatus(fmt.Sprintf("压缩完成：已清理过期/超限 %d 条并回收孤立图片块。", removed), false)
			}
			return 0
		case ctrlIDBtnClearUnp:
			ret := win32.MessageBox(hwnd, "确定要清空全部「非置顶」剪切板历史并释放磁盘空间吗？\n（已置顶条目将完整保留，此操作不可撤销）", "确认清空历史 - cp-self", win32.MB_YESNO|win32.MB_ICONWARNING)
			if ret == win32.IDYES {
				removed, err := a.store.ClearUnpinned()
				a.undoStack = nil
				a.clearMultiSel()
				win32.SetWindowText(st.storageLbl, a.formatStorageStats())
				a.refreshResults(true)
				if err != nil {
					st.setStatus("清空失败: "+err.Error(), true)
				} else {
					st.setStatus(fmt.Sprintf("已清空 %d 条非置顶记录并回收磁盘空间。", removed), false)
				}
			}
			return 0
		case ctrlIDSettingsSave:
			a.saveSettings(st)
			return 0
		case ctrlIDSettingsExit:
			a.closeSettingsDialog(true)
			return 0
		}

	case win32.WM_KEYDOWN:
		if uint32(wp) == hotkey.VKEscape {
			a.closeSettingsDialog(true)
			return 0
		}

	case win32.WM_CLOSE:
		a.closeSettingsDialog(true)
		return 0
	}

	return win32.DefWindowProc(hwnd, msg, wp, lp)
}

func hotkeyRecorderWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	st := curSettings
	if st == nil {
		return win32.DefWindowProc(hwnd, msg, wp, lp)
	}
	field := st.findRecorder(hwnd)
	if field == nil {
		return win32.DefWindowProc(hwnd, msg, wp, lp)
	}

	switch msg {
	case win32.WM_SETFOCUS:
		if field.value == "" {
			win32.SetWindowText(hwnd, "请直接按下组合键...")
		}
		return win32.CallWindowProc(field.origWP, hwnd, msg, wp, lp)

	case win32.WM_KILLFOCUS:
		if field.value == "" {
			win32.SetWindowText(hwnd, "(未设置，点击后直接按键录制)")
		}
		return win32.CallWindowProc(field.origWP, hwnd, msg, wp, lp)

	case win32.WM_KEYDOWN, win32.WM_SYSKEYDOWN:
		vk := uint32(wp)
		if hotkey.IsModifierVK(vk) {
			return 0
		}

		var mods uint32
		if win32.GetKeyState(hotkey.VKControl)&-32768 != 0 {
			mods |= hotkey.ModControl
		}
		if win32.GetKeyState(hotkey.VKMenu)&-32768 != 0 {
			mods |= hotkey.ModAlt
		}
		if win32.GetKeyState(hotkey.VKShift)&-32768 != 0 {
			mods |= hotkey.ModShift
		}
		if win32.GetKeyState(hotkey.VKLWin)&-32768 != 0 || win32.GetKeyState(hotkey.VKRWin)&-32768 != 0 {
			mods |= hotkey.ModWin
		}

		// Bare Backspace or Delete clears the recorder field.
		if mods == 0 && (vk == 0x08 || vk == hotkey.VKDelete) {
			field.value = ""
			win32.SetWindowText(hwnd, "请直接按下组合键...")
			st.setStatus("已清除该热键。", false)
			return 0
		}
		if mods == 0 && vk == hotkey.VKEscape {
			if a := activeApp; a != nil {
				a.closeSettingsDialog(true)
			}
			return 0
		}

		spec := hotkey.Spec{Modifiers: mods, VK: vk}
		if err := spec.Validate(); err != nil {
			st.setStatus("无效组合: 请配合 Ctrl / Alt / Shift / Win 修饰键（或单独使用 F1-F12）。", true)
			return 0
		}
		formatted := spec.Format()
		field.value = formatted
		win32.SetWindowText(hwnd, formatted)
		st.setStatus(fmt.Sprintf("已录制热键: %s（点击「保存并生效」立即启用）", formatted), false)
		return 0

	case win32.WM_CHAR, win32.WM_SYSKEYUP:
		return 0
	}

	return win32.CallWindowProc(field.origWP, hwnd, msg, wp, lp)
}
