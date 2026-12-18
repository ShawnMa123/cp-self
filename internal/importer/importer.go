package importer

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"strings"
	"time"

	"cp-self/internal/clipboard"
	"cp-self/internal/imgcodec"
	"cp-self/internal/model"
	"cp-self/internal/store"
)

const (
	importThumbMaxW = 160
	importThumbMaxH = 56
)

// Stats reports the outcome of a SQLite history database import.
type Stats struct {
	TotalMainRows     int
	Imported          int
	DuplicatesSkipped int
	GroupsSkipped     int
	ImagesConverted   int
	Errors            int
	Duration          time.Duration
}

// ProgressFunc is invoked periodically during import to report progress.
type ProgressFunc func(stage string, done, total int)

type pendingClip struct {
	order         int
	mainID        int64
	createdAt     int64
	lastPastedAt  int64
	mainText      string
	tag           string
	pinned        bool
	pinOrder      int64

	// Spilled format metadata accumulated while streaming the Data table.
	hasFiles      bool
	filesHash     string
	filesDesc     string
	filesCount    int
	hdropFormat   model.FormatEntry
	filesTxtFmt   model.FormatEntry
	filesInline   string
	filesTrunc    bool

	hasImage      bool
	imgHash       string
	imgDesc       string
	imgW          int
	imgH          int
	pngFormat     model.FormatEntry
	thumbHash     string

	hasText       bool
	textHash      string
	textDesc      string
	textInline    string
	textTrunc     bool
	textFormat    model.FormatEntry
	hasHTML       bool
	htmlFormat    model.FormatEntry
	hasRTF        bool
	rtfFormat     model.FormatEntry
}

// ImportSQLiteHistory streams clips from a Main/Data SQLite 3 history database file
// into st with constant low memory usage (heavy payloads are spilled directly to BlobStore).
// Duplicate items already present in st are safely skipped without overwriting.
func ImportSQLiteHistory(ctx context.Context, dbPath string, st *store.Store, progress ProgressFunc) (Stats, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	start := time.Now()
	var stats Stats

	reader, err := OpenSQLite(dbPath)
	if err != nil {
		return stats, err
	}
	defer reader.Close()

	mainSchema, ok := reader.TableSchema("Main")
	if !ok {
		return stats, fmt.Errorf("database %s does not contain a Main table", dbPath)
	}
	dataSchema, hasDataTable := reader.TableSchema("Data")

	colVal := func(schema *tableSchema, cols []Value, name string) (Value, bool) {
		idx, ok := schema.ColIndex[strings.ToLower(name)]
		if !ok || idx >= len(cols) {
			return Value{}, false
		}
		return cols[idx], true
	}

	// Pass 1: Stream Main table metadata.
	if progress != nil {
		progress("读取历史元数据索引...", 0, 0)
	}
	entriesByID := make(map[int64]*pendingClip, 1024)
	ordered := make([]*pendingClip, 0, 1024)

	err = reader.StreamTable("Main", func(rowid int64, cols []Value) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		stats.TotalMainRows++

		if v, ok := colVal(mainSchema, cols, "bIsGroup"); ok && v.AsInt64() != 0 {
			stats.GroupsSkipped++
			return nil
		}

		id := rowid
		if v, ok := colVal(mainSchema, cols, "lID"); ok && v.Kind == ValInt && v.Int != 0 {
			id = v.Int
		}

		var createdMs int64
		if v, ok := colVal(mainSchema, cols, "lDate"); ok {
			createdMs = normalizeUnixTimestampMs(v.AsInt64())
		}
		var lastPasteMs int64
		if v, ok := colVal(mainSchema, cols, "lastPasteDate"); ok {
			lastPasteMs = normalizeUnixTimestampMs(v.AsInt64())
		}

		var mText string
		if v, ok := colVal(mainSchema, cols, "mText"); ok {
			mText = v.AsString()
		}
		var tag string
		if v, ok := colVal(mainSchema, cols, "QuickPasteText"); ok {
			tag = strings.TrimSpace(v.AsString())
		}

		pinned := false
		var pinOrder int64
		if v, ok := colVal(mainSchema, cols, "stickyClipOrder"); ok && v.AsInt64() > 0 {
			pinned = true
			pinOrder = v.AsInt64()
		}
		if v, ok := colVal(mainSchema, cols, "lDontAutoDelete"); ok && v.AsInt64() > 0 {
			pinned = true
			if pinOrder == 0 {
				pinOrder = 1
			}
		}

		entry := &pendingClip{
			order:        len(ordered),
			mainID:       id,
			createdAt:    createdMs,
			lastPastedAt: lastPasteMs,
			mainText:     mText,
			tag:          tag,
			pinned:       pinned,
			pinOrder:     pinOrder,
		}
		entriesByID[id] = entry
		ordered = append(ordered, entry)
		return nil
	})
	if err != nil {
		stats.Duration = time.Since(start)
		return stats, fmt.Errorf("stream Main table: %w", err)
	}

	// Pass 2: Stream Data table and spill blobs directly into cp-self's content-addressed BlobStore
	// so even 2GB+ databases import with minimal steady-state RAM.
	blobs := st.Blobs()
	if hasDataTable {
		dataCount := 0
		err = reader.StreamTable("Data", func(_ int64, cols []Value) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			dataCount++
			if progress != nil && dataCount%200 == 0 {
				progress("正在流式转换格式与图片...", dataCount, len(ordered))
			}

			parentVal, ok := colVal(dataSchema, cols, "lParentID")
			if !ok {
				return nil
			}
			entry, exists := entriesByID[parentVal.AsInt64()]
			if !exists {
				return nil
			}

			fmtVal, ok := colVal(dataSchema, cols, "strClipBoardFormat")
			if !ok {
				return nil
			}
			fmtName := normalizeLegacyFormatName(fmtVal.AsString())

			dataVal, ok := colVal(dataSchema, cols, "ooData")
			if !ok {
				return nil
			}
			raw := dataVal.AsBytes()
			if len(raw) == 0 {
				return nil
			}

			switch fmtName {
			case model.FormatHDROP:
				paths, pErr := clipboard.ParseHDROP(raw)
				if pErr != nil || len(paths) == 0 {
					return nil
				}
				hHash, hSize, pErr := blobs.PutBulk(raw, store.ExtForFormat(model.FormatHDROP))
				if pErr != nil {
					stats.Errors++
					return nil
				}
				joined := strings.Join(paths, "\r\n")
				tHash, tSize, pErr := blobs.PutBulk([]byte(joined), store.ExtForFormat(model.FormatUnicodeText))
				if pErr != nil {
					stats.Errors++
					return nil
				}
				inline, trunc := model.TruncateInlineText(joined)
				entry.hasFiles = true
				entry.filesHash = store.HashFiles(paths)
				entry.filesDesc = model.BuildFilesDescription(paths)
				entry.filesCount = len(paths)
				entry.filesInline = inline
				entry.filesTrunc = trunc
				entry.hdropFormat = model.FormatEntry{Name: model.FormatHDROP, BlobHash: hHash, Size: hSize}
				entry.filesTxtFmt = model.FormatEntry{Name: model.FormatUnicodeText, BlobHash: tHash, Size: tSize}

			case model.FormatPNG:
				img, decErr := imgcodec.DecodePNG(raw)
				if decErr != nil {
					stats.Errors++
					return nil
				}
				if storeImportedImage(entry, img, raw, blobs) {
					stats.ImagesConverted++
				} else {
					stats.Errors++
				}

			case model.FormatDIB, model.FormatDIBV5:
				if entry.hasImage {
					return nil // already captured PNG for this clip
				}
				img, decErr := imgcodec.DecodeDIB(raw)
				if decErr != nil {
					stats.Errors++
					return nil
				}
				pngBytes, encErr := imgcodec.EncodePNG(img)
				if encErr != nil {
					stats.Errors++
					return nil
				}
				if storeImportedImage(entry, img, pngBytes, blobs) {
					stats.ImagesConverted++
				} else {
					stats.Errors++
				}

			case model.FormatUnicodeText:
				text := clipboard.DecodeUTF16Null(raw)
				if text == "" {
					return nil
				}
				storeImportedText(entry, text, blobs, &stats)

			case "CF_TEXT":
				if entry.hasText {
					return nil
				}
				trimmed := bytes.TrimRight(raw, "\x00")
				if len(trimmed) == 0 {
					return nil
				}
				storeImportedText(entry, string(trimmed), blobs, &stats)

			case model.FormatHTML:
				hHash, hSize, pErr := blobs.PutBulk(raw, store.ExtForFormat(model.FormatHTML))
				if pErr == nil {
					entry.hasHTML = true
					entry.htmlFormat = model.FormatEntry{Name: model.FormatHTML, BlobHash: hHash, Size: hSize}
				}

			case model.FormatRTF:
				rHash, rSize, pErr := blobs.PutBulk(raw, store.ExtForFormat(model.FormatRTF))
				if pErr == nil {
					entry.hasRTF = true
					entry.rtfFormat = model.FormatEntry{Name: model.FormatRTF, BlobHash: rHash, Size: rSize}
				}
			}
			return nil
		})
		if err != nil {
			stats.Duration = time.Since(start)
			return stats, fmt.Errorf("stream Data table: %w", err)
		}
	}

	// Pass 3: Assemble final model.Clip records and commit in a single bulk transaction.
	if progress != nil {
		progress("正在写入索引快照...", len(ordered), len(ordered))
	}
	bulk := st.BeginBulk()
	for _, e := range ordered {
		if ctx.Err() != nil {
			stats.Duration = time.Since(start)
			return stats, ctx.Err()
		}
		clip, ok := buildClipFromPending(e, blobs)
		if !ok {
			continue
		}
		bulk.AddPrestored(clip)
	}

	imported, skipped, err := bulk.Commit(false)
	stats.Imported = imported
	stats.DuplicatesSkipped = skipped
	stats.Duration = time.Since(start)
	if err != nil {
		return stats, fmt.Errorf("commit imported history: %w", err)
	}
	return stats, nil
}

func storeImportedImage(entry *pendingClip, img *image.NRGBA, pngBytes []byte, blobs *store.BlobStore) bool {
	pHash, pSize, err := blobs.PutBulk(pngBytes, store.ExtForFormat(model.FormatPNG))
	if err != nil {
		return false
	}
	var thumbHash string
	if thumbPNG, _, _, tErr := imgcodec.MakeThumbnailPNG(img, importThumbMaxW, importThumbMaxH); tErr == nil && len(thumbPNG) > 0 {
		if th, _, pErr := blobs.PutBulk(thumbPNG, "png"); pErr == nil {
			thumbHash = th
		}
	}
	b := img.Bounds()
	entry.hasImage = true
	entry.imgW = b.Dx()
	entry.imgH = b.Dy()
	entry.imgHash = "img:" + imgcodec.PixelHash(img)
	entry.imgDesc = model.BuildImageDescription(b.Dx(), b.Dy(), pSize)
	entry.pngFormat = model.FormatEntry{Name: model.FormatPNG, BlobHash: pHash, Size: pSize}
	entry.thumbHash = thumbHash
	return true
}

func storeImportedText(entry *pendingClip, text string, blobs *store.BlobStore, stats *Stats) {
	tHash, tSize, err := blobs.PutBulk([]byte(text), store.ExtForFormat(model.FormatUnicodeText))
	if err != nil {
		stats.Errors++
		return
	}
	inline, trunc := model.TruncateInlineText(text)
	entry.hasText = true
	entry.textHash = store.HashText(text)
	entry.textDesc = model.BuildTextDescription(text, model.MaxDescriptionRunes)
	entry.textInline = inline
	entry.textTrunc = trunc
	entry.textFormat = model.FormatEntry{Name: model.FormatUnicodeText, BlobHash: tHash, Size: tSize}
}

func buildClipFromPending(e *pendingClip, blobs *store.BlobStore) (model.Clip, bool) {
	base := model.Clip{
		CreatedAt:     e.createdAt,
		UpdatedAt:     e.createdAt,
		LastPastedAt:  e.lastPastedAt,
		QuickPasteTag: e.tag,
		Pinned:        e.pinned,
		PinOrder:      e.pinOrder,
	}

	if e.hasFiles {
		base.Kind = model.KindFiles
		base.ContentHash = e.filesHash
		base.Description = e.filesDesc
		base.InlineText = e.filesInline
		base.TextTruncated = e.filesTrunc
		base.FileCount = e.filesCount
		base.Formats = []model.FormatEntry{e.hdropFormat, e.filesTxtFmt}
		return base, true
	}

	// Prefer image when image exists and text is absent or only a format placeholder.
	if e.hasImage && (!e.hasText || isPlaceholderImageText(e.mainText)) {
		base.Kind = model.KindImage
		base.ContentHash = e.imgHash
		base.Description = e.imgDesc
		base.ImageWidth = e.imgW
		base.ImageHeight = e.imgH
		base.ThumbHash = e.thumbHash
		base.Formats = []model.FormatEntry{e.pngFormat}
		return base, true
	}

	if e.hasText {
		base.Kind = model.KindText
		base.ContentHash = e.textHash
		base.Description = e.textDesc
		base.InlineText = e.textInline
		base.TextTruncated = e.textTrunc
		formats := []model.FormatEntry{e.textFormat}
		if e.hasHTML {
			formats = append(formats, e.htmlFormat)
		}
		if e.hasRTF {
			formats = append(formats, e.rtfFormat)
		}
		base.Formats = formats
		return base, true
	}

	// Fallback: if only image existed (even if mText had text)
	if e.hasImage {
		base.Kind = model.KindImage
		base.ContentHash = e.imgHash
		base.Description = e.imgDesc
		base.ImageWidth = e.imgW
		base.ImageHeight = e.imgH
		base.ThumbHash = e.thumbHash
		base.Formats = []model.FormatEntry{e.pngFormat}
		return base, true
	}

	// Fallback: Main.mText with no Data rows
	if e.mainText != "" {
		tHash, tSize, err := blobs.PutBulk([]byte(e.mainText), store.ExtForFormat(model.FormatUnicodeText))
		if err != nil {
			return model.Clip{}, false
		}
		inline, trunc := model.TruncateInlineText(e.mainText)
		base.Kind = model.KindText
		base.ContentHash = store.HashText(e.mainText)
		base.Description = model.BuildTextDescription(e.mainText, model.MaxDescriptionRunes)
		base.InlineText = inline
		base.TextTruncated = trunc
		base.Formats = []model.FormatEntry{
			{Name: model.FormatUnicodeText, BlobHash: tHash, Size: tSize},
		}
		return base, true
	}

	return model.Clip{}, false
}

func isPlaceholderImageText(s string) bool {
	trimmed := strings.TrimSpace(strings.ToUpper(s))
	return trimmed == "" || trimmed == "CF_DIB" || trimmed == "CF_DIBV5" || trimmed == "PNG"
}

func normalizeLegacyFormatName(raw string) string {
	s := strings.TrimSpace(raw)
	switch strings.ToUpper(s) {
	case "CF_UNICODETEXT", "13":
		return model.FormatUnicodeText
	case "CF_TEXT", "1":
		return "CF_TEXT"
	case "CF_DIB", "8":
		return model.FormatDIB
	case "CF_DIBV5", "17":
		return model.FormatDIBV5
	case "PNG", "IMAGE/PNG":
		return model.FormatPNG
	case "HTML FORMAT":
		return model.FormatHTML
	case "RICH TEXT FORMAT":
		return model.FormatRTF
	case "CF_HDROP", "15":
		return model.FormatHDROP
	default:
		return s
	}
}

func normalizeUnixTimestampMs(v int64) int64 {
	if v <= 0 {
		return 0
	}
	if v < 1_000_000_000_000 {
		return v * 1000
	}
	return v
}
