package storage

import (
	"context"
	"errors"
	"io"
	"sort"
	"sync"

	"github.com/google/uuid"
)

// BuiltinLocalID is the storage_backends row of the local disk (created by migration 0005).
var BuiltinLocalID = uuid.MustParse("00000000-0000-0000-0000-000000000001")

// EnvS3ID is the storage_backends row that mirrors STORAGE_DRIVER=s3 from the environment.
var EnvS3ID = uuid.MustParse("00000000-0000-0000-0000-000000000002")

// ErrUnavailable is returned for a backend that could not be built (bad or undecryptable credentials).
var ErrUnavailable = errors.New("storage backend unavailable")

// Backend is one configured store plus how its files are downloaded.
type Backend struct {
	ID    uuid.UUID
	Store ObjectStore
	// Redirect sends browsers to a presigned URL instead of streaming through the app.
	Redirect bool
}

// Registry holds every backend that files may live in, and which one receives new uploads.
// Files are always read from the backend recorded in files.backend_id, so switching the
// active backend never breaks existing files.
type Registry struct {
	mu       sync.RWMutex
	backends map[uuid.UUID]Backend
	active   uuid.UUID
}

// NewRegistry starts with one active backend.
func NewRegistry(b Backend) *Registry {
	return &Registry{backends: map[uuid.UUID]Backend{b.ID: b}, active: b.ID}
}

// Active returns the backend that receives new uploads.
func (r *Registry) Active() Backend {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if b, ok := r.backends[r.active]; ok {
		return b
	}
	return Backend{ID: r.active, Store: Broken("local", ErrUnavailable)}
}

// Get returns the backend a file lives in; unknown ids yield a broken store.
func (r *Registry) Get(id uuid.UUID) Backend {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if b, ok := r.backends[id]; ok {
		return b
	}
	return Backend{ID: id, Store: Broken("unknown", ErrUnavailable)}
}

// Put adds or replaces a backend.
func (r *Registry) Put(b Backend) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.backends[b.ID] = b
}

// Remove drops a backend (never the active one).
func (r *Registry) Remove(id uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id != r.active {
		delete(r.backends, id)
	}
}

// SetActive switches the upload target.
func (r *Registry) SetActive(id uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active = id
}

// RedirectOrigins lists the origins browsers may be redirected to, sorted.
func (r *Registry) RedirectOrigins() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	seen := map[string]bool{}
	var out []string
	for _, b := range r.backends {
		if p, ok := b.Store.(Presigner); ok && b.Redirect && !seen[p.Origin()] {
			seen[p.Origin()] = true
			out = append(out, p.Origin())
		}
	}
	sort.Strings(out)
	return out
}

// Broken returns a store whose every operation fails with err.
func Broken(driver string, err error) ObjectStore { return broken{driver, err} }

type broken struct {
	driver string
	err    error
}

func (b broken) Driver() string                                        { return b.driver }
func (b broken) Put(context.Context, string, io.Reader) (int64, error) { return 0, b.err }
func (b broken) Open(context.Context, string) (Object, error)          { return nil, b.err }
func (b broken) Delete(context.Context, string) error                  { return b.err }
func (b broken) Ping(context.Context) error                            { return b.err }

// BrokenErr returns the error of a store made by Broken, or nil for a working store.
func BrokenErr(st ObjectStore) error {
	if b, ok := st.(broken); ok {
		return b.err
	}
	return nil
}
