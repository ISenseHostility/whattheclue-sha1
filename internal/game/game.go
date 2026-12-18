// Package game implements the rules of WhatTheClue: resolving which mystery a
// player may see, accepting guesses exactly once, revealing fragments, scoring,
// giving up, leaderboards, statistics and sharing. Nothing in the views built
// here ever contains the text of a fragment the player has not uncovered.
package game

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/isensehostility/whattheclue/internal/ai"
	"github.com/isensehostility/whattheclue/internal/config"
	"github.com/isensehostility/whattheclue/internal/evaluator"
	"github.com/isensehostility/whattheclue/internal/gametime"
	"github.com/isensehostility/whattheclue/internal/store"
)

// Errors returned by the service. None of them charges the player a point.
var (
	ErrNoMystery      = errors.New("no mystery available")
	ErrCompleted      = errors.New("this mystery is already completed")
	ErrEmptyGuess     = errors.New("guess is empty")
	ErrGuessTooLong   = errors.New("guess is too long")
	ErrGuessTooShort  = errors.New("guess is too short")
	ErrDuplicateGuess = errors.New("guess was already tried")
	ErrBadKey         = errors.New("invalid idempotency key")
	ErrNotAllowed     = errors.New("not allowed")
	ErrInvalidAlias   = errors.New("invalid alias")
)

// EvaluationError wraps a failure of the AI evaluation. The guess was not
// accepted and no point was charged.
type EvaluationError struct {
	Kind string
	Err  error
}

func (e *EvaluationError) Error() string {
	return "evaluation failed (" + e.Kind + "): " + e.Err.Error()
}
func (e *EvaluationError) Unwrap() error { return e.Err }

// Evaluator is the part of the evaluator the game needs.
type Evaluator interface {
	Evaluate(ctx context.Context, m *evaluator.Mystery, guess string) (*evaluator.Result, error)
}

// Actor is the player on whose behalf an operation runs.
type Actor struct {
	PlayerID   string
	Username   string  // empty for guests
	GuestAlias *string // leaderboard alias chosen by a guest
	Unverified bool    // account whose email must be verified before it is listed publicly
}

// IsGuest reports whether the actor has no account.
func (a Actor) IsGuest() bool { return a.Username == "" }

// Service implements gameplay.
type Service struct {
	st   *store.Store
	eval Evaluator
	cal  gametime.Calendar
	cfg  *config.Config
	log  *slog.Logger

	mu    sync.Mutex
	cache map[string]cachedMystery
}

type cachedMystery struct {
	m       *evaluator.Mystery
	fragIDs map[int]string
	loaded  time.Time
}

// New creates the service.
func New(st *store.Store, eval Evaluator, cal gametime.Calendar, cfg *config.Config, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{st: st, eval: eval, cal: cal, cfg: cfg, log: log, cache: map[string]cachedMystery{}}
}

// ---------------------------------------------------------------------------
// Views
// ---------------------------------------------------------------------------

// FragmentView is one paragraph slot of the solution. Text is only present
// when the player has uncovered it or the attempt is over.
type FragmentView struct {
	Position   int     `json:"position"`
	Discovered bool    `json:"discovered"`
	Text       *string `json:"text,omitempty"`
	GuessSeq   *int    `json:"guess_seq,omitempty"`
}

// GuessView is one accepted guess.
type GuessView struct {
	Seq      int    `json:"seq"`
	Text     string `json:"text"`
	Outcome  string `json:"outcome"`
	Revealed int    `json:"revealed"`
	// Answer is the referee's answer to the guess, question or statement:
	// "yes", "no" or "irrelevant" (it does not matter to the story). It is
	// empty when the guess cannot be answered with yes or no.
	Answer  string `json:"answer,omitempty"`
	Message string `json:"message"`
}

// ShareView is the spoiler-free result summary.
type ShareView struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// State is everything the client needs to render a game.
type State struct {
	Kind          string         `json:"kind"` // daily | archive | tutorial
	Number        int            `json:"number,omitempty"`
	Date          string         `json:"date,omitempty"`
	Title         string         `json:"title"`
	Story         string         `json:"story"`
	Question      string         `json:"question"`
	Difficulty    int            `json:"difficulty"`
	Status        string         `json:"status"` // not_started | in_progress | solved | gave_up
	GuessCount    int            `json:"guess_count"`
	FragmentCount int            `json:"fragment_count"`
	FoundCount    int            `json:"found_count"`
	Fragments     []FragmentView `json:"fragments"`
	Guesses       []GuessView    `json:"guesses"`
	Official      bool           `json:"official"`
	CountsForDay  bool           `json:"counts_for_day"` // finishing now would be an official result
	Share         *ShareView     `json:"share,omitempty"`
	Streak        *StreakView    `json:"streak,omitempty"`
	Rank          *RankView      `json:"rank,omitempty"`
	PrevNumber    *int           `json:"prev_number,omitempty"`
	NextNumber    *int           `json:"next_number,omitempty"`
	NextMysteryAt time.Time      `json:"next_mystery_at"`
	MaxGuessLen   int            `json:"max_guess_length"`
}

// StreakView is the player's streak.
type StreakView struct {
	Current     int  `json:"current"`
	Longest     int  `json:"longest"`
	SolvedToday bool `json:"solved_today"`
	AtRisk      bool `json:"at_risk"`
}

// RankView is the player's place on a day's leaderboard.
type RankView struct {
	Rank  int `json:"rank"`
	Total int `json:"total"`
}

// Message returns the feedback line for a guess: the referee's answer, when
// the guess could be answered with yes or no, followed by what it uncovered.
func Message(outcome string, revealed int, answer string) string {
	switch answer {
	case evaluator.AnswerYes:
		return "Yes. " + outcomeMessage(outcome, revealed)
	case evaluator.AnswerNo:
		return "No. " + outcomeMessage(outcome, revealed)
	case evaluator.AnswerIrrelevant:
		return "That doesn't matter to the story. " + outcomeMessage(outcome, revealed)
	}
	return outcomeMessage(outcome, revealed)
}

func outcomeMessage(outcome string, revealed int) string {
	switch {
	case outcome == store.OutcomeDiscovered && revealed == 1:
		return "You uncovered part of the story."
	case outcome == store.OutcomeDiscovered:
		return fmt.Sprintf("You uncovered %d parts of the story.", revealed)
	case outcome == store.OutcomeAlready:
		return "You've already uncovered that part."
	case outcome == store.OutcomeWarm:
		return "Warm — you're onto something. Be more specific."
	}
	return "No new discoveries."
}

// ---------------------------------------------------------------------------
// Resolving mysteries
// ---------------------------------------------------------------------------

// Target identifies which mystery a request is about.
type Target struct {
	Tutorial bool
	Number   int // 0 = today's mystery
}

func (s *Service) resolve(ctx context.Context, t Target) (*store.PublicMystery, error) {
	today := s.cal.Today()
	var pm *store.PublicMystery
	var err error
	switch {
	case t.Tutorial:
		pm, err = s.st.GetTutorial(ctx)
	case t.Number > 0:
		pm, err = s.st.GetPublishedByNumber(ctx, t.Number, today)
	default:
		pm, err = s.st.GetPublishedByDate(ctx, today, today)
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrNoMystery
	}
	return pm, err
}

func kindOf(pm *store.PublicMystery, today gametime.Date) string {
	switch {
	case pm.Kind == "tutorial":
		return "tutorial"
	case pm.GameDate == today:
		return "daily"
	}
	return "archive"
}

// evalMystery loads the evaluation context of a mystery. The server keeps it
// for a short while; it never leaves the server.
func (s *Service) evalMystery(ctx context.Context, pm *store.PublicMystery) (*evaluator.Mystery, map[int]string, error) {
	s.mu.Lock()
	c, ok := s.cache[pm.ID]
	s.mu.Unlock()
	if ok && time.Since(c.loaded) < time.Minute {
		return c.m, c.fragIDs, nil
	}
	frags, err := s.st.GetFragments(ctx, pm.ID)
	if err != nil {
		return nil, nil, err
	}
	if len(frags) == 0 {
		return nil, nil, fmt.Errorf("mystery %s has no fragments", pm.ID)
	}
	m := &evaluator.Mystery{ID: pm.ID, Title: pm.Title, Story: pm.Story, Question: pm.Question, Fragments: frags}
	ids := make(map[int]string, len(frags))
	for _, f := range frags {
		ids[f.Position] = f.ID
	}
	s.mu.Lock()
	if len(s.cache) > 256 {
		s.cache = map[string]cachedMystery{}
	}
	s.cache[pm.ID] = cachedMystery{m: m, fragIDs: ids, loaded: time.Now()}
	s.mu.Unlock()
	return m, ids, nil
}

// InvalidateCache drops cached evaluation contexts (after an admin edit).
func (s *Service) InvalidateCache() {
	s.mu.Lock()
	s.cache = map[string]cachedMystery{}
	s.mu.Unlock()
}

// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------

// GetState returns the player's view of a mystery.
func (s *Service) GetState(ctx context.Context, actor Actor, t Target) (*State, error) {
	pm, err := s.resolve(ctx, t)
	if err != nil {
		return nil, err
	}
	return s.buildState(ctx, s.st.Queries, actor, pm)
}

func (s *Service) buildState(ctx context.Context, q *store.Queries, actor Actor, pm *store.PublicMystery) (*State, error) {
	today := s.cal.Today()
	st := &State{
		Kind:          kindOf(pm, today),
		Title:         pm.Title,
		Story:         pm.Story,
		Question:      pm.Question,
		Difficulty:    pm.Difficulty,
		Status:        "not_started",
		FragmentCount: pm.FragmentCount,
		Fragments:     make([]FragmentView, pm.FragmentCount),
		Guesses:       []GuessView{},
		NextMysteryAt: s.cal.NextMidnight().UTC(),
		MaxGuessLen:   s.cfg.MaxGuessLength,
	}
	st.CountsForDay = st.Kind == "daily"
	for i := range st.Fragments {
		st.Fragments[i].Position = i + 1
	}
	if pm.Kind != "tutorial" {
		st.Number = pm.Number
		st.Date = pm.GameDate.String()
		prev, next, err := q.AdjacentDates(ctx, pm.GameDate, today)
		if err != nil {
			return nil, err
		}
		// Numbers follow dates, so neighbours can be derived without another query.
		if prev != nil {
			n := pm.Number - pm.GameDate.DaysSince(*prev)
			st.PrevNumber = &n
		}
		if next != nil {
			n := pm.Number + next.DaysSince(pm.GameDate)
			st.NextNumber = &n
		}
	}

	att, err := q.GetAttempt(ctx, actor.PlayerID, pm.ID)
	if errors.Is(err, store.ErrNotFound) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	st.Status = att.Status
	st.GuessCount = att.GuessCount
	st.Official = att.Official

	guesses, err := q.ListGuesses(ctx, att.ID)
	if err != nil {
		return nil, err
	}
	for _, g := range guesses {
		st.Guesses = append(st.Guesses, GuessView{Seq: g.Seq, Text: g.Body, Outcome: g.Outcome, Revealed: g.Revealed, Answer: g.Answer, Message: Message(g.Outcome, g.Revealed, g.Answer)})
	}
	found, err := q.ListDiscovered(ctx, att.ID)
	if err != nil {
		return nil, err
	}
	for _, d := range found {
		if d.Position < 1 || d.Position > len(st.Fragments) {
			continue
		}
		body, seq := d.Body, d.GuessSeq
		st.Fragments[d.Position-1] = FragmentView{Position: d.Position, Discovered: true, Text: &body, GuessSeq: &seq}
	}
	st.FoundCount = len(found)

	if att.Status == store.StatusInProgress {
		return st, nil
	}
	// The attempt is over: the whole story may be shown.
	bodies, err := q.FragmentBodies(ctx, pm.ID)
	if err != nil {
		return nil, err
	}
	for i := range st.Fragments {
		if st.Fragments[i].Text == nil {
			if body, ok := bodies[i+1]; ok {
				st.Fragments[i].Text = &body
			}
		}
	}
	st.CountsForDay = false
	if pm.Kind != "tutorial" {
		st.Share = s.share(pm, att, guesses)
		if att.Official && att.CompletedGameDate != nil {
			if e, err := q.PlayerLeaderboardEntry(ctx, *att.CompletedGameDate, actor.PlayerID); err == nil {
				var total int
				if _, total, err = q.ListLeaderboard(ctx, *att.CompletedGameDate, actor.PlayerID, 1, 0); err == nil {
					st.Rank = &RankView{Rank: e.Rank, Total: total}
				}
			}
		}
		if sv, err := s.streak(ctx, q, actor.PlayerID); err == nil {
			st.Streak = sv
		}
	}
	return st, nil
}

func (s *Service) streak(ctx context.Context, q *store.Queries, playerID string) (*StreakView, error) {
	dates, err := q.OfficialDates(ctx, playerID)
	if err != nil {
		return nil, err
	}
	k := gametime.ComputeStreak(dates, s.cal.Today())
	return &StreakView{Current: k.Current, Longest: k.Longest, SolvedToday: k.SolvedToday, AtRisk: k.AtRisk}, nil
}

// share builds the spoiler-free result text: one group of squares per guess.
func (s *Service) share(pm *store.PublicMystery, att *store.Attempt, guesses []store.Guess) *ShareView {
	var grid []string
	for _, g := range guesses {
		switch g.Outcome {
		case store.OutcomeDiscovered:
			grid = append(grid, strings.Repeat("🟩", max(g.Revealed, 1)))
		case store.OutcomeAlready:
			grid = append(grid, "🟨")
		case store.OutcomeWarm:
			grid = append(grid, "🟧")
		default:
			grid = append(grid, "⬛")
		}
	}
	var head string
	switch {
	case att.Status == store.StatusSolved && att.GuessCount == 1:
		head = fmt.Sprintf("%s #%d — solved in 1 guess", s.cfg.AppName, pm.Number)
	case att.Status == store.StatusSolved:
		head = fmt.Sprintf("%s #%d — solved in %d guesses", s.cfg.AppName, pm.Number, att.GuessCount)
	default:
		head = fmt.Sprintf("%s #%d — gave up after %d", s.cfg.AppName, pm.Number, att.GuessCount)
	}
	url := s.cfg.PublicBase()
	lines := []string{head}
	if len(grid) > 0 {
		// Wrap long games so the grid stays readable in chat apps.
		const perLine = 8
		for i := 0; i < len(grid); i += perLine {
			lines = append(lines, strings.Join(grid[i:min(i+perLine, len(grid))], " "))
		}
	}
	if url != "" {
		lines = append(lines, url)
	}
	return &ShareView{Text: strings.Join(lines, "\n"), URL: url}
}

// ---------------------------------------------------------------------------
// Guessing
// ---------------------------------------------------------------------------

// GuessResult is the outcome of a submitted guess.
type GuessResult struct {
	Guess    GuessView `json:"guess"`
	Replayed bool      `json:"replayed"` // the same request had been accepted before
	State    *State    `json:"state"`
}

// ValidKey reports whether an idempotency key is acceptable.
func ValidKey(key string) bool {
	if len(key) < 8 || len(key) > 80 {
		return false
	}
	for _, r := range key {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// CleanGuess validates and normalises raw guess text.
func (s *Service) CleanGuess(raw string) (string, error) {
	if utf8.RuneCountInString(raw) > s.cfg.MaxGuessLength*4 {
		return "", ErrGuessTooLong
	}
	text := evaluator.Sanitize(raw)
	n := utf8.RuneCountInString(text)
	switch {
	case n == 0:
		return "", ErrEmptyGuess
	case n < 3:
		return "", ErrGuessTooShort
	case n > s.cfg.MaxGuessLength:
		return "", ErrGuessTooLong
	}
	return text, nil
}

// SubmitGuess evaluates a guess and, when the evaluation succeeds, records it
// and charges one point. The whole operation is idempotent per key: retrying
// with the same key returns the first result and never charges twice. If the
// AI evaluation fails, nothing is stored and the player keeps their score.
func (s *Service) SubmitGuess(ctx context.Context, actor Actor, t Target, raw, key string) (*GuessResult, error) {
	if !ValidKey(key) {
		return nil, ErrBadKey
	}
	text, err := s.CleanGuess(raw)
	if err != nil {
		return nil, err
	}
	pm, err := s.resolve(ctx, t)
	if err != nil {
		return nil, err
	}

	// Cheap checks before spending an AI request.
	if att, err := s.st.GetAttempt(ctx, actor.PlayerID, pm.ID); err == nil {
		if g, err := s.st.GetGuessByKey(ctx, att.ID, key); err == nil {
			return s.replay(ctx, actor, pm, g)
		}
		if att.Status != store.StatusInProgress {
			return nil, ErrCompleted
		}
		prior, err := s.st.ListGuesses(ctx, att.ID)
		if err != nil {
			return nil, err
		}
		norm := evaluator.Normalize(text)
		for _, g := range prior {
			if evaluator.Normalize(g.Body) == norm {
				return nil, ErrDuplicateGuess
			}
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}

	em, fragIDs, err := s.evalMystery(ctx, pm)
	if err != nil {
		return nil, err
	}
	// The evaluation runs outside any transaction: it can take seconds, and it
	// depends only on the mystery and the guess, never on the player's state.
	verdict, err := s.eval.Evaluate(ctx, em, text)
	if err != nil {
		kind := ai.KindOf(err)
		if kind == "" {
			kind = "invalid_response"
		}
		return nil, &EvaluationError{Kind: kind, Err: err}
	}

	var result *GuessResult
	err = s.st.Tx(ctx, func(q *store.Queries) error {
		now, today := s.cal.Now(), s.cal.Today()
		att, err := q.LockAttempt(ctx, actor.PlayerID, pm.ID, pm.FragmentCount, now, today)
		if err != nil {
			return err
		}
		if g, err := q.GetGuessByKey(ctx, att.ID, key); err == nil {
			st, err := s.buildState(ctx, q, actor, pm)
			if err != nil {
				return err
			}
			result = &GuessResult{Guess: guessView(g), Replayed: true, State: st}
			return nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if att.Status != store.StatusInProgress {
			return ErrCompleted
		}
		found, err := q.ListDiscovered(ctx, att.ID)
		if err != nil {
			return err
		}
		have := make(map[int]bool, len(found))
		for _, d := range found {
			have[d.Position] = true
		}
		var fresh []int
		for _, pos := range verdict.Identified {
			if _, ok := fragIDs[pos]; ok && !have[pos] {
				fresh = append(fresh, pos)
				have[pos] = true
			}
		}
		outcome := store.OutcomeNone
		switch {
		case len(fresh) > 0:
			outcome = store.OutcomeDiscovered
		case warm(verdict.Partial, fragIDs, have):
			outcome = store.OutcomeWarm
		case len(verdict.Identified) > 0:
			outcome = store.OutcomeAlready
		}
		seq := att.GuessCount + 1
		guessID, err := q.InsertGuess(ctx, att.ID, seq, text, key, outcome, len(fresh), verdict.Answer, now)
		if err != nil {
			return err
		}
		for _, pos := range fresh {
			if err := q.InsertDiscovered(ctx, att.ID, fragIDs[pos], guessID, now); err != nil {
				return err
			}
		}
		if len(have) >= att.FragmentTotal {
			official := pm.Kind == "daily" && pm.GameDate == today
			if err := q.CompleteAttempt(ctx, att.ID, store.StatusSolved, seq, official, now, today); err != nil {
				return err
			}
			if official {
				if err := s.publish(ctx, q, actor, today, att.ID, seq, now); err != nil {
					return err
				}
			}
		} else if err := q.SetGuessCount(ctx, att.ID, seq); err != nil {
			return err
		}
		st, err := s.buildState(ctx, q, actor, pm)
		if err != nil {
			return err
		}
		result = &GuessResult{
			Guess: GuessView{Seq: seq, Text: text, Outcome: outcome, Revealed: len(fresh), Answer: verdict.Answer, Message: Message(outcome, len(fresh), verdict.Answer)},
			State: st,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// warm reports whether a guess came close to a part the player has not
// uncovered yet. Being close to a part they already have tells them nothing.
func warm(partial []int, fragIDs map[int]string, have map[int]bool) bool {
	for _, pos := range partial {
		if _, ok := fragIDs[pos]; ok && !have[pos] {
			return true
		}
	}
	return false
}

func guessView(g *store.Guess) GuessView {
	return GuessView{Seq: g.Seq, Text: g.Body, Outcome: g.Outcome, Revealed: g.Revealed, Answer: g.Answer, Message: Message(g.Outcome, g.Revealed, g.Answer)}
}

func (s *Service) replay(ctx context.Context, actor Actor, pm *store.PublicMystery, g *store.Guess) (*GuessResult, error) {
	st, err := s.buildState(ctx, s.st.Queries, actor, pm)
	if err != nil {
		return nil, err
	}
	return &GuessResult{Guess: guessView(g), Replayed: true, State: st}, nil
}

// publish puts an official solve on the day's leaderboard when the player is
// eligible: accounts always, guests only with an alias and when enabled.
func (s *Service) publish(ctx context.Context, q *store.Queries, actor Actor, date gametime.Date, attemptID string, score int, at time.Time) error {
	switch {
	case actor.Unverified:
		return nil
	case !actor.IsGuest():
		return q.UpsertLeaderboardEntry(ctx, date, actor.PlayerID, attemptID, score, at, actor.Username, false)
	case s.cfg.GuestLeaderboardEnabled && actor.GuestAlias != nil && *actor.GuestAlias != "":
		return q.UpsertLeaderboardEntry(ctx, date, actor.PlayerID, attemptID, score, at, *actor.GuestAlias, true)
	}
	return nil
}

// GiveUp ends an attempt without a score. It forfeits the leaderboard and the
// streak for that mystery and reveals the full story.
func (s *Service) GiveUp(ctx context.Context, actor Actor, t Target) (*State, error) {
	pm, err := s.resolve(ctx, t)
	if err != nil {
		return nil, err
	}
	var st *State
	err = s.st.Tx(ctx, func(q *store.Queries) error {
		now, today := s.cal.Now(), s.cal.Today()
		att, err := q.LockAttempt(ctx, actor.PlayerID, pm.ID, pm.FragmentCount, now, today)
		if err != nil {
			return err
		}
		if att.Status == store.StatusInProgress {
			if err := q.CompleteAttempt(ctx, att.ID, store.StatusGaveUp, att.GuessCount, false, now, today); err != nil {
				return err
			}
		} else if att.Status == store.StatusSolved {
			return ErrCompleted
		}
		st, err = s.buildState(ctx, q, actor, pm)
		return err
	})
	return st, err
}

// ResetTutorial lets a player replay the tutorial. Only the tutorial can be reset.
func (s *Service) ResetTutorial(ctx context.Context, actor Actor) (*State, error) {
	pm, err := s.resolve(ctx, Target{Tutorial: true})
	if err != nil {
		return nil, err
	}
	if err := s.st.DeleteAttempt(ctx, actor.PlayerID, pm.ID); err != nil {
		return nil, err
	}
	return s.buildState(ctx, s.st.Queries, actor, pm)
}
