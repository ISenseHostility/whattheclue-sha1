package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/isensehostility/whattheclue/internal/gametime"
)

// Mystery statuses.
const (
	MysteryPending  = "pending_review"
	MysteryApproved = "approved"
	MysteryRejected = "rejected"
)

// InsertMystery stores a mystery with its fragments and returns its id.
func (q *Queries) InsertMystery(ctx context.Context, m *Mystery, now time.Time) (string, error) {
	if len(m.Generation) == 0 {
		m.Generation = json.RawMessage(`{}`)
	}
	if len(m.Quality) == 0 {
		m.Quality = json.RawMessage(`{}`)
	}
	if m.Kind == "" {
		m.Kind = "daily"
	}
	if m.Language == "" {
		m.Language = "en"
	}
	var approvedAt *time.Time
	if m.Status == MysteryApproved {
		approvedAt = &now
	}
	var id string
	err := q.db.QueryRow(ctx, `
		INSERT INTO mysteries (kind, status, source, title, story, question, difficulty, category, premise_summary,
		                       language, generation, quality, rejection_reason, approved_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $15) RETURNING id`,
		m.Kind, m.Status, m.Source, m.Title, m.Story, m.Question, m.Difficulty, m.Category, m.PremiseSummary,
		m.Language, []byte(m.Generation), []byte(m.Quality), m.RejectionReason, approvedAt, now).Scan(&id)
	if err != nil {
		return "", err
	}
	if err := q.insertFragments(ctx, id, m.Fragments); err != nil {
		return "", err
	}
	return id, nil
}

func (q *Queries) insertFragments(ctx context.Context, mysteryID string, frags []Fragment) error {
	for i, f := range frags {
		opt := f.OptionalFacts
		if opt == nil {
			opt = []string{}
		}
		if _, err := q.db.Exec(ctx, `
			INSERT INTO mystery_fragments (mystery_id, position, body, required_facts, optional_facts, criteria)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			mysteryID, i+1, f.Body, mustJSON(f.RequiredFacts), mustJSON(opt), f.Criteria); err != nil {
			return err
		}
	}
	return nil
}

// ReplaceMysteryContent overwrites the content of an unpublished mystery.
func (q *Queries) ReplaceMysteryContent(ctx context.Context, m *Mystery, now time.Time) error {
	tag, err := q.db.Exec(ctx, `
		UPDATE mysteries SET title = $2, story = $3, question = $4, difficulty = $5, category = $6,
		       premise_summary = $7, updated_at = $8
		WHERE id = $1 AND NOT locked`,
		m.ID, m.Title, m.Story, m.Question, m.Difficulty, m.Category, m.PremiseSummary, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := q.db.Exec(ctx, `DELETE FROM mystery_fragments WHERE mystery_id = $1`, m.ID); err != nil {
		return err
	}
	if _, err := q.db.Exec(ctx, `DELETE FROM guess_evaluations WHERE mystery_id = $1`, m.ID); err != nil {
		return err
	}
	return q.insertFragments(ctx, m.ID, m.Fragments)
}

const mysteryCols = `m.id, m.kind, m.status, m.source, m.title, m.story, m.question, m.difficulty, m.category,
	m.premise_summary, m.language, m.locked, m.generation, m.quality, m.rejection_reason, m.created_at, m.updated_at,
	m.approved_at, d.game_date, d.number`

func scanMystery(row pgx.Row) (*Mystery, error) {
	m := &Mystery{}
	var (
		gd     *time.Time
		gen, q []byte
	)
	if err := row.Scan(&m.ID, &m.Kind, &m.Status, &m.Source, &m.Title, &m.Story, &m.Question, &m.Difficulty, &m.Category,
		&m.PremiseSummary, &m.Language, &m.Locked, &gen, &q, &m.RejectionReason, &m.CreatedAt, &m.UpdatedAt,
		&m.ApprovedAt, &gd, &m.Number); err != nil {
		return nil, notFound(err)
	}
	m.Generation, m.Quality = gen, q
	if gd != nil {
		d := gametime.FromTime(*gd)
		m.GameDate = &d
	}
	return m, nil
}

// GetFragments loads the fragments (with evaluation data) of a mystery.
func (q *Queries) GetFragments(ctx context.Context, mysteryID string) ([]Fragment, error) {
	rows, err := q.db.Query(ctx, `
		SELECT id, position, body, required_facts, optional_facts, criteria
		FROM mystery_fragments WHERE mystery_id = $1 ORDER BY position`, mysteryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Fragment
	for rows.Next() {
		var f Fragment
		var req, opt []byte
		if err := rows.Scan(&f.ID, &f.Position, &f.Body, &req, &opt, &f.Criteria); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(req, &f.RequiredFacts); err != nil {
			return nil, fmt.Errorf("fragment %s required_facts: %w", f.ID, err)
		}
		if err := json.Unmarshal(opt, &f.OptionalFacts); err != nil {
			return nil, fmt.Errorf("fragment %s optional_facts: %w", f.ID, err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetMysteryFull loads a mystery including its solution. Callers must be
// authorised (admin, generator, evaluator); never send the result to a player.
func (q *Queries) GetMysteryFull(ctx context.Context, id string) (*Mystery, error) {
	m, err := scanMystery(q.db.QueryRow(ctx, `
		SELECT `+mysteryCols+` FROM mysteries m LEFT JOIN daily_assignments d ON d.mystery_id = m.id WHERE m.id = $1`, id))
	if err != nil {
		return nil, err
	}
	m.Fragments, err = q.GetFragments(ctx, id)
	return m, err
}

const publicCols = `m.id, m.kind, COALESCE(d.number, 0), d.game_date, m.title, m.story, m.question, m.difficulty,
	(SELECT count(*) FROM mystery_fragments f WHERE f.mystery_id = m.id)`

func scanPublic(row pgx.Row) (*PublicMystery, error) {
	p := &PublicMystery{}
	var gd *time.Time
	if err := row.Scan(&p.ID, &p.Kind, &p.Number, &gd, &p.Title, &p.Story, &p.Question, &p.Difficulty, &p.FragmentCount); err != nil {
		return nil, notFound(err)
	}
	if gd != nil {
		p.GameDate = gametime.FromTime(*gd)
	}
	return p, nil
}

// GetPublishedByDate returns the public part of the mystery scheduled on date,
// but only if that date has already begun (date <= today).
func (q *Queries) GetPublishedByDate(ctx context.Context, date, today gametime.Date) (*PublicMystery, error) {
	return scanPublic(q.db.QueryRow(ctx, `
		SELECT `+publicCols+` FROM daily_assignments d JOIN mysteries m ON m.id = d.mystery_id
		WHERE d.game_date = $1 AND d.game_date <= $2`, dateArg(date), dateArg(today)))
}

// GetPublishedByNumber returns the public part of mystery #number if it is already published.
func (q *Queries) GetPublishedByNumber(ctx context.Context, number int, today gametime.Date) (*PublicMystery, error) {
	return scanPublic(q.db.QueryRow(ctx, `
		SELECT `+publicCols+` FROM daily_assignments d JOIN mysteries m ON m.id = d.mystery_id
		WHERE d.number = $1 AND d.game_date <= $2`, number, dateArg(today)))
}

// GetTutorial returns the public part of the tutorial mystery.
func (q *Queries) GetTutorial(ctx context.Context) (*PublicMystery, error) {
	return scanPublic(q.db.QueryRow(ctx, `
		SELECT `+publicCols+` FROM mysteries m LEFT JOIN daily_assignments d ON d.mystery_id = m.id
		WHERE m.kind = 'tutorial' AND m.status = 'approved'`))
}

// --- scheduling ------------------------------------------------------------

const epochKey = "first_game_date"

// EnsureEpoch fixes the date of mystery #1 the first time it is called and returns it.
func (q *Queries) EnsureEpoch(ctx context.Context, candidate gametime.Date) (gametime.Date, error) {
	if _, err := q.db.Exec(ctx, `INSERT INTO app_meta (key, value) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING`,
		epochKey, candidate.String()); err != nil {
		return gametime.Date{}, err
	}
	var v string
	if err := q.db.QueryRow(ctx, `SELECT value FROM app_meta WHERE key = $1`, epochKey).Scan(&v); err != nil {
		return gametime.Date{}, err
	}
	return gametime.ParseDate(v)
}

// AssignDate schedules a mystery on a date. The puzzle number is derived from
// the date so numbers always follow calendar order. It returns false when the
// date (or the mystery) is already taken.
func (q *Queries) AssignDate(ctx context.Context, date gametime.Date, mysteryID string, by *string, epoch gametime.Date) (bool, error) {
	number := date.DaysSince(epoch) + 1
	if number < 1 {
		return false, fmt.Errorf("date %s is before the first game date %s", date, epoch)
	}
	tag, err := q.db.Exec(ctx, `
		INSERT INTO daily_assignments (game_date, mystery_id, number, assigned_by) VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING`, dateArg(date), mysteryID, number, by)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// Unassign removes a future (unpublished) assignment.
func (q *Queries) Unassign(ctx context.Context, date, today gametime.Date) error {
	tag, err := q.db.Exec(ctx, `DELETE FROM daily_assignments WHERE game_date = $1 AND game_date > $2`, dateArg(date), dateArg(today))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// AssignedDates returns which dates in [from, to] already have a mystery, with its category.
func (q *Queries) AssignedDates(ctx context.Context, from, to gametime.Date) (map[gametime.Date]string, error) {
	rows, err := q.db.Query(ctx, `
		SELECT d.game_date, m.category FROM daily_assignments d JOIN mysteries m ON m.id = d.mystery_id
		WHERE d.game_date BETWEEN $1 AND $2`, dateArg(from), dateArg(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[gametime.Date]string{}
	for rows.Next() {
		var t time.Time
		var cat string
		if err := rows.Scan(&t, &cat); err != nil {
			return nil, err
		}
		out[gametime.FromTime(t)] = cat
	}
	return out, rows.Err()
}

// UnassignedCandidate is an approved mystery waiting for a date.
type UnassignedCandidate struct {
	ID       string
	Category string
}

// UnassignedApproved lists approved daily mysteries without a date, oldest first.
func (q *Queries) UnassignedApproved(ctx context.Context) ([]UnassignedCandidate, error) {
	rows, err := q.db.Query(ctx, `
		SELECT m.id, m.category FROM mysteries m
		WHERE m.kind = 'daily' AND m.status = 'approved'
		  AND NOT EXISTS (SELECT 1 FROM daily_assignments d WHERE d.mystery_id = m.id)
		ORDER BY m.approved_at NULLS LAST, m.created_at, m.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UnassignedCandidate
	for rows.Next() {
		var c UnassignedCandidate
		if err := rows.Scan(&c.ID, &c.Category); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// BufferStatus summarises how many playable days are prepared.
type BufferStatus struct {
	ScheduledAhead     int  `json:"scheduled_ahead"`     // future dates (after today) with a mystery
	ApprovedUnassigned int  `json:"approved_unassigned"` // approved, not yet scheduled
	PendingReview      int  `json:"pending_review"`
	TodayAssigned      bool `json:"today_assigned"`
	ActiveJobs         int  `json:"active_jobs"`
}

// GetBufferStatus computes the buffer state relative to today.
func (q *Queries) GetBufferStatus(ctx context.Context, today gametime.Date) (*BufferStatus, error) {
	b := &BufferStatus{}
	err := q.db.QueryRow(ctx, `
		SELECT
		  (SELECT count(*) FROM daily_assignments WHERE game_date > $1),
		  (SELECT count(*) FROM mysteries m WHERE m.kind = 'daily' AND m.status = 'approved'
		      AND NOT EXISTS (SELECT 1 FROM daily_assignments d WHERE d.mystery_id = m.id)),
		  (SELECT count(*) FROM mysteries WHERE kind = 'daily' AND status = 'pending_review'),
		  EXISTS (SELECT 1 FROM daily_assignments WHERE game_date = $1),
		  (SELECT count(*) FROM generation_jobs WHERE status IN ('queued', 'running'))`, dateArg(today)).
		Scan(&b.ScheduledAhead, &b.ApprovedUnassigned, &b.PendingReview, &b.TodayAssigned, &b.ActiveJobs)
	return b, err
}

// LockPublished marks every mystery whose date has arrived as immutable.
func (q *Queries) LockPublished(ctx context.Context, today gametime.Date) (int64, error) {
	tag, err := q.db.Exec(ctx, `
		UPDATE mysteries m SET locked = true
		FROM daily_assignments d
		WHERE d.mystery_id = m.id AND d.game_date <= $1 AND NOT m.locked`, dateArg(today))
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// RecentSummary is a spoiler-level digest used to steer generation away from repeats.
type RecentSummary struct {
	Title    string `json:"title"`
	Category string `json:"category"`
	Premise  string `json:"premise"`
}

// RecentSummaries returns digests of the most recent non-rejected daily mysteries.
func (q *Queries) RecentSummaries(ctx context.Context, limit int) ([]RecentSummary, error) {
	rows, err := q.db.Query(ctx, `
		SELECT title, category, premise_summary FROM mysteries
		WHERE kind = 'daily' AND status <> 'rejected' ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecentSummary
	for rows.Next() {
		var r RecentSummary
		if err := rows.Scan(&r.Title, &r.Category, &r.Premise); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// TitleExists reports whether a non-rejected mystery already uses the title.
func (q *Queries) TitleExists(ctx context.Context, title string) (bool, error) {
	var exists bool
	err := q.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mysteries WHERE lower(title) = lower($1) AND status <> 'rejected')`, title).Scan(&exists)
	return exists, err
}

// SetMysteryStatus changes the review status of an unpublished mystery.
func (q *Queries) SetMysteryStatus(ctx context.Context, id, status string, reason *string, by *string, now time.Time) error {
	var approvedAt *time.Time
	if status == MysteryApproved {
		approvedAt = &now
	}
	tag, err := q.db.Exec(ctx, `
		UPDATE mysteries SET status = $2, rejection_reason = $3, approved_at = $4, approved_by = $5, updated_at = $6
		WHERE id = $1 AND NOT locked AND kind = 'daily'`, id, status, reason, approvedAt, by, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetMysteryQuality stores the latest quality assessment and generation metadata.
func (q *Queries) SetMysteryQuality(ctx context.Context, id string, quality, generation []byte) error {
	_, err := q.db.Exec(ctx, `UPDATE mysteries SET quality = $2, generation = $3 WHERE id = $1`, id, quality, generation)
	return err
}

// MysteryListItem is a row in the admin mystery list.
type MysteryListItem struct {
	ID         string          `json:"id"`
	Status     string          `json:"status"`
	Source     string          `json:"source"`
	Kind       string          `json:"kind"`
	Title      string          `json:"title"`
	Category   string          `json:"category"`
	Difficulty int             `json:"difficulty"`
	Locked     bool            `json:"locked"`
	CreatedAt  time.Time       `json:"created_at"`
	GameDate   *string         `json:"game_date"`
	Number     *int            `json:"number"`
	Quality    json.RawMessage `json:"quality"`
	CostUSD    float64         `json:"generation_cost_usd"`
	Reason     *string         `json:"rejection_reason"`
}

// ListMysteries returns a page of mysteries for the admin interface.
func (q *Queries) ListMysteries(ctx context.Context, status string, limit, offset int) ([]MysteryListItem, int, error) {
	args := []any{}
	where := []string{"true"}
	switch status {
	case "", "all":
	case "scheduled":
		where = append(where, "d.game_date IS NOT NULL AND NOT m.locked")
	case "published":
		where = append(where, "m.locked")
	case "unscheduled":
		where = append(where, "m.status = 'approved' AND d.game_date IS NULL AND m.kind = 'daily'")
	default:
		args = append(args, status)
		where = append(where, "m.status = $"+strconv.Itoa(len(args)))
	}
	cond := strings.Join(where, " AND ")
	var total int
	if err := q.db.QueryRow(ctx, `SELECT count(*) FROM mysteries m LEFT JOIN daily_assignments d ON d.mystery_id = m.id WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, limit, offset)
	rows, err := q.db.Query(ctx, `
		SELECT m.id, m.status, m.source, m.kind, m.title, m.category, m.difficulty, m.locked, m.created_at,
		       to_char(d.game_date, 'YYYY-MM-DD'), d.number, m.quality, m.rejection_reason,
		       COALESCE((SELECT sum(u.cost_usd) FROM ai_usage u WHERE u.mystery_id = m.id), 0)::float8
		FROM mysteries m LEFT JOIN daily_assignments d ON d.mystery_id = m.id
		WHERE `+cond+`
		ORDER BY d.game_date DESC NULLS FIRST, m.created_at DESC
		LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []MysteryListItem{}
	for rows.Next() {
		var it MysteryListItem
		var quality []byte
		if err := rows.Scan(&it.ID, &it.Status, &it.Source, &it.Kind, &it.Title, &it.Category, &it.Difficulty, &it.Locked,
			&it.CreatedAt, &it.GameDate, &it.Number, &quality, &it.Reason, &it.CostUSD); err != nil {
			return nil, 0, err
		}
		it.Quality = quality
		out = append(out, it)
	}
	return out, total, rows.Err()
}

// Review is a stored quality assessment.
type Review struct {
	ID            string          `json:"id"`
	Round         int             `json:"round"`
	Stage         string          `json:"stage"`
	Verdict       *string         `json:"verdict"`
	Details       json.RawMessage `json:"details"`
	Model         *string         `json:"model"`
	PromptVersion *string         `json:"prompt_version"`
	CreatedAt     time.Time       `json:"created_at"`
}

// InsertReview stores a review of a mystery.
func (q *Queries) InsertReview(ctx context.Context, mysteryID string, jobID *string, r Review) error {
	_, err := q.db.Exec(ctx, `
		INSERT INTO mystery_reviews (mystery_id, job_id, round, stage, verdict, details, model, prompt_version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		mysteryID, jobID, r.Round, r.Stage, r.Verdict, []byte(r.Details), r.Model, r.PromptVersion)
	return err
}

// ListReviews returns the reviews of a mystery, oldest first.
func (q *Queries) ListReviews(ctx context.Context, mysteryID string) ([]Review, error) {
	rows, err := q.db.Query(ctx, `
		SELECT id, round, stage, verdict, details, model, prompt_version, created_at
		FROM mystery_reviews WHERE mystery_id = $1 ORDER BY created_at, round`, mysteryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Review{}
	for rows.Next() {
		var r Review
		var details []byte
		if err := rows.Scan(&r.ID, &r.Round, &r.Stage, &r.Verdict, &details, &r.Model, &r.PromptVersion, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Details = details
		out = append(out, r)
	}
	return out, rows.Err()
}

// ScheduleRow is one day in the admin schedule view.
type ScheduleRow struct {
	Date       string  `json:"date"`
	Number     *int    `json:"number"`
	MysteryID  *string `json:"mystery_id"`
	Title      *string `json:"title"`
	Category   *string `json:"category"`
	Difficulty *int    `json:"difficulty"`
	Locked     bool    `json:"locked"`
}

// Schedule returns one row per date in [from, to], including empty days.
func (q *Queries) Schedule(ctx context.Context, from, to gametime.Date) ([]ScheduleRow, error) {
	return q.schedule(ctx, from, to, false)
}

// ScheduleWithPinned is Schedule plus every later date that already has a
// mystery pinned to it, so a mystery scheduled far ahead stays visible.
func (q *Queries) ScheduleWithPinned(ctx context.Context, from, to gametime.Date) ([]ScheduleRow, error) {
	return q.schedule(ctx, from, to, true)
}

func (q *Queries) schedule(ctx context.Context, from, to gametime.Date, pinned bool) ([]ScheduleRow, error) {
	rows, err := q.db.Query(ctx, `
		SELECT to_char(g.day, 'YYYY-MM-DD'), d.number, m.id, m.title, m.category, m.difficulty, COALESCE(m.locked, false)
		FROM generate_series($1::date,
		         CASE WHEN $3 THEN GREATEST($2::date, (SELECT max(game_date) FROM daily_assignments)) ELSE $2::date END,
		         interval '1 day') AS g(day)
		LEFT JOIN daily_assignments d ON d.game_date = g.day::date
		LEFT JOIN mysteries m ON m.id = d.mystery_id
		WHERE g.day <= $2::date OR d.game_date IS NOT NULL
		ORDER BY g.day`, dateArg(from), dateArg(to), pinned)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScheduleRow{}
	for rows.Next() {
		var r ScheduleRow
		if err := rows.Scan(&r.Date, &r.Number, &r.MysteryID, &r.Title, &r.Category, &r.Difficulty, &r.Locked); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CountBySource counts non-rejected mysteries from a source (used to seed once).
func (q *Queries) CountBySource(ctx context.Context, source string) (int, error) {
	var n int
	err := q.db.QueryRow(ctx, `SELECT count(*) FROM mysteries WHERE source = $1`, source).Scan(&n)
	return n, err
}
