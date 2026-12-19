package api

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"server/internal/realtime"
)

type notifyIn struct {
	Conv            *convRow
	Msg             *msgRow
	Root            *msgRow
	Mentioned       map[uuid.UUID]bool
	Channel         bool
	ThreadFollowers []string
	Members         []string
}

var (
	mdMention = regexp.MustCompile(`\[(@[^\]]*)\]\(mention:[^)]*\)`)
	mdLink    = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	mdMarks   = regexp.MustCompile("[*_~`>#]+")
	mdEscape  = regexp.MustCompile("\\\\([!-/:-@\\[-`{-~])") // "\\[WIP]" -> "[WIP]": the composer escapes literal markup
	spaces    = regexp.MustCompile(`\s+`)
)

// plainText strips Markdown from a message body and collapses whitespace.
func plainText(body string) string {
	t := mdMention.ReplaceAllString(body, "$1")
	t = mdLink.ReplaceAllString(t, "$1")
	t = mdEscape.ReplaceAllString(t, "$1")
	t = mdMarks.ReplaceAllString(t, "")
	return strings.TrimSpace(spaces.ReplaceAllString(t, " "))
}

func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// plainPreview strips Markdown and returns the first 140 characters.
func plainPreview(body string) string { return truncRunes(plainText(body), 140) }

// notifyMessage computes who gets a `notify` event and
// delivers it to their online connections. Offline people are judged only when a module
// names them as candidates (NotifyCandidates); the module then gets everyone who
// qualifies. Nothing is ever notified from synced (back-filled) messages.
func (s *Server) notifyMessage(ctx context.Context, in notifyIn) {
	var candidates []string
	online := map[string]bool{}
	others := make([]uuid.UUID, 0, len(in.Members))
	for _, id := range in.Members {
		if in.Msg.SenderID != nil && id == in.Msg.SenderID.String() {
			continue
		}
		if u, err := uuid.Parse(id); err == nil {
			others = append(others, u)
		}
		if s.hub.Status(id) == "offline" {
			continue
		}
		online[id] = true
		candidates = append(candidates, id)
	}
	for _, u := range s.moduleNotifyCandidates(ctx, others) {
		if !online[u.String()] {
			candidates = append(candidates, u.String())
		}
	}
	if len(candidates) == 0 {
		return
	}
	// Read the settings before opening rows: Settings may need its own pool
	// connection, and asking for one while holding another can deadlock the pool.
	full := plainText(in.Msg.Body)
	if f := forwardSnapshot(in.Msg.Meta); f != nil {
		// a forward: keywords also match the forwarded text, which is the preview when there is no comment
		body, _ := f["body"].(string)
		full = strings.TrimSpace(full + " " + plainText(body))
	}
	preview := truncRunes(full, 140)
	if s.Settings(ctx).NotificationPreview == "hidden" {
		preview = ""
	}
	ids := make([]uuid.UUID, 0, len(candidates))
	for _, id := range candidates {
		if u, err := uuid.Parse(id); err == nil {
			ids = append(ids, u)
		}
	}
	// Join on unnest instead of "user_id::text = ANY($2)": with a cached (generic)
	// plan the ANY form compares every member row with every candidate, which
	// made 5000-member channels CPU-bound in PostgreSQL under load testing.
	// A thread reply reaches followers, the mentioned and keyword matches only; the keyword lists
	// come with the member rows, so every online member is read here.
	rows, err := s.pool.Query(ctx, `SELECT m.user_id, m.notify_level, m.muted, COALESCE(p.default_notify,'mentions'), p.dnd_until, p.dnd_schedule, u.timezone,
		p.ui->'keywords'
		FROM unnest($2::uuid[]) c(id) JOIN conversation_members m ON m.conversation_id=$1 AND m.user_id=c.id
		JOIN users u ON u.id=m.user_id LEFT JOIN user_prefs p ON p.user_id=m.user_id
		WHERE m.left_at IS NULL AND u.status='active'`, in.Conv.ID, ids)
	if err != nil {
		return
	}
	var notices []Notice
	defer func() {
		// after rows.Close: modules use the pool themselves
		rows.Close()
		if len(notices) > 0 {
			s.moduleNotified(ctx, NotifiedMessage{Conv: in.Conv, Msg: in.Msg, Root: in.Root, Recipients: notices})
		}
	}()
	follow := map[string]bool{}
	for _, f := range in.ThreadFollowers {
		follow[f] = true
	}
	now := time.Now()
	for rows.Next() {
		var uid uuid.UUID
		var level, def, tz string
		var muted bool
		var until *time.Time
		var sched, kwRaw []byte
		if err := rows.Scan(&uid, &level, &muted, &def, &until, &sched, &tz, &kwRaw); err != nil {
			return
		}
		if muted || dndActive(until, sched, tz, now) {
			continue
		}
		if level == "default" {
			level = def
			if in.Conv.Type == "dm" || in.Conv.Type == "group_dm" {
				level = "all"
			}
		}
		mention := in.Mentioned[uid] || in.Channel
		keyword := false
		if !mention && len(kwRaw) > 0 {
			var kws []string
			if json.Unmarshal(kwRaw, &kws) == nil {
				keyword = keywordHit(full, kws)
			}
		}
		following := in.Root != nil && follow[uid.String()]
		switch {
		case level == "none":
			continue
		case in.Root != nil && !following && !mention && !keyword:
			continue
		case level == "mentions" && !mention && !keyword && !following:
			continue
		}
		reason := "all"
		switch {
		case mention:
			reason = "mention"
		case keyword:
			reason = "keyword"
		case in.Conv.Type == "dm":
			reason = "dm"
		case in.Conv.Type == "group_dm":
			reason = "group_dm"
		}
		notices = append(notices, Notice{UserID: uid, Reason: reason})
		if !online[uid.String()] {
			continue
		}
		s.hub.SendToUsers([]string{uid.String()}, realtime.Encode("notify", map[string]any{"reason": reason, "conversation_id": in.Conv.ID,
			"stream_id": in.Msg.StreamID, "message_id": in.Msg.ID, "seq": in.Msg.Seq, "sender_id": in.Msg.SenderID, "preview": preview}))
	}
}
