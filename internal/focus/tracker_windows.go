//go:build windows

package focus

import (
	"os"
	"strings"
	"sync"
	"time"

	"cp-self/internal/win32"
)

// Target holds information about the last active external window before cp-self popped up.
type Target struct {
	TopHWND     uintptr
	FocusHWND   uintptr
	ThreadID    uint32
	ProcessName string
	Title       string
}

// Tracker records and restores external window focus across cp-self popup toggles.
type Tracker struct {
	mu     sync.RWMutex
	ownPID uint32
	target Target
}

// NewTracker creates a Tracker bound to the current process ID.
func NewTracker() *Tracker {
	return &Tracker{
		ownPID: uint32(os.Getpid()),
	}
}

// Capture records the currently focused external window if it does not belong to cp-self
// or Windows taskbar/tray chrome.
func (t *Tracker) Capture() Target {
	fg := win32.GetForegroundWindow()
	if fg == 0 || !win32.IsWindow(fg) {
		return t.Target()
	}

	tid, pid := win32.GetWindowThreadProcessId(fg)
	if pid == 0 || pid == t.ownPID {
		return t.Target()
	}

	cls := win32.GetClassName(fg)
	if isIgnoredShellClass(cls) {
		return t.Target()
	}

	focusHWND := fg
	if info, ok := win32.GetGUIThreadInfo(tid); ok && info.HwndFocus != 0 && win32.IsWindow(info.HwndFocus) {
		focusHWND = info.HwndFocus
	}

	procName := win32.QueryProcessName(pid)
	title := win32.GetWindowText(fg)

	target := Target{
		TopHWND:     fg,
		FocusHWND:   focusHWND,
		ThreadID:    tid,
		ProcessName: procName,
		Title:       title,
	}

	t.mu.Lock()
	t.target = target
	t.mu.Unlock()
	return target
}

// Target returns the most recently captured external window.
func (t *Tracker) Target() Target {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.target
}

// Restore activates the previously captured target window and polls until it becomes foreground
// or timeoutMS expires.
func (t *Tracker) Restore(timeoutMS int) bool {
	target := t.Target()
	if target.TopHWND == 0 || !win32.IsWindow(target.TopHWND) {
		return false
	}
	if timeoutMS <= 0 {
		timeoutMS = 150
	}

	win32.ClearForegroundLockTimeout()

	if win32.GetForegroundWindow() != target.TopHWND {
		win32.SetForegroundWindow(target.TopHWND)
	}

	if win32.GetForegroundWindow() != target.TopHWND {
		curTID := win32.GetCurrentThreadId()
		fgTID, _ := win32.GetWindowThreadProcessId(win32.GetForegroundWindow())
		attachedCur := false
		attachedFg := false
		if target.ThreadID != 0 && curTID != target.ThreadID {
			attachedCur = win32.AttachThreadInput(curTID, target.ThreadID, true)
		}
		if fgTID != 0 && fgTID != curTID && fgTID != target.ThreadID {
			attachedFg = win32.AttachThreadInput(fgTID, target.ThreadID, true)
		}

		win32.SetForegroundWindow(target.TopHWND)
		if target.FocusHWND != 0 && win32.IsWindow(target.FocusHWND) {
			win32.SetFocus(target.FocusHWND)
		}

		if attachedFg {
			win32.AttachThreadInput(fgTID, target.ThreadID, false)
		}
		if attachedCur {
			win32.AttachThreadInput(curTID, target.ThreadID, false)
		}
	}

	deadline := time.Now().Add(time.Duration(timeoutMS) * time.Millisecond)
	for time.Now().Before(deadline) {
		if win32.GetForegroundWindow() == target.TopHWND {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return win32.GetForegroundWindow() == target.TopHWND
}

func isIgnoredShellClass(cls string) bool {
	switch strings.ToLower(cls) {
	case "shell_traywnd", "shell_secondarytraywnd", "notifyiconoverflowwindow",
		"toplevelwindowforoverflowxamlisland", "progman", "workerw", "traynotifywnd":
		return true
	default:
		return false
	}
}
