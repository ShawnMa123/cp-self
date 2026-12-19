//go:build windows

package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"cp-self/internal/clipboard"
	"cp-self/internal/config"
	"cp-self/internal/focus"
	"cp-self/internal/hotkey"
	"cp-self/internal/importer"
	"cp-self/internal/model"
	"cp-self/internal/paste"
	"cp-self/internal/search"
	"cp-self/internal/store"
	"cp-self/internal/textxform"
	"cp-self/internal/win32"
)

const (
	mainClassName = "CpSelfMainWnd"

	ctrlIDSearchEdit = 1001

	timerSearchDebounce = 2001
	timerCompactCheck   = 2002
	timerNoticeClear    = 2003
	timerPauseResume    = 2004
	timerHoverPreview   = 2005

	// Context menu command IDs
	ctxPaste         = 3001
	ctxPastePlain    = 3002
	ctxCopy          = 3003
	ctxCopyPlain     = 3004
	ctxPreview       = 3005
	ctxTogglePin     = 3006
	ctxEdit          = 3007
	ctxSavePNG       = 3008
	ctxDelete        = 3009
	ctxClearFilters  = 3010
	ctxClearMultiSel = 3011
	ctxXformBase     = 3050

	// More menu ("...") command IDs
	moreKindAll   = 3101
	moreKindTxt   = 3102
	moreKindImg   = 3103
	moreKindFile  = 3104
	moreKindPin   = 3105
	moreModeWC    = 3111
	moreModeSub   = 3112
	moreModeRe    = 3113
	moreCase      = 3114
	moreSettings  = 3120
	moreImportDB  = 3121
	moreTheme     = 3122
	morePause     = 3123
	morePause5m   = 3126
	moreDataDir   = 3124
	moreExit      = 3125
)

type uiButton struct {
	id    string
	label string
	rect  win32.RECT
}

// App coordinates the borderless Win32 quick-paste window, compact virtual list,
// slim right sidebar, integrated bottom search bar, tray icon, clipboard listener,
// focus tracker, hotkeys, and sub-dialogs.
type App struct {
	dataDir    string
	configPath string
	cfg        *config.Config
	store      *store.Store
	instance   *win32.SingleInstance

	hInst      uintptr
	hwnd       uintptr
	searchEdit uintptr
	origEditWP uintptr

	theme    *Theme
	tray     *TrayIcon
	hotkeys  *hotkey.Manager
	listener *clipboard.Listener
	tracker  *focus.Tracker
	thumbs   *thumbCache

	// Search & list state
	searchMode     config.SearchMode
	caseSensitive  bool
	kindFilter     model.ClipKind
	pinnedOnly     bool
	searchQuery    string
	results        []search.MatchResult
	totalClips     int
	compileErr     error
	selectedIdx    int
	anchorIdx      int
	multiSel       map[int64]bool
	undoStack      [][]model.Clip
	hoverIdx       int
	hoverTimerRow  int
	scrollTop      int
	sbHover        bool
	sbDragging     bool
	sbDragOffsetY  int32
	searchCancel   context.CancelFunc
	searchSeq      uint64
	searchingAsync bool
	asyncMu        sync.Mutex
	asyncSeq       uint64
	asyncResetSel  bool
	asyncRes       search.QueryResult

	// Layout regions
	buttons       []uiButton
	listRect      win32.RECT
	errorRect     win32.RECT
	bottomBarRect win32.RECT
	sidebarRect   win32.RECT
	dragAreaRect  win32.RECT
	hoverBtnID    string

	// Window behavior state
	stayOpen          bool // toggled by right-sidebar pin button (ignores HideOnBlur)
	pauseUntil        time.Time
	noticeText        string
	suppressSpaceChar bool
	suppressUndoChar  bool
	inModal           bool
	importing         bool
	importMu          sync.Mutex
	importProgress    string
	importResult      string
	importErr         error
	previewHwnd       uintptr
	hoverTooltipHwnd  uintptr
	editorHwnd        uintptr
	settingsHwnd      uintptr
}

var activeApp *App

// Run initializes and runs the Win32 GUI message loop until exit.
// Caller must have called runtime.LockOSThread() beforehand.
// When startHidden is false, the main window is displayed immediately on startup.
func Run(dataDir, configPath string, cfg *config.Config, st *store.Store, inst *win32.SingleInstance, startHidden bool) error {
	win32.EnablePerMonitorDPI()

	app := &App{
		dataDir:       dataDir,
		configPath:    configPath,
		cfg:           cfg,
		store:         st,
		instance:      inst,
		hInst:         win32.GetModuleHandle(),
		tracker:       focus.NewTracker(),
		thumbs:        newThumbCache(),
		searchMode:    cfg.Search.DefaultMode,
		caseSensitive: cfg.Search.CaseSensitive,
		hoverIdx:      -1,
		hoverTimerRow: -1,
		anchorIdx:     -1,
		multiSel:      make(map[int64]bool),
	}
	activeApp = app

	if err := app.createMainWindow(); err != nil {
		return err
	}

	app.hotkeys = hotkey.NewManager(app.hwnd)
	app.listener = clipboard.NewListener(app.hwnd, app.cfg, app.store, func(_ *model.Clip, _ bool) {
		app.refreshResults(false)
	})
	app.listener.Start()

	app.tray = NewTrayIcon(app.hwnd)
	app.tray.Add(app.trayTooltip())

	// Register configured global hotkeys; warn clearly via tray balloon on conflict.
	if err := app.hotkeys.ApplyAll(
		app.cfg.Hotkeys.ToggleWindow,
		app.cfg.Hotkeys.ToggleImages,
		app.cfg.Hotkeys.PastePlainLast,
	); err != nil {
		app.tray.ShowBalloon("cp-self 热键冲突提示", err.Error()+"，请右键托盘图标打开「热键与设置」修改。", true)
	} else if startHidden {
		app.tray.ShowBalloon("cp-self 已在后台运行", fmt.Sprintf("按 %s 呼出剪切板历史，右键托盘图标可设置热键。", app.cfg.Hotkeys.ToggleWindow), false)
	}

	// Periodic background compaction timer (every 5 minutes).
	win32.SetTimer(app.hwnd, timerCompactCheck, 5*60*1000)

	app.refreshResults(true)
	if !startHidden {
		app.showPopup(0)
	}

	var msg win32.MSG
	for {
		ret := win32.GetMessage(&msg, 0, 0, 0)
		if ret <= 0 {
			break
		}
		win32.TranslateMessage(&msg)
		win32.DispatchMessage(&msg)
	}

	app.cleanup()
	return nil
}

func (a *App) createMainWindow() error {
	clsPtr, err := syscall.UTF16PtrFromString(mainClassName)
	if err != nil {
		return err
	}
	bigIcon, smIcon := getAppIcons()
	wc := win32.WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(win32.WNDCLASSEXW{})),
		Style:         win32.CS_HREDRAW | win32.CS_VREDRAW | win32.CS_DBLCLKS,
		LpfnWndProc:   syscall.NewCallback(mainWndProc),
		HInstance:     a.hInst,
		HIcon:         bigIcon,
		HIconSm:       smIcon,
		HCursor:       win32.LoadCursor(win32.IDC_ARROW),
		LpszClassName: clsPtr,
	}
	if _, err := win32.RegisterClassEx(&wc); err != nil {
		return fmt.Errorf("register main window class: %w", err)
	}

	exStyle := uint32(win32.WS_EX_TOOLWINDOW)
	if a.cfg.UI.AlwaysOnTop {
		exStyle |= win32.WS_EX_TOPMOST
	}
	// Frameless resizable popup (WM_NCCALCSIZE removes native caption while preserving resize & DWM shadow).
	style := uint32(win32.WS_POPUP | win32.WS_THICKFRAME | win32.WS_CLIPCHILDREN)

	w := int32(a.cfg.UI.Geometry.Width)
	h := int32(a.cfg.UI.Geometry.Height)
	hwnd, err := win32.CreateWindowEx(
		exStyle,
		mainClassName,
		"cp-self",
		style,
		100, 100, w, h,
		0, 0, a.hInst, 0,
	)
	if err != nil {
		return fmt.Errorf("create main window: %w", err)
	}
	a.hwnd = hwnd
	dpi := win32.GetDpiForWindow(hwnd)
	a.theme = NewTheme(a.cfg.UI.Theme, dpi)
	win32.EnableWindowShadow(hwnd)

	// Flat borderless Edit control integrated cleanly into the bottom search bar.
	edit, err := win32.CreateWindowEx(
		0,
		"EDIT",
		"",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.ES_LEFT|win32.ES_AUTOHSCROLL,
		0, 0, 100, 22,
		hwnd, ctrlIDSearchEdit, a.hInst, 0,
	)
	if err != nil {
		return fmt.Errorf("create search edit: %w", err)
	}
	a.searchEdit = edit
	win32.SendMessage(edit, win32.WM_SETFONT, a.theme.FontUI, 1)
	a.setSearchCueBanner()

	a.origEditWP = win32.SetWindowLongPtr(edit, win32.GWLP_WNDPROC, syscall.NewCallback(searchEditWndProc))

	a.layout()
	return nil
}

func (a *App) setSearchCueBanner() {
	if a.searchEdit == 0 {
		return
	}
	hint := "搜索"
	ptr, err := syscall.UTF16PtrFromString(hint)
	if err == nil {
		win32.SendMessage(a.searchEdit, win32.EM_SETCUEBANNER, 1, uintptr(unsafe.Pointer(ptr)))
	}
}

func (a *App) cleanup() {
	if a.searchCancel != nil {
		a.searchCancel()
	}
	a.closeHoverTooltip()
	a.closePreview()
	if a.listener != nil {
		a.listener.Stop()
	}
	if a.hotkeys != nil {
		a.hotkeys.UnregisterAll()
	}
	if a.tray != nil {
		a.tray.Remove()
	}
	if a.theme != nil {
		a.theme.Destroy()
	}
}

func (a *App) trayTooltip() string {
	hk := a.cfg.Hotkeys.ToggleWindow
	if hk == "" {
		hk = "未设置热键"
	}
	if a.listener != nil && a.listener.IsPaused() {
		if !a.pauseUntil.IsZero() {
			return fmt.Sprintf("cp-self (暂停至 %s · %s)", a.pauseUntil.Format("15:04"), hk)
		}
		return fmt.Sprintf("cp-self (已暂停监听 · %s)", hk)
	}
	return fmt.Sprintf("cp-self (%s)", hk)
}

func (a *App) rowHeight() int32 {
	t := a.theme
	lineH := t.LineHeightUI
	if lineH <= 0 {
		lineH = t.Scale(19)
	}
	lines := a.cfg.UI.LinesPerRow
	if lines <= 1 {
		return lineH + t.Scale(8)
	}
	return int32(lines)*lineH + t.Scale(7)
}

func (a *App) layout() {
	if a.hwnd == 0 || a.theme == nil {
		return
	}
	t := a.theme
	cr := win32.GetClientRect(a.hwnd)
	w := cr.Right - cr.Left
	h := cr.Bottom - cr.Top
	if w <= 0 || h <= 0 {
		return
	}

	bdr := int32(1)
	sideW := t.Scale(24)
	bottomH := t.Scale(33)

	contentRight := w - bdr - sideW
	if contentRight < t.Scale(120) {
		contentRight = w - bdr
	}

	// Right slim vertical sidebar (close button, stay-open pin, draggable caption area)
	a.sidebarRect = win32.RECT{Left: contentRight, Top: bdr, Right: w - bdr, Bottom: h - bdr}
	btnH := t.Scale(24)

	a.buttons = a.buttons[:0]
	a.buttons = append(a.buttons,
		uiButton{
			id:    "close",
			label: "×",
			rect:  win32.RECT{Left: a.sidebarRect.Left, Top: a.sidebarRect.Top, Right: a.sidebarRect.Right, Bottom: a.sidebarRect.Top + btnH},
		},
		uiButton{
			id:    "stay_open",
			label: "»",
			rect:  win32.RECT{Left: a.sidebarRect.Left, Top: a.sidebarRect.Top + btnH, Right: a.sidebarRect.Right, Bottom: a.sidebarRect.Top + btnH*2},
		},
	)
	a.dragAreaRect = win32.RECT{
		Left:   a.sidebarRect.Left,
		Top:    a.sidebarRect.Top + btnH*2,
		Right:  a.sidebarRect.Right,
		Bottom: a.sidebarRect.Bottom,
	}

	// Bottom minimal search bar
	bottomTop := h - bdr - bottomH
	if bottomTop < bdr+t.Scale(40) {
		bottomTop = bdr + t.Scale(40)
	}
	a.bottomBarRect = win32.RECT{Left: bdr, Top: bottomTop, Right: contentRight, Bottom: h - bdr}

	// Optional slim inline banner for errors, import progress, search, notices, or multi-select
	errH := int32(0)
	if a.hasInlineBanner() {
		errH = t.Scale(20)
	}
	a.errorRect = win32.RECT{Left: bdr, Top: bottomTop - errH, Right: contentRight, Bottom: bottomTop}

	// Main virtual list fills the entire top area right down to the search bar
	a.listRect = win32.RECT{Left: bdr, Top: bdr, Right: contentRight, Bottom: a.errorRect.Top}

	// Bottom bar micro-buttons: left kind filter, right [mode] [Aa] [...]
	padX := t.Scale(6)
	ctlTop := a.bottomBarRect.Top + t.Scale(5)
	ctlBot := a.bottomBarRect.Bottom - t.Scale(5)

	kindW := t.Scale(28)
	a.buttons = append(a.buttons, uiButton{
		id:    "kind_cycle",
		label: a.kindShortLabel(),
		rect:  win32.RECT{Left: a.bottomBarRect.Left + padX, Top: ctlTop, Right: a.bottomBarRect.Left + padX + kindW, Bottom: ctlBot},
	})

	rx := a.bottomBarRect.Right - t.Scale(4)
	addBottomRight := func(id, label string, bw int32) {
		a.buttons = append(a.buttons, uiButton{
			id:    id,
			label: label,
			rect:  win32.RECT{Left: rx - bw, Top: ctlTop, Right: rx, Bottom: ctlBot},
		})
		rx -= bw + t.Scale(2)
	}
	addBottomRight("more", "•••", t.Scale(28))
	addBottomRight("case", "Aa", t.Scale(22))
	addBottomRight("mode", a.modeShortLabel(), t.Scale(26))

	// Seamless flat search edit vertically centered between kind button and right micro-buttons
	editLeft := a.bottomBarRect.Left + padX + kindW + t.Scale(6)
	editRight := rx - t.Scale(4)
	editH := t.LineHeightUI + t.Scale(2)
	if editH < t.Scale(20) {
		editH = t.Scale(20)
	}
	editY := a.bottomBarRect.Top + (bottomH-editH)/2
	if a.searchEdit != 0 && editRight > editLeft+t.Scale(40) {
		win32.MoveWindow(a.searchEdit, editLeft, editY, editRight-editLeft, editH, true)
	}

	a.clampScroll()
}

func (a *App) hasInlineBanner() bool {
	if a.compileErr != nil || a.searchingAsync || a.noticeText != "" || len(a.multiSel) > 1 {
		return true
	}
	a.importMu.Lock()
	hasImp := a.importProgress != ""
	a.importMu.Unlock()
	return hasImp
}

func (a *App) kindShortLabel() string {
	if a.pinnedOnly {
		return "顶"
	}
	switch a.kindFilter {
	case model.KindText:
		return "文"
	case model.KindImage:
		return "图"
	case model.KindFiles:
		return "档"
	default:
		return "全"
	}
}

func (a *App) modeShortLabel() string {
	switch a.searchMode {
	case config.SearchModeRegex:
		return ".*"
	case config.SearchModeContains:
		return "Ab"
	default:
		return "*"
	}
}

func (a *App) showPopup(forceKind model.ClipKind) {
	a.tracker.Capture()

	if forceKind != 0 {
		a.kindFilter = forceKind
	}

	a.positionPopup()
	a.layout()
	a.refreshResults(true)

	insertAfter := win32.HWND_TOP
	if a.cfg.UI.AlwaysOnTop {
		insertAfter = win32.HWND_TOPMOST
	}
	rc := win32.GetWindowRect(a.hwnd)
	win32.SetWindowPos(a.hwnd, insertAfter, rc.Left, rc.Top, rc.Right-rc.Left, rc.Bottom-rc.Top, win32.SWP_SHOWWINDOW)
	win32.ShowWindow(a.hwnd, win32.SW_SHOW)
	win32.ClearForegroundLockTimeout()
	win32.SetForegroundWindow(a.hwnd)
	if a.searchEdit != 0 {
		win32.SetFocus(a.searchEdit)
		win32.SendMessage(a.searchEdit, win32.EM_SETSEL, 0, ^uintptr(0))
	}
	win32.InvalidateRect(a.hwnd, nil, false)
}

func (a *App) hidePopup() {
	a.closeHoverTooltip()
	a.closePreview()
	a.clearMultiSel()
	if win32.IsWindowVisible(a.hwnd) {
		a.saveWindowGeometry()
		win32.ShowWindow(a.hwnd, win32.SW_HIDE)
	}
}

func (a *App) togglePopup(forceKind model.ClipKind) {
	if win32.IsWindowVisible(a.hwnd) && (forceKind == 0 || a.kindFilter == forceKind) {
		a.hidePopup()
		return
	}
	a.showPopup(forceKind)
}

func (a *App) positionPopup() {
	rc := win32.GetWindowRect(a.hwnd)
	w := rc.Right - rc.Left
	h := rc.Bottom - rc.Top
	if w < 320 {
		w = int32(a.cfg.UI.Geometry.Width)
	}
	if h < 260 {
		h = int32(a.cfg.UI.Geometry.Height)
	}

	pt := win32.GetCursorPos()
	work := win32.GetMonitorWorkArea(pt)

	var x, y int32
	switch a.cfg.UI.Geometry.PositionMode {
	case config.PositionCenter:
		x = work.Left + (work.Right-work.Left-w)/2
		y = work.Top + (work.Bottom-work.Top-h)/2
	case config.PositionLast:
		x = int32(a.cfg.UI.Geometry.X)
		y = int32(a.cfg.UI.Geometry.Y)
		if x == 0 && y == 0 {
			x = work.Left + (work.Right-work.Left-w)/2
			y = work.Top + (work.Bottom-work.Top-h)/2
		}
	default:
		x = pt.X - w/2
		y = pt.Y + 14
	}

	if x+w > work.Right {
		x = work.Right - w
	}
	if x < work.Left {
		x = work.Left
	}
	if y+h > work.Bottom {
		y = work.Bottom - h
	}
	if y < work.Top {
		y = work.Top
	}

	win32.SetWindowPos(a.hwnd, 0, x, y, w, h, win32.SWP_NOZORDER|win32.SWP_NOACTIVATE)
}

func (a *App) saveWindowGeometry() {
	rc := win32.GetWindowRect(a.hwnd)
	w := int(rc.Right - rc.Left)
	h := int(rc.Bottom - rc.Top)
	if w >= 320 && h >= 260 {
		a.cfg.UI.Geometry.X = int(rc.Left)
		a.cfg.UI.Geometry.Y = int(rc.Top)
		a.cfg.UI.Geometry.Width = w
		a.cfg.UI.Geometry.Height = h
		_ = config.Save(a.configPath, a.cfg)
	}
}

func (a *App) refreshResults(resetSelection bool) {
	if a.searchCancel != nil {
		a.searchCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.searchCancel = cancel
	a.searchSeq++
	seq := a.searchSeq

	clips := a.store.Snapshot()
	opts := search.Options{
		Mode:          a.searchMode,
		CaseSensitive: a.caseSensitive,
		FullText:      a.cfg.Search.SearchFullText,
		PinnedOnly:    a.pinnedOnly,
		KindFilter:    a.kindFilter,
	}

	qTrim := strings.TrimLeft(a.searchQuery, " \t")
	isHeavy := opts.FullText ||
		strings.HasPrefix(qTrim, "/f") || strings.HasPrefix(qTrim, `\f`) ||
		(len(clips) >= 3000 && (opts.Mode == config.SearchModeRegex || strings.HasPrefix(qTrim, "/r") || strings.HasPrefix(qTrim, `\r`)))

	if isHeavy && a.hwnd != 0 && qTrim != "" {
		a.searchingAsync = true
		a.layout()
		win32.InvalidateRect(a.hwnd, nil, false)
		query := a.searchQuery
		go func() {
			res := search.Execute(ctx, clips, query, opts, a.store.ReadFullText)
			if ctx.Err() != nil {
				return
			}
			a.asyncMu.Lock()
			a.asyncSeq = seq
			a.asyncResetSel = resetSelection
			a.asyncRes = res
			a.asyncMu.Unlock()
			win32.PostMessage(a.hwnd, wmSearchDone, uintptr(seq), 0)
		}()
		return
	}

	a.searchingAsync = false
	res := search.Execute(ctx, clips, a.searchQuery, opts, a.store.ReadFullText)
	a.applySearchResult(res, resetSelection)
}

func (a *App) applySearchResult(res search.QueryResult, resetSelection bool) {
	hadBanner := a.hasInlineBanner()
	a.results = res.Items
	a.totalClips = res.TotalClips
	a.compileErr = res.CompileErr
	if len(a.multiSel) > 0 {
		present := make(map[int64]struct{}, len(a.results))
		for i := range a.results {
			present[a.results[i].Clip.ID] = struct{}{}
		}
		for id := range a.multiSel {
			if _, ok := present[id]; !ok {
				delete(a.multiSel, id)
			}
		}
		if len(a.multiSel) <= 1 {
			clear(a.multiSel)
		}
	}
	if hadBanner != a.hasInlineBanner() {
		a.layout()
	}

	if resetSelection || a.selectedIdx >= len(a.results) {
		if len(a.results) > 0 {
			a.selectedIdx = 0
		} else {
			a.selectedIdx = -1
		}
		a.anchorIdx = a.selectedIdx
		a.scrollTop = 0
	} else if a.selectedIdx < 0 && len(a.results) > 0 {
		a.selectedIdx = 0
		a.anchorIdx = 0
	}

	a.ensureSelectedVisible()
	a.clampScroll()
	if a.hwnd != 0 {
		win32.InvalidateRect(a.hwnd, nil, false)
	}
}

func (a *App) visibleRowCount() int {
	rowH := a.rowHeight()
	if rowH <= 0 {
		return 1
	}
	n := int((a.listRect.Bottom - a.listRect.Top) / rowH)
	if n < 1 {
		return 1
	}
	return n
}

func (a *App) clampScroll() {
	page := a.visibleRowCount()
	maxScroll := len(a.results) - page
	if maxScroll < 0 {
		maxScroll = 0
	}
	if a.scrollTop > maxScroll {
		a.scrollTop = maxScroll
	}
	if a.scrollTop < 0 {
		a.scrollTop = 0
	}
}

func (a *App) ensureSelectedVisible() {
	if a.selectedIdx < 0 {
		return
	}
	page := a.visibleRowCount()
	if a.selectedIdx < a.scrollTop {
		a.scrollTop = a.selectedIdx
	} else if a.selectedIdx >= a.scrollTop+page {
		a.scrollTop = a.selectedIdx - page + 1
	}
	a.clampScroll()
}

func (a *App) clearSearchSelection() {
	if a.searchEdit == 0 {
		return
	}
	n := len([]rune(win32.GetWindowText(a.searchEdit)))
	pos := uintptr(n)
	win32.SendMessage(a.searchEdit, win32.EM_SETSEL, pos, pos)
}

func (a *App) isMultiSelected(id int64) bool {
	if len(a.multiSel) == 0 {
		return false
	}
	return a.multiSel[id]
}

func (a *App) clearMultiSel() {
	if len(a.multiSel) == 0 {
		return
	}
	hadBanner := a.hasInlineBanner()
	clear(a.multiSel)
	if hadBanner != a.hasInlineBanner() {
		a.layout()
	}
}

func (a *App) selectRange(fromIdx, toIdx int) {
	if len(a.results) == 0 {
		return
	}
	if fromIdx < 0 {
		fromIdx = toIdx
	}
	if fromIdx < 0 {
		fromIdx = 0
	}
	if toIdx < 0 {
		toIdx = 0
	}
	if fromIdx >= len(a.results) {
		fromIdx = len(a.results) - 1
	}
	if toIdx >= len(a.results) {
		toIdx = len(a.results) - 1
	}
	lo, hi := fromIdx, toIdx
	if lo > hi {
		lo, hi = hi, lo
	}
	hadBanner := a.hasInlineBanner()
	clear(a.multiSel)
	if hi > lo {
		for i := lo; i <= hi; i++ {
			a.multiSel[a.results[i].Clip.ID] = true
		}
	}
	a.selectedIdx = toIdx
	if hadBanner != a.hasInlineBanner() {
		a.layout()
	}
	a.ensureSelectedVisible()
	win32.InvalidateRect(a.hwnd, nil, false)
}

func (a *App) toggleMultiSelectRow(idx int) {
	if idx < 0 || idx >= len(a.results) {
		return
	}
	hadBanner := a.hasInlineBanner()
	if len(a.multiSel) == 0 && a.selectedIdx >= 0 && a.selectedIdx < len(a.results) && a.selectedIdx != idx {
		a.multiSel[a.results[a.selectedIdx].Clip.ID] = true
	}
	id := a.results[idx].Clip.ID
	if a.multiSel[id] {
		delete(a.multiSel, id)
	} else {
		a.multiSel[id] = true
	}
	if len(a.multiSel) <= 1 {
		clear(a.multiSel)
	}
	a.selectedIdx = idx
	a.anchorIdx = idx
	if hadBanner != a.hasInlineBanner() {
		a.layout()
	}
	win32.InvalidateRect(a.hwnd, nil, false)
}

func (a *App) selectedClips() []model.Clip {
	if len(a.multiSel) > 1 {
		out := make([]model.Clip, 0, len(a.multiSel))
		for i := range a.results {
			if a.multiSel[a.results[i].Clip.ID] {
				out = append(out, a.results[i].Clip)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if clip, ok := a.selectedClip(); ok {
		return []model.Clip{*clip}
	}
	return nil
}

func (a *App) buildMergedPlainText(clips []model.Clip) string {
	parts := make([]string, 0, len(clips))
	for i := range clips {
		c := clips[i]
		var txt string
		switch c.Kind {
		case model.KindFiles:
			if raw, err := a.store.ReadFormatBlob(&c, model.FormatHDROP); err == nil {
				if paths, pErr := clipboard.ParseHDROP(raw); pErr == nil && len(paths) > 0 {
					txt = strings.Join(paths, "\r\n")
				}
			}
			if txt == "" {
				txt, _ = a.store.ReadFullText(&c)
			}
		case model.KindImage:
			if c.QuickPasteTag != "" {
				txt = c.QuickPasteTag
			} else {
				txt = c.Description
			}
		default:
			txt, _ = a.store.ReadFullText(&c)
		}
		parts = append(parts, txt)
	}
	return strings.Join(parts, "\r\n")
}

func (a *App) moveSelection(delta int) {
	if len(a.results) == 0 {
		return
	}
	a.closeHoverTooltip()
	a.clearMultiSel()
	if a.selectedIdx < 0 {
		a.selectedIdx = 0
	} else {
		a.selectedIdx += delta
	}
	if a.selectedIdx < 0 {
		a.selectedIdx = 0
	}
	if a.selectedIdx >= len(a.results) {
		a.selectedIdx = len(a.results) - 1
	}
	a.anchorIdx = a.selectedIdx
	a.clearSearchSelection()
	a.ensureSelectedVisible()
	win32.InvalidateRect(a.hwnd, nil, false)
}

func (a *App) extendSelection(delta int) {
	if len(a.results) == 0 {
		return
	}
	a.closeHoverTooltip()
	if a.anchorIdx < 0 {
		a.anchorIdx = max(0, a.selectedIdx)
	}
	next := a.selectedIdx + delta
	if next < 0 {
		next = 0
	}
	if next >= len(a.results) {
		next = len(a.results) - 1
	}
	a.clearSearchSelection()
	a.selectRange(a.anchorIdx, next)
}

func (a *App) selectedClip() (*model.Clip, bool) {
	if a.selectedIdx < 0 || a.selectedIdx >= len(a.results) {
		return nil, false
	}
	c := a.results[a.selectedIdx].Clip
	return &c, true
}

func (a *App) pasteClip(clip *model.Clip, plainTextOnly bool) {
	if clip == nil {
		return
	}
	if !a.stayOpen {
		a.hidePopup()
	}

	if err := clipboard.Restore(a.hwnd, a.store, clip, plainTextOnly); err != nil {
		a.tray.ShowBalloon("cp-self 粘贴失败", err.Error(), true)
		return
	}
	_ = a.store.MarkPasted(clip.ID, a.cfg.Paste.UpdateTimestampOnPaste)
	a.refreshResults(false)

	target := a.tracker.Target()
	if target.TopHWND != 0 {
		a.tracker.Restore(a.cfg.Paste.RestoreFocusTimeoutMS)
		time.Sleep(25 * time.Millisecond)
		keys := a.cfg.PasteKeysForProcess(target.ProcessName)
		_ = paste.SendKeyCombo(keys)
	}
}

func (a *App) pasteSelection(plainTextOnly bool) {
	clips := a.selectedClips()
	if len(clips) == 0 {
		return
	}
	if len(clips) == 1 {
		a.pasteClip(&clips[0], plainTextOnly)
		return
	}
	merged := a.buildMergedPlainText(clips)
	a.clearMultiSel()
	if !a.stayOpen {
		a.hidePopup()
	}
	if err := clipboard.WritePlainText(a.hwnd, merged); err != nil {
		a.tray.ShowBalloon("cp-self 合并粘贴失败", err.Error(), true)
		return
	}
	for i := range clips {
		_ = a.store.MarkPasted(clips[i].ID, a.cfg.Paste.UpdateTimestampOnPaste)
	}
	a.refreshResults(false)
	target := a.tracker.Target()
	if target.TopHWND != 0 {
		a.tracker.Restore(a.cfg.Paste.RestoreFocusTimeoutMS)
		time.Sleep(25 * time.Millisecond)
		keys := a.cfg.PasteKeysForProcess(target.ProcessName)
		_ = paste.SendKeyCombo(keys)
	}
}

func (a *App) pasteTransformed(clip *model.Clip, kind textxform.Kind) {
	if clip == nil {
		return
	}
	raw := a.buildMergedPlainText([]model.Clip{*clip})
	out, err := textxform.Apply(kind, raw)
	if err != nil {
		a.showBriefNotice(err.Error())
		return
	}
	if !a.stayOpen {
		a.hidePopup()
	}
	if err := clipboard.WritePlainText(a.hwnd, out); err != nil {
		a.tray.ShowBalloon("cp-self 粘贴失败", err.Error(), true)
		return
	}
	_ = a.store.MarkPasted(clip.ID, a.cfg.Paste.UpdateTimestampOnPaste)
	a.refreshResults(false)

	target := a.tracker.Target()
	if target.TopHWND != 0 {
		a.tracker.Restore(a.cfg.Paste.RestoreFocusTimeoutMS)
		time.Sleep(25 * time.Millisecond)
		keys := a.cfg.PasteKeysForProcess(target.ProcessName)
		_ = paste.SendKeyCombo(keys)
	} else if a.stayOpen {
		a.showBriefNotice("已复制转换结果: " + kind.Label())
	}
}

func (a *App) copySelectedToClipboard(plainTextOnly bool) {
	clips := a.selectedClips()
	if len(clips) == 0 {
		return
	}
	if len(clips) > 1 {
		merged := a.buildMergedPlainText(clips)
		if err := clipboard.WritePlainText(a.hwnd, merged); err != nil {
			a.tray.ShowBalloon("cp-self 合并复制失败", err.Error(), true)
			return
		}
		n := len(clips)
		a.clearMultiSel()
		if !a.stayOpen {
			a.hidePopup()
			return
		}
		a.showBriefNotice(fmt.Sprintf("已合并复制 %d 条到剪切板", n))
		return
	}
	clip := &clips[0]
	if err := clipboard.Restore(a.hwnd, a.store, clip, plainTextOnly); err != nil {
		a.tray.ShowBalloon("cp-self 复制失败", err.Error(), true)
		return
	}
	if !a.stayOpen {
		a.hidePopup()
		return
	}
	if plainTextOnly {
		a.showBriefNotice("已复制纯文本到剪切板")
	} else {
		a.showBriefNotice("已复制到剪切板")
	}
}

func (a *App) showBriefNotice(msg string) {
	a.noticeText = msg
	a.layout()
	win32.InvalidateRect(a.hwnd, nil, false)
	win32.SetTimer(a.hwnd, timerNoticeClear, 1200)
}

func (a *App) pasteIndex(idx int, plainTextOnly bool) {
	if idx < 0 || idx >= len(a.results) {
		return
	}
	c := a.results[idx].Clip
	a.pasteClip(&c, plainTextOnly)
}

func (a *App) pasteLatestPlainGlobal() {
	a.tracker.Capture()
	clips := a.store.Snapshot()
	if len(clips) == 0 {
		return
	}
	c := clips[0]
	a.pasteClip(&c, true)
}

func (a *App) cycleKindFilter() {
	if a.pinnedOnly {
		a.pinnedOnly = false
		a.kindFilter = 0
	} else {
		switch a.kindFilter {
		case 0:
			a.kindFilter = model.KindText
		case model.KindText:
			a.kindFilter = model.KindImage
		case model.KindImage:
			a.kindFilter = model.KindFiles
		default:
			a.kindFilter = 0
			a.pinnedOnly = true
		}
	}
	a.layout()
	a.refreshResults(true)
}

func (a *App) cycleSearchMode() {
	switch a.searchMode {
	case config.SearchModeWildcard:
		a.searchMode = config.SearchModeContains
	case config.SearchModeContains:
		a.searchMode = config.SearchModeRegex
	default:
		a.searchMode = config.SearchModeWildcard
	}
	a.layout()
	a.refreshResults(true)
}

func (a *App) toggleTheme() {
	if a.cfg.UI.Theme == config.ThemeDark {
		a.cfg.UI.Theme = config.ThemeLight
	} else {
		a.cfg.UI.Theme = config.ThemeDark
	}
	a.applyTheme(a.cfg.UI.Theme)
	_ = config.Save(a.configPath, a.cfg)
}

func (a *App) applyTheme(mode config.ThemeMode) {
	dpi := win32.GetDpiForWindow(a.hwnd)
	old := a.theme
	a.theme = NewTheme(mode, dpi)
	if old != nil {
		old.Destroy()
	}
	if a.searchEdit != 0 {
		win32.SendMessage(a.searchEdit, win32.WM_SETFONT, a.theme.FontUI, 1)
	}
	a.layout()
	win32.InvalidateRect(a.hwnd, nil, true)
}

func (a *App) toggleSelectedPin() {
	clip, ok := a.selectedClip()
	if !ok {
		return
	}
	_ = a.store.SetPinned(clip.ID, !clip.Pinned)
	a.refreshResults(false)
}

func (a *App) deleteSelected() {
	clips := a.selectedClips()
	if len(clips) == 0 {
		return
	}
	ids := make([]int64, len(clips))
	for i := range clips {
		ids[i] = clips[i].ID
	}
	deleted, err := a.store.DeleteBatch(ids)
	if err != nil || len(deleted) == 0 {
		return
	}
	a.undoStack = append(a.undoStack, deleted)
	if len(a.undoStack) > 20 {
		a.undoStack = a.undoStack[len(a.undoStack)-20:]
	}
	a.clearMultiSel()
	a.refreshResults(false)
	if len(deleted) == 1 {
		a.showBriefNotice("已删除 1 条，按 Ctrl+Z 可撤销")
	} else {
		a.showBriefNotice(fmt.Sprintf("已批量删除 %d 条，按 Ctrl+Z 可撤销", len(deleted)))
	}
}

func (a *App) undoLastDelete() bool {
	if len(a.undoStack) == 0 {
		return false
	}
	batch := a.undoStack[len(a.undoStack)-1]
	a.undoStack = a.undoStack[:len(a.undoStack)-1]
	restored, err := a.store.Restore(batch)
	if err != nil || restored == 0 {
		return false
	}
	a.refreshResults(false)
	if len(batch) > 0 {
		for i := range a.results {
			if a.results[i].Clip.ID == batch[0].ID {
				a.selectedIdx = i
				a.anchorIdx = i
				a.ensureSelectedVisible()
				break
			}
		}
	}
	a.showBriefNotice(fmt.Sprintf("已撤销删除，恢复 %d 条记录", restored))
	return true
}

func (a *App) togglePauseMonitoring() {
	if a.listener == nil {
		return
	}
	if a.listener.IsPaused() {
		a.resumeMonitoring(false)
		return
	}
	a.pauseUntil = time.Time{}
	win32.KillTimer(a.hwnd, timerPauseResume)
	a.listener.SetPaused(true)
	a.tray.UpdateTooltip(a.trayTooltip())
	a.showBriefNotice("已暂停剪切板监听")
}

func (a *App) pauseMonitoringFor(d time.Duration) {
	if a.listener == nil {
		return
	}
	a.listener.SetPaused(true)
	a.pauseUntil = time.Now().Add(d)
	win32.SetTimer(a.hwnd, timerPauseResume, uint32(d.Milliseconds()))
	a.tray.UpdateTooltip(a.trayTooltip())
	msg := fmt.Sprintf("已暂停监听 %d 分钟，将于 %s 自动恢复", int(d.Minutes()), a.pauseUntil.Format("15:04"))
	if win32.IsWindowVisible(a.hwnd) {
		a.showBriefNotice(msg)
	} else {
		a.tray.ShowBalloon("cp-self 临时暂停监听", msg, false)
	}
}

func (a *App) resumeMonitoring(auto bool) {
	if a.listener == nil {
		return
	}
	win32.KillTimer(a.hwnd, timerPauseResume)
	a.pauseUntil = time.Time{}
	a.listener.SetPaused(false)
	a.tray.UpdateTooltip(a.trayTooltip())
	if auto {
		a.tray.ShowBalloon("cp-self 已恢复监听", "定时暂停结束，已自动恢复剪切板历史记录。", false)
	} else if win32.IsWindowVisible(a.hwnd) {
		a.showBriefNotice("已恢复剪切板监听")
	}
}

func (a *App) saveSelectedImagePNG() {
	clip, ok := a.selectedClip()
	if !ok || clip.Kind != model.KindImage {
		return
	}
	a.saveImageClipPNG(clip)
}

func (a *App) saveImageClipPNG(clip *model.Clip) {
	if clip == nil || clip.Kind != model.KindImage {
		return
	}
	pngData, err := a.store.ReadFormatBlob(clip, model.FormatPNG)
	if err != nil {
		win32.MessageBox(a.hwnd, "读取图片数据失败: "+err.Error(), "cp-self", win32.MB_OK|win32.MB_ICONERROR)
		return
	}
	defName := fmt.Sprintf("cp-self-%s.png", time.UnixMilli(clip.CreatedAt).Format("20060102-150405"))
	a.inModal = true
	dstPath, chosen := win32.ShowSavePNGDialog(a.hwnd, defName)
	a.inModal = false
	if !chosen || strings.TrimSpace(dstPath) == "" {
		return
	}
	if !strings.HasSuffix(strings.ToLower(dstPath), ".png") {
		dstPath += ".png"
	}
	if err := os.WriteFile(dstPath, pngData, 0o644); err != nil {
		win32.MessageBox(a.hwnd, "保存 PNG 失败: "+err.Error(), "cp-self", win32.MB_OK|win32.MB_ICONERROR)
		return
	}
	a.tray.ShowBalloon("cp-self 图片已保存", filepath.Base(dstPath), false)
}

func (a *App) showMoreMenu() {
	hMenu := win32.CreatePopupMenu()
	defer win32.DestroyMenu(hMenu)

	chk := func(on bool) uint32 {
		if on {
			return win32.MF_STRING | win32.MF_CHECKED
		}
		return win32.MF_STRING
	}

	win32.AppendMenu(hMenu, chk(a.kindFilter == 0 && !a.pinnedOnly), moreKindAll, fmt.Sprintf("显示全部 (%d)", a.totalClips))
	win32.AppendMenu(hMenu, chk(a.kindFilter == model.KindText && !a.pinnedOnly), moreKindTxt, "仅看文本 (/txt)")
	win32.AppendMenu(hMenu, chk(a.kindFilter == model.KindImage && !a.pinnedOnly), moreKindImg, "仅看图片 (/img)")
	win32.AppendMenu(hMenu, chk(a.kindFilter == model.KindFiles && !a.pinnedOnly), moreKindFile, "仅看文件 (/file)")
	win32.AppendMenu(hMenu, chk(a.pinnedOnly), moreKindPin, "仅看置顶 (/pin)")
	win32.AppendMenu(hMenu, win32.MF_SEPARATOR, 0, "")

	win32.AppendMenu(hMenu, chk(a.searchMode == config.SearchModeWildcard), moreModeWC, "通配符布尔搜索 (*)")
	win32.AppendMenu(hMenu, chk(a.searchMode == config.SearchModeContains), moreModeSub, "纯子串包含搜索 (Ab)")
	win32.AppendMenu(hMenu, chk(a.searchMode == config.SearchModeRegex), moreModeRe, "正则表达式搜索 (.*) \tCtrl+R")
	win32.AppendMenu(hMenu, chk(a.caseSensitive), moreCase, "区分大小写 (Aa)")
	win32.AppendMenu(hMenu, win32.MF_SEPARATOR, 0, "")

	win32.AppendMenu(hMenu, win32.MF_STRING, moreSettings, "热键与设置...\tCtrl+,")
	importFlags := uint32(win32.MF_STRING)
	if a.importing {
		importFlags |= win32.MF_GRAYED
	}
	win32.AppendMenu(hMenu, importFlags, moreImportDB, "导入 SQLite 历史库 (.db)...")
	themeLabel := "切换为深色主题"
	if a.theme.Mode == config.ThemeDark {
		themeLabel = "切换为浅色主题"
	}
	win32.AppendMenu(hMenu, win32.MF_STRING, moreTheme, themeLabel)
	pauseLabel := "暂停剪切板监听"
	if a.listener != nil && a.listener.IsPaused() {
		pauseLabel = "恢复剪切板监听"
	}
	win32.AppendMenu(hMenu, chk(a.listener != nil && a.listener.IsPaused()), morePause, pauseLabel)
	win32.AppendMenu(hMenu, win32.MF_STRING, morePause5m, "临时暂停监听 5 分钟 (自动恢复)")
	win32.AppendMenu(hMenu, win32.MF_STRING, moreDataDir, "打开便携数据目录")
	win32.AppendMenu(hMenu, win32.MF_SEPARATOR, 0, "")
	win32.AppendMenu(hMenu, win32.MF_STRING, moreExit, "退出 cp-self")

	pt := win32.GetCursorPos()
	a.inModal = true
	cmd := win32.TrackPopupMenu(hMenu, win32.TPM_LEFTALIGN|win32.TPM_RIGHTBUTTON|win32.TPM_RETURNCMD, pt.X, pt.Y, a.hwnd)
	a.inModal = false

	switch cmd {
	case moreKindAll:
		a.kindFilter = 0
		a.pinnedOnly = false
		a.layout()
		a.refreshResults(true)
	case moreKindTxt:
		a.kindFilter = model.KindText
		a.pinnedOnly = false
		a.layout()
		a.refreshResults(true)
	case moreKindImg:
		a.kindFilter = model.KindImage
		a.pinnedOnly = false
		a.layout()
		a.refreshResults(true)
	case moreKindFile:
		a.kindFilter = model.KindFiles
		a.pinnedOnly = false
		a.layout()
		a.refreshResults(true)
	case moreKindPin:
		a.pinnedOnly = !a.pinnedOnly
		if a.pinnedOnly {
			a.kindFilter = 0
		}
		a.layout()
		a.refreshResults(true)
	case moreModeWC:
		a.searchMode = config.SearchModeWildcard
		a.layout()
		a.refreshResults(true)
	case moreModeSub:
		a.searchMode = config.SearchModeContains
		a.layout()
		a.refreshResults(true)
	case moreModeRe:
		a.searchMode = config.SearchModeRegex
		a.layout()
		a.refreshResults(true)
	case moreCase:
		a.caseSensitive = !a.caseSensitive
		a.refreshResults(true)
	case moreSettings:
		a.openSettingsDialog()
	case moreImportDB:
		a.startImportDBDialog()
	case moreTheme:
		a.toggleTheme()
	case morePause:
		a.togglePauseMonitoring()
	case morePause5m:
		a.pauseMonitoringFor(5 * time.Minute)
	case moreDataDir:
		win32.ShellOpenFolder(a.dataDir)
	case moreExit:
		win32.PostQuitMessage(0)
	}
}

func (a *App) showListContextMenu(screenX, screenY int32) {
	a.closeHoverTooltip()
	sel := a.selectedClips()
	if len(sel) == 0 {
		return
	}
	hMenu := win32.CreatePopupMenu()
	defer win32.DestroyMenu(hMenu)

	if len(sel) > 1 {
		win32.AppendMenu(hMenu, win32.MF_STRING, ctxPaste, fmt.Sprintf("合并粘贴 %d 条\tEnter", len(sel)))
		win32.AppendMenu(hMenu, win32.MF_STRING, ctxCopy, fmt.Sprintf("合并复制 %d 条\tCtrl+C", len(sel)))
		win32.AppendMenu(hMenu, win32.MF_SEPARATOR, 0, "")
		win32.AppendMenu(hMenu, win32.MF_STRING, ctxDelete, fmt.Sprintf("批量删除 %d 条\tCtrl+Del", len(sel)))
		win32.AppendMenu(hMenu, win32.MF_STRING, ctxClearMultiSel, "取消多选\tEsc")

		a.inModal = true
		cmd := win32.TrackPopupMenu(hMenu, win32.TPM_LEFTALIGN|win32.TPM_RIGHTBUTTON|win32.TPM_RETURNCMD, screenX, screenY, a.hwnd)
		a.inModal = false
		switch cmd {
		case ctxPaste:
			a.pasteSelection(true)
		case ctxCopy:
			a.copySelectedToClipboard(true)
		case ctxDelete:
			a.deleteSelected()
		case ctxClearMultiSel:
			a.clearMultiSel()
			win32.InvalidateRect(a.hwnd, nil, false)
		}
		return
	}

	clip := &sel[0]
	win32.AppendMenu(hMenu, win32.MF_STRING, ctxPaste, "粘贴\tEnter")
	win32.AppendMenu(hMenu, win32.MF_STRING, ctxPastePlain, "纯文本粘贴\tShift+Enter")
	win32.AppendMenu(hMenu, win32.MF_STRING, ctxCopy, "复制到剪切板\tCtrl+C")
	win32.AppendMenu(hMenu, win32.MF_STRING, ctxCopyPlain, "仅复制纯文本\tCtrl+Shift+C")

	var xformMenu uintptr
	if clip.Kind == model.KindText || clip.Kind == model.KindFiles {
		xformMenu = win32.CreatePopupMenu()
		for _, k := range []textxform.Kind{
			textxform.KindTrim,
			textxform.KindSingleLine,
			textxform.KindUpper,
			textxform.KindLower,
			textxform.KindJSONPretty,
			textxform.KindJSONMinify,
			textxform.KindURLDecode,
			textxform.KindExtractLinks,
		} {
			win32.AppendMenu(xformMenu, win32.MF_STRING, uintptr(ctxXformBase+uint32(k)), k.Label())
		}
		win32.AppendMenu(hMenu, win32.MF_POPUP, xformMenu, "转换后粘贴")
	}

	win32.AppendMenu(hMenu, win32.MF_STRING, ctxPreview, "预览大图 / 全文\tF3")
	win32.AppendMenu(hMenu, win32.MF_SEPARATOR, 0, "")

	pinLabel := "置顶条目\tCtrl+P"
	if clip.Pinned {
		pinLabel = "取消置顶\tCtrl+P"
	}
	win32.AppendMenu(hMenu, win32.MF_STRING, ctxTogglePin, pinLabel)
	win32.AppendMenu(hMenu, win32.MF_STRING, ctxEdit, "编辑内容 / 备注标签\tCtrl+E")
	if clip.Kind == model.KindImage {
		win32.AppendMenu(hMenu, win32.MF_STRING, ctxSavePNG, "图片另存为 PNG...\tCtrl+S")
	}
	win32.AppendMenu(hMenu, win32.MF_SEPARATOR, 0, "")
	win32.AppendMenu(hMenu, win32.MF_STRING, ctxDelete, "删除条目\tCtrl+Del")
	win32.AppendMenu(hMenu, win32.MF_STRING, ctxClearFilters, "清除筛选条件")

	a.inModal = true
	cmd := win32.TrackPopupMenu(hMenu, win32.TPM_LEFTALIGN|win32.TPM_RIGHTBUTTON|win32.TPM_RETURNCMD, screenX, screenY, a.hwnd)
	a.inModal = false

	if cmd > ctxXformBase && cmd <= ctxXformBase+uint32(textxform.KindExtractLinks) {
		a.pasteTransformed(clip, textxform.Kind(cmd-ctxXformBase))
		return
	}

	switch cmd {
	case ctxPaste:
		a.pasteClip(clip, false)
	case ctxPastePlain:
		a.pasteClip(clip, true)
	case ctxCopy:
		a.copySelectedToClipboard(false)
	case ctxCopyPlain:
		a.copySelectedToClipboard(true)
	case ctxPreview:
		a.openPreview(clip)
	case ctxTogglePin:
		a.toggleSelectedPin()
	case ctxEdit:
		a.openEditorDialog(clip)
	case ctxSavePNG:
		a.saveImageClipPNG(clip)
	case ctxDelete:
		a.deleteSelected()
	case ctxClearFilters:
		a.clearSearchAndFilters()
	}
}

func (a *App) showTrayMenu() {
	hMenu := win32.CreatePopupMenu()
	defer win32.DestroyMenu(hMenu)

	win32.AppendMenu(hMenu, win32.MF_STRING, trayMenuOpen, fmt.Sprintf("打开 cp-self (%s)", a.cfg.Hotkeys.ToggleWindow))
	win32.AppendMenu(hMenu, win32.MF_STRING, trayMenuSettings, "热键与设置...")
	importFlags := uint32(win32.MF_STRING)
	importLabel := "导入 SQLite 历史库 (.db)..."
	if a.importing {
		importFlags |= win32.MF_GRAYED
		importLabel = "正在后台导入历史库..."
	}
	win32.AppendMenu(hMenu, importFlags, trayMenuImportDB, importLabel)
	win32.AppendMenu(hMenu, win32.MF_SEPARATOR, 0, "")
	pauseFlags := uint32(win32.MF_STRING)
	pauseText := "暂停剪切板监听"
	if a.listener != nil && a.listener.IsPaused() {
		pauseFlags |= win32.MF_CHECKED
		pauseText = "恢复剪切板监听"
	}
	win32.AppendMenu(hMenu, pauseFlags, trayMenuPause, pauseText)
	win32.AppendMenu(hMenu, win32.MF_STRING, trayMenuPause5m, "临时暂停监听 5 分钟 (自动恢复)")
	themeText := "切换为深色主题"
	if a.theme.Mode == config.ThemeDark {
		themeText = "切换为浅色主题"
	}
	win32.AppendMenu(hMenu, win32.MF_STRING, trayMenuTheme, themeText)
	win32.AppendMenu(hMenu, win32.MF_STRING, trayMenuDataDir, "打开便携数据目录 (cp-self-data)")
	win32.AppendMenu(hMenu, win32.MF_SEPARATOR, 0, "")
	win32.AppendMenu(hMenu, win32.MF_STRING, trayMenuExit, "退出 cp-self")

	pt := win32.GetCursorPos()
	win32.SetForegroundWindow(a.hwnd)
	a.inModal = true
	cmd := win32.TrackPopupMenu(hMenu, win32.TPM_LEFTALIGN|win32.TPM_RIGHTBUTTON|win32.TPM_RETURNCMD, pt.X, pt.Y, a.hwnd)
	a.inModal = false

	switch cmd {
	case trayMenuOpen:
		a.showPopup(0)
	case trayMenuSettings:
		a.openSettingsDialog()
	case trayMenuImportDB:
		a.startImportDBDialog()
	case trayMenuPause:
		a.togglePauseMonitoring()
	case trayMenuPause5m:
		a.pauseMonitoringFor(5 * time.Minute)
	case trayMenuTheme:
		a.toggleTheme()
	case trayMenuDataDir:
		win32.ShellOpenFolder(a.dataDir)
	case trayMenuExit:
		win32.PostQuitMessage(0)
	}
}

func (a *App) clearSearchAndFilters() {
	a.kindFilter = 0
	a.pinnedOnly = false
	a.searchQuery = ""
	a.clearMultiSel()
	if a.searchEdit != 0 {
		win32.SetWindowText(a.searchEdit, "")
	}
	a.layout()
	a.refreshResults(true)
}

func (a *App) startImportDBDialog() {
	if a.importing {
		return
	}
	a.inModal = true
	dbPath, ok := win32.ShowOpenDBDialog(a.hwnd)
	a.inModal = false
	if !ok || strings.TrimSpace(dbPath) == "" {
		return
	}

	a.importing = true
	a.importMu.Lock()
	a.importProgress = fmt.Sprintf("正在导入 %s ...", filepath.Base(dbPath))
	a.importMu.Unlock()
	a.layout()
	win32.InvalidateRect(a.hwnd, nil, false)
	a.tray.ShowBalloon("cp-self 开始导入历史库", fmt.Sprintf("正在后台流式导入 %s，进度将在窗口底栏实时显示。", filepath.Base(dbPath)), false)

	go func(path string) {
		var lastPost time.Time
		progressFn := func(stage string, done, total int) {
			now := time.Now()
			if done < total && now.Sub(lastPost) < 120*time.Millisecond {
				return
			}
			lastPost = now
			var txt string
			if total > 0 {
				txt = fmt.Sprintf("正在导入 (%s): %d / %d", stage, done, total)
			} else {
				txt = fmt.Sprintf("正在导入 (%s): %d 条...", stage, done)
			}
			a.importMu.Lock()
			a.importProgress = txt
			a.importMu.Unlock()
			win32.PostMessage(a.hwnd, wmImportProgress, 0, 0)
		}

		stats, err := importer.ImportSQLiteHistory(context.Background(), path, a.store, progressFn)
		a.importMu.Lock()
		a.importProgress = ""
		a.importMu.Unlock()
		if err != nil {
			a.importErr = err
			a.importResult = ""
		} else {
			a.importErr = nil
			a.importResult = fmt.Sprintf(
				"历史库导入完成 (%s)\n\n读取主表记录: %d 条\n成功导入: %d 条\n自动去重跳过: %d 条\n跳过分组记录: %d 条\n转换图片(PNG+缩略图): %d 张\n耗时: %v",
				filepath.Base(path),
				stats.TotalMainRows,
				stats.Imported,
				stats.DuplicatesSkipped,
				stats.GroupsSkipped,
				stats.ImagesConverted,
				stats.Duration.Round(time.Millisecond),
			)
		}
		win32.PostMessage(a.hwnd, wmImportDone, 0, 0)
	}(dbPath)
}

func (a *App) paintMain(hwnd uintptr) {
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

	// 1. Main compact zebra-striped virtual list
	a.paintList(memDC, a.listRect)

	// 2. Optional inline error / searching banner right above bottom search bar
	if a.errorRect.Bottom > a.errorRect.Top {
		a.paintErrorBanner(memDC)
	}

	// 3. Minimal integrated bottom search bar
	a.paintBottomBar(memDC)

	// 4. Right slim vertical sidebar (close, pin, vertical cp-self label)
	a.paintSidebar(memDC)

	// 5. Crisp 1px outer frame around the frameless window
	win32.FrameRect(memDC, &cr, t.BrBorder)

	win32.BitBlt(hdc, 0, 0, w, h, memDC, 0, 0, win32.SRCCOPY)
}

func (a *App) paintErrorBanner(hdc uintptr) {
	t := a.theme
	rc := a.errorRect
	win32.FillRect(hdc, &rc, t.BrBgSurface)
	oldPen := win32.SelectObject(hdc, t.PenSubtle)
	win32.DrawLine(hdc, rc.Left, rc.Top, rc.Right, rc.Top)
	win32.SelectObject(hdc, oldPen)

	win32.SetBkMode(hdc, win32.TRANSPARENT)
	win32.SelectObject(hdc, t.FontSmall)
	textRc := win32.RECT{Left: rc.Left + t.Scale(8), Top: rc.Top, Right: rc.Right - t.Scale(8), Bottom: rc.Bottom}
	a.importMu.Lock()
	impProg := a.importProgress
	a.importMu.Unlock()

	if a.compileErr != nil {
		win32.SetTextColor(hdc, t.TextError)
		win32.DrawText(hdc, a.compileErr.Error(), &textRc, win32.DT_LEFT|win32.DT_VCENTER|win32.DT_SINGLELINE|win32.DT_END_ELLIPSIS|win32.DT_NOPREFIX)
	} else if impProg != "" {
		win32.SetTextColor(hdc, t.Accent)
		win32.DrawText(hdc, impProg, &textRc, win32.DT_LEFT|win32.DT_VCENTER|win32.DT_SINGLELINE|win32.DT_END_ELLIPSIS|win32.DT_NOPREFIX)
	} else if a.noticeText != "" {
		win32.SetTextColor(hdc, t.Accent)
		win32.DrawText(hdc, a.noticeText, &textRc, win32.DT_LEFT|win32.DT_VCENTER|win32.DT_SINGLELINE|win32.DT_END_ELLIPSIS|win32.DT_NOPREFIX)
	} else if len(a.multiSel) > 1 {
		win32.SetTextColor(hdc, t.Accent)
		msg := fmt.Sprintf("已多选 %d 条 · Enter 合并粘贴 · Ctrl+C 合并复制 · Ctrl+Del 批量删除 · Esc 取消", len(a.multiSel))
		win32.DrawText(hdc, msg, &textRc, win32.DT_LEFT|win32.DT_VCENTER|win32.DT_SINGLELINE|win32.DT_END_ELLIPSIS|win32.DT_NOPREFIX)
	} else if a.searchingAsync {
		win32.SetTextColor(hdc, t.TextMuted)
		win32.DrawText(hdc, "正在后台深度检索...", &textRc, win32.DT_LEFT|win32.DT_VCENTER|win32.DT_SINGLELINE|win32.DT_NOPREFIX)
	}
}

func (a *App) paintBottomBar(hdc uintptr) {
	t := a.theme
	rc := a.bottomBarRect
	win32.FillRect(hdc, &rc, t.BrBgSurface)
	oldPen := win32.SelectObject(hdc, t.PenSubtle)
	win32.DrawLine(hdc, rc.Left, rc.Top, rc.Right, rc.Top)
	win32.SelectObject(hdc, oldPen)

	win32.SetBkMode(hdc, win32.TRANSPARENT)
	win32.SelectObject(hdc, t.FontSmall)

	for _, btn := range a.buttons {
		if btn.id == "close" || btn.id == "stay_open" {
			continue
		}
		active := a.isButtonActive(btn.id)
		hovered := btn.id == a.hoverBtnID
		brc := btn.rect
		fg := t.TextMuted
		if active {
			win32.FillRect(hdc, &brc, t.BrRowSel)
			fg = t.Accent
		} else if hovered {
			win32.FillRect(hdc, &brc, t.BrRowHover)
			fg = t.TextPrimary
		}
		win32.SetTextColor(hdc, fg)
		win32.DrawText(hdc, btn.label, &brc, win32.DT_CENTER|win32.DT_VCENTER|win32.DT_SINGLELINE|win32.DT_NOPREFIX)
	}
}

func (a *App) paintSidebar(hdc uintptr) {
	t := a.theme
	rc := a.sidebarRect
	win32.FillRect(hdc, &rc, t.BrBgSidebar)
	oldPen := win32.SelectObject(hdc, t.PenSubtle)
	win32.DrawLine(hdc, rc.Left, rc.Top, rc.Left, rc.Bottom)
	win32.SelectObject(hdc, oldPen)

	win32.SetBkMode(hdc, win32.TRANSPARENT)
	win32.SelectObject(hdc, t.FontUI)

	for _, btn := range a.buttons {
		if btn.id != "close" && btn.id != "stay_open" {
			continue
		}
		brc := btn.rect
		hovered := btn.id == a.hoverBtnID
		fg := t.TextMuted
		if btn.id == "close" && hovered {
			win32.FillRect(hdc, &brc, t.BrCloseHover)
			fg = t.TextAccent
		} else if btn.id == "stay_open" && a.stayOpen {
			win32.FillRect(hdc, &brc, t.BrRowSel)
			fg = t.Accent
		} else if hovered {
			win32.FillRect(hdc, &brc, t.BrRowHover)
			fg = t.TextPrimary
		}
		win32.SetTextColor(hdc, fg)
		win32.DrawText(hdc, btn.label, &brc, win32.DT_CENTER|win32.DT_VCENTER|win32.DT_SINGLELINE|win32.DT_NOPREFIX)
	}

	// Vertical subtle brand label ("cp-self") in the draggable right sidebar
	if a.dragAreaRect.Bottom-a.dragAreaRect.Top > t.Scale(80) {
		win32.SelectObject(hdc, t.FontVert)
		win32.SetTextColor(hdc, t.TextIndex)
		// 2700 tenths-deg rotates text 90° clockwise; draw centered horizontally in sidebar
		tx := a.dragAreaRect.Right - t.Scale(4)
		ty := a.dragAreaRect.Top + t.Scale(14)
		win32.TextOut(hdc, tx, ty, "cp-self")
	}
}

func (a *App) isButtonActive(id string) bool {
	switch id {
	case "kind_cycle":
		return a.kindFilter != 0 || a.pinnedOnly
	case "mode":
		return a.searchMode == config.SearchModeRegex
	case "case":
		return a.caseSensitive
	case "stay_open":
		return a.stayOpen
	default:
		return false
	}
}

func (a *App) handleButtonClick(id string) {
	switch id {
	case "close":
		a.hidePopup()
		return
	case "stay_open":
		a.stayOpen = !a.stayOpen
		win32.InvalidateRect(a.hwnd, &a.sidebarRect, false)
	case "kind_cycle":
		a.cycleKindFilter()
	case "mode":
		a.cycleSearchMode()
	case "case":
		a.caseSensitive = !a.caseSensitive
		a.refreshResults(true)
	case "more":
		a.showMoreMenu()
	}
	if a.searchEdit != 0 && !a.inModal && win32.IsWindowVisible(a.hwnd) {
		win32.SetFocus(a.searchEdit)
	}
}

func (a *App) hitTestButton(x, y int32) string {
	for _, btn := range a.buttons {
		if x >= btn.rect.Left && x < btn.rect.Right && y >= btn.rect.Top && y < btn.rect.Bottom {
			return btn.id
		}
	}
	return ""
}

func (a *App) scrollToThumbY(y int32) {
	hitRc, thumbRc, maxScroll, ok := a.scrollbarGeometry(a.listRect)
	if !ok || maxScroll <= 0 {
		return
	}
	thumbH := thumbRc.Bottom - thumbRc.Top
	avail := (hitRc.Bottom - hitRc.Top) - thumbH
	if avail <= 0 {
		return
	}
	top := y - a.sbDragOffsetY
	if top < hitRc.Top {
		top = hitRc.Top
	}
	if top > hitRc.Top+avail {
		top = hitRc.Top + avail
	}
	newScroll := int(int64(top-hitRc.Top)*int64(maxScroll)+int64(avail/2)) / int(avail)
	if newScroll != a.scrollTop {
		a.scrollTop = newScroll
		a.clampScroll()
		win32.InvalidateRect(a.hwnd, nil, false)
	}
}

func (a *App) hitTestScrollbar(x, y int32) (onBar, onThumb bool, thumbRc win32.RECT) {
	hitRc, tRc, _, ok := a.scrollbarGeometry(a.listRect)
	if !ok {
		return false, false, win32.RECT{}
	}
	if x >= hitRc.Left && x <= hitRc.Right && y >= hitRc.Top && y <= hitRc.Bottom {
		return true, y >= tRc.Top && y <= tRc.Bottom, tRc
	}
	return false, false, win32.RECT{}
}

func (a *App) hitTestRow(x, y int32) int {
	if onBar, _, _ := a.hitTestScrollbar(x, y); onBar {
		return -1
	}
	if y < a.listRect.Top || y >= a.listRect.Bottom || x < a.listRect.Left || x >= a.listRect.Right {
		return -1
	}
	rowH := a.rowHeight()
	if rowH <= 0 {
		return -1
	}
	idx := a.scrollTop + int((y-a.listRect.Top)/rowH)
	if idx < 0 || idx >= len(a.results) {
		return -1
	}
	return idx
}

func (a *App) hitTestNonClient(hwnd uintptr, screenX, screenY int32) uintptr {
	rc := win32.GetWindowRect(hwnd)
	x := screenX - rc.Left
	y := screenY - rc.Top
	w := rc.Right - rc.Left
	h := rc.Bottom - rc.Top
	edge := a.theme.Scale(5)
	tight := int32(2)

	// Allow easy clicking on sidebar/bottom buttons except on the outermost 2px resize border.
	if x >= tight && x < w-tight && y >= tight && y < h-tight {
		if a.hitTestButton(x, y) != "" {
			return win32.HTCLIENT
		}
	}

	left := x < edge
	right := x >= w-edge
	top := y < edge
	bottom := y >= h-edge

	switch {
	case top && left:
		return win32.HTTOPLEFT
	case top && right:
		return win32.HTTOPRIGHT
	case bottom && left:
		return win32.HTBOTTOMLEFT
	case bottom && right:
		return win32.HTBOTTOMRIGHT
	case left:
		return win32.HTLEFT
	case right:
		return win32.HTRIGHT
	case top:
		return win32.HTTOP
	case bottom:
		return win32.HTBOTTOM
	}

	// Draggable right vertical sidebar area below the two sidebar buttons
	if x >= a.dragAreaRect.Left && x < a.dragAreaRect.Right && y >= a.dragAreaRect.Top && y < a.dragAreaRect.Bottom {
		return win32.HTCAPTION
	}
	return win32.HTCLIENT
}

func mainWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	a := activeApp
	if a == nil {
		return win32.DefWindowProc(hwnd, msg, wp, lp)
	}

	if a.instance != nil && a.instance.WakeupMsg != 0 && msg == a.instance.WakeupMsg {
		a.showPopup(0)
		return 0
	}

	switch msg {
	case win32.WM_NCCALCSIZE:
		if wp != 0 {
			return 0
		}
		return 0

	case win32.WM_NCHITTEST:
		if a.theme != nil {
			sx := win32.GET_X_LPARAM(lp)
			sy := win32.GET_Y_LPARAM(lp)
			return a.hitTestNonClient(hwnd, sx, sy)
		}

	case win32.WM_CLIPBOARDUPDATE:
		if a.listener != nil {
			a.listener.HandleClipboardUpdate()
		}
		return 0

	case win32.WM_HOTKEY:
		if a.inModal {
			return 0
		}
		switch int(wp) {
		case hotkey.IDToggleWindow:
			a.togglePopup(0)
		case hotkey.IDToggleImages:
			a.togglePopup(model.KindImage)
		case hotkey.IDPastePlainLast:
			a.pasteLatestPlainGlobal()
		}
		return 0

	case win32.WM_TIMER:
		if a.listener != nil && a.listener.HandleTimer(wp) {
			return 0
		}
		switch wp {
		case timerSearchDebounce:
			win32.KillTimer(hwnd, timerSearchDebounce)
			a.searchQuery = win32.GetWindowText(a.searchEdit)
			a.refreshResults(true)
			return 0
		case timerCompactCheck:
			go func() {
				_, _ = a.store.Prune()
			}()
			return 0
		case timerNoticeClear:
			win32.KillTimer(hwnd, timerNoticeClear)
			if a.noticeText != "" {
				a.noticeText = ""
				a.layout()
				win32.InvalidateRect(hwnd, nil, false)
			}
			return 0
		case timerPauseResume:
			a.resumeMonitoring(true)
			return 0
		case timerHoverPreview:
			win32.KillTimer(hwnd, timerHoverPreview)
			if a.cfg.UI.HoverPreview && !a.inModal && a.previewHwnd == 0 && !a.sbDragging && win32.IsWindowVisible(hwnd) {
				if a.hoverTimerRow >= 0 && a.hoverTimerRow == a.hoverIdx && a.hoverTimerRow < len(a.results) {
					a.openHoverTooltip(a.hoverTimerRow)
				}
			}
			return 0
		}

	case win32.WM_COMMAND:
		id := win32.LOWORD(wp)
		code := win32.HIWORD(wp)
		if id == ctrlIDSearchEdit && code == win32.EN_CHANGE {
			win32.SetTimer(hwnd, timerSearchDebounce, 30)
			return 0
		}

	case win32.WM_CTLCOLOREDIT:
		if a.theme != nil {
			win32.SetTextColor(wp, a.theme.TextPrimary)
			win32.SetBkColor(wp, a.theme.BgInput)
			return a.theme.BrBgInput
		}

	case win32.WM_ERASEBKGND:
		return 1

	case win32.WM_PAINT:
		a.paintMain(hwnd)
		return 0

	case win32.WM_SIZE:
		a.layout()
		win32.InvalidateRect(hwnd, nil, false)
		return 0

	case win32.WM_GETMINMAXINFO:
		if lp != 0 && a.theme != nil {
			win32.WriteMinMaxTrackSize(lp, a.theme.Scale(320), a.theme.Scale(260))
		}
		return 0

	case win32.WM_DPICHANGED:
		newDPI := uint32(win32.LOWORD(wp))
		if a.theme != nil && newDPI != a.theme.DPI {
			old := a.theme
			a.theme = NewTheme(a.cfg.UI.Theme, newDPI)
			old.Destroy()
			if a.searchEdit != 0 {
				win32.SendMessage(a.searchEdit, win32.WM_SETFONT, a.theme.FontUI, 1)
			}
		}
		if lp != 0 {
			suggested := win32.ReadRectPtr(lp)
			sw := suggested.Right - suggested.Left
			sh := suggested.Bottom - suggested.Top
			if sw >= a.theme.Scale(320) && sh >= a.theme.Scale(260) {
				win32.SetWindowPos(hwnd, 0, suggested.Left, suggested.Top, sw, sh, win32.SWP_NOZORDER|win32.SWP_NOACTIVATE)
			}
		}
		a.layout()
		win32.InvalidateRect(hwnd, nil, true)
		return 0

	case win32.WM_ACTIVATE:
		if win32.LOWORD(wp) == win32.WA_INACTIVE {
			if a.cfg.UI.HideOnBlur && !a.stayOpen && !a.inModal && a.previewHwnd == 0 {
				a.hidePopup()
			}
		}
		return 0

	case win32.WM_MOUSEMOVE:
		x := win32.GET_X_LPARAM(lp)
		y := win32.GET_Y_LPARAM(lp)
		if a.sbDragging {
			a.scrollToThumbY(y)
			return 0
		}
		win32.TrackMouseLeave(hwnd)
		onBar, _, _ := a.hitTestScrollbar(x, y)
		btnID := a.hitTestButton(x, y)
		rowIdx := a.hitTestRow(x, y)
		if onBar != a.sbHover || btnID != a.hoverBtnID || rowIdx != a.hoverIdx {
			rowChanged := rowIdx != a.hoverIdx
			a.sbHover = onBar
			a.hoverBtnID = btnID
			a.hoverIdx = rowIdx
			if rowChanged {
				a.closeHoverTooltip()
				win32.KillTimer(hwnd, timerHoverPreview)
				a.hoverTimerRow = rowIdx
				if rowIdx >= 0 && a.cfg.UI.HoverPreview && a.previewHwnd == 0 && !a.inModal {
					win32.SetTimer(hwnd, timerHoverPreview, 480)
				}
			}
			win32.InvalidateRect(hwnd, nil, false)
		}
		return 0

	case win32.WM_MOUSELEAVE:
		win32.KillTimer(hwnd, timerHoverPreview)
		a.hoverTimerRow = -1
		a.closeHoverTooltip()
		if a.sbHover || a.hoverBtnID != "" || a.hoverIdx != -1 {
			a.sbHover = false
			a.hoverBtnID = ""
			a.hoverIdx = -1
			win32.InvalidateRect(hwnd, nil, false)
		}
		return 0

	case win32.WM_LBUTTONDOWN:
		x := win32.GET_X_LPARAM(lp)
		y := win32.GET_Y_LPARAM(lp)
		a.closeHoverTooltip()
		if onBar, onThumb, thumbRc := a.hitTestScrollbar(x, y); onBar {
			if onThumb {
				a.sbDragOffsetY = y - thumbRc.Top
			} else {
				a.sbDragOffsetY = (thumbRc.Bottom - thumbRc.Top) / 2
				a.scrollToThumbY(y)
			}
			a.sbDragging = true
			win32.SetCapture(hwnd)
			win32.InvalidateRect(hwnd, nil, false)
			return 0
		}
		if btnID := a.hitTestButton(x, y); btnID != "" {
			a.handleButtonClick(btnID)
			return 0
		}
		if idx := a.hitTestRow(x, y); idx >= 0 {
			ctrl := win32.GetKeyState(hotkey.VKControl)&-32768 != 0
			shift := win32.GetKeyState(hotkey.VKShift)&-32768 != 0
			if shift && a.anchorIdx >= 0 {
				a.selectRange(a.anchorIdx, idx)
			} else if ctrl {
				a.toggleMultiSelectRow(idx)
			} else {
				a.clearMultiSel()
				a.selectedIdx = idx
				a.anchorIdx = idx
				win32.InvalidateRect(hwnd, nil, false)
			}
			if a.searchEdit != 0 {
				win32.SetFocus(a.searchEdit)
				a.clearSearchSelection()
			}
		}
		return 0

	case win32.WM_LBUTTONUP:
		if a.sbDragging {
			a.sbDragging = false
			win32.ReleaseCapture()
			win32.InvalidateRect(hwnd, nil, false)
			return 0
		}

	case win32.WM_CAPTURECHANGED:
		if a.sbDragging {
			a.sbDragging = false
			win32.InvalidateRect(hwnd, nil, false)
			return 0
		}

	case win32.WM_LBUTTONDBLCLK:
		x := win32.GET_X_LPARAM(lp)
		y := win32.GET_Y_LPARAM(lp)
		if idx := a.hitTestRow(x, y); idx >= 0 {
			a.selectedIdx = idx
			shiftDown := win32.GetKeyState(hotkey.VKShift)&-32768 != 0
			a.pasteIndex(idx, shiftDown)
		}
		return 0

	case win32.WM_RBUTTONUP:
		x := win32.GET_X_LPARAM(lp)
		y := win32.GET_Y_LPARAM(lp)
		if idx := a.hitTestRow(x, y); idx >= 0 {
			if !a.isMultiSelected(a.results[idx].Clip.ID) {
				a.clearMultiSel()
				a.selectedIdx = idx
				a.anchorIdx = idx
				win32.InvalidateRect(hwnd, nil, false)
			}
			pt := win32.GetCursorPos()
			a.showListContextMenu(pt.X, pt.Y)
		}
		return 0

	case win32.WM_KEYDOWN:
		if a.searchEdit != 0 {
			win32.SetFocus(a.searchEdit)
			return searchEditWndProc(a.searchEdit, msg, wp, lp)
		}
		return 0

	case win32.WM_MOUSEWHEEL:
		a.closeHoverTooltip()
		delta := win32.GET_WHEEL_DELTA_WPARAM(wp)
		step := 3
		if delta > 0 {
			a.scrollTop -= step
		} else {
			a.scrollTop += step
		}
		a.clampScroll()
		win32.InvalidateRect(hwnd, nil, false)
		return 0

	case wmSearchDone:
		a.asyncMu.Lock()
		seq := a.asyncSeq
		res := a.asyncRes
		resetSel := a.asyncResetSel
		a.asyncMu.Unlock()
		if seq == a.searchSeq {
			a.searchingAsync = false
			a.applySearchResult(res, resetSel)
		}
		return 0

	case wmImportProgress:
		a.layout()
		win32.InvalidateRect(hwnd, nil, false)
		return 0

	case wmImportDone:
		a.importing = false
		a.layout()
		a.refreshResults(true)
		a.inModal = true
		if a.importErr != nil {
			win32.MessageBox(a.hwnd, "导入历史库失败:\n\n"+a.importErr.Error(), "cp-self", win32.MB_OK|win32.MB_ICONERROR)
		} else {
			win32.MessageBox(a.hwnd, a.importResult, "cp-self 导入完成", win32.MB_OK|win32.MB_ICONINFORMATION)
		}
		a.inModal = false
		return 0

	case wmTrayCallback:
		switch uint32(lp) {
		case win32.WM_LBUTTONUP, win32.WM_LBUTTONDBLCLK:
			a.togglePopup(0)
		case win32.WM_RBUTTONUP:
			a.showTrayMenu()
		}
		return 0

	case win32.WM_CLOSE:
		a.hidePopup()
		return 0

	case win32.WM_ENDSESSION:
		if wp != 0 {
			_ = a.store.Close()
		}
		return 0

	case win32.WM_DESTROY:
		win32.PostQuitMessage(0)
		return 0
	}

	return win32.DefWindowProc(hwnd, msg, wp, lp)
}

func searchEditWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	a := activeApp
	if a == nil {
		return win32.DefWindowProc(hwnd, msg, wp, lp)
	}

	if msg == win32.WM_KEYDOWN {
		ctrl := win32.GetKeyState(hotkey.VKControl)&-32768 != 0
		shift := win32.GetKeyState(hotkey.VKShift)&-32768 != 0
		vk := uint32(wp)

		switch vk {
		case hotkey.VKDown:
			if shift {
				a.extendSelection(1)
			} else {
				a.moveSelection(1)
			}
			return 0
		case hotkey.VKUp:
			if shift {
				a.extendSelection(-1)
			} else {
				a.moveSelection(-1)
			}
			return 0
		case hotkey.VKNext:
			a.moveSelection(a.visibleRowCount())
			return 0
		case hotkey.VKPrior:
			a.moveSelection(-a.visibleRowCount())
			return 0
		case hotkey.VKReturn:
			a.pasteSelection(shift)
			return 0
		case hotkey.VKEscape:
			if len(a.multiSel) > 1 {
				a.clearMultiSel()
				win32.InvalidateRect(a.hwnd, nil, false)
			} else if win32.GetWindowText(hwnd) != "" || a.kindFilter != 0 || a.pinnedOnly {
				a.clearSearchAndFilters()
			} else {
				a.hidePopup()
			}
			return 0
		case hotkey.VKSpace:
			if !ctrl && !shift && win32.GetWindowText(hwnd) == "" {
				if clip, ok := a.selectedClip(); ok {
					a.suppressSpaceChar = true
					a.openPreview(clip)
					return 0
				}
			}
		case hotkey.VKF1 + 2: // F3
			if clip, ok := a.selectedClip(); ok {
				a.openPreview(clip)
			}
			return 0
		case hotkey.VKDelete:
			if ctrl || win32.GetWindowText(hwnd) == "" {
				a.deleteSelected()
				return 0
			}
		}

		if ctrl {
			switch {
			case vk == 'A':
				win32.SendMessage(hwnd, win32.EM_SETSEL, 0, ^uintptr(0))
				return 0
			case vk == 'C':
				// If the user highlighted text in the search box, let standard edit copy work.
				// Otherwise, copy the currently selected clipboard entry to the system clipboard.
				var selStart, selEnd uint32
				win32.SendMessage(hwnd, win32.EM_GETSEL, uintptr(unsafe.Pointer(&selStart)), uintptr(unsafe.Pointer(&selEnd)))
				if selStart == selEnd {
					a.copySelectedToClipboard(shift)
					return 0
				}
			case vk == 'R':
				a.cycleSearchMode()
				return 0
			case vk == 'P':
				a.toggleSelectedPin()
				return 0
			case vk == 'E':
				if clip, ok := a.selectedClip(); ok {
					a.openEditorDialog(clip)
				}
				return 0
			case vk == 'S':
				a.saveSelectedImagePNG()
				return 0
			case vk == 'Z':
				canUndoEdit := win32.SendMessage(hwnd, win32.EM_CANUNDO, 0, 0) != 0
				if len(a.undoStack) > 0 && (win32.GetWindowText(hwnd) == "" || !canUndoEdit) {
					if a.undoLastDelete() {
						a.suppressUndoChar = true
						return 0
					}
				}
			case vk == hotkey.VKOEMComma:
				a.openSettingsDialog()
				return 0
			case vk >= '1' && vk <= '9':
				a.pasteIndex(int(vk-'1'), shift)
				return 0
			case vk == '0':
				a.pasteIndex(9, shift)
				return 0
			}
		}
	}

	if msg == win32.WM_MOUSEWHEEL {
		return mainWndProc(a.hwnd, msg, wp, lp)
	}

	if msg == win32.WM_CHAR {
		ch := uint32(wp)
		if ch == hotkey.VKReturn || ch == hotkey.VKEscape {
			return 0
		}
		if ch == hotkey.VKSpace && a.suppressSpaceChar {
			a.suppressSpaceChar = false
			return 0
		}
		if ch == 0x1A && a.suppressUndoChar { // Ctrl+Z handled by clip undo
			a.suppressUndoChar = false
			return 0
		}
		// Suppress control characters generated by our Ctrl+A/E/P/R/S shortcuts to prevent Windows beep.
		switch ch {
		case 0x01, 0x05, 0x10, 0x12, 0x13: // Ctrl+A, Ctrl+E, Ctrl+P, Ctrl+R, Ctrl+S
			return 0
		case 0x03: // Ctrl+C
			var selStart, selEnd uint32
			win32.SendMessage(hwnd, win32.EM_GETSEL, uintptr(unsafe.Pointer(&selStart)), uintptr(unsafe.Pointer(&selEnd)))
			if selStart == selEnd {
				return 0
			}
		}
	}

	return win32.CallWindowProc(a.origEditWP, hwnd, msg, wp, lp)
}
