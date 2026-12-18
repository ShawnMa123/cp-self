package model

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// ClipKind identifies the primary category of a clipboard entry.
type ClipKind uint8

const (
	KindText  ClipKind = iota + 1 // Plain text, HTML, or RTF
	KindImage                     // Bitmap / PNG screenshot or image
	KindFiles                     // File list (CF_HDROP)
)

// String returns a human-readable label for ClipKind.
func (k ClipKind) String() string {
	switch k {
	case KindText:
		return "text"
	case KindImage:
		return "image"
	case KindFiles:
		return "files"
	default:
		return "unknown"
	}
}

// Canonical clipboard format names stored in FormatEntry.Name.
const (
	FormatUnicodeText = "CF_UNICODETEXT"
	FormatPNG         = "PNG"
	FormatDIB         = "CF_DIB"
	FormatDIBV5       = "CF_DIBV5"
	FormatHTML        = "HTML Format"
	FormatRTF         = "Rich Text Format"
	FormatHDROP       = "CF_HDROP"
)

// InlineTextLimit is the maximum UTF-8 byte length stored directly in memory.
// Longer texts remain in their CF_UNICODETEXT blob and are loaded on demand.
const InlineTextLimit = 4096

// MaxDescriptionRunes bounds the summary text displayed in list rows.
const MaxDescriptionRunes = 1000

// FormatEntry describes one captured clipboard format backed by a content-addressed blob.
type FormatEntry struct {
	Name     string `json:"name"`
	BlobHash string `json:"blob_hash"`
	Size     int64  `json:"size"`
}

// Clip is the core metadata record for a captured clipboard item.
type Clip struct {
	ID            int64         `json:"id"`
	Kind          ClipKind      `json:"kind"`
	CreatedAt     int64         `json:"created_at"`
	UpdatedAt     int64         `json:"updated_at"`
	LastPastedAt  int64         `json:"last_pasted_at,omitempty"`
	ContentHash   string        `json:"content_hash"`
	Description   string        `json:"description"`
	InlineText    string        `json:"inline_text,omitempty"`
	TextTruncated bool          `json:"text_truncated,omitempty"`
	QuickPasteTag string        `json:"quick_paste_tag,omitempty"`
	Pinned        bool          `json:"pinned,omitempty"`
	PinOrder      int64         `json:"pin_order,omitempty"`
	SourceApp     string        `json:"source_app,omitempty"`
	SourceTitle   string        `json:"source_title,omitempty"`
	ImageWidth    int           `json:"img_w,omitempty"`
	ImageHeight   int           `json:"img_h,omitempty"`
	ThumbHash     string        `json:"thumb_hash,omitempty"`
	FileCount     int           `json:"file_count,omitempty"`
	Formats       []FormatEntry `json:"formats"`
}

// HasFormat reports whether the clip includes a payload with the given format name.
func (c *Clip) HasFormat(name string) bool {
	_, ok := c.FindFormat(name)
	return ok
}

// FindFormat looks up a FormatEntry by exact name.
func (c *Clip) FindFormat(name string) (FormatEntry, bool) {
	for _, f := range c.Formats {
		if f.Name == name {
			return f, true
		}
	}
	return FormatEntry{}, false
}

// PrimarySize returns the total stored payload size across all formats.
func (c *Clip) PrimarySize() int64 {
	var total int64
	for _, f := range c.Formats {
		total += f.Size
	}
	return total
}

// Clone returns a deep copy of the Clip metadata.
func (c *Clip) Clone() Clip {
	cp := *c
	if len(c.Formats) > 0 {
		cp.Formats = make([]FormatEntry, len(c.Formats))
		copy(cp.Formats, c.Formats)
	}
	return cp
}

// BuildTextDescription creates a bounded display summary from raw text.
func BuildTextDescription(text string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = MaxDescriptionRunes
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if utf8.RuneCountInString(normalized) <= maxRunes {
		return normalized
	}
	var b strings.Builder
	b.Grow(maxRunes * 2)
	count := 0
	for _, r := range normalized {
		if count >= maxRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	return b.String()
}

// TruncateInlineText trims text to fit within InlineTextLimit UTF-8 bytes without splitting runes.
func TruncateInlineText(text string) (inline string, truncated bool) {
	if len(text) <= InlineTextLimit {
		return text, false
	}
	cut := InlineTextLimit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut], true
}

// BuildImageDescription formats a compact summary for an image clip.
func BuildImageDescription(width, height int, pngSize int64) string {
	return fmt.Sprintf("[Image %dx%d PNG %s]", width, height, FormatByteSize(pngSize))
}

// BuildFilesDescription formats a compact summary for a file list clip.
func BuildFilesDescription(paths []string) string {
	if len(paths) == 0 {
		return "[Files 0]"
	}
	first := filepath.Base(paths[0])
	if first == "" || first == "." {
		first = paths[0]
	}
	if len(paths) == 1 {
		return fmt.Sprintf("[File] %s\n%s", first, paths[0])
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[%d Files] %s", len(paths), first)
	limit := len(paths)
	if limit > 8 {
		limit = 8
	}
	for i := 0; i < limit; i++ {
		b.WriteByte('\n')
		b.WriteString(paths[i])
	}
	if len(paths) > limit {
		fmt.Fprintf(&b, "\n... (+%d more)", len(paths)-limit)
	}
	return b.String()
}

// FormatByteSize converts byte counts into a compact human-readable label.
func FormatByteSize(n int64) string {
	if n < 0 {
		n = 0
	}
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024.0)
	case n < 1024*1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024.0*1024.0))
	default:
		return fmt.Sprintf("%.2f GB", float64(n)/(1024.0*1024.0*1024.0))
	}
}
