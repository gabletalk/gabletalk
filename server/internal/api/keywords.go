package api

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"server/internal/httpx"
)

// Keyword alerts: words a user wants to be notified about as if they had been
// mentioned. Stored in user_prefs.ui.keywords; matched in notifyMessage against the plain text of
// each new message (and of a forwarded snapshot). Matching ignores case; a keyword that starts or
// ends with a letter or digit of a space-separated script only matches whole words there ("api"
// does not match "rapid"), while Chinese, Japanese and similar text matches anywhere.

const (
	maxKeywords   = 30
	maxKeywordLen = 40
)

// parseKeywords validates PATCH /me/prefs {keywords}: trimmed, de-duplicated (ignoring case),
// 1-40 characters each, at most 30.
func parseKeywords(raw json.RawMessage) ([]string, error) {
	var in []string
	if json.Unmarshal(raw, &in) != nil {
		return nil, httpx.Invalid("keywords", "keywords must be a list of strings")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, k := range in {
		k = strings.TrimSpace(spaces.ReplaceAllString(k, " "))
		if k == "" {
			continue
		}
		if utf8.RuneCountInString(k) > maxKeywordLen {
			return nil, httpx.Invalid("keywords", "each keyword must be at most 40 characters")
		}
		if l := strings.ToLower(k); !seen[l] {
			seen[l] = true
			out = append(out, k)
		}
	}
	if len(out) > maxKeywords {
		return nil, httpx.Invalid("keywords", "at most 30 keywords")
	}
	return out, nil
}

// prefKeywords reads the stored list for GET /me/prefs; always a list.
func prefKeywords(ui map[string]any) []string {
	out := []string{}
	if l, ok := ui["keywords"].([]string); ok { // just set by PATCH
		return append(out, l...)
	}
	if l, ok := ui["keywords"].([]any); ok { // read from the database
		for _, v := range l {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

// wordRune is a letter or digit of a script that separates words with spaces.
func wordRune(r rune) bool {
	if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
		return false
	}
	return !unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar)
}

// keywordHit reports whether any keyword occurs in text (see the package comment above).
func keywordHit(text string, keywords []string) bool {
	if text == "" {
		return false
	}
	lt := strings.ToLower(text)
	for _, k := range keywords {
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "" {
			continue
		}
		first, _ := utf8.DecodeRuneInString(k)
		last, _ := utf8.DecodeLastRuneInString(k)
		for from := 0; from <= len(lt)-len(k); {
			i := strings.Index(lt[from:], k)
			if i < 0 {
				break
			}
			i += from
			before, _ := utf8.DecodeLastRuneInString(lt[:i])
			after, _ := utf8.DecodeRuneInString(lt[i+len(k):])
			joinedBefore := wordRune(first) && i > 0 && wordRune(before)
			joinedAfter := wordRune(last) && i+len(k) < len(lt) && wordRune(after)
			if !joinedBefore && !joinedAfter {
				return true
			}
			_, size := utf8.DecodeRuneInString(lt[i:])
			from = i + size
		}
	}
	return false
}
