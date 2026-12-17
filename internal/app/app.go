// Package app wires the application together. The same wiring is used by the
// server binary and by integration tests.
package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/isensehostility/whattheclue/internal/ai"
	"github.com/isensehostility/whattheclue/internal/ai/fakeanthropic"
	"github.com/isensehostility/whattheclue/internal/auth"
	"github.com/isensehostility/whattheclue/internal/config"
	"github.com/isensehostility/whattheclue/internal/db"
	"github.com/isensehostility/whattheclue/internal/evaluator"
	"github.com/isensehostility/whattheclue/internal/game"
	"github.com/isensehostility/whattheclue/internal/gametime"
	"github.com/isensehostility/whattheclue/internal/generator"
	"github.com/isensehostility/whattheclue/internal/httpapi"
	"github.com/isensehostility/whattheclue/internal/mail"
	"github.com/isensehostility/whattheclue/internal/ratelimit"
	"github.com/isensehostility/whattheclue/internal/scheduler"
	"github.com/isensehostility/whattheclue/internal/seed"
	"github.com/isensehostility/whattheclue/internal/store"
)

// Options customises New. Zero values select production behaviour.
type Options struct {
	Store  *store.Store   // required
	Clock  gametime.Clock // defaults to the system clock
	Mailer mail.Mailer    // defaults to SMTP from the configuration
	Logger *slog.Logger
	Build  httpapi.BuildInfo
	Web    fs.FS
}

// App is the assembled application.
type App struct {
	Config    *config.Config
	Store     *store.Store
	Calendar  gametime.Calendar
	AI        *ai.Client
	Evaluator *evaluator.Evaluator
	Pipeline  *generator.Pipeline
	Game      *game.Service
	Scheduler *scheduler.Scheduler
	Limiter   *ratelimit.Limiter
	Mailer    mail.Mailer
	Server    *httpapi.Server
	Handler   http.Handler
	// Mock is the in-process mock Anthropic API; nil with the real provider.
	Mock *fakeanthropic.Server
	log  *slog.Logger
}

// New builds the application. It does not touch the database.
func New(cfg *config.Config, opt Options) (*App, error) {
	if opt.Store == nil {
		return nil, errors.New("app: a store is required")
	}
	log := opt.Logger
	if log == nil {
		log = slog.Default()
	}
	clock := opt.Clock
	if clock == nil {
		clock = gametime.SystemClock{}
	}
	a := &App{Config: cfg, Store: opt.Store, Calendar: gametime.Calendar{Clock: clock, Loc: cfg.Timezone}, log: log}

	// AI provider. The mock is an HTTP imitation of the Messages API reached
	// through the same SDK client; configuration validation already guarantees
	// that it cannot be selected in production.
	baseURL, apiKey := cfg.AnthropicBaseURL, cfg.AnthropicAPIKey
	switch cfg.AIProvider {
	case config.ProviderMock:
		if cfg.IsProduction() {
			return nil, errors.New("the mock AI provider must never run in production")
		}
		a.Mock = fakeanthropic.New()
		a.Mock.Latency = cfg.MockLatency
		url, err := a.Mock.Start()
		if err != nil {
			return nil, fmt.Errorf("start mock AI provider: %w", err)
		}
		baseURL, apiKey = url, "mock-key-not-a-secret" //nolint:gosec // placeholder for the in-process simulator
		log.Warn("using the MOCK AI provider: guesses and generated mysteries are not produced by Claude", "environment", cfg.Env)
	case config.ProviderAnthropic:
	default:
		return nil, fmt.Errorf("unsupported AI provider %q", cfg.AIProvider)
	}
	client, err := ai.NewClient(ai.Options{Config: cfg, BaseURL: baseURL, APIKey: apiKey, Provider: cfg.AIProvider,
		Recorder: opt.Store, Calendar: a.Calendar, Logger: log})
	if err != nil {
		a.Close()
		return nil, err
	}
	a.AI = client
	a.Evaluator = evaluator.New(client, cfg, opt.Store, log)
	a.Pipeline = generator.NewPipeline(client, cfg, opt.Store, log)
	a.Game = game.New(opt.Store, a.Evaluator, a.Calendar, cfg, log)
	a.Scheduler = scheduler.New(opt.Store, cfg, a.Calendar, a.Pipeline, client, log)
	a.Scheduler.OnContentChange = a.Game.InvalidateCache
	a.Limiter = ratelimit.New(cfg.RateLimitEnabled)

	a.Mailer = opt.Mailer
	if a.Mailer == nil {
		m, err := mail.New(cfg)
		if err != nil {
			a.Close()
			return nil, err
		}
		a.Mailer = m
	}
	srv, err := httpapi.New(httpapi.Deps{Config: cfg, Store: opt.Store, Game: a.Game, Evaluator: a.Evaluator, AI: client,
		Calendar: a.Calendar, Mailer: a.Mailer, Limiter: a.Limiter, Scheduler: a.Scheduler, Logger: log, Build: opt.Build, Web: opt.Web})
	if err != nil {
		a.Close()
		return nil, err
	}
	a.Server, a.Handler = srv, srv.Handler()
	return a, nil
}

// Close releases resources owned by the app (not the store).
func (a *App) Close() {
	if a.Mock != nil {
		a.Mock.Close()
	}
}

// Startup prepares the database: migrations, seed data, the optional first
// administrator, and one scheduler round so today's mystery is in place before
// the first request is served.
func (a *App) Startup(ctx context.Context) error {
	if err := db.Migrate(ctx, a.Store.Pool, a.log); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if err := a.Seed(ctx); err != nil {
		return err
	}
	if err := a.BootstrapAdmin(ctx); err != nil {
		return err
	}
	if err := a.Scheduler.Tick(ctx); err != nil {
		// Not fatal: the periodic loop retries, and the site can still serve.
		a.log.Error("initial scheduler round failed", "error", err)
	}
	return nil
}

// Seed inserts the tutorial and, when enabled, the seed mysteries.
func (a *App) Seed(ctx context.Context) error {
	list, err := seed.Embedded()
	if err != nil {
		return err
	}
	// The tutorial ships with the application; the embedded daily mysteries are
	// only loaded where SEED_MYSTERIES allows it (never by default in production).
	if _, err := seed.Apply(ctx, a.Store, list, seed.Options{Tutorial: true, Daily: a.Config.SeedMysteries}, a.Calendar.Now(), a.log); err != nil {
		return err
	}
	if a.Config.SeedFile != "" {
		extra, err := seed.File(a.Config.SeedFile)
		if err != nil {
			return err
		}
		if _, err := seed.Apply(ctx, a.Store, extra, seed.Options{Daily: true}, a.Calendar.Now(), a.log); err != nil {
			return err
		}
	}
	return nil
}

// BootstrapAdmin creates the first administrator from ADMIN_BOOTSTRAP_* when
// that account does not exist yet. There are no default credentials.
func (a *App) BootstrapAdmin(ctx context.Context) error {
	cfg := a.Config
	if cfg.AdminBootstrapUsername == "" {
		return nil
	}
	_, created, err := CreateAdmin(ctx, a.Store, a.Calendar, cfg.AdminBootstrapUsername, cfg.AdminBootstrapEmail, cfg.AdminBootstrapPassword)
	if err != nil {
		return fmt.Errorf("bootstrap administrator: %w", err)
	}
	if created {
		a.log.Info("administrator account created from ADMIN_BOOTSTRAP_* settings; remove those settings now", "username", cfg.AdminBootstrapUsername)
	}
	return nil
}

// CreateAdmin creates an administrator account, or promotes nothing and
// returns created=false when the username already exists.
func CreateAdmin(ctx context.Context, st *store.Store, cal gametime.Calendar, username, email, password string) (*store.User, bool, error) {
	if err := auth.ValidateUsername(username, true); err != nil {
		return nil, false, err
	}
	email, err := auth.NormalizeEmail(email)
	if err != nil {
		return nil, false, err
	}
	if err := auth.ValidatePassword(password, username, email); err != nil {
		return nil, false, err
	}
	if u, err := st.GetUserByLogin(ctx, username); err == nil {
		return u, false, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, false, err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return nil, false, err
	}
	var user *store.User
	err = st.Tx(ctx, func(q *store.Queries) error {
		p, err := q.CreateGuestPlayer(ctx, "")
		if err != nil {
			return err
		}
		user, err = q.CreateUser(ctx, p.ID, username, email, hash, "admin", true, cal.Now())
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return user, true, nil
}
