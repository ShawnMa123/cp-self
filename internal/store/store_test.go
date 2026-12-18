package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cp-self/internal/model"
)

func makeTextClip(text, app string) (model.Clip, map[string][]byte) {
	inline, truncated := model.TruncateInlineText(text)
	clip := model.Clip{
		Kind:          model.KindText,
		ContentHash:   HashText(text),
		Description:   model.BuildTextDescription(text, model.MaxDescriptionRunes),
		InlineText:    inline,
		TextTruncated: truncated,
		SourceApp:     app,
	}
	return clip, map[string][]byte{
		model.FormatUnicodeText: []byte(text),
	}
}

func TestStoreAddBumpPinEditTagDeleteAndRecovery(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		now = now.Add(time.Second)
		return now
	}

	st, err := Open(Options{
		DataDir:         dir,
		MaxClips:        100,
		CompactAfterOps: 100,
		NowFunc:         clock,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	c1, p1 := makeTextClip("alpha", "notepad.exe")
	saved1, bumped, err := st.AddOrBump(c1, p1, nil)
	if err != nil || bumped {
		t.Fatalf("AddOrBump c1: err=%v bumped=%v", err, bumped)
	}
	c2, p2 := makeTextClip("beta", "code.exe")
	saved2, bumped, err := st.AddOrBump(c2, p2, nil)
	if err != nil || bumped {
		t.Fatalf("AddOrBump c2: err=%v bumped=%v", err, bumped)
	}

	// Duplicate alpha should bump it above beta without creating a third clip.
	dup1, bumped, err := st.AddOrBump(c1, p1, nil)
	if err != nil || !bumped {
		t.Fatalf("AddOrBump dup1: err=%v bumped=%v", err, bumped)
	}
	if dup1.ID != saved1.ID || st.Count() != 2 {
		t.Fatalf("dup1.ID=%d saved1.ID=%d count=%d", dup1.ID, saved1.ID, st.Count())
	}
	list := st.List()
	if list[0].ID != saved1.ID || list[1].ID != saved2.ID {
		t.Fatalf("unexpected order after bump: %d, %d", list[0].ID, list[1].ID)
	}

	// Pin beta -> beta moves to top.
	if err := st.SetPinned(saved2.ID, true); err != nil {
		t.Fatalf("SetPinned: %v", err)
	}
	if err := st.UpdateTag(saved2.ID, "deploy-cmd"); err != nil {
		t.Fatalf("UpdateTag: %v", err)
	}
	list = st.List()
	if list[0].ID != saved2.ID || !list[0].Pinned || list[0].QuickPasteTag != "deploy-cmd" {
		t.Fatalf("unexpected top item after pin/tag: %+v", list[0])
	}

	// Edit alpha text to a long >4KB text and verify ReadFullText loads blob.
	longText := strings.Repeat("hello-world-", 500) // 6000 bytes
	edited, err := st.UpdateText(saved1.ID, longText)
	if err != nil {
		t.Fatalf("UpdateText: %v", err)
	}
	if !edited.TextTruncated {
		t.Fatal("expected TextTruncated=true for 6000-byte text")
	}
	full, err := st.ReadFullText(&edited)
	if err != nil || full != longText {
		t.Fatalf("ReadFullText mismatch: err=%v len=%d", err, len(full))
	}

	// Simulate crash by closing raw WAL without compacting and appending a partial JSON line.
	if err := st.wal.Close(); err != nil {
		t.Fatalf("close raw wal: %v", err)
	}
	st.wal = nil
	walPath := filepath.Join(dir, walFileName)
	f, err := os.OpenFile(walPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open wal to corrupt tail: %v", err)
	}
	_, _ = f.WriteString(`{"op":"ADD","clip":{"id":999,"description":"truncated`)
	_ = f.Close()

	// Reopen should recover cleanly and auto-compact away the corrupted tail.
	st2, err := Open(Options{
		DataDir:  dir,
		MaxClips: 100,
		NowFunc:  clock,
	})
	if err != nil {
		t.Fatalf("reopen after crash: %v", err)
	}
	defer st2.Close()

	if st2.Count() != 2 {
		t.Fatalf("expected 2 clips after recovery, got %d", st2.Count())
	}
	got2, ok := st2.Get(saved2.ID)
	if !ok || !got2.Pinned || got2.QuickPasteTag != "deploy-cmd" {
		t.Fatalf("recovered clip2 mismatch: %+v", got2)
	}
	got1, ok := st2.Get(saved1.ID)
	if !ok {
		t.Fatal("missing recovered clip1")
	}
	full2, err := st2.ReadFullText(&got1)
	if err != nil || full2 != longText {
		t.Fatalf("recovered long text mismatch: err=%v len=%d", err, len(full2))
	}

	// Delete clip1 and compact -> orphan blob GC should remove its blob.
	oldBlobHash := got1.Formats[0].BlobHash
	if err := st2.Delete(saved1.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := st2.Compact(); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if _, err := st2.blobs.Get(oldBlobHash, "txt"); err == nil {
		t.Fatalf("expected orphan blob %s to be GC'd", oldBlobHash)
	}
}

func TestStorePruningPreservesPinned(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	step := 0
	clock := func() time.Time {
		step++
		return base.Add(time.Duration(step) * time.Minute)
	}

	st, err := Open(Options{
		DataDir:  dir,
		MaxClips: 3,
		MaxDays:  0,
		NowFunc:  clock,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	c0, p0 := makeTextClip("pinned-old", "app.exe")
	s0, _, err := st.AddOrBump(c0, p0, nil)
	if err != nil {
		t.Fatalf("AddOrBump pinned: %v", err)
	}
	if err := st.SetPinned(s0.ID, true); err != nil {
		t.Fatalf("SetPinned: %v", err)
	}

	for i := 1; i <= 5; i++ {
		c, p := makeTextClip(fmt.Sprintf("item-%d", i), "app.exe")
		if _, _, err := st.AddOrBump(c, p, nil); err != nil {
			t.Fatalf("AddOrBump %d: %v", i, err)
		}
	}

	// 1 pinned + 3 non-pinned = 4 total.
	if st.Count() != 4 {
		t.Fatalf("expected 4 clips (1 pinned + 3 max), got %d", st.Count())
	}
	if _, ok := st.Get(s0.ID); !ok {
		t.Fatal("pinned item was evicted")
	}
}

func BenchmarkStoreColdLoad5000(b *testing.B) {
	dir := b.TempDir()
	st, err := Open(Options{
		DataDir:         dir,
		MaxClips:        10000,
		CompactAfterOps: 10000,
	})
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 5000; i++ {
		c, p := makeTextClip(fmt.Sprintf("benchmark clipboard entry #%d with sample payload", i), "code.exe")
		if _, _, err := st.AddOrBump(c, p, nil); err != nil {
			b.Fatal(err)
		}
	}
	if err := st.Compact(); err != nil {
		b.Fatal(err)
	}
	_ = st.Close()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s, err := Open(Options{DataDir: dir, MaxClips: 10000})
		if err != nil {
			b.Fatal(err)
		}
		_ = s.Close()
	}
}
