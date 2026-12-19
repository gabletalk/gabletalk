// Package linkpreview finds links in message text and fetches a short text
// preview (title, description, site name) of each, guarding against SSRF.
package linkpreview

import (
	"net/url"
	"regexp"
	"strings"
)

// MaxURLs is how many links of one message get a preview.
const MaxURLs = 3

// MaxURLLen is the longest link that is previewed.
const MaxURLLen = 2048

var (
	fenceRe  = regexp.MustCompile("(?s)```.*?(```|$)")
	inlineRe = regexp.MustCompile("`[^`\n]*`")
	urlRe    = regexp.MustCompile(`(?i)https?://[^\s<>"'\x60]+`)
)

// ExtractURLs returns up to MaxURLs distinct http(s) links of a Markdown
// message body in order of appearance. Links inside code are ignored.
func ExtractURLs(body string) []string {
	body = fenceRe.ReplaceAllString(body, " ")
	body = inlineRe.ReplaceAllString(body, " ")
	var out []string
	seen := map[string]bool{}
	for _, m := range urlRe.FindAllString(body, -1) {
		u := trimURL(m)
		if u == "" || len(u) > MaxURLLen || seen[u] {
			continue
		}
		p, err := url.Parse(u)
		if err != nil || p.Host == "" || p.User != nil {
			continue
		}
		seen[u] = true
		out = append(out, u)
		if len(out) == MaxURLs {
			break
		}
	}
	return out
}

// trimURL drops Markdown escapes and the punctuation that ends a sentence or
// closes a Markdown link around the URL rather than belonging to it.
func trimURL(s string) string {
	s = unescape(s)
	for s != "" {
		last := s[len(s)-1]
		switch {
		case strings.IndexByte(".,;:!?*~_", last) >= 0:
			s = s[:len(s)-1]
		case last == ')' && strings.Count(s, "(") < strings.Count(s, ")"):
			s = s[:len(s)-1]
		case last == ']' && strings.Count(s, "[") < strings.Count(s, "]"):
			s = s[:len(s)-1]
		default:
			return s
		}
	}
	return s
}

// unescape removes Markdown backslash escapes before ASCII punctuation.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", s[i+1]) >= 0 {
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
