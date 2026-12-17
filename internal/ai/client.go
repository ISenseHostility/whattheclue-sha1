// Package ai is the only place that talks to the Anthropic Messages API. It
// wraps the official Go SDK with the concerns every caller shares: structured
// outputs, prompt caching, timeouts, concurrency limits, a daily budget and
// usage accounting.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/isensehostility/whattheclue/internal/config"
	"github.com/isensehostility/whattheclue/internal/gametime"
	"github.com/isensehostility/whattheclue/internal/store"
)

// Purposes label what a request was for (stored with every usage row).
const (
	PurposeEvaluation         = "evaluation"
	PurposeEvaluationFallback = "evaluation_fallback"
	PurposeGeneration         = "generation"
	PurposeBlindSolve         = "blind_solve"
	PurposeCritique           = "critique"
	PurposeRepair             = "repair"
	PurposeBenchmark          = "benchmark"
)

// Error kinds.
const (
	KindBudget         = "budget_exceeded"
	KindTimeout        = "timeout"
	KindRateLimited    = "rate_limited"
	KindOverloaded     = "overloaded"
	KindAuth           = "authentication"
	KindInvalidRequest = "invalid_request"
	KindNotFound       = "model_not_found"
	KindServer         = "server_error"
	KindNetwork        = "network"
	KindRefusal        = "refusal"
	KindTruncated      = "max_tokens"
	KindEmpty          = "empty_response"
	KindCancelled      = "cancelled"
	KindBusy           = "busy"
)

// Error is a classified AI failure. Its message never contains prompt or response content.
type Error struct {
	Kind      string
	Status    int
	RequestID string
	Err       error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("ai request failed (%s): %v", e.Kind, e.Err)
	}
	return fmt.Sprintf("ai request failed (%s)", e.Kind)
}

func (e *Error) Unwrap() error { return e.Err }

// KindOf returns the error kind, or "" when err is not an AI error.
func KindOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

// IsBudget reports whether err means the daily AI budget is exhausted.
func IsBudget(err error) bool { return KindOf(err) == KindBudget }

// SystemBlock is one system prompt block. Blocks marked Cache end a cacheable
// prefix; only content identical for every player may be placed in them.
type SystemBlock struct {
	Text  string
	Cache bool
}

// Request describes one Messages API call.
type Request struct {
	Purpose    string
	Model      config.ModelConfig
	System     []SystemBlock
	User       string
	Schema     map[string]any
	Timeout    time.Duration
	Stream     bool
	IsFallback bool
	JobID      *string
	MysteryID  *string
}

// Usage is the token accounting of one response. InputTokens excludes cached
// tokens; ThinkingTokens is a subset of OutputTokens and is never billed twice.
type Usage struct {
	InputTokens      int64
	OutputTokens     int64
	ThinkingTokens   int64
	CacheWriteTokens int64
	CacheReadTokens  int64
}

// Response is a successful completion.
type Response struct {
	Text      string
	Usage     Usage
	Model     string
	RequestID string
	Latency   time.Duration
	CostUSD   float64
}

// Recorder persists usage rows and reports spend.
type Recorder interface {
	InsertUsage(ctx context.Context, u store.UsageRecord) error
	SpendOn(ctx context.Context, date gametime.Date) (total, generation float64, err error)
}

// Completer is implemented by Client; consumers depend on this interface.
type Completer interface {
	Complete(ctx context.Context, req Request) (*Response, error)
}

// Client calls the Anthropic Messages API through the official SDK.
type Client struct {
	sdk      anthropic.Client
	cfg      *config.Config
	provider string
	recorder Recorder
	cal      gametime.Calendar
	pricing  *Pricing
	log      *slog.Logger
	sem      chan struct{}

	mu          sync.Mutex
	spendDate   gametime.Date
	spendTotal  float64
	spendGen    float64
	spendLoaded time.Time
}

// Options configures NewClient.
type Options struct {
	Config   *config.Config
	BaseURL  string // overrides cfg.AnthropicBaseURL (used by the mock provider)
	APIKey   string
	Provider string
	Recorder Recorder
	Calendar gametime.Calendar
	Logger   *slog.Logger
	HTTP     *http.Client
}

// NewClient builds a client. Ambient SDK environment defaults are disabled on
// purpose: the application only ever uses the credentials and base URL from
// its own validated configuration.
func NewClient(o Options) (*Client, error) {
	pricing, err := NewPricing(o.Config.AIPricingJSON)
	if err != nil {
		return nil, err
	}
	httpClient := o.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConns:          64,
			MaxIdleConnsPerHost:   64,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 0,
			ForceAttemptHTTP2:     true,
		}}
	}
	baseURL := o.BaseURL
	if baseURL == "" {
		baseURL = o.Config.AnthropicBaseURL
	}
	sdk := anthropic.NewClient(
		option.WithoutEnvironmentDefaults(),
		option.WithBaseURL(baseURL),
		option.WithAPIKey(o.APIKey),
		option.WithHTTPClient(httpClient),
		option.WithMaxRetries(o.Config.AIMaxRetries),
	)
	log := o.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Client{
		sdk:      sdk,
		cfg:      o.Config,
		provider: o.Provider,
		recorder: o.Recorder,
		cal:      o.Calendar,
		pricing:  pricing,
		log:      log,
		sem:      make(chan struct{}, o.Config.AIMaxConcurrent),
	}, nil
}

// Provider returns the provider label ("anthropic" or "mock").
func (c *Client) Provider() string { return c.provider }

func isEvaluation(purpose string) bool { return strings.HasPrefix(purpose, "evaluation") }

// BudgetStatus reports today's spend against the configured limit.
type BudgetStatus struct {
	LimitUSD           float64 `json:"limit_usd"`
	SpentUSD           float64 `json:"spent_usd"`
	GenerationSpentUSD float64 `json:"generation_spent_usd"`
	GenerationLimitUSD float64 `json:"generation_limit_usd"`
	Exhausted          bool    `json:"exhausted"`
	GenerationPaused   bool    `json:"generation_paused"`
}

// Budget returns the current budget status.
func (c *Client) Budget(ctx context.Context) (BudgetStatus, error) {
	total, gen, err := c.spend(ctx)
	if err != nil {
		return BudgetStatus{}, err
	}
	limit := c.cfg.AIDailyBudgetUSD
	b := BudgetStatus{LimitUSD: limit, SpentUSD: total, GenerationSpentUSD: gen, GenerationLimitUSD: limit * c.cfg.AIGenerationShare}
	if limit > 0 {
		b.Exhausted = total >= limit
		b.GenerationPaused = b.Exhausted || gen >= b.GenerationLimitUSD
	}
	return b, nil
}

func (c *Client) spend(ctx context.Context) (total, gen float64, err error) {
	today := c.cal.Today()
	c.mu.Lock()
	fresh := c.spendDate == today && time.Since(c.spendLoaded) < 10*time.Second
	total, gen = c.spendTotal, c.spendGen
	c.mu.Unlock()
	if fresh {
		return total, gen, nil
	}
	total, gen, err = c.recorder.SpendOn(ctx, today)
	if err != nil {
		return 0, 0, err
	}
	c.mu.Lock()
	c.spendDate, c.spendTotal, c.spendGen, c.spendLoaded = today, total, gen, time.Now()
	c.mu.Unlock()
	return total, gen, nil
}

// checkBudget refuses work once the daily budget is used up. Background
// generation stops earlier (at its share of the budget) so that guess
// evaluation — the part players feel — keeps working for the rest of the day.
func (c *Client) checkBudget(ctx context.Context, purpose string) error {
	if c.cfg.AIDailyBudgetUSD <= 0 {
		return nil
	}
	b, err := c.Budget(ctx)
	if err != nil {
		// Fail closed for background spend, open for gameplay: a database hiccup
		// must not block players, and evaluation requests are individually cheap.
		if isEvaluation(purpose) {
			c.log.Warn("budget check failed; allowing evaluation", "error", err)
			return nil
		}
		return &Error{Kind: KindBudget, Err: fmt.Errorf("budget unavailable: %w", err)}
	}
	if b.Exhausted || (!isEvaluation(purpose) && b.GenerationPaused) {
		return &Error{Kind: KindBudget, Err: errors.New("daily AI budget reached")}
	}
	return nil
}

// Complete performs one structured Messages API request.
func (c *Client) Complete(ctx context.Context, req Request) (*Response, error) {
	if err := c.checkBudget(ctx, req.Purpose); err != nil {
		return nil, err
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = c.cfg.EvaluationTimeout
	}
	// The whole call, including SDK retries and backoff, must finish within the deadline.
	overall := timeout
	perAttempt := timeout
	if isEvaluation(req.Purpose) || req.Purpose == PurposeBenchmark {
		if c.cfg.AIMaxRetries > 0 {
			perAttempt = max(timeout*6/10, 2*time.Second)
		}
	} else {
		overall = timeout*time.Duration(c.cfg.AIMaxRetries+1) + 30*time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, overall)
	defer cancel()

	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, &Error{Kind: KindBusy, Err: ctx.Err()}
	}

	params := c.buildParams(req)
	start := time.Now()
	msg, err := c.send(ctx, params, req.Stream, perAttempt)
	latency := time.Since(start)

	rec := store.UsageRecord{
		UsageDate:  c.cal.Today(),
		Provider:   c.provider,
		Purpose:    req.Purpose,
		Model:      req.Model.Model,
		Effort:     req.Model.Effort,
		LatencyMS:  int(latency.Milliseconds()),
		IsFallback: req.IsFallback,
		JobID:      req.JobID,
		MysteryID:  req.MysteryID,
	}

	if err != nil {
		aiErr := classify(ctx, err)
		rec.ErrorKind, rec.HTTPStatus, rec.RequestID = aiErr.Kind, aiErr.Status, aiErr.RequestID
		c.record(rec)
		return nil, aiErr
	}

	usage := Usage{
		InputTokens:      msg.Usage.InputTokens,
		OutputTokens:     msg.Usage.OutputTokens,
		ThinkingTokens:   msg.Usage.OutputTokensDetails.ThinkingTokens,
		CacheWriteTokens: msg.Usage.CacheCreationInputTokens,
		CacheReadTokens:  msg.Usage.CacheReadInputTokens,
	}
	cost := c.pricing.Cost(req.Model.Model, usage)
	rec.InputTokens, rec.OutputTokens, rec.ThinkingTokens = usage.InputTokens, usage.OutputTokens, usage.ThinkingTokens
	rec.CacheWriteTokens, rec.CacheReadTokens, rec.CostUSD = usage.CacheWriteTokens, usage.CacheReadTokens, cost
	rec.RequestID = msg.ID

	// Always look at the stop reason before trusting the content.
	var text strings.Builder
	for _, block := range msg.Content {
		if tb, ok := block.AsAny().(anthropic.TextBlock); ok {
			text.WriteString(tb.Text)
		}
	}
	var failKind string
	switch {
	case msg.StopReason == anthropic.StopReasonRefusal:
		failKind = KindRefusal
	case msg.StopReason == anthropic.StopReasonMaxTokens:
		failKind = KindTruncated
	case strings.TrimSpace(text.String()) == "":
		failKind = KindEmpty
	}
	if failKind != "" {
		rec.ErrorKind = failKind
		c.record(rec) // tokens were still billed, so the cost is recorded
		return nil, &Error{Kind: failKind, RequestID: msg.ID, Err: fmt.Errorf("stop_reason=%s", msg.StopReason)}
	}

	rec.Success = true
	c.record(rec)
	return &Response{Text: text.String(), Usage: usage, Model: string(msg.Model), RequestID: msg.ID, Latency: latency, CostUSD: cost}, nil
}

func (c *Client) buildParams(req Request) anthropic.MessageNewParams {
	system := make([]anthropic.TextBlockParam, 0, len(req.System))
	for _, b := range req.System {
		block := anthropic.TextBlockParam{Text: b.Text}
		if b.Cache && c.cfg.PromptCaching {
			block.CacheControl = anthropic.NewCacheControlEphemeralParam()
		}
		system = append(system, block)
	}
	// Adaptive thinking with an explicit effort level. No sampling parameters
	// (temperature, top_p, top_k) are ever sent: current models reject them.
	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(req.Model.Model),
		MaxTokens: int64(req.Model.MaxTokens),
		System:    system,
		Thinking:  anthropic.ThinkingConfigParamUnion{OfAdaptive: &anthropic.ThinkingConfigAdaptiveParam{}},
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(req.User))},
	}
	params.OutputConfig.Effort = anthropic.OutputConfigEffort(req.Model.Effort)
	if req.Schema != nil {
		params.OutputConfig.Format = anthropic.JSONOutputFormatParam{Schema: req.Schema}
	}
	return params
}

func (c *Client) send(ctx context.Context, params anthropic.MessageNewParams, stream bool, perAttempt time.Duration) (*anthropic.Message, error) {
	if !stream {
		return c.sdk.Messages.New(ctx, params, option.WithRequestTimeout(perAttempt))
	}
	// Long generations are streamed so that idle-connection limits on the way to
	// the API cannot cut the request off; the events are accumulated into one message.
	s := c.sdk.Messages.NewStreaming(ctx, params)
	defer func() { _ = s.Close() }()
	msg := anthropic.Message{}
	for s.Next() {
		if err := msg.Accumulate(s.Current()); err != nil {
			return nil, err
		}
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	return &msg, nil
}

func classify(ctx context.Context, err error) *Error {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		e := &Error{Status: apiErr.StatusCode, RequestID: apiErr.RequestID, Err: fmt.Errorf("http %d %s", apiErr.StatusCode, apiErr.Type())}
		switch {
		case apiErr.StatusCode == 401 || apiErr.StatusCode == 403:
			e.Kind = KindAuth
		case apiErr.StatusCode == 404:
			e.Kind = KindNotFound
		case apiErr.StatusCode == 429:
			e.Kind = KindRateLimited
		case apiErr.StatusCode == 529:
			e.Kind = KindOverloaded
		case apiErr.StatusCode == 408 || apiErr.StatusCode == 504:
			e.Kind = KindTimeout
		case apiErr.StatusCode >= 500:
			e.Kind = KindServer
		default:
			e.Kind = KindInvalidRequest
		}
		return e
	}
	var netErr net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()):
		return &Error{Kind: KindTimeout, Err: errors.New("request timed out")}
	case errors.Is(err, context.Canceled):
		return &Error{Kind: KindCancelled, Err: context.Canceled}
	}
	return &Error{Kind: KindNetwork, Err: errors.New("network error")}
}

func (c *Client) record(rec store.UsageRecord) {
	if rec.CostUSD > 0 {
		c.mu.Lock()
		if c.spendDate == rec.UsageDate {
			c.spendTotal += rec.CostUSD
			if !isEvaluation(rec.Purpose) {
				c.spendGen += rec.CostUSD
			}
		}
		c.mu.Unlock()
	}
	// Usage is recorded even when the caller's context was cancelled.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.recorder.InsertUsage(ctx, rec); err != nil {
		c.log.Error("record ai usage", "error", err, "purpose", rec.Purpose)
	}
	level := slog.LevelDebug
	if !rec.Success {
		level = slog.LevelWarn
	}
	c.log.Log(ctx, level, "ai request", "purpose", rec.Purpose, "model", rec.Model, "success", rec.Success,
		"error_kind", rec.ErrorKind, "status", rec.HTTPStatus, "latency_ms", rec.LatencyMS,
		"input_tokens", rec.InputTokens, "output_tokens", rec.OutputTokens,
		"cache_read_tokens", rec.CacheReadTokens, "cache_write_tokens", rec.CacheWriteTokens, "cost_usd", rec.CostUSD)
}

// DecodeStrict unmarshals a structured response, rejecting unknown fields and trailing data.
func DecodeStrict(text string, v any) error {
	dec := json.NewDecoder(strings.NewReader(strings.TrimSpace(text)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("unexpected trailing data")
	}
	return nil
}
