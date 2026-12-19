package cpself_test

import (
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"cp-self/internal/clipboard"
	"cp-self/internal/config"
	"cp-self/internal/hotkey"
	"cp-self/internal/imgcodec"
	"cp-self/internal/model"
	"cp-self/internal/search"
	"cp-self/internal/store"
)

// TestE2EBasicOperations exercises every core user workflow end-to-end:
// capture/dedup, rich text, large text, image DIB/PNG/thumbnail round-trip,
// file list HDROP round-trip, pin/unpin & prune protection, edit text/tag,
// paste history marking, delete, WAL persistence & restart reload, all search
// modes + inline commands + UTF-8 highlight spans, and config/hotkey validation.
func TestE2EBasicOperations(t *testing.T) {
	dataDir := t.TempDir()

	// 1. Config & custom hotkey persistence
	cfgPath := filepath.Join(dataDir, config.ConfigFileName)
	cfg := config.Default()
	cfg.Hotkeys.ToggleWindow = "Ctrl+Alt+V"
	cfg.Hotkeys.ToggleImages = "Alt+3"
	cfg.Hotkeys.PastePlainLast = "Ctrl+Shift+V"
	cfg.UI.Theme = config.ThemeLight
	cfg.Storage.MaxClips = 5 // small cap to test pin protection on prune
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatalf("config.Save failed: %v", err)
	}
	loadedCfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load failed: %v", err)
	}
	if loadedCfg.Hotkeys.ToggleWindow != "Ctrl+Alt+V" || loadedCfg.UI.Theme != config.ThemeLight {
		t.Fatalf("config round-trip mismatch: %+v", loadedCfg)
	}
	if got := loadedCfg.PasteKeysForProcess("windowsterminal.exe"); got != "Ctrl+Shift+V" {
		t.Fatalf("expected terminal override Ctrl+Shift+V, got %q", got)
	}
	if got := loadedCfg.PasteKeysForProcess("notepad.exe"); got != "Ctrl+V" {
		t.Fatalf("expected default paste Ctrl+V, got %q", got)
	}
	// Privacy filter checks
	if !loadedCfg.ShouldIgnoreProcess("KeePass.exe") {
		t.Fatalf("expected KeePass.exe to be ignored by default privacy list")
	}
	if loadedCfg.ShouldIgnoreProcess("code.exe") {
		t.Fatalf("code.exe should not be ignored")
	}

	// Validate hotkey specs (valid + rejected invalid combos)
	for _, valid := range []string{"Alt+2", "Ctrl+Shift+Space", "Ctrl+`", "F9", "Win+Alt+V"} {
		sp, err := hotkey.Parse(valid)
		if err != nil || sp.IsEmpty() {
			t.Fatalf("expected valid hotkey %q, got err=%v", valid, err)
		}
	}
	for _, invalid := range []string{"A", "Ctrl+Shift", "Ctrl+NonExistentKey"} {
		if _, err := hotkey.Parse(invalid); err == nil {
			t.Fatalf("expected invalid hotkey %q to fail", invalid)
		}
	}

	// 2. Open store and add diverse clipboard entries
	st, err := store.Open(store.Options{
		DataDir:         dataDir,
		MaxClips:        loadedCfg.Storage.MaxClips,
		MaxDays:         loadedCfg.Storage.MaxDays,
		MaxBlobMB:       loadedCfg.Storage.MaxBlobMB,
		CompactAfterOps: 50,
	})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}

	// 2a. Plain + Rich (HTML/RTF) text with Tab and Chinese characters
	richText := "第一行\t包含Tab\t关键字Alpha_Beta\n第二行 https://example.local/api"
	richClip, bumped, err := st.AddOrBump(model.Clip{
		Kind:        model.KindText,
		ContentHash: store.HashText(richText),
		Description: model.BuildTextDescription(richText, model.MaxDescriptionRunes),
		InlineText:  richText,
		SourceApp:   "chrome.exe",
	}, map[string][]byte{
		model.FormatUnicodeText: []byte(richText),
		model.FormatHTML:        []byte("<b>Alpha_Beta</b>"),
		model.FormatRTF:         []byte(`{\rtf1 Alpha_Beta}`),
	}, nil)
	if err != nil || bumped {
		t.Fatalf("add rich text failed: err=%v bumped=%v", err, bumped)
	}
	if !richClip.HasFormat(model.FormatHTML) || !richClip.HasFormat(model.FormatRTF) {
		t.Fatalf("expected HTML and RTF formats recorded on clip")
	}

	// 2b. Duplicate copy deduplication & bump
	dupClip, bumped, err := st.AddOrBump(model.Clip{
		Kind:        model.KindText,
		ContentHash: store.HashText(richText),
		Description: model.BuildTextDescription(richText, model.MaxDescriptionRunes),
		InlineText:  richText,
		SourceApp:   "chrome.exe",
	}, map[string][]byte{
		model.FormatUnicodeText: []byte(richText),
	}, nil)
	if err != nil || !bumped || dupClip.ID != richClip.ID {
		t.Fatalf("expected duplicate to bump same clip ID=%d, got id=%d bumped=%v err=%v", richClip.ID, dupClip.ID, bumped, err)
	}

	// 2c. Large text (>32KB) whose tail keyword is only in disk blob (tests /f full-text search)
	longBody := strings.Repeat("普通日志前缀数据 line=12345\n", 2000) + "TAIL_SECRET_NEEDLE_98765"
	inlineLong, trunc := model.TruncateInlineText(longBody)
	if !trunc {
		t.Fatalf("expected long text to be truncated in InlineText")
	}
	longClip, _, err := st.AddOrBump(model.Clip{
		Kind:          model.KindText,
		ContentHash:   store.HashText(longBody),
		Description:   model.BuildTextDescription(longBody, model.MaxDescriptionRunes),
		InlineText:    inlineLong,
		TextTruncated: trunc,
		SourceApp:     "notepad.exe",
	}, map[string][]byte{
		model.FormatUnicodeText: []byte(longBody),
	}, nil)
	if err != nil {
		t.Fatalf("add long text failed: %v", err)
	}

	// 2d. Image capture round-trip: NRGBA -> CF_DIB -> DecodeDIB -> PNG + Thumbnail -> Store -> Read -> CF_DIB
	srcImg := image.NewNRGBA(image.Rect(0, 0, 120, 60))
	for y := 0; y < 60; y++ {
		for x := 0; x < 120; x++ {
			srcImg.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 2), G: uint8(y * 4), B: 180, A: 255})
		}
	}
	dibBytes, err := imgcodec.EncodeDIB(srcImg)
	if err != nil {
		t.Fatalf("EncodeDIB failed: %v", err)
	}
	decodedImg, err := imgcodec.DecodeDIB(dibBytes)
	if err != nil {
		t.Fatalf("DecodeDIB failed: %v", err)
	}
	if imgcodec.PixelHash(decodedImg) != imgcodec.PixelHash(srcImg) {
		t.Fatalf("DIB encode/decode altered pixels")
	}
	pngBytes, err := imgcodec.EncodePNG(decodedImg)
	if err != nil {
		t.Fatalf("EncodePNG failed: %v", err)
	}
	thumbPNG, tw, th, err := imgcodec.MakeThumbnailPNG(decodedImg, 160, 56)
	if err != nil || tw <= 0 || th <= 0 || len(thumbPNG) == 0 {
		t.Fatalf("MakeThumbnailPNG failed: tw=%d th=%d err=%v", tw, th, err)
	}
	imgClip, _, err := st.AddOrBump(model.Clip{
		Kind:        model.KindImage,
		ContentHash: "img:" + imgcodec.PixelHash(decodedImg),
		Description: model.BuildImageDescription(120, 60, int64(len(pngBytes))),
		SourceApp:   "snippingtool.exe",
		ImageWidth:  120,
		ImageHeight: 60,
	}, map[string][]byte{
		model.FormatPNG: pngBytes,
	}, thumbPNG)
	if err != nil {
		t.Fatalf("add image clip failed: %v", err)
	}

	// 2e. File list (CF_HDROP) capture & restore round-trip
	sampleFiles := []string{`C:\Users\demo\项目报告 2026.pdf`, `D:\资料\logo.png`}
	rawHDROP := buildTestHDROP(sampleFiles)
	parsedFiles, err := clipboard.ParseHDROP(rawHDROP)
	if err != nil || len(parsedFiles) != 2 || parsedFiles[0] != sampleFiles[0] || parsedFiles[1] != sampleFiles[1] {
		t.Fatalf("ParseHDROP round-trip failed: got=%v err=%v", parsedFiles, err)
	}
	joinedFiles := strings.Join(parsedFiles, "\r\n")
	fileClip, _, err := st.AddOrBump(model.Clip{
		Kind:        model.KindFiles,
		ContentHash: store.HashFiles(parsedFiles),
		Description: model.BuildFilesDescription(parsedFiles),
		InlineText:  joinedFiles,
		SourceApp:   "explorer.exe",
		FileCount:   len(parsedFiles),
	}, map[string][]byte{
		model.FormatHDROP:       rawHDROP,
		model.FormatUnicodeText: []byte(joinedFiles),
	}, nil)
	if err != nil {
		t.Fatalf("add file clip failed: %v", err)
	}

	// 3. Pin, Edit Tag, Edit Text, MarkPasted
	if err := st.SetPinned(imgClip.ID, true); err != nil {
		t.Fatalf("SetPinned failed: %v", err)
	}
	if err := st.UpdateTag(imgClip.ID, "架构图-首页"); err != nil {
		t.Fatalf("UpdateTag failed: %v", err)
	}
	if err := st.MarkPasted(richClip.ID, false); err != nil {
		t.Fatalf("MarkPasted failed: %v", err)
	}
	updatedText := "已编辑文本\tAlpha_Beta\t#1E90FF"
	editedClip, err := st.UpdateText(richClip.ID, updatedText)
	if err != nil || !strings.Contains(editedClip.Description, "已编辑文本") {
		t.Fatalf("UpdateText failed: clip=%+v err=%v", editedClip, err)
	}

	// 4. Search across ALL modes, filters, inline prefixes, and UTF-8 span safety
	clips := st.Snapshot()
	if len(clips) != 4 {
		t.Fatalf("expected 4 clips in snapshot, got %d", len(clips))
	}
	if clips[0].ID != imgClip.ID || !clips[0].Pinned {
		t.Fatalf("expected pinned image clip first, got ID=%d pinned=%v", clips[0].ID, clips[0].Pinned)
	}

	// 4a. Wildcard boolean (AND / OR / NOT / *)
	res := search.Execute(context.Background(), clips, "已编辑* Alpha* !不存在词", search.Options{
		Mode: config.SearchModeWildcard,
	}, st.ReadFullText)
	if len(res.Items) != 1 || res.Items[0].Clip.ID != richClip.ID {
		t.Fatalf("wildcard search failed: got %d items", len(res.Items))
	}
	// Verify every highlight span is valid UTF-8 boundary and within Description
	for _, sp := range res.Items[0].MatchSpans {
		desc := res.Items[0].Clip.Description
		if sp[0] < 0 || sp[1] > len(desc) || sp[0] >= sp[1] {
			t.Fatalf("invalid span %v for desc len %d", sp, len(desc))
		}
		if !utf8.ValidString(desc[sp[0]:sp[1]]) {
			t.Fatalf("span %v sliced invalid UTF-8 in %q", sp, desc)
		}
	}

	// 4b. Contains mode (literal regex meta characters must NOT error)
	res = search.Execute(context.Background(), clips, "Alpha_Beta", search.Options{
		Mode:          config.SearchModeContains,
		CaseSensitive: true,
	}, st.ReadFullText)
	if res.CompileErr != nil || len(res.Items) != 1 {
		t.Fatalf("case-sensitive contains search failed: len=%d err=%v", len(res.Items), res.CompileErr)
	}
	resCaseMiss := search.Execute(context.Background(), clips, "alpha_beta", search.Options{
		Mode:          config.SearchModeContains,
		CaseSensitive: true,
	}, st.ReadFullText)
	if len(resCaseMiss.Items) != 0 {
		t.Fatalf("expected 0 hits for wrong case when CaseSensitive=true, got %d", len(resCaseMiss.Items))
	}

	// 4c. RegEx mode (valid + invalid syntax feedback)
	res = search.Execute(context.Background(), clips, `#[0-9A-Fa-f]{6}`, search.Options{
		Mode: config.SearchModeRegex,
	}, st.ReadFullText)
	if res.CompileErr != nil || len(res.Items) != 1 || res.Items[0].Clip.ID != richClip.ID {
		t.Fatalf("regex search failed: len=%d err=%v", len(res.Items), res.CompileErr)
	}
	resBad := search.Execute(context.Background(), clips, `[unclosed`, search.Options{
		Mode: config.SearchModeRegex,
	}, st.ReadFullText)
	if resBad.CompileErr == nil {
		t.Fatalf("expected CompileErr for invalid regex")
	}

	// 4d. Inline /q tag search (finds image by QuickPasteTag), /img, /file, /r, /f full-text
	resQ := search.Execute(context.Background(), clips, "/q 架构图", search.Options{Mode: config.SearchModeWildcard}, st.ReadFullText)
	if len(resQ.Items) != 1 || resQ.Items[0].Clip.ID != imgClip.ID {
		t.Fatalf("/q tag search failed: got %d items", len(resQ.Items))
	}
	resImg := search.Execute(context.Background(), clips, "/img", search.Options{Mode: config.SearchModeWildcard}, st.ReadFullText)
	if len(resImg.Items) != 1 || resImg.Items[0].Clip.ID != imgClip.ID {
		t.Fatalf("/img filter failed: got %d items", len(resImg.Items))
	}
	resPin := search.Execute(context.Background(), clips, "/pin", search.Options{Mode: config.SearchModeWildcard}, st.ReadFullText)
	if len(resPin.Items) != 1 || resPin.Items[0].Clip.ID != imgClip.ID {
		t.Fatalf("/pin filter failed: got %d items", len(resPin.Items))
	}
	resFile := search.Execute(context.Background(), clips, "/file 报告", search.Options{Mode: config.SearchModeWildcard}, st.ReadFullText)
	if len(resFile.Items) != 1 || resFile.Items[0].Clip.ID != fileClip.ID {
		t.Fatalf("/file filter failed: got %d items", len(resFile.Items))
	}
	resInlineRe := search.Execute(context.Background(), clips, `/r 120x60`, search.Options{Mode: config.SearchModeContains}, st.ReadFullText)
	if len(resInlineRe.Items) != 1 || resInlineRe.Items[0].Clip.ID != imgClip.ID {
		t.Fatalf("/r inline regex failed: got %d items", len(resInlineRe.Items))
	}
	// Without /f, tail needle beyond 32KB inline text should not match; with /f it must match
	resNoF := search.Execute(context.Background(), clips, "TAIL_SECRET_NEEDLE_98765", search.Options{Mode: config.SearchModeContains}, st.ReadFullText)
	if len(resNoF.Items) != 0 {
		t.Fatalf("expected 0 hits without /f for truncated tail, got %d", len(resNoF.Items))
	}
	resFull := search.Execute(context.Background(), clips, "/f TAIL_SECRET_NEEDLE_98765", search.Options{Mode: config.SearchModeContains}, st.ReadFullText)
	if len(resFull.Items) != 1 || resFull.Items[0].Clip.ID != longClip.ID || !resFull.Items[0].MatchedInFullText {
		t.Fatalf("/f full-text search failed: %+v", resFull.Items)
	}

	// 5. Prune protection: add 5 more unpinned clips (exceeds MaxClips=5); pinned image MUST survive
	for i := 0; i < 5; i++ {
		txt := strings.Repeat("filler-", i+1) + "item"
		_, _, err := st.AddOrBump(model.Clip{
			Kind:        model.KindText,
			ContentHash: store.HashText(txt),
			Description: txt,
			InlineText:  txt,
		}, map[string][]byte{model.FormatUnicodeText: []byte(txt)}, nil)
		if err != nil {
			t.Fatalf("add filler %d failed: %v", i, err)
		}
	}
	if _, err := st.Prune(); err != nil {
		t.Fatalf("Prune failed: %v", err)
	}
	if _, ok := st.Get(imgClip.ID); !ok {
		t.Fatalf("pinned image clip was erroneously pruned")
	}

	// 6. Delete + Close + Reopen persistence check
	snapBeforeDel := st.Snapshot()
	victimID := snapBeforeDel[len(snapBeforeDel)-1].ID
	if victimID == imgClip.ID {
		victimID = snapBeforeDel[1].ID
	}
	if err := st.Delete(victimID); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close failed: %v", err)
	}

	reopened, err := store.Open(store.Options{
		DataDir:  dataDir,
		MaxClips: loadedCfg.Storage.MaxClips,
	})
	if err != nil {
		t.Fatalf("reopen store failed: %v", err)
	}
	defer reopened.Close()

	if _, exists := reopened.Get(victimID); exists {
		t.Fatalf("deleted clip %d reappeared after restart", victimID)
	}
	gotImg, ok := reopened.Get(imgClip.ID)
	if !ok || !gotImg.Pinned || gotImg.QuickPasteTag != "架构图-首页" {
		t.Fatalf("pinned image metadata lost after restart: ok=%v clip=%+v", ok, gotImg)
	}
	rawBackPNG, err := reopened.ReadFormatBlob(&gotImg, model.FormatPNG)
	if err != nil || len(rawBackPNG) == 0 {
		t.Fatalf("image PNG blob unreadable after restart: err=%v", err)
	}
	if _, err := imgcodec.DecodePNG(rawBackPNG); err != nil {
		t.Fatalf("restored PNG failed to decode: %v", err)
	}

	// 7. Batch delete + Ctrl+Z undo restore (including pinned image blob preservation) + Stats + ClearUnpinned
	snapNow := reopened.Snapshot()
	if len(snapNow) < 2 {
		t.Fatalf("expected at least 2 clips for batch undo test, got %d", len(snapNow))
	}
	batchIDs := []int64{imgClip.ID, snapNow[len(snapNow)-1].ID}
	deletedBatch, err := reopened.DeleteBatch(batchIDs)
	if err != nil || len(deletedBatch) != 2 {
		t.Fatalf("DeleteBatch failed: len=%d err=%v", len(deletedBatch), err)
	}
	if _, exists := reopened.Get(imgClip.ID); exists {
		t.Fatalf("expected deleted image clip to be absent before undo")
	}
	restoredCount, err := reopened.Restore(deletedBatch)
	if err != nil || restoredCount != 2 {
		t.Fatalf("Restore (undo) failed: restored=%d err=%v", restoredCount, err)
	}
	restoredImg, ok := reopened.Get(imgClip.ID)
	if !ok || !restoredImg.Pinned || restoredImg.QuickPasteTag != "架构图-首页" {
		t.Fatalf("restored image clip lost metadata: ok=%v clip=%+v", ok, restoredImg)
	}
	if rawAfterUndo, err := reopened.ReadFormatBlob(&restoredImg, model.FormatPNG); err != nil || len(rawAfterUndo) == 0 {
		t.Fatalf("restored image PNG blob missing after undo: err=%v", err)
	}

	statsBefore := reopened.Stats()
	if statsBefore.TotalClips < 2 || statsBefore.PinnedClips != 1 || statsBefore.TotalBytes <= 0 {
		t.Fatalf("unexpected Stats before clear: %+v", statsBefore)
	}
	cleared, err := reopened.ClearUnpinned()
	if err != nil || cleared != statsBefore.UnpinnedClips {
		t.Fatalf("ClearUnpinned failed: cleared=%d want=%d err=%v", cleared, statsBefore.UnpinnedClips, err)
	}
	statsAfter := reopened.Stats()
	if statsAfter.TotalClips != 1 || statsAfter.PinnedClips != 1 || statsAfter.UnpinnedClips != 0 {
		t.Fatalf("unexpected Stats after ClearUnpinned: %+v", statsAfter)
	}
	rawBackThumb, err := reopened.ReadThumbBlob(&gotImg)
	if err != nil || len(rawBackThumb) == 0 {
		t.Fatalf("image thumb blob unreadable after restart: err=%v", err)
	}
}

func buildTestHDROP(paths []string) []byte {
	var u16 []uint16
	for _, p := range paths {
		u16 = append(u16, utf16.Encode([]rune(p))...)
		u16 = append(u16, 0)
	}
	u16 = append(u16, 0)

	buf := make([]byte, 20+len(u16)*2)
	binary.LittleEndian.PutUint32(buf[0:4], 20) // pFiles offset
	binary.LittleEndian.PutUint32(buf[16:20], 1) // fWide = TRUE
	for i, v := range u16 {
		binary.LittleEndian.PutUint16(buf[20+i*2:22+i*2], v)
	}
	return buf
}
