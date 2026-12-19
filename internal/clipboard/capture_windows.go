//go:build windows

package clipboard

import (
	"errors"
	"fmt"
	"image"
	"strings"
	"time"

	"cp-self/internal/config"
	"cp-self/internal/imgcodec"
	"cp-self/internal/model"
	"cp-self/internal/store"
	"cp-self/internal/win32"
)

const (
	thumbMaxWidth  = 160
	thumbMaxHeight = 56
)

func openClipboardWithRetry(hwnd uintptr) bool {
	for i := 0; i < 6; i++ {
		if win32.OpenClipboard(hwnd) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

// Capture reads the current Windows clipboard contents, applies privacy/process/regex filters,
// encodes images as PNG + thumbnail, and saves or bumps the item in st.
func Capture(hwnd uintptr, cfg *config.Config, st *store.Store) (*model.Clip, bool, error) {
	if cfg == nil || st == nil {
		return nil, false, errors.New("nil config or store")
	}
	fmts := Formats()

	// Resolve source window before opening clipboard.
	owner := win32.GetClipboardOwner()
	if owner == 0 {
		owner = win32.GetForegroundWindow()
	}
	procName, winTitle := win32.GetWindowProcessAndTitle(owner)
	if cfg.ShouldIgnoreProcess(procName) {
		return nil, false, nil
	}

	if !openClipboardWithRetry(hwnd) {
		return nil, false, errors.New("clipboard locked by another process")
	}

	// Fast privacy & anti-loop checks while clipboard is open.
	sig := PrivacySignals{
		HasSelfIgnore:          fmts.SelfIgnore != 0 && win32.IsClipboardFormatAvailable(fmts.SelfIgnore),
		HasExcludeMonitor:      fmts.ExcludeMonitor != 0 && win32.IsClipboardFormatAvailable(fmts.ExcludeMonitor),
		HasCanIncludeInHistory: fmts.CanIncludeInHistory != 0 && win32.IsClipboardFormatAvailable(fmts.CanIncludeInHistory),
		HasViewerIgnore:        fmts.ViewerIgnore != 0 && win32.IsClipboardFormatAvailable(fmts.ViewerIgnore),
		HasConcealedType:       fmts.ConcealedType != 0 && win32.IsClipboardFormatAvailable(fmts.ConcealedType),
	}
	if sig.HasCanIncludeInHistory {
		sig.CanIncludeRaw = win32.ReadFromHGlobal(win32.GetClipboardData(fmts.CanIncludeInHistory))
	}
	if ShouldIgnoreByPrivacy(sig) {
		win32.CloseClipboard()
		return nil, false, nil
	}

	hasHDROP := win32.IsClipboardFormatAvailable(win32.CF_HDROP)
	hasPNG := fmts.PNG != 0 && win32.IsClipboardFormatAvailable(fmts.PNG)
	hasDIBV5 := win32.IsClipboardFormatAvailable(win32.CF_DIBV5)
	hasDIB := win32.IsClipboardFormatAvailable(win32.CF_DIB)
	hasText := win32.IsClipboardFormatAvailable(win32.CF_UNICODETEXT)
	hasHTML := cfg.Capture.SaveHTML && fmts.HTML != 0 && win32.IsClipboardFormatAvailable(fmts.HTML)
	hasRTF := cfg.Capture.SaveRTF && fmts.RTF != 0 && win32.IsClipboardFormatAvailable(fmts.RTF)

	var (
		rawHDROP []byte
		dropList []string
		rawPNG   []byte
		rawDIB   []byte
		rawText  []byte
		rawHTML  []byte
		rawRTF   []byte
	)

	// Extract raw clipboard bytes quickly, then release clipboard immediately!
	switch {
	case hasHDROP:
		hDrop := win32.GetClipboardData(win32.CF_HDROP)
		rawHDROP = win32.ReadFromHGlobal(hDrop)
		dropList = win32.DragQueryFiles(hDrop)

	case (hasPNG || hasDIBV5 || hasDIB) && !(hasText && cfg.ShouldIgnoreDIB(procName)):
		if hasPNG {
			rawPNG = win32.ReadFromHGlobal(win32.GetClipboardData(fmts.PNG))
		}
		if len(rawPNG) == 0 && hasDIBV5 {
			rawDIB = win32.ReadFromHGlobal(win32.GetClipboardData(win32.CF_DIBV5))
		}
		if len(rawPNG) == 0 && len(rawDIB) == 0 && hasDIB {
			rawDIB = win32.ReadFromHGlobal(win32.GetClipboardData(win32.CF_DIB))
		}

	case hasText:
		rawText = win32.ReadFromHGlobal(win32.GetClipboardData(win32.CF_UNICODETEXT))
		if hasHTML {
			rawHTML = win32.ReadFromHGlobal(win32.GetClipboardData(fmts.HTML))
		}
		if hasRTF {
			rawRTF = win32.ReadFromHGlobal(win32.GetClipboardData(fmts.RTF))
		}
	}

	win32.CloseClipboard()

	// Process extracted data outside the clipboard lock.
	if len(rawHDROP) > 0 {
		if len(dropList) == 0 {
			dropList, _ = ParseHDROP(rawHDROP)
		}
		if len(dropList) == 0 {
			return nil, false, nil
		}
		joined := strings.Join(dropList, "\r\n")
		inline, truncated := model.TruncateInlineText(joined)
		clip := model.Clip{
			Kind:          model.KindFiles,
			ContentHash:   store.HashFiles(dropList),
			Description:   model.BuildFilesDescription(dropList),
			InlineText:    inline,
			TextTruncated: truncated,
			SourceApp:     procName,
			SourceTitle:   winTitle,
			FileCount:     len(dropList),
		}
		payloads := map[string][]byte{
			model.FormatHDROP:       rawHDROP,
			model.FormatUnicodeText: []byte(joined),
		}
		saved, bumped, err := st.AddOrBump(clip, payloads, nil)
		if err != nil {
			return nil, false, err
		}
		return &saved, bumped, nil
	}

	if len(rawPNG) > 0 || len(rawDIB) > 0 {
		var (
			img      *image.NRGBA
			pngBytes []byte
			err      error
		)
		if len(rawPNG) > 0 {
			img, err = imgcodec.DecodePNG(rawPNG)
			if err == nil {
				pngBytes = rawPNG
			}
		}
		if img == nil && len(rawDIB) > 0 {
			img, err = imgcodec.DecodeDIB(rawDIB)
			if err == nil {
				pngBytes, err = imgcodec.EncodePNG(img)
			}
		}
		if err != nil || img == nil || len(pngBytes) == 0 {
			return nil, false, fmt.Errorf("decode clipboard image: %w", err)
		}

		b := img.Bounds()
		thumbPNG, _, _, _ := imgcodec.MakeThumbnailPNG(img, thumbMaxWidth, thumbMaxHeight)
		clip := model.Clip{
			Kind:        model.KindImage,
			ContentHash: "img:" + imgcodec.PixelHash(img),
			Description: model.BuildImageDescription(b.Dx(), b.Dy(), int64(len(pngBytes))),
			SourceApp:   procName,
			SourceTitle: winTitle,
			ImageWidth:  b.Dx(),
			ImageHeight: b.Dy(),
		}
		payloads := map[string][]byte{
			model.FormatPNG: pngBytes,
		}
		saved, bumped, err := st.AddOrBump(clip, payloads, thumbPNG)
		if err != nil {
			return nil, false, err
		}
		return &saved, bumped, nil
	}

	if len(rawText) > 0 {
		text := DecodeUTF16Null(rawText)
		if text == "" {
			return nil, false, nil
		}
		if cfg.ShouldFilterText(procName, text) {
			return nil, false, nil
		}
		inline, truncated := model.TruncateInlineText(text)
		clip := model.Clip{
			Kind:          model.KindText,
			ContentHash:   store.HashText(text),
			Description:   model.BuildTextDescription(text, model.MaxDescriptionRunes),
			InlineText:    inline,
			TextTruncated: truncated,
			SourceApp:     procName,
			SourceTitle:   winTitle,
		}
		payloads := map[string][]byte{
			model.FormatUnicodeText: []byte(text),
		}
		if len(rawHTML) > 0 {
			payloads[model.FormatHTML] = rawHTML
		}
		if len(rawRTF) > 0 {
			payloads[model.FormatRTF] = rawRTF
		}
		saved, bumped, err := st.AddOrBump(clip, payloads, nil)
		if err != nil {
			return nil, false, err
		}
		return &saved, bumped, nil
	}

	return nil, false, nil
}
