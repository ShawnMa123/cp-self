package hotkey

import "testing"

func TestParseAndFormat(t *testing.T) {
	cases := []struct {
		in   string
		want string
		mods uint32
		vk   uint32
	}{
		{"Alt+2", "Alt+2", ModAlt, '2'},
		{" alt + 2 ", "Alt+2", ModAlt, '2'},
		{"Ctrl+Shift+Space", "Ctrl+Shift+Space", ModControl | ModShift, VKSpace},
		{"Control+Alt+v", "Ctrl+Alt+V", ModControl | ModAlt, 'V'},
		{"Ctrl+`", "Ctrl+`", ModControl, VKOEM3},
		{"ctrl+grave", "Ctrl+`", ModControl, VKOEM3},
		{"Win+Shift+C", "Shift+Win+C", ModWin | ModShift, 'C'},
		{"F9", "F9", 0, VKF1 + 8},
		{"Shift+Insert", "Shift+Insert", ModShift, VKInsert},
		{"Ctrl++", "Ctrl+=", ModControl, VKOEMPlus},
		{"", "", 0, 0},
	}

	for _, tc := range cases {
		spec, err := Parse(tc.in)
		if err != nil {
			t.Errorf("Parse(%q) returned unexpected error: %v", tc.in, err)
			continue
		}
		if spec.Modifiers != tc.mods || spec.VK != tc.vk {
			t.Errorf("Parse(%q) = {Mods:0x%x, VK:0x%x}, want {Mods:0x%x, VK:0x%x}",
				tc.in, spec.Modifiers, spec.VK, tc.mods, tc.vk)
		}
		if got := spec.Format(); got != tc.want {
			t.Errorf("Parse(%q).Format() = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseRejectsUnsafeAndInvalid(t *testing.T) {
	bad := []string{
		"A",
		"2",
		"Space",
		"Ctrl",
		"Ctrl+Alt",
		"Ctrl+A+B",
		"Ctrl+UnknownKey",
		"Ctrl+",
		"+A",
	}
	for _, in := range bad {
		if spec, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) unexpectedly succeeded: %+v", in, spec)
		}
	}
}
