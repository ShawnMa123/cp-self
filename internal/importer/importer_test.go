package importer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"cp-self/internal/clipboard"
	"cp-self/internal/imgcodec"
	"cp-self/internal/model"
	"cp-self/internal/store"
)

func TestImportSQLiteHistoryStandardAndWAL(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 required to generate real SQLite 3 test fixtures")
	}

	// Create a real ~300KB DIB image to exercise SQLite multi-page overflow BLOB chains (>75 overflow pages).
	sampleImg := image.NewNRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 320; x++ {
			sampleImg.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x * 3) % 256),
				G: uint8((y * 5) % 256),
				B: uint8((x + y) % 256),
				A: 255,
			})
		}
	}
	dibBytes, err := imgcodec.EncodeDIB(sampleImg)
	if err != nil {
		t.Fatalf("EncodeDIB: %v", err)
	}
	expectedImgHash := "img:" + imgcodec.PixelHash(sampleImg)

	pngImg := image.NewNRGBA(image.Rect(0, 0, 48, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 48; x++ {
			pngImg.SetNRGBA(x, y, color.NRGBA{R: 20, G: 180, B: 90, A: 255})
		}
	}
	pngBytes, err := imgcodec.EncodePNG(pngImg)
	if err != nil {
		t.Fatalf("EncodePNG: %v", err)
	}

	hdropBytes := clipboard.BuildHDROP([]string{`C:\work\spec.pdf`, `D:\截图\报错.png`})
	longText := strings.Repeat("长文本溢出页测试_LINE_0123456789\n", 400) // ~14KB -> overflows multiple SQLite pages + triggers TextTruncated
	longUTF16 := clipboard.EncodeUTF16Null(longText)
	richUTF16 := clipboard.EncodeUTF16Null("Hello 富文本世界!")
	htmlPayload := []byte("Version:0.9\r\n<html><body><b>Hello 富文本世界!</b></body></html>")

	for _, walMode := range []bool{false, true} {
		name := "journal_delete"
		if walMode {
			name = "journal_wal"
		}
		t.Run(name, func(t *testing.T) {
			tmp := t.TempDir()
			dbPath := filepath.Join(tmp, "history.db")

			pyScript := `
import base64, json, os, shutil, sqlite3, sys
db_path = sys.argv[1]
wal_mode = sys.argv[2] == "1"
with open(sys.argv[3], "r", encoding="utf-8") as f:
    payload = json.load(f)
dib = base64.b64decode(payload["dib"])
png = base64.b64decode(payload["png"])
hdrop = base64.b64decode(payload["hdrop"])
long_u16 = base64.b64decode(payload["long_u16"])
rich_u16 = base64.b64decode(payload["rich_u16"])
html_raw = base64.b64decode(payload["html_raw"])

conn = sqlite3.connect(db_path)
if wal_mode:
    conn.execute("PRAGMA journal_mode=WAL;")
    conn.execute("PRAGMA wal_autocheckpoint=0;")

conn.execute("""
CREATE TABLE Main (
    lID INTEGER PRIMARY KEY AUTOINCREMENT,
    lDate INTEGER,
    mText TEXT,
    lShortCut INTEGER,
    lDontAutoDelete INTEGER,
    CRC INTEGER,
    bIsGroup INTEGER,
    lParentID INTEGER,
    QuickPasteText TEXT,
    clipOrder REAL,
    clipGroupOrder REAL,
    globalShortCut INTEGER,
    lastPasteDate INTEGER,
    stickyClipOrder REAL
)
""")
conn.execute("""
CREATE TABLE Data (
    lID INTEGER PRIMARY KEY AUTOINCREMENT,
    lParentID INTEGER,
    strClipBoardFormat TEXT,
    ooData BLOB
)
""")

# 1. Group row (should be skipped)
conn.execute("INSERT INTO Main (lID, lDate, mText, bIsGroup) VALUES (1, 1700000001, 'MyGroup', 1)")

# 2. Rich text + HTML + pinned + tag
conn.execute("INSERT INTO Main (lID, lDate, mText, lDontAutoDelete, bIsGroup, QuickPasteText, lastPasteDate, stickyClipOrder) VALUES (2, 1700000100, 'Hello', 1, 0, 'welcome-tag', 1700000200, 5)")
conn.execute("INSERT INTO Data (lParentID, strClipBoardFormat, ooData) VALUES (2, 'CF_UNICODETEXT', ?)", (rich_u16,))
conn.execute("INSERT INTO Data (lParentID, strClipBoardFormat, ooData) VALUES (2, 'HTML Format', ?)", (html_raw,))

# 3. Large CF_DIB screenshot (>300KB, multi-page overflow BLOB)
conn.execute("INSERT INTO Main (lID, lDate, mText, bIsGroup, QuickPasteText) VALUES (3, 1700000300, 'CF_DIB', 0, '架构截图')")
conn.execute("INSERT INTO Data (lParentID, strClipBoardFormat, ooData) VALUES (3, 'CF_DIB', ?)", (dib,))

# 4. Native PNG image
conn.execute("INSERT INTO Main (lID, lDate, mText, bIsGroup) VALUES (4, 1700000400, 'PNG', 0)")
conn.execute("INSERT INTO Data (lParentID, strClipBoardFormat, ooData) VALUES (4, 'PNG', ?)", (png,))

# 5. CF_HDROP file list
conn.execute("INSERT INTO Main (lID, lDate, mText, bIsGroup) VALUES (5, 1700000500, 'files', 0)")
conn.execute("INSERT INTO Data (lParentID, strClipBoardFormat, ooData) VALUES (5, 'CF_HDROP', ?)", (hdrop,))

# 6. Long truncated text (>14KB overflow BLOB)
conn.execute("INSERT INTO Main (lID, lDate, mText, bIsGroup) VALUES (6, 1700000600, 'long', 0)")
conn.execute("INSERT INTO Data (lParentID, strClipBoardFormat, ooData) VALUES (6, 'CF_UNICODETEXT', ?)", (long_u16,))

# 7. Fallback Main.mText with no Data rows
conn.execute("INSERT INTO Main (lID, lDate, mText, bIsGroup) VALUES (7, 1700000700, 'fallback-only-text', 0)")

conn.commit()
if wal_mode:
    shutil.copyfile(db_path, db_path + ".snap")
    shutil.copyfile(db_path + "-wal", db_path + ".snap-wal")
conn.close()
if wal_mode:
    os.replace(db_path + ".snap", db_path)
    os.replace(db_path + ".snap-wal", db_path + "-wal")
`
			fixtureJSON, err := json.Marshal(map[string]string{
				"dib":      base64.StdEncoding.EncodeToString(dibBytes),
				"png":      base64.StdEncoding.EncodeToString(pngBytes),
				"hdrop":    base64.StdEncoding.EncodeToString(hdropBytes),
				"long_u16": base64.StdEncoding.EncodeToString(longUTF16),
				"rich_u16": base64.StdEncoding.EncodeToString(richUTF16),
				"html_raw": base64.StdEncoding.EncodeToString(htmlPayload),
			})
			if err != nil {
				t.Fatalf("marshal fixture: %v", err)
			}
			fixturePath := filepath.Join(tmp, "fixture.json")
			if err := os.WriteFile(fixturePath, fixtureJSON, 0o600); err != nil {
				t.Fatalf("write fixture: %v", err)
			}

			walFlag := "0"
			if walMode {
				walFlag = "1"
			}
			cmd := exec.Command("python3", "-c", pyScript, dbPath, walFlag, fixturePath)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("generate sqlite fixture failed: %v\n%s", err, string(out))
			}

			if walMode {
				if info, err := os.Stat(dbPath + "-wal"); err != nil || info.Size() == 0 {
					t.Fatalf("expected non-empty -wal file for WAL mode test, err=%v", err)
				}
			}

			storeDir := filepath.Join(tmp, "cp-self-data")
			st, err := store.Open(store.Options{DataDir: storeDir})
			if err != nil {
				t.Fatalf("open store: %v", err)
			}
			defer st.Close()

			stats, err := ImportSQLiteHistory(context.Background(), dbPath, st, nil)
			if err != nil {
				t.Fatalf("ImportSQLiteHistory: %v", err)
			}
			if stats.TotalMainRows != 7 || stats.GroupsSkipped != 1 || stats.Imported != 6 || stats.ImagesConverted != 2 || stats.Errors != 0 {
				t.Fatalf("unexpected import stats: %+v", stats)
			}

			clips := st.List()
			if len(clips) != 6 {
				t.Fatalf("expected 6 clips in store, got %d", len(clips))
			}

			// Top item must be pinned rich-text clip with HTML format & tag
			if !clips[0].Pinned || clips[0].QuickPasteTag != "welcome-tag" || !clips[0].HasFormat(model.FormatHTML) {
				t.Fatalf("expected pinned HTML clip at index 0, got %+v", clips[0])
			}
			if clips[0].CreatedAt != 1700000100*1000 {
				t.Fatalf("expected preserved UnixMilli timestamp, got %d", clips[0].CreatedAt)
			}

			// Verify DIB overflow image was converted to pixel-exact PNG + thumbnail
			var foundDIB, foundFiles, foundLong, foundFallback bool
			for i := range clips {
				c := &clips[i]
				switch {
				case c.Kind == model.KindImage && c.QuickPasteTag == "架构截图":
					foundDIB = true
					if c.ImageWidth != 320 || c.ImageHeight != 240 || c.ContentHash != expectedImgHash {
						t.Fatalf("DIB converted clip mismatch: %+v", c)
					}
					if c.ThumbHash == "" {
						t.Fatal("expected generated thumbnail hash for imported DIB image")
					}
					rawPNG, err := st.ReadFormatBlob(c, model.FormatPNG)
					if err != nil {
						t.Fatalf("read imported PNG blob: %v", err)
					}
					dec, err := imgcodec.DecodePNG(rawPNG)
					if err != nil || "img:"+imgcodec.PixelHash(dec) != expectedImgHash {
						t.Fatalf("pixel mismatch on imported DIB->PNG: err=%v", err)
					}
				case c.Kind == model.KindFiles:
					foundFiles = true
					if c.FileCount != 2 || !c.HasFormat(model.FormatHDROP) {
						t.Fatalf("imported files clip mismatch: %+v", c)
					}
				case c.Kind == model.KindText && c.TextTruncated:
					foundLong = true
					full, err := st.ReadFullText(c)
					if err != nil || full != longText {
						t.Fatalf("imported long text mismatch: err=%v len=%d want=%d", err, len(full), len(longText))
					}
				case c.Kind == model.KindText && c.Description == "fallback-only-text":
					foundFallback = true
				}
			}
			if !foundDIB || !foundFiles || !foundLong || !foundFallback {
				t.Fatalf("missing imported kinds: dib=%v files=%v long=%v fallback=%v", foundDIB, foundFiles, foundLong, foundFallback)
			}

			// Re-importing the exact same DB must skip all 6 as duplicates cleanly!
			stats2, err := ImportSQLiteHistory(context.Background(), dbPath, st, nil)
			if err != nil {
				t.Fatalf("re-import: %v", err)
			}
			if stats2.Imported != 0 || stats2.DuplicatesSkipped != 6 {
				t.Fatalf("expected 0 imported / 6 skipped on re-import, got %+v", stats2)
			}
		})
	}
}
