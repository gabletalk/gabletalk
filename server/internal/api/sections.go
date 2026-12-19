package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/httpx"
	"server/internal/realtime"
)

// Custom sidebar sections: a user's own named groups. A conversation is put in
// one with PATCH /conversations/{id}/membership {section_id}; membership sync carries that, so the
// sections themselves only need their own small list (GET /me/sidebar/sections, refreshed by the
// client on every sync and by sidebar.updated).

const (
	maxSections       = 50
	maxSectionNameLen = 40
)

type sectionRow struct {
	ID       uuid.UUID
	Name     string
	Position int
}

func (s *Server) listSections(ctx context.Context, uid uuid.UUID) ([]map[string]any, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, position FROM sidebar_sections WHERE user_id=$1 ORDER BY position, created_at, id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var r sectionRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Position); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": r.ID, "name": r.Name, "position": r.Position})
	}
	return out, rows.Err()
}

// pushSections sends the whole (small) list to all of the user's connections.
func (s *Server) pushSections(ctx context.Context, uid uuid.UUID) {
	list, err := s.listSections(context.WithoutCancel(ctx), uid)
	if err != nil {
		return
	}
	s.hub.SendToUsers([]string{uid.String()}, realtime.Encode("sidebar.updated", map[string]any{"sections": list}))
}

func sectionName(raw string) (string, error) {
	n := strings.TrimSpace(spaces.ReplaceAllString(raw, " "))
	if n == "" || utf8.RuneCountInString(n) > maxSectionNameLen {
		return "", httpx.Invalid("name", "name must be 1-40 characters")
	}
	return n, nil
}

// parseSectionRef reads the section_id of a membership patch: absent (no change), null (back to the
// built-in group) or the id of one of the caller's sections; someone else's is NOT_FOUND.
func (s *Server) parseSectionRef(ctx context.Context, p *Principal, raw json.RawMessage) (set bool, id *uuid.UUID, err error) {
	if len(raw) == 0 {
		return false, nil, nil
	}
	if string(raw) == "null" {
		return true, nil, nil
	}
	var v uuid.UUID
	if json.Unmarshal(raw, &v) != nil {
		return false, nil, httpx.Invalid("section_id", "section_id must be a section id or null")
	}
	var ok bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sidebar_sections WHERE id=$1 AND user_id=$2)`, v, p.UserID).Scan(&ok); err != nil {
		return false, nil, err
	}
	if !ok {
		return false, nil, httpx.E(404, "NOT_FOUND", "no such section")
	}
	return true, &v, nil
}

func (s *Server) hListSections(w http.ResponseWriter, r *http.Request, p *Principal) error {
	list, err := s.listSections(r.Context(), p.UserID)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": list})
	return nil
}

func (s *Server) hCreateSection(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	name, err := sectionName(in.Name)
	if err != nil {
		return err
	}
	ctx := r.Context()
	sec := sectionRow{ID: newID(), Name: name}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('sections:' || $1::text))`, p.UserID); err != nil {
			return err
		}
		var n, next int
		if err := tx.QueryRow(ctx, `SELECT count(*), COALESCE(max(position)+1, 0) FROM sidebar_sections WHERE user_id=$1`, p.UserID).Scan(&n, &next); err != nil {
			return err
		}
		if n >= maxSections {
			return httpx.E(409, "TOO_MANY_SECTIONS", "at most 50 sections")
		}
		sec.Position = next
		_, err := tx.Exec(ctx, `INSERT INTO sidebar_sections (id, user_id, name, position) VALUES ($1,$2,$3,$4)`, sec.ID, p.UserID, sec.Name, sec.Position)
		return err
	})
	if err != nil {
		return err
	}
	s.pushSections(ctx, p.UserID)
	httpx.WriteJSON(w, 201, map[string]any{"section": map[string]any{"id": sec.ID, "name": sec.Name, "position": sec.Position}})
	return nil
}

// hPatchSection renames a section.
func (s *Server) hPatchSection(w http.ResponseWriter, r *http.Request, p *Principal) error {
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
	name, err := sectionName(in.Name)
	if err != nil {
		return err
	}
	var sec sectionRow
	err = s.pool.QueryRow(r.Context(), `UPDATE sidebar_sections SET name=$3 WHERE id=$1 AND user_id=$2 RETURNING id, name, position`, id, p.UserID, name).
		Scan(&sec.ID, &sec.Name, &sec.Position)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrNotFound
	}
	if err != nil {
		return err
	}
	s.pushSections(r.Context(), p.UserID)
	httpx.WriteJSON(w, 200, map[string]any{"section": map[string]any{"id": sec.ID, "name": sec.Name, "position": sec.Position}})
	return nil
}

// hOrderSections sets the order: ids must be exactly my sections, each once.
func (s *Server) hOrderSections(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct {
		IDs []uuid.UUID `json:"ids"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('sections:' || $1::text))`, p.UserID); err != nil {
			return err
		}
		mine := map[uuid.UUID]bool{}
		rows, err := tx.Query(ctx, `SELECT id FROM sidebar_sections WHERE user_id=$1`, p.UserID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			mine[id] = true
		}
		rows.Close()
		seen := map[uuid.UUID]bool{}
		for _, id := range in.IDs {
			if !mine[id] || seen[id] {
				return httpx.Invalid("ids", "ids must list each of your sections exactly once")
			}
			seen[id] = true
		}
		if len(seen) != len(mine) {
			return httpx.Invalid("ids", "ids must list each of your sections exactly once")
		}
		_, err = tx.Exec(ctx, `UPDATE sidebar_sections s SET position=o.n - 1 FROM unnest($2::uuid[]) WITH ORDINALITY o(id, n)
			WHERE s.id=o.id AND s.user_id=$1`, p.UserID, in.IDs)
		return err
	})
	if err != nil {
		return err
	}
	list, err := s.listSections(ctx, p.UserID)
	if err != nil {
		return err
	}
	s.hub.SendToUsers([]string{p.UserID.String()}, realtime.Encode("sidebar.updated", map[string]any{"sections": list}))
	httpx.WriteJSON(w, 200, map[string]any{"items": list})
	return nil
}

// hDeleteSection removes a section; its conversations go back to their built-in groups.
func (s *Server) hDeleteSection(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	var moved []uuid.UUID
	err = s.tx(ctx, func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sidebar_sections WHERE id=$1 AND user_id=$2)`, id, p.UserID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return httpx.ErrNotFound
		}
		rows, err := tx.Query(ctx, `UPDATE conversation_members SET section_id=NULL, change_seq=next_change_seq()
			WHERE user_id=$1 AND section_id=$2 RETURNING conversation_id`, p.UserID, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var c uuid.UUID
			if err := rows.Scan(&c); err != nil {
				rows.Close()
				return err
			}
			moved = append(moved, c)
		}
		rows.Close()
		_, err = tx.Exec(ctx, `DELETE FROM sidebar_sections WHERE id=$1 AND user_id=$2`, id, p.UserID)
		return err
	})
	if err != nil {
		return err
	}
	for _, c := range moved {
		s.pushMembership(ctx, c, p.UserID, "settings")
	}
	s.pushSections(ctx, p.UserID)
	w.WriteHeader(204)
	return nil
}
