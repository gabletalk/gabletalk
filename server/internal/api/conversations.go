package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"server/internal/httpx"
	"server/internal/realtime"
)

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

type convRow struct {
	ID            uuid.UUID
	Type          string
	Name          *string
	Topic         string
	Description   string
	IsDefault     bool
	CreatedBy     *uuid.UUID
	ArchivedAt    *time.Time
	LastSeq       int64
	EventVersion  int64
	ChangeSeq     int64
	LastMessageAt *time.Time
	MemberCount   int
	CreatedAt     time.Time
	// RetentionThroughSeq is the visible floor: messages with seq <= it were removed by the retention sweep.
	RetentionThroughSeq int64
}

const convCols = `c.id, c.type, c.name, c.topic, c.description, c.is_default, c.created_by, c.archived_at, c.last_seq,
	c.event_version, c.change_seq, c.last_message_at, c.member_count, c.created_at, c.retention_through_seq`

func (c *convRow) scanDest() []any {
	return []any{&c.ID, &c.Type, &c.Name, &c.Topic, &c.Description, &c.IsDefault, &c.CreatedBy, &c.ArchivedAt, &c.LastSeq,
		&c.EventVersion, &c.ChangeSeq, &c.LastMessageAt, &c.MemberCount, &c.CreatedAt, &c.RetentionThroughSeq}
}

func (c *convRow) isChannel() bool { return c.Type == "public_channel" || c.Type == "private_channel" }

type memberRow struct {
	Role         string
	JoinedAt     time.Time
	LeftAt       *time.Time
	LastReadSeq  int64
	NotifyLevel  string
	Muted        bool
	Starred      bool
	Hidden       bool
	ActivatedAt  time.Time
	ChangeSeq    int64
	SectionID    *uuid.UUID
	Unread       int
	MentionCount int
}

const memCols = `m.role, m.joined_at, m.left_at, m.last_read_seq, m.notify_level, m.muted, m.starred, m.hidden, m.activated_at, m.change_seq, m.section_id`

func (m *memberRow) scanDest() []any {
	return []any{&m.Role, &m.JoinedAt, &m.LeftAt, &m.LastReadSeq, &m.NotifyLevel, &m.Muted, &m.Starred, &m.Hidden, &m.ActivatedAt, &m.ChangeSeq, &m.SectionID}
}

func (m *memberRow) json() map[string]any {
	return map[string]any{"role": m.Role, "joined_at": ts(m.JoinedAt), "left_at": tsp(m.LeftAt), "last_read_seq": m.LastReadSeq,
		"notify_level": m.NotifyLevel, "muted": m.Muted, "starred": m.Starred, "hidden": m.Hidden, "activated_at": ts(m.ActivatedAt),
		"unread_count": m.Unread, "mention_count": m.MentionCount, "section_id": m.SectionID}
}

// unreadSQL counts (capped at 100) messages after the read floor that are not
// from the user and not deleted; thread replies live in other streams and are
// therefore never counted here. $1 stream, $2 user, $3 last_read_seq.
const unreadSQL = `SELECT
  (SELECT count(*) FROM (SELECT 1 FROM messages WHERE stream_id=$1 AND seq>$3 AND sender_id IS DISTINCT FROM $2 AND deleted_at IS NULL LIMIT 100) a),
  (SELECT count(*) FROM (SELECT DISTINCT mn.message_id FROM mentions mn JOIN messages m ON m.id=mn.message_id
      WHERE mn.stream_id=$1 AND mn.seq>$3 AND (mn.user_id=$2 OR mn.kind='channel') AND mn.sender_id IS DISTINCT FROM $2
        AND m.deleted_at IS NULL LIMIT 100) b)`

func (s *Server) fillCounts(ctx context.Context, q querier, convID, uid uuid.UUID, m *memberRow) error {
	return q.QueryRow(ctx, unreadSQL, convID, uid, m.LastReadSeq).Scan(&m.Unread, &m.MentionCount)
}

// convAccess is the result of the CanRead check for one user.
type convAccess struct {
	conv   *convRow
	mem    *memberRow // nil when the user has no membership row
	member bool       // active member
	guest  bool       // the reader is a guest account: member-only access, never a manager
}

// access loads a conversation the user may read; otherwise it returns NOT_FOUND
// (private conversations are never revealed, even to admins and owners).
func (s *Server) access(ctx context.Context, q querier, convID uuid.UUID, p *Principal) (*convAccess, error) {
	c := &convRow{}
	m := &memberRow{}
	var role *string
	var joined, activated *time.Time
	var lastRead *int64
	var notify *string
	var muted, starred, hidden *bool
	var cs *int64
	dest := append(c.scanDest(), &role, &joined, &m.LeftAt, &lastRead, &notify, &muted, &starred, &hidden, &activated, &cs, &m.SectionID)
	err := q.QueryRow(ctx, `SELECT `+convCols+`, m.role, m.joined_at, m.left_at, m.last_read_seq, m.notify_level, m.muted, m.starred, m.hidden, m.activated_at, m.change_seq, m.section_id
		FROM conversations c LEFT JOIN conversation_members m ON m.conversation_id=c.id AND m.user_id=$2 WHERE c.id=$1`, convID, p.UserID).Scan(dest...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	a := &convAccess{conv: c, guest: p.IsGuest()}
	if role != nil {
		m.Role, m.JoinedAt, m.LastReadSeq, m.NotifyLevel = *role, *joined, *lastRead, *notify
		m.Muted, m.Starred, m.Hidden, m.ActivatedAt, m.ChangeSeq = *muted, *starred, *hidden, *activated, *cs
		a.mem = m
		a.member = m.LeftAt == nil
	}
	// guests and bots read only the conversations they are in
	if !a.member && (c.Type != "public_channel" || a.guest || p.Bot) {
		return nil, httpx.ErrNotFound
	}
	if a.mem != nil && a.member {
		if err := s.fillCounts(ctx, q, convID, p.UserID, a.mem); err != nil {
			return nil, err
		}
	}
	return a, nil
}

func (a *convAccess) requireWrite() error {
	if !a.member {
		return httpx.E(403, "NOT_A_MEMBER", "you are not a member of this conversation")
	}
	if a.conv.ArchivedAt != nil {
		return httpx.E(409, "CONVERSATION_ARCHIVED", "conversation is archived")
	}
	return nil
}

func (a *convAccess) isManager() bool { return a.member && !a.guest && a.mem.Role == "manager" }

// requireNotGuest refuses conversation management to guests (rename, topic,
// members, pins, archive, convert): they only talk.
func (a *convAccess) requireNotGuest() error {
	if a.guest {
		return errGuestForbidden
	}
	return nil
}

func (a *convAccess) membershipJSON() any {
	if a.mem == nil {
		return nil
	}
	return a.mem.json()
}

func (s *Server) participantIDs(ctx context.Context, q querier, c *convRow) ([]uuid.UUID, error) {
	if c.Type != "dm" && c.Type != "group_dm" {
		return nil, nil
	}
	rows, err := q.Query(ctx, `SELECT user_id FROM conversation_members WHERE conversation_id=$1 ORDER BY joined_at, user_id LIMIT 8`, c.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Server) convJSON(ctx context.Context, q querier, c *convRow) (map[string]any, error) {
	m := convJSONBase(c)
	if ids, err := s.participantIDs(ctx, q, c); err != nil {
		return nil, err
	} else if ids != nil {
		m["participant_ids"] = ids
	}
	return m, nil
}

func convJSONBase(c *convRow) map[string]any {
	return map[string]any{"id": c.ID, "type": c.Type, "name": c.Name, "topic": c.Topic, "description": c.Description,
		"is_default": c.IsDefault, "archived_at": tsp(c.ArchivedAt), "member_count": c.MemberCount, "created_by": c.CreatedBy,
		"created_at": ts(c.CreatedAt), "last_seq": c.LastSeq, "event_version": c.EventVersion, "change_seq": c.ChangeSeq,
		"last_message_at": tsp(c.LastMessageAt), "retention_through_seq": c.RetentionThroughSeq}
}

func (s *Server) getConv(ctx context.Context, q querier, id uuid.UUID) (*convRow, error) {
	c := &convRow{}
	err := q.QueryRow(ctx, `SELECT `+convCols+` FROM conversations c WHERE c.id=$1`, id).Scan(c.scanDest()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	return c, err
}

// bumpConv records a conversation change so that incremental sync sees it.
func bumpConv(ctx context.Context, q querier, id uuid.UUID) error {
	_, err := q.Exec(ctx, `UPDATE conversations SET change_seq=next_change_seq(), updated_at=now() WHERE id=$1`, id)
	return err
}

// addMemberTx adds (or re-activates) a member. New members start with nothing unread.
func addMemberTx(ctx context.Context, q querier, convID, uid uuid.UUID, role string) (bool, error) {
	var x int
	err := q.QueryRow(ctx, `INSERT INTO conversation_members (conversation_id, user_id, role, last_read_seq)
		VALUES ($1,$2,$3,(SELECT last_seq FROM conversations WHERE id=$1))
		ON CONFLICT (conversation_id, user_id) DO UPDATE SET left_at=NULL, joined_at=now(), role=EXCLUDED.role, hidden=false,
			activated_at=now(), last_read_seq=EXCLUDED.last_read_seq, change_seq=next_change_seq()
			WHERE conversation_members.left_at IS NOT NULL
		RETURNING 1`, convID, uid, role).Scan(&x)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = q.Exec(ctx, `UPDATE conversations SET member_count=member_count+1, change_seq=next_change_seq(), updated_at=now() WHERE id=$1`, convID)
	return true, err
}

func removeMemberTx(ctx context.Context, q querier, convID, uid uuid.UUID) (bool, error) {
	ct, err := q.Exec(ctx, `UPDATE conversation_members SET left_at=now(), change_seq=next_change_seq()
		WHERE conversation_id=$1 AND user_id=$2 AND left_at IS NULL`, convID, uid)
	if err != nil || ct.RowsAffected() == 0 {
		return false, err
	}
	_, err = q.Exec(ctx, `UPDATE conversations SET member_count=member_count-1, change_seq=next_change_seq(), updated_at=now() WHERE id=$1`, convID)
	return true, err
}

// push delivers a conversation or thread frame to userIDs and to the
// conversation's (or thread's) subscribers. Outside public channels only
// current members receive it: subscriptions and thread follows made before
// someone left or was removed no longer count.
func (s *Server) push(ctx context.Context, convID uuid.UUID, userIDs []string, threadID string, frame []byte) {
	s.pushExcept(ctx, convID, userIDs, threadID, frame, "")
}

// pushExcept is push leaving out the connections of user except (who gets a frame of
// their own, see pushSent).
func (s *Server) pushExcept(ctx context.Context, convID uuid.UUID, userIDs []string, threadID string, frame []byte, except string) {
	var ok func(*realtime.Conn) bool
	var typ string
	if s.pool.QueryRow(ctx, `SELECT type FROM conversations WHERE id=$1`, convID).Scan(&typ) == nil && typ == "public_channel" {
		var members map[string]bool // only needed when some guest or bot is connected
		if s.hub.HasMembersOnly() {
			members = map[string]bool{}
			for _, id := range s.memberIDs(ctx, convID) {
				members[id] = true
			}
		}
		ok = func(c *realtime.Conn) bool { return !c.MembersOnly || members[c.UserID] }
	} else {
		allowed := map[string]bool{}
		for _, id := range s.memberIDs(ctx, convID) {
			allowed[id] = true
		}
		ok = func(c *realtime.Conn) bool { return allowed[c.UserID] }
	}
	s.hub.SendWhere(func(c *realtime.Conn) bool { return c.UserID != except && ok(c) }, userIDs, convID.String(), threadID, frame)
}

// pushSent delivers a new message: the sender's own connections get the copy with
// client_msg_no (so a client whose HTTP response was lost still matches it to its pending
// message), everyone else the copy without.
func (s *Server) pushSent(ctx context.Context, convID uuid.UUID, userIDs []string, threadID string, frame []byte, sender *uuid.UUID, senderFrame []byte) {
	if sender == nil || senderFrame == nil {
		s.push(ctx, convID, userIDs, threadID, frame)
		return
	}
	s.pushExcept(ctx, convID, userIDs, threadID, frame, sender.String())
	s.hub.SendToUsers([]string{sender.String()}, senderFrame)
}

func (s *Server) memberIDs(ctx context.Context, convID uuid.UUID) []string {
	rows, err := s.pool.Query(ctx, `SELECT user_id::text FROM conversation_members WHERE conversation_id=$1 AND left_at IS NULL`, convID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

// pushConversationUpdated sends conversation.updated to members (and preview subscribers).
func (s *Server) pushConversationUpdated(ctx context.Context, convID uuid.UUID) {
	ctx = context.WithoutCancel(ctx)
	c, err := s.getConv(ctx, s.pool, convID)
	if err != nil {
		return
	}
	cj, err := s.convJSON(ctx, s.pool, c)
	if err != nil {
		return
	}
	s.push(ctx, convID, s.memberIDs(ctx, convID), "", realtime.Encode("conversation.updated", map[string]any{"conversation": cj}))
}

// pushMembership sends membership.changed to every device of one user.
func (s *Server) pushMembership(ctx context.Context, convID, uid uuid.UUID, change string) {
	ctx = context.WithoutCancel(ctx)
	m := &memberRow{}
	err := s.pool.QueryRow(ctx, `SELECT `+memCols+` FROM conversation_members m WHERE m.conversation_id=$1 AND m.user_id=$2`, convID, uid).Scan(m.scanDest()...)
	if err != nil {
		return
	}
	if m.LeftAt == nil {
		_ = s.fillCounts(ctx, s.pool, convID, uid, m)
	}
	s.hub.SendToUsers([]string{uid.String()}, realtime.Encode("membership.changed",
		map[string]any{"conversation_id": convID, "change": change, "membership": m.json(), "change_seq": m.ChangeSeq}))
	switch change { // outbound events: a bot gets member.joined for itself too
	case "joined":
		s.emitBotEvent(ctx, botEvent{Type: "member.joined", ConvID: convID, UserID: &uid})
	case "left", "removed":
		s.emitBotEvent(ctx, botEvent{Type: "member.left", ConvID: convID, UserID: &uid})
	}
}

// ---------------------------------------------------------------- handlers

// Channel names: letters of any script (Chinese or Cyrillic names work too), digits, hyphen and
// underscore; 1-80 characters, starting with a letter or digit. Stored lowercase.
var (
	channelNameRe    = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{M}\p{N}_-]{0,79}$`)
	channelNameSpace = regexp.MustCompile(`\s+`)
)

// normChannelName trims, drops a leading "#", lowercases and turns runs of
// spaces into one hyphen ("Design Team" -> "design-team"), then validates.
func normChannelName(n string) (string, error) {
	n = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(n), "#"))
	n = strings.ToLower(channelNameSpace.ReplaceAllString(n, "-"))
	if !channelNameRe.MatchString(n) {
		return "", httpx.Invalid("name", "name must be 1-80 characters: letters, digits, hyphen, underscore")
	}
	return n, nil
}

func (s *Server) hCreateConversation(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct {
		Type        string      `json:"type"`
		Name        string      `json:"name"`
		Topic       string      `json:"topic"`
		Description string      `json:"description"`
		UserIDs     []uuid.UUID `json:"user_ids"`
		UserID      *uuid.UUID  `json:"user_id"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	return s.idempotent(w, r, p, in, func() (int, any, error) {
		switch in.Type {
		case "public_channel", "private_channel":
			return s.createChannel(r.Context(), p, in.Type, in.Name, in.Topic, in.Description, in.UserIDs)
		case "dm":
			if in.UserID == nil {
				return 0, nil, httpx.Invalid("user_id", "user_id is required")
			}
			return s.createDM(r.Context(), p, *in.UserID)
		case "group_dm":
			return s.createGroup(r.Context(), p, in.UserIDs)
		}
		return 0, nil, httpx.Invalid("type", "type must be public_channel, private_channel, dm or group_dm")
	})
}

// checkActiveUsers requires every id to be an active account that is not a guest.
func (s *Server) checkActiveUsers(ctx context.Context, q querier, ids []uuid.UUID) error {
	return s.checkUsers(ctx, q, ids, false)
}

// checkNewMembers checks the people p adds to a channel: active accounts, and
// guests only when p is an admin or owner.
func (s *Server) checkNewMembers(ctx context.Context, q querier, p *Principal, ids []uuid.UUID) error {
	if err := s.checkUsers(ctx, q, ids, true); err != nil {
		return err
	}
	if p.IsAdmin() {
		return nil
	}
	g, err := s.guestIDs(ctx, q, ids)
	if err != nil {
		return err
	}
	if len(g) > 0 {
		return httpx.E(403, "GUEST_ADD_FORBIDDEN", "only admins can add guests to a conversation")
	}
	return nil
}

func (s *Server) checkUsers(ctx context.Context, q querier, ids []uuid.UUID, allowGuests bool) error {
	if len(ids) == 0 {
		return nil
	}
	var n int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM users WHERE id = ANY($1) AND status='active' AND ($2 OR role <> 'guest')`, ids, allowGuests).Scan(&n); err != nil {
		return err
	}
	if n != len(ids) {
		return httpx.Invalid("user_ids", "unknown or deactivated user")
	}
	return nil
}

func uniqueIDs(ids []uuid.UUID, exclude uuid.UUID) []uuid.UUID {
	seen := map[uuid.UUID]bool{exclude: true}
	var out []uuid.UUID
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (s *Server) createdResponse(ctx context.Context, convID uuid.UUID, p *Principal) (map[string]any, error) {
	a, err := s.access(ctx, s.pool, convID, p)
	if err != nil {
		return nil, err
	}
	cj, err := s.convJSON(ctx, s.pool, a.conv)
	if err != nil {
		return nil, err
	}
	ret, err := s.conversationRetention(ctx, a.conv)
	if err != nil {
		return nil, err
	}
	return map[string]any{"conversation": cj, "membership": a.membershipJSON(), "retention": ret}, nil
}

func (s *Server) createChannel(ctx context.Context, p *Principal, typ, rawName, topic, desc string, users []uuid.UUID) (int, any, error) {
	if p.IsGuest() {
		return 0, nil, errGuestForbidden
	}
	if s.Settings(ctx).CanCreateChannels == "admins" && !p.IsAdmin() {
		return 0, nil, httpx.ErrForbidden
	}
	name, err := normChannelName(rawName)
	if err != nil {
		return 0, nil, err
	}
	if len([]rune(topic)) > 250 || len([]rune(desc)) > 1000 {
		return 0, nil, httpx.Invalid("topic", "topic or description is too long")
	}
	others := uniqueIDs(users, p.UserID)
	if len(others) > 500 {
		return 0, nil, httpx.Invalid("user_ids", "too many initial members")
	}
	id := newID()
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if err := s.checkNewMembers(ctx, tx, p, others); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO conversations (id, type, name, topic, description, created_by) VALUES ($1,$2,$3,$4,$5,$6)`,
			id, typ, name, topic, desc, p.UserID); err != nil {
			if isUnique(err, "") {
				return httpx.E(409, "CHANNEL_NAME_TAKEN", "channel name is already taken")
			}
			return err
		}
		if _, err := addMemberTx(ctx, tx, id, p.UserID, "manager"); err != nil {
			return err
		}
		for _, u := range others {
			if _, err := addMemberTx(ctx, tx, id, u, "member"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	for _, u := range append(others, p.UserID) {
		s.pushMembership(ctx, id, u, "joined")
	}
	resp, err := s.createdResponse(ctx, id, p)
	return 201, resp, err
}

func (s *Server) createDM(ctx context.Context, p *Principal, other uuid.UUID) (int, any, error) {
	if err := s.checkUsers(ctx, s.pool, []uuid.UUID{other}, true); err != nil {
		return 0, nil, httpx.Invalid("user_id", "unknown or deactivated user")
	}
	// a DM with a guest (either side) needs a conversation the two already share;
	// admins and owners may start one with any guest
	if other != p.UserID && !p.IsAdmin() {
		g, err := s.guestIDs(ctx, s.pool, []uuid.UUID{p.UserID, other})
		if err != nil {
			return 0, nil, err
		}
		if len(g) > 0 && !s.shareConversation(ctx, p.UserID, other) {
			if p.IsGuest() {
				return 0, nil, httpx.Invalid("user_id", "unknown or deactivated user") // not even visible to the guest
			}
			return 0, nil, httpx.E(403, "GUEST_DM_FORBIDDEN", "you can message a guest only after sharing a conversation with them")
		}
	}
	pair := []string{p.UserID.String(), other.String()}
	sort.Strings(pair)
	key := pair[0] + ":" + pair[1]
	var id uuid.UUID
	created := false
	for attempt := 0; attempt < 2; attempt++ {
		err := s.pool.QueryRow(ctx, `SELECT id FROM conversations WHERE dm_key=$1 AND type='dm'`, key).Scan(&id)
		if err == nil {
			break
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return 0, nil, err
		}
		id = newID()
		err = s.tx(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO conversations (id, type, dm_key, created_by) VALUES ($1,'dm',$2,$3)`, id, key, p.UserID); err != nil {
				return err
			}
			for _, u := range uniqueIDs([]uuid.UUID{p.UserID, other}, uuid.Nil) {
				if _, err := addMemberTx(ctx, tx, id, u, "member"); err != nil {
					return err
				}
			}
			return nil
		})
		if err == nil {
			created = true
			break
		}
		if !isUnique(err, "") {
			return 0, nil, err
		}
	}
	// opening a DM un-hides it for the caller
	if _, err := s.pool.Exec(ctx, `UPDATE conversation_members SET hidden=false, activated_at=now(), change_seq=next_change_seq()
		WHERE conversation_id=$1 AND user_id=$2 AND hidden`, id, p.UserID); err != nil {
		return 0, nil, err
	}
	resp, err := s.createdResponse(ctx, id, p)
	if created {
		for _, u := range uniqueIDs([]uuid.UUID{p.UserID, other}, uuid.Nil) {
			s.pushMembership(ctx, id, u, "joined")
		}
		return 201, resp, err
	}
	return 200, resp, err
}

func (s *Server) createGroup(ctx context.Context, p *Principal, users []uuid.UUID) (int, any, error) {
	if p.IsGuest() {
		return 0, nil, errGuestForbidden
	}
	others := uniqueIDs(users, p.UserID)
	if len(others) < 2 {
		return 0, nil, httpx.Invalid("user_ids", "a group needs at least two other people")
	}
	if len(others)+1 > s.Settings(ctx).GroupDMMaxMembers {
		return 0, nil, httpx.E(400, "GROUP_TOO_LARGE", "group has too many members")
	}
	id := newID()
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if err := s.checkActiveUsers(ctx, tx, others); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO conversations (id, type, created_by) VALUES ($1,'group_dm',$2)`, id, p.UserID); err != nil {
			return err
		}
		for _, u := range append([]uuid.UUID{p.UserID}, others...) {
			if _, err := addMemberTx(ctx, tx, id, u, "member"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	for _, u := range append(others, p.UserID) {
		s.pushMembership(ctx, id, u, "joined")
	}
	resp, err := s.createdResponse(ctx, id, p)
	return 201, resp, err
}

func (s *Server) hGetConversation(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	resp, err := s.createdResponse(r.Context(), id, p)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, resp)
	return nil
}

func (s *Server) hBrowse(w http.ResponseWriter, r *http.Request, p *Principal) error {
	q := r.URL.Query()
	if p.IsGuest() { // guests see only the conversations they were added to
		if _, err := queryLimit(r, 50, 100); err != nil {
			return err
		}
		httpx.WriteJSON(w, 200, page([]map[string]any{}, nil, false))
		return nil
	}
	limit, err := queryLimit(r, 50, 100)
	if err != nil {
		return err
	}
	args := []any{p.UserID}
	add := func(v any) string { args = append(args, v); return "$" + itoa(len(args)) }
	where := []string{"c.type='public_channel'"}
	if q.Get("include_archived") != "true" {
		where = append(where, "c.archived_at IS NULL")
	}
	if t := strings.TrimSpace(q.Get("q")); t != "" {
		where = append(where, "c.name ILIKE "+add("%"+likeEscape(t)+"%"))
	}
	switch q.Get("joined") {
	case "not_joined":
		where = append(where, "(m.user_id IS NULL OR m.left_at IS NOT NULL)")
	case "", "all":
	default:
		return httpx.Invalid("joined", "joined must be all or not_joined")
	}
	sortExpr, valExpr := "c.member_count", "c.member_count::bigint"
	switch q.Get("sort") {
	case "", "members":
	case "recent":
		sortExpr, valExpr = "COALESCE(c.last_message_at,'epoch'::timestamptz)", "(extract(epoch from COALESCE(c.last_message_at,'epoch'::timestamptz))*1000000)::bigint"
	default:
		return httpx.Invalid("sort", "sort must be members or recent")
	}
	_ = sortExpr
	if cur := q.Get("cursor"); cur != "" {
		var cc struct {
			V int64  `json:"v"`
			I string `json:"i"`
		}
		if err := decCursor(cur, &cc); err != nil {
			return err
		}
		where = append(where, "("+valExpr+", c.id::text) < ("+add(cc.V)+","+add(cc.I)+")")
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+convCols+`, `+valExpr+`, (m.user_id IS NOT NULL AND m.left_at IS NULL)
		FROM conversations c LEFT JOIN conversation_members m ON m.conversation_id=c.id AND m.user_id=$1
		WHERE `+strings.Join(where, " AND ")+` ORDER BY `+valExpr+` DESC, c.id::text DESC LIMIT `+add(limit+1), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type item struct {
		c      convRow
		v      int64
		member bool
	}
	var its []item
	for rows.Next() {
		var it item
		if err := rows.Scan(append(it.c.scanDest(), &it.v, &it.member)...); err != nil {
			return err
		}
		its = append(its, it)
	}
	more := len(its) > limit
	var next *string
	if more {
		its = its[:limit]
		c := encCursor(map[string]any{"v": its[limit-1].v, "i": its[limit-1].c.ID.String()})
		next = &c
	}
	items := []map[string]any{}
	for i := range its {
		items = append(items, map[string]any{"conversation": convJSONBase(&its[i].c), "is_member": its[i].member})
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

func (s *Server) hPatchConversation(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name        *string `json:"name"`
		Topic       *string `json:"topic"`
		Description *string `json:"description"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if err := s.patchConversation(r.Context(), p, id, in.Name, in.Topic, in.Description); err != nil {
		return err
	}
	c2, _ := s.getConv(r.Context(), s.pool, id)
	cj, err := s.convJSON(r.Context(), s.pool, c2)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"conversation": cj})
	return nil
}

// patchConversation changes name, topic or description with the caller's permissions (also used by /topic).
func (s *Server) patchConversation(ctx context.Context, p *Principal, id uuid.UUID, nameIn, topic, description *string) error {
	in := struct{ Name, Topic, Description *string }{nameIn, topic, description}
	a, err := s.access(ctx, s.pool, id, p)
	if err != nil {
		return err
	}
	if err := a.requireNotGuest(); err != nil {
		return err
	}
	if err := a.requireWrite(); err != nil {
		return err
	}
	c := a.conv
	if c.Type == "dm" {
		return httpx.Invalid("topic", "direct messages have no topic")
	}
	if (in.Name != nil || in.Description != nil) && !c.isChannel() {
		return httpx.Invalid("name", "only channels have a name and description")
	}
	if (in.Name != nil || in.Description != nil) && !a.isManager() {
		return httpx.ErrForbidden
	}
	var name *string
	if in.Name != nil {
		n, err := normChannelName(*in.Name)
		if err != nil {
			return err
		}
		name = &n
	}
	if (in.Topic != nil && len([]rune(*in.Topic)) > 250) || (in.Description != nil && len([]rune(*in.Description)) > 1000) {
		return httpx.Invalid("topic", "topic or description is too long")
	}
	_, err = s.pool.Exec(ctx, `UPDATE conversations SET name=COALESCE($2,name), topic=COALESCE($3,topic), description=COALESCE($4,description),
		change_seq=next_change_seq(), updated_at=now() WHERE id=$1`, id, name, in.Topic, in.Description)
	if err != nil {
		if isUnique(err, "") {
			return httpx.E(409, "CHANNEL_NAME_TAKEN", "channel name is already taken")
		}
		return err
	}
	s.pushConversationUpdated(ctx, id)
	return nil
}

func (s *Server) hJoin(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	if p.Role == "guest" {
		return httpx.ErrNotFound
	}
	// not access(): it is member-only for bots, and anyone but a guest may join a public channel
	var typ string
	if err := s.pool.QueryRow(r.Context(), `SELECT type FROM conversations WHERE id=$1`, id).Scan(&typ); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		return err
	}
	if typ != "public_channel" {
		return httpx.ErrNotFound
	}
	var joined bool
	err = s.tx(r.Context(), func(tx pgx.Tx) (err error) {
		joined, err = addMemberTx(r.Context(), tx, id, p.UserID, "member")
		return err
	})
	if err != nil {
		return err
	}
	if joined {
		s.pushMembership(r.Context(), id, p.UserID, "joined")
		s.pushConversationUpdated(r.Context(), id)
	}
	resp, err := s.createdResponse(r.Context(), id, p)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, resp)
	return nil
}

func (s *Server) hLeave(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	a, err := s.access(r.Context(), s.pool, id, p)
	if err != nil {
		return err
	}
	if !a.member {
		w.WriteHeader(204)
		return nil
	}
	if a.conv.Type == "dm" {
		return httpx.E(409, "CONVERSATION_MEMBERS_FIXED", "direct messages cannot be left; hide them instead")
	}
	if a.conv.Type == "private_channel" && a.isManager() {
		var others int
		_ = s.pool.QueryRow(r.Context(), `SELECT count(*) FROM conversation_members WHERE conversation_id=$1 AND role='manager' AND left_at IS NULL AND user_id<>$2`, id, p.UserID).Scan(&others)
		if others == 0 && a.conv.MemberCount > 1 {
			return httpx.E(403, "FORBIDDEN", "assign another manager before leaving").With("reason", "last_manager")
		}
	}
	if err := s.tx(r.Context(), func(tx pgx.Tx) error { _, err := removeMemberTx(r.Context(), tx, id, p.UserID); return err }); err != nil {
		return err
	}
	s.pushMembership(r.Context(), id, p.UserID, "left")
	s.pushConversationUpdated(r.Context(), id)
	w.WriteHeader(204)
	return nil
}

func (s *Server) hListMembers(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.access(r.Context(), s.pool, id, p); err != nil {
		return err
	}
	limit, err := queryLimit(r, 50, 100)
	if err != nil {
		return err
	}
	args := []any{id}
	add := func(v any) string { args = append(args, v); return "$" + itoa(len(args)) }
	where := "m.conversation_id=$1 AND m.left_at IS NULL"
	if t := strings.TrimSpace(r.URL.Query().Get("q")); t != "" {
		where += " AND u.display_name ILIKE " + add("%"+likeEscape(t)+"%")
	}
	if cur := r.URL.Query().Get("cursor"); cur != "" {
		var cc struct {
			T time.Time `json:"t"`
			U string    `json:"u"`
		}
		if err := decCursor(cur, &cc); err != nil {
			return err
		}
		where += " AND (m.joined_at, m.user_id::text) > (" + add(cc.T) + "," + add(cc.U) + ")"
	}
	rows, err := s.pool.Query(r.Context(), `SELECT m.user_id, m.role, m.joined_at FROM conversation_members m JOIN users u ON u.id=m.user_id
		WHERE `+where+` ORDER BY m.joined_at, m.user_id::text LIMIT `+add(limit+1), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type mem struct {
		U uuid.UUID
		R string
		T time.Time
	}
	var ms []mem
	for rows.Next() {
		var m mem
		if err := rows.Scan(&m.U, &m.R, &m.T); err != nil {
			return err
		}
		ms = append(ms, m)
	}
	more := len(ms) > limit
	var next *string
	if more {
		ms = ms[:limit]
		c := encCursor(map[string]any{"t": ms[limit-1].T, "u": ms[limit-1].U.String()})
		next = &c
	}
	items := []map[string]any{}
	for _, m := range ms {
		items = append(items, map[string]any{"user_id": m.U, "role": m.R, "joined_at": ts(m.T)})
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

func (s *Server) hAddMembers(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		UserIDs []uuid.UUID `json:"user_ids"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	added, err := s.addMembers(r.Context(), p, id, in.UserIDs)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"added": added})
	return nil
}

// addMembers adds people to a channel with the caller's permissions (also used by /invite).
func (s *Server) addMembers(ctx context.Context, p *Principal, id uuid.UUID, userIDs []uuid.UUID) ([]uuid.UUID, error) {
	a, err := s.access(ctx, s.pool, id, p)
	if err != nil {
		return nil, err
	}
	if err := a.requireNotGuest(); err != nil {
		return nil, err
	}
	if !a.conv.isChannel() {
		return nil, httpx.E(409, "CONVERSATION_MEMBERS_FIXED", "members of direct messages and groups are fixed; create a new group instead")
	}
	if err := a.requireWrite(); err != nil {
		return nil, err
	}
	st := s.Settings(ctx)
	if a.conv.Type == "private_channel" {
		if st.ChannelInviteScope == "managers" && !a.isManager() {
			return nil, httpx.ErrForbidden
		}
	} else if !a.isManager() {
		return nil, httpx.ErrForbidden
	}
	ids := uniqueIDs(userIDs, uuid.Nil)
	if len(ids) == 0 || len(ids) > 500 {
		return nil, httpx.Invalid("user_ids", "give between 1 and 500 users")
	}
	var added []uuid.UUID
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if err := s.checkNewMembers(ctx, tx, p, ids); err != nil {
			return err
		}
		for _, u := range ids {
			ok, err := addMemberTx(ctx, tx, id, u, "member")
			if err != nil {
				return err
			}
			if ok {
				added = append(added, u)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, u := range added {
		s.pushMembership(ctx, id, u, "joined")
	}
	if len(added) > 0 {
		s.pushConversationUpdated(ctx, id)
	}
	if added == nil {
		added = []uuid.UUID{}
	}
	return added, nil
}

func (s *Server) hRemoveMember(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	uid, err := pathUUID(r, "user_id")
	if err != nil {
		return err
	}
	a, err := s.access(r.Context(), s.pool, id, p)
	if err != nil {
		return err
	}
	if !a.conv.isChannel() {
		return httpx.E(409, "CONVERSATION_MEMBERS_FIXED", "members of direct messages and groups are fixed")
	}
	if !a.isManager() {
		if a.member {
			return httpx.ErrForbidden
		}
		return httpx.E(403, "NOT_A_MEMBER", "you are not a member of this conversation")
	}
	var removed bool
	if err := s.tx(r.Context(), func(tx pgx.Tx) (err error) { removed, err = removeMemberTx(r.Context(), tx, id, uid); return err }); err != nil {
		return err
	}
	if removed {
		s.pushMembership(r.Context(), id, uid, "removed")
		s.pushConversationUpdated(r.Context(), id)
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) hSetMemberRole(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	uid, err := pathUUID(r, "user_id")
	if err != nil {
		return err
	}
	var in struct {
		Role string `json:"role"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if in.Role != "member" && in.Role != "manager" {
		return httpx.Invalid("role", "role must be member or manager")
	}
	a, err := s.access(r.Context(), s.pool, id, p)
	if err != nil {
		return err
	}
	if !a.conv.isChannel() {
		return httpx.E(409, "CONVERSATION_MEMBERS_FIXED", "only channels have managers")
	}
	if !a.isManager() {
		return httpx.ErrForbidden
	}
	if in.Role == "manager" {
		if g, err := s.guestIDs(r.Context(), s.pool, []uuid.UUID{uid}); err != nil {
			return err
		} else if g[uid] {
			return httpx.E(403, "GUEST_FORBIDDEN", "a guest cannot manage a channel")
		}
	}
	ct, err := s.pool.Exec(r.Context(), `UPDATE conversation_members SET role=$3, change_seq=next_change_seq() WHERE conversation_id=$1 AND user_id=$2 AND left_at IS NULL`, id, uid, in.Role)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return httpx.ErrNotFound
	}
	s.pushMembership(r.Context(), id, uid, "role_changed")
	httpx.WriteJSON(w, 200, map[string]any{"user_id": uid, "role": in.Role})
	return nil
}

func (s *Server) setArchived(w http.ResponseWriter, r *http.Request, p *Principal, archive bool) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	a, err := s.access(r.Context(), s.pool, id, p)
	if err != nil {
		return err
	}
	if !a.conv.isChannel() || !a.isManager() {
		if a.member || !a.conv.isChannel() {
			return httpx.ErrForbidden
		}
		return httpx.E(403, "NOT_A_MEMBER", "you are not a member of this conversation")
	}
	if err := s.archiveConv(r.Context(), id, archive); err != nil {
		return err
	}
	c, _ := s.getConv(r.Context(), s.pool, id)
	cj, err := s.convJSON(r.Context(), s.pool, c)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"conversation": cj})
	return nil
}

func (s *Server) archiveConv(ctx context.Context, id uuid.UUID, archive bool) error {
	q := `UPDATE conversations SET archived_at=NULL, change_seq=next_change_seq(), updated_at=now() WHERE id=$1`
	if archive {
		q = `UPDATE conversations SET archived_at=COALESCE(archived_at, now()), change_seq=next_change_seq(), updated_at=now() WHERE id=$1`
	}
	if _, err := s.pool.Exec(ctx, q, id); err != nil {
		return err
	}
	s.pushConversationUpdated(ctx, id)
	return nil
}

func (s *Server) hArchive(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.setArchived(w, r, p, true)
}
func (s *Server) hUnarchive(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.setArchived(w, r, p, false)
}

func (s *Server) hConvert(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	a, err := s.access(r.Context(), s.pool, id, p)
	if err != nil {
		return err
	}
	if err := a.requireNotGuest(); err != nil {
		return err
	}
	if a.conv.Type != "group_dm" || !a.member {
		return httpx.E(400, "VALIDATION_FAILED", "only a group you belong to can be converted")
	}
	name, err := normChannelName(in.Name)
	if err != nil {
		return err
	}
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE conversations SET type='private_channel', name=$2, change_seq=next_change_seq(), updated_at=now() WHERE id=$1`, id, name); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `UPDATE conversation_members SET role='manager' WHERE conversation_id=$1 AND user_id=$2`, id, p.UserID)
		return err
	})
	if err != nil {
		if isUnique(err, "") {
			return httpx.E(409, "CHANNEL_NAME_TAKEN", "channel name is already taken")
		}
		return err
	}
	s.pushConversationUpdated(r.Context(), id)
	c, _ := s.getConv(r.Context(), s.pool, id)
	cj, err := s.convJSON(r.Context(), s.pool, c)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"conversation": cj})
	return nil
}

func (s *Server) hPatchMembership(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		NotifyLevel *string `json:"notify_level"`
		Muted       *bool   `json:"muted"`
		Starred     *bool   `json:"starred"`
		Hidden      *bool   `json:"hidden"`
		// a section of mine, or null to put the conversation back in its built-in group
		SectionID json.RawMessage `json:"section_id"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if in.NotifyLevel != nil {
		switch *in.NotifyLevel {
		case "default", "all", "mentions", "none":
		default:
			return httpx.Invalid("notify_level", "notify_level must be default, all, mentions or none")
		}
	}
	a, err := s.access(r.Context(), s.pool, id, p)
	if err != nil {
		return err
	}
	if !a.member {
		return httpx.E(403, "NOT_A_MEMBER", "you are not a member of this conversation")
	}
	setSection, section, err := s.parseSectionRef(r.Context(), p, in.SectionID)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(r.Context(), `UPDATE conversation_members SET notify_level=COALESCE($3,notify_level), muted=COALESCE($4,muted),
		starred=COALESCE($5,starred), hidden=COALESCE($6,hidden), section_id=CASE WHEN $7 THEN $8 ELSE section_id END,
		change_seq=next_change_seq() WHERE conversation_id=$1 AND user_id=$2`,
		id, p.UserID, in.NotifyLevel, in.Muted, in.Starred, in.Hidden, setSection, section)
	if err != nil {
		return err
	}
	a, err = s.access(r.Context(), s.pool, id, p)
	if err != nil {
		return err
	}
	s.pushMembership(r.Context(), id, p.UserID, "settings")
	httpx.WriteJSON(w, 200, map[string]any{"membership": a.mem.json()})
	return nil
}

func (s *Server) readPosition(w http.ResponseWriter, r *http.Request, p *Principal, unread bool) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		LastReadSeq *int64 `json:"last_read_seq"`
		FromSeq     *int64 `json:"from_seq"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	a, err := s.access(r.Context(), s.pool, id, p)
	if err != nil {
		return err
	}
	if !a.member { // guests included: a read position is the reader's own state
		return httpx.E(403, "NOT_A_MEMBER", "you are not a member of this conversation")
	}
	var changed bool
	if unread {
		if in.FromSeq == nil || *in.FromSeq < 1 {
			return httpx.Invalid("from_seq", "from_seq must be >= 1")
		}
		target := *in.FromSeq - 1
		if target > a.conv.LastSeq {
			target = a.conv.LastSeq
		}
		ct, err := s.pool.Exec(r.Context(), `UPDATE conversation_members SET last_read_seq=$3, change_seq=next_change_seq()
			WHERE conversation_id=$1 AND user_id=$2 AND last_read_seq<>$3`, id, p.UserID, target)
		if err != nil {
			return err
		}
		changed = ct.RowsAffected() > 0
	} else {
		if in.LastReadSeq == nil || *in.LastReadSeq < 0 {
			return httpx.Invalid("last_read_seq", "last_read_seq must be >= 0")
		}
		target := min(*in.LastReadSeq, a.conv.LastSeq)
		// the read position only moves forward here
		ct, err := s.pool.Exec(r.Context(), `UPDATE conversation_members SET last_read_seq=$3, change_seq=next_change_seq()
			WHERE conversation_id=$1 AND user_id=$2 AND last_read_seq<$3`, id, p.UserID, target)
		if err != nil {
			return err
		}
		changed = ct.RowsAffected() > 0
	}
	a, err = s.access(r.Context(), s.pool, id, p)
	if err != nil {
		return err
	}
	if changed {
		s.hub.SendToUsers([]string{p.UserID.String()}, realtime.Encode("read.updated", map[string]any{"conversation_id": id,
			"last_read_seq": a.mem.LastReadSeq, "unread_count": a.mem.Unread, "mention_count": a.mem.MentionCount}))
	}
	httpx.WriteJSON(w, 200, map[string]any{"last_read_seq": a.mem.LastReadSeq, "unread_count": a.mem.Unread, "mention_count": a.mem.MentionCount})
	return nil
}

func (s *Server) hRead(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.readPosition(w, r, p, false)
}
func (s *Server) hUnread(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.readPosition(w, r, p, true)
}
