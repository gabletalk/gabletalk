package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/httpx"
)

type userRow struct {
	ID                 uuid.UUID
	Email              string
	DisplayName        string
	Title              string
	AvatarFileID       *uuid.UUID
	Timezone           string
	Locale             string
	Role               string
	Kind               string
	Status             string
	MustChangePassword bool
	CreatedAt          time.Time
	DNDUntil           *time.Time
	DNDSchedule        []byte
	Custom             customStatus
}

const userSelect = `SELECT u.id, u.email, u.display_name, u.title, u.avatar_file_id, u.timezone, u.locale, u.role, u.kind,
	u.status, u.must_change_password, u.created_at, p.dnd_until, p.dnd_schedule, u.status_emoji, u.status_text, u.status_expires_at
	FROM users u LEFT JOIN user_prefs p ON p.user_id = u.id`

func scanUser(row pgx.Row) (*userRow, error) {
	var u userRow
	err := row.Scan(&u.ID, &u.Email, &u.DisplayName, &u.Title, &u.AvatarFileID, &u.Timezone, &u.Locale, &u.Role, &u.Kind,
		&u.Status, &u.MustChangePassword, &u.CreatedAt, &u.DNDUntil, &u.DNDSchedule, &u.Custom.Emoji, &u.Custom.Text, &u.Custom.ExpiresAt)
	return &u, err
}

type dndSchedule struct {
	Enabled bool   `json:"enabled"`
	Days    []int  `json:"days"`
	Start   string `json:"start"`
	End     string `json:"end"`
}

// dndActive evaluates the temporary DND and the daily schedule in the user's time zone.
func dndActive(until *time.Time, schedule []byte, tz string, now time.Time) bool {
	if until != nil && until.After(now) {
		return true
	}
	if len(schedule) == 0 || string(schedule) == "null" {
		return false
	}
	var sc dndSchedule
	if json.Unmarshal(schedule, &sc) != nil || !sc.Enabled {
		return false
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	l := now.In(loc)
	toMin := func(s string) int {
		t, err := time.Parse("15:04", s)
		if err != nil {
			return -1
		}
		return t.Hour()*60 + t.Minute()
	}
	st, en := toMin(sc.Start), toMin(sc.End)
	if st < 0 || en < 0 {
		return false
	}
	cur := l.Hour()*60 + l.Minute()
	dayOK := func(wd int) bool {
		if len(sc.Days) == 0 {
			return true
		}
		for _, d := range sc.Days {
			if d == wd {
				return true
			}
		}
		return false
	}
	wd := int(l.Weekday())
	if st <= en {
		return dayOK(wd) && cur >= st && cur < en
	}
	// window crosses midnight: evening part belongs to today, morning part to the previous day
	if cur >= st {
		return dayOK(wd)
	}
	return cur < en && dayOK((wd+6)%7)
}

// userJSON renders a User. includeEmail is true for self and admins.
func userJSON(u *userRow, includeEmail bool) map[string]any {
	m := map[string]any{"id": u.ID, "display_name": u.DisplayName, "title": u.Title, "avatar_file_id": u.AvatarFileID,
		"timezone": u.Timezone, "status": u.Status, "kind": u.Kind, "role": u.Role,
		"dnd_active": dndActive(u.DNDUntil, u.DNDSchedule, u.Timezone, time.Now()), "custom_status": u.Custom.json(time.Now())}
	if includeEmail {
		m["email"] = u.Email
		if u.Kind == "bot" {
			m["email"] = "" // a bot's address is a placeholder, never shown
		}
		m["locale"] = u.Locale
	}
	return m
}

func (s *Server) getUser(ctx context.Context, id uuid.UUID) (*userRow, error) {
	u, err := scanUser(s.pool.QueryRow(ctx, userSelect+` WHERE u.id=$1`, id))
	if err == pgx.ErrNoRows {
		return nil, httpx.ErrNotFound
	}
	return u, err
}

func (s *Server) workspaceJSON(ctx context.Context) (map[string]any, error) {
	w, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	st := w.set
	out := map[string]any{
		"name": w.name, "logo_url": s.logoURL(w.logo), "default_theme": st.DefaultTheme, "default_density": st.DefaultDensity,
		"policies": map[string]any{"group_dm_max_members": st.GroupDMMaxMembers, "max_upload_bytes": s.maxUpload(st),
			"edit_window_s": st.EditWindowS, "delete_window_s": st.DeleteWindowS, "mention_all_scope": st.MentionAllScope,
			"mention_confirm_threshold": st.MentionConfirmThreshold, "can_create_channels": st.CanCreateChannels,
			"notification_preview": st.NotificationPreview, "allow_forwarding": st.AllowForwarding,
			"retention_days": s.workspaceRetentionDays(ctx)},
		"compliance_notice":  nil,
		"privacy_notice_url": st.PrivacyNoticeURL,
		"mcp":                s.mcpWorkspace(st),
	}
	s.moduleWorkspace(out)
	return out, nil
}

type prefsRow struct {
	DefaultNotify string
	AwayManual    bool
	UI            map[string]any
	DNDUntil      *time.Time
	DNDSchedule   json.RawMessage
}

func (s *Server) loadPrefs(ctx context.Context, uid uuid.UUID) (*prefsRow, error) {
	var pr prefsRow
	var ui []byte
	err := s.pool.QueryRow(ctx, `SELECT default_notify, away_manual, ui, dnd_until, dnd_schedule FROM user_prefs WHERE user_id=$1`, uid).
		Scan(&pr.DefaultNotify, &pr.AwayManual, &ui, &pr.DNDUntil, &pr.DNDSchedule)
	if err == pgx.ErrNoRows {
		return &prefsRow{DefaultNotify: "mentions", UI: map[string]any{}}, nil
	}
	if err != nil {
		return nil, err
	}
	pr.UI = map[string]any{}
	_ = json.Unmarshal(ui, &pr.UI)
	return &pr, nil
}

func prefsJSON(pr *prefsRow) map[string]any {
	get := func(k string, def any) any {
		if v, ok := pr.UI[k]; ok {
			return v
		}
		return def
	}
	var sched any
	if len(pr.DNDSchedule) > 0 && string(pr.DNDSchedule) != "null" {
		sched = pr.DNDSchedule
	}
	return map[string]any{"theme": get("theme", nil), "mode": get("mode", "system"), "density": get("density", nil),
		"sidebar": get("sidebar", nil), "notification_preview": get("notification_preview", true), "keywords": prefKeywords(pr.UI),
		"default_notify": pr.DefaultNotify, "dnd_schedule": sched, "dnd_until": tsp(pr.DNDUntil)}
}

func (s *Server) hMe(w http.ResponseWriter, r *http.Request, p *Principal) error {
	u, err := s.getUser(r.Context(), p.UserID)
	if err != nil {
		return err
	}
	pr, err := s.loadPrefs(r.Context(), p.UserID)
	if err != nil {
		return err
	}
	ws, err := s.workspaceJSON(r.Context())
	if err != nil {
		return err
	}
	uj := userJSON(u, true)
	uj["must_change_password"] = u.MustChangePassword
	req := s.Settings(r.Context()).Require2FA
	httpx.WriteJSON(w, 200, map[string]any{"user": uj, "prefs": prefsJSON(pr), "workspace": ws,
		"two_factor_required": !p.TOTPEnabled && (req == "all" || (req == "admins" && p.IsAdmin()))})
	return nil
}

func (s *Server) hPatchMe(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct {
		DisplayName  *string    `json:"display_name"`
		Title        *string    `json:"title"`
		AvatarFileID *uuid.UUID `json:"avatar_file_id"`
		Timezone     *string    `json:"timezone"`
		Locale       *string    `json:"locale"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	if in.DisplayName != nil {
		n := strings.TrimSpace(*in.DisplayName)
		if n == "" || len([]rune(n)) > 80 {
			return httpx.Invalid("display_name", "display_name must be 1-80 characters")
		}
		in.DisplayName = &n
	}
	if in.Title != nil && len([]rune(*in.Title)) > 120 {
		return httpx.Invalid("title", "title is too long")
	}
	if in.Timezone != nil {
		if _, err := time.LoadLocation(*in.Timezone); err != nil {
			return httpx.Invalid("timezone", "unknown time zone")
		}
	}
	if in.Locale != nil && len(*in.Locale) > 16 { // "" = follow the browser
		return httpx.Invalid("locale", "invalid locale")
	}
	if in.AvatarFileID != nil {
		if err := s.claimAvatar(ctx, *in.AvatarFileID, p.UserID); err != nil {
			return err
		}
	}
	_, err := s.pool.Exec(ctx, `UPDATE users SET display_name=COALESCE($2,display_name), title=COALESCE($3,title),
		avatar_file_id=COALESCE($4,avatar_file_id), timezone=COALESCE($5,timezone), locale=COALESCE($6,locale), updated_at=now()
		WHERE id=$1`, p.UserID, in.DisplayName, in.Title, in.AvatarFileID, in.Timezone, in.Locale)
	if err != nil {
		return err
	}
	u, err := s.getUser(ctx, p.UserID)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"user": userJSON(u, true)})
	return nil
}

func (s *Server) hGetPrefs(w http.ResponseWriter, r *http.Request, p *Principal) error {
	pr, err := s.loadPrefs(r.Context(), p.UserID)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, prefsJSON(pr))
	return nil
}

func (s *Server) hPatchPrefs(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in map[string]json.RawMessage
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	pr, err := s.loadPrefs(r.Context(), p.UserID)
	if err != nil {
		return err
	}
	for k, raw := range in {
		switch k {
		case "theme":
			var v *string
			if json.Unmarshal(raw, &v) != nil || (v != nil && (len(*v) == 0 || len(*v) > 40)) {
				return httpx.Invalid(k, "theme must be a string of at most 40 characters or null")
			}
			pr.UI[k] = v
		case "mode":
			var v string
			if json.Unmarshal(raw, &v) != nil || (v != "light" && v != "dark" && v != "system") {
				return httpx.Invalid(k, "mode must be light, dark or system")
			}
			pr.UI[k] = v
		case "density":
			var v *string
			if json.Unmarshal(raw, &v) != nil || (v != nil && *v != "comfortable" && *v != "compact") {
				return httpx.Invalid(k, "density must be comfortable, compact or null")
			}
			pr.UI[k] = v
		case "sidebar":
			var v map[string]any
			if json.Unmarshal(raw, &v) != nil || len(raw) > 2048 {
				return httpx.Invalid(k, "sidebar must be an object")
			}
			pr.UI[k] = v
		case "notification_preview":
			var v bool
			if json.Unmarshal(raw, &v) != nil {
				return httpx.Invalid(k, "notification_preview must be a boolean")
			}
			pr.UI[k] = v
		case "keywords":
			v, err := parseKeywords(raw)
			if err != nil {
				return err
			}
			pr.UI[k] = v
		case "default_notify":
			var v string
			if json.Unmarshal(raw, &v) != nil || (v != "all" && v != "mentions" && v != "none") {
				return httpx.Invalid(k, "default_notify must be all, mentions or none")
			}
			pr.DefaultNotify = v
		case "dnd_schedule":
			if string(raw) == "null" {
				pr.DNDSchedule = nil
				continue
			}
			var v dndSchedule
			if json.Unmarshal(raw, &v) != nil {
				return httpx.Invalid(k, "invalid dnd_schedule")
			}
			for _, t := range []string{v.Start, v.End} {
				if _, err := time.Parse("15:04", t); err != nil {
					return httpx.Invalid(k, "start and end must be HH:MM")
				}
			}
			for _, d := range v.Days {
				if d < 0 || d > 6 {
					return httpx.Invalid(k, "days must be 0-6")
				}
			}
			pr.DNDSchedule = raw
		default:
			return httpx.Invalid(k, "unknown preference")
		}
	}
	ui, _ := json.Marshal(pr.UI)
	var sched any
	if len(pr.DNDSchedule) > 0 {
		sched = []byte(pr.DNDSchedule)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO user_prefs (user_id, default_notify, ui, dnd_schedule) VALUES ($1,$2,$3,$4)
		ON CONFLICT (user_id) DO UPDATE SET default_notify=$2, ui=$3, dnd_schedule=$4`, p.UserID, pr.DefaultNotify, ui, sched); err != nil {
		return err
	}
	s.hub.Refresh(p.UserID.String())
	httpx.WriteJSON(w, 200, prefsJSON(pr))
	return nil
}

func (s *Server) hPutDND(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct {
		Until   *string `json:"until"`
		Minutes *int    `json:"minutes"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	var until time.Time
	switch {
	case in.Until != nil:
		t, err := time.Parse(time.RFC3339, *in.Until)
		if err != nil || !t.After(time.Now()) {
			return httpx.Invalid("until", "until must be a future RFC 3339 time")
		}
		until = t
	case in.Minutes != nil && *in.Minutes > 0 && *in.Minutes <= 60*24*30:
		until = time.Now().Add(time.Duration(*in.Minutes) * time.Minute)
	default:
		return httpx.Invalid("until", "give until or minutes")
	}
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO user_prefs (user_id, dnd_until) VALUES ($1,$2)
		ON CONFLICT (user_id) DO UPDATE SET dnd_until=$2`, p.UserID, until); err != nil {
		return err
	}
	s.hub.Refresh(p.UserID.String())
	s.publishPresenceNow(p.UserID.String())
	httpx.WriteJSON(w, 200, map[string]any{"dnd_until": ts(until), "dnd_active": true})
	return nil
}

func (s *Server) hDeleteDND(w http.ResponseWriter, r *http.Request, p *Principal) error {
	if _, err := s.pool.Exec(r.Context(), `UPDATE user_prefs SET dnd_until=NULL WHERE user_id=$1`, p.UserID); err != nil {
		return err
	}
	s.publishPresenceNow(p.UserID.String())
	w.WriteHeader(204)
	return nil
}

func (s *Server) hPutPresence(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct {
		Mode string `json:"mode"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if in.Mode != "auto" && in.Mode != "away" {
		return httpx.Invalid("mode", "mode must be auto or away")
	}
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO user_prefs (user_id, away_manual) VALUES ($1,$2)
		ON CONFLICT (user_id) DO UPDATE SET away_manual=$2`, p.UserID, in.Mode == "away"); err != nil {
		return err
	}
	s.hub.SetAway(p.UserID.String(), in.Mode == "away")
	httpx.WriteJSON(w, 200, map[string]any{"mode": in.Mode})
	return nil
}

func (s *Server) hListUsers(w http.ResponseWriter, r *http.Request, p *Principal) error {
	q := r.URL.Query()
	limit, err := queryLimit(r, 50, 100)
	if err != nil {
		return err
	}
	where := []string{"1=1"}
	args := []any{}
	add := func(v any) string { args = append(args, v); return "$" + itoa(len(args)) }
	if q.Get("include_deactivated") != "true" {
		where = append(where, "u.status='active'")
	}
	if p.IsGuest() {
		where = append(where, guestSeesUserSQL(add(p.UserID), "u.id"))
	}
	if ids := q.Get("ids"); ids != "" {
		var list []uuid.UUID
		for _, x := range strings.Split(ids, ",") {
			id, err := uuid.Parse(strings.TrimSpace(x))
			if err != nil {
				return httpx.Invalid("ids", "ids must be comma separated UUIDs")
			}
			list = append(list, id)
		}
		if len(list) > 100 {
			return httpx.Invalid("ids", "at most 100 ids")
		}
		where = append(where, "u.id = ANY("+add(list)+")")
	}
	if term := strings.TrimSpace(q.Get("q")); term != "" {
		e := likeEscape(term)
		where = append(where, "(u.display_name ILIKE "+add("%"+e+"%")+" OR u.email::text ILIKE "+add(emailPattern(term, p))+")")
	}
	if c := q.Get("cursor"); c != "" {
		var cur struct {
			N string `json:"n"`
			I string `json:"i"`
		}
		if err := decCursor(c, &cur); err != nil {
			return err
		}
		where = append(where, "(u.display_name, u.id::text) > ("+add(cur.N)+","+add(cur.I)+")")
	}
	rows, err := s.pool.Query(r.Context(), userSelect+` WHERE `+strings.Join(where, " AND ")+
		` ORDER BY u.display_name, u.id::text LIMIT `+add(limit+1), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var items []map[string]any
	var names, ids []string
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return err
		}
		items = append(items, userJSON(u, p.IsAdmin()))
		names, ids = append(names, u.DisplayName), append(ids, u.ID.String())
	}
	if items == nil {
		items = []map[string]any{}
	}
	var next *string
	more := len(items) > limit
	if more {
		items = items[:limit]
		c := encCursor(map[string]string{"n": names[limit-1], "i": ids[limit-1]})
		next = &c
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

func (s *Server) hGetUser(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	if !s.canSeeUser(r.Context(), p, id) {
		return httpx.ErrNotFound
	}
	u, err := s.getUser(r.Context(), id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, userJSON(u, p.IsAdmin() || id == p.UserID))
	return nil
}

func (s *Server) hPublicWorkspace(w http.ResponseWriter, r *http.Request) error {
	ws, err := s.loadWorkspace(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"name": ws.name, "logo_url": s.logoURL(ws.logo), "auth_methods": []string{"password"},
		"join_by_domain": ws.set.JoinByDomain && s.mailer().Configured()})
	return nil
}

func (s *Server) hWorkspace(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	ws, err := s.workspaceJSON(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, ws)
	return nil
}

func (s *Server) hPresence(w http.ResponseWriter, r *http.Request, p *Principal) error {
	raw := r.URL.Query().Get("user_ids")
	var ids []uuid.UUID
	for _, x := range strings.Split(raw, ",") {
		if x = strings.TrimSpace(x); x == "" {
			continue
		}
		id, err := uuid.Parse(x)
		if err != nil {
			return httpx.Invalid("user_ids", "user_ids must be comma separated UUIDs")
		}
		ids = append(ids, id)
	}
	if len(ids) > 100 {
		return httpx.Invalid("user_ids", "at most 100 ids")
	}
	items := []map[string]any{}
	for _, id := range s.visibleUsers(r.Context(), p, ids) {
		items = append(items, s.presenceData(r.Context(), id, s.hub.Status(id.String())))
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": items})
	return nil
}

// presenceExtras reads what a presence frame carries besides the connection status:
// do-not-disturb and the custom status (nil when none or expired).
func (s *Server) presenceExtras(ctx context.Context, id uuid.UUID) (bool, map[string]any) {
	var until *time.Time
	var sched []byte
	var cs customStatus
	tz := "UTC"
	err := s.pool.QueryRow(ctx, `SELECT p.dnd_until, p.dnd_schedule, u.timezone, u.status_emoji, u.status_text, u.status_expires_at
		FROM users u LEFT JOIN user_prefs p ON p.user_id=u.id WHERE u.id=$1`, id).
		Scan(&until, &sched, &tz, &cs.Emoji, &cs.Text, &cs.ExpiresAt)
	if err != nil {
		return false, nil
	}
	now := time.Now()
	return dndActive(until, sched, tz, now), cs.json(now)
}

// presenceData is the body of a presence frame and of one GET /presence item.
func (s *Server) presenceData(ctx context.Context, id uuid.UUID, status string) map[string]any {
	dnd, cs := s.presenceExtras(ctx, id)
	return map[string]any{"user_id": id.String(), "status": status, "dnd_active": dnd, "custom_status": cs}
}

// claimAvatar marks an avatar upload as in use. Only the uploader's own
// image uploads with purpose=avatar qualify, so nobody can point an avatar
// at someone else's file.
func (s *Server) claimAvatar(ctx context.Context, fileID, uid uuid.UUID) error {
	var ok bool
	err := s.pool.QueryRow(ctx, `UPDATE files SET status='attached', attached_at=now()
		WHERE id=$1 AND uploader_id=$2 AND purpose='avatar' AND status IN ('pending','attached') AND mime LIKE 'image/%' RETURNING true`,
		fileID, uid).Scan(&ok)
	if err != nil {
		return httpx.Invalid("avatar_file_id", "avatar must be an image you uploaded with purpose=avatar")
	}
	return nil
}

// emailPattern is the ILIKE pattern a user search matches addresses with. Admins, who
// see addresses, match by prefix; everyone else only by the whole address, so that a
// hidden address cannot be guessed one character at a time.
func emailPattern(term string, p *Principal) string {
	if p.IsAdmin() {
		return likeEscape(term) + "%"
	}
	return likeEscape(term)
}
