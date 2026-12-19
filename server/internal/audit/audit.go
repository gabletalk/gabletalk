// Package audit writes the append-only audit log.
package audit

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Entry is one audit record. Details must never contain message bodies.
type Entry struct {
	ActorID    string
	ActorKind  string // user | system | cli
	Action     string
	TargetType string
	TargetID   string
	Result     string // ok | denied | error
	IP         string
	Details    map[string]any
}

// Logger writes entries.
type Logger struct{ pool *pgxpool.Pool }

// New returns a Logger.
func New(p *pgxpool.Pool) *Logger { return &Logger{pool: p} }

// Log appends an entry; failures are logged but never fail the request.
func (l *Logger) Log(ctx context.Context, e Entry) {
	if e.ActorKind == "" {
		e.ActorKind = "user"
	}
	if e.Result == "" {
		e.Result = "ok"
	}
	if e.Details == nil {
		e.Details = map[string]any{}
	}
	det, _ := json.Marshal(e.Details)
	var actor, tt, tid, ip *string
	if e.ActorID != "" {
		actor = &e.ActorID
	}
	if e.TargetType != "" {
		tt = &e.TargetType
	}
	if e.TargetID != "" {
		tid = &e.TargetID
	}
	if m := MaskIP(e.IP); m != "" {
		ip = &m
	}
	_, err := l.pool.Exec(ctx, `INSERT INTO audit_log (actor_id, actor_kind, action, target_type, target_id, result, ip_masked, details)
		VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8)`, actor, e.ActorKind, e.Action, tt, tid, e.Result, ip, det)
	if err != nil {
		slog.Error("audit write failed", "action", e.Action, "err", err)
	}
}

// MaskIP zeroes the host part of an address.
func MaskIP(s string) string {
	if s == "" {
		return ""
	}
	ip := net.ParseIP(s)
	if ip == nil {
		return ""
	}
	if v4 := ip.To4(); v4 != nil {
		return net.IPv4(v4[0], v4[1], v4[2], 0).String()
	}
	parts := strings.Split(ip.String(), ":")
	if len(parts) > 3 {
		parts = parts[:3]
	}
	return strings.Join(parts, ":") + "::"
}

// ClientIP returns the caller address; X-Forwarded-For is trusted only when
// the direct peer is a loopback or private address (the reverse proxy).
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip != nil && (ip.IsLoopback() || ip.IsPrivate()) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if c := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(c) != nil {
				return c
			}
		}
	}
	return host
}
