package httpapi_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/isensehostility/whattheclue/internal/ai/fakeanthropic"
	"github.com/isensehostility/whattheclue/internal/testapp"
)

type adminMystery struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Status    string   `json:"status"`
	Source    string   `json:"source"`
	Locked    bool     `json:"locked"`
	GameDate  *string  `json:"game_date"`
	Published bool     `json:"published"`
	Issues    []string `json:"structural_issues"`
	Fragments []struct {
		Body string `json:"body"`
	} `json:"fragments"`
	Reviews []struct {
		Stage   string  `json:"stage"`
		Verdict *string `json:"verdict"`
	} `json:"reviews"`
}

type adminList struct {
	Items []struct {
		ID       string  `json:"id"`
		Title    string  `json:"title"`
		Status   string  `json:"status"`
		GameDate *string `json:"game_date"`
	} `json:"items"`
	Total int `json:"total"`
}

// candidate returns a valid mystery payload with a unique title.
func candidate(h *testapp.Harness, title string) map[string]any {
	c := *h.SeedByTitle("The Quiet Applause")
	c.Title = title
	c.Kind = ""
	c.PremiseSummary = "A unique premise for " + title
	raw, _ := json.Marshal(c)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	delete(m, "kind")
	return m
}

func TestAdminEndpointsRequireTheAdminRole(t *testing.T) {
	h := start(t)
	admin := h.Admin("boss")
	var created adminMystery
	admin.MustJSON("POST", "/api/v1/admin/mysteries", candidate(h, "Draft For Access Checks"), 201, &created)
	uuid := created.ID

	routes := []struct{ method, path string }{
		{"GET", "/api/v1/admin/overview"},
		{"GET", "/api/v1/admin/mysteries"},
		{"POST", "/api/v1/admin/mysteries"},
		{"GET", "/api/v1/admin/mysteries/" + uuid},
		{"PUT", "/api/v1/admin/mysteries/" + uuid},
		{"POST", "/api/v1/admin/mysteries/" + uuid + "/approve"},
		{"POST", "/api/v1/admin/mysteries/" + uuid + "/reject"},
		{"POST", "/api/v1/admin/mysteries/" + uuid + "/revise"},
		{"POST", "/api/v1/admin/mysteries/" + uuid + "/schedule"},
		{"DELETE", "/api/v1/admin/mysteries/" + uuid + "/schedule"},
		{"POST", "/api/v1/admin/mysteries/" + uuid + "/test-guess"},
		{"POST", "/api/v1/admin/generate"},
		{"GET", "/api/v1/admin/jobs"},
		{"POST", "/api/v1/admin/jobs/" + uuid + "/retry"},
		{"POST", "/api/v1/admin/jobs/" + uuid + "/cancel"},
		{"GET", "/api/v1/admin/ai-usage"},
		{"GET", "/api/v1/admin/schedule"},
		{"GET", "/api/v1/admin/audit"},
	}
	guest, member, anonymous := h.Visitor(), h.Member("regular"), h.Client()
	secret := []byte(created.Fragments[0].Body)
	for _, rt := range routes {
		for who, tc := range map[string]struct {
			c      *testapp.Client
			status int
			code   string
		}{
			"anonymous": {anonymous, 401, "no_session"},
			"guest":     {guest, 401, "login_required"},
			"member":    {member, 403, "forbidden"},
		} {
			res := tc.c.Do(rt.method, rt.path, nil)
			// Anonymous unsafe requests fail the CSRF check first; either way they are refused.
			if who == "anonymous" && res.Status == 403 && res.Code() == "csrf" {
				continue
			}
			if res.Status != tc.status || res.Code() != tc.code {
				t.Errorf("%s %s as %s: %d %s, want %d %s", rt.method, rt.path, who, res.Status, res.Code(), tc.status, tc.code)
			}
			if bytes.Contains(res.Body, secret) {
				t.Errorf("%s %s as %s leaked a solution", rt.method, rt.path, who)
			}
		}
	}
	// Nothing was changed by the refused requests.
	var m adminMystery
	admin.MustJSON("GET", "/api/v1/admin/mysteries/"+uuid, nil, 200, &m)
	if m.Status != "pending_review" || m.Title != "Draft For Access Checks" {
		t.Errorf("mystery changed by unauthorised requests: %+v", m)
	}
	// The role is read from the database on every request: demotion is immediate.
	u, _ := h.Store.GetUserByLogin(ctx, "boss")
	if err := h.Store.SetUserRole(ctx, u.ID, "user"); err != nil {
		t.Fatal(err)
	}
	if res := admin.Do("GET", "/api/v1/admin/overview", nil); res.Status != 403 {
		t.Errorf("demoted admin still has access: %d", res.Status)
	}
	// No one can grant themselves the role through the API.
	if res := member.Do("PUT", "/api/v1/me", map[string]any{"role": "admin"}); res.Status == 200 {
		t.Error("PUT /me accepted a role")
	}
	if res := h.Visitor().Do("POST", "/api/v1/auth/register", map[string]any{"username": "sneaky", "email": "sneaky@example.test", "password": testapp.Password, "role": "admin"}); res.Status == 201 {
		t.Error("registration accepted a role field")
	}
}

func TestNoDefaultAdministratorExists(t *testing.T) {
	h := start(t)
	n, err := h.Store.CountAdmins(ctx)
	if err != nil || n != 0 {
		t.Fatalf("a fresh installation has %d administrators (%v)", n, err)
	}
	for _, creds := range [][2]string{{"admin", "admin"}, {"admin", "password"}, {"admin", "admin12345"}, {"administrator", "administrator"}, {"root", "root"}} {
		if res := h.Visitor().Login(creds[0], creds[1]); res.Status != 401 {
			t.Errorf("default credentials %s/%s: %d", creds[0], creds[1], res.Status)
		}
	}
}

func TestBootstrapAdministrator(t *testing.T) {
	h := testapp.New(t, clock, "ADMIN_BOOTSTRAP_USERNAME=operator", "ADMIN_BOOTSTRAP_EMAIL=ops@example.test", "ADMIN_BOOTSTRAP_PASSWORD=a-long-operator-passphrase")
	if err := h.App.BootstrapAdmin(ctx); err != nil {
		t.Fatal(err)
	}
	c := h.Visitor()
	if res := c.Login("operator", "a-long-operator-passphrase"); res.Status != 200 {
		t.Fatalf("bootstrap admin cannot sign in: %d %s", res.Status, res.Body)
	}
	if me := c.Me(); me["admin"] != true {
		t.Errorf("me = %v", me)
	}
	// Running the bootstrap again neither duplicates nor resets the account.
	if err := h.App.BootstrapAdmin(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := h.Store.CountAdmins(ctx); n != 1 {
		t.Errorf("administrators after a second bootstrap: %d", n)
	}
	// The only administrator cannot delete their own account.
	if res := c.Do("DELETE", "/api/v1/account", map[string]string{"password": "a-long-operator-passphrase"}); res.Status != 409 || res.Code() != "last_admin" {
		t.Errorf("deleting the last admin: %d %s", res.Status, res.Body)
	}
}

func TestAdminMysteryLifecycle(t *testing.T) {
	h := start(t)
	admin := h.Admin("editor")

	// Create: invalid content is refused with the structural problems listed.
	bad := candidate(h, "Broken Draft")
	bad["fragments"] = bad["fragments"].([]any)[:1]
	bad["question"] = "No question mark"
	res := admin.Do("POST", "/api/v1/admin/mysteries", bad)
	if res.Status != 422 || res.Code() != "validation" || !bytes.Contains(res.Body, []byte("3–6 fragments")) || !bytes.Contains(res.Body, []byte("question mark")) {
		t.Fatalf("invalid mystery: %d %s", res.Status, res.Body)
	}
	if res := admin.Do("POST", "/api/v1/admin/mysteries", candidate(h, "The Quiet Applause")); res.Status != 422 {
		t.Errorf("duplicate title: %d %s", res.Status, res.Body)
	}

	var m adminMystery
	admin.MustJSON("POST", "/api/v1/admin/mysteries", candidate(h, "The Editor's Draft"), 201, &m)
	if m.Status != "pending_review" || m.Source != "manual" || m.Locked || m.GameDate != nil || len(m.Fragments) < 3 {
		t.Fatalf("created = %+v", m)
	}
	id := m.ID

	// A pending mystery cannot be scheduled.
	future := h.Cal.Today().AddDays(20).String()
	if res := admin.Do("POST", "/api/v1/admin/mysteries/"+id+"/schedule", map[string]string{"date": future}); res.Status != 409 || res.Code() != "not_approved" {
		t.Errorf("scheduling a pending mystery: %d %s", res.Status, res.Body)
	}

	// Edit, then preview with a test guess.
	edit := candidate(h, "The Editor's Final Cut")
	admin.MustJSON("PUT", "/api/v1/admin/mysteries/"+id, edit, 200, &m)
	if m.Title != "The Editor's Final Cut" {
		t.Errorf("after edit: %+v", m)
	}
	var tg struct {
		Identified []int  `json:"identified"`
		Assessment string `json:"assessment"`
	}
	admin.MustJSON("POST", "/api/v1/admin/mysteries/"+id+"/test-guess", map[string]string{"guess": h.Answers("The Quiet Applause")[1]}, 200, &tg)
	if len(tg.Identified) == 0 || tg.Identified[0] != 2 {
		t.Errorf("test guess = %+v", tg)
	}

	// Reject, then approve again.
	admin.MustJSON("POST", "/api/v1/admin/mysteries/"+id+"/reject", map[string]string{"reason": "Too easy."}, 200, &m)
	if m.Status != "rejected" {
		t.Errorf("after reject: %s", m.Status)
	}
	admin.MustJSON("POST", "/api/v1/admin/mysteries/"+id+"/approve", nil, 200, &m)
	if m.Status != "approved" {
		t.Errorf("after approve: %s", m.Status)
	}
	sawAdminReview := false
	for _, r := range m.Reviews {
		if r.Stage == "admin" {
			sawAdminReview = true
		}
	}
	if !sawAdminReview {
		t.Error("manual decisions are not recorded in the review trail")
	}

	// Schedule on a free date, move it, and bump another mystery off a taken date.
	for _, bad := range []string{"", "tomorrow", "2026-02-30", h.Cal.Today().AddDays(-1).String(), h.Cal.Today().AddDays(500).String()} {
		if res := admin.Do("POST", "/api/v1/admin/mysteries/"+id+"/schedule", map[string]string{"date": bad}); res.Status != 422 {
			t.Errorf("schedule on %q: %d %s", bad, res.Status, res.Body)
		}
	}
	if res := admin.Do("POST", "/api/v1/admin/mysteries/"+id+"/schedule", map[string]string{"date": h.Cal.Today().String()}); res.Status != 409 || res.Code() != "date_published" {
		t.Errorf("scheduling over today's published mystery: %d %s", res.Status, res.Body)
	}
	admin.MustJSON("POST", "/api/v1/admin/mysteries/"+id+"/schedule", map[string]string{"date": future}, 200, &m)
	if m.GameDate == nil || *m.GameDate != future || m.Published {
		t.Fatalf("after scheduling: %+v", m)
	}
	taken := h.Cal.Today().AddDays(2).String()
	var sched struct {
		Days []struct {
			Date      string  `json:"date"`
			MysteryID *string `json:"mystery_id"`
			Title     *string `json:"title"`
			Locked    bool    `json:"locked"`
		} `json:"days"`
	}
	admin.MustJSON("GET", "/api/v1/admin/schedule", nil, 200, &sched)
	var bumped string
	for _, d := range sched.Days {
		if d.Date == taken && d.MysteryID != nil {
			bumped = *d.MysteryID
		}
	}
	if bumped == "" {
		t.Fatalf("no mystery scheduled on %s", taken)
	}
	admin.MustJSON("POST", "/api/v1/admin/mysteries/"+id+"/schedule", map[string]string{"date": taken}, 200, &m)
	if *m.GameDate != taken {
		t.Errorf("after moving: %v", *m.GameDate)
	}
	h.Tick() // the bumped mystery gets the next free date
	var b adminMystery
	admin.MustJSON("GET", "/api/v1/admin/mysteries/"+bumped, nil, 200, &b)
	if b.GameDate == nil || *b.GameDate == taken {
		t.Errorf("the bumped mystery: %+v", b.GameDate)
	}
	var dates int
	_ = h.Store.Pool.QueryRow(ctx, `SELECT count(*) - count(DISTINCT game_date) FROM daily_assignments`).Scan(&dates)
	if dates != 0 {
		t.Error("two mysteries share a date after rescheduling")
	}

	// Unschedule and reschedule.
	if res := admin.Do("DELETE", "/api/v1/admin/mysteries/"+id+"/schedule", nil); res.Status != 200 {
		t.Errorf("unschedule: %d %s", res.Status, res.Body)
	}
	admin.MustJSON("POST", "/api/v1/admin/mysteries/"+id+"/schedule", map[string]string{"date": h.Cal.Today().AddDays(1).String()}, 200, &m)

	// Players never see it before its day …
	player := h.Visitor()
	var arch struct {
		Items []struct {
			Title string `json:"title"`
		} `json:"items"`
	}
	player.MustJSON("GET", "/api/v1/archive?page_size=50", nil, 200, &arch)
	for _, it := range arch.Items {
		if it.Title == "The Editor's Final Cut" {
			t.Error("a future mystery is listed in the public archive")
		}
	}

	// … and once its day arrives it is published and frozen.
	h.Clock.Advance(24 * time.Hour)
	h.Tick()
	if st := today(t, player); st.Title != "The Editor's Final Cut" {
		t.Fatalf("today's mystery is %q", st.Title)
	}
	for name, res := range map[string]*testapp.Response{
		"edit":       admin.Do("PUT", "/api/v1/admin/mysteries/"+id, candidate(h, "Changed After Publication")),
		"reject":     admin.Do("POST", "/api/v1/admin/mysteries/"+id+"/reject", map[string]string{"reason": "oops"}),
		"reschedule": admin.Do("POST", "/api/v1/admin/mysteries/"+id+"/schedule", map[string]string{"date": h.Cal.Today().AddDays(9).String()}),
		"unschedule": admin.Do("DELETE", "/api/v1/admin/mysteries/"+id+"/schedule", nil),
		"revise":     admin.Do("POST", "/api/v1/admin/mysteries/"+id+"/revise", map[string]string{"instructions": "rewrite it"}),
	} {
		if res.Status != 409 || res.Code() != "published" {
			t.Errorf("%s after publication: %d %s", name, res.Status, res.Body)
		}
	}
	admin.MustJSON("GET", "/api/v1/admin/mysteries/"+id, nil, 200, &m)
	if m.Title != "The Editor's Final Cut" || !m.Locked || !m.Published || m.Status != "approved" {
		t.Errorf("published mystery changed: %+v", m)
	}

	// Every action is in the audit log, attributed to the administrator.
	var audit struct {
		Events []struct {
			Action    string `json:"action"`
			ActorName string `json:"actor"`
		} `json:"events"`
	}
	admin.MustJSON("GET", "/api/v1/admin/audit", nil, 200, &audit)
	seen := map[string]bool{}
	for _, e := range audit.Events {
		seen[e.Action] = true
		if e.ActorName != "editor" {
			t.Errorf("audit event %s attributed to %q", e.Action, e.ActorName)
		}
	}
	for _, want := range []string{"mystery.create", "mystery.update", "mystery.reject", "mystery.approve", "mystery.schedule", "mystery.unschedule"} {
		if !seen[want] {
			t.Errorf("no audit event %q (have %v)", want, seen)
		}
	}
}

func TestAdminListsAndFilters(t *testing.T) {
	h := start(t)
	admin := h.Admin("lister")
	admin.MustJSON("POST", "/api/v1/admin/mysteries", candidate(h, "Waiting For Review"), 201, nil)
	counts := map[string]int{}
	for _, status := range []string{"", "all", "scheduled", "published", "unscheduled", "pending_review", "approved", "rejected"} {
		var l adminList
		admin.MustJSON("GET", "/api/v1/admin/mysteries?status="+status+"&page_size=100", nil, 200, &l)
		counts[status] = l.Total
	}
	daily := 0
	for _, s := range h.Seeds {
		if s.Kind == "daily" {
			daily++
		}
	}
	if counts["published"] != 1 || counts["pending_review"] != 1 || counts["rejected"] != 0 || counts["scheduled"] != daily-1 && counts["scheduled"] != daily {
		t.Errorf("counts = %v (daily seeds %d)", counts, daily)
	}
	if counts["all"] < daily+1 {
		t.Errorf("all = %d", counts["all"])
	}
	if res := admin.Do("GET", "/api/v1/admin/mysteries?status=bogus", nil); res.Status >= 500 {
		t.Errorf("bogus filter: %d", res.Status)
	}
	for _, id := range []string{"not-a-uuid", "00000000-0000-0000-0000-000000000000", "%27%3B%20DROP%20TABLE%20mysteries%3B%20--"} {
		if res := admin.Do("GET", "/api/v1/admin/mysteries/"+id, nil); res.Status != 404 && res.Status != 400 {
			t.Errorf("GET mysteries/%s: %d", id, res.Status)
		}
	}
	var ov map[string]any
	admin.MustJSON("GET", "/api/v1/admin/overview", nil, 200, &ov)
	for _, k := range []string{"buffer", "buffer_ready", "ai", "budget", "alerts", "mystery_counts", "job_counts", "tasks"} {
		if _, ok := ov[k]; !ok {
			t.Errorf("overview lacks %q: %v", k, keys(ov))
		}
	}
	raw, _ := json.Marshal(ov)
	for _, secret := range []string{h.Cfg.SessionSecret, "mock-key", "postgres://"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Errorf("admin overview exposes %q", secret)
		}
	}
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestAdminGenerationJobsAndUsageDashboard(t *testing.T) {
	h := start(t)
	admin := h.Admin("producer")

	for _, bad := range []map[string]any{{"count": 0, "category": "romance"}, {"count": 6}, {"count": -1}, {"instructions": strings.Repeat("x", 5000)}} {
		if res := admin.Do("POST", "/api/v1/admin/generate", bad); res.Status != 422 && res.Status != 400 {
			t.Errorf("generate %v: %d %s", bad, res.Status, res.Body)
		}
	}
	var gen struct {
		JobIDs []string `json:"job_ids"`
	}
	admin.MustJSON("POST", "/api/v1/admin/generate", map[string]any{"category": "technology", "count": 2}, 201, &gen)
	admin.MustJSON("POST", "/api/v1/admin/generate", map[string]any{"instructions": fakeanthropic.MarkerUnoriginal, "count": 1}, 201, nil)
	if len(gen.JobIDs) != 2 {
		t.Fatalf("job ids = %v", gen.JobIDs)
	}
	if len(h.Mock.Requests()) != 0 {
		t.Error("generation ran inside the HTTP request")
	}

	// Cancel one queued job, run the rest.
	if res := admin.Do("POST", "/api/v1/admin/jobs/"+gen.JobIDs[1]+"/cancel", nil); res.Status != 200 {
		t.Fatalf("cancel: %d %s", res.Status, res.Body)
	}
	if res := admin.Do("POST", "/api/v1/admin/jobs/"+gen.JobIDs[1]+"/cancel", nil); res.Status != 409 || res.Code() != "not_cancellable" {
		t.Errorf("cancel twice: %d %s", res.Status, res.Body)
	}
	if res := admin.Do("POST", "/api/v1/admin/jobs/"+gen.JobIDs[0]+"/retry", nil); res.Status != 409 || res.Code() != "not_retryable" {
		t.Errorf("retry of a queued job: %d %s", res.Status, res.Body)
	}
	for range 5 {
		if ok, err := h.App.Scheduler.RunOneJob(ctx); err != nil || !ok {
			break
		}
	}
	var jobs struct {
		Jobs []struct {
			ID      string  `json:"id"`
			Status  string  `json:"status"`
			Outcome *string `json:"outcome"`
			Trigger string  `json:"trigger"`
			CostUSD float64 `json:"cost_usd"`
		} `json:"jobs"`
		Counts map[string]int `json:"counts"`
	}
	admin.MustJSON("GET", "/api/v1/admin/jobs", nil, 200, &jobs)
	outcomes := map[string]int{}
	for _, j := range jobs.Jobs {
		if j.Outcome != nil {
			outcomes[*j.Outcome]++
		}
		outcomes["status:"+j.Status]++
	}
	if outcomes["approved"] != 1 || outcomes["rejected"] != 1 || outcomes["status:cancelled"] != 1 {
		t.Errorf("job outcomes = %v", outcomes)
	}
	// Generated mysteries carry their review trail; rejected ones their reason.
	var rejected adminList
	admin.MustJSON("GET", "/api/v1/admin/mysteries?status=rejected", nil, 200, &rejected)
	if rejected.Total != 1 {
		t.Fatalf("rejected = %+v", rejected)
	}
	var detail struct {
		adminMystery
		RejectionReason *string        `json:"rejection_reason"`
		Quality         map[string]any `json:"quality"`
	}
	admin.MustJSON("GET", "/api/v1/admin/mysteries/"+rejected.Items[0].ID, nil, 200, &detail)
	if detail.RejectionReason == nil || *detail.RejectionReason == "" || len(detail.Reviews) < 2 || detail.Quality == nil {
		t.Errorf("rejected detail: reason %v, %d reviews, quality %v", detail.RejectionReason, len(detail.Reviews), detail.Quality)
	}

	// Revising queues a job that starts from the existing mystery.
	var approved adminList
	admin.MustJSON("GET", "/api/v1/admin/mysteries?status=unscheduled", nil, 200, &approved)
	var target string
	for _, it := range approved.Items {
		if it.Status == "approved" {
			target = it.ID
		}
	}
	if target != "" {
		var rev struct {
			JobID string `json:"job_id"`
		}
		admin.MustJSON("POST", "/api/v1/admin/mysteries/"+target+"/revise", map[string]string{"instructions": "Tighten the question."}, 201, &rev)
		before := len(h.Mock.Requests())
		if ok, err := h.App.Scheduler.RunOneJob(ctx); err != nil || !ok {
			t.Fatalf("revise job did not run: %v", err)
		}
		reqs := h.Mock.Requests()[before:]
		if len(reqs) == 0 || reqs[0].Task != "repair-mystery" {
			t.Errorf("revise job made %d requests, the first for a different task", len(reqs))
		}
	} else {
		t.Error("no approved, unscheduled mystery to revise")
	}
	// A cancelled job can be retried.
	if res := admin.Do("POST", "/api/v1/admin/jobs/"+gen.JobIDs[1]+"/retry", nil); res.Status != 200 {
		t.Errorf("retry cancelled job: %d %s", res.Status, res.Body)
	}

	// Player guesses feed the evaluation statistics.
	p := h.Visitor()
	p.Guess("today", "first theory about the mystery", testapp.Key())
	p.Guess("today", "second theory about the mystery", testapp.Key())
	p.Guess("today", "broken [mock:overloaded]", testapp.Key())

	res := admin.Do("GET", "/api/v1/admin/ai-usage", nil)
	if res.Status != 200 {
		t.Fatalf("ai-usage: %d %s", res.Status, res.Body)
	}
	var dash struct {
		Usage struct {
			SpendToday float64 `json:"spend_today_usd"`
			SpendMonth float64 `json:"spend_month_usd"`
			Daily      []struct {
				Date     string  `json:"date"`
				CostUSD  float64 `json:"cost_usd"`
				Requests int     `json:"requests"`
			} `json:"daily"`
			ByModel []struct {
				Model, Purpose string
				Requests       int
				InputTokens    int64   `json:"input_tokens"`
				OutputTokens   int64   `json:"output_tokens"`
				ThinkingTokens int64   `json:"thinking_tokens"`
				CacheWrite     int64   `json:"cache_write_tokens"`
				CacheRead      int64   `json:"cache_read_tokens"`
				CostUSD        float64 `json:"cost_usd"`
			} `json:"by_model"`
			Latency []struct {
				Purpose string  `json:"purpose"`
				Count   int     `json:"count"`
				AvgMS   float64 `json:"avg_ms"`
				P95MS   float64 `json:"p95_ms"`
			} `json:"latency"`
			CacheHitRate *float64 `json:"cache_hit_rate"`
			Failures24h  int      `json:"failures_24h"`
			FailureKinds []struct {
				Kind  string `json:"kind"`
				Count int    `json:"count"`
			} `json:"failure_kinds"`
			Guesses30d      int      `json:"guesses_30d"`
			AvgCostPerGuess *float64 `json:"avg_cost_per_guess_usd"`
			GenerationCosts []struct {
				Title   string  `json:"title"`
				Status  string  `json:"status"`
				CostUSD float64 `json:"cost_usd"`
			} `json:"generation_costs"`
		} `json:"usage"`
		Budget *struct {
			LimitUSD float64 `json:"limit_usd"`
			SpentUSD float64 `json:"spent_usd"`
		} `json:"budget"`
		AI            map[string]any `json:"ai"`
		MysteryCounts map[string]int `json:"mystery_counts"`
		Buffer        map[string]any `json:"buffer"`
		BufferTarget  int            `json:"buffer_target"`
	}
	res.JSON(t, &dash)
	u := dash.Usage
	if u.SpendToday <= 0 || u.SpendMonth < u.SpendToday || len(u.Daily) == 0 {
		t.Errorf("spend: today %v month %v daily %v", u.SpendToday, u.SpendMonth, u.Daily)
	}
	models := map[string]bool{}
	var thinking, cacheRead int64
	for _, m := range u.ByModel {
		models[m.Model] = true
		thinking += m.ThinkingTokens
		cacheRead += m.CacheRead
		if m.Requests == 0 || m.InputTokens+m.CacheRead+m.CacheWrite == 0 {
			t.Errorf("usage row without tokens: %+v", m)
		}
	}
	if !models["claude-sonnet-5-5"] || !models["claude-haiku-5-5"] {
		t.Errorf("tokens by model = %v", models)
	}
	if thinking == 0 {
		t.Error("thinking tokens are not reported")
	}
	if u.CacheHitRate == nil || u.AvgCostPerGuess == nil || *u.AvgCostPerGuess <= 0 || u.Guesses30d != 2 {
		t.Errorf("cache hit rate %v, avg cost per guess %v, guesses %d", u.CacheHitRate, u.AvgCostPerGuess, u.Guesses30d)
	}
	if len(u.Latency) == 0 || u.Latency[0].Count == 0 {
		t.Errorf("latency = %+v", u.Latency)
	}
	sawOverload := false
	for _, k := range u.FailureKinds {
		if k.Kind == "overloaded" && k.Count > 0 {
			sawOverload = true
		}
	}
	if !sawOverload || u.Failures24h == 0 {
		t.Errorf("failed requests are not reported: %+v (24h: %d)", u.FailureKinds, u.Failures24h)
	}
	if len(u.GenerationCosts) < 2 {
		t.Errorf("per-mystery generation costs = %+v", u.GenerationCosts)
	}
	for _, g := range u.GenerationCosts {
		if g.CostUSD <= 0 || g.Title == "" {
			t.Errorf("generation cost row = %+v", g)
		}
	}
	if dash.Budget == nil || dash.Budget.LimitUSD != h.Cfg.AIDailyBudgetUSD || dash.Budget.SpentUSD <= 0 {
		t.Errorf("budget = %+v", dash.Budget)
	}
	if dash.MysteryCounts["rejected:ai"] != 1 || dash.BufferTarget != h.Cfg.BufferDays || dash.Buffer == nil {
		t.Errorf("mystery counts %v, buffer target %d", dash.MysteryCounts, dash.BufferTarget)
	}
	rawCfg, _ := json.Marshal(dash.AI)
	for _, want := range []string{"claude-sonnet-5-5", "claude-haiku-5-5", `"high"`, `"medium"`, "16000", "2048"} {
		if !bytes.Contains(rawCfg, []byte(want)) {
			t.Errorf("dashboard configuration does not show %s: %s", want, rawCfg)
		}
	}
	for _, secret := range []string{"mock-key", "sk-ant", h.Cfg.SessionSecret} {
		if bytes.Contains(res.Body, []byte(secret)) {
			t.Errorf("AI dashboard exposes %q", secret)
		}
	}
}

func TestAdminTestGuessDoesNotTouchPlayerData(t *testing.T) {
	h := start(t)
	admin := h.Admin("tester")
	var list adminList
	admin.MustJSON("GET", "/api/v1/admin/mysteries?status=published", nil, 200, &list)
	id := list.Items[0].ID
	var tg struct {
		Identified []int `json:"identified"`
	}
	admin.MustJSON("POST", "/api/v1/admin/mysteries/"+id+"/test-guess", map[string]string{"guess": h.Answers(list.Items[0].Title)[0]}, 200, &tg)
	if len(tg.Identified) == 0 {
		t.Errorf("test guess identified nothing")
	}
	if res := admin.Do("POST", "/api/v1/admin/mysteries/"+id+"/test-guess", map[string]string{"guess": "x"}); res.Status != 422 {
		t.Errorf("too-short test guess: %d", res.Status)
	}
	if res := admin.Do("POST", "/api/v1/admin/mysteries/"+id+"/test-guess", map[string]string{"guess": "boom [mock:overloaded]"}); res.Status != 503 {
		t.Errorf("provider failure: %d %s", res.Status, res.Body)
	}
	if st := today(t, admin); st.GuessCount != 0 || st.Status != "not_started" {
		t.Errorf("the admin's own game was affected by test guesses: %+v", st)
	}
	var attempts int
	_ = h.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM attempts`).Scan(&attempts)
	if attempts != 0 {
		t.Errorf("%d attempts exist after admin test guesses", attempts)
	}
}
