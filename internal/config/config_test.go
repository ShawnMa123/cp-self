package config

import (
	"path/filepath"
	"testing"
)

func TestConfigLoadSaveAndPortableDir(t *testing.T) {
	dir := t.TempDir()
	dataDir, err := ResolveDataDir("", filepath.Join(dir, "cp-self.exe"))
	if err != nil {
		t.Fatalf("ResolveDataDir: %v", err)
	}
	wantDir := filepath.Join(dir, DataDirName)
	if dataDir != wantDir {
		t.Fatalf("ResolveDataDir = %q, want %q", dataDir, wantDir)
	}

	cfgPath := filepath.Join(dataDir, ConfigFileName)
	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load missing config: %v", err)
	}
	if cfg.Hotkeys.ToggleWindow != "Alt+2" {
		t.Fatalf("default ToggleWindow = %q, want Alt+2", cfg.Hotkeys.ToggleWindow)
	}

	cfg.Hotkeys.ToggleWindow = "Ctrl+Alt+V"
	cfg.Capture.RegexFilters = []RegexFilterRule{
		{ProcessPattern: "chrome*.exe", Pattern: `(?i)secret_token_\d+`},
	}
	if err := Save(cfgPath, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load saved config: %v", err)
	}
	if loaded.Hotkeys.ToggleWindow != "Ctrl+Alt+V" {
		t.Fatalf("loaded ToggleWindow = %q", loaded.Hotkeys.ToggleWindow)
	}
	if !loaded.ShouldIgnoreProcess("keepassxc.exe") {
		t.Fatal("expected KeePassXC.exe to be ignored")
	}
	if loaded.ShouldIgnoreProcess("code.exe") {
		t.Fatal("did not expect code.exe to be ignored")
	}
	if !loaded.ShouldIgnoreDIB("excel.exe") {
		t.Fatal("expected EXCEL.EXE DIB to be ignored")
	}
	if !loaded.ShouldFilterText("chrome.exe", "token=SECRET_TOKEN_42") {
		t.Fatal("expected regex filter to match chrome.exe")
	}
	if loaded.ShouldFilterText("notepad.exe", "token=SECRET_TOKEN_42") {
		t.Fatal("did not expect regex filter to match notepad.exe")
	}
	if keys := loaded.PasteKeysForProcess("WindowsTerminal.exe"); keys != "Ctrl+Shift+V" {
		t.Fatalf("PasteKeysForProcess(WindowsTerminal.exe) = %q", keys)
	}
	if keys := loaded.PasteKeysForProcess("notepad.exe"); keys != "Ctrl+V" {
		t.Fatalf("PasteKeysForProcess(notepad.exe) = %q", keys)
	}
}

func TestConfigRejectsInvalidHotkey(t *testing.T) {
	cfg := Default()
	cfg.Hotkeys.ToggleWindow = "a"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected validation failure for unmodified 'a'")
	}
}
