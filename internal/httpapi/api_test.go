package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/isensehostility/whattheclue/internal/testapp"
)

var ctx = context.Background()

const clock = "2026-03-10 12:00"

func start(t *testing.T, overrides ...string) *testapp.Harness {
	t.Helper()
	h := testapp.New(t, clock, overrides...)
	h.Seed()
	return h
}

type gameState struct {
	Kind       string `json:"kind"`
	Number     int    `json:"number"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	GuessCount int    `json:"guess_count"`
	FoundCount int    `json:"found_count"`
	Official   bool   `json:"official"`
	Fragments  []struct {
		Position   int     `json:"position"`
		Discovered bool    `json:"discovered"`
		Text       *string `json:"text"`
	} `json:"fragments"`
	Rank *struct {
		Rank  int `json:"rank"`
		Total int `json:"total"`
	} `json:"rank"`
}

type guessResult struct {
	Guess struct {
		Seq      int    `json:"seq"`
		Outcome  string `json:"outcome"`
		Revealed int    `json:"revealed"`
		Answer   string `json:"answer"`
		Message  string `json:"message"`
	} `json:"guess"`
	Replayed bool      `json:"replayed"`
	State    gameState `json:"state"`
}

func today(t *testing.T, c *testapp.Client) gameState {
	t.Helper()
	var st gameState
	c.MustJSON("GET", "/api/v1/mysteries/today", nil, 200, &st)
	return st
}

// solve plays today's mystery through the API and returns the final state.
func solve(t *testing.T, h *testapp.Harness, c *testapp.Client, ref string) gameState {
	t.Helper()
	var st gameState
	c.MustJSON("GET", "/api/v1/mysteries/"+ref, nil, 200, &st)
	for _, answer := range h.Answers(st.Title) {
		res := c.Guess(ref, answer, testapp.Key())
		if res.Status == 409 {
			continue
		}
		if res.Status != 200 {
			t.Fatalf("guess: %d %s", res.Status, res.Body)
		}
	}
	c.MustJSON("GET", "/api/v1/mysteries/"+ref, nil, 200, &st)
	if st.Status != "solved" {
		t.Fatalf("not solved: %+v", st)
	}
	return st
}

// ---------------------------------------------------------------------------
// Sessions and CSRF
// ---------------------------------------------------------------------------

func TestSessionLifecycle(t *testing.T) {
	h := start(t)
	c := h.Client()

	// Without a session the game API refuses, and does not create one.
	res := c.Do("GET", "/api/v1/mysteries/today", nil)
	if res.Status != 401 || res.Code() != "no_session" {
		t.Fatalf("no session: %d %s", res.Status, res.Body)
	}
	if len(res.Header.Values("Set-Cookie")) != 0 {
		t.Error("a game request created a session")
	}

	res = c.Do("GET", "/api/v1/me", nil)
	if res.Status != 200 {
		t.Fatalf("GET /me: %d", res.Status)
	}
	ck := c.Cookie(h.Cfg.SessionCookieName)
	if ck == nil {
		t.Fatal("no session cookie")
	}
	if !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" || ck.MaxAge <= 0 {
		t.Errorf("cookie attributes: HttpOnly=%v SameSite=%v Path=%q MaxAge=%d", ck.HttpOnly, ck.SameSite, ck.Path, ck.MaxAge)
	}
	if bytes.Contains(res.Body, []byte(ck.Value)) {
		t.Error("the session token is exposed in the response body")
	}
	if res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q on a personal API response", res.Header.Get("Cache-Control"))
	}
	var me struct {
		Guest bool   `json:"guest"`
		CSRF  string `json:"csrf_token"`
		Admin bool   `json:"admin"`
	}
	res.JSON(t, &me)
	if !me.Guest || me.CSRF == "" || me.Admin {
		t.Errorf("me = %+v", me)
	}

	// Only a hash of the token is stored.
	var n int
	sum := sha256.Sum256([]byte(ck.Value))
	if err := h.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE token_hash = $1`, sum[:]).Scan(&n); err != nil || n != 1 {
		t.Errorf("session row by hash: %d, %v", n, err)
	}
	var leaked int
	_ = h.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE encode(token_hash, 'escape') LIKE '%' || $1 || '%'`, ck.Value).Scan(&leaked)
	if leaked != 0 {
		t.Error("the plaintext session token is stored in the database")
	}

	// A second call keeps the same session.
	c.Me()
	if c.Cookie(h.Cfg.SessionCookieName).Value != ck.Value {
		t.Error("the session changed between requests")
	}

	// Forged, malformed and expired cookies are not sessions.
	for _, bad := range []string{"nonsense", strings.Repeat("A", 43), ck.Value + "x", "../../etc/passwd"} {
		f := h.Client()
		f.SetCookie(h.Cfg.SessionCookieName, bad)
		if res := f.Do("GET", "/api/v1/mysteries/today", nil); res.Status != 401 {
			t.Errorf("cookie %q: %d", bad, res.Status)
		}
	}
	h.Clock.Advance(h.Cfg.SessionDuration + time.Hour)
	if res := c.Do("GET", "/api/v1/mysteries/today", nil); res.Status != 401 {
		t.Errorf("expired session: %d", res.Status)
	}
}

func TestCSRFProtection(t *testing.T) {
	h := start(t)
	c := h.Visitor()
	body := `{"guess":"the butler did it","idempotency_key":"csrf-test-key-1"}`
	post := func(header http.Header) *testapp.Response {
		if header.Get("Content-Type") == "" {
			header.Set("Content-Type", "application/json")
		}
		return c.Raw("POST", "/api/v1/mysteries/today/guesses", strings.NewReader(body), header)
	}
	other := h.Visitor()

	cases := map[string]http.Header{
		"no token":               {},
		"empty token":            {"X-Csrf-Token": {""}},
		"garbage token":          {"X-Csrf-Token": {"not-the-token"}},
		"another session token":  {"X-Csrf-Token": {other.CSRF}},
		"cross-site origin":      {"X-Csrf-Token": {c.CSRF}, "Origin": {"https://evil.example"}},
		"lookalike origin":       {"X-Csrf-Token": {c.CSRF}, "Origin": {h.Cfg.PublicBase() + ".evil.example"}},
		"null origin":            {"X-Csrf-Token": {c.CSRF}, "Origin": {"null"}},
		"cross-site fetch":       {"X-Csrf-Token": {c.CSRF}, "Sec-Fetch-Site": {"cross-site"}},
		"token in query ignored": {"Origin": {h.Cfg.PublicBase()}},
	}
	for name, hd := range cases {
		res := post(hd)
		if res.Status != 403 || res.Code() != "csrf" {
			t.Errorf("%s: %d %s", name, res.Status, res.Body)
		}
	}
	if st := today(t, c); st.GuessCount != 0 {
		t.Fatalf("a forged request was accepted: %d guesses", st.GuessCount)
	}
	// The genuine request works.
	if res := post(http.Header{"X-Csrf-Token": {c.CSRF}, "Origin": {h.Cfg.PublicBase()}, "Sec-Fetch-Site": {"same-origin"}}); res.Status != 200 {
		t.Fatalf("legitimate request: %d %s", res.Status, res.Body)
	}
	// State-changing GETs do not exist.
	for _, p := range []string{"/api/v1/mysteries/today/give-up", "/api/v1/auth/logout", "/api/v1/account"} {
		if res := c.Do("GET", p, nil); res.Status == 200 || res.Status == 204 {
			t.Errorf("GET %s = %d", p, res.Status)
		}
	}
}

func TestRequestBodyHandling(t *testing.T) {
	h := start(t)
	c := h.Visitor()
	send := func(contentType, body string) *testapp.Response {
		return c.Raw("POST", "/api/v1/mysteries/today/guesses", strings.NewReader(body), http.Header{
			"Content-Type": {contentType}, "X-Csrf-Token": {c.CSRF}, "Origin": {h.Cfg.PublicBase()}})
	}
	cases := []struct {
		name, ct, body string
		status         int
		code           string
	}{
		{"form post", "application/x-www-form-urlencoded", "guess=x&idempotency_key=abcdefgh", 415, "unsupported_media_type"},
		{"text/plain", "text/plain", `{"guess":"hello there","idempotency_key":"abcdefgh"}`, 415, "unsupported_media_type"},
		{"malformed", "application/json", `{"guess":`, 400, "bad_request"},
		{"unknown field", "application/json", `{"guess":"hello there","idempotency_key":"abcdefgh","reveal":true}`, 400, "bad_request"},
		{"trailing data", "application/json", `{"guess":"hello there","idempotency_key":"abcdefgh"}{"x":1}`, 400, "bad_request"},
		{"wrong type", "application/json", `{"guess":["hello"],"idempotency_key":"abcdefgh"}`, 400, "bad_request"},
		{"huge body", "application/json", `{"guess":"` + strings.Repeat("a", 40000) + `","idempotency_key":"abcdefgh"}`, 413, "too_large"},
	}
	for _, tc := range cases {
		res := send(tc.ct, tc.body)
		if res.Status != tc.status || res.Code() != tc.code {
			t.Errorf("%s: %d %s, want %d %s", tc.name, res.Status, res.Code(), tc.status, tc.code)
		}
	}
	var e struct {
		Error struct {
			Code, Message, RequestID string
		} `json:"error"`
	}
	res := send("application/json", `{"guess":`)
	if err := json.Unmarshal(res.Body, &struct {
		Error *struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}{}); err != nil {
		t.Fatalf("error body is not JSON: %s", res.Body)
	}
	_ = e
	if res.Header.Get("X-Request-Id") == "" || !bytes.Contains(res.Body, []byte(res.Header.Get("X-Request-Id"))) {
		t.Errorf("error response lacks a request id: headers %v body %s", res.Header, res.Body)
	}
	if st := today(t, c); st.GuessCount != 0 {
		t.Errorf("malformed requests were counted: %d", st.GuessCount)
	}
}

// ---------------------------------------------------------------------------
// Game API
// ---------------------------------------------------------------------------

func TestGameAPIHidesTheSolution(t *testing.T) {
	h := start(t)
	c := h.Visitor()
	res := c.Do("GET", "/api/v1/mysteries/today", nil)
	if res.Status != 200 {
		t.Fatalf("%d %s", res.Status, res.Body)
	}
	var st gameState
	res.JSON(t, &st)
	seed := h.SeedByTitle(st.Title)
	quoted := func(s string) []byte {
		b, _ := json.Marshal(s)
		return b[1 : len(b)-1]
	}
	check := func(where string, body []byte, allow map[int]bool) {
		t.Helper()
		for i, f := range seed.Fragments {
			if !allow[i] && bytes.Contains(body, quoted(f.Body)) {
				t.Errorf("%s: fragment %d text is exposed", where, i+1)
			}
			if bytes.Contains(body, quoted(f.Criteria)) {
				t.Errorf("%s: evaluation criteria of fragment %d are exposed", where, i+1)
			}
			for _, fact := range append(append([]string{}, f.RequiredFacts...), f.OptionalFacts...) {
				if !allow[i] && bytes.Contains(body, quoted(fact)) {
					t.Errorf("%s: a fact of fragment %d is exposed", where, i+1)
				}
			}
		}
		if bytes.Contains(body, quoted(seed.PremiseSummary)) {
			t.Errorf("%s: the premise summary is exposed", where)
		}
	}
	check("fresh state", res.Body, nil)
	for _, f := range st.Fragments {
		if f.Text != nil {
			t.Errorf("fragment %d has text", f.Position)
		}
	}
	for _, p := range []string{"/api/v1/daily", "/api/v1/archive", "/api/v1/leaderboard", "/api/v1/stats", "/api/v1/config", "/api/v1/me"} {
		r := c.Do("GET", p, nil)
		if r.Status != 200 {
			t.Errorf("GET %s: %d", p, r.Status)
		}
		check(p, r.Body, nil)
	}

	// A wrong guess reveals nothing; a right one reveals exactly its fragment(s).
	check("miss", c.Guess("today", "the mayor was secretly a penguin", testapp.Key()).Body, nil)

	// A yes/no question gets a one-word answer and nothing else about the story.
	q := c.Guess("today", "Is anyone else involved in this?", testapp.Key())
	check("question", q.Body, nil)
	var raw struct {
		Guess map[string]any `json:"guess"`
	}
	q.JSON(t, &raw)
	switch raw.Guess["answer"] {
	case "yes", "no", "irrelevant":
	default:
		t.Errorf("question answer = %v", raw.Guess["answer"])
	}
	keys := slices.Sorted(maps.Keys(raw.Guess))
	if want := []string{"answer", "message", "outcome", "revealed", "seq", "text"}; !slices.Equal(keys, want) {
		t.Errorf("guess fields = %v, want %v", keys, want)
	}
	hit := c.Guess("today", h.Answers(st.Title)[0], testapp.Key())
	var gr guessResult
	hit.JSON(t, &gr)
	allow := map[int]bool{}
	for i, f := range gr.State.Fragments {
		if f.Discovered {
			allow[i] = true
		}
	}
	if !allow[0] || len(allow) != gr.Guess.Revealed {
		t.Fatalf("discovered %v after revealing %d", allow, gr.Guess.Revealed)
	}
	// The submitted guess text itself is echoed back, so allow fragment 1's facts.
	check("hit", hit.Body, allow)

	// Another player still sees nothing.
	check("other player", h.Visitor().Do("GET", "/api/v1/mysteries/today", nil).Body, nil)
}

func TestGuessEndpointStatuses(t *testing.T) {
	h := start(t)
	c := h.Visitor()
	st := today(t, c)

	key := testapp.Key()
	first := c.Guess("today", "the gardener hid the letter", key)
	if first.Status != 200 {
		t.Fatalf("%d %s", first.Status, first.Body)
	}
	var a, b guessResult
	first.JSON(t, &a)
	c.Guess("today", "the gardener hid the letter", key).JSON(t, &b)
	if a.Replayed || !b.Replayed || b.State.GuessCount != 1 {
		t.Errorf("idempotent replay: %+v / %+v", a, b)
	}
	if res := c.Guess("today", "The gardener hid the LETTER.", testapp.Key()); res.Status != 409 || res.Code() != "duplicate_guess" {
		t.Errorf("duplicate: %d %s", res.Status, res.Body)
	}

	for _, tc := range []struct {
		text, key string
		status    int
	}{
		{"", testapp.Key(), 422},
		{"ab", testapp.Key(), 422},
		{strings.Repeat("x", h.Cfg.MaxGuessLength+1), testapp.Key(), 422},
		{"a valid guess text", "bad key!", 400},
		{"a valid guess text", "", 400},
	} {
		if res := c.Guess("today", tc.text, tc.key); res.Status != tc.status {
			t.Errorf("guess %.15q key %.10q: %d %s, want %d", tc.text, tc.key, res.Status, res.Body, tc.status)
		}
	}

	// Provider failures: 503, a retry hint, and no charge.
	for _, token := range []string{"[mock:overloaded]", "[mock:invalid]", "[mock:foreign-id]", "[mock:refusal]"} {
		res := c.Guess("today", "my idea "+token, testapp.Key())
		if res.Status != 503 || res.Code() != "evaluation_unavailable" {
			t.Errorf("%s: %d %s", token, res.Status, res.Body)
		}
		if bytes.Contains(res.Body, []byte("anthropic")) || bytes.Contains(res.Body, []byte("529")) || bytes.Contains(res.Body, []byte("claude")) {
			t.Errorf("%s: provider details leak to the player: %s", token, res.Body)
		}
	}
	if got := today(t, c); got.GuessCount != 1 {
		t.Fatalf("failed evaluations were charged: %d", got.GuessCount)
	}

	// Unknown and future mysteries.
	for _, ref := range []string{fmt.Sprint(st.Number + 1), "999999", "0", "-1", "abc", "1e3", "today%2f..", "12345678"} {
		if res := c.Do("GET", "/api/v1/mysteries/"+ref, nil); res.Status != 404 {
			t.Errorf("GET mysteries/%s: %d", ref, res.Status)
		}
		if res := c.Guess(ref, "peeking at the future", testapp.Key()); res.Status != 404 {
			t.Errorf("guess on %s: %d", ref, res.Status)
		}
	}

	solve(t, h, c, "today")
	if res := c.Guess("today", "one more idea afterwards", testapp.Key()); res.Status != 409 || res.Code() != "already_completed" {
		t.Errorf("guess after solving: %d %s", res.Status, res.Body)
	}
	if res := c.Do("POST", "/api/v1/mysteries/today/give-up", nil); res.Status != 409 {
		t.Errorf("give up after solving: %d", res.Status)
	}
	// Only the tutorial can be reset.
	if res := c.Do("POST", "/api/v1/mysteries/today/reset", nil); res.Status == 200 {
		t.Error("today's mystery was reset")
	}
	if got := today(t, c); got.Status != "solved" {
		t.Errorf("status after reset attempt: %s", got.Status)
	}
	var tut gameState
	c.MustJSON("POST", "/api/v1/mysteries/tutorial/reset", nil, 200, &tut)
	if tut.Kind != "tutorial" || tut.Status != "not_started" {
		t.Errorf("tutorial reset: %+v", tut)
	}
}

func TestGiveUpEndpoint(t *testing.T) {
	h := start(t)
	c := h.Visitor()
	c.Guess("today", "an honest but wrong attempt", testapp.Key())
	var st gameState
	c.MustJSON("POST", "/api/v1/mysteries/today/give-up", nil, 200, &st)
	if st.Status != "gave_up" || st.Official || st.Rank != nil {
		t.Fatalf("state = %+v", st)
	}
	for _, f := range st.Fragments {
		if f.Text == nil || f.Discovered {
			t.Errorf("fragment %d after giving up: %+v", f.Position, f)
		}
	}
}

func TestPublicEndpointsAndPagination(t *testing.T) {
	h := start(t)
	c := h.Visitor()
	var cfg map[string]any
	h.Client().MustJSON("GET", "/api/v1/config", nil, 200, &cfg)
	for _, k := range []string{"app_name", "environment", "public_url", "timezone", "registration_enabled", "max_guess_length", "mock_ai", "version"} {
		if _, ok := cfg[k]; !ok {
			t.Errorf("config lacks %q", k)
		}
	}
	raw, _ := json.Marshal(cfg)
	for _, secret := range []string{h.Cfg.SessionSecret, "DATABASE", "postgres://", "api_key", "smtp", "secret"} {
		if bytes.Contains(bytes.ToLower(raw), bytes.ToLower([]byte(secret))) {
			t.Errorf("public config contains %q: %s", secret, raw)
		}
	}

	for _, q := range []string{"?page=0", "?page=-5", "?page=abc", "?page=999999", "?page_size=100000", "?difficulty=99", "?status=bogus", "?sort=sideways", "?q=" + strings.Repeat("x", 500), "?q=%25%27%3B--"} {
		if res := c.Do("GET", "/api/v1/archive"+q, nil); res.Status != 200 && res.Status != 400 {
			t.Errorf("archive%s: %d %s", q, res.Status, res.Body)
		}
	}
	for _, q := range []string{"?date=tomorrow", "?date=2026-13-45", "?date=2099-01-01", "?date=1999-01-01", "?page=-1"} {
		if res := c.Do("GET", "/api/v1/leaderboard"+q, nil); res.Status >= 500 {
			t.Errorf("leaderboard%s: %d %s", q, res.Status, res.Body)
		}
	}
	if res := c.Do("GET", "/api/v1/leaderboard?date="+h.Cal.Today().AddDays(1).String(), nil); res.Status != 404 {
		t.Errorf("tomorrow's leaderboard: %d", res.Status)
	}
	if res := c.Do("GET", "/api/v1/nope", nil); res.Status != 404 || res.Code() != "not_found" || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		t.Errorf("unknown API path: %d %s (%s)", res.Status, res.Body, res.Header.Get("Content-Type"))
	}
}

func TestGuestAliasEndpoint(t *testing.T) {
	h := start(t)
	c := h.Visitor()
	solve(t, h, c, "today")
	var lb struct {
		Total int    `json:"total"`
		Hint  string `json:"hint"`
		Rows  []struct {
			Name  string `json:"name"`
			Rank  int    `json:"rank"`
			Guest bool   `json:"guest"`
			Me    bool   `json:"me"`
		} `json:"rows"`
	}
	c.MustJSON("GET", "/api/v1/leaderboard", nil, 200, &lb)
	if lb.Total != 0 || lb.Hint != "guest_no_alias" {
		t.Fatalf("before alias: %+v", lb)
	}
	if res := c.Do("PUT", "/api/v1/leaderboard/alias", map[string]string{"alias": "<img src=x onerror=alert(1)>"}); res.Status != 422 {
		t.Errorf("markup alias: %d %s", res.Status, res.Body)
	}
	c.MustJSON("PUT", "/api/v1/leaderboard/alias", map[string]string{"alias": "Quiet Fox"}, 200, nil)
	c.MustJSON("GET", "/api/v1/leaderboard", nil, 200, &lb)
	if lb.Total != 1 || lb.Rows[0].Name != "Quiet Fox" || !lb.Rows[0].Guest || !lb.Rows[0].Me {
		t.Fatalf("after alias: %+v", lb)
	}
	if me := c.Me(); me["guest_alias"] != "Quiet Fox" {
		t.Errorf("me.guest_alias = %v", me["guest_alias"])
	}
	// Other visitors see the row, but not flagged as theirs.
	h.Visitor().MustJSON("GET", "/api/v1/leaderboard", nil, 200, &lb)
	if lb.Total != 1 || lb.Rows[0].Me {
		t.Errorf("as seen by someone else: %+v", lb)
	}
}

// ---------------------------------------------------------------------------
// Accounts
// ---------------------------------------------------------------------------

func TestRegistrationKeepsGuestProgress(t *testing.T) {
	h := start(t)
	c := h.Visitor()
	before := c.Cookie(h.Cfg.SessionCookieName).Value
	solved := solve(t, h, c, "today")

	res := c.Register("Ada", "Ada@Example.test", testapp.Password)
	if res.Status != 201 {
		t.Fatalf("register: %d %s", res.Status, res.Body)
	}
	if bytes.Contains(res.Body, []byte(testapp.Password)) || bytes.Contains(bytes.ToLower(res.Body), []byte("argon2")) {
		t.Error("the registration response contains the password or its hash")
	}
	after := c.Cookie(h.Cfg.SessionCookieName).Value
	if after == before {
		t.Error("the session token was not rotated on registration (session fixation)")
	}
	old := h.Client()
	old.SetCookie(h.Cfg.SessionCookieName, before)
	if r := old.Do("GET", "/api/v1/stats", nil); r.Status != 401 {
		t.Errorf("the pre-registration session still works: %d", r.Status)
	}
	me := c.Me()
	if me["guest"] != false || me["username"] != "Ada" || me["email"] != "ada@example.test" || me["admin"] != false {
		t.Errorf("me = %v", me)
	}

	// The guest's result is now the account's, and appears on the leaderboard.
	if st := today(t, c); st.Status != "solved" || st.GuessCount != solved.GuessCount || st.Rank == nil || st.Rank.Rank != 1 {
		t.Errorf("state after registering: %+v", st)
	}
	var lb struct {
		Rows []struct {
			Name  string `json:"name"`
			Guest bool   `json:"guest"`
		} `json:"rows"`
	}
	c.MustJSON("GET", "/api/v1/leaderboard", nil, 200, &lb)
	if len(lb.Rows) != 1 || lb.Rows[0].Name != "Ada" || lb.Rows[0].Guest {
		t.Errorf("leaderboard = %+v", lb.Rows)
	}

	// The password is stored as an Argon2id hash.
	var hash string
	if err := h.Store.Pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE username = 'Ada'`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") || strings.Contains(hash, testapp.Password) {
		t.Errorf("stored hash = %q", hash)
	}
}

func TestRegistrationValidation(t *testing.T) {
	h := start(t)
	h.Member("taken")
	cases := []struct {
		name, user, email, pass string
		status                  int
		code, field             string
	}{
		{"short username", "ab", "a@example.test", testapp.Password, 422, "validation", "username"},
		{"markup username", "<b>bob</b>", "a@example.test", testapp.Password, 422, "validation", "username"},
		{"reserved username", "admin", "a@example.test", testapp.Password, 422, "validation", "username"},
		{"bad email", "newuser", "not-an-email", testapp.Password, 422, "validation", "email"},
		{"header injection email", "newuser", "a@example.test\r\nBcc: x@example.test", testapp.Password, 422, "validation", "email"},
		{"short password", "newuser", "a@example.test", "short", 422, "validation", "password"},
		{"common password", "newuser", "a@example.test", "password123", 422, "validation", "password"},
		{"password is username", "longusername", "a@example.test", "longusername", 422, "validation", "password"},
		{"username taken", "TAKEN", "other@example.test", testapp.Password, 409, "username_taken", ""},
		{"email taken", "someoneelse", "Taken@Example.test", testapp.Password, 409, "registration_failed", ""},
	}
	for _, tc := range cases {
		c := h.Visitor()
		res := c.Register(tc.user, tc.email, tc.pass)
		if res.Status != tc.status || res.Code() != tc.code {
			t.Errorf("%s: %d %s, want %d %s", tc.name, res.Status, res.Body, tc.status, tc.code)
			continue
		}
		if tc.field != "" && !bytes.Contains(res.Body, []byte(`"`+tc.field+`"`)) {
			t.Errorf("%s: no field error for %q: %s", tc.name, tc.field, res.Body)
		}
		if me := c.Me(); me["guest"] != true {
			t.Errorf("%s: the visitor became a member", tc.name)
		}
	}
	// A signed-in member cannot register again.
	m := h.Member("double")
	if res := m.Register("double2", "double2@example.test", testapp.Password); res.Status != 409 || res.Code() != "already_signed_in" {
		t.Errorf("second registration: %d %s", res.Status, res.Body)
	}
}

func TestRegistrationCanBeDisabled(t *testing.T) {
	h := start(t, "REGISTRATION_ENABLED=false")
	if res := h.Visitor().Register("nobody", "nobody@example.test", testapp.Password); res.Status != 403 || res.Code() != "registration_disabled" {
		t.Errorf("%d %s", res.Status, res.Body)
	}
}

func TestLoginLogoutAndAntiEnumeration(t *testing.T) {
	h := start(t)
	h.Member("Grace")

	c := h.Visitor()
	wrong := c.Login("grace", "not-the-password-at-all")
	unknown := c.Login("nobody-here", "not-the-password-at-all")
	if wrong.Status != 401 || unknown.Status != 401 || wrong.Code() != "invalid_credentials" {
		t.Fatalf("wrong: %d %s; unknown: %d %s", wrong.Status, wrong.Body, unknown.Status, unknown.Body)
	}
	strip := regexp.MustCompile(`"request_id":"[^"]*"`)
	if a, b := strip.ReplaceAllString(string(wrong.Body), ""), strip.ReplaceAllString(string(unknown.Body), ""); a != b {
		t.Errorf("responses differ between a wrong password and an unknown account:\n%s\n%s", a, b)
	}

	before := c.Cookie(h.Cfg.SessionCookieName).Value
	// Sign in by email, case-insensitively.
	if res := c.Login("GRACE@example.test", testapp.Password); res.Status != 200 {
		t.Fatalf("login: %d %s", res.Status, res.Body)
	}
	if c.Cookie(h.Cfg.SessionCookieName).Value == before {
		t.Error("the session token was not rotated on sign-in")
	}
	if me := c.Me(); me["username"] != "Grace" || me["guest"] != false {
		t.Errorf("me = %v", me)
	}

	token := c.Cookie(h.Cfg.SessionCookieName).Value
	if res := c.Do("POST", "/api/v1/auth/logout", nil); res.Status != 204 {
		t.Fatalf("logout: %d", res.Status)
	}
	if c.Cookie(h.Cfg.SessionCookieName) != nil {
		t.Error("the cookie was not cleared on logout")
	}
	stolen := h.Client()
	stolen.SetCookie(h.Cfg.SessionCookieName, token)
	if res := stolen.Do("GET", "/api/v1/stats", nil); res.Status != 401 {
		t.Errorf("a logged-out session token still works: %d", res.Status)
	}
}

func TestLoginMergesGuestProgressConservatively(t *testing.T) {
	h := start(t)
	member := h.Member("Linus")
	solved := solve(t, h, member, "today")
	member.Do("POST", "/api/v1/auth/logout", nil)
	// Day two: the account has no attempt yet; a guest device solves it.
	h.Clock.Advance(24 * time.Hour)
	h.Tick()

	guest := h.Visitor()
	// On this device the guest also replays yesterday's mystery, worse than the account did.
	yesterday := fmt.Sprint(solved.Number)
	guest.Guess(yesterday, "completely wrong idea one", testapp.Key())
	guest.Guess(yesterday, "completely wrong idea two", testapp.Key())
	todays := solve(t, h, guest, "today")

	var out struct {
		Merged int `json:"merged_attempts"`
	}
	res := guest.Login("linus", testapp.Password)
	if res.Status != 200 {
		t.Fatalf("login: %d %s", res.Status, res.Body)
	}
	res.JSON(t, &out)
	if out.Merged != 1 {
		t.Errorf("merged attempts = %d, want 1 (today's; yesterday's conflicts with the account's own)", out.Merged)
	}
	// The account's official result of yesterday is untouched.
	var y gameState
	guest.MustJSON("GET", "/api/v1/mysteries/"+yesterday, nil, 200, &y)
	if y.Status != "solved" || y.GuessCount != solved.GuessCount || !y.Official {
		t.Errorf("yesterday after merge: %+v, want the account's own result (%d guesses)", y, solved.GuessCount)
	}
	// Today's guest result now belongs to the account and is ranked under its name.
	if st := today(t, guest); st.Status != "solved" || st.GuessCount != todays.GuessCount || !st.Official || st.Rank == nil {
		t.Errorf("today after merge: %+v", st)
	}
	var stats struct {
		Solved int `json:"solved"`
		Streak struct {
			Current int `json:"current"`
		} `json:"streak"`
	}
	guest.MustJSON("GET", "/api/v1/stats", nil, 200, &stats)
	if stats.Solved != 2 || stats.Streak.Current != 2 {
		t.Errorf("stats after merge: %+v", stats)
	}
	var guests int
	_ = h.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM players p WHERE kind = 'guest' AND NOT EXISTS (SELECT 1 FROM sessions s WHERE s.player_id = p.id)`).Scan(&guests)
	if guests != 0 {
		t.Errorf("%d orphaned guest players remain after the merge", guests)
	}
}

func TestPasswordChange(t *testing.T) {
	h := start(t)
	c := h.Member("Marie")
	other := h.Visitor()
	if res := other.Login("marie", testapp.Password); res.Status != 200 {
		t.Fatal("second device login failed")
	}
	if res := h.Visitor().Do("POST", "/api/v1/auth/password", map[string]string{"current_password": "x", "new_password": "y"}); res.Status != 401 {
		t.Errorf("guest password change: %d", res.Status)
	}
	if res := c.Do("POST", "/api/v1/auth/password", map[string]string{"current_password": "wrong-current-pass", "new_password": "a-brand-new-passphrase"}); res.Status != 422 || res.Code() != "wrong_password" {
		t.Errorf("wrong current password: %d %s", res.Status, res.Body)
	}
	if res := c.Do("POST", "/api/v1/auth/password", map[string]string{"current_password": testapp.Password, "new_password": "short"}); res.Status != 422 {
		t.Errorf("weak new password: %d", res.Status)
	}
	if res := c.Do("POST", "/api/v1/auth/password", map[string]string{"current_password": testapp.Password, "new_password": "a-brand-new-passphrase"}); res.Status != 200 {
		t.Fatalf("change: %d %s", res.Status, res.Body)
	}
	c.Me()
	if res := c.Do("GET", "/api/v1/stats", nil); res.Status != 200 {
		t.Errorf("the device that changed the password was signed out: %d", res.Status)
	}
	if res := other.Do("GET", "/api/v1/stats", nil); res.Status != 401 {
		t.Errorf("other sessions survived a password change: %d", res.Status)
	}
	if res := h.Visitor().Login("marie", testapp.Password); res.Status != 401 {
		t.Error("the old password still works")
	}
	if res := h.Visitor().Login("marie", "a-brand-new-passphrase"); res.Status != 200 {
		t.Error("the new password does not work")
	}
}

func TestPasswordResetFlow(t *testing.T) {
	h := start(t)
	member := h.Member("Rosalind")

	// The response is identical whether or not the address has an account.
	c := h.Visitor()
	known := c.Do("POST", "/api/v1/auth/password-reset/request", map[string]string{"email": "ROSALIND@example.test"})
	unknown := c.Do("POST", "/api/v1/auth/password-reset/request", map[string]string{"email": "nobody@example.test"})
	invalid := c.Do("POST", "/api/v1/auth/password-reset/request", map[string]string{"email": "not an email"})
	if known.Status != 200 || !bytes.Equal(known.Body, unknown.Body) || !bytes.Equal(known.Body, invalid.Body) {
		t.Fatalf("reset responses differ:\n%s\n%s\n%s", known.Body, unknown.Body, invalid.Body)
	}
	mails := h.WaitMail(1)
	time.Sleep(50 * time.Millisecond)
	if n := len(h.Mail.All()); n != 1 {
		t.Fatalf("%d emails sent, want exactly 1", n)
	}
	m := mails[0]
	if m.To != "rosalind@example.test" || !strings.Contains(m.Subject, "Reset") {
		t.Errorf("mail = %+v", m)
	}
	link := regexp.MustCompile(`(\S+)/reset-password#token=([A-Za-z0-9_-]+)`).FindStringSubmatch(m.Body)
	if link == nil || link[1] != h.Cfg.PublicBase() {
		t.Fatalf("no reset link with the public URL in the mail body: %q", m.Body)
	}
	token := link[2]
	// The token travels in the fragment, so it never reaches server logs or Referer headers.
	if strings.Contains(m.Body, "?token=") {
		t.Error("the reset token is in the query string")
	}
	var stored int
	_ = h.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM auth_tokens WHERE encode(token_hash, 'escape') LIKE '%' || $1 || '%'`, token).Scan(&stored)
	if stored != 0 {
		t.Error("the reset token is stored in plaintext")
	}

	confirm := func(tok, pass string) *testapp.Response {
		return h.Visitor().Do("POST", "/api/v1/auth/password-reset/confirm", map[string]string{"token": tok, "new_password": pass})
	}
	if res := confirm("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "a-new-secure-passphrase"); res.Status != 400 || res.Code() != "invalid_token" {
		t.Errorf("forged token: %d %s", res.Status, res.Body)
	}
	if res := confirm(token, "short"); res.Status != 422 {
		t.Errorf("weak password: %d %s", res.Status, res.Body)
	}
	if res := confirm(token, "a-new-secure-passphrase"); res.Status != 200 {
		t.Fatalf("confirm: %d %s", res.Status, res.Body)
	}
	if res := confirm(token, "another-secure-passphrase"); res.Status != 400 {
		t.Errorf("a reset token was accepted twice: %d", res.Status)
	}
	if res := member.Do("GET", "/api/v1/stats", nil); res.Status != 401 {
		t.Errorf("existing sessions survived a password reset: %d", res.Status)
	}
	if res := h.Visitor().Login("rosalind", testapp.Password); res.Status != 401 {
		t.Error("the old password still works after a reset")
	}
	if res := h.Visitor().Login("rosalind", "a-new-secure-passphrase"); res.Status != 200 {
		t.Error("the new password does not work after a reset")
	}

	// Tokens expire after an hour.
	h.Visitor().Do("POST", "/api/v1/auth/password-reset/request", map[string]string{"email": "rosalind@example.test"})
	second := h.WaitMail(2)[1]
	tok2 := regexp.MustCompile(`#token=([A-Za-z0-9_-]+)`).FindStringSubmatch(second.Body)[1]
	h.Clock.Advance(61 * time.Minute)
	if res := confirm(tok2, "yet-another-passphrase"); res.Status != 400 {
		t.Errorf("an expired reset token was accepted: %d", res.Status)
	}
}

func TestEmailVerificationGatesTheLeaderboard(t *testing.T) {
	h := start(t, "EMAIL_VERIFICATION_REQUIRED=true", "SMTP_HOST=smtp.example.test", "SMTP_FROM=WhatTheClue <no-reply@example.test>")
	c := h.Visitor()
	solve(t, h, c, "today")
	if res := c.Register("Unverified", "unverified@example.test", testapp.Password); res.Status != 201 {
		t.Fatalf("register: %d %s", res.Status, res.Body)
	}
	me := c.Me()
	if me["email_verified"] != false {
		t.Errorf("me = %v", me)
	}
	var lb struct {
		Total int    `json:"total"`
		Hint  string `json:"hint"`
	}
	c.MustJSON("GET", "/api/v1/leaderboard", nil, 200, &lb)
	if lb.Total != 0 || lb.Hint != "verify_email" {
		t.Fatalf("unverified account on the leaderboard: %+v", lb)
	}
	m := h.WaitMail(1)[0]
	tok := regexp.MustCompile(`/verify-email#token=([A-Za-z0-9_-]+)`).FindStringSubmatch(m.Body)
	if tok == nil {
		t.Fatalf("no verification link: %q", m.Body)
	}
	if res := h.Visitor().Do("POST", "/api/v1/auth/verify-email", map[string]string{"token": tok[1]}); res.Status != 200 {
		t.Fatalf("verify: %d %s", res.Status, res.Body)
	}
	if res := h.Visitor().Do("POST", "/api/v1/auth/verify-email", map[string]string{"token": tok[1]}); res.Status != 400 {
		t.Errorf("verification token reused: %d", res.Status)
	}
	c.MustJSON("GET", "/api/v1/leaderboard", nil, 200, &lb)
	if lb.Total != 1 || lb.Hint != "" {
		t.Errorf("after verifying: %+v", lb)
	}
	if me := c.Me(); me["email_verified"] != true {
		t.Errorf("me after verifying = %v", me)
	}
}

func TestAccountDeletion(t *testing.T) {
	h := start(t)
	c := h.Member("Leaving")
	solve(t, h, c, "today")
	if res := h.Visitor().Do("DELETE", "/api/v1/account", map[string]string{"password": testapp.Password}); res.Status != 401 {
		t.Errorf("guest delete: %d", res.Status)
	}
	if res := c.Do("DELETE", "/api/v1/account", map[string]string{"password": "wrong-password-here"}); res.Status != 422 || res.Code() != "wrong_password" {
		t.Errorf("wrong password: %d %s", res.Status, res.Body)
	}
	token := c.Cookie(h.Cfg.SessionCookieName).Value
	if res := c.Do("DELETE", "/api/v1/account", map[string]string{"password": testapp.Password}); res.Status != 204 {
		t.Fatalf("delete: %d %s", res.Status, res.Body)
	}
	for table, where := range map[string]string{
		"users":               "username = 'Leaving'",
		"leaderboard_entries": "display_name = 'Leaving'",
		"attempts":            "true",
		"guesses":             "true",
		"sessions":            "user_id IS NOT NULL",
	} {
		var n int
		if err := h.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE `+where).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s still has %d rows after account deletion (%v)", table, n, err)
		}
	}
	old := h.Client()
	old.SetCookie(h.Cfg.SessionCookieName, token)
	if res := old.Do("GET", "/api/v1/stats", nil); res.Status != 401 {
		t.Errorf("deleted account's session still works: %d", res.Status)
	}
	if res := h.Visitor().Login("leaving", testapp.Password); res.Status != 401 {
		t.Error("a deleted account can still sign in")
	}
	// The username becomes available again.
	if res := h.Visitor().Register("Leaving", "new@example.test", testapp.Password); res.Status != 201 {
		t.Errorf("re-registering the name: %d %s", res.Status, res.Body)
	}
}

// ---------------------------------------------------------------------------
// Rate limiting and proxies
// ---------------------------------------------------------------------------

func TestGuessRateLimits(t *testing.T) {
	h := start(t, "RATE_LIMIT_ENABLED=true", "RATE_LIMIT_GUESSES_PER_PLAYER_PER_MINUTE=3", "RATE_LIMIT_GUESSES_PER_IP_PER_MINUTE=5")
	a := h.Visitor()
	for i := range 3 {
		if res := a.Guess("today", fmt.Sprintf("rapid fire theory %d", i), testapp.Key()); res.Status != 200 {
			t.Fatalf("guess %d: %d %s", i, res.Status, res.Body)
		}
	}
	res := a.Guess("today", "one guess too many", testapp.Key())
	if res.Status != 429 || res.Code() != "rate_limited" || res.Header.Get("Retry-After") == "" {
		t.Fatalf("per-player limit: %d %s (Retry-After %q)", res.Status, res.Body, res.Header.Get("Retry-After"))
	}
	if st := today(t, a); st.GuessCount != 3 {
		t.Errorf("a rate-limited guess was charged: %d", st.GuessCount)
	}
	// A second player on the same address is stopped by the per-address limit.
	b := h.Visitor()
	ok := 0
	for i := range 4 {
		if res := b.Guess("today", fmt.Sprintf("second player theory %d", i), testapp.Key()); res.Status == 200 {
			ok++
		}
	}
	if ok != 2 {
		t.Errorf("the per-address limit let %d of player two's guesses through, want 2", ok)
	}
	// Someone on another address is unaffected.
	c := h.Client()
	c.RemoteAddr = "198.51.100.7:4711"
	c.Me()
	if res := c.Guess("today", "a guess from elsewhere", testapp.Key()); res.Status != 200 {
		t.Errorf("other address: %d %s", res.Status, res.Body)
	}
}

func TestGlobalGuessLimitProtectsTheBudget(t *testing.T) {
	h := start(t, "RATE_LIMIT_ENABLED=true", "RATE_LIMIT_GUESSES_GLOBAL_PER_MINUTE=4")
	passed := 0
	for i := range 8 {
		c := h.Client()
		c.RemoteAddr = fmt.Sprintf("198.51.100.%d:1000", i+1)
		c.Me()
		if res := c.Guess("today", "distributed guessing attempt", testapp.Key()); res.Status == 200 {
			passed++
		} else if res.Status != 429 {
			t.Errorf("unexpected status %d", res.Status)
		}
	}
	if passed != 4 {
		t.Errorf("%d guesses passed the global limit of 4", passed)
	}
}

func TestLoginRateLimit(t *testing.T) {
	h := start(t, "RATE_LIMIT_ENABLED=true", "RATE_LIMIT_AUTH_PER_IP_PER_15_MINUTES=5")
	h.Member("Target") // uses one auth request from the default address
	attacker := h.Client()
	attacker.RemoteAddr = "203.0.113.9:5555"
	attacker.Me()
	limited := false
	for i := range 8 {
		res := attacker.Login("target", fmt.Sprintf("wrong-password-%d", i))
		if res.Status == 429 {
			limited = true
			if res.Header.Get("Retry-After") == "" {
				t.Error("no Retry-After header")
			}
			break
		}
		if res.Status != 401 {
			t.Fatalf("attempt %d: %d", i, res.Status)
		}
	}
	if !limited {
		t.Fatal("password guessing was never rate limited")
	}
	// Even the right password is refused while limited.
	if res := attacker.Login("target", testapp.Password); res.Status != 429 {
		t.Errorf("limited address signed in: %d", res.Status)
	}
	// The owner, on their own address, can still sign in.
	owner := h.Client()
	owner.RemoteAddr = "198.51.100.20:1234"
	owner.Me()
	if res := owner.Login("target", testapp.Password); res.Status != 200 {
		t.Errorf("owner: %d %s", res.Status, res.Body)
	}
}

func TestSessionCreationIsRateLimited(t *testing.T) {
	h := start(t, "RATE_LIMIT_ENABLED=true", "RATE_LIMIT_NEW_SESSIONS_PER_IP_PER_HOUR=3")
	created := 0
	for range 6 {
		if res := h.Client().Do("GET", "/api/v1/me", nil); res.Status == 200 {
			created++
		} else if res.Status != 429 {
			t.Fatalf("status %d", res.Status)
		}
	}
	if created != 3 {
		t.Errorf("%d sessions created from one address, want 3", created)
	}
}

func TestForwardedHeadersOnlyFromTrustedProxies(t *testing.T) {
	limits := []string{"RATE_LIMIT_ENABLED=true", "RATE_LIMIT_NEW_SESSIONS_PER_IP_PER_HOUR=2"}

	// Untrusted peer: X-Forwarded-For is ignored, so spoofing does not dodge limits.
	h := start(t, limits...)
	ok := 0
	for i := range 5 {
		c := h.Client()
		c.RemoteAddr = "203.0.113.50:9999"
		c.Header.Set("X-Forwarded-For", fmt.Sprintf("10.9.8.%d", i))
		if c.Do("GET", "/api/v1/me", nil).Status == 200 {
			ok++
		}
	}
	if ok != 2 {
		t.Errorf("spoofed X-Forwarded-For created %d sessions past a limit of 2", ok)
	}

	// Trusted proxy: the forwarded client address is used, per client.
	h = start(t, append(limits, "TRUSTED_PROXIES=10.0.0.0/8")...)
	for i := range 5 {
		c := h.Client()
		c.RemoteAddr = "10.0.0.2:443"
		c.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i+1))
		if res := c.Do("GET", "/api/v1/me", nil); res.Status != 200 {
			t.Errorf("client %d behind the proxy was limited: %d", i, res.Status)
		}
	}
	// The right-most untrusted hop counts; a client-supplied prefix is ignored.
	ok = 0
	for i := range 5 {
		c := h.Client()
		c.RemoteAddr = "10.0.0.2:443"
		c.Header.Set("X-Forwarded-For", fmt.Sprintf("1.2.3.%d, 192.0.2.77", i))
		if c.Do("GET", "/api/v1/me", nil).Status == 200 {
			ok++
		}
	}
	if ok != 2 {
		t.Errorf("a forged left-most X-Forwarded-For entry created %d sessions past a limit of 2", ok)
	}
	// HSTS only when the proxy reports HTTPS.
	c := h.Client()
	c.RemoteAddr = "10.0.0.2:443"
	c.Header.Set("X-Forwarded-For", "192.0.2.200")
	c.Header.Set("X-Forwarded-Proto", "https")
	if res := c.Do("GET", "/healthz", nil); res.Header.Get("Strict-Transport-Security") == "" {
		t.Error("no HSTS header on a request the trusted proxy marked as HTTPS")
	}
	plain := h.Client()
	plain.RemoteAddr = "203.0.113.1:1"
	plain.Header.Set("X-Forwarded-Proto", "https")
	if res := plain.Do("GET", "/healthz", nil); res.Header.Get("Strict-Transport-Security") != "" {
		t.Error("an untrusted client forced HSTS through X-Forwarded-Proto")
	}
}

// ---------------------------------------------------------------------------
// Operational endpoints, headers and the web application
// ---------------------------------------------------------------------------

func TestOperationalEndpoints(t *testing.T) {
	h := start(t)
	c := h.Client()
	for _, p := range []string{"/healthz", "/readyz", "/version"} {
		res := c.Do("GET", p, nil)
		if res.Status != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
			t.Errorf("GET %s: %d %s", p, res.Status, res.Header.Get("Content-Type"))
		}
		for _, secret := range []string{h.Cfg.SessionSecret, "postgres://", "password"} {
			if bytes.Contains(res.Body, []byte(secret)) {
				t.Errorf("%s exposes %q", p, secret)
			}
		}
	}
	// Readiness reflects the database.
	h.Store.Pool.Close()
	if res := c.Do("GET", "/readyz", nil); res.Status != 503 {
		t.Errorf("readyz with the database gone: %d %s", res.Status, res.Body)
	}
	if res := c.Do("GET", "/healthz", nil); res.Status != 200 {
		t.Errorf("liveness must not depend on the database: %d", res.Status)
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := start(t)
	c := h.Visitor()
	for _, p := range []string{"/api/v1/me", "/api/v1/mysteries/today", "/healthz", "/api/v1/nope"} {
		res := c.Do("GET", p, nil)
		hd := res.Header
		if hd.Get("X-Content-Type-Options") != "nosniff" || hd.Get("X-Frame-Options") != "DENY" || hd.Get("Referrer-Policy") == "" ||
			hd.Get("Permissions-Policy") == "" || hd.Get("Cross-Origin-Opener-Policy") != "same-origin" {
			t.Errorf("%s: security headers missing: %v", p, hd)
		}
		if csp := hd.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("%s: CSP = %q", p, csp)
		}
		if hd.Get("X-Request-Id") == "" {
			t.Errorf("%s: no request id", p)
		}
		if hd.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s: CORS is enabled", p)
		}
	}
	// A caller-supplied request id is only echoed when it is harmless.
	res := c.Raw("GET", "/healthz", nil, http.Header{"X-Request-Id": {"abc<script>\r\nSet-Cookie: x=1"}})
	if id := res.Header.Get("X-Request-Id"); strings.ContainsAny(id, "<>\r\n ") || res.Header.Get("Set-Cookie") != "" {
		t.Errorf("request id not sanitised: %q", id)
	}
}

const testIndex = `<!doctype html><html><head><title>__WTC_APP_NAME__</title>
<meta name="robots" content="__WTC_ROBOTS__"><meta property="og:url" content="__WTC_PUBLIC_URL__/">
<script>document.documentElement.dataset.env="__WTC_ENV__"</script>
<script type="module" src="/_app/immutable/entry/start.abc123.js"></script></head><body><div class="app-root"></div></body></html>`

func webFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":                           {Data: []byte(testIndex)},
		"favicon.svg":                          {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)},
		"_app/immutable/entry/start.abc123.js": {Data: []byte(`console.log("app")`)},
	}
}

func TestWebApplicationServing(t *testing.T) {
	h := testapp.NewWeb(t, clock, webFS(), "APP_ENV=staging", "APP_PUBLIC_URL=https://staging.whattheclue.example", "SESSION_SECRET="+strings.Repeat("s", 40), "SESSION_COOKIE_SECURE=true")
	h.Seed()
	c := h.Client()

	for _, p := range []string{"/", "/archive", "/archive/12", "/leaderboard", "/stats", "/how-to-play", "/about", "/privacy", "/terms", "/login", "/register", "/account", "/forgot-password", "/reset-password", "/verify-email", "/admin", "/admin/mysteries", "/admin/ai"} {
		res := c.Do("GET", p, nil)
		if res.Status != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
			t.Errorf("GET %s: %d %s", p, res.Status, res.Header.Get("Content-Type"))
			continue
		}
		body := string(res.Body)
		if strings.Contains(body, "__WTC_") {
			t.Errorf("%s: unreplaced runtime marker", p)
		}
		if !strings.Contains(body, `content="https://staging.whattheclue.example/"`) || !strings.Contains(body, `content="noindex, nofollow"`) {
			t.Errorf("%s: runtime values not injected: %s", p, body)
		}
		if res.Header.Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: the app shell must be revalidated (Cache-Control %q)", p, res.Header.Get("Cache-Control"))
		}
		if res.Header.Get("X-Robots-Tag") == "" {
			t.Errorf("%s: staging must send X-Robots-Tag", p)
		}
		csp := res.Header.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "script-src 'self' 'sha256-", "style-src 'self'", "object-src 'none'", "frame-ancestors 'none'", "base-uri 'self'", "form-action 'self'", "connect-src 'self'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP lacks %q: %s", p, want, csp)
			}
		}
		for _, bad := range []string{"'unsafe-inline'", "'unsafe-eval'", "http:", "*"} {
			if strings.Contains(strings.ReplaceAll(csp, "'unsafe-hashes'", ""), bad) {
				t.Errorf("%s: CSP contains %q: %s", p, bad, csp)
			}
		}
		for _, secret := range []string{h.Cfg.SessionSecret, "postgres://", "ANTHROPIC", "sk-ant"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s: the page contains %q", p, secret)
			}
		}
	}

	// Unknown pages get the shell with a real 404; missing files are plain 404s.
	if res := c.Do("GET", "/definitely/not/a/page", nil); res.Status != 404 || !strings.Contains(string(res.Body), "app-root") {
		t.Errorf("unknown page: %d", res.Status)
	}
	for _, p := range []string{"/_app/immutable/missing.js", "/missing.png", "/.env", "/index.html.bak"} {
		if res := c.Do("GET", p, nil); res.Status != 404 || strings.Contains(string(res.Body), "app-root") {
			t.Errorf("GET %s: %d", p, res.Status)
		}
	}
	// Path traversal is normalised away by the router (a redirect to the
	// cleaned path, which does not exist) and never reaches the file system.
	for _, p := range []string{"/../../etc/passwd", "/_app/../../go.mod", "/_app/immutable/../../../go.mod"} {
		res := c.Do("GET", p, nil)
		if res.Status == 200 || strings.Contains(string(res.Body), "root:") || strings.Contains(string(res.Body), "module ") {
			t.Errorf("GET %s: %d %s", p, res.Status, res.Body)
		}
		if loc := res.Header.Get("Location"); loc != "" {
			if follow := c.Do("GET", loc, nil); follow.Status != 404 {
				t.Errorf("GET %s → %s: %d", p, loc, follow.Status)
			}
		}
	}
	if res := c.Do("GET", "/_app/immutable/entry/start.abc123.js", nil); res.Status != 200 || !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("hashed asset: %d %q", res.Status, res.Header.Get("Cache-Control"))
	}
	if res := c.Do("GET", "/favicon.svg", nil); res.Status != 200 || strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("favicon: %d %q", res.Status, res.Header.Get("Cache-Control"))
	}
	if res := c.Do("POST", "/", nil); res.Status != 405 {
		t.Errorf("POST /: %d", res.Status)
	}

	// Staging is closed to crawlers.
	if res := c.Do("GET", "/robots.txt", nil); res.Status != 200 || !strings.Contains(string(res.Body), "Disallow: /\n") {
		t.Errorf("staging robots.txt: %s", res.Body)
	}
	if res := c.Do("GET", "/sitemap.xml", nil); res.Status != 404 {
		t.Errorf("staging sitemap: %d", res.Status)
	}
	// And the secure cookie flag follows the configuration.
	c.Me()
	if ck := c.Cookie(h.Cfg.SessionCookieName); ck == nil || !ck.Secure {
		t.Errorf("session cookie without Secure on an https deployment: %+v", ck)
	}
}

func TestRobotsAndSitemapWhenIndexable(t *testing.T) {
	h := testapp.NewWeb(t, clock, webFS(), "APP_NOINDEX=false")
	c := h.Client()
	robots := string(c.Do("GET", "/robots.txt", nil).Body)
	if !strings.Contains(robots, "Allow: /") || !strings.Contains(robots, "Disallow: /api/") || !strings.Contains(robots, "Disallow: /admin") || !strings.Contains(robots, "Sitemap: "+h.Cfg.PublicBase()+"/sitemap.xml") {
		t.Errorf("robots.txt = %q", robots)
	}
	sitemap := c.Do("GET", "/sitemap.xml", nil)
	if sitemap.Status != 200 || !strings.Contains(string(sitemap.Body), h.Cfg.PublicBase()+"/how-to-play") || strings.Contains(string(sitemap.Body), "/admin") {
		t.Errorf("sitemap: %d %s", sitemap.Status, sitemap.Body)
	}
	if res := c.Do("GET", "/", nil); !strings.Contains(string(res.Body), `content="index, follow"`) || res.Header.Get("X-Robots-Tag") != "" {
		t.Errorf("indexable home page: robots meta missing or X-Robots-Tag set (%q)", res.Header.Get("X-Robots-Tag"))
	}
	if res := c.Do("GET", "/admin", nil); res.Header.Get("X-Robots-Tag") == "" {
		t.Error("the admin area must never be indexed")
	}
}
