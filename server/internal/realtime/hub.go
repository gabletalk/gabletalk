// Package realtime is the in-process WebSocket routing table and presence tracker.
//
// Design notes: the per-connection bounded send queue with disconnect on
// overflow, the "connected -> syncing -> ready" client model and the rule that
// realtime events are best-effort while correctness comes from incremental
// sync are shared with the client SDKs.
package realtime

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/google/uuid"
)

// WebSocket close codes sent by the server.
const (
	CloseSlowConsumer = 4429
	CloseHeartbeat    = 4408
	CloseSession      = 4401
)

// SendQueueSize is the bounded outbound queue length per connection.
const SendQueueSize = 256

// ActiveWindow is how long after the last active ping a connection counts as online.
const ActiveWindow = 5 * time.Minute

// Frame is the wire envelope.
type Frame struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Data any    `json:"data"`
}

// Encode renders a server push frame with a fresh event id.
func Encode(typ string, data any) []byte {
	b, _ := json.Marshal(Frame{Type: typ, ID: uuid.Must(uuid.NewV7()).String(), Data: data})
	return b
}

// Conn is one device connection.
type Conn struct {
	ID        string
	UserID    string
	SessionID string
	// Client is the session's client kind: web, desktop or mobile.
	Client string
	// MembersOnly marks a connection that gets public-channel events only while
	// the user is a member (Server.pushExcept): guests and bots.
	MembersOnly bool
	Send        chan []byte

	closeFn func(code int, reason string)

	mu         sync.Mutex
	lastActive time.Time
	convs      map[string]struct{}
	threads    map[string]struct{}
	presence   map[string]struct{}
	closed     bool
}

// NewConn creates a connection; closeFn must close the underlying socket.
func NewConn(userID string, closeFn func(int, string)) *Conn {
	return &Conn{ID: uuid.Must(uuid.NewV7()).String(), UserID: userID, Send: make(chan []byte, SendQueueSize),
		closeFn: closeFn, lastActive: time.Now(), convs: map[string]struct{}{}, threads: map[string]struct{}{}, presence: map[string]struct{}{}}
}

// Close closes the socket with a code (idempotent).
func (c *Conn) Close(code int, reason string) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.mu.Unlock()
	c.closeFn(code, reason)
}

// Enqueue queues a frame; on a full queue the connection is dropped with 4429.
func (c *Conn) Enqueue(b []byte) {
	select {
	case c.Send <- b:
	default:
		c.Close(CloseSlowConsumer, "slow consumer")
	}
}

// Touch records user activity.
func (c *Conn) Touch() {
	c.mu.Lock()
	c.lastActive = time.Now()
	c.mu.Unlock()
}

func (c *Conn) active(now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return now.Sub(c.lastActive) < ActiveWindow
}

// SubCount returns the number of temporary subscriptions.
func (c *Conn) SubCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.convs) + len(c.threads) + len(c.presence)
}

// Hub routes events to connections.
type Hub struct {
	mu          sync.RWMutex
	byUser      map[string]map[*Conn]struct{}
	convSub     map[string]map[*Conn]struct{}
	thrSub      map[string]map[*Conn]struct{}
	presSub     map[string]map[*Conn]struct{}
	away        map[string]bool
	lastStat    map[string]string
	membersOnly int // registered MembersOnly connections

	// OnPresence is called (outside locks) when a user's status changes.
	OnPresence func(userID, status string)
}

// NewHub returns an empty hub.
func NewHub() *Hub {
	return &Hub{byUser: map[string]map[*Conn]struct{}{}, convSub: map[string]map[*Conn]struct{}{},
		thrSub: map[string]map[*Conn]struct{}{}, presSub: map[string]map[*Conn]struct{}{},
		away: map[string]bool{}, lastStat: map[string]string{}}
}

// Add registers a connection.
func (h *Hub) Add(c *Conn, manualAway bool) {
	h.mu.Lock()
	if h.byUser[c.UserID] == nil {
		h.byUser[c.UserID] = map[*Conn]struct{}{}
	}
	if _, dup := h.byUser[c.UserID][c]; !dup && c.MembersOnly {
		h.membersOnly++
	}
	h.byUser[c.UserID][c] = struct{}{}
	if manualAway {
		h.away[c.UserID] = true
	}
	h.mu.Unlock()
	h.refresh(c.UserID)
}

// Remove unregisters a connection and all its subscriptions.
func (h *Hub) Remove(c *Conn) {
	h.mu.Lock()
	if _, ok := h.byUser[c.UserID][c]; ok && c.MembersOnly {
		h.membersOnly--
	}
	delete(h.byUser[c.UserID], c)
	if len(h.byUser[c.UserID]) == 0 {
		delete(h.byUser, c.UserID)
		delete(h.away, c.UserID)
	}
	for _, m := range []map[string]map[*Conn]struct{}{h.convSub, h.thrSub, h.presSub} {
		for k, set := range m {
			delete(set, c)
			if len(set) == 0 {
				delete(m, k)
			}
		}
	}
	h.mu.Unlock()
	h.refresh(c.UserID)
}

func (h *Hub) sub(m map[string]map[*Conn]struct{}, own map[string]struct{}, c *Conn, ids []string, add bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range ids {
		if add {
			if m[id] == nil {
				m[id] = map[*Conn]struct{}{}
			}
			m[id][c] = struct{}{}
			own[id] = struct{}{}
		} else {
			delete(m[id], c)
			if len(m[id]) == 0 {
				delete(m, id)
			}
			delete(own, id)
		}
	}
}

// SubscribeConv adds or removes temporary conversation subscriptions.
func (h *Hub) SubscribeConv(c *Conn, ids []string, add bool) { h.sub(h.convSub, c.convs, c, ids, add) }

// SubscribeThread adds or removes thread subscriptions.
func (h *Hub) SubscribeThread(c *Conn, ids []string, add bool) {
	h.sub(h.thrSub, c.threads, c, ids, add)
}

// SubscribePresence adds or removes presence subscriptions.
func (h *Hub) SubscribePresence(c *Conn, ids []string, add bool) {
	h.sub(h.presSub, c.presence, c, ids, add)
}

// SendToUsers delivers a frame to every connection of the given users.
func (h *Hub) SendToUsers(userIDs []string, frame []byte) {
	h.mu.RLock()
	var targets []*Conn
	for _, u := range userIDs {
		for c := range h.byUser[u] {
			targets = append(targets, c)
		}
	}
	h.mu.RUnlock()
	for _, c := range targets {
		c.Enqueue(frame)
	}
}

// SendAll delivers a frame to every connection (workspace-wide changes such as custom emoji).
func (h *Hub) SendAll(frame []byte) {
	h.mu.RLock()
	var targets []*Conn
	for _, cs := range h.byUser {
		for c := range cs {
			targets = append(targets, c)
		}
	}
	h.mu.RUnlock()
	for _, c := range targets {
		c.Enqueue(frame)
	}
}

// SendToSubscribers delivers to users (all their connections) plus extra
// connections subscribed to the conversation (or to the thread when threadID
// is set). Each connection receives the frame at most once.
func (h *Hub) SendToSubscribers(userIDs []string, convID, threadID string, frame []byte) {
	h.SendRestricted(nil, userIDs, convID, threadID, frame)
}

// SendRestricted is SendToSubscribers limited to the users in allowed
// (nil = no limit). Private conversations use it so that subscriptions and
// follows made while someone was a member stop delivering once they leave.
func (h *Hub) SendRestricted(allowed map[string]bool, userIDs []string, convID, threadID string, frame []byte) {
	h.sendFiltered(func(c *Conn) bool { return allowed == nil || allowed[c.UserID] }, userIDs, convID, threadID, frame)
}

// HasMembersOnly reports whether any MembersOnly connection (guest or bot) is registered.
func (h *Hub) HasMembersOnly() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.membersOnly > 0
}

// SendWhere is SendToSubscribers limited to the connections ok accepts.
func (h *Hub) SendWhere(ok func(*Conn) bool, userIDs []string, convID, threadID string, frame []byte) {
	h.sendFiltered(ok, userIDs, convID, threadID, frame)
}

func (h *Hub) sendFiltered(ok func(*Conn) bool, userIDs []string, convID, threadID string, frame []byte) {
	seen := map[*Conn]struct{}{}
	h.mu.RLock()
	for _, u := range userIDs {
		for c := range h.byUser[u] {
			if ok(c) {
				seen[c] = struct{}{}
			}
		}
	}
	subs := h.convSub[convID]
	if threadID != "" {
		subs = h.thrSub[threadID]
	}
	for c := range subs {
		if ok(c) {
			seen[c] = struct{}{}
		}
	}
	h.mu.RUnlock()
	for c := range seen {
		c.Enqueue(frame)
	}
}

// SendToPresenceSubscribers delivers a presence frame.
func (h *Hub) SendToPresenceSubscribers(userID string, frame []byte) {
	h.mu.RLock()
	var cs []*Conn
	for c := range h.presSub[userID] {
		cs = append(cs, c)
	}
	h.mu.RUnlock()
	for _, c := range cs {
		c.Enqueue(frame)
	}
}

// IsOnline reports whether the user is online (not away, not offline).
func (h *Hub) IsOnline(userID string) bool { return h.Status(userID) == "online" }

// Status computes online / away / offline from connections and activity.
func (h *Hub) Status(userID string) string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.statusLocked(userID)
}

func (h *Hub) statusLocked(userID string) string {
	cs := h.byUser[userID]
	if len(cs) == 0 {
		return "offline"
	}
	if h.away[userID] {
		return "away"
	}
	now := time.Now()
	for c := range cs {
		if c.active(now) {
			return "online"
		}
	}
	return "away"
}

// ActiveOnComputer reports whether the user has a web or desktop connection with recent
// activity and is not manually away. Mobile connections do not count: a phone's socket can
// outlive the app going to the background.
func (h *Hub) ActiveOnComputer(userID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.away[userID] {
		return false
	}
	now := time.Now()
	for c := range h.byUser[userID] {
		if c.Client != "mobile" && c.active(now) {
			return true
		}
	}
	return false
}

// SetAway sets the manual away flag for a connected user.
func (h *Hub) SetAway(userID string, away bool) {
	h.mu.Lock()
	if away {
		h.away[userID] = true
	} else {
		delete(h.away, userID)
	}
	h.mu.Unlock()
	h.refresh(userID)
}

// CloseUser closes all connections of a user.
func (h *Hub) CloseUser(userID string, code int, reason string) {
	h.mu.RLock()
	var cs []*Conn
	for c := range h.byUser[userID] {
		cs = append(cs, c)
	}
	h.mu.RUnlock()
	for _, c := range cs {
		c.Enqueue(Encode("error", map[string]any{"code": "SESSION_EXPIRED", "message": reason}))
		c.Close(code, reason)
	}
}

// Refresh recomputes presence and notifies subscribers when it changed.
func (h *Hub) Refresh(userID string) { h.refresh(userID) }

func (h *Hub) refresh(userID string) {
	h.mu.Lock()
	st := h.statusLocked(userID)
	prev := h.lastStat[userID]
	if prev == "" {
		prev = "offline"
	}
	if st == "offline" {
		delete(h.lastStat, userID)
	} else {
		h.lastStat[userID] = st
	}
	cb := h.OnPresence
	h.mu.Unlock()
	if st != prev && cb != nil {
		cb(userID, st)
	}
}

// Sweep re-evaluates every connected user (online -> away by inactivity).
func (h *Hub) Sweep() {
	h.mu.RLock()
	ids := make([]string, 0, len(h.byUser))
	for u := range h.byUser {
		ids = append(ids, u)
	}
	h.mu.RUnlock()
	for _, u := range ids {
		h.refresh(u)
	}
}

// ConnCount returns the number of live connections.
func (h *Hub) ConnCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	n := 0
	for _, s := range h.byUser {
		n += len(s)
	}
	return n
}

// CloseSession closes the connections that authenticated with one session.
func (h *Hub) CloseSession(sessionID string, code int, reason string) {
	h.mu.RLock()
	var cs []*Conn
	for _, set := range h.byUser {
		for c := range set {
			if c.SessionID == sessionID {
				cs = append(cs, c)
			}
		}
	}
	h.mu.RUnlock()
	for _, c := range cs {
		c.Enqueue(Encode("error", map[string]any{"code": "SESSION_EXPIRED", "message": reason}))
		c.Close(code, reason)
	}
}

// ClearConvSubs drops every temporary subscription to a conversation
// (used when a public channel becomes private).
func (h *Hub) ClearConvSubs(convID string) {
	h.mu.Lock()
	for c := range h.convSub[convID] {
		c.mu.Lock()
		delete(c.convs, convID)
		c.mu.Unlock()
	}
	delete(h.convSub, convID)
	h.mu.Unlock()
}
