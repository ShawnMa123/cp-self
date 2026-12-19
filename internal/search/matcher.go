package search

import (
	"context"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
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
	PinnedOnly    bool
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
		PinnedOnly:    pq.PinnedOnly,
		CompileErr:    err,
	}

	if err != nil {
		res.Items = filterKindAndPin(clips, pq.KindFilter, pq.PinnedOnly)
		return res
	}

	if pq.Body == "" {
		res.Items = filterKindAndPin(clips, pq.KindFilter, pq.PinnedOnly)
		return res
	}

	// Parallelize large scans across CPU cores while preserving exact clip order.
	workers := 1
	if len(clips) >= 1500 || (pq.FullText && len(clips) >= 64) {
		workers = runtime.NumCPU()
		if workers > 8 {
			workers = 8
		}
		if workers < 1 {
			workers = 1
		}
	}

	if workers == 1 {
		res.Items = executeRange(ctx, clips, pq, loader)
		return res
	}

	// For /f full-text disk scans, heavy truncated blobs may be clustered in one region;
	// use dynamic work-stealing batches to keep all CPU cores busy while preserving order.
	if pq.FullText {
		type indexedMatch struct {
			idx int
			mr  MatchResult
		}
		var next atomic.Int64
		const batchSize = 32
		workerHits := make([][]indexedMatch, workers)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func(wid int) {
				defer wg.Done()
				var local []indexedMatch
				for {
					if ctx.Err() != nil {
						break
					}
					start := int(next.Add(batchSize) - batchSize)
					if start >= len(clips) {
						break
					}
					end := start + batchSize
					if end > len(clips) {
						end = len(clips)
					}
					for i := start; i < end; i++ {
						if ctx.Err() != nil {
							break
						}
						if mr, ok := matchSingleClip(&clips[i], pq, loader); ok {
							local = append(local, indexedMatch{idx: i, mr: mr})
						}
					}
				}
				workerHits[wid] = local
			}(w)
		}
		wg.Wait()

		total := 0
		for _, h := range workerHits {
			total += len(h)
		}
		all := make([]indexedMatch, 0, total)
		for _, h := range workerHits {
			all = append(all, h...)
		}
		sort.Slice(all, func(i, j int) bool { return all[i].idx < all[j].idx })
		merged := make([]MatchResult, len(all))
		for i, im := range all {
			merged[i] = im.mr
		}
		res.Items = merged
		return res
	}

	chunkSize := (len(clips) + workers - 1) / workers
	buckets := make([][]MatchResult, workers)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		lo := w * chunkSize
		if lo >= len(clips) {
			break
		}
		hi := lo + chunkSize
		if hi > len(clips) {
			hi = len(clips)
		}
		wg.Add(1)
		go func(idx, start, end int) {
			defer wg.Done()
			buckets[idx] = executeRange(ctx, clips[start:end], pq, loader)
		}(w, lo, hi)
	}
	wg.Wait()

	total := 0
	for _, b := range buckets {
		total += len(b)
	}
	merged := make([]MatchResult, 0, total)
	for _, b := range buckets {
		merged = append(merged, b...)
	}
	res.Items = merged
	return res
}

func executeRange(ctx context.Context, clips []model.Clip, pq *ParsedQuery, loader FullTextLoader) []MatchResult {
	items := make([]MatchResult, 0, min(len(clips), 64))
	for i := range clips {
		if i&31 == 0 && ctx.Err() != nil {
			break
		}
		if mr, ok := matchSingleClip(&clips[i], pq, loader); ok {
			items = append(items, mr)
		}
	}
	return items
}

func matchSingleClip(c *model.Clip, pq *ParsedQuery, loader FullTextLoader) (MatchResult, bool) {
	if pq.PinnedOnly && !c.Pinned {
		return MatchResult{}, false
	}
	if pq.KindFilter != 0 && c.Kind != pq.KindFilter {
		return MatchResult{}, false
	}

	if pq.TagOnly {
		if c.QuickPasteTag == "" {
			return MatchResult{}, false
		}
		if pq.matchText(c.QuickPasteTag, nil) {
			return MatchResult{
				Clip:          *c,
				MatchedInMeta: true,
			}, true
		}
		return MatchResult{}, false
	}

	var spans [][2]int
	if pq.matchText(c.Description, &spans) {
		return MatchResult{
			Clip:       *c,
			MatchSpans: mergeSpans(spans),
		}, true
	}

	// Also match metadata (QuickPasteTag, SourceApp, SourceTitle) so images/files
	// can be searched by app name or custom notes seamlessly.
	meta := buildSearchMeta(c)
	if meta != "" && pq.matchText(meta, nil) {
		return MatchResult{
			Clip:          *c,
			MatchedInMeta: true,
		}, true
	}

	// Match only the non-overlapping tail of InlineText (with small overlap window)
	// to avoid re-scanning Description bytes already checked above.
	if c.InlineText != "" && len(c.InlineText) > len(c.Description) {
		tailStart := len(c.Description) - 128
		if tailStart < 0 {
			tailStart = 0
		}
		for tailStart > 0 && !utf8.RuneStart(c.InlineText[tailStart]) {
			tailStart--
		}
		if pq.matchText(c.InlineText[tailStart:], nil) {
			return MatchResult{
				Clip:              *c,
				MatchedInFullText: true,
			}, true
		}
	}

	// Deep full-text search (/f or SearchFullText): stream untruncated blob on demand.
	if pq.FullText && c.TextTruncated && loader != nil {
		full, loadErr := loader(c)
		if loadErr == nil && pq.matchText(full, nil) {
			return MatchResult{
				Clip:              *c,
				MatchedInFullText: true,
			}, true
		}
	}
	return MatchResult{}, false
}

func filterKindAndPin(clips []model.Clip, kind model.ClipKind, pinnedOnly bool) []MatchResult {
	items := make([]MatchResult, 0, len(clips))
	for i := range clips {
		if pinnedOnly && !clips[i].Pinned {
			continue
		}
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
			return pq.regex.MatchString(text)
		}
		first := pq.regex.FindStringIndex(text)
		if first == nil {
			return false
		}
		if first[1] > first[0] {
			*spans = append(*spans, [2]int{first[0], first[1]})
		}
		// Only allocate FindAllStringIndex if there may be more matches after the first.
		if first[1] < len(text) {
			rest := pq.regex.FindAllStringIndex(text[first[1]:], 31)
			for _, loc := range rest {
				if loc[1] > loc[0] {
					*spans = append(*spans, [2]int{first[1] + loc[0], first[1] + loc[1]})
				}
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

	// Zero-allocation ASCII case-insensitive fast path when needle is pure ASCII.
	if isASCII(needle) {
		if spans == nil {
			return indexFoldASCII(text, needle) >= 0
		}
		found := false
		start := 0
		for len(*spans) < 32 && start <= len(text)-len(needle) {
			idx := indexFoldASCII(text[start:], needle)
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

// indexFoldASCII searches for lowercased ASCII needle inside arbitrary UTF-8 haystack
// with zero heap allocations.
func indexFoldASCII(haystack, lowerNeedle string) int {
	nLen := len(lowerNeedle)
	hLen := len(haystack)
	if nLen == 0 {
		return 0
	}
	if nLen > hLen {
		return -1
	}
	c0 := lowerNeedle[0]
	c0Upper := c0
	if c0 >= 'a' && c0 <= 'z' {
		c0Upper = c0 - ('a' - 'A')
	}
	limit := hLen - nLen
	for i := 0; i <= limit; i++ {
		b := haystack[i]
		if b != c0 && b != c0Upper {
			continue
		}
		match := true
		for j := 1; j < nLen; j++ {
			hb := haystack[i+j]
			if hb >= 'A' && hb <= 'Z' {
				hb += 'a' - 'A'
			}
			if hb != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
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
