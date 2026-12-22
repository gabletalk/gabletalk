package api

// OAuth 2.1 authorization server for the MCP endpoint.
//
// The server is both the resource server (/mcp, mcp.go) and the authorization server
// for it. Clients are public (PKCE S256, no secret) and are identified in one of three
// ways: a Client ID Metadata Document (client_id is an https URL that is fetched), RFC 7591
// dynamic registration (deprecated by the MCP spec, kept for older clients) or an entry the
// owner added. Tokens are opaque random strings; only their SHA-256 is stored.
//
// Everything here answers 404 while the owner has not turned MCP on (mcp_access=off).

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/audit"
	"server/internal/auth"
	"server/internal/httpx"
	"server/internal/linkpreview"
)

const (
	scopeMCPRead  = "mcp:read"
	scopeMCPWrite = "mcp:write"

	accessTokenPrefix   = "oat_"
	refreshTokenPrefix  = "ort_"
	personalTokenPrefix = "pat_"
	dynamicClientPrefix = "dyn_"
	ownerClientPrefix   = "reg_"

	accessTokenTTL  = time.Hour
	refreshTokenTTL = 30 * 24 * time.Hour
	authCodeTTL     = time.Minute
	authRequestTTL  = 10 * time.Minute

	maxClientDocBytes = 16 << 10
	maxRedirectURIs   = 10
)

// consentPath is the web client's consent page (apps/web, ConnectPage).
const consentPath = "/connect/authorize"

func (s *Server) mcpIssuer() string   { return s.cfg.PublicURL }
func (s *Server) mcpResource() string { return s.cfg.PublicURL + "/mcp" }

// mcpOn reports whether the owner turned the MCP service on.
func (s *Server) mcpOn(ctx context.Context) bool { return s.Settings(ctx).MCPAccess != "off" }

// mcpWorkspace is the "mcp" object of GET /workspace: members see whether AI apps may be
// connected and what they can read (the notice on the privacy page).
func (s *Server) mcpWorkspace(st Settings) map[string]any {
	return map[string]any{"access": st.MCPAccess, "conversation_scope": st.MCPConversationScope,
		"personal_tokens": st.MCPPersonalTokens, "enabled_at": st.MCPEnabledAt, "url": s.mcpResource()}
}

// grantedScopes caps requested scopes by the workspace setting: mcp:write needs read_write.
func grantedScopes(requested []string, access string) []string {
	out := []string{scopeMCPRead}
	if slices.Contains(requested, scopeMCPWrite) && access == "read_write" {
		out = append(out, scopeMCPWrite)
	}
	return out
}

// parseScopes keeps the scopes this server knows; an empty or unknown request means read.
func parseScopes(raw string) []string {
	out := []string{}
	for _, sc := range strings.Fields(raw) {
		if (sc == scopeMCPRead || sc == scopeMCPWrite) && !slices.Contains(out, sc) {
			out = append(out, sc)
		}
	}
	if len(out) == 0 {
		out = []string{scopeMCPRead}
	}
	return out
}

// ---------------------------------------------------------------- CORS and metadata

// publicCORS lets browser-based MCP clients read the metadata and call the token,
// registration and MCP endpoints. They authenticate with bearer tokens, never cookies.
func publicCORS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Mcp-Protocol-Version, Mcp-Method, Mcp-Name, Mcp-Session-Id, Last-Event-ID")
		h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		h.Set("Access-Control-Expose-Headers", "WWW-Authenticate, Mcp-Session-Id")
		if r.Method == http.MethodOptions {
			w.WriteHeader(204)
			return
		}
		next(w, r)
	}
}

// corsPreflight answers CORS preflight requests for the public MCP and OAuth endpoints.
func corsPreflight(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions && (r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, "/oauth/") ||
			strings.HasPrefix(r.URL.Path, "/.well-known/oauth-")) {
			publicCORS(func(http.ResponseWriter, *http.Request) {})(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) mcpRoutes(r interface {
	Get(string, http.HandlerFunc)
	Post(string, http.HandlerFunc)
}) {
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		r.Get(p, publicCORS(s.hProtectedResourceMetadata))
	}
	r.Get("/.well-known/oauth-authorization-server", publicCORS(s.hAuthServerMetadata))
	r.Get("/oauth/authorize", s.hAuthorize)
	r.Post("/oauth/token", publicCORS(s.hToken))
	r.Post("/oauth/revoke", publicCORS(s.hRevokeToken))
	r.Post("/oauth/register", publicCORS(s.hRegisterClient))
	r.Post("/mcp", publicCORS(s.hMCP))
	r.Get("/mcp", publicCORS(s.hMCP))
}

func (s *Server) hProtectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	if !s.mcpOn(r.Context()) {
		httpx.WriteError(w, httpx.ErrNotFound, requestID(r))
		return
	}
	httpx.WriteJSON(w, 200, map[string]any{
		"resource":                 s.mcpResource(),
		"authorization_servers":    []string{s.mcpIssuer()},
		"scopes_supported":         []string{scopeMCPRead, scopeMCPWrite},
		"bearer_methods_supported": []string{"header"},
	})
}

func (s *Server) hAuthServerMetadata(w http.ResponseWriter, r *http.Request) {
	st := s.Settings(r.Context())
	if st.MCPAccess == "off" {
		httpx.WriteError(w, httpx.ErrNotFound, requestID(r))
		return
	}
	iss := s.mcpIssuer()
	md := map[string]any{
		"issuer":                                         iss,
		"authorization_endpoint":                         iss + "/oauth/authorize",
		"token_endpoint":                                 iss + "/oauth/token",
		"revocation_endpoint":                            iss + "/oauth/revoke",
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"scopes_supported":                               []string{scopeMCPRead, scopeMCPWrite},
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	}
	if st.MCPClientRegistration == "open" {
		md["registration_endpoint"] = iss + "/oauth/register"
	}
	httpx.WriteJSON(w, 200, md)
}

// ---------------------------------------------------------------- clients

type oauthClient struct {
	ID           uuid.UUID
	ClientID     string
	Kind         string
	Name         string
	RedirectURIs []string
	StaleAt      *time.Time
	Allowed      bool
	Blocked      *time.Time
}

func (c *oauthClient) host() string {
	if u, err := url.Parse(c.ClientID); err == nil && c.Kind == "metadata" {
		return u.Host
	}
	return ""
}

var errUnknownClient = errors.New("oauth: unknown client")

const clientCols = `id, client_id, kind, name, redirect_uris, stale_at, allowed, blocked_at`

func scanClient(row pgx.Row) (*oauthClient, error) {
	var c oauthClient
	err := row.Scan(&c.ID, &c.ClientID, &c.Kind, &c.Name, &c.RedirectURIs, &c.StaleAt, &c.Allowed, &c.Blocked)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errUnknownClient
	}
	return &c, err
}

// usable says whether the workspace's registration policy lets this client in.
func (c *oauthClient) usable(st Settings) bool {
	if c.Blocked != nil {
		return false
	}
	return st.MCPClientRegistration == "open" || c.Kind == "registered" || c.Allowed
}

// resolveClient finds a client by its client_id. An https client_id is a metadata
// document: it is fetched (and cached) so the redirect URIs come from the client's own site.
func (s *Server) resolveClient(ctx context.Context, clientID string) (*oauthClient, error) {
	c, err := scanClient(s.pool.QueryRow(ctx, `SELECT `+clientCols+` FROM oauth_clients WHERE client_id=$1`, clientID))
	if err != nil && !errors.Is(err, errUnknownClient) {
		return nil, err
	}
	if !strings.HasPrefix(clientID, "https://") {
		return c, err // dynamic or owner-registered; errUnknownClient when absent
	}
	if c != nil && c.StaleAt != nil && time.Now().Before(*c.StaleAt) {
		return c, nil
	}
	doc, maxAge, ferr := s.fetchClientDoc(ctx, clientID)
	if ferr != nil {
		return nil, fmt.Errorf("%w: %v", errUnknownClient, ferr)
	}
	stale := time.Now().Add(maxAge)
	return scanClient(s.pool.QueryRow(ctx, `INSERT INTO oauth_clients (id, client_id, kind, name, redirect_uris, fetched_at, stale_at)
		VALUES ($1,$2,'metadata',$3,$4,now(),$5)
		ON CONFLICT (client_id) DO UPDATE SET name=EXCLUDED.name, redirect_uris=EXCLUDED.redirect_uris, fetched_at=now(), stale_at=EXCLUDED.stale_at
		RETURNING `+clientCols, newID(), clientID, doc.Name, doc.RedirectURIs, stale))
}

type clientDoc struct {
	Name         string
	RedirectURIs []string
}

// validClientMetadata checks the fields shared by metadata documents and registrations.
func validClientMetadata(name string, redirects []string, fallbackName string) (*clientDoc, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = fallbackName
	}
	if !utf8.ValidString(name) || len([]rune(name)) > 100 {
		return nil, errors.New("client_name must be at most 100 characters")
	}
	if len(redirects) == 0 || len(redirects) > maxRedirectURIs {
		return nil, errors.New("redirect_uris must list 1-10 URIs")
	}
	for _, u := range redirects {
		if !validRedirectURI(u) {
			return nil, fmt.Errorf("redirect URI %q must use https or a localhost address", u)
		}
	}
	return &clientDoc{Name: name, RedirectURIs: redirects}, nil
}

// validRedirectURI: https anywhere, or http on a loopback host (MCP spec: localhost or HTTPS).
func validRedirectURI(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || len(raw) > 2000 {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		return isLoopbackHost(u.Hostname())
	}
	return false
}

func isLoopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(h)
	return err == nil && a.IsLoopback()
}

// redirectAllowed compares exactly, except that a loopback redirect may use any port
// (RFC 8252 §7.3: native apps pick a free port at run time).
func redirectAllowed(registered []string, got string) bool {
	if slices.Contains(registered, got) {
		return true
	}
	g, err := url.Parse(got)
	if err != nil || g.Scheme != "http" || !isLoopbackHost(g.Hostname()) {
		return false
	}
	for _, r := range registered {
		u, err := url.Parse(r)
		if err == nil && u.Scheme == "http" && u.Hostname() == g.Hostname() && u.Path == g.Path && u.RawQuery == g.RawQuery {
			return true
		}
	}
	return false
}

func localhostOnly(uris []string) bool {
	for _, raw := range uris {
		if u, err := url.Parse(raw); err != nil || !isLoopbackHost(u.Hostname()) {
			return false
		}
	}
	return true
}

// clientDocFetch fetches a metadata document; tests replace it to reach a local server.
var clientDocFetch = defaultClientDocFetch

var clientDocHTTP = func() *http.Client {
	d := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || ap.Port() != 443 || !linkpreview.PublicIP(ap.Addr()) {
			return linkpreview.ErrBlocked
		}
		return nil
	}}
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, TLSHandshakeTimeout: 5 * time.Second,
			ResponseHeaderTimeout: 5 * time.Second, MaxResponseHeaderBytes: 16 << 10},
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirects are not followed") },
	}
}()

// defaultClientDocFetch: https on port 443 to a public address only, no redirects,
// 5 seconds, 16 KB (SSRF).
func defaultClientDocFetch(ctx context.Context, rawURL string) ([]byte, http.Header, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") || u.Path == "" || u.Path == "/" || u.Fragment != "" {
		return nil, nil, errors.New("client_id must be an https URL with a path")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := clientDocHTTP.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != 200 {
		return nil, nil, fmt.Errorf("status %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxClientDocBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if len(body) > maxClientDocBytes {
		return nil, nil, errors.New("document too large")
	}
	return body, res.Header, nil
}

// fetchClientDoc returns a validated metadata document and how long to cache it
// (Cache-Control max-age, between 5 minutes and 24 hours; 1 hour without one).
func (s *Server) fetchClientDoc(ctx context.Context, clientID string) (*clientDoc, time.Duration, error) {
	body, hdr, err := clientDocFetch(ctx, clientID)
	if err != nil {
		return nil, 0, err
	}
	var m struct {
		ClientID     string   `json:"client_id"`
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, 0, errors.New("document is not JSON")
	}
	if m.ClientID != clientID {
		return nil, 0, errors.New("client_id in the document does not match its URL")
	}
	host := ""
	if u, err := url.Parse(clientID); err == nil {
		host = u.Host
	}
	doc, err := validClientMetadata(m.ClientName, m.RedirectURIs, host)
	if err != nil {
		return nil, 0, err
	}
	age := time.Hour
	for _, part := range strings.Split(hdr.Get("Cache-Control"), ",") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(part), "max-age="); ok {
			if n, err := strconv.Atoi(v); err == nil {
				age = time.Duration(n) * time.Second
			}
		}
	}
	age = min(max(age, 5*time.Minute), 24*time.Hour)
	return doc, age, nil
}

// ---------------------------------------------------------------- authorization endpoint

// oauthRedirect builds redirect_uri?params, keeping any query the client registered.
func oauthRedirect(base string, params url.Values) string {
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	q := u.Query()
	for k, v := range params {
		q[k] = v
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// hAuthorize validates the request and sends the browser to the consent page. Problems
// with the client or its redirect URI are shown on our own page (never redirected to an
// unverified address); everything else goes back to the client as an OAuth error.
func (s *Server) hAuthorize(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st := s.Settings(ctx)
	if st.MCPAccess == "off" {
		httpx.WriteError(w, httpx.ErrNotFound, requestID(r))
		return
	}
	q := r.URL.Query()
	own := func(code string) { http.Redirect(w, r, consentPath+"?error="+url.QueryEscape(code), http.StatusFound) }
	if err := s.limitHit(w, "oauth-authz:"+audit.ClientIP(r), 60, time.Minute); err != nil {
		own("rate_limited")
		return
	}
	c, err := s.resolveClient(ctx, q.Get("client_id"))
	if err != nil {
		own("invalid_client")
		return
	}
	if !c.usable(st) {
		own("client_not_allowed")
		return
	}
	redirect := q.Get("redirect_uri")
	if redirect == "" && len(c.RedirectURIs) == 1 {
		redirect = c.RedirectURIs[0]
	}
	if !redirectAllowed(c.RedirectURIs, redirect) {
		own("invalid_redirect_uri")
		return
	}
	back := func(code, desc string) {
		p := url.Values{"error": {code}, "iss": {s.mcpIssuer()}}
		if desc != "" {
			p.Set("error_description", desc)
		}
		if st := q.Get("state"); st != "" {
			p.Set("state", st)
		}
		http.Redirect(w, r, oauthRedirect(redirect, p), http.StatusFound)
	}
	if q.Get("response_type") != "code" {
		back("unsupported_response_type", "only response_type=code is supported")
		return
	}
	challenge := q.Get("code_challenge")
	if q.Get("code_challenge_method") != "S256" || len(challenge) < 43 || len(challenge) > 128 {
		back("invalid_request", "PKCE with code_challenge_method=S256 is required")
		return
	}
	resource := q.Get("resource")
	if resource == "" {
		resource = s.mcpResource()
	}
	if strings.TrimRight(resource, "/") != s.mcpResource() {
		back("invalid_target", "unknown resource")
		return
	}
	state := q.Get("state")
	if len(state) > 1000 {
		back("invalid_request", "state is too long")
		return
	}
	id := newID()
	if _, err := s.pool.Exec(ctx, `INSERT INTO oauth_requests (id, client_id, redirect_uri, state, code_challenge, scopes, resource, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, id, c.ID, redirect, nilIfEmpty(state), challenge, parseScopes(q.Get("scope")),
		s.mcpResource(), time.Now().Add(authRequestTTL)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	http.Redirect(w, r, consentPath+"?request="+id.String(), http.StatusFound)
}

// ---------------------------------------------------------------- consent API (signed-in member)

var (
	errMCPOff       = httpx.E(404, "NOT_FOUND", "not found")
	errMCPGuest     = httpx.E(403, "MCP_NOT_ALLOWED", "guest accounts cannot connect AI apps")
	errOAuthRequest = httpx.E(404, "OAUTH_REQUEST_EXPIRED", "this authorization request has expired; start again from the AI app")
)

type oauthRequest struct {
	ID          uuid.UUID
	Client      *oauthClient
	RedirectURI string
	State       *string
	Challenge   string
	Scopes      []string
	Resource    string
}

func (s *Server) loadOAuthRequest(ctx context.Context, q querier, id uuid.UUID, lock bool) (*oauthRequest, error) {
	var o oauthRequest
	var cid uuid.UUID
	sql := `SELECT id, client_id, redirect_uri, state, code_challenge, scopes, resource FROM oauth_requests WHERE id=$1 AND expires_at > now()`
	if lock {
		sql += ` FOR UPDATE`
	}
	err := q.QueryRow(ctx, sql, id).Scan(&o.ID, &cid, &o.RedirectURI, &o.State, &o.Challenge, &o.Scopes, &o.Resource)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errOAuthRequest
	}
	if err != nil {
		return nil, err
	}
	o.Client, err = scanClient(q.QueryRow(ctx, `SELECT `+clientCols+` FROM oauth_clients WHERE id=$1`, cid))
	if errors.Is(err, errUnknownClient) {
		return nil, errOAuthRequest
	}
	return &o, err
}

func (s *Server) mcpMemberCheck(ctx context.Context, p *Principal) error {
	if !s.mcpOn(ctx) {
		return errMCPOff
	}
	if p.IsGuest() {
		return errMCPGuest
	}
	return nil
}

func (s *Server) hGetOAuthRequest(w http.ResponseWriter, r *http.Request, p *Principal) error {
	ctx := r.Context()
	if err := s.mcpMemberCheck(ctx, p); err != nil {
		return err
	}
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	o, err := s.loadOAuthRequest(ctx, s.pool, id, false)
	if err != nil {
		return err
	}
	st := s.Settings(ctx)
	if !o.Client.usable(st) {
		return httpx.E(403, "CLIENT_NOT_ALLOWED", "your organization does not allow this AI app")
	}
	ru, _ := url.Parse(o.RedirectURI)
	httpx.WriteJSON(w, 200, map[string]any{"request": map[string]any{
		"id":                 o.ID,
		"client":             clientJSON(o.Client),
		"redirect_host":      ru.Host,
		"localhost_only":     localhostOnly([]string{o.RedirectURI}),
		"scopes_requested":   o.Scopes,
		"scopes_granted":     grantedScopes(o.Scopes, st.MCPAccess),
		"conversation_scope": st.MCPConversationScope,
	}})
	return nil
}

func (s *Server) hDenyOAuthRequest(w http.ResponseWriter, r *http.Request, p *Principal) error {
	ctx := r.Context()
	if err := s.mcpMemberCheck(ctx, p); err != nil {
		return err
	}
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	o, err := s.loadOAuthRequest(ctx, s.pool, id, false)
	if err != nil {
		return err
	}
	_, _ = s.pool.Exec(ctx, `DELETE FROM oauth_requests WHERE id=$1`, id)
	params := url.Values{"error": {"access_denied"}, "iss": {s.mcpIssuer()}}
	if o.State != nil {
		params.Set("state", *o.State)
	}
	httpx.WriteJSON(w, 200, map[string]any{"redirect_to": oauthRedirect(o.RedirectURI, params)})
	return nil
}

// hApproveOAuthRequest records the employee's consent and returns where the browser goes
// next: the client's redirect URI with a one-time code.
func (s *Server) hApproveOAuthRequest(w http.ResponseWriter, r *http.Request, p *Principal) error {
	ctx := r.Context()
	if err := s.mcpMemberCheck(ctx, p); err != nil {
		return err
	}
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	st := s.Settings(ctx)
	code := auth.NewToken()
	var o *oauthRequest
	var scopes []string
	err = s.tx(ctx, func(tx pgx.Tx) error {
		var err error
		if o, err = s.loadOAuthRequest(ctx, tx, id, true); err != nil {
			return err
		}
		if !o.Client.usable(st) {
			return httpx.E(403, "CLIENT_NOT_ALLOWED", "your organization does not allow this AI app")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM oauth_requests WHERE id=$1`, id); err != nil {
			return err
		}
		scopes = grantedScopes(o.Scopes, st.MCPAccess)
		var gid uuid.UUID
		err = tx.QueryRow(ctx, `UPDATE oauth_grants SET scopes=$3 WHERE client_id=$1 AND user_id=$2 AND revoked_at IS NULL RETURNING id`,
			o.Client.ID, p.UserID, scopes).Scan(&gid)
		if errors.Is(err, pgx.ErrNoRows) {
			gid = newID()
			_, err = tx.Exec(ctx, `INSERT INTO oauth_grants (id, client_id, user_id, scopes) VALUES ($1,$2,$3,$4)`, gid, o.Client.ID, p.UserID, scopes)
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO oauth_codes (code_hash, grant_id, redirect_uri, code_challenge, resource, expires_at) VALUES ($1,$2,$3,$4,$5,$6)`,
			auth.HashToken(code), gid, o.RedirectURI, o.Challenge, o.Resource, time.Now().Add(authCodeTTL))
		return err
	})
	if err != nil {
		return err
	}
	s.auditReq(r, p, "mcp.grant", "oauth_client", o.Client.ID.String(), "ok", map[string]any{"client": o.Client.Name, "scopes": scopes})
	params := url.Values{"code": {code}, "iss": {s.mcpIssuer()}}
	if o.State != nil {
		params.Set("state", *o.State)
	}
	httpx.WriteJSON(w, 200, map[string]any{"redirect_to": oauthRedirect(o.RedirectURI, params)})
	return nil
}

// ---------------------------------------------------------------- token endpoint

// oauthError writes an RFC 6749 §5.2 error.
func oauthError(w http.ResponseWriter, status int, code, desc string) {
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, status, map[string]any{"error": code, "error_description": desc})
}

func pkceOK(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}

// issueTokens stores a new access and refresh token for a grant.
func issueTokens(ctx context.Context, tx pgx.Tx, grantID uuid.UUID, scopes []string, resource string) (access, refresh string, err error) {
	access, refresh = accessTokenPrefix+auth.NewToken(), refreshTokenPrefix+auth.NewToken()
	now := time.Now()
	for _, t := range []struct {
		kind, tok string
		ttl       time.Duration
	}{{"access", access, accessTokenTTL}, {"refresh", refresh, refreshTokenTTL}} {
		if _, err = tx.Exec(ctx, `INSERT INTO oauth_tokens (id, grant_id, kind, token_hash, scopes, resource, expires_at) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			newID(), grantID, t.kind, auth.HashToken(t.tok), scopes, resource, now.Add(t.ttl)); err != nil {
			return "", "", err
		}
	}
	return access, refresh, nil
}

// revokeGrant ends a grant and every token it issued (code replay, refresh token reuse,
// employee or owner revocation).
func revokeGrant(ctx context.Context, q querier, grantID uuid.UUID) {
	_, _ = q.Exec(ctx, `UPDATE oauth_grants SET revoked_at=now() WHERE id=$1 AND revoked_at IS NULL`, grantID)
	_, _ = q.Exec(ctx, `UPDATE oauth_tokens SET revoked_at=now() WHERE grant_id=$1 AND revoked_at IS NULL`, grantID)
}

type grantInfo struct {
	ID       uuid.UUID
	ClientID string
	UserID   uuid.UUID
	Scopes   []string
	Revoked  *time.Time
	Blocked  *time.Time
	Status   string
}

const grantInfoSQL = `SELECT g.id, c.client_id, g.user_id, g.scopes, g.revoked_at, c.blocked_at, u.status
	FROM oauth_grants g JOIN oauth_clients c ON c.id=g.client_id JOIN users u ON u.id=g.user_id WHERE g.id=$1`

func (s *Server) hToken(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !s.mcpOn(ctx) {
		httpx.WriteError(w, httpx.ErrNotFound, requestID(r))
		return
	}
	if err := s.limitHit(w, "oauth-token:"+audit.ClientIP(r), 120, time.Minute); err != nil {
		oauthError(w, 429, "slow_down", "too many requests")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		oauthError(w, 400, "invalid_request", "the body must be application/x-www-form-urlencoded")
		return
	}
	f := r.PostForm
	clientID := f.Get("client_id")
	if clientID == "" {
		oauthError(w, 401, "invalid_client", "client_id is required")
		return
	}
	if res := f.Get("resource"); res != "" && strings.TrimRight(res, "/") != s.mcpResource() {
		oauthError(w, 400, "invalid_target", "unknown resource")
		return
	}
	var access, refresh string
	var scopes []string
	oerr := func(code, desc string) error { return &oauthErr{code: code, desc: desc} }
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var gid uuid.UUID
		var resource string
		switch f.Get("grant_type") {
		case "authorization_code":
			var redirect, challenge string
			var expires time.Time
			var used *time.Time
			err := tx.QueryRow(ctx, `SELECT grant_id, redirect_uri, code_challenge, resource, expires_at, used_at FROM oauth_codes WHERE code_hash=$1 FOR UPDATE`,
				auth.HashToken(f.Get("code"))).Scan(&gid, &redirect, &challenge, &resource, &expires, &used)
			if errors.Is(err, pgx.ErrNoRows) {
				return oerr("invalid_grant", "unknown authorization code")
			}
			if err != nil {
				return err
			}
			if used != nil {
				revokeGrant(ctx, tx, gid) // a replayed code: treat the grant as compromised
				return oerr("invalid_grant", "authorization code already used")
			}
			if _, err := tx.Exec(ctx, `UPDATE oauth_codes SET used_at=now() WHERE code_hash=$1`, auth.HashToken(f.Get("code"))); err != nil {
				return err
			}
			if time.Now().After(expires) {
				return oerr("invalid_grant", "authorization code expired")
			}
			if f.Get("redirect_uri") != redirect {
				return oerr("invalid_grant", "redirect_uri does not match the authorization request")
			}
			if !pkceOK(f.Get("code_verifier"), challenge) {
				return oerr("invalid_grant", "code_verifier does not match code_challenge")
			}
		case "refresh_token":
			var kind string
			var expires time.Time
			var revoked *time.Time
			err := tx.QueryRow(ctx, `SELECT grant_id, kind, resource, expires_at, revoked_at FROM oauth_tokens WHERE token_hash=$1 FOR UPDATE`,
				auth.HashToken(f.Get("refresh_token"))).Scan(&gid, &kind, &resource, &expires, &revoked)
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && kind != "refresh") {
				return oerr("invalid_grant", "unknown refresh token")
			}
			if err != nil {
				return err
			}
			if revoked != nil {
				revokeGrant(ctx, tx, gid) // a rotated-out token came back: someone else has it
				return oerr("invalid_grant", "refresh token already used")
			}
			if time.Now().After(expires) {
				return oerr("invalid_grant", "refresh token expired")
			}
			if _, err := tx.Exec(ctx, `UPDATE oauth_tokens SET revoked_at=now() WHERE token_hash=$1`, auth.HashToken(f.Get("refresh_token"))); err != nil {
				return err
			}
		default:
			return oerr("unsupported_grant_type", "grant_type must be authorization_code or refresh_token")
		}
		var g grantInfo
		if err := tx.QueryRow(ctx, grantInfoSQL, gid).Scan(&g.ID, &g.ClientID, &g.UserID, &g.Scopes, &g.Revoked, &g.Blocked, &g.Status); err != nil {
			return err
		}
		if g.ClientID != clientID {
			return oerr("invalid_grant", "the grant belongs to another client")
		}
		if g.Revoked != nil || g.Blocked != nil || g.Status != "active" {
			return oerr("invalid_grant", "the authorization was revoked")
		}
		var err error
		scopes = g.Scopes
		access, refresh, err = issueTokens(ctx, tx, gid, scopes, resource)
		if err != nil {
			return err
		}
		_, _ = tx.Exec(ctx, `UPDATE oauth_grants SET last_used_at=now() WHERE id=$1`, gid)
		return nil
	})
	var oe *oauthErr
	if errors.As(err, &oe) {
		// the transaction is rolled back; replays and reuse revoke in their own statements
		if oe.code == "invalid_grant" {
			s.revokeAfterReuse(ctx, f)
		}
		oauthError(w, 400, oe.code, oe.desc)
		return
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, 200, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": int(accessTokenTTL.Seconds()),
		"refresh_token": refresh, "scope": strings.Join(scopes, " ")})
}

type oauthErr struct{ code, desc string }

func (e *oauthErr) Error() string { return e.code + ": " + e.desc }

// revokeAfterReuse repeats, outside the rolled-back transaction, the revocation a replayed
// code or a reused refresh token calls for.
func (s *Server) revokeAfterReuse(ctx context.Context, f url.Values) {
	var gid uuid.UUID
	switch f.Get("grant_type") {
	case "authorization_code":
		if s.pool.QueryRow(ctx, `SELECT grant_id FROM oauth_codes WHERE code_hash=$1 AND used_at IS NOT NULL`, auth.HashToken(f.Get("code"))).Scan(&gid) != nil {
			return
		}
		// mark it used too: a failed exchange (wrong verifier) must not be retried with the same code
		_, _ = s.pool.Exec(ctx, `UPDATE oauth_codes SET used_at=COALESCE(used_at, now()) WHERE code_hash=$1`, auth.HashToken(f.Get("code")))
	case "refresh_token":
		if s.pool.QueryRow(ctx, `SELECT grant_id FROM oauth_tokens WHERE token_hash=$1 AND kind='refresh' AND revoked_at IS NOT NULL`, auth.HashToken(f.Get("refresh_token"))).Scan(&gid) != nil {
			return
		}
	default:
		return
	}
	revokeGrant(ctx, s.pool, gid)
}

// hRevokeToken: RFC 7009. Revoking a refresh token ends the whole grant; an unknown token
// is not an error.
func (s *Server) hRevokeToken(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !s.mcpOn(ctx) {
		httpx.WriteError(w, httpx.ErrNotFound, requestID(r))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		oauthError(w, 400, "invalid_request", "the body must be application/x-www-form-urlencoded")
		return
	}
	tok, clientID := r.PostForm.Get("token"), r.PostForm.Get("client_id")
	var id, gid uuid.UUID
	var kind, owner string
	err := s.pool.QueryRow(ctx, `SELECT t.id, t.grant_id, t.kind, c.client_id FROM oauth_tokens t JOIN oauth_grants g ON g.id=t.grant_id
		JOIN oauth_clients c ON c.id=g.client_id WHERE t.token_hash=$1`, auth.HashToken(tok)).Scan(&id, &gid, &kind, &owner)
	if err == nil && (clientID == "" || clientID == owner) {
		if kind == "refresh" {
			revokeGrant(ctx, s.pool, gid)
		} else {
			_, _ = s.pool.Exec(ctx, `UPDATE oauth_tokens SET revoked_at=now() WHERE id=$1 AND revoked_at IS NULL`, id)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
}

// ---------------------------------------------------------------- dynamic registration (RFC 7591)

// hRegisterClient registers a public client. The MCP spec deprecated this in 2026-07-28 in
// favour of metadata documents; it stays for clients that have not moved.
func (s *Server) hRegisterClient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st := s.Settings(ctx)
	if st.MCPAccess == "off" {
		httpx.WriteError(w, httpx.ErrNotFound, requestID(r))
		return
	}
	if st.MCPClientRegistration != "open" {
		oauthError(w, 403, "access_denied", "this workspace accepts only AI apps its owner has added")
		return
	}
	if err := s.limitHit(w, "oauth-register:"+audit.ClientIP(r), 20, time.Hour); err != nil {
		oauthError(w, 429, "slow_down", "too many registrations")
		return
	}
	var in struct {
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		oauthError(w, 400, "invalid_client_metadata", "the body must be a JSON object")
		return
	}
	doc, err := validClientMetadata(in.ClientName, in.RedirectURIs, "")
	if err == nil && doc.Name == "" {
		err = errors.New("client_name is required")
	}
	if err != nil {
		oauthError(w, 400, "invalid_redirect_uri", err.Error())
		return
	}
	clientID := dynamicClientPrefix + auth.NewToken()
	if _, err := s.pool.Exec(ctx, `INSERT INTO oauth_clients (id, client_id, kind, name, redirect_uris) VALUES ($1,$2,'dynamic',$3,$4)`,
		newID(), clientID, doc.Name, doc.RedirectURIs); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, 201, map[string]any{"client_id": clientID, "client_id_issued_at": time.Now().Unix(), "client_name": doc.Name,
		"redirect_uris": doc.RedirectURIs, "grant_types": []string{"authorization_code", "refresh_token"},
		"response_types": []string{"code"}, "token_endpoint_auth_method": "none"})
}

// ---------------------------------------------------------------- revocation hooks and cleanup

// revokeMCPAccess ends every AI app grant and personal token of a user (deactivation,
// password change or reset, signing out everywhere, 2FA reset).
func (s *Server) revokeMCPAccess(ctx context.Context, q querier, uid uuid.UUID) error {
	for _, sql := range []string{
		`UPDATE oauth_tokens SET revoked_at=now() WHERE revoked_at IS NULL AND grant_id IN (SELECT id FROM oauth_grants WHERE user_id=$1)`,
		`UPDATE oauth_grants SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`,
		`UPDATE personal_tokens SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`,
	} {
		if _, err := q.Exec(ctx, sql, uid); err != nil {
			return err
		}
	}
	return nil
}

// mcpCleanup runs with the hourly cleanup.
func (s *Server) mcpCleanup(run func(string)) {
	run(`DELETE FROM oauth_requests WHERE expires_at < now()`)
	run(`DELETE FROM oauth_codes WHERE expires_at < now() - interval '1 day'`)
	run(`DELETE FROM oauth_tokens WHERE expires_at < now() - interval '1 day'`)
	run(`DELETE FROM oauth_grants WHERE revoked_at < now() - interval '30 days'`)
	run(`DELETE FROM mcp_calls WHERE at < now() - interval '90 days'`)
	// a registration nobody approved within a day is dropped (anyone can register)
	run(`DELETE FROM oauth_clients c WHERE c.kind='dynamic' AND c.created_at < now() - interval '24 hours'
		AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client_id=c.id) AND NOT c.allowed AND c.blocked_at IS NULL`)
	run(`DELETE FROM oauth_clients c WHERE c.kind='metadata' AND c.created_at < now() - interval '30 days'
		AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client_id=c.id) AND NOT c.allowed AND c.blocked_at IS NULL`)
}
