package search

import (
	"fmt"
	"regexp"
	"strings"

	"cp-self/internal/config"
	"cp-self/internal/model"
)

// Options controls query parsing and matching behavior.
type Options struct {
	Mode          config.SearchMode
	CaseSensitive bool
	FullText      bool
	PinnedOnly    bool
	KindFilter    model.ClipKind // 0 means all kinds
}

// ParsedQuery holds the normalized flags and compiled matcher for a search input.
type ParsedQuery struct {
	Raw           string
	Body          string
	EffectiveMode config.SearchMode
	CaseSensitive bool
	FullText      bool
	TagOnly       bool
	PinnedOnly    bool
	KindFilter    model.ClipKind

	expr         boolNode
	containsTerm string
	containsLow  string
	regex        *regexp.Regexp
}

// ParseQuery parses prefixes (/f, /q, /r, /pin, /img, /txt, /file) and compiles the query body.
func ParseQuery(raw string, opts Options) (*ParsedQuery, error) {
	mode := opts.Mode
	if mode == "" {
		mode = config.SearchModeWildcard
	}
	pq := &ParsedQuery{
		Raw:           raw,
		EffectiveMode: mode,
		CaseSensitive: opts.CaseSensitive,
		FullText:      opts.FullText,
		PinnedOnly:    opts.PinnedOnly,
		KindFilter:    opts.KindFilter,
	}

	rest := strings.TrimLeft(raw, " \t")
	for {
		consumed := false
		if tok, after, ok := popPrefix(rest); ok {
			switch tok {
			case "f":
				pq.FullText = true
				rest = after
				consumed = true
			case "q":
				pq.TagOnly = true
				rest = after
				consumed = true
			case "r":
				pq.EffectiveMode = config.SearchModeRegex
				rest = after
				consumed = true
			case "pin", "pinned":
				pq.PinnedOnly = true
				rest = after
				consumed = true
			case "img", "image":
				pq.KindFilter = model.KindImage
				rest = after
				consumed = true
			case "txt", "text":
				pq.KindFilter = model.KindText
				rest = after
				consumed = true
			case "file", "files":
				pq.KindFilter = model.KindFiles
				rest = after
				consumed = true
			}
		}
		if !consumed {
			break
		}
	}

	pq.Body = rest
	if strings.TrimSpace(pq.Body) == "" {
		pq.Body = ""
		return pq, nil
	}

	switch pq.EffectiveMode {
	case config.SearchModeContains:
		pq.containsTerm = pq.Body
		if !pq.CaseSensitive {
			pq.containsLow = strings.ToLower(pq.Body)
		}
		return pq, nil

	case config.SearchModeRegex:
		pattern := pq.Body
		if !pq.CaseSensitive {
			pattern = "(?i)" + pattern
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return pq, fmt.Errorf("regex error: %w", err)
		}
		pq.regex = re
		return pq, nil

	default:
		pq.EffectiveMode = config.SearchModeWildcard
		tokens := tokenizeWildcard(pq.Body)
		if len(tokens) == 0 {
			pq.Body = ""
			return pq, nil
		}
		p := &wcParser{
			tokens:        tokens,
			caseSensitive: pq.CaseSensitive,
		}
		node := p.parseOr()
		pq.expr = node
		return pq, nil
	}
}

func popPrefix(s string) (cmd string, after string, ok bool) {
	if len(s) < 2 || (s[0] != '/' && s[0] != '\\') {
		return "", s, false
	}
	end := 1
	for end < len(s) && s[end] != ' ' && s[end] != '\t' {
		end++
	}
	cmd = strings.ToLower(s[1:end])
	switch cmd {
	case "f", "q", "r", "pin", "pinned", "img", "image", "txt", "text", "file", "files":
		if end == len(s) {
			return cmd, "", true
		}
		return cmd, strings.TrimLeft(s[end:], " \t"), true
	default:
		return "", s, false
	}
}

type tokenKind int

const (
	tokTerm tokenKind = iota
	tokAnd
	tokOr
	tokNot
	tokLParen
	tokRParen
)

type wcToken struct {
	kind   tokenKind
	text   string
	quoted bool
}

func tokenizeWildcard(s string) []wcToken {
	var out []wcToken
	i := 0
	n := len(s)
	for i < n {
		for i < n && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}
		switch s[i] {
		case '(':
			out = append(out, wcToken{kind: tokLParen, text: "("})
			i++
		case ')':
			out = append(out, wcToken{kind: tokRParen, text: ")"})
			i++
		case '!':
			out = append(out, wcToken{kind: tokNot, text: "!"})
			i++
		case '"':
			i++
			var b strings.Builder
			for i < n && s[i] != '"' {
				if s[i] == '\\' && i+1 < n && (s[i+1] == '"' || s[i+1] == '\\') {
					i++
				}
				b.WriteByte(s[i])
				i++
			}
			if i < n && s[i] == '"' {
				i++
			}
			if b.Len() > 0 {
				out = append(out, wcToken{kind: tokTerm, text: b.String(), quoted: true})
			}
		default:
			start := i
			for i < n && s[i] != ' ' && s[i] != '\t' && s[i] != '(' && s[i] != ')' {
				i++
			}
			word := s[start:i]
			upper := strings.ToUpper(word)
			switch upper {
			case "AND":
				out = append(out, wcToken{kind: tokAnd, text: word})
			case "OR":
				out = append(out, wcToken{kind: tokOr, text: word})
			case "NOT":
				out = append(out, wcToken{kind: tokNot, text: word})
			default:
				out = append(out, wcToken{kind: tokTerm, text: word})
			}
		}
	}
	return out
}

type boolNode interface {
	eval(text string, spans *[][2]int) bool
}

type orNode struct {
	left, right boolNode
}

func (n *orNode) eval(text string, spans *[][2]int) bool {
	var ls, rs [][2]int
	lOk := n.left.eval(text, &ls)
	rOk := n.right.eval(text, &rs)
	if lOk && spans != nil {
		*spans = append(*spans, ls...)
	}
	if rOk && spans != nil {
		*spans = append(*spans, rs...)
	}
	return lOk || rOk
}

type andNode struct {
	left, right boolNode
}

func (n *andNode) eval(text string, spans *[][2]int) bool {
	var ls, rs [][2]int
	if !n.left.eval(text, &ls) {
		return false
	}
	if !n.right.eval(text, &rs) {
		return false
	}
	if spans != nil {
		*spans = append(*spans, ls...)
		*spans = append(*spans, rs...)
	}
	return true
}

type notNode struct {
	inner boolNode
}

func (n *notNode) eval(text string, _ *[][2]int) bool {
	return !n.inner.eval(text, nil)
}

type termNode struct {
	raw           string
	lower         string
	caseSensitive bool
	re            *regexp.Regexp
}

func newTermNode(term string, caseSensitive bool) *termNode {
	// Leading/trailing '*' wildcards are redundant for substring matching.
	trimmed := strings.Trim(term, "*")
	if trimmed == "" {
		return &termNode{raw: "", caseSensitive: caseSensitive}
	}
	tn := &termNode{
		raw:           trimmed,
		caseSensitive: caseSensitive,
	}
	if strings.ContainsAny(trimmed, "*?") {
		var b strings.Builder
		if !caseSensitive {
			b.WriteString("(?is)")
		} else {
			b.WriteString("(?s)")
		}
		for i := 0; i < len(trimmed); i++ {
			switch trimmed[i] {
			case '*':
				b.WriteString(".*?")
			case '?':
				b.WriteString(".")
			default:
				b.WriteString(regexp.QuoteMeta(trimmed[i : i+1]))
			}
		}
		if re, err := regexp.Compile(b.String()); err == nil {
			tn.re = re
		}
	} else if !caseSensitive {
		tn.lower = strings.ToLower(trimmed)
	}
	return tn
}

func (n *termNode) eval(text string, spans *[][2]int) bool {
	if n.raw == "" {
		return true
	}
	if n.re != nil {
		if spans == nil {
			return n.re.FindStringIndex(text) != nil
		}
		locs := n.re.FindAllStringIndex(text, 32)
		if len(locs) == 0 {
			return false
		}
		for _, loc := range locs {
			if loc[1] > loc[0] {
				*spans = append(*spans, [2]int{loc[0], loc[1]})
			}
		}
		return true
	}

	if n.caseSensitive {
		return findLiteralSpans(text, n.raw, true, spans)
	}
	return findLiteralSpans(text, n.lower, false, spans)
}

type wcParser struct {
	tokens        []wcToken
	pos           int
	caseSensitive bool
}

func (p *wcParser) peek() (wcToken, bool) {
	if p.pos >= len(p.tokens) {
		return wcToken{}, false
	}
	return p.tokens[p.pos], true
}

func (p *wcParser) parseOr() boolNode {
	left := p.parseAnd()
	for {
		tok, ok := p.peek()
		if !ok || tok.kind != tokOr {
			break
		}
		p.pos++
		right := p.parseAnd()
		if right == nil {
			break
		}
		if left == nil {
			left = right
		} else {
			left = &orNode{left: left, right: right}
		}
	}
	return left
}

func (p *wcParser) parseAnd() boolNode {
	left := p.parseUnary()
	for {
		tok, ok := p.peek()
		if !ok || tok.kind == tokOr || tok.kind == tokRParen {
			break
		}
		if tok.kind == tokAnd {
			p.pos++
		}
		right := p.parseUnary()
		if right == nil {
			break
		}
		if left == nil {
			left = right
		} else {
			left = &andNode{left: left, right: right}
		}
	}
	return left
}

func (p *wcParser) parseUnary() boolNode {
	tok, ok := p.peek()
	if !ok {
		return nil
	}
	if tok.kind == tokNot {
		p.pos++
		inner := p.parseUnary()
		if inner == nil {
			return nil
		}
		return &notNode{inner: inner}
	}
	if tok.kind == tokLParen {
		p.pos++
		inner := p.parseOr()
		if next, ok := p.peek(); ok && next.kind == tokRParen {
			p.pos++
		}
		return inner
	}
	if tok.kind == tokTerm {
		p.pos++
		return newTermNode(tok.text, p.caseSensitive)
	}
	// Tolerate misplaced operator as a literal term instead of failing.
	p.pos++
	return newTermNode(tok.text, p.caseSensitive)
}
