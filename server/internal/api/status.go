package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode"

	"server/internal/httpx"
)

// Custom status: an emoji and a short text next to a user's name, optionally
// until a given time. Everyone who can see the user sees it; it changes nothing else (it is not
// do-not-disturb). Expiry is evaluated on every read, so no job clears the columns; clients get
// expires_at and hide an expired status themselves.

const (
	maxStatusText   = 100
	maxStatusEmoji  = 16 // runes: flags, skin tones and ZWJ sequences are several code points
	maxStatusAhead  = 366 * 24 * time.Hour
	statusClockSkew = time.Minute
)

type customStatus struct {
	Emoji     string
	Text      string
	ExpiresAt *time.Time
}

// json renders the status as clients see it; nil when there is none or it has expired.
func (c customStatus) json(now time.Time) map[string]any {
	if (c.Emoji == "" && c.Text == "") || (c.ExpiresAt != nil && !c.ExpiresAt.After(now)) {
		return nil
	}
	return map[string]any{"emoji": c.Emoji, "text": c.Text, "expires_at": tsp(c.ExpiresAt)}
}

// validStatusEmoji accepts one emoji (possibly several code points) and nothing that reads as
// text: no ASCII, no letters, no spaces. Clients pick it from the emoji picker.
func validStatusEmoji(e string) bool {
	r := []rune(e)
	if len(r) == 0 || len(r) > maxStatusEmoji {
		return false
	}
	for _, c := range r {
		if c < 0x80 || unicode.IsLetter(c) || unicode.IsSpace(c) || unicode.IsControl(c) {
			return false
		}
	}
	return true
}

func (s *Server) hPutStatus(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct {
		Emoji     string          `json:"emoji"`
		Text      string          `json:"text"`
		ExpiresAt json.RawMessage `json:"expires_at"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	text := strings.TrimSpace(spaces.ReplaceAllString(in.Text, " "))
	if len([]rune(text)) > maxStatusText {
		return httpx.Invalid("text", "text must be at most 100 characters")
	}
	if in.Emoji != "" && !validStatusEmoji(in.Emoji) {
		return httpx.Invalid("emoji", "emoji must be a single emoji")
	}
	if in.Emoji == "" && text == "" {
		return httpx.Invalid("text", "give an emoji or a text; DELETE /me/status clears the status")
	}
	var expires *time.Time
	if len(in.ExpiresAt) > 0 && string(in.ExpiresAt) != "null" {
		var t time.Time
		if json.Unmarshal(in.ExpiresAt, &t) != nil {
			return httpx.Invalid("expires_at", "expires_at must be an RFC 3339 time or null")
		}
		now := time.Now()
		if !t.After(now.Add(-statusClockSkew)) || t.After(now.Add(maxStatusAhead)) {
			return httpx.Invalid("expires_at", "expires_at must be in the future and at most a year ahead")
		}
		if t.Before(now.Add(statusClockSkew)) {
			t = now.Add(statusClockSkew)
		}
		expires = &t
	}
	cs := customStatus{Emoji: in.Emoji, Text: text, ExpiresAt: expires}
	if _, err := s.pool.Exec(r.Context(), `UPDATE users SET status_emoji=$2, status_text=$3, status_expires_at=$4, updated_at=now() WHERE id=$1`,
		p.UserID, cs.Emoji, cs.Text, cs.ExpiresAt); err != nil {
		return err
	}
	s.publishPresenceNow(p.UserID.String())
	httpx.WriteJSON(w, 200, map[string]any{"custom_status": cs.json(time.Now())})
	return nil
}

func (s *Server) hDeleteStatus(w http.ResponseWriter, r *http.Request, p *Principal) error {
	if _, err := s.pool.Exec(r.Context(), `UPDATE users SET status_emoji='', status_text='', status_expires_at=NULL, updated_at=now() WHERE id=$1`, p.UserID); err != nil {
		return err
	}
	s.publishPresenceNow(p.UserID.String())
	w.WriteHeader(204)
	return nil
}
