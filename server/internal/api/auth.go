package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/audit"
	"server/internal/auth"
	"server/internal/httpx"
)

const (
	loginWindow = 15 * time.Minute
	ipFailLimit = 40
)

func normEmail(e string) (string, error) {
	e = strings.ToLower(strings.TrimSpace(e))
	a, err := mail.ParseAddress(e)
	if err != nil || a.Address != e || len(e) > 254 {
		return "", httpx.Invalid("email", "invalid email address")
	}
	return e, nil
}

func clientKind(c string) (string, error) {
	switch c {
	case "", "web":
		return "web", nil
	case "desktop", "mobile":
		return c, nil
	}
	return "", httpx.Invalid("client", "client must be web, desktop or mobile")
}

// createSession inserts a session and returns the raw token.
func (s *Server) createSession(ctx context.Context, userID uuid.UUID, client, device string) (string, time.Duration, error) {
	ttl := time.Duration(s.Settings(ctx).SessionTTLS) * time.Second
	tok := auth.NewToken()
	if len(device) > 100 {
		device = device[:100]
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO sessions (id, user_id, token_hash, client, device_label, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6)`, newID(), userID, auth.HashToken(tok), client, device, time.Now().Add(ttl))
	return tok, ttl, err
}

// loginSuccess issues a session and writes the login response.
func (s *Server) loginSuccess(w http.ResponseWriter, r *http.Request, userID uuid.UUID, client, device string, status int) error {
	tok, ttl, err := s.createSession(r.Context(), userID, client, device)
	if err != nil {
		return err
	}
	u, err := s.getUser(r.Context(), userID)
	if err != nil {
		return err
	}
	out := map[string]any{"user": userJSON(u, true), "must_change_password": u.MustChangePassword, "csrf_token": s.csrfFor(tok)}
	if client == "mobile" {
		out["token"] = tok
	} else {
		s.setSessionCookies(w, tok, ttl)
	}
	httpx.WriteJSON(w, status, out)
	return nil
}

func (s *Server) passwordHash(ctx context.Context, uid uuid.UUID) (string, error) {
	var h *string
	err := s.pool.QueryRow(ctx, `SELECT password_hash FROM identities WHERE user_id=$1 AND provider='password'`, uid).Scan(&h)
	if err != nil || h == nil {
		return "", errors.New("no password identity")
	}
	return *h, nil
}

func (s *Server) hLogin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email, Password, Client, DeviceLabel string
	}
	var raw struct {
		Email       string `json:"email"`
		Password    string `json:"password"`
		Client      string `json:"client"`
		DeviceLabel string `json:"device_label"`
	}
	if err := s.decode(w, r, &raw); err != nil {
		return err
	}
	in.Email, in.Password, in.Client, in.DeviceLabel = raw.Email, raw.Password, raw.Client, raw.DeviceLabel
	client, err := clientKind(in.Client)
	if err != nil {
		return err
	}
	if in.Email == "" || in.Password == "" {
		return httpx.Invalid("email", "email and password are required")
	}
	ip := audit.ClientIP(r)
	email := strings.ToLower(strings.TrimSpace(in.Email))
	acct, ipk := "login:a:"+email, "login:i:"+ip
	limit := s.cfg.LoginFailLimit
	if limit <= 0 {
		limit = 10
	}
	if a, b := s.rl.Peek(acct, limit, loginWindow), s.rl.Peek(ipk, ipFailLimit, loginWindow); a.Remaining == 0 || b.Remaining == 0 {
		res := a
		if b.Remaining == 0 {
			res = b
		}
		secs := int(res.ResetIn.Seconds()) + 1
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		return httpx.E(429, "RATE_LIMITED", "too many failed attempts").With("retry_after_s", secs)
	}
	var uid uuid.UUID
	var status string
	var hash *string
	var role string
	err = s.pool.QueryRow(r.Context(), `SELECT u.id, u.status, u.role, i.password_hash FROM users u
		JOIN identities i ON i.user_id=u.id AND i.provider='password' WHERE i.subject=$1`, email).Scan(&uid, &status, &role, &hash)
	fail := func() error {
		s.rl.Add(acct, limit, loginWindow)
		s.rl.Add(ipk, ipFailLimit, loginWindow)
		s.audit.Log(r.Context(), audit.Entry{Action: "auth.login_failed", Result: "denied", IP: ip, TargetType: "user"})
		return httpx.E(401, "INVALID_CREDENTIALS", "invalid email or password")
	}
	if err != nil || hash == nil {
		auth.DummyVerify(in.Password)
		return fail()
	}
	if !auth.VerifyPassword(in.Password, *hash) {
		return fail()
	}
	if status != "active" {
		return httpx.E(403, "ACCOUNT_DEACTIVATED", "account deactivated")
	}
	if role == "guest" && !s.Settings(r.Context()).GuestAccounts {
		return errGuestsDisabled
	}
	var totp bool
	_ = s.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM user_totp WHERE user_id=$1 AND enabled_at IS NOT NULL)`, uid).Scan(&totp)
	if totp {
		ch := auth.NewToken()
		if _, err := s.pool.Exec(r.Context(), `INSERT INTO login_challenges (token_hash, user_id, expires_at) VALUES ($1,$2,now()+interval '5 minutes')`,
			auth.HashToken(ch), uid); err != nil {
			return err
		}
		httpx.WriteJSON(w, 200, map[string]any{"status": "totp_required", "challenge": ch})
		return nil
	}
	s.rl.Reset(acct)
	s.audit.Log(r.Context(), audit.Entry{ActorID: uid.String(), Action: "auth.login", IP: ip, TargetType: "user", TargetID: uid.String()})
	return s.loginSuccess(w, r, uid, client, raw.DeviceLabel, 200)
}

func (s *Server) hLoginTOTP(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Challenge    string `json:"challenge"`
		Code         string `json:"code"`
		RecoveryCode string `json:"recovery_code"`
		Client       string `json:"client"`
		DeviceLabel  string `json:"device_label"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	client, err := clientKind(in.Client)
	if err != nil {
		return err
	}
	ip := audit.ClientIP(r)
	ch := auth.HashToken(in.Challenge)
	key := "totp:" + string(ch)
	if s.rl.Peek(key, 5, 5*time.Minute).Remaining == 0 || s.rl.Peek("totp:i:"+ip, ipFailLimit, loginWindow).Remaining == 0 {
		return httpx.E(429, "RATE_LIMITED", "too many attempts").With("retry_after_s", 60)
	}
	var uid uuid.UUID
	if err := s.pool.QueryRow(r.Context(), `SELECT user_id FROM login_challenges WHERE token_hash=$1 AND expires_at > now()`, ch).Scan(&uid); err != nil {
		s.rl.Add("totp:i:"+ip, ipFailLimit, loginWindow)
		return httpx.E(401, "TOTP_INVALID", "invalid or expired challenge")
	}
	bad := func() error {
		s.rl.Add(key, 5, 5*time.Minute)
		s.rl.Add("totp:i:"+ip, ipFailLimit, loginWindow)
		s.audit.Log(r.Context(), audit.Entry{ActorID: uid.String(), Action: "auth.login_failed", Result: "denied", IP: ip, Details: map[string]any{"stage": "totp"}})
		return httpx.E(401, "TOTP_INVALID", "invalid verification code")
	}
	if in.RecoveryCode != "" {
		ct, err := s.pool.Exec(r.Context(), `UPDATE recovery_codes SET used_at=now() WHERE user_id=$1 AND code_hash=$2 AND used_at IS NULL`,
			uid, auth.HashToken(auth.NormalizeRecoveryCode(in.RecoveryCode)))
		if err != nil {
			return err
		}
		if ct.RowsAffected() == 0 {
			return bad()
		}
		s.audit.Log(r.Context(), audit.Entry{ActorID: uid.String(), Action: "auth.recovery_code_used", IP: ip, TargetType: "user", TargetID: uid.String()})
	} else if ok, err := s.verifyUserTOTP(r.Context(), uid, in.Code); err != nil {
		return err
	} else if !ok {
		return bad()
	}
	_, _ = s.pool.Exec(r.Context(), `DELETE FROM login_challenges WHERE token_hash=$1`, ch)
	s.audit.Log(r.Context(), audit.Entry{ActorID: uid.String(), Action: "auth.login", IP: ip, TargetType: "user", TargetID: uid.String(), Details: map[string]any{"totp": true}})
	return s.loginSuccess(w, r, uid, client, in.DeviceLabel, 200)
}

// verifyUserTOTP checks a code against the stored secret and records the time
// step atomically, so a code (or any earlier step) can never be replayed.
func (s *Server) verifyUserTOTP(ctx context.Context, uid uuid.UUID, code string) (bool, error) {
	var enc []byte
	if err := s.pool.QueryRow(ctx, `SELECT secret_encrypted FROM user_totp WHERE user_id=$1`, uid).Scan(&enc); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	secret, err := auth.Decrypt(s.cfg.EncryptionKey, enc)
	if err != nil {
		return false, err
	}
	step, ok := auth.VerifyTOTP(secret, code, time.Now())
	if !ok {
		return false, nil
	}
	ct, err := s.pool.Exec(ctx, `UPDATE user_totp SET last_used_step=$2 WHERE user_id=$1 AND (last_used_step IS NULL OR last_used_step < $2)`, uid, step)
	return err == nil && ct.RowsAffected() == 1, err
}

func (s *Server) hLogout(w http.ResponseWriter, r *http.Request, p *Principal) error {
	_, _ = s.pool.Exec(r.Context(), `UPDATE sessions SET revoked_at=now() WHERE id=$1`, p.SessionID)
	s.hub.CloseSession(p.SessionID.String(), 4401, "logged out")
	s.clearSessionCookies(w)
	// Private images are cached by the browser for a year at stable URLs: signing out
	// on a shared computer must not leave them behind. Browsers honour this over HTTPS only.
	w.Header().Set("Clear-Site-Data", `"cache"`)
	w.WriteHeader(204)
	return nil
}

func (s *Server) hListSessions(w http.ResponseWriter, r *http.Request, p *Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT id, client, device_label, created_at, last_seen_at FROM sessions
		WHERE user_id=$1 AND revoked_at IS NULL AND expires_at > now() ORDER BY last_seen_at DESC`, p.UserID)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var c, d string
		var ca, ls time.Time
		if err := rows.Scan(&id, &c, &d, &ca, &ls); err != nil {
			return err
		}
		items = append(items, map[string]any{"id": id, "client": c, "device_label": d, "created_at": ts(ca), "last_seen_at": ts(ls), "current": id == p.SessionID})
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": items})
	return nil
}

func (s *Server) hDeleteSession(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	ct, err := s.pool.Exec(r.Context(), `UPDATE sessions SET revoked_at=now() WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL`, id, p.UserID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return httpx.ErrNotFound
	}
	s.hub.CloseSession(id.String(), 4401, "session revoked")
	w.WriteHeader(204)
	return nil
}

func (s *Server) hRevokeOthers(w http.ResponseWriter, r *http.Request, p *Principal) error {
	n, err := s.revokeSessions(r.Context(), p.UserID, &p.SessionID)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"revoked": n})
	return nil
}

// revokeSessions revokes a user's sessions (all but except, if given) and
// closes their WebSocket connections, which were authenticated at connect time.
func (s *Server) revokeSessions(ctx context.Context, uid uuid.UUID, except *uuid.UUID) (int64, error) {
	rows, err := s.pool.Query(ctx, `UPDATE sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL AND ($2::uuid IS NULL OR id <> $2) RETURNING id`, uid, except)
	if err != nil {
		return 0, err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	// signing out elsewhere also disconnects AI apps
	if err := s.revokeMCPAccess(ctx, s.pool, uid); err != nil {
		return 0, err
	}
	for _, id := range ids {
		s.hub.CloseSession(id.String(), 4401, "session revoked")
	}
	return int64(len(ids)), nil
}

func (s *Server) checkPassword(ctx context.Context, pw string) error {
	if !s.Settings(ctx).PasswordPolicy.Check(pw) {
		return httpx.E(400, "PASSWORD_POLICY_VIOLATION", "password does not meet the workspace password policy")
	}
	return nil
}

func (s *Server) hChangePassword(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if err := s.limitHit(w, "pwchange:"+p.UserID.String(), 10, 15*time.Minute); err != nil {
		return err
	}
	h, err := s.passwordHash(r.Context(), p.UserID)
	if err != nil || !auth.VerifyPassword(in.Current, h) {
		return httpx.E(401, "INVALID_CREDENTIALS", "current password is incorrect")
	}
	if err := s.checkPassword(r.Context(), in.New); err != nil {
		return err
	}
	nh, err := auth.HashPassword(in.New)
	if err != nil {
		return err
	}
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE identities SET password_hash=$2 WHERE user_id=$1 AND provider='password'`, p.UserID, nh); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `UPDATE users SET must_change_password=false, updated_at=now() WHERE id=$1`, p.UserID)
		return err
	})
	if err != nil {
		return err
	}
	if _, err := s.revokeSessions(r.Context(), p.UserID, &p.SessionID); err != nil {
		return err
	}
	s.auditReq(r, p, "auth.password_change", "user", p.UserID.String(), "ok", nil)
	w.WriteHeader(204)
	return nil
}

// ---- password reset

func (s *Server) enqueueEmail(ctx context.Context, to, subject, body string) error {
	return s.jobs.Enqueue(ctx, "email", map[string]string{"to": to, "subject": subject, "body": body})
}

func (s *Server) hForgot(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email string `json:"email"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if !s.mailer().Configured() {
		return httpx.E(409, "SMTP_NOT_CONFIGURED", "email is not configured; ask an administrator for a reset link")
	}
	ip := audit.ClientIP(r)
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if err := s.limitHit(w, "forgot:i:"+ip, 10, time.Hour); err != nil {
		return err
	}
	if err := s.limitHit(w, "forgot:a:"+email, 3, time.Hour); err != nil {
		return err
	}
	var uid uuid.UUID
	if err := s.pool.QueryRow(r.Context(), `SELECT id FROM users WHERE email=$1 AND status='active'`, email).Scan(&uid); err == nil {
		if tok, err := s.newResetToken(r.Context(), uid, time.Hour); err == nil {
			_ = s.enqueueEmail(r.Context(), email, "Reset your password",
				"Use this link to choose a new password (valid for 1 hour):\n\n"+s.cfg.PublicURL+"/reset-password/"+tok+"\n\nIf you did not ask for this, ignore this email.")
		}
	}
	w.WriteHeader(202)
	return nil
}

func (s *Server) newResetToken(ctx context.Context, uid uuid.UUID, ttl time.Duration) (string, error) {
	tok := auth.NewToken()
	_, err := s.pool.Exec(ctx, `INSERT INTO password_resets (token_hash, user_id, expires_at) VALUES ($1,$2,$3)`, auth.HashToken(tok), uid, time.Now().Add(ttl))
	return tok, err
}

func (s *Server) hReset(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Token string `json:"token"`
		New   string `json:"new_password"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if err := s.limitHit(w, "reset:i:"+audit.ClientIP(r), 20, time.Hour); err != nil {
		return err
	}
	if err := s.checkPassword(r.Context(), in.New); err != nil {
		return err
	}
	nh, err := auth.HashPassword(in.New)
	if err != nil {
		return err
	}
	var uid uuid.UUID
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `UPDATE password_resets SET used_at=now() WHERE token_hash=$1 AND used_at IS NULL AND expires_at > now() RETURNING user_id`,
			auth.HashToken(in.Token)).Scan(&uid)
		if err != nil {
			return httpx.E(400, "RESET_TOKEN_INVALID", "reset link is invalid or expired")
		}
		if _, err := tx.Exec(r.Context(), `UPDATE identities SET password_hash=$2 WHERE user_id=$1 AND provider='password'`, uid, nh); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE users SET must_change_password=false, updated_at=now() WHERE id=$1`, uid); err != nil {
			return err
		}
		if _, err = tx.Exec(r.Context(), `UPDATE sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, uid); err != nil {
			return err
		}
		return s.revokeMCPAccess(r.Context(), tx, uid)
	})
	if err != nil {
		return err
	}
	s.hub.CloseUser(uid.String(), 4401, "password reset")
	s.audit.Log(r.Context(), audit.Entry{ActorID: uid.String(), Action: "auth.password_reset", IP: audit.ClientIP(r), TargetType: "user", TargetID: uid.String()})
	w.WriteHeader(204)
	return nil
}

// ---- invites

type inviteRow struct {
	ID         uuid.UUID
	Email      *string
	Role       string
	ExpiresAt  time.Time
	MaxUses    int
	UseCount   int
	RevokedAt  *time.Time
	ChannelIDs []uuid.UUID
}

func (s *Server) lookupInvite(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, token string, lock bool) (*inviteRow, error) {
	sql := `SELECT id, email::text, role, expires_at, max_uses, use_count, revoked_at, channel_ids FROM invites WHERE token_hash=$1`
	if lock {
		sql += ` FOR UPDATE`
	}
	var iv inviteRow
	err := q.QueryRow(ctx, sql, auth.HashToken(token)).Scan(&iv.ID, &iv.Email, &iv.Role, &iv.ExpiresAt, &iv.MaxUses, &iv.UseCount, &iv.RevokedAt, &iv.ChannelIDs)
	if err != nil || iv.RevokedAt != nil || time.Now().After(iv.ExpiresAt) || iv.UseCount >= iv.MaxUses {
		return nil, httpx.E(410, "INVITE_INVALID", "invite is invalid or expired")
	}
	return &iv, nil
}

func (s *Server) hGetInvite(w http.ResponseWriter, r *http.Request) error {
	if err := s.limitHit(w, "invite:i:"+audit.ClientIP(r), 60, time.Hour); err != nil {
		return err
	}
	iv, err := s.lookupInvite(r.Context(), s.pool, chiParam(r, "token"), false)
	if err != nil {
		return err
	}
	ws, err := s.loadWorkspace(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"workspace_name": ws.name, "email": iv.Email, "role": iv.Role})
	return nil
}

func (s *Server) hAcceptInvite(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
		Email       string `json:"email"`
		Client      string `json:"client"`
		DeviceLabel string `json:"device_label"`
		// Timezone is the browser's IANA zone; ignored when unknown so a bad
		// value never blocks sign-up.
		Timezone string `json:"timezone"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if err := s.limitHit(w, "invite:i:"+audit.ClientIP(r), 60, time.Hour); err != nil {
		return err
	}
	client, err := clientKind(in.Client)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(in.DisplayName)
	if name == "" || len([]rune(name)) > 80 {
		return httpx.Invalid("display_name", "display_name must be 1-80 characters")
	}
	if err := s.checkPassword(r.Context(), in.Password); err != nil {
		return err
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return err
	}
	token := chiParam(r, "token")
	var uid uuid.UUID
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		iv, err := s.lookupInvite(r.Context(), tx, token, true)
		if err != nil {
			return err
		}
		if iv.Role == "guest" && !s.Settings(r.Context()).GuestAccounts {
			return errGuestsDisabled
		}
		email := ""
		if iv.Email != nil {
			email = *iv.Email
		} else if email, err = normEmail(in.Email); err != nil {
			return err
		}
		uid = newID()
		if err := createUserTx(r.Context(), tx, uid, email, name, iv.Role, hash, false); err != nil {
			if isUnique(err, "") {
				return httpx.E(409, "EMAIL_TAKEN", "email already registered")
			}
			return err
		}
		if tz := in.Timezone; tz != "" && tz != "Local" {
			if _, lerr := time.LoadLocation(tz); lerr == nil {
				if _, err := tx.Exec(r.Context(), `UPDATE users SET timezone=$2 WHERE id=$1`, uid, tz); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(r.Context(), `UPDATE invites SET use_count=use_count+1 WHERE id=$1`, iv.ID); err != nil {
			return err
		}
		return s.joinDefaultChannels(r.Context(), tx, uid, iv.ChannelIDs, iv.Role == "guest")
	})
	if err != nil {
		return err
	}
	s.audit.Log(r.Context(), audit.Entry{ActorID: uid.String(), Action: "user.register", IP: audit.ClientIP(r), TargetType: "user", TargetID: uid.String()})
	return s.loginSuccess(w, r, uid, client, in.DeviceLabel, 201)
}

func createUserTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, email, name, role, hash string, mustChange bool) error {
	if _, err := tx.Exec(ctx, `INSERT INTO users (id, email, display_name, role, status, must_change_password) VALUES ($1,$2,$3,$4,'active',$5)`,
		id, email, name, role, mustChange); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO identities (id, user_id, provider, subject, password_hash) VALUES ($1,$2,'password',$3,$4)`,
		newID(), id, strings.ToLower(email), hash); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO user_prefs (user_id) VALUES ($1)`, id)
	return err
}

// joinDefaultChannels adds a new account to the default public channels and to
// the invite's channels (only channels, never DMs or groups; checked again
// here although createInvite validated them). A guest joins only the invite's channels.
func (s *Server) joinDefaultChannels(ctx context.Context, tx pgx.Tx, uid uuid.UUID, extra []uuid.UUID, guest bool) error {
	rows, err := tx.Query(ctx, `SELECT id FROM conversations WHERE archived_at IS NULL AND (
		(is_default AND type='public_channel' AND NOT $2) OR (id = ANY($1) AND type IN ('public_channel','private_channel')))`, extra, guest)
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if _, err := addMemberTx(ctx, tx, id, uid, "member"); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) hJoinRequest(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email string `json:"email"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if err := s.limitHit(w, "join:i:"+audit.ClientIP(r), 10, time.Hour); err != nil {
		return err
	}
	email, err := normEmail(in.Email)
	if err != nil {
		w.WriteHeader(202)
		return nil
	}
	st := s.Settings(r.Context())
	dom := email[strings.LastIndex(email, "@")+1:]
	allowed := false
	for _, d := range st.AllowedEmailDomains {
		if strings.EqualFold(d, dom) {
			allowed = true
		}
	}
	if st.JoinByDomain && allowed && s.mailer().Configured() {
		var exists bool
		_ = s.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM users WHERE email=$1)`, email).Scan(&exists)
		var owner uuid.UUID
		if !exists && s.pool.QueryRow(r.Context(), `SELECT id FROM users WHERE role='owner' AND status='active' ORDER BY created_at LIMIT 1`).Scan(&owner) == nil {
			tok := auth.NewToken()
			if _, err := s.pool.Exec(r.Context(), `INSERT INTO invites (id, token_hash, email, role, created_by, expires_at, max_uses)
				VALUES ($1,$2,$3,'member',$4,now()+interval '24 hours',1)`, newID(), auth.HashToken(tok), email, owner); err == nil {
				_ = s.enqueueEmail(r.Context(), email, "Join the workspace",
					"Use this link to create your account (valid for 24 hours):\n\n"+s.cfg.PublicURL+"/invite/"+tok)
			}
		}
	}
	w.WriteHeader(202)
	return nil
}

// ---- two-factor

func (s *Server) hGet2FA(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var enabledAt *time.Time
	_ = s.pool.QueryRow(r.Context(), `SELECT enabled_at FROM user_totp WHERE user_id=$1`, p.UserID).Scan(&enabledAt)
	var remaining int
	_ = s.pool.QueryRow(r.Context(), `SELECT count(*) FROM recovery_codes WHERE user_id=$1 AND used_at IS NULL`, p.UserID).Scan(&remaining)
	req := s.Settings(r.Context()).Require2FA
	httpx.WriteJSON(w, 200, map[string]any{"enabled": enabledAt != nil, "enabled_at": tsp(enabledAt), "recovery_codes_remaining": remaining,
		"required": req == "all" || (req == "admins" && p.IsAdmin())})
	return nil
}

func (s *Server) hSetup2FA(w http.ResponseWriter, r *http.Request, p *Principal) error {
	if p.TOTPEnabled {
		return httpx.E(400, "VALIDATION_FAILED", "two-factor authentication is already enabled")
	}
	secret := auth.NewTOTPSecret()
	enc, err := auth.Encrypt(s.cfg.EncryptionKey, secret)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO user_totp (user_id, secret_encrypted) VALUES ($1,$2)
		ON CONFLICT (user_id) DO UPDATE SET secret_encrypted=$2, enabled_at=NULL, last_used_step=NULL`, p.UserID, enc); err != nil {
		return err
	}
	ws, err := s.loadWorkspace(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"secret": auth.EncodeSecret(secret), "otpauth_uri": auth.OTPAuthURI(ws.name, p.Email, secret)})
	return nil
}

func (s *Server) newRecoveryCodes(ctx context.Context, tx pgx.Tx, uid uuid.UUID) ([]string, error) {
	if _, err := tx.Exec(ctx, `DELETE FROM recovery_codes WHERE user_id=$1`, uid); err != nil {
		return nil, err
	}
	codes := make([]string, 10)
	for i := range codes {
		codes[i] = auth.NewRecoveryCode()
		if _, err := tx.Exec(ctx, `INSERT INTO recovery_codes (user_id, code_hash) VALUES ($1,$2)`, uid, auth.HashToken(codes[i])); err != nil {
			return nil, err
		}
	}
	return codes, nil
}

func (s *Server) hEnable2FA(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct {
		Code string `json:"code"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if p.TOTPEnabled {
		return httpx.E(400, "VALIDATION_FAILED", "two-factor authentication is already enabled")
	}
	if err := s.limitHit(w, "2fa:"+p.UserID.String(), 10, 15*time.Minute); err != nil {
		return err
	}
	ok, err := s.verifyUserTOTP(r.Context(), p.UserID, in.Code)
	if err != nil {
		return err
	}
	if !ok {
		return httpx.E(401, "TOTP_INVALID", "invalid verification code")
	}
	var codes []string
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE user_totp SET enabled_at=now() WHERE user_id=$1`, p.UserID); err != nil {
			return err
		}
		codes, err = s.newRecoveryCodes(r.Context(), tx, p.UserID)
		return err
	})
	if err != nil {
		return err
	}
	_, _ = s.revokeSessions(r.Context(), p.UserID, &p.SessionID)
	s.auditReq(r, p, "auth.2fa_enable", "user", p.UserID.String(), "ok", nil)
	httpx.WriteJSON(w, 200, map[string]any{"recovery_codes": codes})
	return nil
}

func (s *Server) reauth(w http.ResponseWriter, r *http.Request, p *Principal, password, code string) error {
	if err := s.limitHit(w, "2fa:"+p.UserID.String(), 10, 15*time.Minute); err != nil {
		return err
	}
	h, err := s.passwordHash(r.Context(), p.UserID)
	if err != nil || !auth.VerifyPassword(password, h) {
		return httpx.E(401, "INVALID_CREDENTIALS", "password is incorrect")
	}
	ok, err := s.verifyUserTOTP(r.Context(), p.UserID, code)
	if err != nil {
		return err
	}
	if !ok {
		return httpx.E(401, "TOTP_INVALID", "invalid verification code")
	}
	return nil
}

func (s *Server) hDisable2FA(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct{ Password, Code string }
	var raw struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := s.decode(w, r, &raw); err != nil {
		return err
	}
	in.Password, in.Code = raw.Password, raw.Code
	req := s.Settings(r.Context()).Require2FA
	if req == "all" || (req == "admins" && p.IsAdmin()) {
		return httpx.ErrForbidden
	}
	if err := s.reauth(w, r, p, in.Password, in.Code); err != nil {
		return err
	}
	err := s.tx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `DELETE FROM user_totp WHERE user_id=$1`, p.UserID); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `DELETE FROM recovery_codes WHERE user_id=$1`, p.UserID)
		return err
	})
	if err != nil {
		return err
	}
	s.auditReq(r, p, "auth.2fa_disable", "user", p.UserID.String(), "ok", nil)
	w.WriteHeader(204)
	return nil
}

func (s *Server) hRecoveryCodes(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if err := s.reauth(w, r, p, in.Password, in.Code); err != nil {
		return err
	}
	var codes []string
	err := s.tx(r.Context(), func(tx pgx.Tx) (err error) {
		codes, err = s.newRecoveryCodes(r.Context(), tx, p.UserID)
		return err
	})
	if err != nil {
		return err
	}
	s.auditReq(r, p, "auth.recovery_codes_regenerate", "user", p.UserID.String(), "ok", nil)
	httpx.WriteJSON(w, 200, map[string]any{"recovery_codes": codes})
	return nil
}

var _ = json.Marshal
