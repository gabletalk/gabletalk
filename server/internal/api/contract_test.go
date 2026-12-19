package api

// OpenAPI conformance. Every request the integration tests send through testHTTP
// and every response the server writes back is checked against packages/protocol/openapi.yaml;
// TestMain fails the run if any of them does not match. TestOpenAPIRoutes checks that the
// router and the spec list the same operations.
//
// Optional modules describe their operations in their own files (extraSpecs, added by the
// module's tagged test file); they are merged into the core spec before loading.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
	"github.com/go-chi/chi/v5"
	"go.yaml.in/yaml/v4"
)

const specPath = "../../../packages/protocol/openapi.yaml"

// extraSpecs are module OpenAPI files, relative to this package, merged into the core spec.
var extraSpecs []string

func loadSpec() (*openapi3.T, error) {
	data, err := os.ReadFile(filepath.FromSlash(specPath))
	if err != nil {
		return nil, err
	}
	if len(extraSpecs) > 0 {
		if data, err = mergeSpecs(data, extraSpecs); err != nil {
			return nil, err
		}
	}
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromData(data)
	if err != nil {
		return nil, err
	}
	if err := doc.Validate(context.Background()); err != nil {
		return nil, fmt.Errorf("openapi.yaml is not valid: %w", err)
	}
	return doc, nil
}

// mergeSpecs adds the paths and components of each extra file to the core spec. A new path
// or component must not exist yet; a schema that exists gets the extra file's properties
// and required fields (a module adding a field to the workspace object, for example).
func mergeSpecs(core []byte, files []string) ([]byte, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(core, &doc); err != nil {
		return nil, err
	}
	section := func(m map[string]any, key string) map[string]any {
		v, _ := m[key].(map[string]any)
		if v == nil {
			v = map[string]any{}
			m[key] = v
		}
		return v
	}
	for _, f := range files {
		raw, err := os.ReadFile(filepath.FromSlash(f))
		if err != nil {
			return nil, err
		}
		var ext map[string]any
		if err := yaml.Unmarshal(raw, &ext); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		paths := section(doc, "paths")
		for p, item := range section(ext, "paths") {
			if _, dup := paths[p]; dup {
				return nil, fmt.Errorf("%s: path %s is already in the core spec", f, p)
			}
			paths[p] = item
		}
		comps := section(doc, "components")
		for kind, entries := range section(ext, "components") {
			dst := section(comps, kind)
			for name, v := range entries.(map[string]any) {
				cur, exists := dst[name].(map[string]any)
				add, _ := v.(map[string]any)
				if !exists {
					dst[name] = v
					continue
				}
				if kind != "schemas" || add == nil {
					return nil, fmt.Errorf("%s: components.%s.%s is already in the core spec", f, kind, name)
				}
				props := section(cur, "properties")
				for k, pv := range section(add, "properties") {
					if _, dup := props[k]; dup {
						return nil, fmt.Errorf("%s: %s.%s is already in the core spec", f, name, k)
					}
					props[k] = pv
				}
				if req, ok := add["required"].([]any); ok {
					have, _ := cur["required"].([]any)
					cur["required"] = append(have, req...)
				}
			}
		}
	}
	return yaml.Marshal(doc)
}

// conformance wraps the server handler and records every spec violation.
type conformance struct {
	router routers.Router
	mu     sync.Mutex
	seen   map[string]bool
	errs   []string
	used   map[string]bool // operations the tests exercised
	all    []string
}

func newConformance(doc *openapi3.T) (*conformance, error) {
	rt, err := legacy.NewRouter(doc)
	if err != nil {
		return nil, err
	}
	c := &conformance{router: rt, seen: map[string]bool{}, used: map[string]bool{}}
	for path, item := range doc.Paths.Map() {
		for method := range item.Operations() {
			c.all = append(c.all, method+" "+path)
		}
	}
	return c, nil
}

func (c *conformance) fail(key, msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen[key] {
		return
	}
	c.seen[key] = true
	c.errs = append(c.errs, msg)
}

var opts = &openapi3filter.Options{
	AuthenticationFunc: openapi3filter.NoopAuthenticationFunc,
	MultiError:         true,
}

func (c *conformance) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// WebSocket upgrades need the real connection; their frames are covered by the WS schema tests.
		if r.URL.Path == "/ws" {
			next.ServeHTTP(w, r)
			return
		}
		var reqBody []byte
		if r.Body != nil {
			reqBody, _ = io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(reqBody))
		}
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())

		check := r.Clone(context.Background())
		check.Body = io.NopCloser(bytes.NewReader(reqBody))
		route, params, err := c.router.FindRoute(check)
		if err != nil {
			if rec.Code == http.StatusNotFound || rec.Code == http.StatusMethodNotAllowed {
				return // tests that probe unknown paths
			}
			c.fail("route "+r.Method+" "+r.URL.Path, fmt.Sprintf("%s %s → %d: not in openapi.yaml (%v)", r.Method, r.URL.Path, rec.Code, err))
			return
		}
		op := r.Method + " " + route.Path
		c.mu.Lock()
		c.used[op] = true
		c.mu.Unlock()
		in := &openapi3filter.RequestValidationInput{Request: check, PathParams: params, Route: route, Options: opts}
		// Requests the server rejected may be deliberately malformed: only check accepted ones.
		if rec.Code < 400 {
			if err := openapi3filter.ValidateRequest(context.Background(), in); err != nil {
				c.fail("req "+op+short(err), fmt.Sprintf("%s → %d: request does not match the spec: %v", op, rec.Code, err))
			}
		}
		out := &openapi3filter.ResponseValidationInput{
			RequestValidationInput: in, Status: rec.Code, Header: rec.Header(),
			Options: &openapi3filter.Options{IncludeResponseStatus: true, MultiError: true},
		}
		out.SetBodyBytes(rec.Body.Bytes())
		if err := openapi3filter.ValidateResponse(context.Background(), out); err != nil {
			c.fail("res "+op+fmt.Sprint(rec.Code)+short(err), fmt.Sprintf("%s → %d: response does not match the spec: %v\n    body: %.300s", op, rec.Code, err, rec.Body.String()))
		}
	})
}

func short(err error) string {
	s := err.Error()
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

// report prints the violations and says whether the run must fail.
func (c *conformance) report() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if os.Getenv("OPENAPI_COVERAGE") != "" {
		missing := []string{}
		for _, op := range c.all {
			if !c.used[op] {
				missing = append(missing, op)
			}
		}
		sort.Strings(missing)
		fmt.Fprintf(os.Stderr, "\nOpenAPI coverage: %d of %d operations exercised by the tests; not exercised:\n  %s\n",
			len(c.all)-len(missing), len(c.all), strings.Join(missing, "\n  "))
	}
	if len(c.errs) == 0 {
		return false
	}
	sort.Strings(c.errs)
	fmt.Fprintf(os.Stderr, "\nOpenAPI conformance: %d mismatch(es) between the server and packages/protocol/openapi.yaml\n", len(c.errs))
	for _, e := range c.errs {
		fmt.Fprintln(os.Stderr, "  -", e)
	}
	return true
}

var routeParam = regexp.MustCompile(`\{([^}:]+)(:[^}]*)?\}`)

// TestOpenAPIRoutes: the router and openapi.yaml describe the same operations.
func TestOpenAPIRoutes(t *testing.T) {
	doc, err := loadSpec()
	if err != nil {
		t.Fatal(err)
	}
	spec := map[string]bool{}
	for path, item := range doc.Paths.Map() {
		for method := range item.Operations() {
			spec[method+" "+path] = true
		}
	}
	s := &Server{}
	mux, ok := s.Handler().(chi.Routes)
	if !ok {
		t.Fatal("Handler is not a chi router")
	}
	code := map[string]bool{}
	err = chi.Walk(mux, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = strings.TrimSuffix(routeParam.ReplaceAllString(route, "{$1}"), "/")
		if strings.HasSuffix(route, "*") {
			return nil
		}
		code[method+" "+route] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for op := range code {
		if !spec[op] {
			t.Errorf("route %s is not in openapi.yaml", op)
		}
	}
	for op := range spec {
		if !code[op] {
			t.Errorf("openapi.yaml lists %s, but the server has no such route", op)
		}
	}
}
