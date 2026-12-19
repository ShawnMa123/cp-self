//go:build windows

package ui

import (
	"fmt"
	"image"
	"strings"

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

// paintList renders the compact, zebra-striped virtual clip list and slim overlay scrollbar.
func (a *App) paintList(hdc uintptr, listRect win32.RECT) {
	t := a.theme
	win32.FillRect(hdc, &listRect, t.BrBgMain)

	rowH := a.rowHeight()
	if rowH <= 0 {
		return
	}

	if len(a.results) == 0 {
		win32.SetBkMode(hdc, win32.TRANSPARENT)
		win32.SelectObject(hdc, t.FontSmall)
		win32.SetTextColor(hdc, t.TextMuted)
		msg := "无匹配项"
		if a.searchQuery == "" && a.kindFilter == 0 {
			msg = "剪切板历史为空 — 复制文本、截图或文件即可自动记录"
		}
		rc := listRect
		rc.Top += t.Scale(32)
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

	needScroll := len(a.results) > a.visibleRowCount()
	contentRight := listRect.Right
	if needScroll {
		contentRight -= t.Scale(8)
	}

	for idx := start; idx < end; idx++ {
		top := listRect.Top + int32(idx-start)*rowH
		if top >= listRect.Bottom {
			break
		}
		bottom := top + rowH
		if bottom > listRect.Bottom {
			bottom = listRect.Bottom
		}
		rowRc := win32.RECT{
			Left:   listRect.Left,
			Top:    top,
			Right:  contentRight,
			Bottom: bottom,
		}
		a.paintRow(hdc, idx, &a.results[idx], rowRc)
	}

	// Draw ultra-slim scrollbar track & thumb when list overflows.
	if needScroll {
		a.paintSlimScrollbar(hdc, listRect)
	}
}

func (a *App) scrollbarGeometry(listRect win32.RECT) (hitRect, thumbRect win32.RECT, maxScroll int, ok bool) {
	t := a.theme
	total := len(a.results)
	page := a.visibleRowCount()
	if t == nil || total <= page || page <= 0 {
		return win32.RECT{}, win32.RECT{}, 0, false
	}
	trackTop := listRect.Top + t.Scale(2)
	trackBot := listRect.Bottom - t.Scale(2)
	trackH := trackBot - trackTop
	if trackH <= 0 {
		return win32.RECT{}, win32.RECT{}, 0, false
	}
	thumbH := int32(int64(trackH) * int64(page) / int64(total))
	minThumb := t.Scale(24)
	if thumbH < minThumb {
		thumbH = minThumb
	}
	if thumbH > trackH {
		thumbH = trackH
	}
	maxScroll = total - page
	thumbY := trackTop
	if maxScroll > 0 {
		thumbY += int32(int64(trackH-thumbH) * int64(a.scrollTop) / int64(maxScroll))
	}
	hitW := t.Scale(10)
	barW := t.Scale(4)
	if a.sbHover || a.sbDragging {
		barW = t.Scale(6)
	}
	hitRect = win32.RECT{
		Left:   listRect.Right - hitW,
		Top:    trackTop,
		Right:  listRect.Right,
		Bottom: trackBot,
	}
	thumbRect = win32.RECT{
		Left:   listRect.Right - barW - t.Scale(1),
		Top:    thumbY,
		Right:  listRect.Right - t.Scale(1),
		Bottom: thumbY + thumbH,
	}
	return hitRect, thumbRect, maxScroll, true
}

func (a *App) paintSlimScrollbar(hdc uintptr, listRect win32.RECT) {
	_, thumbRc, _, ok := a.scrollbarGeometry(listRect)
	if !ok {
		return
	}
	brush := a.theme.BrScrollThumb
	if a.sbDragging {
		brush = a.theme.BrAccent
	}
	win32.FillRect(hdc, &thumbRc, brush)
}

func (a *App) paintRow(hdc uintptr, idx int, item *search.MatchResult, rc win32.RECT) {
	t := a.theme
	clip := &item.Clip
	multiSel := a.isMultiSelected(clip.ID)
	selected := idx == a.selectedIdx || multiSel
	hovered := idx == a.hoverIdx && !selected

	bgBrush := t.BrBgMain
	bgR, bgG, bgB := t.RowBgR, t.RowBgG, t.RowBgB
	if idx%2 == 1 {
		bgBrush = t.BrRowAlt
		bgR, bgG, bgB = t.RowAltR, t.RowAltG, t.RowAltB
	}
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

	// 2px left accent bar marks multi-selected or previously pasted items.
	if multiSel && len(a.multiSel) > 1 {
		selBar := win32.RECT{
			Left:   rc.Left + 1,
			Top:    rc.Top,
			Right:  rc.Left + 1 + t.Scale(3),
			Bottom: rc.Bottom,
		}
		win32.FillRect(hdc, &selBar, t.BrAccent)
	} else if clip.LastPastedAt > 0 {
		pastedRc := win32.RECT{
			Left:   rc.Left + 1,
			Top:    rc.Top,
			Right:  rc.Left + 1 + t.Scale(2),
			Bottom: rc.Bottom,
		}
		win32.FillRect(hdc, &pastedRc, t.BrAccent)
	}

	win32.SetBkMode(hdc, win32.TRANSPARENT)

	// Ultra-subtle corner index (1..9, 0) for top 10 items only; items 10+ get full left width.
	contentLeft := rc.Left + t.Scale(6)
	if idx < 10 {
		numLabel := fmt.Sprintf("%d", (idx+1)%10)
		win32.SelectObject(hdc, t.FontTiny)
		win32.SetTextColor(hdc, t.TextIndex)
		gRc := win32.RECT{
			Left:   rc.Left + t.Scale(4),
			Top:    rc.Top + t.Scale(1),
			Right:  rc.Left + t.Scale(16),
			Bottom: rc.Top + t.Scale(14),
		}
		win32.DrawText(hdc, numLabel, &gRc, win32.DT_LEFT|win32.DT_SINGLELINE)
		contentLeft = rc.Left + t.Scale(16)
	}
	contentRight := rc.Right - t.Scale(6)

	// Only draw minimal right-side pills when truly meaningful (Pinned, #Tag, HTML/RTF, Full-text hit)
	badgeRight := contentRight
	badgeY := rc.Top + t.Scale(4)
	badgeH := t.Scale(15)

	if clip.Pinned {
		badgeRight = drawPill(hdc, t, "置顶", badgeRight, badgeY, badgeH, t.BrPinBadge, t.TextPrimary)
	}
	if clip.QuickPasteTag != "" {
		tagText := "#" + truncateRunes(clip.QuickPasteTag, 12)
		badgeRight = drawPill(hdc, t, tagText, badgeRight, badgeY, badgeH, t.BrTagBadge, t.TextPrimary)
	}
	if clip.Kind == model.KindText {
		if clip.HasFormat(model.FormatHTML) {
			badgeRight = drawPill(hdc, t, "HTML", badgeRight, badgeY, badgeH, t.BrBadge, t.TextMuted)
		} else if clip.HasFormat(model.FormatRTF) {
			badgeRight = drawPill(hdc, t, "RTF", badgeRight, badgeY, badgeH, t.BrBadge, t.TextMuted)
		}
	}
	if item.MatchedInFullText {
		badgeRight = drawPill(hdc, t, "全文", badgeRight, badgeY, badgeH, t.BrHighlight, t.TextHi)
	}

	if clip.Kind == model.KindImage {
		a.paintImageRowContent(hdc, clip, item.MatchSpans, contentLeft, contentRight, badgeRight, rc.Top, rc.Bottom, bgR, bgG, bgB, textColor)
		return
	}

	textRight := badgeRight
	if badgeRight < contentRight {
		textRight -= t.Scale(4)
	}
	if textRight < contentLeft+t.Scale(90) {
		textRight = contentRight
	}

	// Optional inline CSS hex color swatch when a #RRGGBB color code is copied.
	if r, g, b, ok := parseHexColorSwatch(clip.Description); ok {
		swSz := t.Scale(14)
		swTop := rc.Top + ((rc.Bottom-rc.Top)-swSz)/2
		swRc := win32.RECT{Left: contentLeft, Top: swTop, Right: contentLeft + swSz, Bottom: swTop + swSz}
		swBrush := win32.CreateSolidBrush(win32.RGB(r, g, b))
		win32.FillRect(hdc, &swRc, swBrush)
		win32.DeleteObject(swBrush)
		win32.FrameRect(hdc, &swRc, t.BrBorder)
		contentLeft += swSz + t.Scale(6)
	}

	a.paintHighlightedLines(hdc, clip.Description, item.MatchSpans, contentLeft, textRight, contentRight, rc.Top+t.Scale(3), rc.Bottom-t.Scale(2), textColor)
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
	padY := t.Scale(2)
	maxThumbH := (bottom - top) - padY*2
	if maxThumbH < 14 {
		maxThumbH = 14
	}
	maxThumbW := t.Scale(140)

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
			textX = drawX + int32(tw) + t.Scale(8)
		}
	}

	line1Top := top + t.Scale(3)
	line1Right := firstLineRight
	if firstLineRight < right {
		line1Right -= t.Scale(4)
	}
	if line1Right < textX+t.Scale(60) {
		line1Right = right
	}
	a.paintSingleLineHighlighted(hdc, clip.Description, 0, spans, textX, line1Top, line1Right, bottom, textColor)

	var metaParts []string
	if clip.SourceApp != "" {
		metaParts = append(metaParts, clip.SourceApp)
	}
	if clip.QuickPasteTag != "" {
		metaParts = append(metaParts, clip.QuickPasteTag)
	}
	if len(metaParts) > 0 {
		win32.SelectObject(hdc, t.FontSmall)
		win32.SetTextColor(hdc, t.TextMuted)
		metaTop := line1Top + t.LineHeightUI
		if metaTop+t.LineHeightSmall <= bottom {
			metaRc := win32.RECT{
				Left:   textX,
				Top:    metaTop,
				Right:  right,
				Bottom: bottom - t.Scale(1),
			}
			win32.DrawText(hdc, strings.Join(metaParts, " · "), &metaRc, win32.DT_LEFT|win32.DT_SINGLELINE|win32.DT_END_ELLIPSIS|win32.DT_NOPREFIX)
		}
	}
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
	lineH := t.LineHeightUI
	if lineH <= 0 {
		lineH = t.Scale(19)
	}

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
		if strings.ContainsRune(line, '\t') {
			// Replace 1-byte tab with 1-byte space to preserve exact UTF-8 byte offsets for MatchSpans.
			line = strings.ReplaceAll(line, "\t", " ")
		}
		y := top + int32(lineIdx)*lineH
		if y+t.Scale(12) > bottom {
			break
		}
		lineRight := fullRight
		if lineIdx == 0 {
			lineRight = firstLineRight
		}
		a.paintSingleLineHighlighted(hdc, line, lineStart, spans, left, y, lineRight, bottom, textColor)
		lineStart = nextStart
		lineIdx++
	}
}

func (a *App) paintSingleLineHighlighted(
	hdc uintptr,
	line string,
	lineByteOffset int,
	spans [][2]int,
	x, y, maxRight, maxBottom int32,
	textColor uint32,
) {
	if line == "" || maxRight <= x {
		return
	}
	t := a.theme
	win32.SelectObject(hdc, t.FontUI)
	lineH := t.LineHeightUI
	if lineH <= 0 {
		lineH = t.Scale(19)
	}
	lineBottom := y + lineH + 1
	if maxBottom > y && lineBottom > maxBottom {
		lineBottom = maxBottom
	}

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
		rc := win32.RECT{Left: x, Top: y, Right: maxRight, Bottom: lineBottom}
		win32.DrawText(hdc, line, &rc, win32.DT_LEFT|win32.DT_SINGLELINE|win32.DT_END_ELLIPSIS|win32.DT_NOPREFIX)
		return
	}

	curX := x
	pos := 0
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
			hiRc := win32.RECT{Left: curX, Top: y, Right: curX + sz.CX, Bottom: lineBottom}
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
	win32.SelectObject(hdc, t.FontTiny)
	sz := win32.GetTextExtent(hdc, text)
	padX := t.Scale(4)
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
	return rc.Left - t.Scale(3)
}

func truncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

func parseHexColorSwatch(s string) (r, g, b uint8, ok bool) {
	s = strings.TrimSpace(s)
	if len(s) != 7 || s[0] != '#' {
		return 0, 0, 0, false
	}
	hexByte := func(hi, lo byte) (uint8, bool) {
		hv, ok1 := fromHexDigit(hi)
		lv, ok2 := fromHexDigit(lo)
		if !ok1 || !ok2 {
			return 0, false
		}
		return (hv << 4) | lv, true
	}
	var ok1, ok2, ok3 bool
	r, ok1 = hexByte(s[1], s[2])
	g, ok2 = hexByte(s[3], s[4])
	b, ok3 = hexByte(s[5], s[6])
	return r, g, b, ok1 && ok2 && ok3
}

func fromHexDigit(c byte) (uint8, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}
