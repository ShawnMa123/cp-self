package hotkey

import (
	"errors"
	"fmt"
	"strings"
)

// Win32 RegisterHotKey modifier bitmasks.
const (
	ModAlt      uint32 = 0x0001
	ModControl  uint32 = 0x0002
	ModShift    uint32 = 0x0004
	ModWin      uint32 = 0x0008
	ModNoRepeat uint32 = 0x4000
)

// Common Win32 virtual-key codes supported for global hotkeys and paste sequences.
const (
	VKTab      uint32 = 0x09
	VKReturn   uint32 = 0x0D
	VKShift    uint32 = 0x10
	VKControl  uint32 = 0x11
	VKMenu     uint32 = 0x12 // Alt
	VKEscape   uint32 = 0x1B
	VKSpace    uint32 = 0x20
	VKPrior    uint32 = 0x21 // PageUp
	VKNext     uint32 = 0x22 // PageDown
	VKEnd      uint32 = 0x23
	VKHome     uint32 = 0x24
	VKLeft     uint32 = 0x25
	VKUp       uint32 = 0x26
	VKRight    uint32 = 0x27
	VKDown     uint32 = 0x28
	VKInsert   uint32 = 0x2D
	VKDelete   uint32 = 0x2E
	VKLWin     uint32 = 0x5B
	VKRWin     uint32 = 0x5C
	VKF1       uint32 = 0x70
	VKF12      uint32 = 0x7B
	VKLShift   uint32 = 0xA0
	VKRShift   uint32 = 0xA1
	VKLControl uint32 = 0xA2
	VKRControl uint32 = 0xA3
	VKLMenu    uint32 = 0xA4
	VKRMenu    uint32 = 0xA5

	VKOEM1      uint32 = 0xBA // ;:
	VKOEMPlus   uint32 = 0xBB // =+
	VKOEMComma  uint32 = 0xBC // ,<
	VKOEMMinus  uint32 = 0xBD // -_
	VKOEMPeriod uint32 = 0xBE // .>
	VKOEM2      uint32 = 0xBF // /?
	VKOEM3      uint32 = 0xC0 // `~
	VKOEM4      uint32 = 0xDB // [{
	VKOEM5      uint32 = 0xDC // \|
	VKOEM6      uint32 = 0xDD // ]}
	VKOEM7      uint32 = 0xDE // '"
)

// Spec represents a parsed global hotkey combination.
type Spec struct {
	Modifiers uint32
	VK        uint32
}

// IsEmpty reports whether no hotkey is configured.
func (s Spec) IsEmpty() bool {
	return s.Modifiers == 0 && s.VK == 0
}

// Validate checks that the Spec is a safe, registerable global hotkey.
func (s Spec) Validate() error {
	if s.IsEmpty() {
		return nil
	}
	if s.VK == 0 {
		return errors.New("hotkey requires a primary key")
	}
	if IsModifierVK(s.VK) {
		return errors.New("hotkey primary key cannot be a modifier key")
	}
	if _, ok := KeyName(s.VK); !ok {
		return fmt.Errorf("unsupported virtual key 0x%02X", s.VK)
	}
	mods := s.Modifiers & (ModControl | ModAlt | ModShift | ModWin)
	isFunctionKey := s.VK >= VKF1 && s.VK <= VKF12
	if mods == 0 && !isFunctionKey {
		return errors.New("hotkey must include at least one modifier (Ctrl, Alt, Shift, or Win) unless using F1-F12")
	}
	return nil
}

// Format returns the canonical human-readable hotkey string, e.g. "Ctrl+Alt+V".
func (s Spec) Format() string {
	if s.IsEmpty() {
		return ""
	}
	var parts []string
	if s.Modifiers&ModControl != 0 {
		parts = append(parts, "Ctrl")
	}
	if s.Modifiers&ModAlt != 0 {
		parts = append(parts, "Alt")
	}
	if s.Modifiers&ModShift != 0 {
		parts = append(parts, "Shift")
	}
	if s.Modifiers&ModWin != 0 {
		parts = append(parts, "Win")
	}
	if name, ok := KeyName(s.VK); ok {
		parts = append(parts, name)
	} else if s.VK != 0 {
		parts = append(parts, fmt.Sprintf("0x%02X", s.VK))
	}
	return strings.Join(parts, "+")
}

// IsModifierVK reports whether vk is a modifier key.
func IsModifierVK(vk uint32) bool {
	switch vk {
	case VKShift, VKControl, VKMenu, VKLWin, VKRWin,
		VKLShift, VKRShift, VKLControl, VKRControl, VKLMenu, VKRMenu:
		return true
	default:
		return false
	}
}

var specialKeyNames = map[uint32]string{
	VKSpace:     "Space",
	VKTab:       "Tab",
	VKInsert:    "Insert",
	VKDelete:    "Delete",
	VKHome:      "Home",
	VKEnd:       "End",
	VKPrior:     "PageUp",
	VKNext:      "PageDown",
	VKOEM3:      "`",
	VKOEMMinus:  "-",
	VKOEMPlus:   "=",
	VKOEM4:      "[",
	VKOEM6:      "]",
	VKOEM5:      "\\",
	VKOEM1:      ";",
	VKOEM7:      "'",
	VKOEMComma:  ",",
	VKOEMPeriod: ".",
	VKOEM2:      "/",
}

var keyNameAliases = map[string]uint32{
	"space":     VKSpace,
	"spacebar":  VKSpace,
	"tab":       VKTab,
	"insert":    VKInsert,
	"ins":       VKInsert,
	"delete":    VKDelete,
	"del":       VKDelete,
	"home":      VKHome,
	"end":       VKEnd,
	"pageup":    VKPrior,
	"pgup":      VKPrior,
	"pagedown":  VKNext,
	"pgdn":      VKNext,
	"`":         VKOEM3,
	"grave":     VKOEM3,
	"backquote": VKOEM3,
	"tilde":     VKOEM3,
	"-":         VKOEMMinus,
	"minus":     VKOEMMinus,
	"=":         VKOEMPlus,
	"equal":     VKOEMPlus,
	"equals":    VKOEMPlus,
	"plus":      VKOEMPlus,
	"[":         VKOEM4,
	"]":         VKOEM6,
	"\\":        VKOEM5,
	"backslash": VKOEM5,
	";":         VKOEM1,
	"semicolon": VKOEM1,
	"'":         VKOEM7,
	"quote":     VKOEM7,
	",":         VKOEMComma,
	"comma":     VKOEMComma,
	".":         VKOEMPeriod,
	"period":    VKOEMPeriod,
	"/":         VKOEM2,
	"slash":     VKOEM2,
}

// KeyName converts a supported virtual-key code into its canonical display name.
func KeyName(vk uint32) (string, bool) {
	if vk >= '0' && vk <= '9' {
		return string(rune(vk)), true
	}
	if vk >= 'A' && vk <= 'Z' {
		return string(rune(vk)), true
	}
	if vk >= VKF1 && vk <= VKF12 {
		return fmt.Sprintf("F%d", vk-VKF1+1), true
	}
	name, ok := specialKeyNames[vk]
	return name, ok
}

// Parse converts a hotkey string like "Alt+2" or "Ctrl+Shift+Space" into a validated Spec.
// An empty or whitespace-only string parses to the zero Spec with nil error.
func Parse(raw string) (Spec, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Spec{}, nil
	}

	tokens := splitHotkeyTokens(s)
	var spec Spec
	for _, tok := range tokens {
		norm := strings.ToLower(strings.TrimSpace(tok))
		if norm == "" {
			return Spec{}, fmt.Errorf("invalid empty token in hotkey %q", raw)
		}
		switch norm {
		case "ctrl", "control":
			spec.Modifiers |= ModControl
		case "alt", "menu":
			spec.Modifiers |= ModAlt
		case "shift":
			spec.Modifiers |= ModShift
		case "win", "windows", "super", "meta":
			spec.Modifiers |= ModWin
		default:
			if spec.VK != 0 {
				return Spec{}, fmt.Errorf("multiple primary keys in hotkey %q", raw)
			}
			vk, ok := parsePrimaryKey(norm)
			if !ok {
				return Spec{}, fmt.Errorf("unknown key %q in hotkey %q", tok, raw)
			}
			spec.VK = vk
		}
	}

	if err := spec.Validate(); err != nil {
		return Spec{}, fmt.Errorf("invalid hotkey %q: %w", raw, err)
	}
	return spec, nil
}

// splitHotkeyTokens splits by '+' while handling trailing '+' like "Ctrl++".
func splitHotkeyTokens(s string) []string {
	var parts []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '+' {
			if cur.Len() == 0 && len(parts) > 0 && i == len(s)-1 {
				// Trailing '+' after a separator means the literal '+' key.
				cur.WriteByte('+')
				continue
			}
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(s[i])
	}
	if cur.Len() > 0 || len(parts) == 0 {
		parts = append(parts, cur.String())
	} else if len(s) > 0 && s[len(s)-1] == '+' {
		parts = append(parts, "")
	}
	return parts
}

func parsePrimaryKey(norm string) (uint32, bool) {
	if norm == "+" {
		return VKOEMPlus, true
	}
	if len(norm) == 1 {
		ch := norm[0]
		if ch >= '0' && ch <= '9' {
			return uint32(ch), true
		}
		if ch >= 'a' && ch <= 'z' {
			return uint32(ch - 'a' + 'A'), true
		}
	}
	if strings.HasPrefix(norm, "f") && len(norm) >= 2 && len(norm) <= 3 {
		var num uint32
		valid := true
		for i := 1; i < len(norm); i++ {
			if norm[i] < '0' || norm[i] > '9' {
				valid = false
				break
			}
			num = num*10 + uint32(norm[i]-'0')
		}
		if valid && num >= 1 && num <= 12 {
			return VKF1 + num - 1, true
		}
	}
	vk, ok := keyNameAliases[norm]
	return vk, ok
}
