package linkpreview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

// Preview is the text shown under a message for one link.
type Preview struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	SiteName    string `json:"site_name"`
}

// Limits of a fetch.
const (
	MaxRedirects = 3
	MaxBodyBytes = 512 << 10
	Timeout      = 8 * time.Second

	maxTitle = 200
	maxDesc  = 300
	maxSite  = 80
)

var (
	// ErrBlocked means the link (or a redirect) points at an address that may not be fetched.
	ErrBlocked = errors.New("linkpreview: address not allowed")
	// ErrNoPreview means the page could be fetched but has nothing to show.
	ErrNoPreview = errors.New("linkpreview: nothing to preview")
)

// Options configure a Fetcher.
type Options struct {
	// AllowAddr decides whether a connection to an address may be made. Nil
	// (production) allows only public unicast addresses on ports 80 and 443.
	// Tests set it to reach a local test server.
	AllowAddr func(netip.AddrPort) bool
	// UserAgent sent with each request.
	UserAgent string
}

// Fetcher fetches previews. It is safe for concurrent use.
type Fetcher struct {
	client *http.Client
	ua     string
}

// New returns a Fetcher. Every connection, including those made for
// redirects, is checked after DNS resolution, so a name that resolves (or
// re-resolves) to an internal address is refused.
func New(o Options) *Fetcher {
	allow := o.AllowAddr
	if allow == nil {
		allow = PublicAddr
	}
	d := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || !allow(netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())) {
			return ErrBlocked
		}
		return nil
	}}
	tr := &http.Transport{
		Proxy:                  nil, // a proxy would make the dialled address the proxy's
		DialContext:            d.DialContext,
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  5 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		MaxIdleConns:           16,
		IdleConnTimeout:        30 * time.Second,
		ForceAttemptHTTP2:      true,
	}
	ua := o.UserAgent
	if ua == "" {
		ua = "Mozilla/5.0 (compatible; LinkPreview/1.0)"
	}
	return &Fetcher{ua: ua, client: &http.Client{
		Transport: tr,
		Timeout:   Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > MaxRedirects {
				return fmt.Errorf("%w: too many redirects", ErrBlocked)
			}
			return checkURL(req.URL)
		},
	}}
}

func checkURL(u *url.URL) error {
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return fmt.Errorf("%w: %s", ErrBlocked, u.Scheme)
	}
	return nil
}

// Fetch returns the preview of rawURL, ErrNoPreview when the page has no
// title or description, or another error.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (*Preview, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if err := checkURL(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", f.ua)
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.1")
	resp, err := f.client.Do(req)
	if err != nil {
		if errors.Is(err, ErrBlocked) {
			return nil, ErrBlocked
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("linkpreview: status %d", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	mt, _, _ := mime.ParseMediaType(ct)
	if mt != "text/html" && mt != "application/xhtml+xml" {
		return nil, ErrNoPreview
	}
	r, err := charset.NewReader(io.LimitReader(resp.Body, MaxBodyBytes), ct)
	if err != nil {
		return nil, ErrNoPreview
	}
	p := parseHead(r)
	p.URL = rawURL
	if p.SiteName == "" {
		p.SiteName = strings.TrimPrefix(resp.Request.URL.Hostname(), "www.")
	}
	p.Title, p.Description, p.SiteName = clip(p.Title, maxTitle), clip(p.Description, maxDesc), clip(p.SiteName, maxSite)
	if p.Title == "" && p.Description == "" {
		return nil, ErrNoPreview
	}
	return p, nil
}

// parseHead reads <title> and the Open Graph, Twitter and description meta
// tags of the document head.
func parseHead(r io.Reader) *Preview {
	z := html.NewTokenizer(r)
	var title, ogTitle, twTitle, desc, ogDesc, twDesc, site string
	inTitle := false
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return pick(ogTitle, twTitle, title, ogDesc, twDesc, desc, site)
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			switch string(name) {
			case "body":
				return pick(ogTitle, twTitle, title, ogDesc, twDesc, desc, site)
			case "title":
				inTitle = tt == html.StartTagToken
			case "meta":
				var key, content string
				for hasAttr {
					var k, v []byte
					k, v, hasAttr = z.TagAttr()
					switch string(k) {
					case "property", "name":
						if key == "" {
							key = strings.ToLower(string(v))
						}
					case "content":
						content = string(v)
					}
				}
				switch key {
				case "og:title":
					ogTitle = content
				case "twitter:title":
					twTitle = content
				case "og:description":
					ogDesc = content
				case "twitter:description":
					twDesc = content
				case "description":
					desc = content
				case "og:site_name":
					site = content
				}
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "head":
				return pick(ogTitle, twTitle, title, ogDesc, twDesc, desc, site)
			case "title":
				inTitle = false
			}
		case html.TextToken:
			if inTitle && title == "" {
				title = string(z.Text())
			}
		}
	}
}

func pick(ogTitle, twTitle, title, ogDesc, twDesc, desc, site string) *Preview {
	first := func(vs ...string) string {
		for _, v := range vs {
			if v = squash(v); v != "" {
				return v
			}
		}
		return ""
	}
	return &Preview{Title: first(ogTitle, twTitle, title), Description: first(ogDesc, twDesc, desc), SiteName: first(site)}
}

// squash collapses whitespace and drops control characters.
func squash(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == utf8.RuneError || (r < 0x20 && r != '\t' && r != '\n' && r != '\r') || r == 0x7f {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}
