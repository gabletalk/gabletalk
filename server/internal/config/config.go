// Package config reads the process configuration from environment variables.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Config is the full runtime configuration.
type Config struct {
	HTTPAddr          string
	DatabaseURL       string
	PublicURL         string
	EncryptionKey     []byte // 32 bytes
	SessionSecret     []byte
	CookieSecure      bool
	DevAllowedOrigins []string
	WorkspaceName     string
	LogLevel          string
	UploadMaxBytes    int64
	DBMaxConns        int32

	SMTP SMTP

	StorageDriver    string
	StorageLocalPath string
	// S3 is set when STORAGE_DRIVER=s3: the environment then overrides the storage
	// configured in the admin console.
	S3 *S3

	// Rate limits (per minute unless noted); zero means use defaults.
	LoginFailLimit int
}

// SMTP holds mail settings. Configured() is false when Host is empty.
type SMTP struct {
	Host, Username, Password, From, TLS string
	Port                                int
}

// S3 is an S3-compatible bucket configured through environment variables.
type S3 struct {
	Endpoint, Region, Bucket, AccessKey, SecretKey string
	ForcePathStyle                                 bool
	// DownloadMode is "redirect" (presigned URL, default) or "proxy" (streamed by the app;
	// needed when browsers cannot reach the bucket, e.g. the bundled SeaweedFS).
	DownloadMode string
}

// Configured reports whether outgoing mail can be sent.
func (s SMTP) Configured() bool { return s.Host != "" && s.From != "" }

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

// LoadDatabaseOnly loads only what the migrate and CLI subcommands need.
func LoadDatabaseOnly() (*Config, error) {
	c := &Config{DatabaseURL: env("DATABASE_URL", ""), LogLevel: env("LOG_LEVEL", "info")}
	if c.DatabaseURL == "" {
		return nil, errors.New("DATABASE_URL is required")
	}
	return c, nil
}

// Load reads and validates the full configuration for `app serve`.
func Load() (*Config, error) {
	c := &Config{
		HTTPAddr:         env("HTTP_ADDR", ":8080"),
		DatabaseURL:      env("DATABASE_URL", ""),
		PublicURL:        strings.TrimRight(env("APP_PUBLIC_URL", ""), "/"),
		WorkspaceName:    env("WORKSPACE_NAME", "Workspace"),
		LogLevel:         env("LOG_LEVEL", "info"),
		StorageDriver:    env("STORAGE_DRIVER", "local"),
		StorageLocalPath: env("STORAGE_LOCAL_PATH", "./data/files"),
		CookieSecure:     env("COOKIE_SECURE", "true") != "false",
	}
	var missing []string
	if c.DatabaseURL == "" {
		missing = append(missing, "DATABASE_URL")
	}
	if c.PublicURL == "" {
		missing = append(missing, "APP_PUBLIC_URL")
	}
	key := env("APP_ENCRYPTION_KEY", "")
	if key == "" {
		missing = append(missing, "APP_ENCRYPTION_KEY")
	}
	sec := env("SESSION_SECRET", "")
	if sec == "" {
		missing = append(missing, "SESSION_SECRET")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing required environment variables: %s (no defaults are provided for secrets; generate random values, see deploy/install.sh)", strings.Join(missing, ", "))
	}
	kb, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(kb) != 32 {
		return nil, errors.New("APP_ENCRYPTION_KEY must be 32 random bytes, base64 encoded (e.g. `openssl rand -base64 32`)")
	}
	c.EncryptionKey = kb
	if len(sec) < 32 {
		return nil, errors.New("SESSION_SECRET must be at least 32 characters")
	}
	c.SessionSecret = []byte(sec)
	if u, err := url.Parse(c.PublicURL); err != nil || u.Scheme == "" || u.Host == "" {
		return nil, errors.New("APP_PUBLIC_URL must be an absolute URL such as https://chat.example.com")
	}
	for _, o := range strings.Split(env("DEV_ALLOWED_ORIGINS", ""), ",") {
		if o = strings.TrimSpace(o); o != "" {
			c.DevAllowedOrigins = append(c.DevAllowedOrigins, strings.TrimRight(o, "/"))
		}
	}
	mb, err := strconv.Atoi(env("UPLOAD_MAX_MB", "100"))
	if err != nil || mb <= 0 {
		return nil, errors.New("UPLOAD_MAX_MB must be a positive integer")
	}
	c.UploadMaxBytes = int64(mb) << 20
	if n, err := strconv.Atoi(env("DB_MAX_CONNS", "0")); err == nil && n > 0 {
		c.DBMaxConns = int32(n)
	}
	port, _ := strconv.Atoi(env("SMTP_PORT", "587"))
	c.SMTP = SMTP{Host: env("SMTP_HOST", ""), Port: port, Username: env("SMTP_USERNAME", ""),
		Password: env("SMTP_PASSWORD", ""), From: env("SMTP_FROM", ""), TLS: env("SMTP_TLS", "starttls")}
	switch c.StorageDriver {
	case "local":
	case "s3":
		c.S3 = &S3{Endpoint: env("S3_ENDPOINT", ""), Region: env("S3_REGION", ""), Bucket: env("S3_BUCKET", ""),
			AccessKey: env("S3_ACCESS_KEY", ""), SecretKey: env("S3_SECRET_KEY", ""),
			ForcePathStyle: env("S3_FORCE_PATH_STYLE", "false") == "true", DownloadMode: env("S3_DOWNLOAD_MODE", "redirect")}
		if c.S3.Region == "" || c.S3.Bucket == "" || c.S3.AccessKey == "" || c.S3.SecretKey == "" {
			return nil, errors.New("STORAGE_DRIVER=s3 needs S3_REGION, S3_BUCKET, S3_ACCESS_KEY and S3_SECRET_KEY")
		}
		if c.S3.DownloadMode != "redirect" && c.S3.DownloadMode != "proxy" {
			return nil, errors.New("S3_DOWNLOAD_MODE must be redirect or proxy")
		}
	default:
		return nil, fmt.Errorf("unknown STORAGE_DRIVER %q", c.StorageDriver)
	}
	if n, err := strconv.Atoi(env("LOGIN_FAIL_LIMIT", "10")); err == nil {
		c.LoginFailLimit = n
	}
	return c, nil
}

// AllowedOrigins returns the origins accepted for cookie-authenticated writes and WebSocket handshakes.
func (c *Config) AllowedOrigins() []string {
	u, _ := url.Parse(c.PublicURL)
	return append([]string{u.Scheme + "://" + u.Host}, c.DevAllowedOrigins...)
}
