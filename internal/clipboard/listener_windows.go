//go:build windows

package clipboard

import (
	"sync/atomic"

	"cp-self/internal/config"
	"cp-self/internal/model"
	"cp-self/internal/store"
	"cp-self/internal/win32"
)

const timerClipboardDebounce = 9001

// Listener attaches to a Win32 HWND via AddClipboardFormatListener and debounces
// WM_CLIPBOARDUPDATE notifications before capturing into the store.
type Listener struct {
	hwnd      uintptr
	cfg       *config.Config
	store     *store.Store
	paused    atomic.Bool
	lastSeq   uint32
	attached  bool
	onCapture func(clip *model.Clip, bumped bool)
}

// NewListener creates a clipboard listener attached to hwnd.
func NewListener(hwnd uintptr, cfg *config.Config, st *store.Store, onCapture func(clip *model.Clip, bumped bool)) *Listener {
	return &Listener{
		hwnd:      hwnd,
		cfg:       cfg,
		store:     st,
		lastSeq:   win32.GetClipboardSequenceNumber(),
		onCapture: onCapture,
	}
}

// Start registers AddClipboardFormatListener on the window.
func (l *Listener) Start() bool {
	if l.attached {
		return true
	}
	if win32.AddClipboardFormatListener(l.hwnd) {
		l.attached = true
		return true
	}
	return false
}

// Stop removes the clipboard format listener and cancels any pending debounce timer.
func (l *Listener) Stop() {
	win32.KillTimer(l.hwnd, timerClipboardDebounce)
	if l.attached {
		win32.RemoveClipboardFormatListener(l.hwnd)
		l.attached = false
	}
}

// SetPaused enables or disables clipboard capture without tearing down the listener.
func (l *Listener) SetPaused(paused bool) {
	l.paused.Store(paused)
}

// IsPaused reports whether clipboard capture is currently paused.
func (l *Listener) IsPaused() bool {
	return l.paused.Load()
}

// HandleClipboardUpdate should be called from the window procedure on WM_CLIPBOARDUPDATE.
func (l *Listener) HandleClipboardUpdate() {
	if l.paused.Load() {
		return
	}
	debounce := uint32(80)
	if l.cfg != nil && l.cfg.Capture.DebounceMS > 0 {
		debounce = uint32(l.cfg.Capture.DebounceMS)
	}
	win32.SetTimer(l.hwnd, timerClipboardDebounce, debounce)
}

// HandleTimer should be called from the window procedure on WM_TIMER.
// Returns true if the timer ID belonged to the clipboard listener.
func (l *Listener) HandleTimer(timerID uintptr) bool {
	if timerID != timerClipboardDebounce {
		return false
	}
	win32.KillTimer(l.hwnd, timerClipboardDebounce)
	if l.paused.Load() {
		return true
	}

	seq := win32.GetClipboardSequenceNumber()
	if seq != 0 && seq == l.lastSeq {
		return true
	}
	l.lastSeq = seq

	clip, bumped, err := Capture(l.hwnd, l.cfg, l.store)
	if err == nil && clip != nil && l.onCapture != nil {
		l.onCapture(clip, bumped)
	}
	return true
}
