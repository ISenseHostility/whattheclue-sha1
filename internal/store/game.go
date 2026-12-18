package store

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/isensehostility/whattheclue/internal/gametime"
)

const attemptCols = `id, player_id, mystery_id, status, guess_count, fragment_total, started_at, started_game_date,
	completed_at, completed_game_date, official`

func scanAttempt(row pgx.Row) (*Attempt, error) {
	a := &Attempt{}
	var started time.Time
	var completed *time.Time
	if err := row.Scan(&a.ID, &a.PlayerID, &a.MysteryID, &a.Status, &a.GuessCount, &a.FragmentTotal, &a.StartedAt,
		&started, &a.CompletedAt, &completed, &a.Official); err != nil {
		return nil, notFound(err)
	}
	a.StartedGameDate = gametime.FromTime(started)
	if completed != nil {
		d := gametime.FromTime(*completed)
		a.CompletedGameDate = &d
	}
	return a, nil
}

// GetAttempt returns a player's attempt at a mystery.
func (q *Queries) GetAttempt(ctx context.Context, playerID, mysteryID string) (*Attempt, error) {
	return scanAttempt(q.db.QueryRow(ctx, `SELECT `+attemptCols+` FROM attempts WHERE player_id = $1 AND mystery_id = $2`, playerID, mysteryID))
}

// LockAttempt returns the attempt, creating it when missing, and holds a row
// lock until the surrounding transaction ends. All state changes of an attempt
// go through this lock, which serialises concurrent guesses.
func (q *Queries) LockAttempt(ctx context.Context, playerID, mysteryID string, fragmentTotal int, now time.Time, today gametime.Date) (*Attempt, error) {
	if _, err := q.db.Exec(ctx, `
		INSERT INTO attempts (player_id, mystery_id, fragment_total, started_at, started_game_date)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT (player_id, mystery_id) DO NOTHING`,
		playerID, mysteryID, fragmentTotal, now, dateArg(today)); err != nil {
		return nil, err
	}
	return scanAttempt(q.db.QueryRow(ctx, `SELECT `+attemptCols+` FROM attempts WHERE player_id = $1 AND mystery_id = $2 FOR UPDATE`, playerID, mysteryID))
}

// GetGuessByKey finds a previously accepted guess by its idempotency key.
func (q *Queries) GetGuessByKey(ctx context.Context, attemptID, key string) (*Guess, error) {
	g := &Guess{}
	err := q.db.QueryRow(ctx, `SELECT id, seq, body, outcome, revealed, coalesce(answer, ''), created_at FROM guesses WHERE attempt_id = $1 AND idempotency_key = $2`,
		attemptID, key).Scan(&g.ID, &g.Seq, &g.Body, &g.Outcome, &g.Revealed, &g.Answer, &g.CreatedAt)
	return g, notFound(err)
}

// InsertGuess records an accepted guess. An empty answer is stored as NULL.
func (q *Queries) InsertGuess(ctx context.Context, attemptID string, seq int, body, key, outcome string, revealed int, answer string, now time.Time) (string, error) {
	var id string
	err := q.db.QueryRow(ctx, `
		INSERT INTO guesses (attempt_id, seq, body, idempotency_key, outcome, revealed, answer, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), $8) RETURNING id`, attemptID, seq, body, key, outcome, revealed, answer, now).Scan(&id)
	return id, err
}

// InsertDiscovered records that a guess uncovered a fragment.
func (q *Queries) InsertDiscovered(ctx context.Context, attemptID, fragmentID, guessID string, now time.Time) error {
	_, err := q.db.Exec(ctx, `INSERT INTO discovered_fragments (attempt_id, fragment_id, guess_id, discovered_at) VALUES ($1, $2, $3, $4)`,
		attemptID, fragmentID, guessID, now)
	return err
}

// SetGuessCount updates the score of an in-progress attempt.
func (q *Queries) SetGuessCount(ctx context.Context, attemptID string, count int) error {
	_, err := q.db.Exec(ctx, `UPDATE attempts SET guess_count = $2 WHERE id = $1 AND status = 'in_progress'`, attemptID, count)
	return err
}

// CompleteAttempt finishes an attempt as solved or gave_up.
func (q *Queries) CompleteAttempt(ctx context.Context, attemptID, status string, guessCount int, official bool, now time.Time, today gametime.Date) error {
	tag, err := q.db.Exec(ctx, `
		UPDATE attempts SET status = $2, guess_count = $3, official = $4, completed_at = $5, completed_game_date = $6
		WHERE id = $1 AND status = 'in_progress'`, attemptID, status, guessCount, official, now, dateArg(today))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteAttempt removes an attempt (used only to restart the tutorial).
func (q *Queries) DeleteAttempt(ctx context.Context, playerID, mysteryID string) error {
	_, err := q.db.Exec(ctx, `DELETE FROM attempts WHERE player_id = $1 AND mystery_id = $2`, playerID, mysteryID)
	return err
}

// ListGuesses returns the guesses of an attempt in order.
func (q *Queries) ListGuesses(ctx context.Context, attemptID string) ([]Guess, error) {
	rows, err := q.db.Query(ctx, `SELECT id, seq, body, outcome, revealed, coalesce(answer, ''), created_at FROM guesses WHERE attempt_id = $1 ORDER BY seq`, attemptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Guess{}
	for rows.Next() {
		var g Guess
		if err := rows.Scan(&g.ID, &g.Seq, &g.Body, &g.Outcome, &g.Revealed, &g.Answer, &g.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ListDiscovered returns the fragments an attempt has uncovered, with their text.
func (q *Queries) ListDiscovered(ctx context.Context, attemptID string) ([]Discovered, error) {
	rows, err := q.db.Query(ctx, `
		SELECT f.id, f.position, f.body, g.seq
		FROM discovered_fragments df
		JOIN mystery_fragments f ON f.id = df.fragment_id
		JOIN guesses g ON g.id = df.guess_id
		WHERE df.attempt_id = $1 ORDER BY f.position`, attemptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Discovered{}
	for rows.Next() {
		var d Discovered
		if err := rows.Scan(&d.FragmentID, &d.Position, &d.Body, &d.GuessSeq); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// FragmentBodies returns position → text for every fragment of a mystery. It
// must only be called for attempts that are completed (solved or given up).
func (q *Queries) FragmentBodies(ctx context.Context, mysteryID string) (map[int]string, error) {
	rows, err := q.db.Query(ctx, `SELECT position, body FROM mystery_fragments WHERE mystery_id = $1`, mysteryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]string{}
	for rows.Next() {
		var pos int
		var body string
		if err := rows.Scan(&pos, &body); err != nil {
			return nil, err
		}
		out[pos] = body
	}
	return out, rows.Err()
}

// GetCachedEvaluation returns a stored verdict for the same mystery and guess text.
func (q *Queries) GetCachedEvaluation(ctx context.Context, mysteryID string, hash []byte, version string) (json.RawMessage, error) {
	var b []byte
	err := q.db.QueryRow(ctx, `SELECT result FROM guess_evaluations WHERE mystery_id = $1 AND guess_hash = $2 AND evaluator_version = $3`,
		mysteryID, hash, version).Scan(&b)
	return b, notFound(err)
}

// PutCachedEvaluation stores a verdict; the first writer wins.
func (q *Queries) PutCachedEvaluation(ctx context.Context, mysteryID string, hash []byte, version, model string, result []byte) error {
	_, err := q.db.Exec(ctx, `
		INSERT INTO guess_evaluations (mystery_id, guess_hash, evaluator_version, result, model)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`, mysteryID, hash, version, result, model)
	return err
}

// --- archive ---------------------------------------------------------------

// ArchiveFilter selects archive rows.
type ArchiveFilter struct {
	Status     string // "", unplayed, in_progress, solved, gave_up
	Difficulty int    // 0 = any
	Query      string
	Oldest     bool
	Limit      int
	Offset     int
}

// ArchiveItem is one published mystery with the player's result.
type ArchiveItem struct {
	Number     int
	GameDate   gametime.Date
	Title      string
	Difficulty int
	Status     string // unplayed | in_progress | solved | gave_up
	Score      *int
	Official   bool
}

// ListArchive pages through published mysteries (date <= today).
func (q *Queries) ListArchive(ctx context.Context, playerID string, today gametime.Date, f ArchiveFilter) ([]ArchiveItem, int, error) {
	args := []any{playerID, dateArg(today)}
	where := []string{"d.game_date <= $2"}
	switch f.Status {
	case "unplayed":
		where = append(where, "a.id IS NULL")
	case StatusInProgress, StatusSolved, StatusGaveUp:
		args = append(args, f.Status)
		where = append(where, "a.status = $"+strconv.Itoa(len(args)))
	}
	if f.Difficulty >= 1 && f.Difficulty <= 5 {
		args = append(args, f.Difficulty)
		where = append(where, "m.difficulty = $"+strconv.Itoa(len(args)))
	}
	if s := strings.TrimSpace(f.Query); s != "" {
		args = append(args, "%"+strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)+"%")
		where = append(where, "m.title ILIKE $"+strconv.Itoa(len(args)))
	}
	from := ` FROM daily_assignments d JOIN mysteries m ON m.id = d.mystery_id
		LEFT JOIN attempts a ON a.mystery_id = m.id AND a.player_id = $1 WHERE ` + strings.Join(where, " AND ")
	var total int
	if err := q.db.QueryRow(ctx, `SELECT count(*)`+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := "DESC"
	if f.Oldest {
		order = "ASC"
	}
	args = append(args, f.Limit, f.Offset)
	rows, err := q.db.Query(ctx, `
		SELECT d.number, d.game_date, m.title, m.difficulty, COALESCE(a.status, 'unplayed'),
		       CASE WHEN a.status = 'solved' THEN a.guess_count END, COALESCE(a.official, false)`+from+`
		ORDER BY d.game_date `+order+` LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []ArchiveItem{}
	for rows.Next() {
		var it ArchiveItem
		var gd time.Time
		if err := rows.Scan(&it.Number, &gd, &it.Title, &it.Difficulty, &it.Status, &it.Score, &it.Official); err != nil {
			return nil, 0, err
		}
		it.GameDate = gametime.FromTime(gd)
		out = append(out, it)
	}
	return out, total, rows.Err()
}

// --- leaderboard -----------------------------------------------------------

// LeaderboardEntry is one public ranking row.
type LeaderboardEntry struct {
	Rank        int
	Position    int
	DisplayName string
	IsGuest     bool
	Score       int
	CompletedAt time.Time
	IsMe        bool
}

// UpsertLeaderboardEntry publishes an official solve. An existing row keeps its
// score: the attempt is immutable, only the label may change.
func (q *Queries) UpsertLeaderboardEntry(ctx context.Context, date gametime.Date, playerID, attemptID string, score int, completedAt time.Time, name string, isGuest bool) error {
	_, err := q.db.Exec(ctx, `
		INSERT INTO leaderboard_entries (game_date, player_id, attempt_id, score, completed_at, display_name, is_guest)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (game_date, player_id) DO UPDATE SET display_name = EXCLUDED.display_name, is_guest = EXCLUDED.is_guest`,
		dateArg(date), playerID, attemptID, score, completedAt, name, isGuest)
	return err
}

// DeleteLeaderboardEntry withdraws a player's row for a date.
func (q *Queries) DeleteLeaderboardEntry(ctx context.Context, date gametime.Date, playerID string) error {
	_, err := q.db.Exec(ctx, `DELETE FROM leaderboard_entries WHERE game_date = $1 AND player_id = $2`, dateArg(date), playerID)
	return err
}

const rankedCTE = `
	WITH ranked AS (
	    SELECT player_id, display_name, is_guest, score, completed_at,
	           rank() OVER (ORDER BY score) AS rnk,
	           row_number() OVER (ORDER BY score, completed_at, player_id) AS pos
	    FROM leaderboard_entries WHERE game_date = $1
	)`

// ListLeaderboard returns a page of the ranking for a date plus the total size.
func (q *Queries) ListLeaderboard(ctx context.Context, date gametime.Date, playerID string, limit, offset int) ([]LeaderboardEntry, int, error) {
	var total int
	if err := q.db.QueryRow(ctx, `SELECT count(*) FROM leaderboard_entries WHERE game_date = $1`, dateArg(date)).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := q.db.Query(ctx, rankedCTE+`
		SELECT rnk, pos, display_name, is_guest, score, completed_at, player_id = $2
		FROM ranked ORDER BY pos LIMIT $3 OFFSET $4`, dateArg(date), playerID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []LeaderboardEntry{}
	for rows.Next() {
		var e LeaderboardEntry
		if err := rows.Scan(&e.Rank, &e.Position, &e.DisplayName, &e.IsGuest, &e.Score, &e.CompletedAt, &e.IsMe); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// PlayerLeaderboardEntry returns the player's own row for a date.
func (q *Queries) PlayerLeaderboardEntry(ctx context.Context, date gametime.Date, playerID string) (*LeaderboardEntry, error) {
	e := &LeaderboardEntry{IsMe: true}
	err := q.db.QueryRow(ctx, rankedCTE+`
		SELECT rnk, pos, display_name, is_guest, score, completed_at FROM ranked WHERE player_id = $2`,
		dateArg(date), playerID).Scan(&e.Rank, &e.Position, &e.DisplayName, &e.IsGuest, &e.Score, &e.CompletedAt)
	return e, notFound(err)
}

// AdjacentDates returns the nearest published dates before and after date.
func (q *Queries) AdjacentDates(ctx context.Context, date, today gametime.Date) (prev, next *gametime.Date, err error) {
	var p, n *time.Time
	err = q.db.QueryRow(ctx, `
		SELECT (SELECT max(game_date) FROM daily_assignments WHERE game_date < $1),
		       (SELECT min(game_date) FROM daily_assignments WHERE game_date > $1 AND game_date <= $2)`,
		dateArg(date), dateArg(today)).Scan(&p, &n)
	if err != nil {
		return nil, nil, err
	}
	if p != nil {
		d := gametime.FromTime(*p)
		prev = &d
	}
	if n != nil {
		d := gametime.FromTime(*n)
		next = &d
	}
	return prev, next, nil
}

// --- statistics ------------------------------------------------------------

// OfficialDates returns every game date on which the player solved the official daily mystery.
func (q *Queries) OfficialDates(ctx context.Context, playerID string) ([]gametime.Date, error) {
	rows, err := q.db.Query(ctx, `SELECT completed_game_date FROM attempts WHERE player_id = $1 AND official ORDER BY 1`, playerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []gametime.Date
	for rows.Next() {
		var t time.Time
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, gametime.FromTime(t))
	}
	return out, rows.Err()
}

// StatTotals aggregates a player's results (tutorial excluded).
type StatTotals struct {
	Solved       int
	DailySolved  int
	GaveUp       int
	InProgress   int
	TotalGuesses int
	AverageScore *float64
	BestScore    *int
	Distribution map[int]int // score → count; 10 means "10 or more"
}

// GetStatTotals computes the totals for a player.
func (q *Queries) GetStatTotals(ctx context.Context, playerID string) (*StatTotals, error) {
	s := &StatTotals{Distribution: map[int]int{}}
	err := q.db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE a.status = 'solved'),
		       count(*) FILTER (WHERE a.official),
		       count(*) FILTER (WHERE a.status = 'gave_up'),
		       count(*) FILTER (WHERE a.status = 'in_progress'),
		       COALESCE(sum(a.guess_count), 0),
		       (avg(a.guess_count) FILTER (WHERE a.status = 'solved'))::float8,
		       min(a.guess_count) FILTER (WHERE a.status = 'solved')
		FROM attempts a JOIN mysteries m ON m.id = a.mystery_id
		WHERE a.player_id = $1 AND m.kind = 'daily'`, playerID).
		Scan(&s.Solved, &s.DailySolved, &s.GaveUp, &s.InProgress, &s.TotalGuesses, &s.AverageScore, &s.BestScore)
	if err != nil {
		return nil, err
	}
	rows, err := q.db.Query(ctx, `
		SELECT LEAST(a.guess_count, 10), count(*)
		FROM attempts a JOIN mysteries m ON m.id = a.mystery_id
		WHERE a.player_id = $1 AND m.kind = 'daily' AND a.status = 'solved' GROUP BY 1`, playerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var score, n int
		if err := rows.Scan(&score, &n); err != nil {
			return nil, err
		}
		s.Distribution[score] = n
	}
	return s, rows.Err()
}

// HistoryItem is one finished or running attempt in the player's history.
type HistoryItem struct {
	Number      int
	GameDate    gametime.Date
	Title       string
	Status      string
	Score       int
	Official    bool
	CompletedAt *time.Time
}

// ListHistory returns the player's most recent results.
func (q *Queries) ListHistory(ctx context.Context, playerID string, limit int) ([]HistoryItem, error) {
	rows, err := q.db.Query(ctx, `
		SELECT d.number, d.game_date, m.title, a.status, a.guess_count, a.official, a.completed_at
		FROM attempts a
		JOIN mysteries m ON m.id = a.mystery_id
		JOIN daily_assignments d ON d.mystery_id = m.id
		WHERE a.player_id = $1 AND m.kind = 'daily'
		ORDER BY COALESCE(a.completed_at, a.started_at) DESC LIMIT $2`, playerID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HistoryItem{}
	for rows.Next() {
		var h HistoryItem
		var gd time.Time
		if err := rows.Scan(&h.Number, &gd, &h.Title, &h.Status, &h.Score, &h.Official, &h.CompletedAt); err != nil {
			return nil, err
		}
		h.GameDate = gametime.FromTime(gd)
		out = append(out, h)
	}
	return out, rows.Err()
}
