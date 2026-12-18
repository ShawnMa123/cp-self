//go:build windows

package hotkey

import (
	"errors"
	"fmt"
	"strings"
	"syscall"

	"cp-self/internal/win32"
)

// Standard hotkey registration IDs owned by the main window.
const (
	IDToggleWindow   = 1
	IDToggleImages   = 2
	IDPastePlainLast = 3
)

// Manager manages live Win32 global hotkeys with atomic conflict-safe updates.
type Manager struct {
	hwnd       uintptr
	registered map[int]Spec
}

// NewManager creates a Manager bound to hwnd.
func NewManager(hwnd uintptr) *Manager {
	return &Manager{
		hwnd:       hwnd,
		registered: make(map[int]Spec),
	}
}

// Apply parses raw and atomically updates hotkey id.
// If the new hotkey is occupied by another application, the previous hotkey is immediately
// restored and a descriptive error is returned.
func (m *Manager) Apply(id int, raw string) error {
	spec, err := Parse(raw)
	if err != nil {
		return err
	}

	prev, hadPrev := m.registered[id]
	if hadPrev && prev == spec {
		return nil
	}

	if hadPrev {
		win32.UnregisterHotKey(m.hwnd, id)
		delete(m.registered, id)
	}

	if spec.IsEmpty() {
		return nil
	}

	if regErr := win32.RegisterHotKey(m.hwnd, id, spec.Modifiers|ModNoRepeat, spec.VK); regErr != nil {
		// Roll back to previous binding so the user never loses their working hotkey.
		if hadPrev && !prev.IsEmpty() {
			if rbErr := win32.RegisterHotKey(m.hwnd, id, prev.Modifiers|ModNoRepeat, prev.VK); rbErr == nil {
				m.registered[id] = prev
			}
		}
		if errno, ok := regErr.(syscall.Errno); ok && errno == win32.ERROR_HOTKEY_ALREADY_REGISTERED {
			return fmt.Errorf("热键 %s 已被其他程序占用", spec.Format())
		}
		return fmt.Errorf("注册热键 %s 失败: %w", spec.Format(), regErr)
	}

	m.registered[id] = spec
	return nil
}

// ApplyAll applies all three configurable global hotkeys at once, rolling back all changes
// if any hotkey conflicts or fails validation.
func (m *Manager) ApplyAll(toggleWindow, toggleImages, pastePlain string) error {
	// Reject duplicate non-empty specs before touching OS registrations.
	type entry struct {
		id  int
		raw string
	}
	entries := []entry{
		{IDToggleWindow, toggleWindow},
		{IDToggleImages, toggleImages},
		{IDPastePlainLast, pastePlain},
	}
	seen := make(map[Spec]string)
	for _, e := range entries {
		if strings.TrimSpace(e.raw) == "" {
			continue
		}
		sp, err := Parse(e.raw)
		if err != nil {
			return err
		}
		if prevName, dup := seen[sp]; dup {
			return fmt.Errorf("热键 %s 重复绑定（与 %s 冲突）", sp.Format(), prevName)
		}
		seen[sp] = sp.Format()
	}

	prevAll := make(map[int]Spec, len(m.registered))
	for k, v := range m.registered {
		prevAll[k] = v
	}

	for _, e := range entries {
		if err := m.Apply(e.id, e.raw); err != nil {
			// Restore previous set.
			m.UnregisterAll()
			for id, sp := range prevAll {
				if !sp.IsEmpty() {
					if rbErr := win32.RegisterHotKey(m.hwnd, id, sp.Modifiers|ModNoRepeat, sp.VK); rbErr == nil {
						m.registered[id] = sp
					}
				}
			}
			return err
		}
	}
	return nil
}

// Current returns the currently active hotkey string for id.
func (m *Manager) Current(id int) string {
	if sp, ok := m.registered[id]; ok {
		return sp.Format()
	}
	return ""
}

// UnregisterAll unregisters all active global hotkeys.
func (m *Manager) UnregisterAll() {
	for id := range m.registered {
		win32.UnregisterHotKey(m.hwnd, id)
	}
	clear(m.registered)
}

// IsConflictError reports whether err indicates an OS hotkey collision.
func IsConflictError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, syscall.Errno(win32.ERROR_HOTKEY_ALREADY_REGISTERED)) ||
		strings.Contains(err.Error(), "已被其他程序占用")
}
