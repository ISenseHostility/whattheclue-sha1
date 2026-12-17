// Command loadtest is a basic load test for a WhatTheClue server that runs the
// mock AI provider. It simulates many players who each open the site, load
// today's mystery, submit a few guesses and look at the leaderboard, and it
// reports throughput, error counts and latency percentiles per endpoint.
//
// It refuses to run against anything but a loopback address unless
// --allow-remote is given, so it cannot be pointed at production by accident.
//
//	go run ./tools/loadtest --players 300 --concurrency 60 --guesses 6
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

type sample struct {
	endpoint string
	status   int
	took     time.Duration
	err      bool
}

type recorder struct {
	mu      sync.Mutex
	samples []sample
}

func (r *recorder) add(s sample) {
	r.mu.Lock()
	r.samples = append(r.samples, s)
	r.mu.Unlock()
}

// commonGuesses are shared between players, so most of them are answered from
// the verdict cache after the first player asked. uniqueGuess never repeats
// and always reaches the (mock) model.
var commonGuesses = []string{
	"Was it an accident?",
	"Did somebody else do it?",
	"Was the weather involved?",
	"Was it about money?",
	"Did it happen at night?",
	"Was an animal involved?",
	"Was it a misunderstanding?",
	"Did they know each other?",
}

func uniqueGuess() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "Is the answer connected to object " + hex.EncodeToString(b) + "?"
}

type player struct {
	base   string
	client *http.Client
	csrf   string
	rec    *recorder
}

func (p *player) do(ctx context.Context, endpoint, method, path string, body any, out any) (int, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.base+path, rd)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("X-CSRF-Token", p.csrf)
		req.Header.Set("Origin", p.base)
	}
	start := time.Now()
	resp, err := p.client.Do(req)
	if err != nil {
		p.rec.add(sample{endpoint: endpoint, took: time.Since(start), err: true})
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	p.rec.add(sample{endpoint: endpoint, status: resp.StatusCode, took: time.Since(start), err: resp.StatusCode >= 500})
	if out != nil && resp.StatusCode < 300 {
		_ = json.Unmarshal(raw, out)
	}
	return resp.StatusCode, nil
}

func (p *player) play(ctx context.Context, guesses int, uniqueShare float64, think time.Duration, n int) {
	var me struct {
		CSRF string `json:"csrf_token"`
	}
	if code, err := p.do(ctx, "GET  /", http.MethodGet, "/", nil, nil); err != nil || code != 200 {
		return
	}
	if code, err := p.do(ctx, "GET  /api/v1/me", http.MethodGet, "/api/v1/me", nil, &me); err != nil || code != 200 {
		return
	}
	p.csrf = me.CSRF
	if code, err := p.do(ctx, "GET  /api/v1/daily", http.MethodGet, "/api/v1/daily", nil, nil); err != nil || code != 200 {
		return
	}
	for i := 0; i < guesses; i++ {
		if think > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(think):
			}
		}
		guess := commonGuesses[(n+i)%len(commonGuesses)]
		if float64((n*7+i*13)%100)/100 < uniqueShare {
			guess = uniqueGuess()
		}
		key := make([]byte, 12)
		_, _ = rand.Read(key)
		body := map[string]string{"guess": guess, "idempotency_key": hex.EncodeToString(key)}
		if _, err := p.do(ctx, "POST /api/v1/mysteries/today/guesses", http.MethodPost, "/api/v1/mysteries/today/guesses", body, nil); err != nil {
			return
		}
	}
	_, _ = p.do(ctx, "GET  /api/v1/leaderboard", http.MethodGet, "/api/v1/leaderboard", nil, nil)
	_, _ = p.do(ctx, "GET  /api/v1/stats", http.MethodGet, "/api/v1/stats", nil, nil)
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	i := int(float64(len(sorted))*p+0.5) - 1
	if i < 0 {
		i = 0
	}
	if i >= len(sorted) {
		i = len(sorted) - 1
	}
	return sorted[i]
}

func ms(d time.Duration) string { return fmt.Sprintf("%.0f", float64(d.Microseconds())/1000) }

func run() error {
	base := flag.String("url", "http://127.0.0.1:8080", "base URL of the server under test")
	players := flag.Int("players", 300, "number of simulated players")
	concurrency := flag.Int("concurrency", 60, "players active at the same time")
	guesses := flag.Int("guesses", 6, "guesses per player")
	uniqueShare := flag.Float64("unique", 0.5, "share of guesses that are unique (reach the model instead of the verdict cache)")
	think := flag.Duration("think", 0, "pause before each guess, per player")
	timeout := flag.Duration("timeout", 30*time.Second, "per-request timeout")
	allowRemote := flag.Bool("allow-remote", false, "allow a non-loopback target (never use against production)")
	flag.Parse()

	u, err := url.Parse(*base)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid --url %q", *base)
	}
	if ip := net.ParseIP(u.Hostname()); !*allowRemote && u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return errors.New("refusing a non-loopback target without --allow-remote")
	}
	*base = strings.TrimRight(*base, "/")

	resp, err := http.Get(*base + "/readyz")
	if err != nil {
		return fmt.Errorf("server not reachable at %s: %w", *base, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server not ready: /readyz returned %d", resp.StatusCode)
	}

	transport := &http.Transport{MaxIdleConns: *concurrency * 2, MaxIdleConnsPerHost: *concurrency * 2, IdleConnTimeout: 30 * time.Second}
	rec := &recorder{}
	ctx := context.Background()
	sem := make(chan struct{}, *concurrency)
	var wg sync.WaitGroup
	start := time.Now()
	for n := 0; n < *players; n++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(n int) {
			defer wg.Done()
			defer func() { <-sem }()
			jar, _ := cookiejar.New(nil)
			p := &player{base: *base, rec: rec, client: &http.Client{Jar: jar, Transport: transport, Timeout: *timeout}}
			p.play(ctx, *guesses, *uniqueShare, *think, n)
		}(n)
	}
	wg.Wait()
	elapsed := time.Since(start)

	byEndpoint := map[string][]sample{}
	for _, s := range rec.samples {
		byEndpoint[s.endpoint] = append(byEndpoint[s.endpoint], s)
	}
	names := make([]string, 0, len(byEndpoint))
	for k := range byEndpoint {
		names = append(names, k)
	}
	sort.Strings(names)

	fmt.Printf("target %s · %d players · concurrency %d · %d guesses each · %.0f%% unique guesses\n",
		*base, *players, *concurrency, *guesses, *uniqueShare*100)
	fmt.Printf("%d requests in %.1fs = %.0f requests/s\n\n", len(rec.samples), elapsed.Seconds(), float64(len(rec.samples))/elapsed.Seconds())
	fmt.Printf("%-38s %7s %6s %6s %6s %7s %7s %7s %7s\n", "endpoint", "count", "2xx", "429", "5xx", "p50 ms", "p95 ms", "p99 ms", "max ms")
	failures := 0
	for _, name := range names {
		ss := byEndpoint[name]
		var ok, limited, bad int
		durs := make([]time.Duration, 0, len(ss))
		for _, s := range ss {
			durs = append(durs, s.took)
			switch {
			case s.err:
				bad++
			case s.status == http.StatusTooManyRequests:
				limited++
			case s.status < 300:
				ok++
			}
		}
		failures += bad
		sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
		fmt.Printf("%-38s %7d %6d %6d %6d %7s %7s %7s %7s\n", name, len(ss), ok, limited, bad,
			ms(percentile(durs, 0.50)), ms(percentile(durs, 0.95)), ms(percentile(durs, 0.99)), ms(durs[len(durs)-1]))
	}
	if failures > 0 {
		return fmt.Errorf("%d requests failed (5xx or transport error)", failures)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "loadtest:", err)
		os.Exit(1)
	}
}
