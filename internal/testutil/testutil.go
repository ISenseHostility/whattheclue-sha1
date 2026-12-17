// Package testutil holds helpers shared by tests: a test configuration, an
// in-memory usage recorder and per-test PostgreSQL databases.
package testutil

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/isensehostility/whattheclue/internal/ai/fakeanthropic"
	"github.com/isensehostility/whattheclue/internal/config"
	"github.com/isensehostility/whattheclue/internal/db"
	"github.com/isensehostility/whattheclue/internal/gametime"
	"github.com/isensehostility/whattheclue/internal/store"
)

// Config returns a valid test configuration, optionally with overrides
// ("KEY=value").
func Config(t testing.TB, overrides ...string) *config.Config {
	t.Helper()
	env := map[string]string{
		"APP_ENV":                       "test",
		"AI_PROVIDER":                   "mock",
		"DATABASE_URL":                  "postgres://unused/unused",
		"RATE_LIMIT_ENABLED":            "false",
		"SEED_MYSTERIES":                "false",
		"SESSION_COOKIE_SECURE":         "false",
		"AI_EVALUATION_TIMEOUT_SECONDS": "5",
		"AI_GENERATION_TIMEOUT_SECONDS": "10",
	}
	for _, o := range overrides {
		k, v, ok := strings.Cut(o, "=")
		if !ok {
			t.Fatalf("bad override %q", o)
		}
		env[k] = v
	}
	cfg, err := config.LoadFrom(func(k string) string { return env[k] }, os.ReadFile)
	if err != nil {
		t.Fatalf("test config: %v", err)
	}
	return cfg
}

// Logger returns a logger that discards output.
func Logger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// Recorder is an in-memory ai.Recorder.
type Recorder struct {
	mu      sync.Mutex
	Records []store.UsageRecord
	// ExtraSpend is added to the spend reported for every date.
	ExtraSpend, ExtraGeneration float64
}

// InsertUsage stores a usage row.
func (r *Recorder) InsertUsage(_ context.Context, u store.UsageRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Records = append(r.Records, u)
	return nil
}

// SpendOn sums recorded cost.
func (r *Recorder) SpendOn(_ context.Context, _ gametime.Date) (float64, float64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	total, gen := r.ExtraSpend, r.ExtraGeneration
	for _, u := range r.Records {
		total += u.CostUSD
		if !strings.HasPrefix(u.Purpose, "evaluation") {
			gen += u.CostUSD
		}
	}
	return total, gen, nil
}

// All returns a copy of the recorded rows.
func (r *Recorder) All() []store.UsageRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]store.UsageRecord(nil), r.Records...)
}

// Fake starts a mock Anthropic server for the test.
func Fake(t testing.TB) (*fakeanthropic.Server, string) {
	t.Helper()
	s := fakeanthropic.New()
	url, err := s.Start()
	if err != nil {
		t.Fatalf("start fake anthropic: %v", err)
	}
	t.Cleanup(s.Close)
	return s, url
}

// Calendar returns a calendar on a fake clock in Europe/Amsterdam.
func Calendar(t testing.TB, now string) (gametime.Calendar, *gametime.FakeClock) {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Fatal(err)
	}
	ts, err := time.ParseInLocation("2006-01-02 15:04", now, loc)
	if err != nil {
		t.Fatal(err)
	}
	clock := gametime.NewFakeClock(ts)
	return gametime.Calendar{Clock: clock, Loc: loc}, clock
}

var dbSeq atomic.Int64

// AdminURL is the connection string of a PostgreSQL server on which tests may
// create databases. Override with TEST_DATABASE_URL.
func AdminURL() string {
	if v := os.Getenv("TEST_DATABASE_URL"); v != "" {
		return v
	}
	return "postgres://wtc:wtc@127.0.0.1:5432/postgres?sslmode=disable"
}

var (
	templateOnce sync.Once
	templateErr  error
	templateName string
)

// buildTemplate migrates one template database per test binary; each test then
// gets a cheap copy of it.
func buildTemplate() {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, AdminURL())
	if err != nil {
		templateErr = err
		return
	}
	defer admin.Close(ctx)
	templateName = fmt.Sprintf("wtc_tpl_%d_%d", os.Getpid(), time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+templateName); err != nil {
		templateErr = err
		return
	}
	pool, err := pgxpool.New(ctx, replaceDB(AdminURL(), templateName))
	if err != nil {
		templateErr = err
		return
	}
	defer pool.Close()
	templateErr = db.Migrate(ctx, pool, Logger())
}

func replaceDB(url, name string) string {
	base, query, _ := strings.Cut(url, "?")
	i := strings.LastIndex(base, "/")
	out := base[:i+1] + name
	if query != "" {
		out += "?" + query
	}
	return out
}

// DB returns a store backed by a fresh, migrated database that is dropped
// when the test ends. The test is skipped when no PostgreSQL is reachable,
// unless REQUIRE_DB=1.
func DB(t testing.TB) *store.Store {
	t.Helper()
	templateOnce.Do(buildTemplate)
	if templateErr != nil {
		if os.Getenv("REQUIRE_DB") == "1" {
			t.Fatalf("PostgreSQL is required for this test: %v", templateErr)
		}
		t.Skipf("PostgreSQL not available: %v", templateErr)
	}
	ctx := context.Background()
	name := fmt.Sprintf("wtc_t_%d_%d", os.Getpid(), dbSeq.Add(1))
	admin, err := pgx.Connect(ctx, AdminURL())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, fmt.Sprintf("CREATE DATABASE %s TEMPLATE %s", name, templateName)); err != nil {
		admin.Close(ctx)
		t.Fatal(err)
	}
	admin.Close(ctx)
	pool, err := pgxpool.New(ctx, replaceDB(AdminURL(), name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		c, err := pgx.Connect(context.Background(), AdminURL())
		if err != nil {
			return
		}
		defer c.Close(context.Background())
		_, _ = c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	return store.New(pool)
}

// DropTemplate removes the template database; call it from TestMain.
func DropTemplate() {
	if templateName == "" {
		return
	}
	ctx := context.Background()
	c, err := pgx.Connect(ctx, AdminURL())
	if err != nil {
		return
	}
	defer c.Close(ctx)
	_, _ = c.Exec(ctx, "DROP DATABASE IF EXISTS "+templateName+" WITH (FORCE)")
}
