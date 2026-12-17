// Command whattheclue runs the WhatTheClue server and its maintenance tasks.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	// Embed the time zone database so the game calendar works in minimal images.
	_ "time/tzdata"

	"github.com/isensehostility/whattheclue/internal/app"
	"github.com/isensehostility/whattheclue/internal/bench"
	"github.com/isensehostility/whattheclue/internal/config"
	"github.com/isensehostility/whattheclue/internal/db"
	"github.com/isensehostility/whattheclue/internal/gametime"
	"github.com/isensehostility/whattheclue/internal/httpapi"
	"github.com/isensehostility/whattheclue/internal/mail/smtpsink"
	"github.com/isensehostility/whattheclue/internal/store"
	"github.com/isensehostility/whattheclue/internal/webui"
)

// Set at build time with -ldflags "-X main.version=… -X main.commit=… -X main.built=…".
var (
	version = "dev"
	commit  = "unknown"
	built   = "unknown"
)

const usage = `WhatTheClue — one mystery, every day.

Usage: whattheclue <command> [options]

Commands:
  serve                     run the web server and background jobs (default)
  migrate [up|status]       apply or list database migrations
  seed [--file path.json]   insert the tutorial and seed mysteries
  admin create --username U --email E   create an administrator (password from ADMIN_PASSWORD or stdin)
  admin promote --username U            give an existing account the administrator role
  admin demote --username U             remove the administrator role
  bench [options]           measure guess-evaluation accuracy on the labelled dataset
  healthcheck               probe the local server (used by the container health check)
  smtp-sink [--smtp addr] [--http addr]   development mail catcher: accepts mail, delivers nothing
  version                   print build information

Configuration comes from environment variables; see .env.example.
`

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "migrate":
		err = migrate(args)
	case "seed":
		err = seedCmd(args)
	case "admin":
		err = adminCmd(args)
	case "bench":
		err = benchCmd(args)
	case "healthcheck":
		err = healthcheck()
	case "smtp-sink":
		err = smtpSink(args)
	case "version", "--version", "-v":
		fmt.Printf("whattheclue %s (commit %s, built %s)\n", version, commit, built)
	case "help", "--help", "-h":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func newLogger(cfg *config.Config) *slog.Logger {
	level := slog.LevelInfo
	switch cfg.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	var h slog.Handler = slog.NewJSONHandler(os.Stdout, opts)
	if cfg.Env == config.EnvDevelopment && os.Getenv("APP_LOG_FORMAT") != "json" {
		h = slog.NewTextHandler(os.Stdout, opts)
	}
	return slog.New(h).With("app", "whattheclue", "env", cfg.Env)
}

// setup loads the configuration and connects to the database.
func setup(ctx context.Context) (*config.Config, *store.Store, *slog.Logger, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, nil, err
	}
	log := newLogger(cfg)
	slog.SetDefault(log)
	pool, err := db.Connect(ctx, cfg.DatabaseURL, cfg.DBMaxConns, 60*time.Second)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("connect to the database: %w", err)
	}
	return cfg, store.New(pool), log, nil
}

func serve() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg, st, log, err := setup(ctx)
	if err != nil {
		return err
	}
	defer st.Pool.Close()

	a, err := app.New(cfg, app.Options{Store: st, Logger: log, Web: webui.FS(),
		Build: httpapi.BuildInfo{Version: version, Commit: commit, Built: built}})
	if err != nil {
		return err
	}
	defer a.Close()
	if !webui.Built() {
		log.Warn("no frontend build is embedded in this binary; only the API is served")
	}
	if err := a.Startup(ctx); err != nil {
		return err
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())
	bgDone := make(chan struct{})
	go func() {
		defer close(bgDone)
		a.Scheduler.Run(bgCtx)
	}()

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           a.Handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// Guess evaluation holds the response open while the model answers.
		WriteTimeout:   cfg.EvaluationTimeout + 30*time.Second,
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 32 << 10,
		ErrorLog:       slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("server listening", "port", cfg.Port, "version", version, "commit", commit, "public_url", cfg.PublicBase(),
			"timezone", cfg.Timezone.String(), "ai_provider", cfg.AIProvider, "generation_model", cfg.Generation.Model,
			"evaluation_model", cfg.Evaluation.Model)
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		bgCancel()
		return err
	case <-ctx.Done():
	}
	// Graceful shutdown: stop accepting requests, let running ones finish,
	// then stop background work (running generation jobs are released).
	log.Info("shutdown signal received; draining")
	shutCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownGrace)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		log.Warn("http shutdown incomplete", "error", err)
	}
	bgCancel()
	select {
	case <-bgDone:
	case <-shutCtx.Done():
		log.Warn("background work did not stop in time")
	}
	log.Info("shutdown complete")
	return nil
}

func migrate(args []string) error {
	ctx := context.Background()
	_, st, log, err := setup(ctx)
	if err != nil {
		return err
	}
	defer st.Pool.Close()
	sub := "up"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "up":
		return db.Migrate(ctx, st.Pool, log)
	case "status":
		pending, err := db.PendingMigrations(ctx, st.Pool)
		if err != nil {
			return err
		}
		if pending {
			fmt.Println("There are pending migrations. Run: whattheclue migrate up")
		} else {
			fmt.Println("The database schema is up to date.")
		}
		return nil
	}
	return fmt.Errorf("unknown migrate command %q (use up or status)", sub)
}

func seedCmd(args []string) error {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	file := fs.String("file", "", "JSON file with mysteries to insert (in addition to the built-in set)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	cfg, st, log, err := setup(ctx)
	if err != nil {
		return err
	}
	defer st.Pool.Close()
	// Running the command is an explicit request, so the built-in set is loaded
	// regardless of SEED_MYSTERIES.
	cfg.SeedMysteries = true
	if *file != "" {
		cfg.SeedFile = *file
	}
	a, err := app.New(cfg, app.Options{Store: st, Logger: log})
	if err != nil {
		return err
	}
	defer a.Close()
	if err := db.Migrate(ctx, st.Pool, log); err != nil {
		return err
	}
	if err := a.Seed(ctx); err != nil {
		return err
	}
	return a.Scheduler.AssignDates(ctx)
}

func readPassword() (string, error) {
	if pw := os.Getenv("ADMIN_PASSWORD"); pw != "" {
		return pw, nil
	}
	if path := os.Getenv("ADMIN_PASSWORD_FILE"); path != "" {
		b, err := os.ReadFile(path) //nolint:gosec // the operator chooses this path (a Docker secret)
		if err != nil {
			return "", err
		}
		return strings.TrimRight(string(b), "\r\n"), nil
	}
	fmt.Fprint(os.Stderr, "Password (input is read from stdin): ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func adminCmd(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: whattheclue admin <create|promote|demote> --username U [--email E]")
	}
	sub := args[0]
	fs := flag.NewFlagSet("admin "+sub, flag.ContinueOnError)
	username := fs.String("username", "", "account username")
	email := fs.String("email", "", "email address (create only)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *username == "" {
		return errors.New("--username is required")
	}
	ctx := context.Background()
	cfg, st, log, err := setup(ctx)
	if err != nil {
		return err
	}
	defer st.Pool.Close()
	if err := db.Migrate(ctx, st.Pool, log); err != nil {
		return err
	}
	cal := gametime.Calendar{Clock: gametime.SystemClock{}, Loc: cfg.Timezone}
	switch sub {
	case "create":
		if *email == "" {
			return errors.New("--email is required")
		}
		pw, err := readPassword()
		if err != nil {
			return err
		}
		u, created, err := app.CreateAdmin(ctx, st, cal, *username, *email, pw)
		if err != nil {
			return err
		}
		if !created {
			return fmt.Errorf("an account named %q already exists (role: %s); use 'admin promote' to change its role", u.Username, u.Role)
		}
		fmt.Printf("Administrator %q created.\n", u.Username)
	case "promote", "demote":
		u, err := st.GetUserByLogin(ctx, *username)
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("no account named %q", *username)
		}
		if err != nil {
			return err
		}
		role := "admin"
		if sub == "demote" {
			role = "user"
			if n, err := st.CountAdmins(ctx); err != nil {
				return err
			} else if n <= 1 && u.Role == "admin" {
				return errors.New("refusing to demote the last administrator")
			}
		}
		if err := st.SetUserRole(ctx, u.ID, role); err != nil {
			return err
		}
		// Role changes take effect immediately: existing sessions are ended.
		if err := st.DeleteUserSessions(ctx, u.ID, nil); err != nil {
			return err
		}
		_ = st.InsertAudit(ctx, nil, "cli", "user."+sub, "user", u.ID, map[string]any{"username": u.Username})
		fmt.Printf("Account %q now has the role %q.\n", u.Username, role)
	default:
		return fmt.Errorf("unknown admin command %q", sub)
	}
	return nil
}

func healthcheck() error {
	port := os.Getenv("APP_PORT")
	if port == "" {
		port = "8080"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort("127.0.0.1", port) + "/readyz") //nolint:gosec // always loopback
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server is not ready (HTTP %d)", resp.StatusCode)
	}
	return nil
}

func benchCmd(args []string) error {
	return bench.Main(args, os.Stdout)
}

// smtpSink runs the development mail catcher. It refuses to start in
// production so it can never stand in for a real relay there.
func smtpSink(args []string) error {
	fs := flag.NewFlagSet("smtp-sink", flag.ContinueOnError)
	smtpAddr := fs.String("smtp", "127.0.0.1:1025", "address to accept SMTP on")
	httpAddr := fs.String("http", "127.0.0.1:8025", "address of the HTTP API that lists received mail")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.EqualFold(os.Getenv("APP_ENV"), config.EnvProduction) {
		return errors.New("smtp-sink is a development tool and does not run with APP_ENV=production")
	}
	sink := smtpsink.New()
	addr, err := sink.Listen(*smtpAddr)
	if err != nil {
		return err
	}
	defer sink.Close()
	srv := &http.Server{Addr: *httpAddr, Handler: sink.Handler(), ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()
	fmt.Printf("smtp-sink: SMTP on %s, messages at http://%s/messages (nothing is delivered)\n", addr, *httpAddr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
