package linkpreview

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestExtractURLs(t *testing.T) {
	cases := []struct {
		body string
		want []string
	}{
		{"see https://example.com/a.", []string{"https://example.com/a"}},
		{"[docs](https://example.com/x_(y)) and http://example.org/?q=1,", []string{"https://example.com/x_(y)", "http://example.org/?q=1"}},
		{"(https://example.com/p)", []string{"https://example.com/p"}},
		{"`https://code.example.com` ```\nhttps://fence.example.com\n``` https://ok.example.com", []string{"https://ok.example.com"}},
		{"https://a.example https://a.example https://b.example https://c.example https://d.example", []string{"https://a.example", "https://b.example", "https://c.example"}},
		{`https://example.com/foo\_bar`, []string{"https://example.com/foo_bar"}},
		{"ftp://example.com mailto:a@b.c javascript:alert(1) https://user:pw@example.com/", nil},
		{"**https://example.com/bold**", []string{"https://example.com/bold"}},
	}
	for _, c := range cases {
		if got := ExtractURLs(c.body); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ExtractURLs(%q) = %q, want %q", c.body, got, c.want)
		}
	}
}

// TestPublicAddr is the address half of the SSRF test set.
func TestPublicAddr(t *testing.T) {
	blockedAddrs := []string{
		"127.0.0.1:80", "127.255.255.254:443", "10.0.0.1:80", "172.16.5.4:80", "172.31.255.255:443", "192.168.1.1:80",
		"169.254.169.254:80", // cloud metadata
		"100.64.0.1:80", "0.0.0.0:80", "0.1.2.3:80", "192.0.0.8:80", "198.18.0.1:80", "224.0.0.1:80",
		"255.255.255.255:80", "240.0.0.1:80", "192.0.2.1:80", "203.0.113.9:443",
		"[::1]:80", "[::]:80", "[::ffff:127.0.0.1]:80", "[::ffff:10.0.0.1]:443", "[::127.0.0.1]:80",
		"[fe80::1]:80", "[fc00::1]:80", "[fd12:3456::1]:443", "[ff02::1]:80", "[64:ff9b::7f00:1]:80",
		"[2002:7f00:1::]:80", "[2001:0:4136:e378:8000:63bf:3fff:fdd2]:80", "[2001:db8::1]:80", "[fec0::1]:80",
		"93.184.215.14:22", "93.184.215.14:8080", "93.184.215.14:6379", // public, but not a web port
	}
	for _, s := range blockedAddrs {
		if PublicAddr(netip.MustParseAddrPort(s)) {
			t.Errorf("%s must be blocked", s)
		}
	}
	for _, s := range []string{"93.184.215.14:80", "93.184.215.14:443", "[2606:2800:21f:cb07:6820:80da:af6b:8b2c]:443", "8.8.8.8:443"} {
		if !PublicAddr(netip.MustParseAddrPort(s)) {
			t.Errorf("%s must be allowed", s)
		}
	}
}

func page(title, extra string) string {
	return "<!doctype html><html><head><title>" + title + "</title>" + extra + "</head><body>body</body></html>"
}

// TestFetchBlocksInternal fetches with the production rules: every link to a
// local or private address is refused before any request is sent.
func TestFetchBlocksInternal(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = fmt.Fprint(w, page("secret", ""))
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	f := New(Options{})
	for _, u := range []string{
		srv.URL,
		fmt.Sprintf("http://localhost:%d/", port),
		fmt.Sprintf("http://[::1]:%d/", port),
		"http://127.0.0.1/", "http://127.1/", "http://0.0.0.0/", "http://169.254.169.254/latest/meta-data/",
		"http://[::ffff:127.0.0.1]/", "http://10.0.0.1/",
		"file:///etc/passwd", "gopher://127.0.0.1:6379/_PING", "ftp://example.com/",
		fmt.Sprintf("http://user:pw@127.0.0.1:%d/", port),
	} {
		_, err := f.Fetch(context.Background(), u)
		if !errors.Is(err, ErrBlocked) && !isDialRefusal(err) {
			t.Errorf("Fetch(%s) err = %v, want blocked", u, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("internal server was reached %d times", hits.Load())
	}
}

// isDialRefusal accepts the resolver's own failure for names such as 127.1
// that some platforms do not resolve at all: no request is made either way.
func isDialRefusal(err error) bool {
	var dnsErr *net.DNSError
	return err != nil && errors.As(err, &dnsErr)
}

// allowOnly lets the test reach exactly the given local servers, standing in
// for "public" hosts; any other address (including other local ports) is
// treated as internal.
func allowOnly(srvs ...*httptest.Server) func(netip.AddrPort) bool {
	ok := map[netip.AddrPort]bool{}
	for _, s := range srvs {
		ok[netip.MustParseAddrPort(s.Listener.Addr().String())] = true
	}
	return func(ap netip.AddrPort) bool { return ok[ap] || PublicAddr(ap) }
}

func TestFetchRedirects(t *testing.T) {
	var internalHits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		internalHits.Add(1)
		_, _ = fmt.Fprint(w, page("internal", ""))
	}))
	defer internal.Close()
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-internal":
			http.Redirect(w, r, internal.URL+"/", http.StatusFound)
		case "/to-metadata":
			http.Redirect(w, r, "http://169.254.169.254/latest/", http.StatusFound)
		case "/to-file":
			http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/hop1":
			http.Redirect(w, r, "/hop2", http.StatusMovedPermanently)
		case "/hop2":
			http.Redirect(w, r, "/final", http.StatusMovedPermanently)
		case "/final":
			_, _ = fmt.Fprint(w, page("Final page", ""))
		}
	}))
	defer public.Close()
	f := New(Options{AllowAddr: allowOnly(public)})
	for _, p := range []string{"/to-internal", "/to-metadata", "/to-file", "/loop"} {
		if _, err := f.Fetch(context.Background(), public.URL+p); !errors.Is(err, ErrBlocked) {
			t.Errorf("%s: err = %v, want blocked", p, err)
		}
	}
	if internalHits.Load() != 0 {
		t.Fatalf("redirect reached the internal server")
	}
	got, err := f.Fetch(context.Background(), public.URL+"/hop1")
	if err != nil || got.Title != "Final page" || got.URL != public.URL+"/hop1" {
		t.Fatalf("redirect chain: %+v %v", got, err)
	}
}

func TestFetchParses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/og":
			_, _ = fmt.Fprint(w, page("Plain title", `<meta property="og:title" content="OG  title"><meta property="og:description" content="Line one
 line two"><meta property="og:site_name" content="Example Site"><meta name="description" content="ignored">`))
		case "/plain":
			_, _ = fmt.Fprint(w, page(" Just a\n title ", `<meta name="description" content="Desc">`))
		case "/gbk":
			w.Header().Set("Content-Type", "text/html; charset=gbk")
			_, _ = w.Write([]byte("<html><head><title>\xd6\xd0\xce\xc4</title></head></html>")) // 中文 in GBK
		case "/long":
			_, _ = fmt.Fprint(w, page(strings.Repeat("长", 500), ""))
		case "/json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"title":"x"}`)
		case "/empty":
			_, _ = fmt.Fprint(w, "<html><head></head><body><title>late</title></body></html>")
		case "/404":
			http.NotFound(w, r)
		case "/huge":
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, "<html><head>"+strings.Repeat("<!-- padding -->", 100000)+"<title>too far</title></head></html>")
		}
	}))
	defer srv.Close()
	f := New(Options{AllowAddr: allowOnly(srv)})
	ctx := context.Background()
	got, err := f.Fetch(ctx, srv.URL+"/og")
	if err != nil || *got != (Preview{URL: srv.URL + "/og", Title: "OG title", Description: "Line one line two", SiteName: "Example Site"}) {
		t.Fatalf("og: %+v %v", got, err)
	}
	got, err = f.Fetch(ctx, srv.URL+"/plain")
	if err != nil || got.Title != "Just a title" || got.Description != "Desc" || got.SiteName != "127.0.0.1" {
		t.Fatalf("plain: %+v %v", got, err)
	}
	if got, err = f.Fetch(ctx, srv.URL+"/gbk"); err != nil || got.Title != "中文" {
		t.Fatalf("gbk: %+v %v", got, err)
	}
	if got, err = f.Fetch(ctx, srv.URL+"/long"); err != nil || len([]rune(got.Title)) != maxTitle || !strings.HasSuffix(got.Title, "…") {
		t.Fatalf("long: %d %v", len([]rune(got.Title)), err)
	}
	for _, p := range []string{"/json", "/empty", "/huge"} {
		if _, err := f.Fetch(ctx, srv.URL+p); !errors.Is(err, ErrNoPreview) {
			t.Errorf("%s: err = %v, want no preview", p, err)
		}
	}
	if _, err := f.Fetch(ctx, srv.URL+"/404"); err == nil || errors.Is(err, ErrNoPreview) {
		t.Errorf("404: err = %v", err)
	}
}
