package search

import (
	"context"
	"sort"
	"strings"
	"unicode/utf8"

	"cp-self/internal/config"
	"cp-self/internal/model"
)

// FullTextLoader loads the untruncated text of a clip on demand (for /f full-text search).
type FullTextLoader func(clip *model.Clip) (string, error)

// MatchResult pairs a matched clip with highlight spans within clip.Description.
type MatchResult struct {
	Clip              model.Clip
	MatchSpans        [][2]int
	MatchedInFullText bool
	MatchedInMeta     bool
}

// QueryResult is the structured output of Execute.
type QueryResult struct {
	Items         []MatchResult
	TotalClips    int
	EffectiveMode config.SearchMode
	EffectiveKind model.ClipKind
	FullText      bool
	TagOnly       bool
	CompileErr    error
}

// Execute filters clips against rawQuery according to opts, returning matches with highlight spans.
// If regex compilation fails, CompileErr is populated and clips (filtered by kind) are kept visible
// so the UI can display an inline red error banner without blanking out the user's list.
func Execute(ctx context.Context, clips []model.Clip, rawQuery string, opts Options, loader FullTextLoader) QueryResult {
	if ctx == nil {
		ctx = context.Background()
	}

	pq, err := ParseQuery(rawQuery, opts)
	res := QueryResult{
		TotalClips:    len(clips),
		EffectiveMode: pq.EffectiveMode,
		EffectiveKind: pq.KindFilter,
		FullText:      pq.FullText,
		TagOnly:       pq.TagOnly,
		CompileErr:    err,
	}

	if err != nil {
		res.Items = filterKindOnly(clips, pq.KindFilter)
		return res
	}

	if pq.Body == "" {
		res.Items = filterKindOnly(clips, pq.KindFilter)
		return res
	}

	items := make([]MatchResult, 0, min(len(clips), 64))
	for i := range clips {
		if i&63 == 0 {
			if ctx.Err() != nil {
				break
			}
		}
		c := &clips[i]
		if pq.KindFilter != 0 && c.Kind != pq.KindFilter {
			continue
		}

		if pq.TagOnly {
			if c.QuickPasteTag == "" {
				continue
			}
			if pq.matchText(c.QuickPasteTag, nil) {
				items = append(items, MatchResult{
					Clip:          *c,
					MatchedInMeta: true,
				})
			}
			continue
		}

		var spans [][2]int
		if pq.matchText(c.Description, &spans) {
			items = append(items, MatchResult{
				Clip:       *c,
				MatchSpans: mergeSpans(spans),
			})
			continue
		}

		// Also match metadata (QuickPasteTag, SourceApp, SourceTitle) so images/files
		// can be searched by app name or custom notes seamlessly.
		meta := buildSearchMeta(c)
		if meta != "" && pq.matchText(meta, nil) {
			items = append(items, MatchResult{
				Clip:          *c,
				MatchedInMeta: true,
			})
			continue
		}

		// Match inline text if longer than Description.
		if c.InlineText != "" && len(c.InlineText) > len(c.Description) {
			if pq.matchText(c.InlineText, nil) {
				items = append(items, MatchResult{
					Clip:              *c,
					MatchedInFullText: true,
				})
				continue
			}
		}

		// Deep full-text search (/f or SearchFullText): stream untruncated blob on demand.
		if pq.FullText && c.TextTruncated && loader != nil {
			if ctx.Err() != nil {
				break
			}
			full, loadErr := loader(c)
			if loadErr == nil && pq.matchText(full, nil) {
				items = append(items, MatchResult{
					Clip:              *c,
					MatchedInFullText: true,
				})
			}
		}
	}

	res.Items = items
	return res
}

func filterKindOnly(clips []model.Clip, kind model.ClipKind) []MatchResult {
	items := make([]MatchResult, 0, len(clips))
	for i := range clips {
		if kind != 0 && clips[i].Kind != kind {
			continue
		}
		items = append(items, MatchResult{Clip: clips[i]})
	}
	return items
}

func buildSearchMeta(c *model.Clip) string {
	if c.QuickPasteTag == "" && c.SourceApp == "" && c.SourceTitle == "" {
		return ""
	}
	var b strings.Builder
	if c.QuickPasteTag != "" {
		b.WriteString(c.QuickPasteTag)
	}
	if c.SourceApp != "" {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(c.SourceApp)
	}
	if c.SourceTitle != "" {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(c.SourceTitle)
	}
	return b.String()
}

func (pq *ParsedQuery) matchText(text string, spans *[][2]int) bool {
	if pq.Body == "" {
		return true
	}
	switch pq.EffectiveMode {
	case config.SearchModeContains:
		if pq.CaseSensitive {
			return findLiteralSpans(text, pq.containsTerm, true, spans)
		}
		return findLiteralSpans(text, pq.containsLow, false, spans)

	case config.SearchModeRegex:
		if pq.regex == nil {
			return false
		}
		if spans == nil {
			return pq.regex.FindStringIndex(text) != nil
		}
		locs := pq.regex.FindAllStringIndex(text, 32)
		if len(locs) == 0 {
			return false
		}
		for _, loc := range locs {
			if loc[1] > loc[0] {
				*spans = append(*spans, [2]int{loc[0], loc[1]})
			}
		}
		return true

	default:
		if pq.expr == nil {
			return true
		}
		return pq.expr.eval(text, spans)
	}
}

// findLiteralSpans finds literal occurrences of needle in text.
// When caseSensitive is false, needle must already be lowercased.
// Byte offsets appended to spans always map cleanly to the original text.
func findLiteralSpans(text, needle string, caseSensitive bool, spans *[][2]int) bool {
	if needle == "" {
		return true
	}
	if caseSensitive {
		if spans == nil {
			return strings.Contains(text, needle)
		}
		found := false
		start := 0
		for len(*spans) < 32 {
			idx := strings.Index(text[start:], needle)
			if idx < 0 {
				break
			}
			abs := start + idx
			*spans = append(*spans, [2]int{abs, abs + len(needle)})
			found = true
			start = abs + len(needle)
		}
		return found
	}

	// Fast ASCII path when both strings are pure ASCII (covers most code/logs).
	if isASCII(text) && isASCII(needle) {
		low := strings.ToLower(text)
		if spans == nil {
			return strings.Contains(low, needle)
		}
		found := false
		start := 0
		for len(*spans) < 32 {
			idx := strings.Index(low[start:], needle)
			if idx < 0 {
				break
			}
			abs := start + idx
			*spans = append(*spans, [2]int{abs, abs + len(needle)})
			found = true
			start = abs + len(needle)
		}
		return found
	}

	// Unicode-safe case-insensitive matching preserving original byte offsets.
	needleRunes := []rune(needle)
	nLen := len(needleRunes)
	if nLen == 0 {
		return true
	}
	if spans == nil {
		return strings.Contains(strings.ToLower(text), needle)
	}

	type runePos struct {
		r      rune
		offset int
		size   int
	}
	var rps []runePos
	for i := 0; i < len(text); {
		r, sz := utf8.DecodeRuneInString(text[i:])
		lr := strings.ToLower(string(r))
		for _, sub := range lr {
			rps = append(rps, runePos{r: sub, offset: i, size: sz})
		}
		i += sz
	}

	found := false
	for i := 0; i+nLen <= len(rps) && len(*spans) < 32; {
		match := true
		for j := 0; j < nLen; j++ {
			if rps[i+j].r != needleRunes[j] {
				match = false
				break
			}
		}
		if match {
			sOff := rps[i].offset
			last := rps[i+nLen-1]
			eOff := last.offset + last.size
			*spans = append(*spans, [2]int{sOff, eOff})
			found = true
			i += nLen
		} else {
			i++
		}
	}
	return found
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func mergeSpans(spans [][2]int) [][2]int {
	if len(spans) <= 1 {
		return spans
	}
	sort.Slice(spans, func(i, j int) bool {
		if spans[i][0] != spans[j][0] {
			return spans[i][0] < spans[j][0]
		}
		return spans[i][1] < spans[j][1]
	})
	merged := spans[:1]
	for _, sp := range spans[1:] {
		last := &merged[len(merged)-1]
		if sp[0] <= last[1] {
			if sp[1] > last[1] {
				last[1] = sp[1]
			}
		} else {
			merged = append(merged, sp)
		}
	}
	return merged
}
