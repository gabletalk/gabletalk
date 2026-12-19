// Package db opens the PostgreSQL pool and runs the embedded migrations.
package db

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5" // migrate driver
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5/pgxpool"

	"server/migrations"
)

// Open creates a connection pool.
func Open(ctx context.Context, url string, maxConns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	if maxConns > 0 {
		cfg.MaxConns = maxConns
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	return pool, nil
}

// Module migrations: an optional module keeps its own numbered migrations and its
// own version table, schema_migrations_<name>, so the core numbering never depends on which
// modules are compiled in. A module's migrations only add tables; they may reference core
// tables, never change them.
var (
	extraMu sync.Mutex
	extra   []extraSet
	reName  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,40}$`)
)

type extraSet struct {
	name string
	fsys fs.FS
}

// RegisterMigrations adds a module's migrations; they run after the core ones. Call it from init.
func RegisterMigrations(name string, fsys fs.FS) {
	if !reName.MatchString(name) {
		panic("db: bad migration set name " + name)
	}
	extraMu.Lock()
	defer extraMu.Unlock()
	for _, e := range extra {
		if e.name == name {
			panic("db: migration set registered twice: " + name)
		}
	}
	extra = append(extra, extraSet{name, fsys})
}

// Migrate applies all pending migrations: the core ones, then each registered module's.
// It is safe to call on every start.
func Migrate(dbURL string) error {
	if err := up(migrations.FS, toMigrateURL(dbURL)); err != nil {
		return err
	}
	extraMu.Lock()
	sets := append([]extraSet(nil), extra...)
	extraMu.Unlock()
	for _, e := range sets {
		u, err := withMigrationsTable(toMigrateURL(dbURL), "schema_migrations_"+e.name)
		if err != nil {
			return err
		}
		if err := up(e.fsys, u); err != nil {
			return fmt.Errorf("migrations of %s: %w", e.name, err)
		}
	}
	return nil
}

func up(fsys fs.FS, dbURL string) error {
	src, err := iofs.New(fsys, ".")
	if err != nil {
		return err
	}
	// golang-migrate's pgx/v5 driver registers the "pgx5" scheme.
	m, err := migrate.NewWithSourceInstance("iofs", src, dbURL)
	if err != nil {
		return err
	}
	defer func() { _, _ = m.Close() }()
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return err
	}
	return nil
}

func withMigrationsTable(dbURL, table string) (string, error) {
	u, err := url.Parse(dbURL)
	if err != nil {
		return "", errors.New("parse DATABASE_URL")
	}
	q := u.Query()
	q.Set("x-migrations-table", table)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func toMigrateURL(u string) string {
	for _, p := range []string{"postgresql://", "postgres://"} {
		if strings.HasPrefix(u, p) && len(u) > len(p) {
			return "pgx5://" + u[len(p):]
		}
	}
	return u
}
