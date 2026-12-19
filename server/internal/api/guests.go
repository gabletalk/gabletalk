package api

import (
	"context"

	"github.com/google/uuid"

	"server/internal/httpx"
)

// Guest accounts. A guest is an
// outside person (customer, contractor) who may use only the conversations
// they were added to. The rules, all enforced here on the server:
//
//   - reading: member conversations only; public channels are not readable,
//     browsable, joinable or subscribable without membership (access,
//     canReadConv, search, saved, reminders, drafts, push);
//   - people: a guest sees only themselves and the people who share a
//     conversation with them (users, presence, DMs);
//   - acting: guests post, reply, react, forward between their own
//     conversations and leave; they never create channels or group DMs,
//     manage a conversation (rename, topic, members, pins, archive, convert),
//     mention everyone, invite, or create webhooks;
//   - who adds them: only admins and owners invite guests (email-bound,
//     single-use, with at least one channel) and add them to conversations;
//     members can open a DM with a guest they already share a conversation with;
//   - the switch: workspace setting guest_accounts (default off). While it is
//     off nobody can invite guests and every guest is locked out at once
//     (sign-in and every session), without deleting anything.

var (
	errGuestsDisabled = httpx.E(403, "GUESTS_DISABLED", "guest accounts are turned off in this workspace")
	errGuestForbidden = httpx.E(403, "GUEST_FORBIDDEN", "guest accounts cannot do this")
)

// guestSeesUserSQL is the condition "the guest $g can see the user in column
// col": themselves, or someone with a membership row (current or past) in a
// conversation the guest is currently a member of. Past rows keep the names of
// people who wrote earlier messages there.
func guestSeesUserSQL(g, col string) string {
	return `(` + col + ` = ` + g + ` OR EXISTS (SELECT 1 FROM conversation_members gm
		JOIN conversation_members om ON om.conversation_id = gm.conversation_id
		WHERE gm.user_id = ` + g + ` AND gm.left_at IS NULL AND om.user_id = ` + col + `))`
}

// canSeeUser reports whether p may see the user (always true for non-guests).
func (s *Server) canSeeUser(ctx context.Context, p *Principal, other uuid.UUID) bool {
	if !p.IsGuest() || other == p.UserID {
		return true
	}
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT `+guestSeesUserSQL("$1", "$2::uuid"), p.UserID, other).Scan(&ok)
	return err == nil && ok
}

// visibleUsers keeps the ids p may see, in order.
func (s *Server) visibleUsers(ctx context.Context, p *Principal, ids []uuid.UUID) []uuid.UUID {
	if !p.IsGuest() || len(ids) == 0 {
		return ids
	}
	rows, err := s.pool.Query(ctx, `SELECT u FROM unnest($2::uuid[]) u WHERE `+guestSeesUserSQL("$1", "u"), p.UserID, ids)
	if err != nil {
		return nil
	}
	defer rows.Close()
	ok := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		if rows.Scan(&id) == nil {
			ok[id] = true
		}
	}
	var out []uuid.UUID
	for _, id := range ids {
		if ok[id] {
			out = append(out, id)
		}
	}
	return out
}

// usersAreGuests reports which of ids are guest accounts.
func (s *Server) guestIDs(ctx context.Context, q querier, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT id FROM users WHERE id = ANY($1) AND role = 'guest'`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// lockOutGuests closes every open guest connection right after guest accounts
// are turned off; their next request is refused by authenticate.
func (s *Server) lockOutGuests(ctx context.Context) {
	rows, err := s.pool.Query(ctx, `SELECT id::text FROM users WHERE role='guest'`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			s.hub.CloseUser(id, 4401, "guest accounts are turned off")
		}
	}
}

// shareConversation reports whether two users are both current members of some conversation.
func (s *Server) shareConversation(ctx context.Context, a, b uuid.UUID) bool {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM conversation_members x JOIN conversation_members y ON y.conversation_id = x.conversation_id
		WHERE x.user_id=$1 AND x.left_at IS NULL AND y.user_id=$2 AND y.left_at IS NULL)`, a, b).Scan(&ok)
	return err == nil && ok
}
