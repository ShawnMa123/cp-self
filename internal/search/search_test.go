package search

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"cp-self/internal/config"
	"cp-self/internal/model"
)

func sampleClips() []model.Clip {
	return []model.Clip{
		{
			ID:          1,
			Kind:        model.KindText,
			Description: "ERROR: connection timeout to 10.20.30.40 on port 5432",
			InlineText:  "ERROR: connection timeout to 10.20.30.40 on port 5432",
			SourceApp:   "WindowsTerminal.exe",
		},
		{
			ID:            2,
			Kind:          model.KindText,
			Description:   "short summary of a very large document",
			InlineText:    "short summary of a very large document",
			TextTruncated: true,
			QuickPasteTag: "prod-k8s",
			SourceApp:     "code.exe",
		},
		{
			ID:            3,
			Kind:          model.KindImage,
			Description:   "[Image 1920x1080 PNG 142.0 KB]",
			QuickPasteTag: "报错截图",
			SourceApp:     "WeChat.exe",
		},
		{
			ID:          4,
			Kind:        model.KindFiles,
			Description: "[2 Files] report.pdf\nC:\\docs\\report.pdf\nC:\\docs\\notes.txt",
			SourceApp:   "explorer.exe",
		},
		{
			ID:          5,
			Kind:        model.KindText,
			Description: "foo bar baz alpha beta",
			InlineText:  "foo bar baz alpha beta",
			SourceApp:   "notepad.exe",
		},
	}
}

func TestWildcardBooleanSearch(t *testing.T) {
	clips := sampleClips()

	// Implicit AND + wildcard
	res := Execute(context.Background(), clips, "err* timeout", Options{Mode: config.SearchModeWildcard}, nil)
	if len(res.Items) != 1 || res.Items[0].Clip.ID != 1 {
		t.Fatalf("expected clip 1, got %+v", res.Items)
	}
	if len(res.Items[0].MatchSpans) == 0 {
		t.Fatal("expected highlight spans")
	}

	// OR + NOT / !
	res = Execute(context.Background(), clips, "foo !baz OR report*", Options{Mode: config.SearchModeWildcard}, nil)
	if len(res.Items) != 1 || res.Items[0].Clip.ID != 4 {
		t.Fatalf("expected only clip 4, got %+v", res.Items)
	}

	// Quoted phrase
	res = Execute(context.Background(), clips, `"connection timeout"`, Options{Mode: config.SearchModeWildcard}, nil)
	if len(res.Items) != 1 || res.Items[0].Clip.ID != 1 {
		t.Fatalf("quoted phrase expected clip 1, got %+v", res.Items)
	}
}

func TestContainsModeLiteral(t *testing.T) {
	clips := []model.Clip{
		{ID: 1, Kind: model.KindText, Description: "a*b OR c"},
		{ID: 2, Kind: model.KindText, Description: "axxb"},
	}
	res := Execute(context.Background(), clips, "a*b", Options{Mode: config.SearchModeContains}, nil)
	if len(res.Items) != 1 || res.Items[0].Clip.ID != 1 {
		t.Fatalf("contains mode should match literal a*b only: %+v", res.Items)
	}
	if len(res.Items[0].MatchSpans) != 1 || res.Items[0].MatchSpans[0] != [2]int{0, 3} {
		t.Fatalf("unexpected highlight spans: %+v", res.Items[0].MatchSpans)
	}
}

func TestRegexModeHighlightsCaseAndInvalidSyntax(t *testing.T) {
	clips := sampleClips()

	// IP regex + highlight verification
	res := Execute(context.Background(), clips, `\b\d{1,3}(\.\d{1,3}){3}\b`, Options{Mode: config.SearchModeRegex}, nil)
	if res.CompileErr != nil {
		t.Fatalf("unexpected compile error: %v", res.CompileErr)
	}
	if len(res.Items) != 1 || res.Items[0].Clip.ID != 1 {
		t.Fatalf("expected clip 1, got %+v", res.Items)
	}
	sp := res.Items[0].MatchSpans[0]
	matched := clips[0].Description[sp[0]:sp[1]]
	if matched != "10.20.30.40" {
		t.Fatalf("highlighted text = %q, want 10.20.30.40", matched)
	}

	// Case-sensitive toggle
	resCS := Execute(context.Background(), clips, `error`, Options{Mode: config.SearchModeRegex, CaseSensitive: true}, nil)
	if len(resCS.Items) != 0 {
		t.Fatalf("expected 0 case-sensitive matches for lowercase 'error', got %d", len(resCS.Items))
	}

	// Invalid regex should return CompileErr AND keep list visible
	resBad := Execute(context.Background(), clips, `^err(or`, Options{Mode: config.SearchModeRegex}, nil)
	if resBad.CompileErr == nil {
		t.Fatal("expected CompileErr for unclosed paren")
	}
	if len(resBad.Items) != len(clips) {
		t.Fatalf("expected all %d clips kept visible on invalid regex, got %d", len(clips), len(resBad.Items))
	}
}

func TestPrefixesFullTextTagInlineRegexAndKinds(t *testing.T) {
	clips := sampleClips()
	loader := func(c *model.Clip) (string, error) {
		if c.ID == 2 {
			return "deep hidden secret needle_9981 inside 50KB document", nil
		}
		return c.InlineText, nil
	}

	// Without /f, truncated blob is not scanned
	res := Execute(context.Background(), clips, "needle_9981", Options{Mode: config.SearchModeWildcard}, loader)
	if len(res.Items) != 0 {
		t.Fatalf("expected 0 without /f, got %d", len(res.Items))
	}

	// With /f + /r inline regex
	res = Execute(context.Background(), clips, `/f /r needle_\d+`, Options{Mode: config.SearchModeWildcard}, loader)
	if len(res.Items) != 1 || res.Items[0].Clip.ID != 2 || !res.Items[0].MatchedInFullText {
		t.Fatalf("expected clip 2 full-text match, got %+v", res.Items)
	}

	// With /q tag search
	res = Execute(context.Background(), clips, `/q 报错`, Options{Mode: config.SearchModeWildcard}, nil)
	if len(res.Items) != 1 || res.Items[0].Clip.ID != 3 {
		t.Fatalf("expected clip 3 tag match, got %+v", res.Items)
	}

	// With /img kind filter alone and combined with app name
	res = Execute(context.Background(), clips, `/img`, Options{Mode: config.SearchModeWildcard}, nil)
	if len(res.Items) != 1 || res.Items[0].Clip.ID != 3 {
		t.Fatalf("expected clip 3 from /img, got %+v", res.Items)
	}
	res = Execute(context.Background(), clips, `/img wechat`, Options{Mode: config.SearchModeWildcard}, nil)
	if len(res.Items) != 1 || res.Items[0].Clip.ID != 3 {
		t.Fatalf("expected clip 3 from /img wechat, got %+v", res.Items)
	}

	// Unicode case-insensitive highlight spans
	uniClips := []model.Clip{{ID: 9, Kind: model.KindText, Description: "测试报错ABC截图"}}
	res = Execute(context.Background(), uniClips, "abc", Options{Mode: config.SearchModeContains}, nil)
	if len(res.Items) != 1 || len(res.Items[0].MatchSpans) != 1 {
		t.Fatalf("expected unicode highlight match, got %+v", res.Items)
	}
	sp := res.Items[0].MatchSpans[0]
	if got := uniClips[0].Description[sp[0]:sp[1]]; !strings.EqualFold(got, "ABC") {
		t.Fatalf("unicode span extracted %q, want ABC", got)
	}
	// /pin prefix and PinnedOnly option
	pinClips := []model.Clip{
		{ID: 1, Kind: model.KindText, Description: "normal note", Pinned: false},
		{ID: 2, Kind: model.KindText, Description: "pinned sql template", Pinned: true},
		{ID: 3, Kind: model.KindImage, Description: "pinned diagram", Pinned: true},
	}
	res = Execute(context.Background(), pinClips, "/pin", Options{Mode: config.SearchModeWildcard}, nil)
	if len(res.Items) != 2 || !res.PinnedOnly {
		t.Fatalf("expected 2 pinned items from /pin, got %d (PinnedOnly=%v)", len(res.Items), res.PinnedOnly)
	}
	res = Execute(context.Background(), pinClips, "/pin /txt sql", Options{Mode: config.SearchModeWildcard}, nil)
	if len(res.Items) != 1 || res.Items[0].Clip.ID != 2 {
		t.Fatalf("expected clip 2 from /pin /txt sql, got %+v", res.Items)
	}
	res = Execute(context.Background(), pinClips, "", Options{Mode: config.SearchModeWildcard, PinnedOnly: true}, nil)
	if len(res.Items) != 2 {
		t.Fatalf("expected 2 pinned items from PinnedOnly option, got %d", len(res.Items))
	}
}

func BenchmarkSearchRegex10000(b *testing.B) {
	clips := make([]model.Clip, 10000)
	for i := range clips {
		desc := fmt.Sprintf("log line %d service=api status=200 latency=%dms host=10.0.%d.%d", i, i%90, (i/250)%255, i%255)
		if i%500 == 0 {
			desc = fmt.Sprintf("ERROR timeout connecting to 192.168.1.%d attempt=%d", i%255, i)
		}
		clips[i] = model.Clip{
			ID:          int64(i + 1),
			Kind:        model.KindText,
			Description: desc,
			InlineText:  desc,
		}
	}
	opts := Options{Mode: config.SearchModeRegex}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res := Execute(context.Background(), clips, `error.*192\.168\.1\.\d+`, opts, nil)
		if len(res.Items) == 0 {
			b.Fatal("expected matches")
		}
	}
}
