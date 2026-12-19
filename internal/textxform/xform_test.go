package textxform

import (
	"strings"
	"testing"
)

func TestApplyTransforms(t *testing.T) {
	got, err := Apply(KindTrim, "  \t hello world \r\n ")
	if err != nil || got != "hello world" {
		t.Fatalf("KindTrim = (%q, %v)", got, err)
	}

	got, err = Apply(KindSingleLine, "  line1 \r\n\t  line2\n\nline3  ")
	if err != nil || got != "line1 line2 line3" {
		t.Fatalf("KindSingleLine = (%q, %v)", got, err)
	}

	got, err = Apply(KindUpper, "abc_123")
	if err != nil || got != "ABC_123" {
		t.Fatalf("KindUpper = (%q, %v)", got, err)
	}

	got, err = Apply(KindLower, "ABC_123")
	if err != nil || got != "abc_123" {
		t.Fatalf("KindLower = (%q, %v)", got, err)
	}

	pretty, err := Apply(KindJSONPretty, `{"a":1,"b":[true,"ok"]}`)
	if err != nil || !strings.Contains(pretty, "\n  \"a\": 1") {
		t.Fatalf("KindJSONPretty = (%q, %v)", pretty, err)
	}

	mini, err := Apply(KindJSONMinify, pretty)
	if err != nil || mini != `{"a":1,"b":[true,"ok"]}` {
		t.Fatalf("KindJSONMinify = (%q, %v)", mini, err)
	}

	if _, err := Apply(KindJSONPretty, "{not-json"); err == nil {
		t.Fatal("expected error for invalid JSON")
	}

	decoded, err := Apply(KindURLDecode, "https://example.com/%E4%B8%AD%E6%96%87?q=a%20b&raw=%ZZ")
	if err != nil || decoded != "https://example.com/中文?q=a b&raw=%ZZ" {
		t.Fatalf("KindURLDecode = (%q, %v)", decoded, err)
	}

	sample := `See https://example.com/a?x=1, also http://intra.local:8080/doc. and C:\Users\demo\report.pdf plus "C:\Program Files\Tool\app.exe" and \\filesrv\share\build.zip (repeat https://example.com/a?x=1)`
	links, err := Apply(KindExtractLinks, sample)
	if err != nil {
		t.Fatalf("KindExtractLinks error: %v", err)
	}
	wantLinks := strings.Join([]string{
		"https://example.com/a?x=1",
		"http://intra.local:8080/doc",
		`C:\Users\demo\report.pdf`,
		`C:\Program Files\Tool\app.exe`,
		`\\filesrv\share\build.zip`,
	}, "\r\n")
	if links != wantLinks {
		t.Fatalf("KindExtractLinks:\ngot:\n%s\nwant:\n%s", links, wantLinks)
	}

	if _, err := Apply(KindExtractLinks, "just plain words without links"); err == nil {
		t.Fatal("expected error when no links/paths exist")
	}
}
