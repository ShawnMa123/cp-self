package cpself_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZeroExternalDependencies(t *testing.T) {
	data, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	lines := strings.Split(string(data), "\n")
	hasModule := false
	hasGoVersion := false
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if line == "module cp-self" {
			hasModule = true
		}
		if line == "go 1.21" {
			hasGoVersion = true
		}
		if strings.HasPrefix(line, "require") {
			t.Fatalf("go.mod must have zero external dependencies, found: %s", line)
		}
	}
	if !hasModule {
		t.Fatal("go.mod must declare module cp-self")
	}
	if !hasGoVersion {
		t.Fatal("go.mod must declare go 1.21")
	}
}

func TestNoNetworkImports(t *testing.T) {
	forbiddenPrefixes := []string{
		"net",
		"crypto/tls",
	}

	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "build" || name == "cp-self-data" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}

		file, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if parseErr != nil {
			t.Errorf("parse %s: %v", path, parseErr)
			return nil
		}
		for _, imp := range file.Imports {
			importPath := strings.Trim(imp.Path.Value, `"`)
			for _, prefix := range forbiddenPrefixes {
				if importPath == prefix || strings.HasPrefix(importPath, prefix+"/") {
					t.Errorf("%s imports forbidden network package %q", path, importPath)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
}

func TestStrictPortableIsolation(t *testing.T) {
	forbiddenTokens := []string{
		"APPDATA",
		"LOCALAPPDATA",
		"USERPROFILE",
		"os.UserConfigDir",
		"os.UserCacheDir",
		"os.UserHomeDir",
		"RegOpenKey",
		"RegCreateKey",
		"RegSetValue",
	}

	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "build" || name == "cp-self-data" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		src := string(content)
		for _, tok := range forbiddenTokens {
			if strings.Contains(src, tok) {
				t.Errorf("%s references forbidden non-portable symbol %q", path, tok)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
}
