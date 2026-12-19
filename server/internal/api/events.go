package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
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

// Outbound events.
//
// A subscription belongs to a bot. When something happens in a conversation the bot is a
// member of, one event_deliveries row and one `event_delivery` job are written per matching
// subscription. The job carries ids only; the body is built when it is sent, after checking
// again that the bot is still a member, so nothing is sent from a conversation it has left.
// Each POST is signed: X-Signature = v1=hex(HMAC-SHA256(secret, "v1:<timestamp>:<body>")).

var eventTypes = []string{"message.created", "message.updated", "message.deleted", "reaction.added", "reaction.removed",
	"member.joined", "member.left", "mention"}

const (
	maxSubscriptionsPerBot = 5
	// deliveryMaxAttempts matches the jobs table default (max_attempts = 10): after the last
	// failure the delivery is marked failed and the job goes to the dead-letter list.
	deliveryMaxAttempts = 10
	eventSecretPrefix   = "whsec_"
)

// botEvent is something that happened in a conversation.
type botEvent struct {
	Type      string
	ConvID    uuid.UUID
	MessageID *uuid.UUID
	ActorID   *uuid.UUID  // who caused it; a bot never gets events it caused itself
	UserID    *uuid.UUID  // member events: who joined or left; reactions: who reacted
	Emoji     string      // reactions
	Mentioned []uuid.UUID // mention: users @-mentioned by name
}

// deliveryJob is the `event_delivery` job payload: ids only, never message text.
type deliveryJob struct {
	DeliveryID uuid.UUID  `json:"delivery_id"`
	EventID    uuid.UUID  `json:"event_id"`
	Type       string     `json:"type"`
	At         time.Time  `json:"at"`
	ConvID     *uuid.UUID `json:"conversation_id,omitempty"`
	MessageID  *uuid.UUID `json:"message_id,omitempty"`
	UserID     *uuid.UUID `json:"user_id,omitempty"`
	ActorID    *uuid.UUID `json:"actor_id,omitempty"`
	Emoji      string     `json:"emoji,omitempty"`
}

func (s *Server) eventKey() []byte { return auth.Derive(s.cfg.EncryptionKey, "event-subscription-secret") }

// eventSubsExist answers from memory whether any enabled subscription exists, so the send
// path costs nothing while no bot subscribes. The count is reloaded after every change.
func (s *Server) eventSubsExist(ctx context.Context) bool {
	n := s.eventSubs.Load()
	if n < 0 {
		var c int64
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM event_subscriptions WHERE disabled_at IS NULL`).Scan(&c); err != nil {
			return true // unknown: look it up per event
		}
		s.eventSubs.Store(c)
		n = c
	}
	return n > 0
}

func (s *Server) eventSubsChanged() { s.eventSubs.Store(-1) }

// emitBotEvent queues deliveries for every enabled subscription of an active bot that is a
// member of the conversation and wants this event type. Best effort, after commit.
func (s *Server) emitBotEvent(ctx context.Context, ev botEvent) {
	ctx = context.WithoutCancel(ctx)
	if !s.eventSubsExist(ctx) {
		return
	}
	var mentioned []uuid.UUID
	if ev.Type == "mention" {
		if len(ev.Mentioned) == 0 {
			return
		}
		mentioned = ev.Mentioned
	}
	rows, err := s.pool.Query(ctx, `SELECT s.id, s.bot_id FROM event_subscriptions s
		JOIN users u ON u.id = s.bot_id AND u.status = 'active'
		JOIN conversation_members m ON m.user_id = s.bot_id AND m.conversation_id = $1 AND m.left_at IS NULL
		WHERE s.disabled_at IS NULL AND $2 = ANY(s.event_types) AND ($3::uuid[] IS NULL OR s.bot_id = ANY($3))`,
		ev.ConvID, ev.Type, mentioned)
	if err != nil {
		slog.Warn("event subscriptions lookup failed", "err", err)
		return
	}
	type target struct{ sub, bot uuid.UUID }
	var targets []target
	for rows.Next() {
		var t target
		if rows.Scan(&t.sub, &t.bot) == nil && (ev.ActorID == nil || *ev.ActorID != t.bot) {
			targets = append(targets, t)
		}
	}
	rows.Close()
	if len(targets) == 0 {
		return
	}
	eventID, at := newID(), time.Now().UTC()
	conv := ev.ConvID
	for _, t := range targets {
		did := newID()
		if _, err := s.pool.Exec(ctx, `INSERT INTO event_deliveries (id, subscription_id, event_id, event_type) VALUES ($1,$2,$3,$4)`,
			did, t.sub, eventID, ev.Type); err != nil {
			slog.Warn("event delivery insert failed", "err", err)
			continue
		}
		job := deliveryJob{DeliveryID: did, EventID: eventID, Type: ev.Type, At: at, ConvID: &conv, MessageID: ev.MessageID,
			UserID: ev.UserID, ActorID: ev.ActorID, Emoji: ev.Emoji}
		if err := s.jobs.Enqueue(ctx, "event_delivery", job); err != nil {
			slog.Warn("event delivery enqueue failed", "err", err)
		}
	}
}

// emitMessageEvents sends message.created and, to bots mentioned by name, mention.
func (s *Server) emitMessageEvents(ctx context.Context, m *msgRow, mentioned []uuid.UUID) {
	id := m.ID
	ev := botEvent{Type: "message.created", ConvID: m.ConversationID, MessageID: &id, ActorID: m.SenderID}
	s.emitBotEvent(ctx, ev)
	ev.Type, ev.Mentioned = "mention", mentioned
	s.emitBotEvent(ctx, ev)
}

// ---- delivery

type subRow struct {
	ID, BotID   uuid.UUID
	URL         string
	SecretEnc   []byte
	Disabled    *time.Time
	BotStatus   string
	DeliveryOK  bool
	DeliveryTry int
}

// eventBody builds the JSON body; a permanent error code means "do not retry".
func (s *Server) eventBody(ctx context.Context, botID uuid.UUID, j deliveryJob) ([]byte, string, error) {
	data := map[string]any{}
	if j.ConvID != nil {
		var typ string
		err := s.pool.QueryRow(ctx, `SELECT c.type FROM conversations c JOIN conversation_members m ON m.conversation_id = c.id
			WHERE c.id = $1 AND m.user_id = $2 AND m.left_at IS NULL`, *j.ConvID, botID).Scan(&typ)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, "NOT_A_MEMBER", nil // left since: send nothing from that conversation
		}
		if err != nil {
			return nil, "", err
		}
		data["conversation"] = map[string]any{"id": *j.ConvID, "type": typ}
	}
	switch j.Type {
	case "message.created", "message.updated", "message.deleted", "mention":
		m, err := s.getMessage(ctx, s.pool, *j.MessageID)
		if err != nil {
			var he *httpx.Error
			if errors.As(err, &he) && he.Status == 404 {
				return nil, "MESSAGE_GONE", nil
			}
			return nil, "", err
		}
		mj, err := s.hydrateOne(ctx, botID, m)
		if err != nil {
			return nil, "", err
		}
		data["message"] = mj
	case "reaction.added", "reaction.removed":
		data["message_id"], data["user_id"], data["emoji"] = j.MessageID, j.UserID, j.Emoji
	case "member.joined", "member.left":
		data["user_id"] = j.UserID
	}
	b, err := json.Marshal(map[string]any{"id": j.EventID, "type": j.Type, "created_at": ts(j.At), "bot_id": botID, "data": data})
	return b, "", err
}

// signEvent returns the X-Signature value for a body sent at unix time t.
func signEvent(secret string, t int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v1:" + strconv.FormatInt(t, 10) + ":"))
	mac.Write(body)
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

var eventClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// postSigned POSTs a signed body; it returns the status code (0 when no response), an
// error code for the delivery record ("" on 2xx) and up to 64 KiB of the response body.
func postSigned(ctx context.Context, target, secret string, body []byte, eventID uuid.UUID, typ string, timeout time.Duration) (int, string, []byte) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return 0, "INVALID_URL", nil
	}
	t := time.Now().Unix()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Event-Id", eventID.String())
	req.Header.Set("X-Event-Type", typ)
	req.Header.Set("X-Signature-Timestamp", strconv.FormatInt(t, 10))
	req.Header.Set("X-Signature", signEvent(secret, t, body))
	res, err := eventClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, "TIMEOUT", nil
		}
		return 0, "CONNECTION_FAILED", nil
	}
	rb, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	_ = res.Body.Close()
	if err != nil && ctx.Err() != nil {
		return res.StatusCode, "TIMEOUT", nil
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return res.StatusCode, "", rb
	}
	return res.StatusCode, "HTTP_" + strconv.Itoa(res.StatusCode), nil
}

func (s *Server) loadDeliverySub(ctx context.Context, deliveryID uuid.UUID) (*subRow, error) {
	var r subRow
	var state string
	err := s.pool.QueryRow(ctx, `SELECT s.id, s.bot_id, s.url, s.secret_enc, s.disabled_at, u.status, d.state, d.attempts
		FROM event_deliveries d JOIN event_subscriptions s ON s.id = d.subscription_id JOIN users u ON u.id = s.bot_id
		WHERE d.id = $1`, deliveryID).Scan(&r.ID, &r.BotID, &r.URL, &r.SecretEnc, &r.Disabled, &r.BotStatus, &state, &r.DeliveryTry)
	if err != nil {
		return nil, err
	}
	r.DeliveryOK = state == "delivered"
	return &r, nil
}

func (s *Server) finishDelivery(ctx context.Context, id uuid.UUID, state string, status int, code string) {
	var sc *int
	if status > 0 {
		sc = &status
	}
	var ec *string
	if code != "" {
		ec = &code
	}
	_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE event_deliveries SET state=$2, last_status_code=$3, last_error=$4,
		finished_at = CASE WHEN $2 = 'pending' THEN NULL ELSE now() END WHERE id=$1`, id, state, sc, ec)
}

// deliverEventJob is the `event_delivery` job handler. Returning an error makes the queue
// retry with backoff; permanent problems finish the delivery and return nil.
func (s *Server) deliverEventJob(ctx context.Context, payload json.RawMessage) error {
	var j deliveryJob
	if err := json.Unmarshal(payload, &j); err != nil || j.DeliveryID == uuid.Nil {
		return nil
	}
	sub, err := s.loadDeliverySub(ctx, j.DeliveryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // subscription deleted
	}
	if err != nil {
		return err
	}
	if sub.DeliveryOK {
		return nil
	}
	if sub.Disabled != nil || sub.BotStatus != "active" {
		s.finishDelivery(ctx, j.DeliveryID, "failed", 0, "SUBSCRIPTION_DISABLED")
		return nil
	}
	body, perm, err := s.eventBody(ctx, sub.BotID, j)
	if err != nil {
		return err
	}
	if perm != "" {
		s.finishDelivery(ctx, j.DeliveryID, "failed", 0, perm)
		return nil
	}
	secret, err := auth.Decrypt(s.eventKey(), sub.SecretEnc)
	if err != nil {
		s.finishDelivery(ctx, j.DeliveryID, "failed", 0, "SECRET_UNREADABLE")
		return nil
	}
	status, code, _ := postSigned(ctx, sub.URL, string(secret), body, j.EventID, j.Type, 10*time.Second)
	var attempts int
	_ = s.pool.QueryRow(ctx, `UPDATE event_deliveries SET attempts = attempts + 1 WHERE id=$1 RETURNING attempts`, j.DeliveryID).Scan(&attempts)
	if code == "" {
		s.finishDelivery(ctx, j.DeliveryID, "delivered", status, "")
		return nil
	}
	state := "pending"
	if attempts >= deliveryMaxAttempts {
		state = "failed"
	}
	s.finishDelivery(ctx, j.DeliveryID, state, status, code)
	return fmt.Errorf("event delivery: %s", code) // never the URL: it may carry a token
}

// ---- admin management (/admin/event-subscriptions)

type eventSub struct {
	ID, BotID   uuid.UUID
	URL         string
	Types       []string
	CreatedBy   *uuid.UUID
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Disabled    *time.Time
	LastState   *string
	LastAt      *time.Time
	LastError   *string
	FailedCount int
}

const eventSubCols = `s.id, s.bot_id, s.url, s.event_types, s.created_by, s.created_at, s.updated_at, s.disabled_at,
	(SELECT d.state FROM event_deliveries d WHERE d.subscription_id = s.id ORDER BY d.created_at DESC, d.id DESC LIMIT 1),
	(SELECT d.created_at FROM event_deliveries d WHERE d.subscription_id = s.id ORDER BY d.created_at DESC, d.id DESC LIMIT 1),
	(SELECT d.last_error FROM event_deliveries d WHERE d.subscription_id = s.id ORDER BY d.created_at DESC, d.id DESC LIMIT 1),
	(SELECT count(*) FROM event_deliveries d WHERE d.subscription_id = s.id AND d.state = 'failed' AND d.created_at > now() - interval '24 hours')`

func (e *eventSub) dest() []any {
	return []any{&e.ID, &e.BotID, &e.URL, &e.Types, &e.CreatedBy, &e.CreatedAt, &e.UpdatedAt, &e.Disabled, &e.LastState, &e.LastAt, &e.LastError, &e.FailedCount}
}

func (e *eventSub) json() map[string]any {
	var last any
	if e.LastAt != nil {
		last = map[string]any{"state": e.LastState, "at": tsp(e.LastAt), "error": e.LastError}
	}
	return map[string]any{"id": e.ID, "bot_id": e.BotID, "url": e.URL, "event_types": e.Types, "enabled": e.Disabled == nil,
		"created_by": e.CreatedBy, "created_at": ts(e.CreatedAt), "updated_at": ts(e.UpdatedAt), "last_delivery": last,
		"failed_last_24h": e.FailedCount}
}

func (s *Server) getEventSub(ctx context.Context, id uuid.UUID) (*eventSub, error) {
	var e eventSub
	err := s.pool.QueryRow(ctx, `SELECT `+eventSubCols+` FROM event_subscriptions s WHERE s.id=$1`, id).Scan(e.dest()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	return &e, err
}

func validEventURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(raw) > 2000 || u.User != nil {
		return "", httpx.Invalid("url", "url must be an http or https URL without credentials, at most 2000 characters")
	}
	return raw, nil
}

func validEventTypes(in []string) ([]string, error) {
	out := []string{}
	for _, t := range in {
		if !slices.Contains(eventTypes, t) {
			return nil, httpx.Invalid("event_types", "unknown event type: "+t)
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, httpx.Invalid("event_types", "choose at least one event type")
	}
	slices.Sort(out)
	return out, nil
}

func (s *Server) newEventSecret() (string, []byte, error) {
	secret := eventSecretPrefix + auth.NewToken()
	enc, err := auth.Encrypt(s.eventKey(), []byte(secret))
	return secret, enc, err
}

func (s *Server) hAdminListEventSubs(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	args := []any{}
	where := "true"
	if v := r.URL.Query().Get("bot_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return httpx.Invalid("bot_id", "bot_id must be a UUID")
		}
		args, where = append(args, id), "s.bot_id = $1"
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+eventSubCols+` FROM event_subscriptions s WHERE `+where+` ORDER BY s.created_at, s.id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var e eventSub
		if err := rows.Scan(e.dest()...); err != nil {
			return err
		}
		items = append(items, e.json())
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": items, "event_types": eventTypes})
	return rows.Err()
}

func (s *Server) hAdminCreateEventSub(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct {
		BotID      uuid.UUID `json:"bot_id"`
		URL        string    `json:"url"`
		EventTypes []string  `json:"event_types"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	u, err := validEventURL(in.URL)
	if err != nil {
		return err
	}
	types, err := validEventTypes(in.EventTypes)
	if err != nil {
		return err
	}
	var status string
	var n int
	err = s.pool.QueryRow(r.Context(), `SELECT u.status, (SELECT count(*) FROM event_subscriptions e WHERE e.bot_id = b.user_id)
		FROM bots b JOIN users u ON u.id = b.user_id WHERE b.user_id = $1`, in.BotID).Scan(&status, &n)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.Invalid("bot_id", "no such bot")
	}
	if err != nil {
		return err
	}
	if status != "active" {
		return httpx.E(409, "BOT_DEACTIVATED", "reactivate the bot first")
	}
	if n >= maxSubscriptionsPerBot {
		return httpx.E(409, "LIMIT_REACHED", "a bot can have at most 5 event subscriptions")
	}
	secret, enc, err := s.newEventSecret()
	if err != nil {
		return err
	}
	id := newID()
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO event_subscriptions (id, bot_id, url, event_types, secret_enc, created_by) VALUES ($1,$2,$3,$4,$5,$6)`,
		id, in.BotID, u, types, enc, p.UserID); err != nil {
		return err
	}
	s.eventSubsChanged()
	// the URL can carry a token of the receiving system: not in the audit log
	s.auditReq(r, p, "event_subscription.create", "event_subscription", id.String(), "ok", map[string]any{"bot_id": in.BotID, "event_types": types})
	e, err := s.getEventSub(r.Context(), id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, map[string]any{"subscription": e.json(), "secret": secret})
	return nil
}

func (s *Server) hAdminPatchEventSub(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	e, err := s.getEventSub(r.Context(), id)
	if err != nil {
		return err
	}
	var in struct {
		URL        *string  `json:"url"`
		EventTypes []string `json:"event_types"`
		Enabled    *bool    `json:"enabled"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	changed := []string{}
	if in.URL != nil {
		u, err := validEventURL(*in.URL)
		if err != nil {
			return err
		}
		e.URL, changed = u, append(changed, "url")
	}
	if in.EventTypes != nil {
		t, err := validEventTypes(in.EventTypes)
		if err != nil {
			return err
		}
		e.Types, changed = t, append(changed, "event_types")
	}
	disabled := e.Disabled != nil
	if in.Enabled != nil {
		if *in.Enabled && !s.botActive(r.Context(), e.BotID) {
			return httpx.E(409, "BOT_DEACTIVATED", "reactivate the bot first")
		}
		disabled, changed = !*in.Enabled, append(changed, "enabled")
	}
	if _, err := s.pool.Exec(r.Context(), `UPDATE event_subscriptions SET url=$2, event_types=$3, updated_at=now(),
		disabled_at = CASE WHEN $4 THEN COALESCE(disabled_at, now()) ELSE NULL END WHERE id=$1`, id, e.URL, e.Types, disabled); err != nil {
		return err
	}
	s.eventSubsChanged()
	if len(changed) > 0 {
		s.auditReq(r, p, "event_subscription.update", "event_subscription", id.String(), "ok", map[string]any{"fields": changed, "enabled": !disabled})
	}
	e, err = s.getEventSub(r.Context(), id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"subscription": e.json()})
	return nil
}

func (s *Server) botActive(ctx context.Context, id uuid.UUID) bool {
	var st string
	_ = s.pool.QueryRow(ctx, `SELECT status FROM users WHERE id=$1 AND kind='bot'`, id).Scan(&st)
	return st == "active"
}

func (s *Server) hAdminDeleteEventSub(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(r.Context(), `DELETE FROM event_subscriptions WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return httpx.ErrNotFound
	}
	s.eventSubsChanged()
	s.auditReq(r, p, "event_subscription.delete", "event_subscription", id.String(), "ok", nil)
	w.WriteHeader(204)
	return nil
}

func (s *Server) hAdminRotateEventSecret(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	secret, enc, err := s.newEventSecret()
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(r.Context(), `UPDATE event_subscriptions SET secret_enc=$2, updated_at=now() WHERE id=$1`, id, enc)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return httpx.ErrNotFound
	}
	s.auditReq(r, p, "event_subscription.rotate_secret", "event_subscription", id.String(), "ok", nil)
	httpx.WriteJSON(w, 200, map[string]any{"secret": secret})
	return nil
}

// hAdminPingEventSub sends a `ping` event at once and reports what the receiver answered.
func (s *Server) hAdminPingEventSub(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	if err := s.limitHit(w, "ping:"+p.UserID.String(), 20, time.Minute); err != nil {
		return err
	}
	var botID uuid.UUID
	var target string
	var enc []byte
	err = s.pool.QueryRow(r.Context(), `SELECT bot_id, url, secret_enc FROM event_subscriptions WHERE id=$1`, id).Scan(&botID, &target, &enc)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrNotFound
	}
	if err != nil {
		return err
	}
	secret, err := auth.Decrypt(s.eventKey(), enc)
	if err != nil {
		return err
	}
	j := deliveryJob{DeliveryID: newID(), EventID: newID(), Type: "ping", At: time.Now().UTC()}
	body, _, err := s.eventBody(r.Context(), botID, j)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO event_deliveries (id, subscription_id, event_id, event_type) VALUES ($1,$2,$3,'ping')`,
		j.DeliveryID, id, j.EventID); err != nil {
		return err
	}
	status, code, _ := postSigned(r.Context(), target, string(secret), body, j.EventID, "ping", 5*time.Second)
	_, _ = s.pool.Exec(r.Context(), `UPDATE event_deliveries SET attempts = 1 WHERE id=$1`, j.DeliveryID)
	state := "delivered"
	if code != "" {
		state = "failed"
	}
	s.finishDelivery(r.Context(), j.DeliveryID, state, status, code)
	var sc, ec any
	if status > 0 {
		sc = status
	}
	if code != "" {
		ec = code
	}
	httpx.WriteJSON(w, 200, map[string]any{"delivered": code == "", "status_code": sc, "error": ec, "event_id": j.EventID})
	return nil
}

func (s *Server) hAdminEventDeliveries(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.getEventSub(r.Context(), id); err != nil {
		return err
	}
	limit, err := queryLimit(r, 50, 100)
	if err != nil {
		return err
	}
	args := []any{id}
	where := "subscription_id = $1"
	if c := r.URL.Query().Get("cursor"); c != "" {
		var cc struct {
			T time.Time `json:"t"`
			I string    `json:"i"`
		}
		if err := decCursor(c, &cc); err != nil {
			return err
		}
		args = append(args, cc.T, cc.I)
		where += " AND (created_at, id::text) < ($2, $3)"
	}
	if st := r.URL.Query().Get("state"); st != "" {
		if st != "pending" && st != "delivered" && st != "failed" {
			return httpx.Invalid("state", "state must be pending, delivered or failed")
		}
		args = append(args, st)
		where += " AND state = $" + itoa(len(args))
	}
	args = append(args, limit+1)
	rows, err := s.pool.Query(r.Context(), `SELECT id, event_id, event_type, state, attempts, last_status_code, last_error, created_at, finished_at
		FROM event_deliveries WHERE `+where+` ORDER BY created_at DESC, id::text DESC LIMIT $`+itoa(len(args)), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	var last struct {
		t time.Time
		i string
	}
	for rows.Next() {
		var did, eid uuid.UUID
		var typ, state string
		var attempts int
		var sc *int
		var le *string
		var created time.Time
		var fin *time.Time
		if err := rows.Scan(&did, &eid, &typ, &state, &attempts, &sc, &le, &created, &fin); err != nil {
			return err
		}
		if len(items) < limit {
			last.t, last.i = created, did.String()
		}
		items = append(items, map[string]any{"id": did, "event_id": eid, "event_type": typ, "state": state, "attempts": attempts,
			"last_status_code": sc, "last_error": le, "created_at": ts(created), "finished_at": tsp(fin)})
	}
	more := len(items) > limit
	var next *string
	if more {
		items = items[:limit]
		c := encCursor(map[string]any{"t": last.t, "i": last.i})
		next = &c
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

func init() {
	botDeactivateHooks = append(botDeactivateHooks, func(s *Server, ctx context.Context, botID uuid.UUID) error {
		_, err := s.pool.Exec(ctx, `UPDATE event_subscriptions SET disabled_at = now(), updated_at = now() WHERE bot_id=$1 AND disabled_at IS NULL`, botID)
		s.eventSubsChanged()
		return err
	})
}
