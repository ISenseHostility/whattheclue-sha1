package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"runtime/debug"
	"strings"
	"time"

	"github.com/isensehostility/whattheclue/internal/auth"
	"github.com/isensehostility/whattheclue/internal/game"
	"github.com/isensehostility/whattheclue/internal/store"
)

type ctxKey int

const (
	keyRequestID ctxKey = iota
	keyClientIP
	keyHTTPS
)

func requestIDFrom(ctx context.Context) string {
	v, _ := ctx.Value(keyRequestID).(string)
	return v
}

func clientIP(ctx context.Context) string {
	v, _ := ctx.Value(keyClientIP).(string)
	return v
}

func isHTTPS(ctx context.Context) bool {
	v, _ := ctx.Value(keyHTTPS).(bool)
	return v
}

// ---------------------------------------------------------------------------
// Generic middleware
// ---------------------------------------------------------------------------

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if err, ok := rec.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(rec)
				}
				s.log.Error("panic in handler", "request_id", requestIDFrom(r.Context()), "panic", fmt.Sprint(rec), "stack", string(debug.Stack()))
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": map[string]string{"code": "internal", "message": "Something went wrong on our side. Please try again."}})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func validRequestID(id string) bool {
	if len(id) < 8 || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func (s *Server) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if !validRequestID(id) {
			b := make([]byte, 12)
			_, _ = rand.Read(b)
			id = hex.EncodeToString(b)
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), keyRequestID, id)))
	})
}

func (s *Server) trusted(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, p := range s.cfg.TrustedProxies {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// realIP determines the client address. Forwarding headers are honoured only
// when the direct peer is a configured trusted proxy; otherwise anyone could
// spoof their address and dodge rate limits.
func (s *Server) realIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		ip := host
		https := r.TLS != nil
		if peer, err := netip.ParseAddr(host); err == nil {
			ip = peer.Unmap().String()
			if s.trusted(peer) {
				// Walk X-Forwarded-For from the right, skipping trusted hops.
				parts := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
				for i := len(parts) - 1; i >= 0; i-- {
					a, err := netip.ParseAddr(strings.TrimSpace(parts[i]))
					if err != nil {
						break
					}
					ip = a.Unmap().String()
					if !s.trusted(a) {
						break
					}
				}
				if proto := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])); proto != "" {
					https = proto == "https"
				}
			}
		}
		ctx := context.WithValue(r.Context(), keyClientIP, ip)
		ctx = context.WithValue(ctx, keyHTTPS, https)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// accessLog writes one structured line per request. It logs the route
// pattern, never the query string, bodies, cookies or the raw client address.
func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			return
		}
		route := r.Pattern
		if route == "" || route == "/" {
			route = "web"
			if strings.HasPrefix(r.URL.Path, "/_app/") {
				return // static assets are noise
			}
		}
		level := s.log.Info
		if sw.status >= 500 {
			level = s.log.Error
		}
		level("http request",
			"request_id", requestIDFrom(r.Context()), "method", r.Method, "route", route, "status", sw.status,
			"duration_ms", time.Since(start).Milliseconds(), "bytes", sw.bytes,
			"client", auth.IPHash(s.cfg.SessionSecret, clientIP(r.Context())))
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "accelerometer=(), camera=(), geolocation=(), gyroscope=(), microphone=(), payment=(), usb=(), browsing-topics=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if isHTTPS(r.Context()) {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if s.cfg.NoIndex {
			h.Set("X-Robots-Tag", "noindex, nofollow")
		}
		csp := "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
		if s.web != nil && !strings.HasPrefix(r.URL.Path, "/api/") {
			csp = s.web.csp
		}
		h.Set("Content-Security-Policy", csp)
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------------------
// API wrapper: sessions, CSRF, rate limits, roles
// ---------------------------------------------------------------------------

// reqCtx is what an API handler knows about the caller.
type reqCtx struct {
	w        http.ResponseWriter
	token    string         // session token (empty without a session)
	session  *store.Session // nil without a session
	actor    game.Actor
	ip       string
	setToken string // new cookie to set (after rotation)
}

func (c *reqCtx) user() *store.User {
	if c.session == nil {
		return nil
	}
	return c.session.User
}

type apiHandler func(r *http.Request, c *reqCtx) (any, error)

type routeConfig struct {
	session   string // "required" (default) | "create" | "none"
	admin     bool
	authLimit bool
	maxBody   int64
}

type routeOpt func(*routeConfig)

func noSession() routeOpt     { return func(c *routeConfig) { c.session = "none" } }
func createSession() routeOpt { return func(c *routeConfig) { c.session = "create" } }
func admin() routeOpt         { return func(c *routeConfig) { c.admin = true } }
func authLimited() routeOpt   { return func(c *routeConfig) { c.authLimit = true } }
func bodyLimit(n int64) routeOpt {
	return func(c *routeConfig) { c.maxBody = n }
}

// created is returned by handlers that want a 201 status.
type created struct{ body any }

// noContent is returned by handlers without a response body.
type noContent struct{}

func (s *Server) api(h apiHandler, opts ...routeOpt) http.Handler {
	rc := routeConfig{session: "required", maxBody: 16 << 10}
	for _, o := range opts {
		o(&rc)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, rc.maxBody)
		c := &reqCtx{w: w, ip: clientIP(r.Context())}

		// A blanket per-address limit protects every endpoint.
		if ok, wait := s.limiter.Allow("api:"+c.ip, 300, time.Minute); !ok {
			s.writeError(w, r, tooMany(wait, ""))
			return
		}
		if rc.authLimit {
			if ok, wait := s.limiter.Allow("auth:"+c.ip, s.cfg.AuthPerIPPer15Min, 15*time.Minute); !ok {
				s.writeError(w, r, tooMany(wait, "Too many attempts. Please wait a few minutes and try again."))
				return
			}
		}

		unsafe := r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
		if unsafe && !s.originAllowed(r) {
			s.writeError(w, r, errCSRF)
			return
		}

		if rc.session != "none" {
			if err := s.loadSession(r, c); err != nil {
				s.writeError(w, r, err)
				return
			}
			if c.session == nil {
				if rc.session != "create" {
					s.writeError(w, r, errNoSession)
					return
				}
				if err := s.newGuestSession(r, c); err != nil {
					s.writeError(w, r, err)
					return
				}
			}
			if unsafe && !auth.VerifyCSRF(s.cfg.SessionSecret, c.token, r.Header.Get("X-CSRF-Token")) {
				s.writeError(w, r, errCSRF)
				return
			}
			if rc.admin {
				u := c.user()
				if u == nil {
					s.writeError(w, r, errLoginNeeded)
					return
				}
				if u.Role != "admin" {
					s.writeError(w, r, errForbidden)
					return
				}
			}
		}

		out, err := h(r, c)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		switch v := out.(type) {
		case noContent:
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNoContent)
		case created:
			writeJSON(w, http.StatusCreated, v.body)
		default:
			writeJSON(w, http.StatusOK, out)
		}
	})
}

// originAllowed rejects state-changing requests that a browser sent from
// another site. Requests without an Origin header (non-browser clients) still
// need the CSRF token, which a cross-site page cannot read.
func (s *Server) originAllowed(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		if !(site == "same-site" && !s.cfg.IsProduction()) {
			return false
		}
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Scheme, s.cfg.PublicURL.Scheme) && strings.EqualFold(u.Host, s.cfg.PublicURL.Host) {
		return true
	}
	// The request's own host is always acceptable: that is what "same origin" means.
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if s.cfg.Env == "development" || s.cfg.Env == "test" {
		h := u.Hostname()
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	}
	return false
}

func (s *Server) cookie(value string, maxAge int) *http.Cookie {
	// Secure follows SESSION_COOKIE_SECURE, which the configuration forces to
	// true in production; plain-HTTP local development needs it off.
	return &http.Cookie{ //nolint:gosec // see above
		Name:     s.cfg.SessionCookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   s.cfg.SessionCookieSecure,
		SameSite: http.SameSiteLaxMode,
	}
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, s.cookie(token, int(s.cfg.SessionDuration.Seconds())))
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, s.cookie("", -1))
}

func (s *Server) actorOf(sess *store.Session) game.Actor {
	a := game.Actor{PlayerID: sess.PlayerID, GuestAlias: sess.GuestAlias}
	if sess.User != nil {
		a.Username = sess.User.Username
		a.GuestAlias = nil
		a.Unverified = s.cfg.EmailVerificationRequired && sess.User.EmailVerifiedAt == nil
	}
	return a
}

func (s *Server) loadSession(r *http.Request, c *reqCtx) error {
	ck, err := r.Cookie(s.cfg.SessionCookieName)
	if err != nil || !auth.ValidTokenFormat(ck.Value) {
		return nil //nolint:nilerr // no cookie or a malformed one simply means "no session"
	}
	now := s.cal.Now()
	hash := auth.HashToken(ck.Value)
	sess, err := s.st.GetSession(r.Context(), hash, now)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	c.token, c.session, c.actor = ck.Value, sess, s.actorOf(sess)
	// Slide the expiry at most once an hour to keep writes rare.
	if now.Sub(sess.LastSeenAt) > time.Hour {
		if err := s.st.TouchSession(r.Context(), hash, sess.PlayerID, now, now.Add(s.cfg.SessionDuration)); err != nil {
			s.log.Warn("touch session", "error", err)
		} else {
			s.setSessionCookie(c.w, ck.Value)
		}
	}
	return nil
}

// newGuestSession creates an anonymous player and its session.
func (s *Server) newGuestSession(r *http.Request, c *reqCtx) error {
	if ok, wait := s.limiter.Allow("newsession:"+c.ip, s.cfg.NewSessionsPerIPPerHr, time.Hour); !ok {
		return tooMany(wait, "Too many new sessions from your network. Please try again later.")
	}
	var token string
	err := s.st.Tx(r.Context(), func(q *store.Queries) error {
		p, err := q.CreateGuestPlayer(r.Context(), auth.IPHash(s.cfg.SessionSecret, c.ip))
		if err != nil {
			return err
		}
		t, hash, err := auth.NewToken()
		if err != nil {
			return err
		}
		token = t
		now := s.cal.Now()
		if err := q.CreateSession(r.Context(), hash, p.ID, nil, now.Add(s.cfg.SessionDuration)); err != nil {
			return err
		}
		c.session = &store.Session{PlayerID: p.ID, PlayerKind: "guest", ExpiresAt: now.Add(s.cfg.SessionDuration), LastSeenAt: now}
		return nil
	})
	if err != nil {
		return err
	}
	c.token, c.actor = token, s.actorOf(c.session)
	s.setSessionCookie(c.w, token)
	return nil
}

// rotateSession replaces the current session with a fresh one for the given
// player and user. Used on every change of privilege (login, registration,
// password change) so a token captured earlier is useless afterwards.
func (s *Server) rotateSession(ctx context.Context, q *store.Queries, c *reqCtx, playerID string, userID *string) error {
	if c.token != "" {
		if err := q.DeleteSession(ctx, auth.HashToken(c.token)); err != nil {
			return err
		}
	}
	token, hash, err := auth.NewToken()
	if err != nil {
		return err
	}
	if err := q.CreateSession(ctx, hash, playerID, userID, s.cal.Now().Add(s.cfg.SessionDuration)); err != nil {
		return err
	}
	c.setToken = token
	return nil
}

// commitSession applies a rotated session to the response after the
// transaction that created it has committed.
func (s *Server) commitSession(r *http.Request, c *reqCtx) error {
	if c.setToken == "" {
		return nil
	}
	s.setSessionCookie(c.w, c.setToken)
	sess, err := s.st.GetSession(r.Context(), auth.HashToken(c.setToken), s.cal.Now())
	if err != nil {
		return err
	}
	c.token, c.session, c.actor, c.setToken = c.setToken, sess, s.actorOf(sess), ""
	return nil
}
