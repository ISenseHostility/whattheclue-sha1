// Package httpapi is the HTTP interface of WhatTheClue: the JSON REST API, the
// embedded single-page application and the operational endpoints.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/isensehostility/whattheclue/internal/ai"
	"github.com/isensehostility/whattheclue/internal/config"
	"github.com/isensehostility/whattheclue/internal/evaluator"
	"github.com/isensehostility/whattheclue/internal/game"
	"github.com/isensehostility/whattheclue/internal/gametime"
	"github.com/isensehostility/whattheclue/internal/mail"
	"github.com/isensehostility/whattheclue/internal/ratelimit"
	"github.com/isensehostility/whattheclue/internal/store"
)

// BuildInfo identifies the running build.
type BuildInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Built   string `json:"built"`
}

// Waker lets handlers nudge the background scheduler.
type Waker interface{ Wake() }

// Deps are the collaborators of the server.
type Deps struct {
	Config    *config.Config
	Store     *store.Store
	Game      *game.Service
	Evaluator *evaluator.Evaluator
	AI        *ai.Client
	Calendar  gametime.Calendar
	Mailer    mail.Mailer
	Limiter   *ratelimit.Limiter
	Scheduler Waker
	Logger    *slog.Logger
	Build     BuildInfo
	Web       fs.FS // built frontend; nil serves the API only
}

// Server holds the HTTP handlers.
type Server struct {
	cfg     *config.Config
	st      *store.Store
	game    *game.Service
	eval    *evaluator.Evaluator
	ai      *ai.Client
	cal     gametime.Calendar
	mailer  mail.Mailer
	limiter *ratelimit.Limiter
	sched   Waker
	log     *slog.Logger
	build   BuildInfo
	web     *webApp
	started time.Time
}

// New creates the server.
func New(d Deps) (*Server, error) {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Limiter == nil {
		d.Limiter = ratelimit.New(d.Config.RateLimitEnabled)
	}
	if d.Mailer == nil {
		d.Mailer = mail.Disabled{}
	}
	s := &Server{cfg: d.Config, st: d.Store, game: d.Game, eval: d.Evaluator, ai: d.AI, cal: d.Calendar, mailer: d.Mailer,
		limiter: d.Limiter, sched: d.Scheduler, log: d.Logger, build: d.Build, started: time.Now()}
	if d.Web != nil {
		w, err := newWebApp(d.Web, d.Config)
		if err != nil {
			return nil, err
		}
		s.web = w
	}
	return s, nil
}

// Handler returns the root handler with all middleware applied.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Operational endpoints (no session, no rate limit).
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /readyz", s.handleReady)
	mux.HandleFunc("GET /version", s.handleVersion)
	mux.HandleFunc("GET /robots.txt", s.handleRobots)
	mux.HandleFunc("GET /sitemap.xml", s.handleSitemap)

	api := func(pattern string, h apiHandler, opts ...routeOpt) {
		mux.Handle(pattern, s.api(h, opts...))
	}

	// Public API.
	api("GET /api/v1/config", s.handleConfig, noSession())
	api("GET /api/v1/me", s.handleMe, createSession())
	api("GET /api/v1/daily", s.handleGetGame)
	api("GET /api/v1/mysteries/{ref}", s.handleGetGame)
	api("POST /api/v1/mysteries/{ref}/guesses", s.handleGuess)
	api("POST /api/v1/mysteries/{ref}/give-up", s.handleGiveUp)
	api("POST /api/v1/mysteries/{ref}/reset", s.handleResetTutorial)
	api("GET /api/v1/archive", s.handleArchive)
	api("GET /api/v1/leaderboard", s.handleLeaderboard)
	api("PUT /api/v1/leaderboard/alias", s.handleAlias)
	api("GET /api/v1/stats", s.handleStats)

	// Accounts.
	api("POST /api/v1/auth/register", s.handleRegister, authLimited())
	api("POST /api/v1/auth/login", s.handleLogin, authLimited())
	api("POST /api/v1/auth/logout", s.handleLogout)
	api("POST /api/v1/auth/password", s.handleChangePassword, authLimited())
	api("POST /api/v1/auth/password-reset/request", s.handleResetRequest, authLimited())
	api("POST /api/v1/auth/password-reset/confirm", s.handleResetConfirm, authLimited())
	api("POST /api/v1/auth/verify-email", s.handleVerifyEmail, authLimited())
	api("POST /api/v1/auth/verify-email/resend", s.handleResendVerification, authLimited())
	api("DELETE /api/v1/account", s.handleDeleteAccount, authLimited())

	// Administration. Every route checks the admin role on the server.
	api("GET /api/v1/admin/overview", s.adminOverview, admin())
	api("GET /api/v1/admin/mysteries", s.adminListMysteries, admin())
	api("POST /api/v1/admin/mysteries", s.adminCreateMystery, admin(), bodyLimit(64<<10))
	api("GET /api/v1/admin/mysteries/{id}", s.adminGetMystery, admin())
	api("PUT /api/v1/admin/mysteries/{id}", s.adminUpdateMystery, admin(), bodyLimit(64<<10))
	api("POST /api/v1/admin/mysteries/{id}/approve", s.adminApprove, admin())
	api("POST /api/v1/admin/mysteries/{id}/reject", s.adminReject, admin())
	api("POST /api/v1/admin/mysteries/{id}/revise", s.adminRevise, admin())
	api("POST /api/v1/admin/mysteries/{id}/schedule", s.adminSchedule, admin())
	api("DELETE /api/v1/admin/mysteries/{id}/schedule", s.adminUnschedule, admin())
	api("POST /api/v1/admin/mysteries/{id}/test-guess", s.adminTestGuess, admin())
	api("POST /api/v1/admin/generate", s.adminGenerate, admin())
	api("GET /api/v1/admin/jobs", s.adminJobs, admin())
	api("POST /api/v1/admin/jobs/{id}/retry", s.adminRetryJob, admin())
	api("POST /api/v1/admin/jobs/{id}/cancel", s.adminCancelJob, admin())
	api("GET /api/v1/admin/ai-usage", s.adminUsage, admin())
	api("GET /api/v1/admin/schedule", s.adminScheduleView, admin())
	api("GET /api/v1/admin/audit", s.adminAudit, admin())

	// Unknown API paths get a JSON 404 instead of the SPA.
	mux.Handle("/api/", s.api(func(*http.Request, *reqCtx) (any, error) { return nil, errNotFound }, noSession()))

	// Everything else is the web application.
	mux.HandleFunc("/", s.handleWeb)

	var h http.Handler = mux
	h = s.securityHeaders(h)
	h = s.accessLog(h)
	h = s.realIP(h)
	h = s.requestID(h)
	h = s.recoverer(h)
	return h
}

// ---------------------------------------------------------------------------
// Errors and JSON helpers
// ---------------------------------------------------------------------------

// apiError is an error with a stable machine-readable code and a message that
// is safe to show to users.
type apiError struct {
	Status  int
	Code    string
	Message string
	Retry   time.Duration
	Fields  map[string]string
}

func (e *apiError) Error() string { return e.Code + ": " + e.Message }

func newErr(status int, code, msg string) *apiError {
	return &apiError{Status: status, Code: code, Message: msg}
}

var (
	errNotFound     = newErr(http.StatusNotFound, "not_found", "Not found.")
	errBadRequest   = newErr(http.StatusBadRequest, "bad_request", "The request could not be understood.")
	errNoSession    = newErr(http.StatusUnauthorized, "no_session", "Your session has expired. Please reload the page.")
	errCSRF         = newErr(http.StatusForbidden, "csrf", "Your session could not be verified. Please reload the page and try again.")
	errForbidden    = newErr(http.StatusForbidden, "forbidden", "You are not allowed to do that.")
	errLoginNeeded  = newErr(http.StatusUnauthorized, "login_required", "Please sign in first.")
	errNoMystery    = newErr(http.StatusNotFound, "no_mystery", "There is no mystery here.")
	errUnavailable  = newErr(http.StatusServiceUnavailable, "unavailable", "The service is temporarily unavailable. Please try again in a moment.")
	errTooLarge     = newErr(http.StatusRequestEntityTooLarge, "too_large", "The request is too large.")
	errUnsupported  = newErr(http.StatusUnsupportedMediaType, "unsupported_media_type", "Requests must be sent as application/json.")
	errEmailOff     = newErr(http.StatusServiceUnavailable, "email_unavailable", "Email is not configured on this server, so this feature is unavailable.")
	errRegistration = newErr(http.StatusForbidden, "registration_disabled", "Registration is currently closed.")
)

func tooMany(wait time.Duration, msg string) *apiError {
	if msg == "" {
		msg = "You're going a little fast. Please wait a moment and try again."
	}
	return &apiError{Status: http.StatusTooManyRequests, Code: "rate_limited", Message: msg, Retry: wait}
}

func invalid(code, msg string) *apiError { return newErr(http.StatusUnprocessableEntity, code, msg) }

type errorBody struct {
	Error struct {
		Code       string            `json:"code"`
		Message    string            `json:"message"`
		RequestID  string            `json:"request_id,omitempty"`
		RetryAfter int               `json:"retry_after,omitempty"`
		Fields     map[string]string `json:"fields,omitempty"`
	} `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}

func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apiError
	if !errors.As(err, &ae) {
		ae = s.translate(r, err)
	}
	var body errorBody
	body.Error.Code, body.Error.Message, body.Error.Fields = ae.Code, ae.Message, ae.Fields
	body.Error.RequestID = requestIDFrom(r.Context())
	if ae.Retry > 0 {
		secs := int(ae.Retry.Seconds()) + 1
		body.Error.RetryAfter = secs
		w.Header().Set("Retry-After", fmt.Sprint(secs))
	}
	writeJSON(w, ae.Status, body)
}

// translate maps domain errors to API errors. Anything unexpected becomes a
// generic 500; details go to the log, never to the client.
func (s *Server) translate(r *http.Request, err error) *apiError {
	var evalErr *game.EvaluationError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return errNotFound
	case errors.Is(err, game.ErrNoMystery):
		return errNoMystery
	case errors.Is(err, game.ErrCompleted):
		return newErr(http.StatusConflict, "already_completed", "You've already finished this mystery.")
	case errors.Is(err, game.ErrEmptyGuess):
		return invalid("empty_guess", "Type a guess first.")
	case errors.Is(err, game.ErrGuessTooShort):
		return invalid("guess_too_short", "That guess is too short to mean anything. Describe what you think happened.")
	case errors.Is(err, game.ErrGuessTooLong):
		return invalid("guess_too_long", fmt.Sprintf("Guesses can be at most %d characters.", s.cfg.MaxGuessLength))
	case errors.Is(err, game.ErrDuplicateGuess):
		return newErr(http.StatusConflict, "duplicate_guess", "You've already tried that exact guess. It didn't cost you a point.")
	case errors.Is(err, game.ErrBadKey):
		return errBadRequest
	case errors.Is(err, game.ErrInvalidAlias):
		return invalid("invalid_alias", "Names are 3–24 characters (letters, numbers, spaces, dots, dashes) and must not look official or belong to a registered player.")
	case errors.Is(err, game.ErrNotAllowed):
		return errForbidden
	case errors.As(err, &evalErr):
		// The guess was not accepted and no point was charged.
		msg := "The referee couldn't judge your guess just now. It didn't cost you a point — please try again."
		code := "evaluation_unavailable"
		if evalErr.Kind == ai.KindBudget {
			msg = "The referee is resting for today. Your guess didn't cost you a point — please come back later."
			code = "evaluation_paused"
		}
		s.log.Warn("guess evaluation failed", "request_id", requestIDFrom(r.Context()), "kind", evalErr.Kind)
		return newErr(http.StatusServiceUnavailable, code, msg)
	case errors.Is(err, context.Canceled):
		return newErr(499, "cancelled", "Request cancelled.")
	case errors.Is(err, context.DeadlineExceeded):
		return errUnavailable
	}
	s.log.Error("internal error", "request_id", requestIDFrom(r.Context()), "method", r.Method, "route", r.Pattern, "error", err.Error())
	return newErr(http.StatusInternalServerError, "internal", "Something went wrong on our side. Please try again.")
}

// decode reads a JSON request body strictly.
func decode(r *http.Request, v any) error {
	ct := r.Header.Get("Content-Type")
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	if !strings.EqualFold(strings.TrimSpace(ct), "application/json") {
		return errUnsupported
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return errTooLarge
		}
		return errBadRequest
	}
	if _, err := dec.Token(); err != io.EOF {
		return errBadRequest
	}
	return nil
}

// ---------------------------------------------------------------------------
// Operational endpoints
// ---------------------------------------------------------------------------

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var one int
	if err := s.st.Pool.QueryRow(ctx, `SELECT 1 FROM app_meta LIMIT 1`).Scan(&one); err != nil && !errors.Is(store.NotFound(err), store.ErrNotFound) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable", "reason": "database"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name": s.cfg.AppName, "version": s.build.Version, "commit": s.build.Commit, "built": s.build.Built,
		"environment": s.cfg.Env, "uptime_seconds": int(time.Since(s.started).Seconds()),
	})
}
