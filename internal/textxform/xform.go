package textxform

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
)

// Kind identifies a built-in stateless text transformation applied on paste/copy.
type Kind int

const (
	KindTrim Kind = iota + 1
	KindSingleLine
	KindUpper
	KindLower
	KindJSONPretty
	KindJSONMinify
	KindURLDecode
	KindExtractLinks
)

// Label returns a concise Chinese menu label for kind.
func (k Kind) Label() string {
	switch k {
	case KindTrim:
		return "去除首尾空白"
	case KindSingleLine:
		return "合并为单行"
	case KindUpper:
		return "全部转为大写"
	case KindLower:
		return "全部转为小写"
	case KindJSONPretty:
		return "JSON 格式化"
	case KindJSONMinify:
		return "JSON 压缩单行"
	case KindURLDecode:
		return "URL 解码 (%XX)"
	case KindExtractLinks:
		return "提取链接 / 路径"
	default:
		return "文本转换"
	}
}

// Apply transforms input according to kind without mutating stored history.
func Apply(kind Kind, input string) (string, error) {
	switch kind {
	case KindTrim:
		return strings.TrimSpace(input), nil

	case KindSingleLine:
		return collapseSingleLine(input), nil

	case KindUpper:
		return strings.ToUpper(input), nil

	case KindLower:
		return strings.ToLower(input), nil

	case KindJSONPretty:
		trimmed := strings.TrimSpace(input)
		if trimmed == "" {
			return "", errors.New("内容为空，无法格式化 JSON")
		}
		var buf bytes.Buffer
		if err := json.Indent(&buf, []byte(trimmed), "", "  "); err != nil {
			return "", errors.New("内容不是有效的 JSON")
		}
		return buf.String(), nil

	case KindJSONMinify:
		trimmed := strings.TrimSpace(input)
		if trimmed == "" {
			return "", errors.New("内容为空，无法压缩 JSON")
		}
		var buf bytes.Buffer
		if err := json.Compact(&buf, []byte(trimmed)); err != nil {
			return "", errors.New("内容不是有效的 JSON")
		}
		return buf.String(), nil

	case KindURLDecode:
		return percentDecode(input), nil

	case KindExtractLinks:
		links := extractLinksAndPaths(input)
		if len(links) == 0 {
			return "", errors.New("未在文本中识别到 URL 或文件路径")
		}
		return strings.Join(links, "\r\n"), nil

	default:
		return input, nil
	}
}

func collapseSingleLine(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if b.Len() > 0 {
				inSpace = true
			}
			continue
		}
		if inSpace {
			b.WriteByte(' ')
			inSpace = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// percentDecode decodes RFC 3986 %XX byte sequences without importing net/url
// (preserving the project's strict zero-net-import guarantee).
func percentDecode(s string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			hi := fromHex(s[i+1])
			lo := fromHex(s[i+2])
			if hi >= 0 && lo >= 0 {
				out = append(out, byte((hi<<4)|lo))
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return string(out)
}

func fromHex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	default:
		return -1
	}
}

func extractLinksAndPaths(s string) []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(cand string) {
		cand = strings.TrimRight(cand, ".,;:!?)]}>\"'")
		if cand == "" {
			return
		}
		if _, dup := seen[cand]; dup {
			return
		}
		seen[cand] = struct{}{}
		out = append(out, cand)
	}

	// Scan whitespace/delimiter-separated tokens for http(s)://, UNC \\host\share, and drive paths C:\...
	i := 0
	n := len(s)
	for i < n {
		if hasPrefixFold(s[i:], "http://") || hasPrefixFold(s[i:], "https://") {
			j := i
			for j < n && !isURLStopByte(s[j]) {
				j++
			}
			add(s[i:j])
			i = j
			continue
		}
		if i+3 < n && isASCIIAlpha(s[i]) && s[i+1] == ':' && (s[i+2] == '\\' || s[i+2] == '/') {
			if i == 0 || isPathLeadBoundary(s[i-1]) {
				quoted := i > 0 && (s[i-1] == '"' || s[i-1] == '\'')
				j := i
				for j < n && !isPathStopByte(s[j], quoted) {
					j++
				}
				add(s[i:j])
				i = j
				continue
			}
		}
		if i+4 < n && s[i] == '\\' && s[i+1] == '\\' && !isPathStopByte(s[i+2], false) {
			if i == 0 || isPathLeadBoundary(s[i-1]) {
				quoted := i > 0 && (s[i-1] == '"' || s[i-1] == '\'')
				j := i
				for j < n && !isPathStopByte(s[j], quoted) {
					j++
				}
				if strings.Count(s[i:j], "\\") >= 3 {
					add(s[i:j])
				}
				i = j
				continue
			}
		}
		i++
	}
	return out
}

func hasPrefixFold(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	return strings.EqualFold(s[:len(prefix)], prefix)
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isPathLeadBoundary(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', '"', '\'', '(', '[', '<', '=', ',':
		return true
	}
	return false
}

func isURLStopByte(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', '"', '\'', '<', '>', '`', '{', '}':
		return true
	}
	return false
}

func isPathStopByte(b byte, quoted bool) bool {
	if !quoted && b == ' ' {
		return true
	}
	switch b {
	case '\r', '\n', '\t', '"', '\'', '<', '>', '|', '(', ')', '[', ']', '{', '}', ';', ',':
		return true
	}
	return false
}
