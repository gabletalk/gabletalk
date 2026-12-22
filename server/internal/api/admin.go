package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/auth"
	"server/internal/httpx"
)

// ---------------------------------------------------------------- dashboard and jobs

// dashboardRange parses ?range= (7d | 30d) and ?tz= (IANA zone known to PostgreSQL, default UTC).
func (s *Server) dashboardRange(r *http.Request) (days int, tz string, err error) {
	days = 7
	switch r.URL.Query().Get("range") {
	case "", "7d":
	case "30d":
		days = 30
	default:
		return 0, "", httpx.Invalid("range", "range must be 7d or 30d")
	}
	tz = r.URL.Query().Get("tz")
	if tz == "" {
		return days, "UTC", nil
	}
	var ok bool
	if len(tz) > 64 {
		return 0, "", httpx.Invalid("tz", "unknown time zone")
	}
	if err := s.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM pg_timezone_names WHERE name=$1)`, tz).Scan(&ok); err != nil {
		return 0, "", err
	}
	if !ok {
		return 0, "", httpx.Invalid("tz", "unknown time zone")
	}
	return days, tz, nil
}

type dayStat struct {
	Date          string `json:"date"`
	Messages      int64  `json:"messages"`
	ActiveSenders int64  `json:"active_senders"`
}

// dashboardSeries returns one row per calendar day in tz, oldest first, the last row being today.
// Counts text messages (not system messages), including deleted ones; active_senders counts
// distinct human senders. Only counts leave the server: no bodies, no names.
func (s *Server) dashboardSeries(ctx context.Context, tz string, days int) ([]dayStat, error) {
	rows, err := s.pool.Query(ctx, `
		WITH bounds AS (SELECT ((now() AT TIME ZONE $1)::date - ($2::int - 1)) AS first_day, (now() AT TIME ZONE $1)::date AS last_day),
		d AS (SELECT generate_series(b.first_day, b.last_day, interval '1 day')::date AS day FROM bounds b),
		m AS (
			SELECT (created_at AT TIME ZONE $1)::date AS day, count(*) AS n,
				count(DISTINCT sender_id) FILTER (WHERE sender_kind='user') AS u
			FROM messages, bounds b
			WHERE kind='text' AND created_at >= (b.first_day::timestamp AT TIME ZONE $1)
			GROUP BY 1)
		SELECT to_char(d.day, 'YYYY-MM-DD'), COALESCE(m.n, 0), COALESCE(m.u, 0) FROM d LEFT JOIN m USING (day) ORDER BY d.day`, tz, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]dayStat, 0, days)
	for rows.Next() {
		var d dayStat
		if err := rows.Scan(&d.Date, &d.Messages, &d.ActiveSenders); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Server) hDashboard(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	days, tz, err := s.dashboardRange(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	now := time.Now()
	since := now.AddDate(0, 0, -days)
	prevSince := since.AddDate(0, 0, -days)
	var total, deact, active, newMembers int
	var msgTotal, msgRange, msgPrev, files int64
	var queued, dead int
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status='active'), count(*) FILTER (WHERE status='deactivated'),
		count(*) FILTER (WHERE created_at > $1) FROM users WHERE kind='human'`, since).Scan(&total, &deact, &newMembers)
	_ = s.pool.QueryRow(ctx, `SELECT count(DISTINCT user_id) FROM sessions WHERE last_seen_at > $1`, since).Scan(&active)
	_ = s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE created_at > $1), count(*) FILTER (WHERE created_at > $2 AND created_at <= $1) FROM messages`,
		since, prevSince).Scan(&msgTotal, &msgRange, &msgPrev)
	_ = s.pool.QueryRow(ctx, `SELECT COALESCE(sum(size_bytes),0) FROM files WHERE status<>'deleted'`).Scan(&files)
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state='queued'), count(*) FILTER (WHERE state='dead') FROM jobs`).Scan(&queued, &dead)
	series, err := s.dashboardSeries(ctx, tz, days)
	if err != nil {
		return err
	}
	dbState, stState := "ok", "ok"
	if err := s.pool.Ping(ctx); err != nil {
		dbState = "error"
	}
	activeBE := s.stores.Active()
	if err := activeBE.Store.Ping(ctx); err != nil {
		stState = "error"
	}
	httpx.WriteJSON(w, 200, map[string]any{
		"members":  map[string]any{"total": total, "active_in_range": active, "deactivated": deact, "new_in_range": newMembers},
		"messages": map[string]any{"total": msgTotal, "in_range": msgRange, "previous_range": msgPrev},
		"series":   series,
		"tz":       tz,
		"storage":  map[string]any{"files_bytes": files, "driver": activeBE.Store.Driver()},
		"health":   map[string]any{"database": dbState, "storage": stState, "version": s.version, "jobs": map[string]any{"queued": queued, "dead": dead}},
		"email":    map[string]any{"configured": s.mailer().Configured()}})
	return nil
}

// hDashboardExport writes the daily series as CSV (counts only).
func (s *Server) hDashboardExport(w http.ResponseWriter, r *http.Request, p *Principal) error {
	if err := s.limitHit(w, "dashexport:"+p.UserID.String(), 5, time.Minute); err != nil {
		return err
	}
	days, tz, err := s.dashboardRange(r)
	if err != nil {
		return err
	}
	series, err := s.dashboardSeries(r.Context(), tz, days)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="activity.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"date", "messages", "active_senders"})
	for _, d := range series {
		_ = cw.Write([]string{d.Date, strconv.FormatInt(d.Messages, 10), strconv.FormatInt(d.ActiveSenders, 10)})
	}
	cw.Flush()
	s.auditReq(r, p, "dashboard.export", "workspace", "", "ok", map[string]any{"days": days, "tz": tz})
	return nil
}

func (s *Server) hAdminJobs(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	state := r.URL.Query().Get("state")
	if state == "" {
		state = "dead"
	}
	if state != "queued" && state != "dead" {
		return httpx.Invalid("state", "state must be queued or dead")
	}
	limit, err := queryLimit(r, 50, 100)
	if err != nil {
		return err
	}
	cur := int64(1 << 62)
	if c := r.URL.Query().Get("cursor"); c != "" {
		if cur, err = strconv.ParseInt(c, 10, 64); err != nil {
			return httpx.E(400, "INVALID_CURSOR", "invalid cursor")
		}
	}
	rows, err := s.pool.Query(r.Context(), `SELECT id, kind, attempts, last_error, run_at FROM jobs WHERE state=$1 AND id < $2 ORDER BY id DESC LIMIT $3`, state, cur, limit+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	var items []map[string]any
	var ids []int64
	for rows.Next() {
		var id int64
		var kind string
		var att int
		var le *string
		var run time.Time
		if err := rows.Scan(&id, &kind, &att, &le, &run); err != nil {
			return err
		}
		items = append(items, map[string]any{"id": id, "kind": kind, "attempts": att, "last_error": le, "run_at": ts(run)})
		ids = append(ids, id)
	}
	if items == nil {
		items = []map[string]any{}
	}
	more := len(items) > limit
	var next *string
	if more {
		items = items[:limit]
		n := strconv.FormatInt(ids[limit-1], 10)
		next = &n
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

// hRetryAllJobs re-queues every dead job.
func (s *Server) hRetryAllJobs(w http.ResponseWriter, r *http.Request, p *Principal) error {
	ct, err := s.pool.Exec(r.Context(), `UPDATE jobs SET state='queued', attempts=0, run_at=now(), locked_until=NULL WHERE state='dead'`)
	if err != nil {
		return err
	}
	n := ct.RowsAffected()
	if n > 0 {
		s.auditReq(r, p, "job.retry_all", "job", "", "ok", map[string]any{"count": n})
	}
	httpx.WriteJSON(w, 200, map[string]any{"retried": n})
	return nil
}

func (s *Server) hRetryJob(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := strconv.ParseInt(urlParam(r, "id"), 10, 64)
	if err != nil {
		return httpx.ErrNotFound
	}
	ct, err := s.pool.Exec(r.Context(), `UPDATE jobs SET state='queued', attempts=0, run_at=now(), locked_until=NULL WHERE id=$1 AND state='dead'`, id)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return httpx.ErrNotFound
	}
	s.auditReq(r, p, "job.retry", "job", strconv.FormatInt(id, 10), "ok", nil)
	w.WriteHeader(204)
	return nil
}

// ---------------------------------------------------------------- members

func roleRank(r string) int {
	switch r {
	case "owner":
		return 3
	case "admin":
		return 2
	}
	return 1
}

// canManageUser: owners manage everyone; admins only members and guests.
func canManageUser(caller *Principal, targetRole string) bool {
	return caller.Role == "owner" || roleRank(targetRole) < roleRank(caller.Role)
}

func (s *Server) loadTarget(r *http.Request, p *Principal) (*userRow, error) {
	id, err := pathUUID(r, "id")
	if err != nil {
		return nil, err
	}
	u, err := s.getUser(r.Context(), id)
	if err != nil {
		return nil, err
	}
	if u.Kind == "bot" {
		return nil, httpx.ErrNotFound // bots are managed under /admin/bots
	}
	// Never on oneself: these actions skip the checks of the personal endpoints (current
	// password, re-authentication), so a stolen admin session could otherwise reset its own
	// password or second factor and take the account over.
	if u.ID == p.UserID {
		return nil, httpx.E(403, "FORBIDDEN", "use your own account settings for your account")
	}
	if !canManageUser(p, u.Role) {
		return nil, httpx.E(403, "FORBIDDEN", "you cannot manage a user with an equal or higher role")
	}
	return u, nil
}

func (s *Server) activeOwners(ctx context.Context, q querier) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM users WHERE role='owner' AND status='active'`).Scan(&n)
	return n, err
}

func (s *Server) hAdminMembers(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	q := r.URL.Query()
	limit, err := queryLimit(r, 50, 100)
	if err != nil {
		return err
	}
	args := []any{}
	add := func(v any) string { args = append(args, v); return "$" + itoa(len(args)) }
	where := []string{"u.kind='human'"} // bots are managed under /admin/bots
	if v := q.Get("role"); v != "" {
		where = append(where, "u.role="+add(v))
	}
	if v := q.Get("status"); v != "" {
		where = append(where, "u.status="+add(v))
	}
	if t := strings.TrimSpace(q.Get("q")); t != "" {
		e := likeEscape(t)
		where = append(where, "(u.display_name ILIKE "+add("%"+e+"%")+" OR u.email::text ILIKE "+add("%"+e+"%")+")")
	}
	if c := q.Get("cursor"); c != "" {
		var cc struct {
			N string `json:"n"`
			I string `json:"i"`
		}
		if err := decCursor(c, &cc); err != nil {
			return err
		}
		where = append(where, "(u.display_name, u.id::text) > ("+add(cc.N)+","+add(cc.I)+")")
	}
	rows, err := s.pool.Query(r.Context(), `SELECT u.id, u.email, u.display_name, u.title, u.avatar_file_id, u.timezone, u.locale, u.role, u.kind,
		u.status, u.must_change_password, u.created_at, p.dnd_until, p.dnd_schedule,
		EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id=u.id AND t.enabled_at IS NOT NULL),
		(SELECT max(last_seen_at) FROM sessions s WHERE s.user_id=u.id)
		FROM users u LEFT JOIN user_prefs p ON p.user_id=u.id WHERE `+strings.Join(where, " AND ")+
		` ORDER BY u.display_name, u.id::text LIMIT `+add(limit+1), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var items []map[string]any
	var names, ids []string
	for rows.Next() {
		var u userRow
		var totp bool
		var last *time.Time
		if err := rows.Scan(&u.ID, &u.Email, &u.DisplayName, &u.Title, &u.AvatarFileID, &u.Timezone, &u.Locale, &u.Role, &u.Kind, &u.Status,
			&u.MustChangePassword, &u.CreatedAt, &u.DNDUntil, &u.DNDSchedule, &totp, &last); err != nil {
			return err
		}
		j := userJSON(&u, true)
		j["created_at"], j["two_factor_enabled"], j["last_active_at"] = ts(u.CreatedAt), totp, tsp(last)
		items, names, ids = append(items, j), append(names, u.DisplayName), append(ids, u.ID.String())
	}
	if items == nil {
		items = []map[string]any{}
	}
	more := len(items) > limit
	var next *string
	if more {
		items = items[:limit]
		c := encCursor(map[string]any{"n": names[limit-1], "i": ids[limit-1]})
		next = &c
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

type inviteIn struct {
	Emails     []string    `json:"emails"`
	Email      *string     `json:"email"`
	Role       string      `json:"role"`
	ExpiresInS int         `json:"expires_in_s"`
	MaxUses    int         `json:"max_uses"`
	ChannelIDs []uuid.UUID `json:"channel_ids"`
}

func (s *Server) inviteDefaults(ctx context.Context, in *inviteIn, p *Principal) error {
	if in.Role == "" {
		in.Role = "member"
	}
	if in.Role != "member" && in.Role != "admin" && in.Role != "guest" {
		return httpx.Invalid("role", "role must be member, admin or guest")
	}
	if in.Role == "admin" && p.Role != "owner" {
		return httpx.E(403, "OWNER_REQUIRED", "only an owner can invite an admin")
	}
	if in.Role == "guest" {
		if !s.Settings(ctx).GuestAccounts {
			return errGuestsDisabled
		}
		if len(in.ChannelIDs) == 0 {
			return httpx.Invalid("channel_ids", "a guest invite needs at least one channel")
		}
	}
	if err := s.checkInviteChannels(ctx, p, in.ChannelIDs); err != nil {
		return err
	}
	if in.ExpiresInS == 0 {
		in.ExpiresInS = 7 * 24 * 3600
	}
	if in.ExpiresInS < 60 || in.ExpiresInS > 90*24*3600 {
		return httpx.Invalid("expires_in_s", "expires_in_s must be between 60 seconds and 90 days")
	}
	return nil
}

// checkInviteChannels allows public channels, and private channels the inviter
// belongs to (as adding members would); never DMs, groups or archived channels.
// Without this an invite could put a new account into any conversation.
func (s *Server) checkInviteChannels(ctx context.Context, p *Principal, ids []uuid.UUID) error {
	ids = uniqueIDs(ids, uuid.Nil)
	if len(ids) == 0 {
		return nil
	}
	if len(ids) > 50 {
		return httpx.Invalid("channel_ids", "at most 50 channels")
	}
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM conversations c WHERE c.id = ANY($1) AND c.archived_at IS NULL
		AND (c.type='public_channel' OR (c.type='private_channel' AND EXISTS (SELECT 1 FROM conversation_members m
		     WHERE m.conversation_id=c.id AND m.user_id=$2 AND m.left_at IS NULL)))`, ids, p.UserID).Scan(&n); err != nil {
		return err
	}
	if n != len(ids) {
		return httpx.Invalid("channel_ids", "every channel must be a public channel or a private channel you belong to")
	}
	return nil
}

func inviteJSON(id uuid.UUID, email *string, role string, by uuid.UUID, exp time.Time, maxUses, used int, revoked *time.Time) map[string]any {
	return map[string]any{"id": id, "email": email, "role": role, "created_by": by, "expires_at": ts(exp), "max_uses": maxUses, "use_count": used, "revoked_at": tsp(revoked)}
}

func (s *Server) createInvite(ctx context.Context, p *Principal, email *string, in *inviteIn, maxUses int) (uuid.UUID, string, time.Time, error) {
	tok := auth.NewToken()
	id := newID()
	exp := time.Now().Add(time.Duration(in.ExpiresInS) * time.Second)
	if in.ChannelIDs == nil {
		in.ChannelIDs = []uuid.UUID{}
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO invites (id, token_hash, email, role, created_by, expires_at, max_uses, channel_ids) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		id, auth.HashToken(tok), email, in.Role, p.UserID, exp, maxUses, in.ChannelIDs)
	return id, tok, exp, err
}

func (s *Server) hAdminInviteEmail(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in inviteIn
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if !s.mailer().Configured() {
		return httpx.E(409, "SMTP_NOT_CONFIGURED", "email is not configured; create invite links instead")
	}
	if len(in.Emails) == 0 || len(in.Emails) > 100 {
		return httpx.Invalid("emails", "give between 1 and 100 email addresses")
	}
	if err := s.inviteDefaults(r.Context(), &in, p); err != nil {
		return err
	}
	return s.idempotent(w, r, p, in, func() (int, any, error) {
		out := []map[string]any{}
		for _, raw := range in.Emails {
			email, err := normEmail(raw)
			if err != nil {
				return 0, nil, err
			}
			var taken bool
			_ = s.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM users WHERE email=$1)`, email).Scan(&taken)
			if taken {
				return 0, nil, httpx.E(409, "EMAIL_TAKEN", "email already registered").With("email", email)
			}
		}
		for _, raw := range in.Emails {
			email, _ := normEmail(raw)
			id, tok, exp, err := s.createInvite(r.Context(), p, &email, &in, 1)
			if err != nil {
				return 0, nil, err
			}
			ws, _ := s.loadWorkspace(r.Context())
			_ = s.enqueueEmail(r.Context(), email, "You are invited to "+ws.name,
				"You have been invited to join "+ws.name+".\n\nCreate your account here (the link expires "+ts(exp)+"):\n\n"+s.cfg.PublicURL+"/invite/"+tok)
			s.auditReq(r, p, "invite.create", "invite", id.String(), "ok", map[string]any{"role": in.Role, "email_invite": true})
			out = append(out, inviteJSON(id, &email, in.Role, p.UserID, exp, 1, 0, nil))
		}
		return 201, map[string]any{"invites": out}, nil
	})
}

func (s *Server) hAdminCreateInvite(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in inviteIn
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if err := s.inviteDefaults(r.Context(), &in, p); err != nil {
		return err
	}
	var email *string
	if in.Email != nil && *in.Email != "" {
		e, err := normEmail(*in.Email)
		if err != nil {
			return err
		}
		email = &e
	}
	if in.MaxUses == 0 {
		in.MaxUses = 1
	}
	if in.MaxUses < 1 || in.MaxUses > 10000 || (email != nil && in.MaxUses != 1) {
		return httpx.Invalid("max_uses", "max_uses must be 1-10000 (1 for an invite to a specific email)")
	}
	if in.Role == "guest" && email == nil {
		return httpx.Invalid("email", "a guest invite must be for one email address")
	}
	return s.idempotent(w, r, p, in, func() (int, any, error) {
		id, tok, exp, err := s.createInvite(r.Context(), p, email, &in, in.MaxUses)
		if err != nil {
			return 0, nil, err
		}
		s.auditReq(r, p, "invite.create", "invite", id.String(), "ok", map[string]any{"role": in.Role})
		return 201, map[string]any{"invite": inviteJSON(id, email, in.Role, p.UserID, exp, in.MaxUses, 0, nil), "url": s.cfg.PublicURL + "/invite/" + tok}, nil
	})
}

func (s *Server) hAdminListInvites(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	limit, err := queryLimit(r, 50, 100)
	if err != nil {
		return err
	}
	args := []any{}
	add := func(v any) string { args = append(args, v); return "$" + itoa(len(args)) }
	where := "1=1"
	switch r.URL.Query().Get("state") {
	case "":
	case "active":
		where = "revoked_at IS NULL AND expires_at > now() AND use_count < max_uses"
	case "used":
		where = "use_count >= max_uses AND revoked_at IS NULL"
	case "revoked":
		where = "revoked_at IS NOT NULL"
	case "expired":
		where = "revoked_at IS NULL AND expires_at <= now() AND use_count < max_uses"
	default:
		return httpx.Invalid("state", "state must be active, used, revoked or expired")
	}
	if c := r.URL.Query().Get("cursor"); c != "" {
		var cc struct {
			T time.Time `json:"t"`
			I string    `json:"i"`
		}
		if err := decCursor(c, &cc); err != nil {
			return err
		}
		where += " AND (created_at, id::text) < (" + add(cc.T) + "," + add(cc.I) + ")"
	}
	rows, err := s.pool.Query(r.Context(), `SELECT id, email::text, role, created_by, expires_at, max_uses, use_count, revoked_at, created_at FROM invites WHERE `+where+
		` ORDER BY created_at DESC, id::text DESC LIMIT `+add(limit+1), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var items []map[string]any
	var times []time.Time
	var ids []string
	for rows.Next() {
		var id, by uuid.UUID
		var email *string
		var role string
		var exp, created time.Time
		var mu, uc int
		var rev *time.Time
		if err := rows.Scan(&id, &email, &role, &by, &exp, &mu, &uc, &rev, &created); err != nil {
			return err
		}
		items, times, ids = append(items, inviteJSON(id, email, role, by, exp, mu, uc, rev)), append(times, created), append(ids, id.String())
	}
	if items == nil {
		items = []map[string]any{}
	}
	more := len(items) > limit
	var next *string
	if more {
		items = items[:limit]
		c := encCursor(map[string]any{"t": times[limit-1], "i": ids[limit-1]})
		next = &c
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

func (s *Server) hAdminRevokeInvite(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	ct, err := s.pool.Exec(r.Context(), `UPDATE invites SET revoked_at=COALESCE(revoked_at, now()) WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return httpx.ErrNotFound
	}
	s.auditReq(r, p, "invite.revoke", "invite", id.String(), "ok", nil)
	w.WriteHeader(204)
	return nil
}

func (s *Server) hAdminSetRole(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Role string `json:"role"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if in.Role == "guest" {
		return httpx.Invalid("role", "a member cannot be turned into a guest; invite a guest account instead")
	}
	if in.Role != "owner" && in.Role != "admin" && in.Role != "member" {
		return httpx.Invalid("role", "role must be owner, admin or member")
	}
	u, err := s.getUser(r.Context(), id)
	if err != nil {
		return err
	}
	if u.Kind == "bot" {
		return httpx.ErrNotFound // a bot is always a member
	}
	// granting or revoking admin/owner is reserved for owners
	if (roleRank(u.Role) > 1 || roleRank(in.Role) > 1) && p.Role != "owner" {
		return httpx.E(403, "OWNER_REQUIRED", "only an owner can grant or revoke admin and owner")
	}
	if u.Role == "owner" && in.Role != "owner" {
		if n, err := s.activeOwners(r.Context(), s.pool); err != nil {
			return err
		} else if n <= 1 {
			return httpx.E(409, "LAST_OWNER", "the workspace must keep at least one owner")
		}
	}
	if _, err := s.pool.Exec(r.Context(), `UPDATE users SET role=$2, updated_at=now() WHERE id=$1`, id, in.Role); err != nil {
		return err
	}
	s.auditReq(r, p, "user.role_change", "user", id.String(), "ok", map[string]any{"from": u.Role, "to": in.Role})
	u, _ = s.getUser(r.Context(), id)
	httpx.WriteJSON(w, 200, map[string]any{"user": userJSON(u, true)})
	return nil
}

func (s *Server) hDeactivate(w http.ResponseWriter, r *http.Request, p *Principal) error {
	u, err := s.loadTarget(r, p)
	if err != nil {
		return err
	}
	if u.Role == "owner" {
		if n, err := s.activeOwners(r.Context(), s.pool); err != nil {
			return err
		} else if n <= 1 {
			return httpx.E(409, "LAST_OWNER", "the workspace must keep at least one owner")
		}
	}
	if _, err := s.pool.Exec(r.Context(), `UPDATE users SET status='deactivated', deactivated_at=now(), updated_at=now() WHERE id=$1`, u.ID); err != nil {
		return err
	}
	if _, err := s.revokeSessions(r.Context(), u.ID, nil); err != nil {
		return err
	}
	s.hub.CloseUser(u.ID.String(), 4401, "account deactivated")
	s.auditReq(r, p, "user.deactivate", "user", u.ID.String(), "ok", nil)
	w.WriteHeader(204)
	return nil
}

func (s *Server) hReactivate(w http.ResponseWriter, r *http.Request, p *Principal) error {
	u, err := s.loadTarget(r, p)
	if err != nil {
		return err
	}
	if u.Status == "deactivated" {
		var anonymized bool
		_ = s.pool.QueryRow(r.Context(), `SELECT anonymized_at IS NOT NULL FROM users WHERE id=$1`, u.ID).Scan(&anonymized)
		if anonymized {
			return httpx.E(409, "VALIDATION_FAILED", "anonymized accounts cannot be reactivated")
		}
	}
	if _, err := s.pool.Exec(r.Context(), `UPDATE users SET status='active', deactivated_at=NULL, updated_at=now() WHERE id=$1`, u.ID); err != nil {
		return err
	}
	s.auditReq(r, p, "user.reactivate", "user", u.ID.String(), "ok", nil)
	w.WriteHeader(204)
	return nil
}

func (s *Server) hAdminReset2FA(w http.ResponseWriter, r *http.Request, p *Principal) error {
	u, err := s.loadTarget(r, p)
	if err != nil {
		return err
	}
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `DELETE FROM user_totp WHERE user_id=$1`, u.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM recovery_codes WHERE user_id=$1`, u.ID); err != nil {
			return err
		}
		return s.revokeMCPAccess(r.Context(), tx, u.ID)
	})
	if err != nil {
		return err
	}
	s.auditReq(r, p, "user.2fa_reset", "user", u.ID.String(), "ok", nil)
	w.WriteHeader(204)
	return nil
}

func (s *Server) hAdminRevokeSessions(w http.ResponseWriter, r *http.Request, p *Principal) error {
	u, err := s.loadTarget(r, p)
	if err != nil {
		return err
	}
	n, err := s.revokeSessions(r.Context(), u.ID, nil)
	if err != nil {
		return err
	}
	s.hub.CloseUser(u.ID.String(), 4401, "signed out by an administrator")
	s.auditReq(r, p, "user.sessions_revoke", "user", u.ID.String(), "ok", map[string]any{"revoked": n})
	httpx.WriteJSON(w, 200, map[string]any{"revoked": n})
	return nil
}

func (s *Server) hAdminResetEmail(w http.ResponseWriter, r *http.Request, p *Principal) error {
	u, err := s.loadTarget(r, p)
	if err != nil {
		return err
	}
	if !s.mailer().Configured() {
		return httpx.E(409, "SMTP_NOT_CONFIGURED", "email is not configured; generate a reset link instead")
	}
	if u.Status != "active" {
		return httpx.ErrNotFound
	}
	tok, err := s.newResetToken(r.Context(), u.ID, time.Hour)
	if err != nil {
		return err
	}
	_ = s.enqueueEmail(r.Context(), u.Email, "Reset your password", "An administrator started a password reset for your account. Choose a new password here (valid for 1 hour):\n\n"+s.cfg.PublicURL+"/reset-password/"+tok)
	s.auditReq(r, p, "user.password_reset_email", "user", u.ID.String(), "ok", nil)
	w.WriteHeader(202)
	return nil
}

func (s *Server) hAdminResetLink(w http.ResponseWriter, r *http.Request, p *Principal) error {
	u, err := s.loadTarget(r, p)
	if err != nil {
		return err
	}
	if u.Status != "active" {
		return httpx.ErrNotFound
	}
	return s.idempotent(w, r, p, map[string]string{"user": u.ID.String()}, func() (int, any, error) {
		ttl := 24 * time.Hour
		tok, err := s.newResetToken(r.Context(), u.ID, ttl)
		if err != nil {
			return 0, nil, err
		}
		s.auditReq(r, p, "user.password_reset_link", "user", u.ID.String(), "ok", nil) // never records the token
		return 201, map[string]any{"url": s.cfg.PublicURL + "/reset-password/" + tok, "expires_at": ts(time.Now().Add(ttl))}, nil
	})
}

func (s *Server) hAnonymize(w http.ResponseWriter, r *http.Request, p *Principal) error {
	u, err := s.loadTarget(r, p)
	if err != nil {
		return err
	}
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if !in.Confirm {
		return httpx.Invalid("confirm", "set confirm=true to anonymize; this cannot be undone")
	}
	if u.ID == p.UserID {
		return httpx.E(403, "FORBIDDEN", "you cannot anonymize yourself")
	}
	if u.Role == "owner" {
		if n, err := s.activeOwners(r.Context(), s.pool); err != nil {
			return err
		} else if n <= 1 {
			return httpx.E(409, "LAST_OWNER", "the workspace must keep at least one owner")
		}
	}
	var avatarKey *string
	var avatarBackend uuid.UUID
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		if u.AvatarFileID != nil {
			_ = tx.QueryRow(r.Context(), `UPDATE files SET status='deleted' WHERE id=$1 RETURNING storage_key, backend_id`, *u.AvatarFileID).Scan(&avatarKey, &avatarBackend)
		}
		if _, err := tx.Exec(r.Context(), `UPDATE users SET display_name='Former member', email=$2, title='', avatar_file_id=NULL, status='deactivated',
			status_emoji='', status_text='', status_expires_at=NULL,
			deactivated_at=COALESCE(deactivated_at, now()), anonymized_at=now(), updated_at=now() WHERE id=$1`, u.ID, "former-"+u.ID.String()+"@invalid"); err != nil {
			return err
		}
		for _, q := range []string{`DELETE FROM identities WHERE user_id=$1`, `DELETE FROM user_totp WHERE user_id=$1`, `DELETE FROM recovery_codes WHERE user_id=$1`,
			`DELETE FROM drafts WHERE user_id=$1`,
			`UPDATE conversation_members SET section_id=NULL WHERE user_id=$1 AND section_id IS NOT NULL`, `DELETE FROM sidebar_sections WHERE user_id=$1`,
			`UPDATE sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`} {
			if _, err := tx.Exec(r.Context(), q, u.ID); err != nil {
				return err
			}
		}
		return s.revokeMCPAccess(r.Context(), tx, u.ID)
	})
	if err != nil {
		return err
	}
	if avatarKey != nil {
		_ = s.stores.Get(avatarBackend).Store.Delete(r.Context(), *avatarKey)
	}
	s.hub.CloseUser(u.ID.String(), 4401, "account removed")
	s.auditReq(r, p, "user.anonymize", "user", u.ID.String(), "ok", nil)
	w.WriteHeader(204)
	return nil
}

// ---------------------------------------------------------------- channels (metadata only for private)

func (s *Server) hAdminConversations(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	q := r.URL.Query()
	limit, err := queryLimit(r, 50, 100)
	if err != nil {
		return err
	}
	args := []any{}
	add := func(v any) string { args = append(args, v); return "$" + itoa(len(args)) }
	where := []string{"c.type IN ('public_channel','private_channel')"}
	if t := q.Get("type"); t != "" {
		if t != "public_channel" && t != "private_channel" {
			return httpx.Invalid("type", "type must be public_channel or private_channel")
		}
		where = append(where, "c.type="+add(t))
	}
	if t := strings.TrimSpace(q.Get("q")); t != "" {
		where = append(where, "c.name ILIKE "+add("%"+likeEscape(t)+"%"))
	}
	switch q.Get("archived") {
	case "true":
		where = append(where, "c.archived_at IS NOT NULL")
	case "false":
		where = append(where, "c.archived_at IS NULL")
	}
	if c := q.Get("cursor"); c != "" {
		var cc struct {
			N string `json:"n"`
			I string `json:"i"`
		}
		if err := decCursor(c, &cc); err != nil {
			return err
		}
		where = append(where, "(c.name, c.id::text) > ("+add(cc.N)+","+add(cc.I)+")")
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+convCols+` FROM conversations c WHERE `+strings.Join(where, " AND ")+` ORDER BY c.name, c.id::text LIMIT `+add(limit+1), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var cs []convRow
	for rows.Next() {
		var c convRow
		if err := rows.Scan(c.scanDest()...); err != nil {
			return err
		}
		cs = append(cs, c)
	}
	more := len(cs) > limit
	var next *string
	if more {
		cs = cs[:limit]
		c := encCursor(map[string]any{"n": *cs[limit-1].Name, "i": cs[limit-1].ID.String()})
		next = &c
	}
	items := []map[string]any{}
	for i := range cs {
		c := &cs[i]
		if c.Type == "public_channel" {
			items = append(items, convJSONBase(c))
		} else { // private channels: metadata only, never content or members
			items = append(items, map[string]any{"id": c.ID, "type": c.Type, "name": c.Name, "member_count": c.MemberCount,
				"created_by": c.CreatedBy, "created_at": ts(c.CreatedAt), "archived_at": tsp(c.ArchivedAt)})
		}
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

func (s *Server) adminChannel(r *http.Request) (*convRow, error) {
	id, err := pathUUID(r, "id")
	if err != nil {
		return nil, err
	}
	c, err := s.getConv(r.Context(), s.pool, id)
	if err != nil || !c.isChannel() {
		return nil, httpx.ErrNotFound
	}
	return c, nil
}

func (s *Server) adminArchive(w http.ResponseWriter, r *http.Request, p *Principal, archive bool) error {
	c, err := s.adminChannel(r)
	if err != nil {
		return err
	}
	if err := s.archiveConv(r.Context(), c.ID, archive); err != nil {
		return err
	}
	act := "conversation.admin_unarchive"
	if archive {
		act = "conversation.admin_archive"
	}
	s.auditReq(r, p, act, "conversation", c.ID.String(), "ok", nil)
	w.WriteHeader(204)
	return nil
}

func (s *Server) hAdminArchive(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.adminArchive(w, r, p, true)
}
func (s *Server) hAdminUnarchive(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.adminArchive(w, r, p, false)
}

func (s *Server) hMakePrivate(w http.ResponseWriter, r *http.Request, p *Principal) error {
	c, err := s.adminChannel(r)
	if err != nil {
		return err
	}
	if c.Type != "public_channel" {
		return httpx.E(400, "VALIDATION_FAILED", "channel is already private")
	}
	if _, err := s.pool.Exec(r.Context(), `UPDATE conversations SET type='private_channel', is_default=false, change_seq=next_change_seq(), updated_at=now() WHERE id=$1`, c.ID); err != nil {
		return err
	}
	s.pushConversationUpdated(r.Context(), c.ID)
	s.hub.ClearConvSubs(c.ID.String()) // preview subscribers must not keep receiving a now-private channel
	s.auditReq(r, p, "conversation.make_private", "conversation", c.ID.String(), "ok", nil)
	c2, _ := s.getConv(r.Context(), s.pool, c.ID)
	// metadata only: the admin may not be a member
	httpx.WriteJSON(w, 200, map[string]any{"conversation": map[string]any{"id": c2.ID, "type": c2.Type, "name": c2.Name, "member_count": c2.MemberCount,
		"created_by": c2.CreatedBy, "created_at": ts(c2.CreatedAt), "archived_at": tsp(c2.ArchivedAt)}})
	return nil
}

func (s *Server) hAdminPatchConv(w http.ResponseWriter, r *http.Request, p *Principal) error {
	c, err := s.adminChannel(r)
	if err != nil {
		return err
	}
	var in struct {
		IsDefault *bool `json:"is_default"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if in.IsDefault == nil {
		return httpx.Invalid("is_default", "is_default is required")
	}
	if c.Type != "public_channel" {
		return httpx.Invalid("is_default", "only public channels can be default channels")
	}
	if _, err := s.pool.Exec(r.Context(), `UPDATE conversations SET is_default=$2, change_seq=next_change_seq(), updated_at=now() WHERE id=$1`, c.ID, *in.IsDefault); err != nil {
		return err
	}
	s.pushConversationUpdated(r.Context(), c.ID)
	s.auditReq(r, p, "conversation.admin_set_default", "conversation", c.ID.String(), "ok", map[string]any{"is_default": *in.IsDefault})
	c2, _ := s.getConv(r.Context(), s.pool, c.ID)
	httpx.WriteJSON(w, 200, map[string]any{"conversation": convJSONBase(c2)})
	return nil
}

// ---------------------------------------------------------------- settings

// guest_accounts lets outside people in, so only an owner may switch it.
var ownerOnlySettings = []string{"allowed_email_domains", "join_by_domain", "invite_policy", "guest_accounts", "privacy_notice_url",
	"mcp_access", "mcp_conversation_scope", "mcp_client_registration", "mcp_personal_tokens"}

// settingValidators validate and normalise each key; a key not listed here is rejected.
var settingValidators = map[string]func(raw json.RawMessage) (any, bool){
	"allowed_email_domains": func(raw json.RawMessage) (any, bool) {
		var v []string
		if json.Unmarshal(raw, &v) != nil || len(v) > 100 {
			return nil, false
		}
		out := []string{}
		for _, d := range v {
			d = strings.ToLower(strings.TrimSpace(d))
			if d == "" || strings.ContainsAny(d, "@ /") {
				return nil, false
			}
			out = append(out, d)
		}
		return out, true
	},
	"join_by_domain":            boolV,
	"allow_forwarding":          boolV,
	"link_previews":             boolV,
	"guest_accounts":            boolV,
	"invite_policy":             enumV("admins", "members"),
	"channel_invite_scope":      enumV("members", "managers"),
	"can_create_channels":       enumV("everyone", "admins"),
	"mention_all_scope":         enumV("everyone", "managers", "admins"),
	"mention_confirm_threshold": intV(1, 1000000, false),
	"edit_window_s":             intV(0, 1<<31, true),
	"delete_window_s":           intV(0, 1<<31, true),
	"max_upload_bytes":          intV(1, 1<<40, false),
	"group_dm_max_members":      intV(3, 50, false),
	"default_theme": func(raw json.RawMessage) (any, bool) {
		var v *string
		if json.Unmarshal(raw, &v) != nil || (v != nil && (len(*v) == 0 || len(*v) > 40)) {
			return nil, false
		}
		return v, true
	},
	"default_density":         enumV("comfortable", "compact"),
	"webhook_creators":        enumV("admins", "members"),
	"notification_preview":    enumV("allow", "hidden"),
	"require_2fa":             enumV("off", "admins", "all"),
	"mcp_access":              enumV("off", "read", "read_write"),
	"mcp_conversation_scope":  enumV("all", "public_only"),
	"mcp_client_registration": enumV("open", "allowlist"),
	"mcp_personal_tokens":     boolV,
	"session_ttl_s":           intV(300, 365*24*3600, false),
	"privacy_notice_url": func(raw json.RawMessage) (any, bool) {
		var v *string
		if json.Unmarshal(raw, &v) != nil {
			return nil, false
		}
		if v == nil || strings.TrimSpace(*v) == "" {
			return nil, true
		}
		t := strings.TrimSpace(*v)
		u, err := url.Parse(t)
		if err != nil || len(t) > 2000 || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
			return nil, false
		}
		return &t, true
	},
	"password_policy": func(raw json.RawMessage) (any, bool) {
		var v auth.PasswordPolicy
		if json.Unmarshal(raw, &v) != nil || v.MinLength < 8 || v.MinLength > 128 {
			return nil, false
		}
		return v, true
	},
}

func boolV(raw json.RawMessage) (any, bool) {
	var v bool
	if json.Unmarshal(raw, &v) != nil {
		return nil, false
	}
	return v, true
}

func enumV(opts ...string) func(json.RawMessage) (any, bool) {
	return func(raw json.RawMessage) (any, bool) {
		var v string
		if json.Unmarshal(raw, &v) != nil || !slices.Contains(opts, v) {
			return nil, false
		}
		return v, true
	}
}

func intV(min, max int64, nullable bool) func(json.RawMessage) (any, bool) {
	return func(raw json.RawMessage) (any, bool) {
		if nullable && string(raw) == "null" {
			return nil, true
		}
		var v int64
		if json.Unmarshal(raw, &v) != nil || v < min || v > max {
			return nil, false
		}
		return v, true
	}
}

func (s *Server) settingsJSON(ctx context.Context, security bool) (map[string]any, error) {
	w, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	st := w.set
	if security {
		return map[string]any{"require_2fa": st.Require2FA, "session_ttl_s": st.SessionTTLS, "password_policy": st.PasswordPolicy}, nil
	}
	return map[string]any{"name": w.name, "logo_file_id": w.logo, "allowed_email_domains": st.AllowedEmailDomains, "join_by_domain": st.JoinByDomain,
		"invite_policy": st.InvitePolicy, "channel_invite_scope": st.ChannelInviteScope, "can_create_channels": st.CanCreateChannels,
		"mention_all_scope": st.MentionAllScope, "mention_confirm_threshold": st.MentionConfirmThreshold, "edit_window_s": st.EditWindowS,
		"delete_window_s": st.DeleteWindowS, "max_upload_bytes": st.MaxUploadBytes, "group_dm_max_members": st.GroupDMMaxMembers,
		"default_theme": st.DefaultTheme, "default_density": st.DefaultDensity, "webhook_creators": st.WebhookCreators,
		"notification_preview": st.NotificationPreview, "allow_forwarding": st.AllowForwarding, "link_previews": st.LinkPreviews, "guest_accounts": st.GuestAccounts,
		"privacy_notice_url": st.PrivacyNoticeURL, "mcp_access": st.MCPAccess, "mcp_conversation_scope": st.MCPConversationScope,
		"mcp_client_registration": st.MCPClientRegistration, "mcp_personal_tokens": st.MCPPersonalTokens, "mcp_enabled_at": st.MCPEnabledAt}, nil
}

func (s *Server) hGetSettings(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	out, err := s.settingsJSON(r.Context(), false)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, out)
	return nil
}

func (s *Server) hGetSecurity(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	out, err := s.settingsJSON(r.Context(), true)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, out)
	return nil
}

var securityKeys = []string{"require_2fa", "session_ttl_s", "password_policy"}

func (s *Server) patchSettings(w http.ResponseWriter, r *http.Request, p *Principal, security bool) error {
	var in map[string]json.RawMessage
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	cur, err := s.loadWorkspace(ctx)
	if err != nil {
		return err
	}
	patch := map[string]any{}
	var name *string
	logo, setLogo := (*uuid.UUID)(nil), false
	keys := []string{}
	for k, raw := range in {
		keys = append(keys, k)
		switch {
		case !security && k == "name":
			var v string
			if json.Unmarshal(raw, &v) != nil || strings.TrimSpace(v) == "" || len([]rune(v)) > 80 {
				return httpx.Invalid(k, "name must be 1-80 characters")
			}
			v = strings.TrimSpace(v)
			name = &v
		case !security && k == "logo_file_id":
			if json.Unmarshal(raw, &logo) != nil {
				return httpx.Invalid(k, "logo_file_id must be a file id or null")
			}
			setLogo = true
		default:
			allowed := !security && !slices.Contains(securityKeys, k) || security && slices.Contains(securityKeys, k)
			val := settingValidators[k]
			if !allowed || val == nil {
				return httpx.Invalid(k, "unknown setting")
			}
			v, ok := val(raw)
			if !ok {
				return httpx.Invalid(k, "invalid value for "+k)
			}
			patch[k] = v
		}
	}
	if p.Role != "owner" {
		for _, k := range ownerOnlySettings {
			if _, ok := patch[k]; ok {
				return httpx.E(403, "OWNER_REQUIRED", "only an owner can change "+k)
			}
		}
	}
	if v, ok := patch["mcp_access"]; ok && v != "off" && cur.set.MCPAccess == "off" {
		patch["mcp_enabled_at"] = ts(time.Now()) // every member sees the notice once more
	}
	if setLogo && logo != nil {
		var ok bool
		if s.pool.QueryRow(ctx, `UPDATE files SET status='attached', attached_at=now() WHERE id=$1 AND purpose='logo' AND status IN ('pending','attached') AND uploader_id=$2 RETURNING true`,
			*logo, p.UserID).Scan(&ok) != nil {
			return httpx.Invalid("logo_file_id", "logo must be an image you uploaded with purpose=logo")
		}
	}
	merged := map[string]json.RawMessage{}
	for k, v := range cur.raw {
		merged[k] = v
	}
	for k, v := range patch {
		b, _ := json.Marshal(v)
		merged[k] = b
	}
	mb, _ := json.Marshal(merged)
	newLogo := cur.logo
	if setLogo {
		newLogo = logo
	}
	newName := cur.name
	if name != nil {
		newName = *name
	}
	if _, err := s.pool.Exec(ctx, `UPDATE workspace SET name=$1, logo_file_id=$2, settings=$3, updated_at=now()`, newName, newLogo, mb); err != nil {
		return err
	}
	s.invalidateWorkspace()
	if v, ok := patch["guest_accounts"]; ok && v == false {
		s.lockOutGuests(ctx)
	}
	slices.Sort(keys)
	act := "settings.update"
	if security {
		act = "security.update"
	}
	s.auditReq(r, p, act, "workspace", "", "ok", map[string]any{"keys": keys})
	out, err := s.settingsJSON(ctx, security)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, out)
	return nil
}

func (s *Server) hPatchSettings(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.patchSettings(w, r, p, false)
}
func (s *Server) hPatchSecurity(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.patchSettings(w, r, p, true)
}

// ---------------------------------------------------------------- integrations and audit

func (s *Server) hAdminWebhooks(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	where := "1=1"
	args := []any{}
	if v := r.URL.Query().Get("conversation_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return httpx.Invalid("conversation_id", "invalid id")
		}
		args = append(args, id)
		where += " AND conversation_id=$1"
	}
	switch r.URL.Query().Get("state") {
	case "active":
		where += " AND revoked_at IS NULL"
	case "revoked":
		where += " AND revoked_at IS NOT NULL"
	}
	return s.listWebhooks(w, r, where, args, true)
}

func (s *Server) hAdminWebhookCalls(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	limit, err := queryLimit(r, 50, 100)
	if err != nil {
		return err
	}
	cur := int64(1 << 62)
	if c := r.URL.Query().Get("cursor"); c != "" {
		if cur, err = strconv.ParseInt(c, 10, 64); err != nil {
			return httpx.E(400, "INVALID_CURSOR", "invalid cursor")
		}
	}
	rows, err := s.pool.Query(r.Context(), `SELECT id, at, status_code, error_code, ip_masked FROM webhook_calls WHERE webhook_id=$1 AND id < $2 ORDER BY id DESC LIMIT $3`, id, cur, limit+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	var items []map[string]any
	var ids []int64
	for rows.Next() {
		var cid int64
		var at time.Time
		var sc int
		var ec, ip *string
		if err := rows.Scan(&cid, &at, &sc, &ec, &ip); err != nil {
			return err
		}
		items, ids = append(items, map[string]any{"at": ts(at), "status_code": sc, "error_code": ec, "ip_masked": ip}), append(ids, cid)
	}
	if items == nil {
		items = []map[string]any{}
	}
	more := len(items) > limit
	var next *string
	if more {
		items = items[:limit]
		n := strconv.FormatInt(ids[limit-1], 10)
		next = &n
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

type auditRow struct {
	ID         int64
	At         time.Time
	ActorID    *uuid.UUID
	ActorKind  string
	Action     string
	TargetType *string
	TargetID   *string
	Result     string
	IP         *string
	Details    json.RawMessage
}

func (a *auditRow) json() map[string]any {
	return map[string]any{"id": a.ID, "at": ts(a.At), "actor_id": a.ActorID, "actor_kind": a.ActorKind, "action": a.Action,
		"target_type": a.TargetType, "target_id": a.TargetID, "result": a.Result, "ip_masked": a.IP, "details": a.Details}
}

func auditFilter(r *http.Request, args *[]any) (string, error) {
	q := r.URL.Query()
	add := func(v any) string { *args = append(*args, v); return "$" + itoa(len(*args)) }
	where := "1=1"
	if v := q.Get("actor_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return "", httpx.Invalid("actor_id", "invalid id")
		}
		where += " AND actor_id=" + add(id)
	}
	if v := q.Get("action"); v != "" {
		where += " AND action LIKE " + add(likeEscape(v)+"%")
	}
	for _, k := range []string{"target_type", "target_id", "result"} {
		if v := q.Get(k); v != "" {
			where += " AND " + k + "=" + add(v)
		}
	}
	for k, op := range map[string]string{"from": ">=", "to": "<="} {
		if v := q.Get(k); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return "", httpx.Invalid(k, k+" must be RFC 3339")
			}
			where += " AND at " + op + " " + add(t)
		}
	}
	return where, nil
}

func (s *Server) hAuditList(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	limit, err := queryLimit(r, 50, 200)
	if err != nil {
		return err
	}
	args := []any{}
	where, err := auditFilter(r, &args)
	if err != nil {
		return err
	}
	if c := r.URL.Query().Get("cursor"); c != "" {
		n, err := strconv.ParseInt(c, 10, 64)
		if err != nil {
			return httpx.E(400, "INVALID_CURSOR", "invalid cursor")
		}
		args = append(args, n)
		where += " AND id < $" + itoa(len(args))
	}
	args = append(args, limit+1)
	rows, err := s.pool.Query(r.Context(), `SELECT id, at, actor_id, actor_kind, action, target_type, target_id, result, ip_masked, details FROM audit_log WHERE `+where+
		` ORDER BY id DESC LIMIT $`+itoa(len(args)), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var list []auditRow
	for rows.Next() {
		var a auditRow
		if err := rows.Scan(&a.ID, &a.At, &a.ActorID, &a.ActorKind, &a.Action, &a.TargetType, &a.TargetID, &a.Result, &a.IP, &a.Details); err != nil {
			return err
		}
		list = append(list, a)
	}
	more := len(list) > limit
	var next *string
	if more {
		list = list[:limit]
		n := strconv.FormatInt(list[limit-1].ID, 10)
		next = &n
	}
	items := []map[string]any{}
	for i := range list {
		items = append(items, list[i].json())
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

const auditExportMaxRows = 200000

func (s *Server) hAuditExport(w http.ResponseWriter, r *http.Request, p *Principal) error {
	if err := s.limitHit(w, "auditexport:"+p.UserID.String(), 5, time.Minute); err != nil {
		return err
	}
	q := r.URL.Query()
	from, e1 := time.Parse(time.RFC3339, q.Get("from"))
	to, e2 := time.Parse(time.RFC3339, q.Get("to"))
	if e1 != nil || e2 != nil {
		return httpx.Invalid("from", "from and to are required (RFC 3339)")
	}
	if to.Before(from) || to.Sub(from) > 366*24*time.Hour {
		return httpx.Invalid("to", "the range must be positive and at most one year")
	}
	args := []any{}
	where, err := auditFilter(r, &args)
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(r.Context(), `SELECT id, at, actor_id, actor_kind, action, target_type, target_id, result, ip_masked, details FROM audit_log WHERE `+where+
		` ORDER BY id LIMIT `+strconv.Itoa(auditExportMaxRows), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="audit-log.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "at", "actor_id", "actor_kind", "action", "target_type", "target_id", "result", "ip_masked", "details"})
	n := 0
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return csvSafe(*p)
	}
	for rows.Next() {
		var a auditRow
		if err := rows.Scan(&a.ID, &a.At, &a.ActorID, &a.ActorKind, &a.Action, &a.TargetType, &a.TargetID, &a.Result, &a.IP, &a.Details); err != nil {
			break
		}
		actor := ""
		if a.ActorID != nil {
			actor = a.ActorID.String()
		}
		_ = cw.Write([]string{strconv.FormatInt(a.ID, 10), ts(a.At), actor, a.ActorKind, csvSafe(a.Action), str(a.TargetType), str(a.TargetID), a.Result, str(a.IP), csvSafe(string(a.Details))})
		n++
	}
	cw.Flush()
	filters := map[string]any{"from": q.Get("from"), "to": q.Get("to"), "actor_id": q.Get("actor_id"), "action": q.Get("action"), "rows": n}
	s.auditReq(r, p, "audit.export", "audit", "", "ok", filters)
	return nil
}

// csvSafe neutralises spreadsheet formula injection.
func csvSafe(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}
