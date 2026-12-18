//go:build windows

package ui

import (
	"fmt"
	"image"
	"strings"
	"time"

	"cp-self/internal/imgcodec"
	"cp-self/internal/model"
	"cp-self/internal/search"
	"cp-self/internal/store"
	"cp-self/internal/win32"
)

const maxThumbCache = 128

// thumbCache caches decoded thumbnail *image.NRGBA instances by ThumbHash.
type thumbCache struct {
	order []string
	items map[string]*image.NRGBA
}

func newThumbCache() *thumbCache {
	return &thumbCache{
		items: make(map[string]*image.NRGBA, 32),
	}
}

func (c *thumbCache) getOrLoad(st *store.Store, clip *model.Clip) *image.NRGBA {
	if clip == nil || clip.ThumbHash == "" || st == nil {
		return nil
	}
	if img, ok := c.items[clip.ThumbHash]; ok {
		return img
	}
	raw, err := st.ReadThumbBlob(clip)
	if err != nil || len(raw) == 0 {
		return nil
	}
	img, err := imgcodec.DecodePNG(raw)
	if err != nil {
		return nil
	}
	if len(c.order) >= maxThumbCache {
		evict := c.order[0]
		c.order = c.order[1:]
		delete(c.items, evict)
	}
	c.order = append(c.order, clip.ThumbHash)
	c.items[clip.ThumbHash] = img
	return img
}

func (c *thumbCache) clear() {
	c.order = c.order[:0]
	clear(c.items)
}

// paintList renders the double-buffered virtual clip list inside listRect.
func (a *App) paintList(hdc uintptr, listRect win32.RECT) {
	t := a.theme
	win32.FillRect(hdc, &listRect, t.BrBgMain)

	rowH := a.rowHeight()
	if rowH <= 0 {
		return
	}

	if len(a.results) == 0 {
		win32.SetBkMode(hdc, win32.TRANSPARENT)
		win32.SelectObject(hdc, t.FontUI)
		win32.SetTextColor(hdc, t.TextMuted)
		msg := "暂无匹配的剪切板历史记录"
		if a.searchQuery == "" && a.kindFilter == 0 {
			msg = "剪切板历史为空 — 复制文本、截图或文件即可自动记录"
		}
		rc := listRect
		rc.Top += t.Scale(40)
		win32.DrawText(hdc, msg, &rc, win32.DT_CENTER|win32.DT_NOPREFIX)
		return
	}

	viewH := listRect.Bottom - listRect.Top
	visibleRows := int(viewH/rowH) + 2
	start := a.scrollTop
	if start < 0 {
		start = 0
	}
	end := start + visibleRows
	if end > len(a.results) {
		end = len(a.results)
	}

	for idx := start; idx < end; idx++ {
		top := listRect.Top + int32(idx-start)*rowH
		if top >= listRect.Bottom {
			break
		}
		rowRc := win32.RECT{
			Left:   listRect.Left,
			Top:    top,
			Right:  listRect.Right,
			Bottom: top + rowH,
		}
		a.paintRow(hdc, idx, &a.results[idx], rowRc)
	}
}

func (a *App) paintRow(hdc uintptr, idx int, item *search.MatchResult, rc win32.RECT) {
	t := a.theme
	clip := &item.Clip
	selected := idx == a.selectedIdx
	hovered := idx == a.hoverIdx && !selected

	bgBrush := t.BrBgMain
	bgR, bgG, bgB := t.RowBgR, t.RowBgG, t.RowBgB
	textColor := t.TextPrimary
	if selected {
		bgBrush = t.BrRowSel
		bgR, bgG, bgB = t.RowSelR, t.RowSelG, t.RowSelB
		textColor = t.TextSel
	} else if hovered {
		bgBrush = t.BrRowHover
		bgR, bgG, bgB = t.RowHovR, t.RowHovG, t.RowHovB
	}
	win32.FillRect(hdc, &rc, bgBrush)

	// Selected left accent bar
	if selected {
		accentRc := win32.RECT{
			Left:   rc.Left,
			Top:    rc.Top + t.Scale(2),
			Right:  rc.Left + t.Scale(3),
			Bottom: rc.Bottom - t.Scale(2),
		}
		win32.FillRect(hdc, &accentRc, t.BrAccent)
	}

	// Subtle row separator
	sepPen := win32.SelectObject(hdc, t.PenBorder)
	win32.DrawLine(hdc, rc.Left+t.Scale(8), rc.Bottom-1, rc.Right-t.Scale(8), rc.Bottom-1)
	win32.SelectObject(hdc, sepPen)

	win32.SetBkMode(hdc, win32.TRANSPARENT)

	// Left shortcut index gutter (1..9, 0 for Ctrl+1..0)
	gutterW := t.Scale(28)
	if idx < 10 {
		numLabel := fmt.Sprintf("%d", (idx+1)%10)
		win32.SelectObject(hdc, t.FontSmall)
		if selected {
			win32.SetTextColor(hdc, t.TextSel)
		} else {
			win32.SetTextColor(hdc, t.TextMuted)
		}
		gRc := win32.RECT{
			Left:   rc.Left + t.Scale(4),
			Top:    rc.Top + t.Scale(6),
			Right:  rc.Left + gutterW,
			Bottom: rc.Bottom - t.Scale(6),
		}
		win32.DrawText(hdc, numLabel, &gRc, win32.DT_CENTER|win32.DT_VCENTER|win32.DT_SINGLELINE)
	}

	contentLeft := rc.Left + gutterW + t.Scale(4)
	contentRight := rc.Right - t.Scale(10)

	// Right-side metadata & badge strip (drawn from right to left to reserve exact width)
	badgeRight := contentRight
	badgeY := rc.Top + t.Scale(6)
	badgeH := t.Scale(18)

	// Relative time text
	timeLabel := formatRelativeTime(clip.UpdatedAt)
	win32.SelectObject(hdc, t.FontSmall)
	tSz := win32.GetTextExtent(hdc, timeLabel)
	win32.SetTextColor(hdc, t.TextMuted)
	timeRc := win32.RECT{
		Left:   badgeRight - tSz.CX,
		Top:    badgeY,
		Right:  badgeRight,
		Bottom: badgeY + badgeH,
	}
	win32.DrawText(hdc, timeLabel, &timeRc, win32.DT_RIGHT|win32.DT_VCENTER|win32.DT_SINGLELINE|win32.DT_NOPREFIX)
	badgeRight = timeRc.Left - t.Scale(6)

	// Format & state pills
	if clip.Pinned {
		badgeRight = drawPill(hdc, t, "PIN", badgeRight, badgeY, badgeH, t.BrPinBadge, t.TextPrimary)
	}
	if clip.QuickPasteTag != "" {
		tagText := "#" + truncateRunes(clip.QuickPasteTag, 14)
		badgeRight = drawPill(hdc, t, tagText, badgeRight, badgeY, badgeH, t.BrTagBadge, t.TextPrimary)
	}
	if clip.Kind == model.KindText {
		if clip.HasFormat(model.FormatHTML) {
			badgeRight = drawPill(hdc, t, "HTML", badgeRight, badgeY, badgeH, t.BrBadge, t.TextMuted)
		}
		if clip.HasFormat(model.FormatRTF) {
			badgeRight = drawPill(hdc, t, "RTF", badgeRight, badgeY, badgeH, t.BrBadge, t.TextMuted)
		}
	} else if clip.Kind == model.KindFiles {
		badgeRight = drawPill(hdc, t, "FILE", badgeRight, badgeY, badgeH, t.BrBadge, t.TextMuted)
	} else if clip.Kind == model.KindImage {
		badgeRight = drawPill(hdc, t, "IMG", badgeRight, badgeY, badgeH, t.BrBadge, t.TextMuted)
	}
	if item.MatchedInFullText {
		badgeRight = drawPill(hdc, t, "全文命中", badgeRight, badgeY, badgeH, t.BrHighlight, t.TextHi)
	}

	if clip.Kind == model.KindImage {
		a.paintImageRowContent(hdc, clip, item.MatchSpans, contentLeft, contentRight, badgeRight, rc.Top, rc.Bottom, bgR, bgG, bgB, textColor)
		return
	}

	// Text or Files row
	textRight := badgeRight - t.Scale(6)
	if textRight < contentLeft+t.Scale(120) {
		textRight = contentRight
	}
	a.paintHighlightedLines(hdc, clip.Description, item.MatchSpans, contentLeft, textRight, contentRight, rc.Top+t.Scale(6), rc.Bottom-t.Scale(6), textColor)
}

func (a *App) paintImageRowContent(
	hdc uintptr,
	clip *model.Clip,
	spans [][2]int,
	left, right, firstLineRight, top, bottom int32,
	bgR, bgG, bgB uint8,
	textColor uint32,
) {
	t := a.theme
	padY := t.Scale(5)
	maxThumbH := (bottom - top) - padY*2
	if maxThumbH < 16 {
		maxThumbH = 16
	}
	maxThumbW := t.Scale(112)

	img := a.thumbs.getOrLoad(a.store, clip)
	textX := left
	if img != nil {
		b := img.Bounds()
		tw, th := imgcodec.FitDimensions(b.Dx(), b.Dy(), int(maxThumbW), int(maxThumbH))
		if tw > 0 && th > 0 {
			drawX := left
			drawY := top + ((bottom-top)-int32(th))/2
			bgra := imgcodec.CompositeBGRA32BottomUp(img, bgR, bgG, bgB)
			win32.StretchBGRA32BottomUp(hdc, drawX, drawY, int32(tw), int32(th), int32(b.Dx()), int32(b.Dy()), bgra)
			frameRc := win32.RECT{Left: drawX, Top: drawY, Right: drawX + int32(tw), Bottom: drawY + int32(th)}
			win32.FrameRect(hdc, &frameRc, t.BrBorder)
			textX = drawX + int32(tw) + t.Scale(10)
		}
	}

	// Line 1: Image dimensions & size (with search highlight if matched)
	line1Top := top + t.Scale(7)
	line1Right := firstLineRight - t.Scale(6)
	if line1Right < textX+t.Scale(80) {
		line1Right = right
	}
	a.paintSingleLineHighlighted(hdc, clip.Description, 0, spans, textX, line1Top, line1Right, textColor)

	// Line 2: Source app + note/tag + preview hint
	var metaParts []string
	if clip.SourceApp != "" {
		metaParts = append(metaParts, clip.SourceApp)
	}
	if clip.QuickPasteTag != "" {
		metaParts = append(metaParts, "备注: "+clip.QuickPasteTag)
	} else {
		metaParts = append(metaParts, "F3 预览 · Ctrl+S 另存 PNG")
	}
	win32.SelectObject(hdc, t.FontSmall)
	win32.SetTextColor(hdc, t.TextMuted)
	metaRc := win32.RECT{
		Left:   textX,
		Top:    top + t.Scale(28),
		Right:  right,
		Bottom: bottom - t.Scale(4),
	}
	win32.DrawText(hdc, strings.Join(metaParts, " · "), &metaRc, win32.DT_LEFT|win32.DT_SINGLELINE|win32.DT_END_ELLIPSIS|win32.DT_NOPREFIX)
}

func (a *App) paintHighlightedLines(
	hdc uintptr,
	desc string,
	spans [][2]int,
	left, firstLineRight, fullRight, top, bottom int32,
	textColor uint32,
) {
	t := a.theme
	maxLines := a.cfg.UI.LinesPerRow
	if maxLines < 1 {
		maxLines = 2
	}
	lineH := t.Scale(20)

	// Split desc into lines while tracking exact byte offsets in desc so spans align precisely.
	lineStart := 0
	lineIdx := 0
	for lineIdx < maxLines && lineStart <= len(desc) {
		nl := strings.IndexByte(desc[lineStart:], '\n')
		var lineEnd int
		var nextStart int
		if nl < 0 {
			lineEnd = len(desc)
			nextStart = len(desc) + 1
		} else {
			lineEnd = lineStart + nl
			nextStart = lineEnd + 1
		}
		line := strings.TrimRight(desc[lineStart:lineEnd], "\r")
		// Replace tabs with spaces for clean single-line GDI measurement.
		if strings.ContainsRune(line, '\t') {
			line = strings.ReplaceAll(line, "\t", "  ")
		}
		y := top + int32(lineIdx)*lineH
		if y+lineH > bottom+t.Scale(4) {
			break
		}
		lineRight := fullRight
		if lineIdx == 0 {
			lineRight = firstLineRight
		}
		a.paintSingleLineHighlighted(hdc, line, lineStart, spans, left, y, lineRight, textColor)
		lineStart = nextStart
		lineIdx++
	}
}

func (a *App) paintSingleLineHighlighted(
	hdc uintptr,
	line string,
	lineByteOffset int,
	spans [][2]int,
	x, y, maxRight int32,
	textColor uint32,
) {
	if line == "" || maxRight <= x {
		return
	}
	t := a.theme
	win32.SelectObject(hdc, t.FontUI)

	// Fast path when no highlight spans overlap this line.
	lineEndOff := lineByteOffset + len(line)
	var relSpans [][2]int
	for _, sp := range spans {
		if sp[1] <= lineByteOffset || sp[0] >= lineEndOff {
			continue
		}
		s := sp[0] - lineByteOffset
		e := sp[1] - lineByteOffset
		if s < 0 {
			s = 0
		}
		if e > len(line) {
			e = len(line)
		}
		if e > s {
			relSpans = append(relSpans, [2]int{s, e})
		}
	}

	if len(relSpans) == 0 {
		win32.SetTextColor(hdc, textColor)
		rc := win32.RECT{Left: x, Top: y, Right: maxRight, Bottom: y + t.Scale(20)}
		win32.DrawText(hdc, line, &rc, win32.DT_LEFT|win32.DT_SINGLELINE|win32.DT_END_ELLIPSIS|win32.DT_NOPREFIX)
		return
	}

	// Render alternating normal and highlighted segments, stopping cleanly at maxRight.
	curX := x
	pos := 0
	lineH := t.Scale(19)
	drawSeg := func(seg string, hi bool) {
		if seg == "" || curX >= maxRight {
			return
		}
		avail := maxRight - curX
		fitted := fitTextToWidth(hdc, seg, avail)
		if fitted == "" {
			curX = maxRight
			return
		}
		sz := win32.GetTextExtent(hdc, fitted)
		if hi {
			hiRc := win32.RECT{Left: curX, Top: y + t.Scale(1), Right: curX + sz.CX, Bottom: y + lineH}
			win32.FillRect(hdc, &hiRc, t.BrHighlight)
			win32.SetTextColor(hdc, t.TextHi)
		} else {
			win32.SetTextColor(hdc, textColor)
		}
		win32.TextOut(hdc, curX, y, fitted)
		curX += sz.CX
	}

	for _, sp := range relSpans {
		if sp[0] > pos {
			drawSeg(line[pos:sp[0]], false)
		}
		drawSeg(line[sp[0]:sp[1]], true)
		pos = sp[1]
	}
	if pos < len(line) {
		drawSeg(line[pos:], false)
	}
}

func fitTextToWidth(hdc uintptr, s string, maxW int32) string {
	if maxW <= 0 || s == "" {
		return ""
	}
	if win32.GetTextExtent(hdc, s).CX <= maxW {
		return s
	}
	runes := []rune(s)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		cand := string(runes[:mid]) + "…"
		if win32.GetTextExtent(hdc, cand).CX <= maxW {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo <= 0 {
		return ""
	}
	return string(runes[:lo]) + "…"
}

func drawPill(hdc uintptr, t *Theme, text string, right, y, h int32, bgBrush uintptr, fgColor uint32) int32 {
	win32.SelectObject(hdc, t.FontSmall)
	sz := win32.GetTextExtent(hdc, text)
	padX := t.Scale(5)
	w := sz.CX + padX*2
	rc := win32.RECT{
		Left:   right - w,
		Top:    y,
		Right:  right,
		Bottom: y + h,
	}
	win32.FillRect(hdc, &rc, bgBrush)
	win32.SetTextColor(hdc, fgColor)
	win32.DrawText(hdc, text, &rc, win32.DT_CENTER|win32.DT_VCENTER|win32.DT_SINGLELINE|win32.DT_NOPREFIX)
	return rc.Left - t.Scale(4)
}

func formatRelativeTime(unixMilli int64) string {
	if unixMilli <= 0 {
		return ""
	}
	ts := time.UnixMilli(unixMilli)
	diff := time.Since(ts)
	switch {
	case diff < time.Minute:
		return "刚刚"
	case diff < time.Hour:
		return fmt.Sprintf("%d分钟前", int(diff.Minutes()))
	case diff < 24*time.Hour:
		return fmt.Sprintf("%d小时前", int(diff.Hours()))
	default:
		return ts.Format("01-02 15:04")
	}
}

func truncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}
