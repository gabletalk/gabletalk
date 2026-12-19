package api

// Third-party services configured by the owner in the admin console.
//
// Rules: owner only; secrets are sealed with a subkey of APP_ENCRYPTION_KEY and never
// returned (only a hint); every change is tested before it is saved; saved changes take
// effect without a restart; environment variables override the console (read-only then);
// audit entries name the changed fields but never contain values.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"server/internal/config"
	"server/internal/httpx"
	"server/internal/mailer"
	"server/internal/storage"
	"server/internal/svcconfig"
)

const kindSMTP = "smtp"

func (s *Server) mailer() *mailer.Mailer { return s.mail.Load() }

func (s *Server) setMailer(m *mailer.Mailer, source string) {
	s.mail.Store(m)
	s.mailSource.Store(&source)
}

func (s *Server) refreshCSP() {
	c := buildCSP(s.stores.RedirectOrigins())
	s.csp.Store(&c)
}

func errEnvManaged() error {
	return httpx.E(409, "SERVICE_MANAGED_BY_ENV", "this service is configured by environment variables; change it there and restart")
}

// testFailed reports a failed connectivity test. The provider's message helps the owner
// fix the settings; it never contains our secrets.
func testFailed(err error) error {
	msg := err.Error()
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return httpx.E(422, "SERVICE_TEST_FAILED", msg)
}

// changedFields lists the keys whose values differ, for the audit log.
func changedFields(before, after map[string]any) []string {
	var out []string
	for k, v := range after {
		if fmt.Sprint(before[k]) != fmt.Sprint(v) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func toMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	m := map[string]any{}
	_ = json.Unmarshal(b, &m)
	return m
}

// LoadServices applies the settings stored in the database: SMTP (unless the environment
// sets it), every storage backend and the settings of optional modules. Called once at
// startup after New.
func (s *Server) LoadServices(ctx context.Context) error {
	s.loadModules(ctx)
	if !s.cfg.SMTP.Configured() {
		cfg, _, err := s.loadSMTP(ctx)
		switch {
		case err != nil:
			slog.Error("smtp settings unusable; email is switched off until the owner saves them again", "err", err)
		case cfg != nil:
			s.setMailer(mailer.New(*cfg), "admin")
		}
	}
	if s.cfg.S3 != nil {
		e := s.cfg.S3
		conf, _ := json.Marshal(s3Config{Endpoint: e.Endpoint, Region: e.Region, Bucket: e.Bucket, AccessKeyID: e.AccessKey,
			ForcePathStyle: e.ForcePathStyle, DownloadMode: e.DownloadMode})
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `UPDATE storage_backends SET is_active=false WHERE is_active AND id<>$1`, storage.EnvS3ID); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO storage_backends (id, name, driver, source, config, is_active) VALUES ($1,'Environment (S3)','s3','env',$2,true)
				ON CONFLICT (id) DO UPDATE SET config=EXCLUDED.config, is_active=true, updated_at=now()`, storage.EnvS3ID, conf)
			return err
		})
		if err != nil {
			return fmt.Errorf("register S3 storage from environment: %w", err)
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT id, driver, source, config, secrets, is_active FROM storage_backends`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var driver, source string
		var conf []byte
		var sealed []byte
		var active bool
		if err := rows.Scan(&id, &driver, &source, &conf, &sealed, &active); err != nil {
			return err
		}
		be := s.buildBackend(id, driver, source, conf, sealed)
		if err := storage.BrokenErr(be.Store); err != nil {
			slog.Error("storage backend unusable", "backend", id, "err", err)
		}
		s.stores.Put(be)
		if active {
			s.stores.SetActive(id)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.refreshCSP()
	return nil
}

// ---------------------------------------------------------------- SMTP

type smtpIn struct {
	Host     string  `json:"host"`
	Port     int     `json:"port"`
	Username string  `json:"username"`
	Password *string `json:"password"` // nil = keep the stored password
	From     string  `json:"from"`
	TLS      string  `json:"tls"`
}

type smtpConfig struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	From     string `json:"from"`
	TLS      string `json:"tls"`
}

func (in *smtpIn) validate() error {
	in.Host, in.Username, in.From = strings.TrimSpace(in.Host), strings.TrimSpace(in.Username), strings.TrimSpace(in.From)
	if in.Host == "" || strings.ContainsAny(in.Host, " /\r\n") {
		return httpx.Invalid("host", "host is required")
	}
	if in.Port < 1 || in.Port > 65535 {
		return httpx.Invalid("port", "port must be 1-65535")
	}
	if a, err := mail.ParseAddress(in.From); err != nil || a.Name != "" {
		return httpx.Invalid("from", "from must be an email address")
	}
	if in.TLS != "starttls" && in.TLS != "tls" && in.TLS != "none" {
		return httpx.Invalid("tls", "tls must be starttls, tls or none")
	}
	return nil
}

// loadSMTP returns the stored SMTP settings, or nil when none are stored.
func (s *Server) loadSMTP(ctx context.Context) (*config.SMTP, *serviceMeta, error) {
	var conf, sealed []byte
	meta := &serviceMeta{}
	err := s.pool.QueryRow(ctx, `SELECT config, secrets, updated_at, updated_by FROM service_configs WHERE kind=$1`, kindSMTP).
		Scan(&conf, &sealed, &meta.UpdatedAt, &meta.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var c smtpConfig
	if err := json.Unmarshal(conf, &c); err != nil {
		return nil, meta, err
	}
	sec, err := svcconfig.Open(s.cfg.EncryptionKey, kindSMTP, sealed)
	if err != nil {
		return nil, meta, err
	}
	return &config.SMTP{Host: c.Host, Port: c.Port, Username: c.Username, Password: sec["password"], From: c.From, TLS: c.TLS}, meta, nil
}

type serviceMeta struct {
	UpdatedAt time.Time
	UpdatedBy *uuid.UUID
}

func smtpJSON(c *config.SMTP) map[string]any {
	if c == nil {
		return nil
	}
	return toMap(smtpConfig{Host: c.Host, Port: c.Port, Username: c.Username, From: c.From, TLS: c.TLS})
}

func (s *Server) hGetSMTP(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	out := map[string]any{"source": "none", "editable": true, "config": nil, "secrets": map[string]any{"password": svcconfig.Hint("")},
		"updated_at": nil, "updated_by": nil, "error": nil}
	if s.cfg.SMTP.Configured() {
		c := s.cfg.SMTP
		out["source"], out["editable"], out["config"] = "env", false, smtpJSON(&c)
		out["secrets"] = map[string]any{"password": svcconfig.Hint(c.Password)}
		httpx.WriteJSON(w, 200, out)
		return nil
	}
	c, meta, err := s.loadSMTP(r.Context())
	if meta != nil {
		out["source"], out["updated_at"], out["updated_by"] = "admin", ts(meta.UpdatedAt), meta.UpdatedBy
	}
	switch {
	case errors.Is(err, svcconfig.ErrUndecryptable):
		out["error"] = err.Error()
	case err != nil:
		return err
	case c != nil:
		out["config"] = smtpJSON(c)
		out["secrets"] = map[string]any{"password": svcconfig.Hint(c.Password)}
	}
	httpx.WriteJSON(w, 200, out)
	return nil
}

// smtpCandidate merges the request with the stored password when the request leaves it out.
func (s *Server) smtpCandidate(ctx context.Context, in smtpIn) (config.SMTP, *config.SMTP, error) {
	cur, _, err := s.loadSMTP(ctx)
	if err != nil && !errors.Is(err, svcconfig.ErrUndecryptable) {
		return config.SMTP{}, nil, err
	}
	c := config.SMTP{Host: in.Host, Port: in.Port, Username: in.Username, From: in.From, TLS: in.TLS}
	switch {
	case in.Password != nil:
		c.Password = *in.Password
	case cur != nil:
		c.Password = cur.Password
	}
	return c, cur, nil
}

// testSMTP sends a real message to the owner who is making the change: a connect-only
// check would miss a rejected sender address.
func (s *Server) testSMTP(ctx context.Context, c config.SMTP, p *Principal) error {
	var to string
	if err := s.pool.QueryRow(ctx, `SELECT email FROM users WHERE id=$1`, p.UserID).Scan(&to); err != nil {
		return err
	}
	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return err
	}
	return mailer.New(c).Send(to, "Email settings test", "This message confirms that "+ws.name+
		" can send email with the settings you entered. No action is needed.")
}

func (s *Server) hTestSMTP(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in smtpIn
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	c, _, err := s.smtpCandidate(r.Context(), in)
	if err != nil {
		return err
	}
	if err := s.testSMTP(r.Context(), c, p); err != nil {
		s.auditReq(r, p, "service.test", "service", kindSMTP, "error", nil)
		return testFailed(err)
	}
	s.auditReq(r, p, "service.test", "service", kindSMTP, "ok", nil)
	httpx.WriteJSON(w, 200, map[string]any{"ok": true})
	return nil
}

func (s *Server) hPutSMTP(w http.ResponseWriter, r *http.Request, p *Principal) error {
	if s.cfg.SMTP.Configured() {
		return errEnvManaged()
	}
	var in smtpIn
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	s.svcMu.Lock()
	defer s.svcMu.Unlock()
	c, cur, err := s.smtpCandidate(r.Context(), in)
	if err != nil {
		return err
	}
	if c.Username != "" && c.Password == "" {
		return httpx.Invalid("password", "password is required when a username is set")
	}
	if err := s.testSMTP(r.Context(), c, p); err != nil {
		s.auditReq(r, p, "service.test", "service", kindSMTP, "error", nil)
		return testFailed(err)
	}
	conf, _ := json.Marshal(smtpConfig{Host: c.Host, Port: c.Port, Username: c.Username, From: c.From, TLS: c.TLS})
	var sec map[string]string
	if c.Password != "" {
		sec = map[string]string{"password": c.Password}
	}
	sealed, err := svcconfig.Seal(s.cfg.EncryptionKey, kindSMTP, sec)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO service_configs (kind, config, secrets, updated_by) VALUES ($1,$2,$3,$4)
		ON CONFLICT (kind) DO UPDATE SET config=EXCLUDED.config, secrets=EXCLUDED.secrets, updated_by=EXCLUDED.updated_by, updated_at=now()`,
		kindSMTP, conf, sealed, p.UserID); err != nil {
		return err
	}
	s.setMailer(mailer.New(c), "admin")
	secretChanged := cur == nil || cur.Password != c.Password
	s.auditReq(r, p, "service.update", "service", kindSMTP, "ok", map[string]any{
		"fields": changedFields(smtpJSON(cur), smtpJSON(&c)), "secret_changed": secretChanged})
	return s.hGetSMTP(w, r, p)
}

func (s *Server) hDeleteSMTP(w http.ResponseWriter, r *http.Request, p *Principal) error {
	if s.cfg.SMTP.Configured() {
		return errEnvManaged()
	}
	s.svcMu.Lock()
	defer s.svcMu.Unlock()
	if _, err := s.pool.Exec(r.Context(), `DELETE FROM service_configs WHERE kind=$1`, kindSMTP); err != nil {
		return err
	}
	s.setMailer(mailer.New(config.SMTP{}), "none")
	s.auditReq(r, p, "service.delete", "service", kindSMTP, "ok", nil)
	w.WriteHeader(204)
	return nil
}

// ---------------------------------------------------------------- storage backends

type s3Config struct {
	Endpoint       string `json:"endpoint"`
	Region         string `json:"region"`
	Bucket         string `json:"bucket"`
	Prefix         string `json:"prefix"`
	AccessKeyID    string `json:"access_key_id"`
	ForcePathStyle bool   `json:"force_path_style"`
	DownloadMode   string `json:"download_mode"` // redirect | proxy
}

type backendIn struct {
	ID *uuid.UUID `json:"id"` // test only: reuse this backend's stored secret
	s3Config
	Name            string  `json:"name"`
	SecretAccessKey *string `json:"secret_access_key"` // nil = keep the stored key
}

func (in *backendIn) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Endpoint = strings.TrimRight(strings.TrimSpace(in.Endpoint), "/")
	in.Region, in.Bucket = strings.TrimSpace(in.Region), strings.TrimSpace(in.Bucket)
	in.Prefix, in.AccessKeyID = strings.Trim(strings.TrimSpace(in.Prefix), "/"), strings.TrimSpace(in.AccessKeyID)
	if n := len([]rune(in.Name)); n < 1 || n > 80 {
		return httpx.Invalid("name", "name must be 1-80 characters")
	}
	if in.DownloadMode == "" {
		in.DownloadMode = "redirect"
	}
	if in.DownloadMode != "redirect" && in.DownloadMode != "proxy" {
		return httpx.Invalid("download_mode", "download_mode must be redirect or proxy")
	}
	in.Endpoint = storage.NormalizeEndpoint(in.Endpoint, in.Bucket) // store what is actually used
	if strings.Contains(in.Prefix, "..") {
		return httpx.Invalid("prefix", "invalid prefix")
	}
	return nil
}

func (c s3Config) storageConfig(secret string) storage.S3Config {
	return storage.S3Config{Endpoint: c.Endpoint, Region: c.Region, Bucket: c.Bucket, Prefix: c.Prefix,
		AccessKeyID: c.AccessKeyID, SecretKey: secret, ForcePathStyle: c.ForcePathStyle}
}

func secretScope(id uuid.UUID) string { return "storage:" + id.String() }

// buildBackend turns a storage_backends row into a usable store; problems yield a
// broken store so that only that backend's files fail.
func (s *Server) buildBackend(id uuid.UUID, driver, source string, conf, sealed []byte) storage.Backend {
	be := storage.Backend{ID: id}
	switch {
	case driver == "local":
		be.Store = s.local
	case source == "env":
		e := s.cfg.S3
		if e == nil {
			be.Store = storage.Broken("s3", errors.New("this storage was configured by STORAGE_DRIVER=s3, which is no longer set"))
			return be
		}
		st, err := storage.NewS3(storage.S3Config{Endpoint: e.Endpoint, Region: e.Region, Bucket: e.Bucket,
			AccessKeyID: e.AccessKey, SecretKey: e.SecretKey, ForcePathStyle: e.ForcePathStyle})
		if err != nil {
			be.Store = storage.Broken("s3", err)
			return be
		}
		be.Store, be.Redirect = st, e.DownloadMode != "proxy"
	default:
		var c s3Config
		if err := json.Unmarshal(conf, &c); err != nil {
			be.Store = storage.Broken("s3", err)
			return be
		}
		sec, err := svcconfig.Open(s.cfg.EncryptionKey, secretScope(id), sealed)
		if err != nil {
			be.Store = storage.Broken("s3", err)
			return be
		}
		st, err := storage.NewS3(c.storageConfig(sec["secret_access_key"]))
		if err != nil {
			be.Store = storage.Broken("s3", err)
			return be
		}
		be.Store, be.Redirect = st, c.DownloadMode != "proxy"
	}
	return be
}

type backendRow struct {
	ID        uuid.UUID
	Name      string
	Driver    string
	Source    string
	Config    []byte
	Secrets   []byte
	Active    bool
	CreatedAt time.Time
	UpdatedAt time.Time
	FileCount int64
	FileBytes int64
}

func (s *Server) getBackend(ctx context.Context, id uuid.UUID) (*backendRow, error) {
	b := &backendRow{}
	err := s.pool.QueryRow(ctx, `SELECT b.id, b.name, b.driver, b.source, b.config, b.secrets, b.is_active, b.created_at, b.updated_at,
		(SELECT count(*) FROM files f WHERE f.backend_id=b.id AND f.status<>'deleted'),
		(SELECT COALESCE(sum(size_bytes),0) FROM files f WHERE f.backend_id=b.id AND f.status<>'deleted')
		FROM storage_backends b WHERE b.id=$1`, id).Scan(&b.ID, &b.Name, &b.Driver, &b.Source, &b.Config, &b.Secrets, &b.Active,
		&b.CreatedAt, &b.UpdatedAt, &b.FileCount, &b.FileBytes)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	return b, err
}

func (s *Server) backendJSON(b *backendRow) map[string]any {
	out := map[string]any{"id": b.ID, "name": b.Name, "driver": b.Driver, "source": b.Source, "active": b.Active,
		"config": nil, "secrets": nil, "files": map[string]any{"count": b.FileCount, "bytes": b.FileBytes},
		"created_at": ts(b.CreatedAt), "updated_at": ts(b.UpdatedAt), "error": nil}
	if b.Driver == "s3" {
		var c s3Config
		_ = json.Unmarshal(b.Config, &c)
		out["config"] = toMap(c)
		secret := ""
		if b.Source == "env" && s.cfg.S3 != nil {
			secret = s.cfg.S3.SecretKey
		} else if sec, err := svcconfig.Open(s.cfg.EncryptionKey, secretScope(b.ID), b.Secrets); err == nil {
			secret = sec["secret_access_key"]
		}
		out["secrets"] = map[string]any{"secret_access_key": svcconfig.Hint(secret)}
	}
	if err := storage.BrokenErr(s.stores.Get(b.ID).Store); err != nil {
		out["error"] = err.Error()
	}
	return out
}

func (s *Server) hListBackends(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT id FROM storage_backends ORDER BY (source='builtin') DESC, created_at`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	items := []map[string]any{}
	for _, id := range ids {
		b, err := s.getBackend(r.Context(), id)
		if err != nil {
			return err
		}
		items = append(items, s.backendJSON(b))
	}
	httpx.WriteJSON(w, 200, map[string]any{"editable": s.cfg.S3 == nil, "items": items})
	return nil
}

// backendCandidate builds a store from the request, reusing the stored secret of `cur` when
// the request leaves the secret out.
func (s *Server) backendCandidate(in backendIn, cur *backendRow) (*storage.S3, error) {
	secret := ""
	switch {
	case in.SecretAccessKey != nil:
		secret = *in.SecretAccessKey
	case cur != nil && cur.Source == "admin":
		sec, err := svcconfig.Open(s.cfg.EncryptionKey, secretScope(cur.ID), cur.Secrets)
		if err != nil {
			return nil, httpx.Invalid("secret_access_key", err.Error())
		}
		secret = sec["secret_access_key"]
	}
	st, err := storage.NewS3(in.storageConfig(secret))
	if err != nil {
		return nil, httpx.Invalid("bucket", err.Error())
	}
	return st, nil
}

func probe(ctx context.Context, st storage.ObjectStore) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return storage.Probe(ctx, st)
}

func (s *Server) hTestBackend(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in backendIn
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if in.Name == "" {
		in.Name = "test"
	}
	if err := in.validate(); err != nil {
		return err
	}
	var cur *backendRow
	if in.ID != nil {
		b, err := s.getBackend(r.Context(), *in.ID)
		if err != nil {
			return err
		}
		cur = b
	}
	st, err := s.backendCandidate(in, cur)
	if err != nil {
		return err
	}
	target := ""
	if cur != nil {
		target = cur.ID.String()
	}
	if err := probe(r.Context(), st); err != nil {
		s.auditReq(r, p, "storage.test", "storage_backend", target, "error", nil)
		return testFailed(err)
	}
	s.auditReq(r, p, "storage.test", "storage_backend", target, "ok", nil)
	httpx.WriteJSON(w, 200, map[string]any{"ok": true})
	return nil
}

func (s *Server) saveBackend(ctx context.Context, id uuid.UUID, in backendIn, secret string, by uuid.UUID, create bool) error {
	conf, _ := json.Marshal(in.s3Config)
	sealed, err := svcconfig.Seal(s.cfg.EncryptionKey, secretScope(id), map[string]string{"secret_access_key": secret})
	if err != nil {
		return err
	}
	if create {
		_, err = s.pool.Exec(ctx, `INSERT INTO storage_backends (id, name, driver, source, config, secrets, created_by) VALUES ($1,$2,'s3','admin',$3,$4,$5)`,
			id, in.Name, conf, sealed, by)
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE storage_backends SET name=$2, config=$3, secrets=$4, updated_at=now() WHERE id=$1`, id, in.Name, conf, sealed)
	}
	return err
}

func (s *Server) hCreateBackend(w http.ResponseWriter, r *http.Request, p *Principal) error {
	if s.cfg.S3 != nil {
		return errEnvManaged()
	}
	var in backendIn
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	if in.SecretAccessKey == nil || *in.SecretAccessKey == "" {
		return httpx.Invalid("secret_access_key", "secret_access_key is required")
	}
	s.svcMu.Lock()
	defer s.svcMu.Unlock()
	st, err := s.backendCandidate(in, nil)
	if err != nil {
		return err
	}
	if err := probe(r.Context(), st); err != nil {
		s.auditReq(r, p, "storage.test", "storage_backend", "", "error", nil)
		return testFailed(err)
	}
	id := newID()
	if err := s.saveBackend(r.Context(), id, in, *in.SecretAccessKey, p.UserID, true); err != nil {
		return err
	}
	s.stores.Put(storage.Backend{ID: id, Store: st, Redirect: in.DownloadMode != "proxy"})
	s.refreshCSP()
	s.auditReq(r, p, "storage.create", "storage_backend", id.String(), "ok", map[string]any{"name": in.Name})
	b, err := s.getBackend(r.Context(), id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, s.backendJSON(b))
	return nil
}

func (s *Server) adminBackend(r *http.Request) (*backendRow, error) {
	if s.cfg.S3 != nil {
		return nil, errEnvManaged()
	}
	id, err := pathUUID(r, "id")
	if err != nil {
		return nil, err
	}
	return s.getBackend(r.Context(), id)
}

func (s *Server) hPatchBackend(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in backendIn
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	s.svcMu.Lock()
	defer s.svcMu.Unlock()
	cur, err := s.adminBackend(r)
	if err != nil {
		return err
	}
	if cur.Source != "admin" {
		return httpx.E(409, "BACKEND_READ_ONLY", "this storage cannot be edited")
	}
	var old s3Config
	_ = json.Unmarshal(cur.Config, &old)
	// Files already stored there must stay reachable: the location cannot move under them.
	if (cur.FileCount > 0 || cur.Active) && (old.Endpoint != in.Endpoint || old.Bucket != in.Bucket || old.Prefix != in.Prefix) {
		return httpx.E(409, "BACKEND_IN_USE", "endpoint, bucket and prefix cannot change while the storage holds files or receives uploads; add a new storage instead")
	}
	st, err := s.backendCandidate(in, cur)
	if err != nil {
		return err
	}
	if err := probe(r.Context(), st); err != nil {
		s.auditReq(r, p, "storage.test", "storage_backend", cur.ID.String(), "error", nil)
		return testFailed(err)
	}
	oldSec, _ := svcconfig.Open(s.cfg.EncryptionKey, secretScope(cur.ID), cur.Secrets)
	secret := oldSec["secret_access_key"]
	if in.SecretAccessKey != nil {
		secret = *in.SecretAccessKey
	}
	if err := s.saveBackend(r.Context(), cur.ID, in, secret, p.UserID, false); err != nil {
		return err
	}
	s.stores.Put(storage.Backend{ID: cur.ID, Store: st, Redirect: in.DownloadMode != "proxy"})
	s.refreshCSP()
	after := toMap(in.s3Config)
	after["name"] = in.Name
	before := toMap(old)
	before["name"] = cur.Name
	s.auditReq(r, p, "storage.update", "storage_backend", cur.ID.String(), "ok", map[string]any{
		"fields": changedFields(before, after), "secret_changed": secret != oldSec["secret_access_key"]})
	b, err := s.getBackend(r.Context(), cur.ID)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, s.backendJSON(b))
	return nil
}

func (s *Server) hActivateBackend(w http.ResponseWriter, r *http.Request, p *Principal) error {
	s.svcMu.Lock()
	defer s.svcMu.Unlock()
	cur, err := s.adminBackend(r)
	if err != nil {
		return err
	}
	be := s.stores.Get(cur.ID)
	if err := probe(r.Context(), be.Store); err != nil {
		s.auditReq(r, p, "storage.test", "storage_backend", cur.ID.String(), "error", nil)
		return testFailed(err)
	}
	err = pgx.BeginFunc(r.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE storage_backends SET is_active=false, updated_at=now() WHERE is_active AND id<>$1`, cur.ID); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `UPDATE storage_backends SET is_active=true, updated_at=now() WHERE id=$1`, cur.ID)
		return err
	})
	if err != nil {
		return err
	}
	prev := s.stores.Active().ID
	s.stores.SetActive(cur.ID)
	s.auditReq(r, p, "storage.activate", "storage_backend", cur.ID.String(), "ok", map[string]any{"previous": prev.String()})
	b, err := s.getBackend(r.Context(), cur.ID)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, s.backendJSON(b))
	return nil
}

func (s *Server) hDeleteBackend(w http.ResponseWriter, r *http.Request, p *Principal) error {
	s.svcMu.Lock()
	defer s.svcMu.Unlock()
	cur, err := s.adminBackend(r)
	if err != nil {
		return err
	}
	switch {
	case cur.Source != "admin":
		return httpx.E(409, "BACKEND_READ_ONLY", "this storage cannot be deleted")
	case cur.Active:
		return httpx.E(409, "BACKEND_IN_USE", "switch uploads to another storage first")
	case cur.FileCount > 0:
		return httpx.E(409, "BACKEND_IN_USE", "the storage still holds files")
	}
	err = pgx.BeginFunc(r.Context(), s.pool, func(tx pgx.Tx) error {
		// Deleted-file tombstones keep their row; point them at the builtin backend.
		if _, err := tx.Exec(r.Context(), `UPDATE files SET backend_id=$2 WHERE backend_id=$1 AND status='deleted'`, cur.ID, storage.BuiltinLocalID); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `DELETE FROM storage_backends WHERE id=$1 AND NOT is_active`, cur.ID)
		return err
	})
	if pe := (*pgconn.PgError)(nil); errors.As(err, &pe) && pe.Code == "23503" {
		// another table (an optional module's) still stores objects there
		return httpx.E(409, "BACKEND_IN_USE", "the storage still holds files")
	}
	if err != nil {
		return err
	}
	s.stores.Remove(cur.ID)
	s.refreshCSP()
	s.auditReq(r, p, "storage.delete", "storage_backend", cur.ID.String(), "ok", map[string]any{"name": cur.Name})
	w.WriteHeader(204)
	return nil
}
