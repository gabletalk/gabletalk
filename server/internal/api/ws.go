package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"server/internal/buildinfo"
	"server/internal/httpx"
	"server/internal/realtime"
)

const (
	pingIntervalS   = 25
	maxSubs         = 500
	wsReadLimit     = 8 << 10
	protocolVersion = 1
)

type clientFrame struct {
	Type string          `json:"type"`
	ID   string          `json:"id"`
	Data json.RawMessage `json:"data"`
}

func (s *Server) publishPresence(userID, status string) {
	s.publishPresenceFrame(userID, status)
}

func (s *Server) publishPresenceNow(userID string) {
	s.publishPresenceFrame(userID, s.hub.Status(userID))
}

func (s *Server) publishPresenceFrame(userID, status string) {
	uid, err := uuid.Parse(userID)
	if err != nil {
		return
	}
	s.hub.SendToPresenceSubscribers(userID, realtime.Encode("presence", s.presenceData(context.Background(), uid, status)))
}

// canReadConv is CanRead for a user id (no admin exception): members, plus
// everyone but guests and bots for public channels.
func (s *Server) canReadConv(ctx context.Context, convID, uid uuid.UUID) (publicChannel, member, ok bool) {
	var typ, role, kind string
	err := s.pool.QueryRow(ctx, `SELECT c.type, EXISTS (SELECT 1 FROM conversation_members m WHERE m.conversation_id=c.id AND m.user_id=$2 AND m.left_at IS NULL),
		u.role, u.kind
		FROM conversations c, users u WHERE c.id=$1 AND u.id=$2`, convID, uid).Scan(&typ, &member, &role, &kind)
	if err != nil {
		return false, false, false
	}
	publicChannel = typ == "public_channel"
	return publicChannel, member, member || (publicChannel && role != "guest" && kind != "bot")
}

func (s *Server) hWS(w http.ResponseWriter, r *http.Request) {
	rid := requestID(r)
	fail := func(e *httpx.Error) { httpx.WriteError(w, e, rid) }
	p, err := s.authenticate(r)
	if err != nil {
		var he *httpx.Error
		if errors.As(err, &he) {
			fail(he)
		} else {
			fail(httpx.ErrInternal)
		}
		return
	}
	if p.Bot { // a bot sees over the WebSocket what these scopes show it over REST
		for _, sc := range botWSScopes {
			if !p.Scopes[sc] {
				fail(httpx.E(403, "SCOPE_REQUIRED", "this token lacks the scope this endpoint needs").With("scope", sc))
				return
			}
		}
	}
	if p.FromCookie {
		o := r.Header.Get("Origin")
		if o == "" || !s.originAllowed(o) {
			fail(httpx.E(403, "CSRF_INVALID", "origin not allowed"))
			return
		}
	}
	if p.MustChangePassword {
		fail(httpx.E(403, "PASSWORD_CHANGE_REQUIRED", "password change required"))
		return
	}
	if req := s.Settings(r.Context()).Require2FA; !p.TOTPEnabled && (req == "all" || (req == "admins" && p.IsAdmin())) {
		fail(httpx.E(403, "TWO_FACTOR_ENROLL_REQUIRED", "two-factor authentication must be enabled"))
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}) // origin checked above
	if err != nil {
		return
	}
	ws.SetReadLimit(wsReadLimit)
	uid := p.UserID.String()
	conn := realtime.NewConn(uid, func(code int, reason string) {
		go func() { _ = ws.Close(websocket.StatusCode(code), reason) }()
	})
	conn.SessionID = p.SessionID.String()
	if p.Bot {
		conn.SessionID = botTokenSession(p.BotTokenID) // closed when the token is revoked
	}
	conn.Client = p.Client
	conn.MembersOnly = p.IsGuest() || p.Bot
	var away bool
	_ = s.pool.QueryRow(r.Context(), `SELECT away_manual FROM user_prefs WHERE user_id=$1`, p.UserID).Scan(&away)
	conn.Enqueue(realtime.Encode("hello", map[string]any{"connection_id": conn.ID, "user_id": uid, "server_time": ts(time.Now()),
		"ping_interval_s": pingIntervalS, "protocol_version": protocolVersion, "server_version": buildinfo.Version}))
	s.hub.Add(conn, away)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.hub.Remove(conn)
		_ = ws.CloseNow()
	}()
	go func() { // writer
		for {
			select {
			case <-ctx.Done():
				return
			case b := <-conn.Send:
				wctx, wc := context.WithTimeout(ctx, 10*time.Second)
				err := ws.Write(wctx, websocket.MessageText, b)
				wc()
				if err != nil {
					_ = ws.CloseNow()
					return
				}
			}
		}
	}()
	for {
		rctx, rc := context.WithTimeout(ctx, 2*pingIntervalS*time.Second)
		typ, data, err := ws.Read(rctx)
		rc()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				_ = ws.Close(websocket.StatusCode(realtime.CloseHeartbeat), "heartbeat timeout")
			}
			return
		}
		if typ != websocket.MessageText {
			_ = ws.Close(websocket.StatusUnsupportedData, "text frames only")
			return
		}
		var f clientFrame
		if json.Unmarshal(data, &f) != nil || f.Type == "" {
			_ = ws.Close(websocket.StatusUnsupportedData, "invalid frame")
			return
		}
		s.handleClientFrame(ctx, conn, p, f)
	}
}

func replyFrame(typ, id string, data any) []byte {
	b, _ := json.Marshal(realtime.Frame{Type: typ, ID: id, Data: data})
	return b
}

func (s *Server) handleClientFrame(ctx context.Context, c *realtime.Conn, p *Principal, f clientFrame) {
	switch f.Type {
	case "ping":
		var d struct {
			Active bool `json:"active"`
		}
		_ = json.Unmarshal(f.Data, &d)
		if d.Active {
			c.Touch()
			s.hub.Refresh(c.UserID)
		}
		c.Enqueue(replyFrame("pong", f.ID, map[string]any{"server_time": ts(time.Now())}))
	case "subscribe", "unsubscribe":
		s.handleSubscribe(ctx, c, p, f)
	case "typing":
		if p.Bot && !p.Scopes["messages:write"] {
			c.Enqueue(replyFrame("error", f.ID, map[string]any{"code": "SCOPE_REQUIRED", "message": "typing needs messages:write", "details": map[string]any{"scope": "messages:write"}}))
			return
		}
		var d struct {
			ConversationID uuid.UUID  `json:"conversation_id"`
			ThreadRootID   *uuid.UUID `json:"thread_root_id"`
		}
		if json.Unmarshal(f.Data, &d) != nil {
			return
		}
		_, member, ok := s.canReadConv(ctx, d.ConversationID, p.UserID)
		if !ok || !member {
			return
		}
		// the thread must be one of this conversation's: a thread elsewhere would reach
		// that thread's subscribers through this conversation's member check
		var archived, rootOK bool
		if s.pool.QueryRow(ctx, `SELECT c.archived_at IS NOT NULL, $2::uuid IS NULL OR EXISTS (SELECT 1 FROM messages m WHERE m.id=$2 AND m.stream_id=c.id)
			FROM conversations c WHERE c.id=$1`, d.ConversationID, d.ThreadRootID).Scan(&archived, &rootOK) != nil || archived || !rootOK {
			return
		}
		data := map[string]any{"conversation_id": d.ConversationID, "thread_root_id": d.ThreadRootID, "user_id": p.UserID, "expires_in_ms": 5000}
		frame := realtime.Encode("typing", data)
		thread := ""
		if d.ThreadRootID != nil {
			thread = d.ThreadRootID.String()
		}
		var others []string
		if thread == "" {
			for _, id := range s.memberIDs(ctx, d.ConversationID) {
				if id != c.UserID {
					others = append(others, id)
				}
			}
		}
		s.push(ctx, d.ConversationID, others, thread, frame)
	default:
		c.Enqueue(replyFrame("error", f.ID, map[string]any{"code": "VALIDATION_FAILED", "message": "unknown frame type"}))
	}
}

func (s *Server) handleSubscribe(ctx context.Context, c *realtime.Conn, p *Principal, f clientFrame) {
	add := f.Type == "subscribe"
	var d struct {
		ConversationIDs []uuid.UUID `json:"conversation_ids"`
		ThreadIDs       []uuid.UUID `json:"thread_ids"`
		PresenceIDs     []uuid.UUID `json:"presence_user_ids"`
	}
	if json.Unmarshal(f.Data, &d) != nil {
		c.Enqueue(replyFrame("error", f.ID, map[string]any{"code": "VALIDATION_FAILED", "message": "invalid subscribe data"}))
		return
	}
	if add && c.SubCount()+len(d.ConversationIDs)+len(d.ThreadIDs)+len(d.PresenceIDs) > maxSubs {
		c.Enqueue(replyFrame("error", f.ID, map[string]any{"code": "VALIDATION_FAILED", "message": "too many subscriptions"}))
		return
	}
	rejected := []map[string]any{}
	var okConv, okThr []string
	for _, id := range d.ConversationIDs {
		if !add {
			okConv = append(okConv, id.String())
			continue
		}
		// bots only see the conversations they are members of
		if _, member, ok := s.canReadConv(ctx, id, p.UserID); ok && (member || !p.Bot) {
			okConv = append(okConv, id.String())
		} else {
			rejected = append(rejected, map[string]any{"id": id, "code": "NOT_FOUND"})
		}
	}
	for _, id := range d.ThreadIDs {
		if !add {
			okThr = append(okThr, id.String())
			continue
		}
		var conv uuid.UUID
		if err := s.pool.QueryRow(ctx, `SELECT conversation_id FROM messages WHERE id=$1 AND stream_id=conversation_id`, id).Scan(&conv); err != nil {
			rejected = append(rejected, map[string]any{"id": id, "code": "NOT_FOUND"})
			continue
		}
		if _, member, ok := s.canReadConv(ctx, conv, p.UserID); ok && (member || !p.Bot) {
			okThr = append(okThr, id.String())
		} else {
			rejected = append(rejected, map[string]any{"id": id, "code": "NOT_FOUND"})
		}
	}
	var pres []string
	presIDs := d.PresenceIDs
	if add && p.Bot && !p.Scopes["users:read"] { // as GET /presence
		for _, id := range presIDs {
			rejected = append(rejected, map[string]any{"id": id, "code": "SCOPE_REQUIRED"})
		}
		presIDs = nil
	} else if add {
		presIDs = s.visibleUsers(ctx, p, d.PresenceIDs)
	}
	for _, id := range presIDs {
		pres = append(pres, id.String())
	}
	s.hub.SubscribeConv(c, okConv, add)
	s.hub.SubscribeThread(c, okThr, add)
	s.hub.SubscribePresence(c, pres, add)
	key := "subscribed"
	if !add {
		key = "unsubscribed"
	}
	c.Enqueue(replyFrame("ack", f.ID, map[string]any{key: map[string]any{"conversation_ids": nz(okConv), "thread_ids": nz(okThr), "presence_user_ids": nz(pres)},
		"rejected": rejected}))
	if add {
		for _, id := range pres { // initial snapshot for newly watched users
			if uid, err := uuid.Parse(id); err == nil {
				c.Enqueue(realtime.Encode("presence", s.presenceData(ctx, uid, s.hub.Status(id))))
			}
		}
	}
}

func nz(a []string) []string {
	if a == nil {
		return []string{}
	}
	return a
}
