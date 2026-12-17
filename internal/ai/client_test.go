package ai_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/isensehostility/whattheclue/internal/ai"
	"github.com/isensehostility/whattheclue/internal/ai/fakeanthropic"
	"github.com/isensehostility/whattheclue/internal/config"
	"github.com/isensehostility/whattheclue/internal/testutil"
)

var schema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"answer": map[string]any{"type": "string"}},
	"required":             []string{"answer"},
	"additionalProperties": false,
}

func newClient(t *testing.T, overrides ...string) (*ai.Client, *fakeanthropic.Server, *testutil.Recorder, *config.Config) {
	t.Helper()
	fake, url := testutil.Fake(t)
	cfg := testutil.Config(t, overrides...)
	rec := &testutil.Recorder{}
	cal, _ := testutil.Calendar(t, "2026-03-10 12:00")
	c, err := ai.NewClient(ai.Options{Config: cfg, BaseURL: url, APIKey: "mock-key", Provider: "mock", Recorder: rec, Calendar: cal, Logger: testutil.Logger()})
	if err != nil {
		t.Fatal(err)
	}
	return c, fake, rec, cfg
}

func echo(text string) func(*fakeanthropic.Request) *fakeanthropic.Override {
	return func(*fakeanthropic.Request) *fakeanthropic.Override { return &fakeanthropic.Override{Text: text} }
}

func longSystem() string {
	return "# WhatTheClue task: test\n" + strings.Repeat("stable instructions ", 300)
}

func TestGenerationRequestShape(t *testing.T) {
	c, fake, rec, cfg := newClient(t)
	fake.SetOverride("test", echo(`{"answer":"ok"}`))
	resp, err := c.Complete(context.Background(), ai.Request{
		Purpose: ai.PurposeGeneration, Model: cfg.Generation,
		System: []ai.SystemBlock{{Text: longSystem(), Cache: true}}, User: "hello", Schema: schema, Stream: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != `{"answer":"ok"}` {
		t.Fatalf("text = %q", resp.Text)
	}
	reqs := fake.Requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d", len(reqs))
	}
	r := reqs[0]
	if r.Model != "claude-sonnet-5-5" || r.Effort != "high" || r.MaxTokens != 16000 || r.ThinkingTyp != "adaptive" || !r.Stream || !r.HasSchema {
		t.Fatalf("unexpected request: model=%s effort=%s max=%d thinking=%s stream=%v schema=%v", r.Model, r.Effort, r.MaxTokens, r.ThinkingTyp, r.Stream, r.HasSchema)
	}
	for _, p := range []string{"temperature", "top_p", "top_k", "tools", "tool_choice", "fallbacks"} {
		if _, ok := r.Raw[p]; ok {
			t.Errorf("request must not contain %q", p)
		}
	}
	if th := r.Raw["thinking"].(map[string]any); len(th) != 1 {
		t.Errorf("thinking must be exactly {type: adaptive}, got %v", th)
	}
	if r.APIKey != "mock-key" {
		t.Errorf("api key header = %q", r.APIKey)
	}
	rows := rec.All()
	if len(rows) != 1 || !rows[0].Success || rows[0].Purpose != ai.PurposeGeneration || rows[0].Model != "claude-sonnet-5-5" || rows[0].Effort != "high" {
		t.Fatalf("usage rows: %+v", rows)
	}
}

func TestEvaluationRequestShape(t *testing.T) {
	c, fake, _, cfg := newClient(t)
	fake.SetOverride("test", echo(`{"answer":"ok"}`))
	if _, err := c.Complete(context.Background(), ai.Request{
		Purpose: ai.PurposeEvaluation, Model: cfg.Evaluation,
		System: []ai.SystemBlock{{Text: longSystem(), Cache: true}}, User: "hello", Schema: schema,
	}); err != nil {
		t.Fatal(err)
	}
	r := fake.Requests()[0]
	if r.Model != "claude-haiku-5-5" || r.Effort != "medium" || r.MaxTokens != 2048 || r.Stream {
		t.Fatalf("unexpected request: model=%s effort=%s max=%d stream=%v", r.Model, r.Effort, r.MaxTokens, r.Stream)
	}
}

func TestUsageAccountingWithoutDoubleCounting(t *testing.T) {
	c, fake, rec, cfg := newClient(t)
	fake.SetOverride("test", echo(`{"answer":"ok"}`))
	req := ai.Request{Purpose: ai.PurposeEvaluation, Model: cfg.Evaluation,
		System: []ai.SystemBlock{{Text: longSystem(), Cache: true}}, User: "hello", Schema: schema}
	first, err := c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if first.Usage.CacheWriteTokens == 0 || first.Usage.CacheReadTokens != 0 {
		t.Fatalf("first call should write the cache: %+v", first.Usage)
	}
	if second.Usage.CacheReadTokens == 0 || second.Usage.CacheWriteTokens != 0 {
		t.Fatalf("second call should read the cache: %+v", second.Usage)
	}
	if second.Usage.CacheReadTokens != first.Usage.CacheWriteTokens {
		t.Fatalf("cache read %d != cache write %d", second.Usage.CacheReadTokens, first.Usage.CacheWriteTokens)
	}
	// Thinking tokens are part of output tokens and must not be billed again.
	u := second.Usage
	if u.ThinkingTokens == 0 || u.ThinkingTokens > u.OutputTokens {
		t.Fatalf("thinking tokens must be a subset of output tokens: %+v", u)
	}
	// Haiku 5.5: $0.10 in, $0.50 out, $0.01 cache read, $0.125 cache write per MTok.
	want := (float64(u.InputTokens)*0.10 + float64(u.OutputTokens)*0.50 + float64(u.CacheReadTokens)*0.01 + float64(u.CacheWriteTokens)*0.125) / 1e6
	if diff := second.CostUSD - want; diff > 1e-12 || diff < -1e-12 {
		t.Fatalf("cost = %.12f, want %.12f", second.CostUSD, want)
	}
	if second.CostUSD >= first.CostUSD {
		t.Fatalf("cached call (%.9f) should be cheaper than the cache-writing call (%.9f)", second.CostUSD, first.CostUSD)
	}
	rows := rec.All()
	if len(rows) != 2 || rows[1].CacheReadTokens != u.CacheReadTokens || rows[1].ThinkingTokens != u.ThinkingTokens || rows[1].InputTokens != u.InputTokens {
		t.Fatalf("recorded usage does not match: %+v", rows)
	}
}

func TestPromptCachingCanBeDisabled(t *testing.T) {
	c, fake, _, cfg := newClient(t, "AI_PROMPT_CACHING_ENABLED=false")
	fake.SetOverride("test", echo(`{"answer":"ok"}`))
	if _, err := c.Complete(context.Background(), ai.Request{Purpose: ai.PurposeEvaluation, Model: cfg.Evaluation,
		System: []ai.SystemBlock{{Text: longSystem(), Cache: true}}, User: "x", Schema: schema}); err != nil {
		t.Fatal(err)
	}
	if fake.Requests()[0].System[0].Cached {
		t.Fatal("cache_control must not be sent when prompt caching is disabled")
	}
}

func TestRetriesTransientErrors(t *testing.T) {
	for _, status := range []int{429, 529, 500} {
		c, fake, rec, cfg := newClient(t)
		fake.SetOverride("test", echo(`{"answer":"ok"}`))
		fake.FailNext(2, status)
		if _, err := c.Complete(context.Background(), ai.Request{Purpose: ai.PurposeEvaluation, Model: cfg.Evaluation,
			System: []ai.SystemBlock{{Text: "# WhatTheClue task: test"}}, User: "x", Schema: schema}); err != nil {
			t.Fatalf("status %d: expected success after retries, got %v", status, err)
		}
		if n := len(fake.Requests()); n != 3 {
			t.Fatalf("status %d: %d requests, want 3", status, n)
		}
		if rows := rec.All(); len(rows) != 1 || !rows[0].Success {
			t.Fatalf("status %d: usage rows %+v", status, rows)
		}
	}
}

func TestErrorClassification(t *testing.T) {
	cases := []struct {
		status int
		kind   string
		tries  int
	}{
		{429, ai.KindRateLimited, 3},
		{529, ai.KindOverloaded, 3},
		{500, ai.KindServer, 3},
		{401, ai.KindAuth, 1},
		{400, ai.KindInvalidRequest, 1},
	}
	for _, tc := range cases {
		c, fake, rec, cfg := newClient(t)
		fake.FailNext(10, tc.status)
		_, err := c.Complete(context.Background(), ai.Request{Purpose: ai.PurposeEvaluation, Model: cfg.Evaluation,
			System: []ai.SystemBlock{{Text: "# WhatTheClue task: test"}}, User: "x", Schema: schema})
		if err == nil {
			t.Fatalf("status %d: expected an error", tc.status)
		}
		if got := ai.KindOf(err); got != tc.kind {
			t.Errorf("status %d: kind = %q, want %q", tc.status, got, tc.kind)
		}
		if n := len(fake.Requests()); n != tc.tries {
			t.Errorf("status %d: %d attempts, want %d", tc.status, n, tc.tries)
		}
		var aerr *ai.Error
		if !errors.As(err, &aerr) || aerr.Status != tc.status || aerr.RequestID == "" {
			t.Errorf("status %d: error lacks status or request id: %+v", tc.status, aerr)
		}
		rows := rec.All()
		if len(rows) != 1 || rows[0].Success || rows[0].ErrorKind != tc.kind {
			t.Errorf("status %d: failure must be recorded: %+v", tc.status, rows)
		}
	}
}

func TestUnknownModelIsNotSubstituted(t *testing.T) {
	c, fake, _, cfg := newClient(t, "AI_EVALUATION_MODEL=claude-does-not-exist")
	_, err := c.Complete(context.Background(), ai.Request{Purpose: ai.PurposeEvaluation, Model: cfg.Evaluation,
		System: []ai.SystemBlock{{Text: "# WhatTheClue task: test"}}, User: "x", Schema: schema})
	if ai.KindOf(err) != ai.KindNotFound {
		t.Fatalf("kind = %q (%v), want model_not_found", ai.KindOf(err), err)
	}
	reqs := fake.Requests()
	if len(reqs) != 0 {
		// The fake rejects unknown models before recording; nothing else may have been tried.
		t.Fatalf("no other model may be tried, saw %d requests", len(reqs))
	}
}

func TestTimeout(t *testing.T) {
	c, fake, _, cfg := newClient(t, "AI_MAX_RETRIES=0")
	fake.SetOverride("test", func(*fakeanthropic.Request) *fakeanthropic.Override {
		return &fakeanthropic.Override{Text: `{"answer":"late"}`, Delay: 2 * time.Second}
	})
	start := time.Now()
	_, err := c.Complete(context.Background(), ai.Request{Purpose: ai.PurposeEvaluation, Model: cfg.Evaluation,
		System: []ai.SystemBlock{{Text: "# WhatTheClue task: test"}}, User: "x", Schema: schema, Timeout: 150 * time.Millisecond})
	if ai.KindOf(err) != ai.KindTimeout {
		t.Fatalf("kind = %q (%v), want timeout", ai.KindOf(err), err)
	}
	if time.Since(start) > 1500*time.Millisecond {
		t.Fatalf("timeout took %v", time.Since(start))
	}
}

func TestRefusalAndTruncation(t *testing.T) {
	for stop, kind := range map[string]string{"refusal": ai.KindRefusal, "max_tokens": ai.KindTruncated} {
		for _, stream := range []bool{false, true} {
			c, fake, _, cfg := newClient(t)
			fake.SetOverride("test", func(*fakeanthropic.Request) *fakeanthropic.Override {
				return &fakeanthropic.Override{Text: `{"answer":"par`, StopReason: stop}
			})
			_, err := c.Complete(context.Background(), ai.Request{Purpose: ai.PurposeGeneration, Model: cfg.Generation,
				System: []ai.SystemBlock{{Text: "# WhatTheClue task: test"}}, User: "x", Schema: schema, Stream: stream})
			if ai.KindOf(err) != kind {
				t.Errorf("stop %s stream=%v: kind = %q (%v), want %q", stop, stream, ai.KindOf(err), err, kind)
			}
		}
	}
}

func TestDailyBudget(t *testing.T) {
	c, fake, rec, cfg := newClient(t, "AI_DAILY_BUDGET_USD=1", "AI_GENERATION_BUDGET_SHARE=0.5")
	fake.SetOverride("test", echo(`{"answer":"ok"}`))
	gen := ai.Request{Purpose: ai.PurposeGeneration, Model: cfg.Generation, System: []ai.SystemBlock{{Text: "# WhatTheClue task: test"}}, User: "x", Schema: schema}
	eval := ai.Request{Purpose: ai.PurposeEvaluation, Model: cfg.Evaluation, System: []ai.SystemBlock{{Text: "# WhatTheClue task: test"}}, User: "x", Schema: schema}

	if _, err := c.Complete(context.Background(), gen); err != nil {
		t.Fatalf("generation within budget failed: %v", err)
	}
	// Generation has used its share: generation pauses, evaluation continues.
	rec.ExtraSpend, rec.ExtraGeneration = 0.6, 0.6
	cGen, _, _, _ := newClientWith(t, cfg, rec, fake)
	if _, err := cGen.Complete(context.Background(), gen); !ai.IsBudget(err) {
		t.Fatalf("generation over its share must be refused, got %v", err)
	}
	if _, err := cGen.Complete(context.Background(), eval); err != nil {
		t.Fatalf("evaluation must continue while the total budget is not exhausted: %v", err)
	}
	// Total budget exhausted: everything stops, and no request reaches the API.
	rec.ExtraSpend = 1.2
	cAll, _, _, _ := newClientWith(t, cfg, rec, fake)
	before := len(fake.Requests())
	if _, err := cAll.Complete(context.Background(), eval); !ai.IsBudget(err) {
		t.Fatalf("evaluation over the daily budget must be refused, got %v", err)
	}
	if len(fake.Requests()) != before {
		t.Fatal("a refused request must not reach the API")
	}
}

func newClientWith(t *testing.T, cfg *config.Config, rec *testutil.Recorder, fake *fakeanthropic.Server) (*ai.Client, *fakeanthropic.Server, *testutil.Recorder, *config.Config) {
	t.Helper()
	url := fake.URL()
	cal, _ := testutil.Calendar(t, "2026-03-10 12:00")
	c, err := ai.NewClient(ai.Options{Config: cfg, BaseURL: url, APIKey: "mock-key", Provider: "mock", Recorder: rec, Calendar: cal, Logger: testutil.Logger()})
	if err != nil {
		t.Fatal(err)
	}
	return c, fake, rec, cfg
}

func TestConcurrencyLimit(t *testing.T) {
	c, fake, _, cfg := newClient(t, "AI_MAX_CONCURRENT_REQUESTS=2")
	var inFlight, peak int32
	lock := make(chan struct{}, 1)
	fake.SetOverride("test", func(*fakeanthropic.Request) *fakeanthropic.Override {
		lock <- struct{}{}
		inFlight++
		if inFlight > peak {
			peak = inFlight
		}
		<-lock
		time.Sleep(60 * time.Millisecond)
		lock <- struct{}{}
		inFlight--
		<-lock
		return &fakeanthropic.Override{Text: `{"answer":"ok"}`}
	})
	done := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() {
			_, err := c.Complete(context.Background(), ai.Request{Purpose: ai.PurposeEvaluation, Model: cfg.Evaluation,
				System: []ai.SystemBlock{{Text: "# WhatTheClue task: test"}}, User: "x", Schema: schema})
			done <- err
		}()
	}
	for i := 0; i < 8; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if peak > 2 {
		t.Fatalf("peak concurrency %d exceeds the limit of 2", peak)
	}
}

func TestDecodeStrict(t *testing.T) {
	var v struct {
		Answer string `json:"answer"`
	}
	if err := ai.DecodeStrict(`{"answer":"x"}`, &v); err != nil || v.Answer != "x" {
		t.Fatalf("valid JSON rejected: %v", err)
	}
	for _, bad := range []string{`{"answer":"x","extra":1}`, `{"answer":"x"} trailing`, `not json`, ``, "```json\n{\"answer\":\"x\"}\n```"} {
		if err := ai.DecodeStrict(bad, &v); err == nil {
			t.Errorf("expected %q to be rejected", bad)
		}
	}
}
