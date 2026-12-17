// Package testapp assembles the whole application for integration tests: a
// private PostgreSQL database, a fake clock, the mock Anthropic API and an
// in-memory mailer.
package testapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/isensehostility/whattheclue/internal/ai/fakeanthropic"
	"github.com/isensehostility/whattheclue/internal/app"
	"github.com/isensehostility/whattheclue/internal/config"
	"github.com/isensehostility/whattheclue/internal/game"
	"github.com/isensehostility/whattheclue/internal/gametime"
	"github.com/isensehostility/whattheclue/internal/generator"
	"github.com/isensehostility/whattheclue/internal/mail"
	"github.com/isensehostility/whattheclue/internal/seed"
	"github.com/isensehostility/whattheclue/internal/store"
	"github.com/isensehostility/whattheclue/internal/testutil"
)

// Harness is a running application under test.
type Harness struct {
	T     testing.TB
	App   *app.App
	Cfg   *config.Config
	Store *store.Store
	Clock *gametime.FakeClock
	Cal   gametime.Calendar
	Mail  *mail.Memory
	Mock  *fakeanthropic.Server
	Seeds []generator.Candidate
}

// New builds the application at the given wall-clock time ("2006-01-02 15:04",
// Europe/Amsterdam). Automatic generation is off unless an override enables it.
func New(t testing.TB, now string, overrides ...string) *Harness {
	t.Helper()
	return NewWeb(t, now, nil, overrides...)
}

// NewWeb is New with a web application file system to serve.
func NewWeb(t testing.TB, now string, web fs.FS, overrides ...string) *Harness {
	t.Helper()
	overrides = append([]string{"MYSTERY_GENERATION_ENABLED=false"}, overrides...)
	cfg := testutil.Config(t, overrides...)
	st := testutil.DB(t)
	cal, clock := testutil.Calendar(t, now)
	mem := &mail.Memory{}
	a, err := app.New(cfg, app.Options{Store: st, Clock: clock, Mailer: mem, Logger: testutil.Logger(), Web: web})
	if err != nil {
		t.Fatalf("app: %v", err)
	}
	t.Cleanup(a.Close)
	seeds, err := seed.Embedded()
	if err != nil {
		t.Fatalf("seeds: %v", err)
	}
	return &Harness{T: t, App: a, Cfg: cfg, Store: st, Clock: clock, Cal: cal, Mail: mem, Mock: a.Mock, Seeds: seeds}
}

// Seed inserts the tutorial and all embedded seed mysteries as approved and
// assigns them to dates starting today.
func (h *Harness) Seed() {
	h.T.Helper()
	ctx := context.Background()
	if _, err := seed.Apply(ctx, h.Store, h.Seeds, seed.Options{Tutorial: true, Daily: true}, h.Cal.Now(), testutil.Logger()); err != nil {
		h.T.Fatalf("seed: %v", err)
	}
	h.Tick()
}

// Tick runs one scheduler round (assign dates, lock published, replenish).
func (h *Harness) Tick() {
	h.T.Helper()
	if err := h.App.Scheduler.Tick(context.Background()); err != nil {
		h.T.Fatalf("scheduler tick: %v", err)
	}
}

// Guest creates a new guest player.
func (h *Harness) Guest() game.Actor {
	h.T.Helper()
	p, err := h.Store.CreateGuestPlayer(context.Background(), "test")
	if err != nil {
		h.T.Fatalf("guest: %v", err)
	}
	return game.Actor{PlayerID: p.ID}
}

// SeedByTitle returns the seed mystery with the given title.
func (h *Harness) SeedByTitle(title string) *generator.Candidate {
	h.T.Helper()
	for i := range h.Seeds {
		if h.Seeds[i].Title == title {
			return &h.Seeds[i]
		}
	}
	h.T.Fatalf("no seed mystery titled %q", title)
	return nil
}

// Answers returns one guess per fragment that the mock referee accepts for
// that fragment: its required facts, stated verbatim.
func (h *Harness) Answers(title string) []string {
	c := h.SeedByTitle(title)
	out := make([]string, len(c.Fragments))
	for i, f := range c.Fragments {
		out[i] = strings.Join(f.RequiredFacts, ". ")
	}
	return out
}

// Today returns the title of today's published mystery.
func (h *Harness) Today() string {
	h.T.Helper()
	st, err := h.App.Game.GetState(context.Background(), h.Guest(), game.Target{})
	if err != nil {
		h.T.Fatalf("today: %v", err)
	}
	return st.Title
}

// ---------------------------------------------------------------------------
// HTTP client
// ---------------------------------------------------------------------------

// Client is a browser-like API client with a cookie jar and CSRF handling.
type Client struct {
	h       *Harness
	cookies map[string]*http.Cookie
	CSRF    string
	// Header values added to every request (for example X-Forwarded-For).
	Header http.Header
	// RemoteAddr overrides the peer address of requests.
	RemoteAddr string
}

// Response is a decoded API response.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// JSON decodes the body into v.
func (r *Response) JSON(t testing.TB, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		t.Fatalf("decode %q: %v", r.Body, err)
	}
}

// Code returns the error code of an error response.
func (r *Response) Code() string {
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(r.Body, &e)
	return e.Error.Code
}

// Client returns a new client without a session.
func (h *Harness) Client() *Client {
	return &Client{h: h, cookies: map[string]*http.Cookie{}, Header: http.Header{}}
}

// Visitor returns a client that has opened the site (it holds a guest session
// and a CSRF token).
func (h *Harness) Visitor() *Client {
	h.T.Helper()
	c := h.Client()
	c.Me()
	return c
}

// Me calls GET /api/v1/me and stores the CSRF token.
func (c *Client) Me() map[string]any {
	c.h.T.Helper()
	res := c.Do("GET", "/api/v1/me", nil)
	if res.Status != 200 {
		c.h.T.Fatalf("GET /me: %d %s", res.Status, res.Body)
	}
	var me map[string]any
	res.JSON(c.h.T, &me)
	c.CSRF, _ = me["csrf_token"].(string)
	return me
}

// Cookie returns a stored cookie.
func (c *Client) Cookie(name string) *http.Cookie { return c.cookies[name] }

// SetCookie stores a cookie value, as a browser with a stolen or stale cookie would.
func (c *Client) SetCookie(name, value string) {
	c.cookies[name] = &http.Cookie{Name: name, Value: value}
}

// Raw sends a request with full control over headers and body.
func (c *Client) Raw(method, path string, body io.Reader, header http.Header) *Response {
	req := httptest.NewRequest(method, path, body)
	if c.RemoteAddr != "" {
		req.RemoteAddr = c.RemoteAddr
	}
	for k, vs := range c.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	for k, vs := range header {
		req.Header.Del(k)
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	for _, ck := range c.cookies {
		req.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	c.h.App.Handler.ServeHTTP(rec, req)
	res := rec.Result()
	defer res.Body.Close()
	for _, ck := range res.Cookies() {
		if ck.MaxAge < 0 || ck.Value == "" {
			delete(c.cookies, ck.Name)
		} else {
			c.cookies[ck.Name] = ck
		}
	}
	data, _ := io.ReadAll(res.Body)
	return &Response{Status: res.StatusCode, Header: res.Header, Body: data}
}

// Do sends a JSON request the way the web client does.
func (c *Client) Do(method, path string, body any) *Response {
	header := http.Header{}
	var rd io.Reader
	if method != "GET" && method != "HEAD" {
		if body == nil {
			body = map[string]any{}
		}
		data, err := json.Marshal(body)
		if err != nil {
			c.h.T.Fatalf("marshal: %v", err)
		}
		rd = bytes.NewReader(data)
		header.Set("Content-Type", "application/json")
		header.Set("X-CSRF-Token", c.CSRF)
		header.Set("Origin", c.h.Cfg.PublicBase())
	}
	return c.Raw(method, path, rd, header)
}

// MustJSON sends a request, requires the given status and decodes the body.
func (c *Client) MustJSON(method, path string, body any, want int, out any) {
	c.h.T.Helper()
	res := c.Do(method, path, body)
	if res.Status != want {
		c.h.T.Fatalf("%s %s: status %d, want %d: %s", method, path, res.Status, want, res.Body)
	}
	if out != nil {
		res.JSON(c.h.T, out)
	}
}

// Guess submits a guess for a mystery reference ("today", "tutorial", "3").
func (c *Client) Guess(ref, text, key string) *Response {
	return c.Do("POST", "/api/v1/mysteries/"+ref+"/guesses", map[string]string{"guess": text, "idempotency_key": key})
}

// Register creates an account for this client and refreshes its CSRF token.
func (c *Client) Register(username, email, password string) *Response {
	res := c.Do("POST", "/api/v1/auth/register", map[string]string{"username": username, "email": email, "password": password})
	if res.Status == 201 {
		c.Me()
	}
	return res
}

// Login signs in and refreshes the CSRF token.
func (c *Client) Login(login, password string) *Response {
	res := c.Do("POST", "/api/v1/auth/login", map[string]string{"login": login, "password": password})
	if res.Status == 200 {
		c.Me()
	}
	return res
}

// ---------------------------------------------------------------------------
// Gameplay helpers
// ---------------------------------------------------------------------------

var keySeq atomic.Int64

// Key returns a fresh idempotency key.
func Key() string { return fmt.Sprintf("test-key-%06d", keySeq.Add(1)) }

// Account creates a registered, verified player directly in the database.
func (h *Harness) Account(username string) game.Actor {
	h.T.Helper()
	ctx := context.Background()
	p, err := h.Store.CreateGuestPlayer(ctx, "test")
	if err != nil {
		h.T.Fatalf("player: %v", err)
	}
	if _, err := h.Store.CreateUser(ctx, p.ID, username, strings.ToLower(username)+"@example.test", "$argon2id$unused", "user", true, h.Cal.Now()); err != nil {
		h.T.Fatalf("user %s: %v", username, err)
	}
	return game.Actor{PlayerID: p.ID, Username: username}
}

// State returns the actor's view of a mystery.
func (h *Harness) State(actor game.Actor, target game.Target) *game.State {
	h.T.Helper()
	st, err := h.App.Game.GetState(context.Background(), actor, target)
	if err != nil {
		h.T.Fatalf("state: %v", err)
	}
	return st
}

// Miss submits n distinct guesses that uncover nothing.
func (h *Harness) Miss(actor game.Actor, target game.Target, n int) {
	h.T.Helper()
	for range n {
		text := fmt.Sprintf("purple elephants juggling pineapples %d", keySeq.Add(1))
		res, err := h.App.Game.SubmitGuess(context.Background(), actor, target, text, Key())
		if err != nil {
			h.T.Fatalf("miss: %v", err)
		}
		if res.Guess.Revealed != 0 {
			h.T.Fatalf("nonsense guess %q uncovered %d fragments", text, res.Guess.Revealed)
		}
	}
}

// Solve plays a mystery to the end: first `misses` wrong guesses, then one
// correct guess per fragment. It returns the final state.
func (h *Harness) Solve(actor game.Actor, target game.Target, misses int) *game.State {
	h.T.Helper()
	h.Miss(actor, target, misses)
	st := h.State(actor, target)
	var last *game.GuessResult
	for i, answer := range h.Answers(st.Title) {
		res, err := h.App.Game.SubmitGuess(context.Background(), actor, target, answer, Key())
		if errors.Is(err, game.ErrCompleted) {
			break // an earlier answer already uncovered the remaining fragments
		}
		if errors.Is(err, game.ErrDuplicateGuess) {
			continue // this answer was given earlier in the attempt
		}
		if err != nil {
			h.T.Fatalf("answer %d of %q: %v", i+1, st.Title, err)
		}
		last = res
	}
	final := h.State(actor, target)
	if final.Status != "solved" {
		h.T.Fatalf("%q was not solved by its answers: %+v (last guess %+v)", st.Title, final, last)
	}
	return final
}

// Password is the password of accounts created through the test helpers.
const Password = "correct-horse-battery-staple"

// Member returns a client that is signed in to a freshly registered account.
func (h *Harness) Member(username string) *Client {
	h.T.Helper()
	c := h.Visitor()
	if res := c.Register(username, strings.ToLower(username)+"@example.test", Password); res.Status != 201 {
		h.T.Fatalf("register %s: %d %s", username, res.Status, res.Body)
	}
	return c
}

// Admin returns a client signed in as an administrator. The role is granted
// directly in the database, the way an operator would.
func (h *Harness) Admin(username string) *Client {
	h.T.Helper()
	c := h.Member(username)
	u, err := h.Store.GetUserByLogin(context.Background(), username)
	if err != nil {
		h.T.Fatalf("admin user: %v", err)
	}
	if err := h.Store.SetUserRole(context.Background(), u.ID, "admin"); err != nil {
		h.T.Fatalf("grant admin: %v", err)
	}
	c.Me()
	return c
}

// WaitMail waits until n messages have been sent and returns them.
func (h *Harness) WaitMail(n int) []mail.Message {
	h.T.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if sent := h.Mail.All(); len(sent) >= n {
			return sent
		}
		if time.Now().After(deadline) {
			h.T.Fatalf("expected %d emails, got %d", n, len(h.Mail.All()))
		}
		time.Sleep(5 * time.Millisecond)
	}
}
