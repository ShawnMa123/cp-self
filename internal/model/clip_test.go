package model

import (
	"strings"
	"testing"
)

func TestTruncateInlineTextRuneSafe(t *testing.T) {
	// Multi-byte Chinese characters: 3 bytes each.
	s := strings.Repeat("中", 2000) // 6000 bytes > 4096
	inline, truncated := TruncateInlineText(s)
	if !truncated {
		t.Fatal("expected truncated=true")
	}
	if len(inline) > InlineTextLimit {
		t.Fatalf("inline byte length %d exceeds limit %d", len(inline), InlineTextLimit)
	}
	if len(inline)%3 != 0 {
		t.Fatalf("inline split a multi-byte rune: len=%d", len(inline))
	}
}

func TestBuildDescriptionsAndClone(t *testing.T) {
	c := &Clip{
		ID:          7,
		Kind:        KindText,
		Description: BuildTextDescription("a\r\nb\rc", 10),
		Formats: []FormatEntry{
			{Name: FormatUnicodeText, BlobHash: "abc", Size: 12},
		},
	}
	if c.Description != "a\nb\nc" {
		t.Fatalf("unexpected description %q", c.Description)
	}
	if !c.HasFormat(FormatUnicodeText) {
		t.Fatal("expected HasFormat true")
	}
	cp := c.Clone()
	cp.Formats[0].Size = 999
	if c.Formats[0].Size != 12 {
		t.Fatal("Clone did not deep copy Formats")
	}

	imgDesc := BuildImageDescription(1920, 1080, 145408)
	if !strings.Contains(imgDesc, "1920x1080") || !strings.Contains(imgDesc, "KB") {
		t.Fatalf("unexpected image desc: %q", imgDesc)
	}
	fileDesc := BuildFilesDescription([]string{"/tmp/a.txt", "/tmp/b.png"})
	if !strings.Contains(fileDesc, "[2 Files]") {
		t.Fatalf("unexpected files desc: %q", fileDesc)
	}
}
