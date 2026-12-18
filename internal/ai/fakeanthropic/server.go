// Package fakeanthropic is a deterministic, in-process imitation of the
// Anthropic Messages API for local development and automated tests. The
// application talks to it through the real SDK, so request building, structured
// outputs, streaming, caching fields, retries and error handling are exercised
// exactly as in production. It is never available when APP_ENV=production.
package fakeanthropic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Request is a parsed, recorded Messages API request.
type Request struct {
	Task        string         // from the "# WhatTheClue task: <name>" header of the system prompt
	Model       string         //
	Effort      string         //
	Stream      bool           //
	MaxTokens   int            //
	System      []SystemBlock  //
	User        string         // concatenated text of the last user message
	Input       string         // JSON payload found inside <input>…</input>
	HasSchema   bool           //
	Raw         map[string]any // the full decoded request body
	Body        string         // the request body as sent, with its key order
	APIKey      string
	ThinkingTyp string
}

// SystemBlock is one system block of a request.
type SystemBlock struct {
	Text   string
	Cached bool
}

// Override lets a test replace the response for a task.
type Override struct {
	Status     int           // non-zero: respond with this HTTP error status
	Text       string        // non-empty: respond with this text instead of the built-in behaviour
	StopReason string        // defaults to end_turn
	Delay      time.Duration // extra latency
}

// Server is the fake API.
type Server struct {
	// Latency is added to every successful response.
	Latency time.Duration
	// RetryAfterMS is sent with retryable errors so SDK backoff stays fast in tests.
	RetryAfterMS int

	mu        sync.Mutex
	listener  net.Listener
	http      *http.Server
	requests  []Request
	failNext  []int
	overrides map[string]func(*Request) *Override
	cache     map[string]bool
	genCount  int
	seq       atomic.Int64
	url       string
}

// URL returns the base URL once the server has been started.
func (s *Server) URL() string { return s.url }

// New creates a server with default settings.
func New() *Server {
	return &Server{RetryAfterMS: 5, overrides: map[string]func(*Request) *Override{}, cache: map[string]bool{}}
}

// Start begins listening on a loopback port and returns the base URL.
func (s *Server) Start() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	s.listener = ln
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/messages", s.handleMessages)
	s.http = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.http.Serve(ln) }()
	s.url = "http://" + ln.Addr().String()
	return s.url, nil
}

// Close stops the server.
func (s *Server) Close() {
	if s.http != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.http.Shutdown(ctx)
	}
}

// FailNext makes the next n requests fail with the given HTTP status.
func (s *Server) FailNext(n, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := 0; i < n; i++ {
		s.failNext = append(s.failNext, status)
	}
}

// SetOverride installs (or with fn == nil removes) a response override for a task.
func (s *Server) SetOverride(task string, fn func(*Request) *Override) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fn == nil {
		delete(s.overrides, task)
		return
	}
	s.overrides[task] = fn
}

// Requests returns a copy of all recorded requests.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

// Reset clears recorded requests, pending failures, overrides and the simulated prompt cache.
func (s *Server) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests, s.failNext = nil, nil
	s.overrides = map[string]func(*Request) *Override{}
	s.cache = map[string]bool{}
}

var knownModels = map[string]bool{
	"claude-sonnet-5-5": true, "claude-haiku-5-5": true, "claude-opus-5-5": true,
	"claude-sonnet-5": true, "claude-fable-5-2": true,
}

var taskRe = regexp.MustCompile(`(?m)^# WhatTheClue task: ([a-z-]+)`)
var inputRe = regexp.MustCompile(`(?s)<input>\s*(.*?)\s*</input>`)

type apiError struct {
	status int
	typ    string
	msg    string
}

func (s *Server) writeError(w http.ResponseWriter, e apiError) {
	reqID := fmt.Sprintf("req_mock_%06d", s.seq.Add(1))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("request-id", reqID)
	if e.status == 429 || e.status >= 500 {
		w.Header().Set("retry-after-ms", fmt.Sprint(s.RetryAfterMS))
	}
	w.WriteHeader(e.status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":       "error",
		"error":      map[string]any{"type": e.typ, "message": e.msg},
		"request_id": reqID,
	})
}

func errorType(status int) string {
	switch status {
	case 400:
		return "invalid_request_error"
	case 401:
		return "authentication_error"
	case 403:
		return "permission_error"
	case 404:
		return "not_found_error"
	case 429:
		return "rate_limit_error"
	case 529:
		return "overloaded_error"
	}
	return "api_error"
}

func textOf(raw any) (string, []SystemBlock) {
	switch v := raw.(type) {
	case string:
		return v, []SystemBlock{{Text: v}}
	case []any:
		var sb strings.Builder
		var blocks []SystemBlock
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			t, _ := m["text"].(string)
			_, cached := m["cache_control"].(map[string]any)
			blocks = append(blocks, SystemBlock{Text: t, Cached: cached})
			sb.WriteString(t)
			sb.WriteString("\n")
		}
		return sb.String(), blocks
	}
	return "", nil
}

// parse validates the request the way the real API would for the parameters
// this application uses, including the model-specific rules.
func parse(r *http.Request) (*Request, *apiError) {
	if r.Header.Get("x-api-key") == "" && strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") == "" {
		return nil, &apiError{401, "authentication_error", "an API key is required"}
	}
	if r.Header.Get("anthropic-version") == "" {
		return nil, &apiError{400, "invalid_request_error", "anthropic-version header is required"}
	}
	data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, 4<<20))
	if err != nil {
		return nil, &apiError{400, "invalid_request_error", "request body is too large or unreadable"}
	}
	var body map[string]any
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, &apiError{400, "invalid_request_error", "request body is not valid JSON"}
	}
	req := &Request{Raw: body, Body: string(data), APIKey: r.Header.Get("x-api-key")}
	if req.APIKey == "" {
		// The Go SDK sends API keys as a bearer credential.
		req.APIKey = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	req.Model, _ = body["model"].(string)
	if req.Model == "" {
		return nil, &apiError{400, "invalid_request_error", "model: field required"}
	}
	if !knownModels[req.Model] {
		return nil, &apiError{404, "not_found_error", "model: " + req.Model}
	}
	mt, ok := body["max_tokens"].(float64)
	if !ok || mt < 1 {
		return nil, &apiError{400, "invalid_request_error", "max_tokens: field required"}
	}
	req.MaxTokens = int(mt)
	for _, p := range []string{"temperature", "top_p", "top_k"} {
		if _, present := body[p]; present {
			return nil, &apiError{400, "invalid_request_error", p + " is not supported for this model"}
		}
	}
	if th, ok := body["thinking"].(map[string]any); ok {
		req.ThinkingTyp, _ = th["type"].(string)
		if _, has := th["budget_tokens"]; has || req.ThinkingTyp == "enabled" {
			return nil, &apiError{400, "invalid_request_error", "thinking.budget_tokens is not supported for this model; use adaptive thinking"}
		}
		if req.ThinkingTyp == "disabled" && req.Model != "claude-haiku-5-5" {
			return nil, &apiError{400, "invalid_request_error", "thinking cannot be disabled for this model"}
		}
	}
	if tc, ok := body["tool_choice"].(map[string]any); ok {
		if t, _ := tc["type"].(string); t == "any" || t == "tool" {
			return nil, &apiError{400, "invalid_request_error", `tool_choice: type "tool" and "any" are not supported for this model.`}
		}
	}
	if oc, ok := body["output_config"].(map[string]any); ok {
		req.Effort, _ = oc["effort"].(string)
		switch req.Effort {
		case "", "low", "medium", "high", "xhigh", "max":
		default:
			return nil, &apiError{400, "invalid_request_error", "output_config.effort: invalid value"}
		}
		if f, ok := oc["format"].(map[string]any); ok {
			if t, _ := f["type"].(string); t != "json_schema" {
				return nil, &apiError{400, "invalid_request_error", "output_config.format.type must be json_schema"}
			}
			schema, ok := f["schema"].(map[string]any)
			if !ok || schema["type"] != "object" {
				return nil, &apiError{400, "invalid_request_error", "output_config.format.schema must be an object schema"}
			}
			if ap, present := schema["additionalProperties"]; !present || ap != false {
				return nil, &apiError{400, "invalid_request_error", "output_config.format.schema: additionalProperties must be false"}
			}
			req.HasSchema = true
		}
	}
	if _, legacy := body["output_format"]; legacy {
		return nil, &apiError{400, "invalid_request_error", "output_format is deprecated; use output_config.format"}
	}
	req.Stream, _ = body["stream"].(bool)
	var sys string
	sys, req.System = textOf(body["system"])
	if m := taskRe.FindStringSubmatch(sys); m != nil {
		req.Task = m[1]
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 {
		return nil, &apiError{400, "invalid_request_error", "messages: at least one message is required"}
	}
	last, _ := msgs[len(msgs)-1].(map[string]any)
	if role, _ := last["role"].(string); role != "user" {
		return nil, &apiError{400, "invalid_request_error", "the final message must have the user role (prefill is not supported)"}
	}
	req.User, _ = textOf(last["content"])
	if m := inputRe.FindStringSubmatch(req.User); m != nil {
		req.Input = m[1]
	}
	return req, nil
}

func approxTokens(s string) int64 { return int64(len(s)/4 + 1) }

type usage struct {
	Input, Output, Thinking, CacheWrite, CacheRead int64
}

// simulateCache mimics prefix caching: a prefix that ends at a cache_control
// block is written on first sight and read afterwards. Prefixes below the
// model's minimum cacheable length are silently not cached.
func (s *Server) simulateCache(req *Request) (cacheWrite, cacheRead, uncached int64) {
	const minCacheable = 512
	var prefix strings.Builder
	prefix.WriteString(req.Model)
	var total, readUpTo, writeUpTo int64
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range req.System {
		prefix.WriteString("\x00" + b.Text)
		total += approxTokens(b.Text)
		if !b.Cached || total < minCacheable {
			continue
		}
		sum := sha256.Sum256([]byte(prefix.String()))
		key := hex.EncodeToString(sum[:])
		if s.cache[key] {
			readUpTo = total
		} else {
			s.cache[key] = true
			writeUpTo = total
		}
	}
	if writeUpTo > readUpTo {
		cacheWrite = writeUpTo - readUpTo
	}
	cacheRead = readUpTo
	cached := max(readUpTo, writeUpTo)
	uncached = total - cached + approxTokens(req.User)
	return cacheWrite, cacheRead, uncached
}

func thinkingTokens(effort string) int64 {
	switch effort {
	case "low":
		return 40
	case "medium", "":
		return 180
	case "high":
		return 900
	}
	return 2400
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	req, apiErr := parse(r)
	if apiErr != nil {
		s.writeError(w, *apiErr)
		return
	}
	s.mu.Lock()
	s.requests = append(s.requests, *req)
	var injected int
	if len(s.failNext) > 0 {
		injected = s.failNext[0]
		s.failNext = s.failNext[1:]
	}
	override := s.overrides[req.Task]
	s.mu.Unlock()

	if injected != 0 {
		s.writeError(w, apiError{injected, errorType(injected), "injected failure"})
		return
	}

	text, stop := "", "end_turn"
	delay := s.Latency
	var ov *Override
	if override != nil {
		ov = override(req)
	}
	if ov == nil {
		ov = magic(req)
	}
	if ov != nil {
		if ov.Status != 0 {
			if ov.Delay > 0 {
				sleep(r.Context(), ov.Delay)
			}
			s.writeError(w, apiError{ov.Status, errorType(ov.Status), "mock failure"})
			return
		}
		delay += ov.Delay
		text = ov.Text
		if ov.StopReason != "" {
			stop = ov.StopReason
		}
	}
	if text == "" && stop == "end_turn" {
		var err error
		text, err = s.respond(req)
		if err != nil {
			s.writeError(w, apiError{400, "invalid_request_error", err.Error()})
			return
		}
	}
	if delay > 0 && !sleep(r.Context(), delay) {
		return
	}

	cw, cr, in := s.simulateCache(req)
	think := thinkingTokens(req.Effort)
	u := usage{Input: in, Output: approxTokens(text) + think, Thinking: think, CacheWrite: cw, CacheRead: cr}
	id := fmt.Sprintf("msg_mock_%06d", s.seq.Add(1))
	w.Header().Set("request-id", "req_"+id)
	if req.Stream {
		s.writeStream(w, req, id, text, stop, u)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(messageJSON(req, id, text, stop, u, true))
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func usageJSON(u usage) map[string]any {
	return map[string]any{
		"input_tokens":                u.Input,
		"output_tokens":               u.Output,
		"cache_creation_input_tokens": u.CacheWrite,
		"cache_read_input_tokens":     u.CacheRead,
		"cache_creation":              map[string]any{"ephemeral_5m_input_tokens": u.CacheWrite, "ephemeral_1h_input_tokens": 0},
		"output_tokens_details":       map[string]any{"thinking_tokens": u.Thinking},
		"service_tier":                "standard",
	}
}

func messageJSON(req *Request, id, text, stop string, u usage, withContent bool) map[string]any {
	content := []any{}
	if withContent {
		content = append(content, map[string]any{"type": "thinking", "thinking": "", "signature": "mock-signature"})
		if text != "" {
			content = append(content, map[string]any{"type": "text", "text": text})
		}
	}
	msg := map[string]any{
		"id": id, "type": "message", "role": "assistant", "model": req.Model,
		"content": content, "stop_reason": stop, "stop_sequence": nil, "usage": usageJSON(u),
	}
	if !withContent {
		msg["stop_reason"] = nil
	}
	if stop == "refusal" {
		msg["stop_details"] = map[string]any{"type": "refusal", "category": "general_harms", "explanation": "mock refusal"}
	}
	return msg
}

func (s *Server) writeStream(w http.ResponseWriter, req *Request, id, text, stop string, u usage) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, _ := w.(http.Flusher)
	emit := func(event string, data any) {
		b, _ := json.Marshal(data)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		if flusher != nil {
			flusher.Flush()
		}
	}
	start := u
	start.Output = 1
	emit("message_start", map[string]any{"type": "message_start", "message": messageJSON(req, id, "", stop, start, false)})
	if text != "" {
		emit("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
		for len(text) > 0 {
			n := min(len(text), 400)
			for n < len(text) && !isRuneStart(text[n]) {
				n++
			}
			emit("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": text[:n]}})
			text = text[n:]
		}
		emit("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
	}
	delta := map[string]any{"stop_reason": stop, "stop_sequence": nil}
	if stop == "refusal" {
		delta["stop_details"] = map[string]any{"type": "refusal", "category": "general_harms", "explanation": "mock refusal"}
	}
	emit("message_delta", map[string]any{"type": "message_delta", "delta": delta, "usage": usageJSON(u)})
	emit("message_stop", map[string]any{"type": "message_stop"})
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// magic implements fault injection through special tokens inside the user
// payload, so browser tests can trigger provider failures end to end.
func magic(req *Request) *Override {
	switch {
	case strings.Contains(req.Input, "[mock:overloaded]"):
		return &Override{Status: 529}
	case strings.Contains(req.Input, "[mock:invalid]"):
		return &Override{Text: `{"evaluations": "this is not what the schema allows"`}
	case strings.Contains(req.Input, "[mock:foreign-id]"):
		return &Override{Text: `{"evaluations":[{"fragment_id":"f6","verdict":"identified"},{"fragment_id":"f1","verdict":"identified"}],"guess_assessment":"specific"}`}
	case strings.Contains(req.Input, "[mock:refusal]"):
		return &Override{StopReason: "refusal"}
	case strings.Contains(req.Input, "[mock:slow]"):
		return &Override{Delay: 1500 * time.Millisecond}
	case strings.Contains(req.Input, "[mock:timeout]"):
		return &Override{Delay: 10 * time.Minute}
	}
	return nil
}
