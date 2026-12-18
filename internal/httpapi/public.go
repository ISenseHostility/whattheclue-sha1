package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/isensehostility/whattheclue/internal/game"
	"github.com/isensehostility/whattheclue/internal/gametime"
	"github.com/isensehostility/whattheclue/internal/store"
)

// handleConfig returns public, non-secret runtime configuration.
func (s *Server) handleConfig(*http.Request, *reqCtx) (any, error) {
	return map[string]any{
		"app_name":                    s.cfg.AppName,
		"environment":                 s.cfg.Env,
		"public_url":                  s.cfg.PublicBase(),
		"timezone":                    s.cfg.Timezone.String(),
		"locale":                      s.cfg.Locale,
		"registration_enabled":        s.cfg.RegistrationEnabled,
		"guest_leaderboard_enabled":   s.cfg.GuestLeaderboardEnabled,
		"email_enabled":               s.mailer.Enabled(),
		"email_verification_required": s.cfg.EmailVerificationRequired,
		"max_guess_length":            s.cfg.MaxGuessLength,
		"mock_ai":                     s.cfg.AIProvider == "mock",
		"version":                     s.build.Version,
	}, nil
}

type meResponse struct {
	Guest         bool    `json:"guest"`
	Username      *string `json:"username"`
	Email         *string `json:"email"`
	EmailVerified bool    `json:"email_verified"`
	Admin         bool    `json:"admin"`
	GuestAlias    *string `json:"guest_alias"`
	CSRFToken     string  `json:"csrf_token"`
	MemberSince   *string `json:"member_since"`
}

func (s *Server) me(c *reqCtx) *meResponse {
	out := &meResponse{Guest: true, CSRFToken: s.csrf(c.token)}
	if c.session == nil {
		return out
	}
	out.GuestAlias = c.session.GuestAlias
	if u := c.session.User; u != nil {
		since := u.CreatedAt.UTC().Format(time.DateOnly)
		out.Guest, out.Username, out.Email, out.GuestAlias, out.MemberSince = false, &u.Username, &u.Email, nil, &since
		out.EmailVerified = u.EmailVerifiedAt != nil
		out.Admin = u.Role == "admin"
	}
	return out
}

func (s *Server) handleMe(_ *http.Request, c *reqCtx) (any, error) { return s.me(c), nil }

// target parses the {ref} path value: "today", "tutorial" or a puzzle number.
func target(r *http.Request) (game.Target, error) {
	ref := r.PathValue("ref")
	switch ref {
	case "", "today":
		return game.Target{}, nil
	case "tutorial":
		return game.Target{Tutorial: true}, nil
	}
	n, err := strconv.Atoi(ref)
	if err != nil || n < 1 || n > 1_000_000 || len(ref) > 7 {
		return game.Target{}, errNoMystery
	}
	return game.Target{Number: n}, nil
}

func (s *Server) handleGetGame(r *http.Request, c *reqCtx) (any, error) {
	t, err := target(r)
	if err != nil {
		return nil, err
	}
	return s.game.GetState(r.Context(), c.actor, t)
}

func (s *Server) handleGuess(r *http.Request, c *reqCtx) (any, error) {
	t, err := target(r)
	if err != nil {
		return nil, err
	}
	var in struct {
		Guess string `json:"guess"`
		Key   string `json:"idempotency_key"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if !game.ValidKey(in.Key) {
		return nil, errBadRequest
	}
	// Invalid input is rejected before it counts against any limit.
	if _, err := s.game.CleanGuess(in.Guess); err != nil {
		return nil, err
	}
	// Three independent limits: per player, per network address and for the
	// whole installation (a ceiling on AI spend per minute).
	if ok, wait := s.limiter.Allow("guess:player:"+c.actor.PlayerID, s.cfg.GuessPerPlayerPerMin, time.Minute); !ok {
		return nil, tooMany(wait, "Slow down, detective. Take a moment to think, then guess again.")
	}
	if ok, wait := s.limiter.Allow("guess:ip:"+c.ip, s.cfg.GuessPerIPPerMin, time.Minute); !ok {
		return nil, tooMany(wait, "Too many guesses from your network. Please wait a moment.")
	}
	if ok, wait := s.limiter.Allow("guess:global", s.cfg.GuessGlobalPerMin, time.Minute); !ok {
		return nil, tooMany(wait, "The referee is very busy right now. Your guess didn't cost a point — please try again in a moment.")
	}
	return s.game.SubmitGuess(r.Context(), c.actor, t, in.Guess, in.Key)
}

func (s *Server) handleGiveUp(r *http.Request, c *reqCtx) (any, error) {
	t, err := target(r)
	if err != nil {
		return nil, err
	}
	return s.game.GiveUp(r.Context(), c.actor, t)
}

func (s *Server) handleResetTutorial(r *http.Request, c *reqCtx) (any, error) {
	if r.PathValue("ref") != "tutorial" {
		return nil, errForbidden
	}
	return s.game.ResetTutorial(r.Context(), c.actor)
}

func (s *Server) handleArchive(r *http.Request, c *reqCtx) (any, error) {
	q := r.URL.Query()
	f := store.ArchiveFilter{Oldest: q.Get("sort") == "oldest"}
	switch st := q.Get("status"); st {
	case "unplayed", store.StatusInProgress, store.StatusSolved, store.StatusGaveUp:
		f.Status = st
	}
	if d, err := strconv.Atoi(q.Get("difficulty")); err == nil && d >= 1 && d <= 5 {
		f.Difficulty = d
	}
	if query := strings.TrimSpace(q.Get("q")); len(query) <= 60 {
		f.Query = query
	}
	page, _ := strconv.Atoi(q.Get("page"))
	return s.game.Archive(r.Context(), c.actor, f, page, 12)
}

func (s *Server) handleLeaderboard(r *http.Request, c *reqCtx) (any, error) {
	q := r.URL.Query()
	var date gametime.Date
	if v := q.Get("date"); v != "" {
		d, err := gametime.ParseDate(v)
		if err != nil {
			return nil, errNoMystery
		}
		date = d
	}
	page, _ := strconv.Atoi(q.Get("page"))
	return s.game.Leaderboard(r.Context(), c.actor, date, page, 25)
}

func (s *Server) handleAlias(r *http.Request, c *reqCtx) (any, error) {
	var in struct {
		Alias string `json:"alias"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if len(in.Alias) > 200 {
		return nil, errBadRequest
	}
	alias, err := s.game.SetGuestAlias(r.Context(), c.actor, in.Alias)
	if err != nil {
		return nil, err
	}
	return map[string]any{"guest_alias": alias}, nil
}

func (s *Server) handleStats(r *http.Request, c *reqCtx) (any, error) {
	return s.game.Stats(r.Context(), c.actor)
}
