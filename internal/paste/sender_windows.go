//go:build windows

package paste

import (
	"fmt"
	"time"

	"cp-self/internal/hotkey"
	"cp-self/internal/win32"
)

// ReleaseModifiers lifts any physically or logically held modifier keys to prevent
// stuck keys (e.g., Shift from Shift+Enter or Alt from the popup hotkey) during SendInput.
func ReleaseModifiers() {
	modVKs := []uint32{
		hotkey.VKLShift, hotkey.VKRShift, hotkey.VKShift,
		hotkey.VKLControl, hotkey.VKRControl, hotkey.VKControl,
		hotkey.VKLMenu, hotkey.VKRMenu, hotkey.VKMenu,
		hotkey.VKLWin, hotkey.VKRWin,
	}
	var ups []win32.KeyInput
	for _, vk := range modVKs {
		if win32.GetAsyncKeyState(vk)&-32768 != 0 {
			ups = append(ups, makeKeyInput(vk, true))
		}
	}
	if len(ups) > 0 {
		win32.SendKeyInputs(ups)
		time.Sleep(15 * time.Millisecond)
	}
}

// SendKeyCombo parses a paste shortcut string (e.g., "Ctrl+V", "Ctrl+Shift+V", "Shift+Insert")
// and injects the corresponding keyboard sequence via Win32 SendInput.
func SendKeyCombo(keys string) error {
	spec, err := hotkey.Parse(keys)
	if err != nil {
		return fmt.Errorf("parse paste keys %q: %w", keys, err)
	}
	if spec.IsEmpty() {
		spec = hotkey.Spec{Modifiers: hotkey.ModControl, VK: 'V'}
	}

	ReleaseModifiers()

	var modKeys []uint32
	if spec.Modifiers&hotkey.ModControl != 0 {
		modKeys = append(modKeys, hotkey.VKControl)
	}
	if spec.Modifiers&hotkey.ModAlt != 0 {
		modKeys = append(modKeys, hotkey.VKMenu)
	}
	if spec.Modifiers&hotkey.ModShift != 0 {
		modKeys = append(modKeys, hotkey.VKShift)
	}
	if spec.Modifiers&hotkey.ModWin != 0 {
		modKeys = append(modKeys, hotkey.VKLWin)
	}

	inputs := make([]win32.KeyInput, 0, len(modKeys)*2+2)
	for _, mk := range modKeys {
		inputs = append(inputs, makeKeyInput(mk, false))
	}
	inputs = append(inputs, makeKeyInput(spec.VK, false))
	inputs = append(inputs, makeKeyInput(spec.VK, true))
	for i := len(modKeys) - 1; i >= 0; i-- {
		inputs = append(inputs, makeKeyInput(modKeys[i], true))
	}

	sent := win32.SendKeyInputs(inputs)
	if int(sent) != len(inputs) {
		return fmt.Errorf("SendInput delivered %d/%d events", sent, len(inputs))
	}
	return nil
}

func makeKeyInput(vk uint32, keyUp bool) win32.KeyInput {
	var flags uint32
	if keyUp {
		flags |= win32.KEYEVENTF_KEYUP
	}
	if isExtendedVK(vk) {
		flags |= win32.KEYEVENTF_EXTENDEDKEY
	}
	scan := win32.MapVirtualKey(vk, 0)
	return win32.KeyInput{
		Type:    win32.INPUT_KEYBOARD,
		WVk:     uint16(vk),
		WScan:   uint16(scan),
		DwFlags: flags,
	}
}

func isExtendedVK(vk uint32) bool {
	switch vk {
	case hotkey.VKInsert, hotkey.VKDelete, hotkey.VKHome, hotkey.VKEnd,
		hotkey.VKPrior, hotkey.VKNext, hotkey.VKLeft, hotkey.VKUp,
		hotkey.VKRight, hotkey.VKDown, hotkey.VKLWin, hotkey.VKRWin,
		hotkey.VKRControl, hotkey.VKRMenu:
		return true
	default:
		return false
	}
}
