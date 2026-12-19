package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"cp-self/internal/hotkey"
)

const (
	// DataDirName is the portable directory name created beside the executable.
	DataDirName = "cp-self-data"
	// ConfigFileName is the configuration JSON file inside the data directory.
	ConfigFileName = "config.json"
)

type SearchMode string

const (
	SearchModeWildcard SearchMode = "wildcard"
	SearchModeContains SearchMode = "contains"
	SearchModeRegex    SearchMode = "regex"
)

type PopupPosition string

const (
	PositionCursor PopupPosition = "cursor"
	PositionCenter PopupPosition = "center"
	PositionLast   PopupPosition = "last"
)

type ThemeMode string

const (
	ThemeDark  ThemeMode = "dark"
	ThemeLight ThemeMode = "light"
)

type HotkeyConfig struct {
	ToggleWindow   string `json:"toggle_window"`
	ToggleImages   string `json:"toggle_images"`
	PastePlainLast string `json:"paste_plain_last"`
}

type SearchConfig struct {
	DefaultMode    SearchMode `json:"default_mode"`
	CaseSensitive  bool       `json:"case_sensitive"`
	SearchFullText bool       `json:"search_full_text"`
}

type StorageConfig struct {
	MaxClips        int `json:"max_clips"`
	MaxDays         int `json:"max_days"`
	MaxBlobMB       int `json:"max_blob_mb"`
	CompactAfterOps int `json:"compact_after_ops"`
}

type RegexFilterRule struct {
	ProcessPattern string `json:"process_pattern"`
	Pattern        string `json:"pattern"`
	Description    string `json:"description,omitempty"`
}

type CaptureConfig struct {
	DebounceMS         int               `json:"debounce_ms"`
	SaveHTML           bool              `json:"save_html"`
	SaveRTF            bool              `json:"save_rtf"`
	IgnoreDIBProcesses []string          `json:"ignore_dib_processes"`
	ExcludedProcesses  []string          `json:"excluded_processes"`
	IncludedProcesses  []string          `json:"included_processes"`
	RegexFilters       []RegexFilterRule `json:"regex_filters"`
}

type PasteKeyRule struct {
	ProcessPattern string `json:"process_pattern"`
	Keys           string `json:"keys"`
}

type PasteConfig struct {
	DefaultKeys            string         `json:"default_keys"`
	ProcessKeys            []PasteKeyRule `json:"process_keys"`
	RestoreFocusTimeoutMS  int            `json:"restore_focus_timeout_ms"`
	UpdateTimestampOnPaste bool           `json:"update_timestamp_on_paste"`
}

type WindowGeometry struct {
	X            int           `json:"x"`
	Y            int           `json:"y"`
	Width        int           `json:"width"`
	Height       int           `json:"height"`
	PositionMode PopupPosition `json:"position_mode"`
}

type UIConfig struct {
	Theme        ThemeMode      `json:"theme"`
	LinesPerRow  int            `json:"lines_per_row"`
	AlwaysOnTop  bool           `json:"always_on_top"`
	HideOnBlur   bool           `json:"hide_on_blur"`
	HoverPreview bool           `json:"hover_preview"`
	Geometry     WindowGeometry `json:"geometry"`
}

type Config struct {
	Hotkeys HotkeyConfig  `json:"hotkeys"`
	Search  SearchConfig  `json:"search"`
	Storage StorageConfig `json:"storage"`
	Capture CaptureConfig `json:"capture"`
	Paste   PasteConfig   `json:"paste"`
	UI      UIConfig      `json:"ui"`

	compiledFilters []*compiledFilter
}

type compiledFilter struct {
	processPattern string
	re             *regexp.Regexp
}

// Default returns a fully populated default configuration.
func Default() *Config {
	cfg := &Config{
		Hotkeys: HotkeyConfig{
			ToggleWindow:   "Alt+2",
			ToggleImages:   "",
			PastePlainLast: "",
		},
		Search: SearchConfig{
			DefaultMode:    SearchModeWildcard,
			CaseSensitive:  false,
			SearchFullText: false,
		},
		Storage: StorageConfig{
			MaxClips:        5000,
			MaxDays:         90,
			MaxBlobMB:       500,
			CompactAfterOps: 500,
		},
		Capture: CaptureConfig{
			DebounceMS: 80,
			SaveHTML:   true,
			SaveRTF:    true,
			IgnoreDIBProcesses: []string{
				"EXCEL.EXE",
			},
			ExcludedProcesses: []string{
				"KeePass.exe",
				"KeePassXC.exe",
				"1Password.exe",
				"Bitwarden.exe",
				"LastPass.exe",
			},
			IncludedProcesses: []string{},
			RegexFilters:      []RegexFilterRule{},
		},
		Paste: PasteConfig{
			DefaultKeys: "Ctrl+V",
			ProcessKeys: []PasteKeyRule{
				{ProcessPattern: "WindowsTerminal.exe", Keys: "Ctrl+Shift+V"},
				{ProcessPattern: "cmd.exe", Keys: "Shift+Insert"},
				{ProcessPattern: "powershell.exe", Keys: "Shift+Insert"},
				{ProcessPattern: "pwsh.exe", Keys: "Shift+Insert"},
				{ProcessPattern: "mintty.exe", Keys: "Shift+Insert"},
				{ProcessPattern: "ConEmu64.exe", Keys: "Shift+Insert"},
			},
			RestoreFocusTimeoutMS:  150,
			UpdateTimestampOnPaste: false,
		},
		UI: UIConfig{
			Theme:        ThemeLight,
			LinesPerRow:  2,
			AlwaysOnTop:  true,
			HideOnBlur:   true,
			HoverPreview: true,
			Geometry: WindowGeometry{
				Width:        460,
				Height:       540,
				PositionMode: PositionCursor,
			},
		},
	}
	return cfg
}

// ResolveDataDir determines the strictly portable data directory.
// If overrideDir is non-empty, it is cleaned and converted to an absolute path.
// Otherwise, cp-self-data/ is placed next to exePath.
func ResolveDataDir(overrideDir, exePath string) (string, error) {
	if strings.TrimSpace(overrideDir) != "" {
		return filepath.Abs(strings.TrimSpace(overrideDir))
	}
	if strings.TrimSpace(exePath) == "" {
		var err error
		exePath, err = os.Executable()
		if err != nil {
			return "", fmt.Errorf("resolve executable path: %w", err)
		}
	}
	absExe, err := filepath.Abs(exePath)
	if err != nil {
		return "", fmt.Errorf("resolve absolute executable path: %w", err)
	}
	return filepath.Join(filepath.Dir(absExe), DataDirName), nil
}

// Load reads config from path. If the file does not exist, defaults are returned.
func Load(path string) (*Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg.normalize()
			return cfg, nil
		}
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg.normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Save atomically writes the config JSON to path.
func Save(path string, cfg *Config) error {
	if cfg == nil {
		return errors.New("config is nil")
	}
	cfg.normalize()
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	data = append(data, '\n')

	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("sync temp config: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

func (c *Config) normalize() {
	switch c.Search.DefaultMode {
	case SearchModeWildcard, SearchModeContains, SearchModeRegex:
	default:
		c.Search.DefaultMode = SearchModeWildcard
	}
	if c.Storage.MaxClips <= 0 {
		c.Storage.MaxClips = 5000
	}
	if c.Storage.MaxDays < 0 {
		c.Storage.MaxDays = 0
	}
	if c.Storage.MaxBlobMB <= 0 {
		c.Storage.MaxBlobMB = 500
	}
	if c.Storage.CompactAfterOps <= 0 {
		c.Storage.CompactAfterOps = 500
	}
	if c.Capture.DebounceMS < 0 {
		c.Capture.DebounceMS = 80
	}
	if strings.TrimSpace(c.Paste.DefaultKeys) == "" {
		c.Paste.DefaultKeys = "Ctrl+V"
	}
	if c.Paste.RestoreFocusTimeoutMS <= 0 {
		c.Paste.RestoreFocusTimeoutMS = 150
	}
	switch c.UI.Theme {
	case ThemeDark, ThemeLight:
	default:
		c.UI.Theme = ThemeLight
	}
	if c.UI.LinesPerRow < 1 {
		c.UI.LinesPerRow = 1
	} else if c.UI.LinesPerRow > 5 {
		c.UI.LinesPerRow = 5
	}
	if c.UI.Geometry.Width < 320 {
		c.UI.Geometry.Width = 460
	}
	if c.UI.Geometry.Height < 260 {
		c.UI.Geometry.Height = 540
	}
	switch c.UI.Geometry.PositionMode {
	case PositionCursor, PositionCenter, PositionLast:
	default:
		c.UI.Geometry.PositionMode = PositionCursor
	}
	c.compileFilters()
}

func (c *Config) compileFilters() {
	c.compiledFilters = c.compiledFilters[:0]
	for _, r := range c.Capture.RegexFilters {
		if strings.TrimSpace(r.Pattern) == "" {
			continue
		}
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			continue
		}
		c.compiledFilters = append(c.compiledFilters, &compiledFilter{
			processPattern: r.ProcessPattern,
			re:             re,
		})
	}
}

// Validate checks hotkeys, paste keys, and regex filter patterns.
func (c *Config) Validate() error {
	for name, val := range map[string]string{
		"hotkeys.toggle_window":    c.Hotkeys.ToggleWindow,
		"hotkeys.toggle_images":    c.Hotkeys.ToggleImages,
		"hotkeys.paste_plain_last": c.Hotkeys.PastePlainLast,
	} {
		if strings.TrimSpace(val) == "" {
			continue
		}
		if _, err := hotkey.Parse(val); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	if _, err := hotkey.Parse(c.Paste.DefaultKeys); err != nil {
		return fmt.Errorf("paste.default_keys: %w", err)
	}
	for i, rule := range c.Paste.ProcessKeys {
		if strings.TrimSpace(rule.Keys) == "" {
			continue
		}
		if _, err := hotkey.Parse(rule.Keys); err != nil {
			return fmt.Errorf("paste.process_keys[%d]: %w", i, err)
		}
	}
	for i, rf := range c.Capture.RegexFilters {
		if strings.TrimSpace(rf.Pattern) == "" {
			continue
		}
		if _, err := regexp.Compile(rf.Pattern); err != nil {
			return fmt.Errorf("capture.regex_filters[%d]: %w", i, err)
		}
	}
	c.compileFilters()
	return nil
}

// MatchProcess matches processName against a case-insensitive wildcard pattern (* and ?).
func MatchProcess(pattern, processName string) bool {
	p := strings.ToLower(strings.TrimSpace(pattern))
	s := strings.ToLower(strings.TrimSpace(processName))
	if p == "" || p == "*" {
		return true
	}
	return wildcardMatch(p, s)
}

func wildcardMatch(pattern, text string) bool {
	pr := []rune(pattern)
	tr := []rune(text)
	pi, ti := 0, 0
	starIdx, matchIdx := -1, 0

	for ti < len(tr) {
		if pi < len(pr) && (pr[pi] == '?' || pr[pi] == tr[ti]) {
			pi++
			ti++
		} else if pi < len(pr) && pr[pi] == '*' {
			starIdx = pi
			matchIdx = ti
			pi++
		} else if starIdx != -1 {
			pi = starIdx + 1
			matchIdx++
			ti = matchIdx
		} else {
			return false
		}
	}
	for pi < len(pr) && pr[pi] == '*' {
		pi++
	}
	return pi == len(pr)
}

// ShouldIgnoreProcess reports whether clips from processName should be skipped.
func (c *Config) ShouldIgnoreProcess(processName string) bool {
	if len(c.Capture.IncludedProcesses) > 0 {
		for _, pat := range c.Capture.IncludedProcesses {
			if MatchProcess(pat, processName) {
				return false
			}
		}
		return true
	}
	if strings.TrimSpace(processName) == "" {
		return false
	}
	for _, pat := range c.Capture.ExcludedProcesses {
		if MatchProcess(pat, processName) {
			return true
		}
	}
	return false
}

// ShouldIgnoreDIB reports whether redundant CF_DIB data should be ignored when text is also present.
func (c *Config) ShouldIgnoreDIB(processName string) bool {
	if strings.TrimSpace(processName) == "" {
		return false
	}
	for _, pat := range c.Capture.IgnoreDIBProcesses {
		if MatchProcess(pat, processName) {
			return true
		}
	}
	return false
}

// ShouldFilterText reports whether text copied from processName matches a capture exclusion regex.
func (c *Config) ShouldFilterText(processName, text string) bool {
	if len(c.compiledFilters) == 0 && len(c.Capture.RegexFilters) > 0 {
		c.compileFilters()
	}
	for _, f := range c.compiledFilters {
		if f.processPattern != "" && !MatchProcess(f.processPattern, processName) {
			continue
		}
		if f.re.MatchString(text) {
			return true
		}
	}
	return false
}

// PasteKeysForProcess returns the configured paste key combo for a target process.
func (c *Config) PasteKeysForProcess(processName string) string {
	for _, rule := range c.Paste.ProcessKeys {
		if strings.TrimSpace(rule.ProcessPattern) == "" || strings.TrimSpace(rule.Keys) == "" {
			continue
		}
		if MatchProcess(rule.ProcessPattern, processName) {
			return rule.Keys
		}
	}
	if strings.TrimSpace(c.Paste.DefaultKeys) != "" {
		return c.Paste.DefaultKeys
	}
	return "Ctrl+V"
}
