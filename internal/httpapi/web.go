package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/isensehostility/whattheclue/internal/config"
)

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// webApp serves the embedded single-page application.
type webApp struct {
	fsys   fs.FS
	index  []byte
	csp    string
	static http.Handler
}

// announcerStyleHash is the SHA-256 of the style attribute of SvelteKit's
// #svelte-announcer element. The stylesheet hides that element as well, so a
// changed attribute in a future SvelteKit release only produces a console
// report, never a visual change.
const announcerStyleHash = "sha256-S8qMpvofolR8Mpjy4kQvEm7m1q8clzU4dfDH0AmvZjo="

var inlineScriptRe = regexp.MustCompile(`(?s)<script(\s[^>]*)?>(.*?)</script>`)

const placeholderIndex = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>__WTC_APP_NAME__</title>
<meta name="robots" content="__WTC_ROBOTS__"></head><body><p>The web interface has not been built. Run <code>make web</code>; the API is available under <code>/api/v1</code>.</p></body></html>`

func newWebApp(fsys fs.FS, cfg *config.Config) (*webApp, error) {
	raw, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		raw = []byte(placeholderIndex)
	}
	robots := "index, follow"
	if cfg.NoIndex {
		robots = "noindex, nofollow"
	}
	// Runtime values are substituted once at startup, so the same image serves
	// any environment. Only public, non-secret values are ever placed here.
	page := strings.NewReplacer(
		"__WTC_PUBLIC_URL__", html.EscapeString(cfg.PublicBase()),
		"__WTC_APP_NAME__", html.EscapeString(cfg.AppName),
		"__WTC_ROBOTS__", robots,
		"__WTC_ENV__", html.EscapeString(cfg.Env),
	).Replace(string(raw))

	// Inline scripts (the theme bootstrap and SvelteKit's loader) are allowed
	// by hash, so the policy needs neither 'unsafe-inline' nor nonces.
	var hashes []string
	for _, m := range inlineScriptRe.FindAllStringSubmatch(page, -1) {
		if strings.Contains(m[1], "src=") || strings.TrimSpace(m[2]) == "" {
			continue
		}
		sum := sha256.Sum256([]byte(m[2]))
		hashes = append(hashes, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	csp := strings.Join([]string{
		"default-src 'self'",
		strings.TrimSpace("script-src 'self' " + strings.Join(hashes, " ")),
		"style-src 'self'",
		// The only inline style in the application is the fixed attribute on
		// SvelteKit's screen-reader route announcer; it is allowed by hash.
		"style-src-attr 'unsafe-hashes' '" + announcerStyleHash + "'",
		"img-src 'self' data:",
		"font-src 'self'",
		"connect-src 'self'",
		"manifest-src 'self'",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}, "; ")
	return &webApp{fsys: fsys, index: []byte(page), csp: csp, static: http.FileServerFS(fsys)}, nil
}

var spaRoutes = []*regexp.Regexp{
	regexp.MustCompile(`^/$`),
	regexp.MustCompile(`^/(archive|leaderboard|stats|account|login|register|forgot-password|reset-password|verify-email|how-to-play|about|privacy|terms)/?$`),
	regexp.MustCompile(`^/archive/[0-9]{1,7}/?$`),
	regexp.MustCompile(`^/admin(/[a-z0-9-]+){0,3}/?$`),
}

func knownRoute(p string) bool {
	for _, re := range spaRoutes {
		if re.MatchString(p) {
			return true
		}
	}
	return false
}

func (s *Server) handleWeb(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.web == nil {
		http.NotFound(w, r)
		return
	}
	p := path.Clean("/" + r.URL.Path)
	name := strings.TrimPrefix(p, "/")
	if name != "" && name != "index.html" {
		if info, err := fs.Stat(s.web.fsys, name); err == nil && !info.IsDir() {
			if strings.HasPrefix(p, "/_app/immutable/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "public, max-age=3600")
			}
			s.web.static.ServeHTTP(w, r)
			return
		}
	}
	// Missing assets are real 404s; only navigations fall back to the app shell.
	if strings.HasPrefix(p, "/_app/") || path.Ext(p) != "" {
		http.NotFound(w, r)
		return
	}
	status := http.StatusOK
	if !knownRoute(p) {
		status = http.StatusNotFound
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	if strings.HasPrefix(p, "/admin") || status == http.StatusNotFound {
		h.Set("X-Robots-Tag", "noindex, nofollow")
	}
	w.WriteHeader(status)
	if r.Method == http.MethodGet {
		_, _ = w.Write(s.web.index)
	}
}

func (s *Server) handleRobots(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	if s.cfg.NoIndex {
		_, _ = fmt.Fprint(w, "User-agent: *\nDisallow: /\n")
		return
	}
	_, _ = fmt.Fprintf(w, "User-agent: *\nAllow: /\nDisallow: /api/\nDisallow: /admin\nDisallow: /account\nDisallow: /reset-password\nDisallow: /verify-email\n\nSitemap: %s/sitemap.xml\n", s.cfg.PublicBase())
}

func (s *Server) handleSitemap(w http.ResponseWriter, _ *http.Request) {
	if s.cfg.NoIndex {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n")
	for _, p := range []string{"/", "/how-to-play", "/archive", "/leaderboard", "/about", "/privacy", "/terms"} {
		fmt.Fprintf(&b, "  <url><loc>%s%s</loc></url>\n", html.EscapeString(s.cfg.PublicBase()), p)
	}
	b.WriteString("</urlset>\n")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(b.Bytes())
}
