package game

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/isensehostility/whattheclue/internal/gametime"
	"github.com/isensehostility/whattheclue/internal/store"
)

// ---------------------------------------------------------------------------
// Archive
// ---------------------------------------------------------------------------

// ArchiveEntry is one published mystery in the archive list.
type ArchiveEntry struct {
	Number     int    `json:"number"`
	Date       string `json:"date"`
	Title      string `json:"title"`
	Difficulty int    `json:"difficulty"`
	Status     string `json:"status"`
	Score      *int   `json:"score,omitempty"`
	Official   bool   `json:"official"`
	IsToday    bool   `json:"is_today"`
}

// ArchivePage is a page of the archive.
type ArchivePage struct {
	Items    []ArchiveEntry `json:"items"`
	Total    int            `json:"total"`
	Page     int            `json:"page"`
	PageSize int            `json:"page_size"`
	Pages    int            `json:"pages"`
}

// Archive lists published mysteries. Future mysteries are never included.
func (s *Service) Archive(ctx context.Context, actor Actor, f store.ArchiveFilter, page, pageSize int) (*ArchivePage, error) {
	if pageSize < 1 || pageSize > 50 {
		pageSize = 12
	}
	if page < 1 {
		page = 1
	}
	f.Limit, f.Offset = pageSize, (page-1)*pageSize
	if f.Status == "not_started" {
		f.Status = "unplayed"
	}
	today := s.cal.Today()
	rows, total, err := s.st.ListArchive(ctx, actor.PlayerID, today, f)
	if err != nil {
		return nil, err
	}
	out := &ArchivePage{Items: make([]ArchiveEntry, 0, len(rows)), Total: total, Page: page, PageSize: pageSize, Pages: (total + pageSize - 1) / pageSize}
	for _, r := range rows {
		status := r.Status
		if status == "unplayed" {
			status = "not_started" // the same vocabulary as State.Status
		}
		out.Items = append(out.Items, ArchiveEntry{Number: r.Number, Date: r.GameDate.String(), Title: r.Title, Difficulty: r.Difficulty,
			Status: status, Score: r.Score, Official: r.Official, IsToday: r.GameDate == today})
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Leaderboard
// ---------------------------------------------------------------------------

// LeaderboardRow is one public ranking row. It carries a display name and a
// score, never an identifier or anything else about the player.
type LeaderboardRow struct {
	Rank        int       `json:"rank"`
	Name        string    `json:"name"`
	Guest       bool      `json:"guest"`
	Score       int       `json:"score"`
	CompletedAt time.Time `json:"completed_at"`
	Me          bool      `json:"me"`
}

// LeaderboardPage is a page of a day's ranking.
type LeaderboardPage struct {
	Date     string           `json:"date"`
	Number   int              `json:"number"`
	IsToday  bool             `json:"is_today"`
	Final    bool             `json:"final"`
	Rows     []LeaderboardRow `json:"rows"`
	Total    int              `json:"total"`
	Page     int              `json:"page"`
	PageSize int              `json:"page_size"`
	Pages    int              `json:"pages"`
	Me       *LeaderboardRow  `json:"me,omitempty"`
	PrevDate *string          `json:"prev_date,omitempty"`
	NextDate *string          `json:"next_date,omitempty"`
	// Why the player is not listed, when they are not: "" | not_played | not_official | gave_up | guest_no_alias | guests_disabled | in_progress | verify_email
	Hint         string `json:"hint"`
	GuestAlias   string `json:"guest_alias,omitempty"`
	GuestsListed bool   `json:"guests_listed"`
}

// Leaderboard returns the ranking for a published date (zero date = today).
func (s *Service) Leaderboard(ctx context.Context, actor Actor, date gametime.Date, page, pageSize int) (*LeaderboardPage, error) {
	today := s.cal.Today()
	if date.IsZero() {
		date = today
	}
	if date.After(today) {
		return nil, ErrNoMystery
	}
	pm, err := s.st.GetPublishedByDate(ctx, date, today)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrNoMystery
	}
	if err != nil {
		return nil, err
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 25
	}
	if page < 1 {
		page = 1
	}
	rows, total, err := s.st.ListLeaderboard(ctx, date, actor.PlayerID, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, err
	}
	out := &LeaderboardPage{Date: date.String(), Number: pm.Number, IsToday: date == today, Final: date != today,
		Rows: make([]LeaderboardRow, 0, len(rows)), Total: total, Page: page, PageSize: pageSize, Pages: (total + pageSize - 1) / pageSize,
		GuestsListed: s.cfg.GuestLeaderboardEnabled}
	for _, r := range rows {
		out.Rows = append(out.Rows, LeaderboardRow{Rank: r.Rank, Name: r.DisplayName, Guest: r.IsGuest, Score: r.Score, CompletedAt: r.CompletedAt.UTC(), Me: r.IsMe})
	}
	if actor.GuestAlias != nil {
		out.GuestAlias = *actor.GuestAlias
	}
	if e, err := s.st.PlayerLeaderboardEntry(ctx, date, actor.PlayerID); err == nil {
		out.Me = &LeaderboardRow{Rank: e.Rank, Name: e.DisplayName, Guest: e.IsGuest, Score: e.Score, CompletedAt: e.CompletedAt.UTC(), Me: true}
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	} else {
		att, err := s.st.GetAttempt(ctx, actor.PlayerID, pm.ID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			out.Hint = "not_played"
		case err != nil:
			return nil, err
		case att.Status == store.StatusInProgress:
			out.Hint = "in_progress"
		case att.Status == store.StatusGaveUp:
			out.Hint = "gave_up"
		case !att.Official:
			out.Hint = "not_official"
		case actor.Unverified:
			out.Hint = "verify_email"
		case actor.IsGuest() && !s.cfg.GuestLeaderboardEnabled:
			out.Hint = "guests_disabled"
		case actor.IsGuest():
			out.Hint = "guest_no_alias"
		}
	}
	prev, next, err := s.st.AdjacentDates(ctx, date, today)
	if err != nil {
		return nil, err
	}
	if prev != nil {
		v := prev.String()
		out.PrevDate = &v
	}
	if next != nil {
		v := next.String()
		out.NextDate = &v
	}
	return out, nil
}

var aliasRe = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} _.\-]{1,22}[\p{L}\p{N}.]$`)

// CleanAlias validates a public display name chosen by a guest.
func CleanAlias(raw string) (string, error) {
	a := norm.NFKC.String(strings.Join(strings.Fields(raw), " "))
	if n := utf8.RuneCountInString(a); n < 3 || n > 24 || !aliasRe.MatchString(a) {
		return "", ErrInvalidAlias
	}
	lower := strings.ToLower(a)
	for _, banned := range []string{"admin", "moderator", "whattheclue", "official", "support", "system"} {
		if strings.Contains(lower, banned) {
			return "", ErrInvalidAlias
		}
	}
	return a, nil
}

// SetGuestAlias opts a guest in to (alias != "") or out of (alias == "") the
// leaderboard. Only today's ranking is affected: past days are frozen.
func (s *Service) SetGuestAlias(ctx context.Context, actor Actor, raw string) (string, error) {
	if !actor.IsGuest() || !s.cfg.GuestLeaderboardEnabled {
		return "", ErrNotAllowed
	}
	today := s.cal.Today()
	if strings.TrimSpace(raw) == "" {
		return "", s.st.Tx(ctx, func(q *store.Queries) error {
			if err := q.SetGuestAlias(ctx, actor.PlayerID, nil); err != nil {
				return err
			}
			return q.DeleteLeaderboardEntry(ctx, today, actor.PlayerID)
		})
	}
	alias, err := CleanAlias(raw)
	if err != nil {
		return "", err
	}
	// An alias must not impersonate a registered player.
	if taken, err := s.st.UsernameTaken(ctx, alias); err != nil {
		return "", err
	} else if taken {
		return "", ErrInvalidAlias
	}
	err = s.st.Tx(ctx, func(q *store.Queries) error {
		if err := q.SetGuestAlias(ctx, actor.PlayerID, &alias); err != nil {
			return err
		}
		pm, err := q.GetPublishedByDate(ctx, today, today)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		att, err := q.GetAttempt(ctx, actor.PlayerID, pm.ID)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if att.Status == store.StatusSolved && att.Official && att.CompletedAt != nil {
			return q.UpsertLeaderboardEntry(ctx, today, actor.PlayerID, att.ID, att.GuessCount, *att.CompletedAt, alias, true)
		}
		return nil
	})
	return alias, err
}

// ---------------------------------------------------------------------------
// Statistics
// ---------------------------------------------------------------------------

// HistoryEntry is one row of a player's recent results.
type HistoryEntry struct {
	Number   int    `json:"number"`
	Date     string `json:"date"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Score    int    `json:"score"`
	Official bool   `json:"official"`
}

// Stats is a player's statistics page.
type Stats struct {
	Played         int            `json:"played"`
	Solved         int            `json:"solved"`
	GaveUp         int            `json:"gave_up"`
	InProgress     int            `json:"in_progress"`
	OfficialSolved int            `json:"official_solved"`
	SolveRate      float64        `json:"solve_rate"`
	TotalGuesses   int            `json:"total_guesses"`
	AverageScore   *float64       `json:"average_score"`
	BestScore      *int           `json:"best_score"`
	Streak         StreakView     `json:"streak"`
	Distribution   []Bucket       `json:"distribution"`
	History        []HistoryEntry `json:"history"`
}

// Bucket is one bar of the score distribution.
type Bucket struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// Stats computes the statistics of a player. The tutorial never counts.
func (s *Service) Stats(ctx context.Context, actor Actor) (*Stats, error) {
	t, err := s.st.GetStatTotals(ctx, actor.PlayerID)
	if err != nil {
		return nil, err
	}
	sv, err := s.streak(ctx, s.st.Queries, actor.PlayerID)
	if err != nil {
		return nil, err
	}
	out := &Stats{Played: t.Solved + t.GaveUp + t.InProgress, Solved: t.Solved, GaveUp: t.GaveUp, InProgress: t.InProgress,
		OfficialSolved: t.DailySolved, TotalGuesses: t.TotalGuesses, AverageScore: t.AverageScore, BestScore: t.BestScore, Streak: *sv}
	if done := t.Solved + t.GaveUp; done > 0 {
		out.SolveRate = float64(t.Solved) / float64(done)
	}
	for score := 1; score <= 10; score++ {
		label := []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10+"}[score-1]
		out.Distribution = append(out.Distribution, Bucket{Label: label, Count: t.Distribution[score]})
	}
	hist, err := s.st.ListHistory(ctx, actor.PlayerID, 30)
	if err != nil {
		return nil, err
	}
	out.History = make([]HistoryEntry, 0, len(hist))
	for _, h := range hist {
		out.History = append(out.History, HistoryEntry{Number: h.Number, Date: h.GameDate.String(), Title: h.Title, Status: h.Status, Score: h.Score, Official: h.Official})
	}
	return out, nil
}
