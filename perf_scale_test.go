package cpself_test

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"cp-self/internal/config"
	"cp-self/internal/imgcodec"
	"cp-self/internal/model"
	"cp-self/internal/search"
	"cp-self/internal/store"
)

func TestScale1To2GB(t *testing.T) {
	if os.Getenv("CP_SELF_PERF") != "1" {
		t.Skip("set CP_SELF_PERF=1 to run 1.8GB scale performance test")
	}

	// Use real ext4 filesystem under build/perf-tmp (not tmpfs RAM disk) for realistic disk I/O.
	baseDir := filepath.Join("build", "perf-tmp")
	_ = os.RemoveAll(baseDir)
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		t.Fatalf("mkdir perf dir: %v", err)
	}
	defer func() {
		_ = os.RemoveAll(baseDir)
	}()

	const (
		numShortText = 11000
		numLongText  = 2000 // ~200KB each -> ~400MB text blobs
		numImages    = 2000 // ~720KB each -> ~1.44GB image blobs
		totalClips   = numShortText + numLongText + numImages
	)

	t.Logf("Perf data dir (ext4): %s", baseDir)
	t.Logf("Generating realistic dataset: %d short texts + %d long texts (~400MB) + %d PNG images (~1.44GB) = %d clips...",
		numShortText, numLongText, numImages, totalClips)

	genStart := time.Now()
	st, err := store.Open(store.Options{
		DataDir:         baseDir,
		MaxClips:        50000,
		MaxDays:         365,
		MaxBlobMB:       4096,
		CompactAfterOps: 100000, // compact once explicitly after seeding
	})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	bulk := st.BeginBulk()

	// Build one real thumbnail PNG (~4KB) reused with unique salt so each image has a valid PNG thumb.
	sampleThumbImg := image.NewNRGBA(image.Rect(0, 0, 160, 56))
	for y := 0; y < 56; y++ {
		for x := 0; x < 160; x++ {
			sampleThumbImg.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y * 4), B: 180, A: 255})
		}
	}
	baseThumbPNG, err := imgcodec.EncodePNG(sampleThumbImg)
	if err != nil {
		t.Fatalf("encode base thumb: %v", err)
	}

	// 1. Seed 11,000 short texts (300B ~ 3.5KB each)
	apps := []string{"code.exe", "chrome.exe", "WindowsTerminal.exe", "WeChat.exe", "notepad.exe", "msedge.exe"}
	for i := 0; i < numShortText; i++ {
		var b strings.Builder
		fmt.Fprintf(&b, "Entry #%05d [%s] service=order-api latency=%dms ", i, apps[i%len(apps)], (i*17)%450)
		if i%120 == 0 {
			fmt.Fprintf(&b, "ERROR connection timeout to 10.20.%d.%d port 5432 retry=%d\n", (i/120)%255, i%255, i%5)
		}
		if i%250 == 0 {
			b.WriteString("中文排查记录：数据库连接池耗尽，检查配置与超时参数。\n")
		}
		// Pad to realistic 300B - 2.5KB code/log snippet
		rep := 3 + (i % 25)
		for r := 0; r < rep; r++ {
			fmt.Fprintf(&b, "func handleRequest_%d_%d(ctx context.Context) error { return nil }\n", i, r)
		}
		txt := b.String()
		inline, truncated := model.TruncateInlineText(txt)
		clip := model.Clip{
			Kind:          model.KindText,
			ContentHash:   store.HashText(txt),
			Description:   model.BuildTextDescription(txt, model.MaxDescriptionRunes),
			InlineText:    inline,
			TextTruncated: truncated,
			SourceApp:     apps[i%len(apps)],
		}
		if i%500 == 0 {
			clip.QuickPasteTag = fmt.Sprintf("deploy-tag-%d", i/500)
		}
		if _, err := bulk.AddWithPayloads(clip, map[string][]byte{model.FormatUnicodeText: []byte(txt)}, nil); err != nil {
			t.Fatalf("add short text %d: %v", i, err)
		}
	}

	// 2. Seed 2,000 long texts (~200KB each -> ~400MB)
	longPad := strings.Repeat("2026-12-18 10:12:33 INFO worker.pool processed batch_size=256 status=OK trace_id=abcdef0123456789\n", 2000) // ~200KB
	for i := 0; i < numLongText; i++ {
		var b strings.Builder
		b.Grow(len(longPad) + 256)
		fmt.Fprintf(&b, "LONG_LOG_HEADER #%04d host=node-%03d\n", i, i%100)
		b.WriteString(longPad)
		if i%400 == 0 {
			fmt.Fprintf(&b, "\nDEEP_TAIL_MARKER_CRITICAL_%04d: 192.168.88.%d\n", i, i%250)
		} else {
			fmt.Fprintf(&b, "\nTAIL_SEQ_%04d\n", i)
		}
		txt := b.String()
		inline, truncated := model.TruncateInlineText(txt)
		clip := model.Clip{
			Kind:          model.KindText,
			ContentHash:   store.HashText(txt),
			Description:   model.BuildTextDescription(txt, model.MaxDescriptionRunes),
			InlineText:    inline,
			TextTruncated: truncated,
			SourceApp:     "WindowsTerminal.exe",
		}
		if _, err := bulk.AddWithPayloads(clip, map[string][]byte{model.FormatUnicodeText: []byte(txt)}, nil); err != nil {
			t.Fatalf("add long text %d: %v", i, err)
		}
	}

	// 3. Seed 2,000 PNG image blobs (~720KB each -> ~1.44GB)
	// Use a reusable 720KB incompressible buffer stamped with unique 8-byte header per image
	// so every image has a unique SHA-256 blob on disk (zero accidental dedup!).
	// Also keep 5 real valid 1920x1080 PNG screenshots for true decode/preview timing.
	imgPayload := make([]byte, 720*1024)
	if _, err := rand.Read(imgPayload); err != nil {
		t.Fatalf("rand read: %v", err)
	}
	realFullHD := makeRealistic1080pImage()
	realFullHDPNG, err := imgcodec.EncodePNG(realFullHD)
	if err != nil {
		t.Fatalf("encode 1080p png: %v", err)
	}
	realFullHDThumb, _, _, err := imgcodec.MakeThumbnailPNG(realFullHD, 160, 56)
	if err != nil {
		t.Fatalf("make 1080p thumb: %v", err)
	}

	for i := 0; i < numImages; i++ {
		var pngBytes []byte
		var thumbBytes []byte
		if i < 5 {
			// Real valid 1920x1080 PNG with slight pixel tweak for unique hash
			realFullHD.SetNRGBA(i, 0, color.NRGBA{R: uint8(i * 40), G: 120, B: 200, A: 255})
			pngBytes, _ = imgcodec.EncodePNG(realFullHD)
			thumbBytes = realFullHDThumb
		} else {
			binary.LittleEndian.PutUint64(imgPayload[:8], uint64(i+1))
			pngBytes = imgPayload
			// Append unique PNG comment-like trailing bytes? Keep valid thumb PNG shared or unique:
			thumbBytes = baseThumbPNG
		}
		clip := model.Clip{
			Kind:        model.KindImage,
			ContentHash: fmt.Sprintf("img:perf-%05d", i),
			Description: model.BuildImageDescription(1920, 1080, int64(len(pngBytes))),
			SourceApp:   apps[i%len(apps)],
			ImageWidth:  1920,
			ImageHeight: 1080,
		}
		if i%200 == 0 {
			clip.QuickPasteTag = fmt.Sprintf("报错截图-%d", i/200)
		}
		if _, err := bulk.AddWithPayloads(clip, map[string][]byte{model.FormatPNG: pngBytes}, thumbBytes); err != nil {
			t.Fatalf("add image %d: %v", i, err)
		}
	}

	// Commit bulk session (sorts + writes single atomic snapshot + runs Blob GC)
	tCompactInitial := time.Now()
	if _, _, err := bulk.Commit(false); err != nil {
		t.Fatalf("bulk commit: %v", err)
	}
	initialCompactDur := time.Since(tCompactInitial)
	_ = st.Close()
	t.Logf("Bulk-seeded 1.85GB dataset in %v (Commit+Compact+GC: %v)", time.Since(genStart).Round(time.Millisecond), initialCompactDur.Round(time.Millisecond))

	// Measure exact on-disk sizes
	totalBytes, fileCount := dirStats(baseDir)
	snapInfo, _ := os.Stat(filepath.Join(baseDir, "index.snapshot.json"))
	t.Logf("=== DISK FOOTPRINT ===")
	t.Logf("Total dir size : %.2f GB (%d MB), total files: %d", float64(totalBytes)/(1024*1024*1024), totalBytes/(1024*1024), fileCount)
	if snapInfo != nil {
		t.Logf("Snapshot JSON  : %.2f MB", float64(snapInfo.Size())/(1024*1024))
	}
	t.Logf("Real 1080p PNG : %.1f KB (thumb: %.1f KB)", float64(len(realFullHDPNG))/1024, float64(len(realFullHDThumb))/1024)

	// Measure Cold Start + Memory
	runtime.GC()
	var mBefore, mAfter runtime.MemStats
	runtime.ReadMemStats(&mBefore)

	tOpen := time.Now()
	st2, err := store.Open(store.Options{
		DataDir:         baseDir,
		MaxClips:        50000,
		MaxDays:         365,
		MaxBlobMB:       4096,
		CompactAfterOps: 500,
	})
	if err != nil {
		t.Fatalf("cold open: %v", err)
	}
	defer st2.Close()
	coldOpenDur := time.Since(tOpen)

	runtime.GC()
	runtime.ReadMemStats(&mAfter)
	t.Logf("=== COLD START & MEMORY (15,000 clips, %.2f GB on disk) ===", float64(totalBytes)/(1024*1024*1024))
	t.Logf("store.Open() cold load : %v", coldOpenDur.Round(time.Microsecond))
	t.Logf("Loaded clip count      : %d", st2.Count())
	t.Logf("HeapAlloc after GC     : %.2f MB (delta: %.2f MB)", float64(mAfter.HeapAlloc)/(1024*1024), float64(int64(mAfter.HeapAlloc)-int64(mBefore.HeapAlloc))/(1024*1024))
	t.Logf("HeapInuse after GC     : %.2f MB", float64(mAfter.HeapInuse)/(1024*1024))

	// Measure store.Snapshot() (cached O(1) used by UI) vs store.List() (deep copy)
	clips := st2.Snapshot() // warm once
	tSnap := time.Now()
	for i := 0; i < 1000; i++ {
		clips = st2.Snapshot()
	}
	snapAvg := time.Since(tSnap) / 1000

	tList := time.Now()
	for i := 0; i < 10; i++ {
		_ = st2.List()
	}
	listAvg := time.Since(tList) / 10
	t.Logf("=== IN-MEMORY LIST & SEARCH LATENCY (avg over 10 runs) ===")
	t.Logf("store.Snapshot() cached UI view   : %v (15k clips, O(1))", snapAvg)
	t.Logf("store.List() deep copy (15k clips): %v", listAvg.Round(time.Microsecond))

	runSearch := func(label, q string, opts search.Options, runs int) {
		var last search.QueryResult
		start := time.Now()
		for i := 0; i < runs; i++ {
			last = search.Execute(context.Background(), clips, q, opts, st2.ReadFullText)
		}
		avg := time.Since(start) / time.Duration(runs)
		t.Logf("  %-42s -> %v  (hits=%d, err=%v)", label, avg.Round(time.Microsecond), len(last.Items), last.CompileErr)
	}

	runSearch("Filter /img (kind only)", "/img", search.Options{Mode: config.SearchModeWildcard}, 10)
	runSearch("Wildcard: error* timeout !debug", "error* timeout !debug", search.Options{Mode: config.SearchModeWildcard}, 10)
	runSearch("Contains: connection timeout", "connection timeout", search.Options{Mode: config.SearchModeContains}, 10)
	runSearch("RegEx IP: \\b\\d{1,3}(\\.\\d{1,3}){3}\\b", `\b\d{1,3}(\.\d{1,3}){3}\b`, search.Options{Mode: config.SearchModeRegex}, 10)
	runSearch("RegEx: error.*5432", `error.*5432`, search.Options{Mode: config.SearchModeRegex}, 10)
	runSearch("RegEx invalid: ^err(or", `^err(or`, search.Options{Mode: config.SearchModeRegex}, 10)
	runSearch("Tag /q: 报错截图", "/q 报错截图", search.Options{Mode: config.SearchModeWildcard}, 10)
	runSearch("Image+App: /img wechat", "/img wechat", search.Options{Mode: config.SearchModeWildcard}, 10)

	// Full-text /f search across 400MB of truncated text blobs on disk!
	t.Logf("=== FULL-TEXT /f DISK BLOB SEARCH (~400 MB across 2,000 long text blobs) ===")
	tFull := time.Now()
	resFull := search.Execute(context.Background(), clips, `/f /r DEEP_TAIL_MARKER_CRITICAL_\d+`, search.Options{Mode: config.SearchModeWildcard}, st2.ReadFullText)
	t.Logf("  /f /r regex scan ALL 400MB blobs        -> %v (hits=%d)", time.Since(tFull).Round(time.Millisecond), len(resFull.Items))

	ctxCancel, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	tCancel := time.Now()
	resCancel := search.Execute(ctxCancel, clips, `/f /r DEEP_TAIL_MARKER_CRITICAL_\d+`, search.Options{Mode: config.SearchModeWildcard}, st2.ReadFullText)
	cancel()
	t.Logf("  /f with 50ms debounce cancel timeout    -> %v (partial hits=%d)", time.Since(tCancel).Round(time.Millisecond), len(resCancel.Items))

	// Measure live capture & write operations on 1.85GB store
	t.Logf("=== LIVE CAPTURE, IMAGE CODEC & MAINTENANCE ===")
	tAddTxt := time.Now()
	newTxt := "new clipboard text captured during heavy 1.8GB usage"
	newClip := model.Clip{
		Kind:        model.KindText,
		ContentHash: store.HashText(newTxt),
		Description: newTxt,
		InlineText:  newTxt,
		SourceApp:   "code.exe",
	}
	_, _, err = st2.AddOrBump(newClip, map[string][]byte{model.FormatUnicodeText: []byte(newTxt)}, nil)
	if err != nil {
		t.Fatalf("live add text: %v", err)
	}
	t.Logf("AddOrBump (new text + WAL fsync)          -> %v", time.Since(tAddTxt).Round(time.Microsecond))

	tBump := time.Now()
	_, bumped, err := st2.AddOrBump(newClip, map[string][]byte{model.FormatUnicodeText: []byte(newTxt)}, nil)
	if err != nil || !bumped {
		t.Fatalf("live bump: err=%v bumped=%v", err, bumped)
	}
	t.Logf("AddOrBump (duplicate bump + WAL fsync)    -> %v", time.Since(tBump).Round(time.Microsecond))

	// Full 1920x1080 screenshot capture pipeline (EncodeDIB -> DecodeDIB -> EncodePNG -> Thumbnail -> Store)
	dib1080, _ := imgcodec.EncodeDIB(realFullHD)
	tShot := time.Now()
	decImg, err := imgcodec.DecodeDIB(dib1080)
	if err != nil {
		t.Fatalf("DecodeDIB 1080p: %v", err)
	}
	tDec := time.Since(tShot)
	encPNG, _ := imgcodec.EncodePNG(decImg)
	tPNG := time.Since(tShot) - tDec
	thPNG, _, _, _ := imgcodec.MakeThumbnailPNG(decImg, 160, 56)
	tThumb := time.Since(tShot) - tDec - tPNG
	shotClip := model.Clip{
		Kind:        model.KindImage,
		ContentHash: "img:" + imgcodec.PixelHash(decImg),
		Description: model.BuildImageDescription(1920, 1080, int64(len(encPNG))),
		SourceApp:   "SnippingTool.exe",
		ImageWidth:  1920,
		ImageHeight: 1080,
	}
	_, _, err = st2.AddOrBump(shotClip, map[string][]byte{model.FormatPNG: encPNG}, thPNG)
	if err != nil {
		t.Fatalf("add 1080p shot: %v", err)
	}
	tStore := time.Since(tShot) - tDec - tPNG - tThumb
	t.Logf("1920x1080 screenshot pipeline total       -> %v (DecodeDIB=%v, EncodePNG=%v, Thumb=%v, Store=%v)",
		time.Since(tShot).Round(time.Millisecond),
		tDec.Round(time.Millisecond), tPNG.Round(time.Millisecond),
		tThumb.Round(time.Millisecond), tStore.Round(time.Millisecond))

	// F3 full-image preview decode latency
	tPrev := time.Now()
	loadedPNG, err := st2.ReadFormatBlob(&shotClip, model.FormatPNG)
	if err != nil {
		// Use saved clip's format entry
		latest := st2.List()[0]
		loadedPNG, err = st2.ReadFormatBlob(&latest, model.FormatPNG)
	}
	if err == nil {
		prevImg, _ := imgcodec.DecodePNG(loadedPNG)
		_ = imgcodec.CompositeBGRA32BottomUp(prevImg, 30, 31, 34)
	}
	t.Logf("F3 preview load+decode+BGRA (1920x1080)   -> %v", time.Since(tPrev).Round(time.Millisecond))

	// Steady-state Compact + Blob GC over 1.85GB / 17,000 files
	tComp := time.Now()
	if err := st2.Compact(); err != nil {
		t.Fatalf("steady compact: %v", err)
	}
	t.Logf("store.Compact() + Blob GC (1.85GB, 15k)   -> %v", time.Since(tComp).Round(time.Millisecond))
}

func makeRealistic1080pImage() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 1920, 1080))
	for y := 0; y < 1080; y++ {
		for x := 0; x < 1920; x++ {
			// Simulate UI panels + text-like high-frequency strips
			r := uint8(30 + (x/120)*15)
			g := uint8(34 + (y/90)*12)
			b := uint8(42 + ((x+y)/200)*10)
			if (y%24 < 12) && (x%16 < 10) && x > 200 && x < 1700 {
				r, g, b = 220, 224, 232
			}
			off := y*img.Stride + x*4
			img.Pix[off] = r
			img.Pix[off+1] = g
			img.Pix[off+2] = b
			img.Pix[off+3] = 255
		}
	}
	return img
}

func dirStats(root string) (int64, int) {
	var total int64
	var count int
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil {
			total += info.Size()
			count++
		}
		return nil
	})
	return total, count
}
