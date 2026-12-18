//go:build windows

package clipboard

import (
	"errors"
	"fmt"
	"strings"

	"cp-self/internal/imgcodec"
	"cp-self/internal/model"
	"cp-self/internal/store"
	"cp-self/internal/win32"
)

// Restore writes clip back to the Windows clipboard with the CpSelfIgnoreFormat anti-loop marker.
// When plainTextOnly is true (Shift+Enter), only CF_UNICODETEXT is written.
func Restore(hwnd uintptr, st *store.Store, clip *model.Clip, plainTextOnly bool) error {
	if st == nil || clip == nil {
		return errors.New("nil store or clip")
	}

	// Prepare payload buffers before locking the system clipboard.
	type cbItem struct {
		format uint32
		data   []byte
	}
	fmts := Formats()
	var items []cbItem

	if plainTextOnly {
		text, err := extractPlainText(st, clip)
		if err != nil {
			return err
		}
		items = append(items, cbItem{
			format: win32.CF_UNICODETEXT,
			data:   EncodeUTF16Null(text),
		})
	} else {
		switch clip.Kind {
		case model.KindImage:
			pngBytes, err := st.ReadFormatBlob(clip, model.FormatPNG)
			if err != nil {
				return fmt.Errorf("read image blob: %w", err)
			}
			img, err := imgcodec.DecodePNG(pngBytes)
			if err != nil {
				return fmt.Errorf("decode stored png: %w", err)
			}
			dibBytes, err := imgcodec.EncodeDIB(img)
			if err != nil {
				return fmt.Errorf("encode dib: %w", err)
			}
			// Provide both CF_DIB and PNG for maximum compatibility across Windows apps.
			items = append(items, cbItem{format: win32.CF_DIB, data: dibBytes})
			if fmts.PNG != 0 {
				items = append(items, cbItem{format: fmts.PNG, data: pngBytes})
			}

		case model.KindFiles:
			hdropBytes, err := st.ReadFormatBlob(clip, model.FormatHDROP)
			if err != nil {
				return fmt.Errorf("read hdrop blob: %w", err)
			}
			items = append(items, cbItem{format: win32.CF_HDROP, data: hdropBytes})

		default:
			text, err := st.ReadFullText(clip)
			if err != nil {
				return fmt.Errorf("read text blob: %w", err)
			}
			items = append(items, cbItem{
				format: win32.CF_UNICODETEXT,
				data:   EncodeUTF16Null(text),
			})
			if fmts.HTML != 0 && clip.HasFormat(model.FormatHTML) {
				if htmlBytes, err := st.ReadFormatBlob(clip, model.FormatHTML); err == nil && len(htmlBytes) > 0 {
					items = append(items, cbItem{format: fmts.HTML, data: htmlBytes})
				}
			}
			if fmts.RTF != 0 && clip.HasFormat(model.FormatRTF) {
				if rtfBytes, err := st.ReadFormatBlob(clip, model.FormatRTF); err == nil && len(rtfBytes) > 0 {
					items = append(items, cbItem{format: fmts.RTF, data: rtfBytes})
				}
			}
		}
	}

	if fmts.SelfIgnore != 0 {
		items = append(items, cbItem{format: fmts.SelfIgnore, data: []byte{1, 0, 0, 0}})
	}

	if !openClipboardWithRetry(hwnd) {
		return errors.New("clipboard locked during restore")
	}
	defer win32.CloseClipboard()

	if !win32.EmptyClipboard() {
		return errors.New("failed to empty clipboard")
	}

	for _, it := range items {
		hMem := win32.CopyToHGlobal(it.data)
		if hMem == 0 {
			continue
		}
		if win32.SetClipboardData(it.format, hMem) == 0 {
			win32.GlobalFree(hMem)
		}
	}
	return nil
}

// WritePlainText writes raw text to the clipboard with the anti-loop ignore marker.
func WritePlainText(hwnd uintptr, text string) error {
	fmts := Formats()
	if !openClipboardWithRetry(hwnd) {
		return errors.New("clipboard locked")
	}
	defer win32.CloseClipboard()
	if !win32.EmptyClipboard() {
		return errors.New("empty clipboard failed")
	}
	if hMem := win32.CopyToHGlobal(EncodeUTF16Null(text)); hMem != 0 {
		if win32.SetClipboardData(win32.CF_UNICODETEXT, hMem) == 0 {
			win32.GlobalFree(hMem)
		}
	}
	if fmts.SelfIgnore != 0 {
		if hMem := win32.CopyToHGlobal([]byte{1, 0, 0, 0}); hMem != 0 {
			if win32.SetClipboardData(fmts.SelfIgnore, hMem) == 0 {
				win32.GlobalFree(hMem)
			}
		}
	}
	return nil
}

func extractPlainText(st *store.Store, clip *model.Clip) (string, error) {
	switch clip.Kind {
	case model.KindFiles:
		if raw, err := st.ReadFormatBlob(clip, model.FormatHDROP); err == nil {
			if paths, pErr := ParseHDROP(raw); pErr == nil && len(paths) > 0 {
				return strings.Join(paths, "\r\n"), nil
			}
		}
		return st.ReadFullText(clip)
	case model.KindImage:
		if clip.QuickPasteTag != "" {
			return clip.QuickPasteTag, nil
		}
		return clip.Description, nil
	default:
		return st.ReadFullText(clip)
	}
}
