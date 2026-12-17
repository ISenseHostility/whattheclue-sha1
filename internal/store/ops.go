package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/isensehostility/whattheclue/internal/gametime"
)

// --- generation jobs -------------------------------------------------------

// Job is a mystery generation job.
type Job struct {
	ID              string     `json:"id"`
	Status          string     `json:"status"`
	Trigger         string     `json:"trigger"`
	Category        *string    `json:"category"`
	Instructions    *string    `json:"instructions"`
	SourceMysteryID *string    `json:"source_mystery_id"`
	Attempts        int        `json:"attempts"`
	MaxAttempts     int        `json:"max_attempts"`
	RunAfter        time.Time  `json:"run_after"`
	LastError       *string    `json:"last_error"`
	Outcome         *string    `json:"outcome"`
	ResultMysteryID *string    `json:"result_mystery_id"`
	RequestedBy     *string    `json:"-"`
	CreatedAt       time.Time  `json:"created_at"`
	StartedAt       *time.Time `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	CostUSD         float64    `json:"cost_usd"`
}

const jobCols = `id, status, trigger, category, instructions, source_mystery_id, attempts, max_attempts, run_after,
	last_error, outcome, result_mystery_id, requested_by, created_at, started_at, finished_at`

func scanJob(row pgx.Row, extra ...any) (*Job, error) {
	j := &Job{}
	dest := []any{&j.ID, &j.Status, &j.Trigger, &j.Category, &j.Instructions, &j.SourceMysteryID, &j.Attempts, &j.MaxAttempts,
		&j.RunAfter, &j.LastError, &j.Outcome, &j.ResultMysteryID, &j.RequestedBy, &j.CreatedAt, &j.StartedAt, &j.FinishedAt}
	if err := row.Scan(append(dest, extra...)...); err != nil {
		return nil, notFound(err)
	}
	return j, nil
}

// EnqueueJob queues a generation job.
func (q *Queries) EnqueueJob(ctx context.Context, trigger string, category, instructions, sourceMysteryID, requestedBy *string, maxAttempts int, now time.Time) (string, error) {
	var id string
	err := q.db.QueryRow(ctx, `
		INSERT INTO generation_jobs (trigger, category, instructions, source_mystery_id, requested_by, max_attempts, run_after, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7) RETURNING id`,
		trigger, category, instructions, sourceMysteryID, requestedBy, maxAttempts, now).Scan(&id)
	return id, err
}

// ClaimJob atomically takes the next runnable job. A job whose worker died is
// picked up again once its lease expires; SKIP LOCKED keeps two instances from
// ever claiming the same job.
func (q *Queries) ClaimJob(ctx context.Context, workerID string, now time.Time, lease time.Duration) (*Job, error) {
	// Jobs that ran out of attempts while their worker was gone are closed first.
	if _, err := q.db.Exec(ctx, `
		UPDATE generation_jobs SET status = 'failed', finished_at = $1, lease_until = NULL,
		       last_error = COALESCE(last_error, 'worker stopped responding')
		WHERE status = 'running' AND lease_until < $1 AND attempts >= max_attempts`, now); err != nil {
		return nil, err
	}
	return scanJob(q.db.QueryRow(ctx, `
		UPDATE generation_jobs SET status = 'running', attempts = attempts + 1, lease_until = $2, worker_id = $3,
		       started_at = COALESCE(started_at, $1)
		WHERE id = (
		    SELECT id FROM generation_jobs
		    WHERE (status = 'queued' AND run_after <= $1) OR (status = 'running' AND lease_until < $1)
		    ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED
		) RETURNING `+jobCols, now, now.Add(lease), workerID))
}

// ExtendJobLease keeps a long-running job owned by its worker.
func (q *Queries) ExtendJobLease(ctx context.Context, id, workerID string, until time.Time) (bool, error) {
	tag, err := q.db.Exec(ctx, `UPDATE generation_jobs SET lease_until = $3 WHERE id = $1 AND worker_id = $2 AND status = 'running'`, id, workerID, until)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// CompleteJob marks a job finished; it only succeeds for the owning worker.
func (q *Queries) CompleteJob(ctx context.Context, id, workerID, outcome string, mysteryID *string, now time.Time) (bool, error) {
	tag, err := q.db.Exec(ctx, `
		UPDATE generation_jobs SET status = 'succeeded', outcome = $3, result_mystery_id = $4, finished_at = $5, lease_until = NULL
		WHERE id = $1 AND worker_id = $2 AND status = 'running'`, id, workerID, outcome, mysteryID, now)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// FailJob records a failure and either requeues the job (with backoff) or closes it.
func (q *Queries) FailJob(ctx context.Context, id, workerID, message string, retryAt, now time.Time) error {
	_, err := q.db.Exec(ctx, `
		UPDATE generation_jobs SET
		    status = CASE WHEN attempts < max_attempts THEN 'queued' ELSE 'failed' END,
		    run_after = CASE WHEN attempts < max_attempts THEN $4 ELSE run_after END,
		    finished_at = CASE WHEN attempts < max_attempts THEN NULL ELSE $5::timestamptz END,
		    last_error = $3, lease_until = NULL
		WHERE id = $1 AND worker_id = $2 AND status = 'running'`, id, workerID, message, retryAt, now)
	return err
}

// ReleaseJob returns a claimed job to the queue without counting the attempt
// (used when work is postponed, e.g. the AI budget is exhausted or on shutdown).
func (q *Queries) ReleaseJob(ctx context.Context, id, workerID, reason string, runAfter time.Time) error {
	_, err := q.db.Exec(ctx, `
		UPDATE generation_jobs SET status = 'queued', attempts = GREATEST(attempts - 1, 0), run_after = $4,
		       last_error = $3, lease_until = NULL
		WHERE id = $1 AND worker_id = $2 AND status = 'running'`, id, workerID, reason, runAfter)
	return err
}

// RetryJob requeues a failed or cancelled job.
func (q *Queries) RetryJob(ctx context.Context, id string, now time.Time) error {
	tag, err := q.db.Exec(ctx, `
		UPDATE generation_jobs SET status = 'queued', attempts = 0, run_after = $2, finished_at = NULL, last_error = NULL
		WHERE id = $1 AND status IN ('failed', 'cancelled')`, id, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CancelJob cancels a queued job.
func (q *Queries) CancelJob(ctx context.Context, id string, now time.Time) error {
	tag, err := q.db.Exec(ctx, `UPDATE generation_jobs SET status = 'cancelled', finished_at = $2 WHERE id = $1 AND status = 'queued'`, id, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListJobs returns the most recent jobs with their accumulated AI cost.
func (q *Queries) ListJobs(ctx context.Context, limit int) ([]Job, error) {
	rows, err := q.db.Query(ctx, `
		SELECT `+jobCols+`, COALESCE((SELECT sum(u.cost_usd) FROM ai_usage u WHERE u.job_id = j.id), 0)::float8
		FROM generation_jobs j ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		var cost float64
		j, err := scanJob(rows, &cost)
		if err != nil {
			return nil, err
		}
		j.CostUSD = cost
		out = append(out, *j)
	}
	return out, rows.Err()
}

// JobCounts returns the number of jobs per status.
func (q *Queries) JobCounts(ctx context.Context) (map[string]int, error) {
	rows, err := q.db.Query(ctx, `SELECT status, count(*) FROM generation_jobs GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			return nil, err
		}
		out[s] = n
	}
	return out, rows.Err()
}

// --- AI usage --------------------------------------------------------------

// UsageRecord is one AI API request.
type UsageRecord struct {
	UsageDate        gametime.Date
	Provider         string
	Purpose          string
	Model            string
	Effort           string
	InputTokens      int64
	OutputTokens     int64
	ThinkingTokens   int64
	CacheWriteTokens int64
	CacheReadTokens  int64
	CostUSD          float64
	LatencyMS        int
	Success          bool
	ErrorKind        string
	HTTPStatus       int
	RequestID        string
	IsFallback       bool
	JobID            *string
	MysteryID        *string
}

// InsertUsage records an AI request.
func (q *Queries) InsertUsage(ctx context.Context, u UsageRecord) error {
	_, err := q.db.Exec(ctx, `
		INSERT INTO ai_usage (usage_date, provider, purpose, model, effort, input_tokens, output_tokens, thinking_tokens,
		    cache_write_tokens, cache_read_tokens, cost_usd, latency_ms, success, error_kind, http_status, request_id,
		    is_fallback, job_id, mystery_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)`,
		dateArg(u.UsageDate), u.Provider, u.Purpose, u.Model, u.Effort, u.InputTokens, u.OutputTokens, u.ThinkingTokens,
		u.CacheWriteTokens, u.CacheReadTokens, u.CostUSD, u.LatencyMS, u.Success, u.ErrorKind, u.HTTPStatus, u.RequestID,
		u.IsFallback, u.JobID, u.MysteryID)
	return err
}

// AttachUsageToMystery links the usage rows of a job to the mystery it produced.
func (q *Queries) AttachUsageToMystery(ctx context.Context, jobID, mysteryID string) error {
	_, err := q.db.Exec(ctx, `UPDATE ai_usage SET mystery_id = $2 WHERE job_id = $1 AND mystery_id IS NULL`, jobID, mysteryID)
	return err
}

// SpendOn returns the total AI cost on a date and the part spent on generation work.
func (q *Queries) SpendOn(ctx context.Context, date gametime.Date) (total, generation float64, err error) {
	err = q.db.QueryRow(ctx, `
		SELECT COALESCE(sum(cost_usd), 0)::float8,
		       COALESCE(sum(cost_usd) FILTER (WHERE purpose NOT LIKE 'evaluation%'), 0)::float8
		FROM ai_usage WHERE usage_date = $1`, dateArg(date)).Scan(&total, &generation)
	return total, generation, err
}

// UsageDashboard is the aggregate shown on the admin AI dashboard.
type UsageDashboard struct {
	SpendToday        float64          `json:"spend_today_usd"`
	SpendMonth        float64          `json:"spend_month_usd"`
	Daily             []DailySpend     `json:"daily"`
	ByModel           []ModelUsage     `json:"by_model"`
	Latency           []LatencyStat    `json:"latency"`
	CacheHitRate      float64          `json:"cache_hit_rate"`
	EvalCacheHitRate  float64          `json:"evaluation_cache_hit_rate"`
	Requests30d       int              `json:"requests_30d"`
	Failures24h       int              `json:"failures_24h"`
	Failures30d       int              `json:"failures_30d"`
	FailureKinds      []FailureKind    `json:"failure_kinds"`
	RecentFailures    []FailureRow     `json:"recent_failures"`
	EvalRequests30d   int              `json:"evaluation_requests_30d"`
	Guesses30d        int              `json:"guesses_30d"`
	AvgCostPerGuess   float64          `json:"avg_cost_per_guess_usd"`
	AvgCostPerEvalReq float64          `json:"avg_cost_per_evaluation_request_usd"`
	GenerationCosts   []GenerationCost `json:"generation_costs"`
}

// DailySpend is the cost of one day.
type DailySpend struct {
	Date     string  `json:"date"`
	CostUSD  float64 `json:"cost_usd"`
	Requests int     `json:"requests"`
}

// ModelUsage aggregates tokens per model and purpose.
type ModelUsage struct {
	Model            string  `json:"model"`
	Purpose          string  `json:"purpose"`
	Requests         int     `json:"requests"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	ThinkingTokens   int64   `json:"thinking_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CostUSD          float64 `json:"cost_usd"`
}

// LatencyStat holds response-time percentiles for a purpose.
type LatencyStat struct {
	Purpose string  `json:"purpose"`
	Count   int     `json:"count"`
	AvgMS   float64 `json:"avg_ms"`
	P50MS   float64 `json:"p50_ms"`
	P95MS   float64 `json:"p95_ms"`
	P99MS   float64 `json:"p99_ms"`
}

// FailureKind counts failures by kind.
type FailureKind struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// FailureRow is a recent failed request.
type FailureRow struct {
	At         time.Time `json:"at"`
	Purpose    string    `json:"purpose"`
	Model      string    `json:"model"`
	Kind       string    `json:"kind"`
	HTTPStatus int       `json:"http_status"`
	RequestID  string    `json:"request_id"`
}

// GenerationCost is the AI cost that went into one mystery.
type GenerationCost struct {
	MysteryID string  `json:"mystery_id"`
	Title     string  `json:"title"`
	Status    string  `json:"status"`
	Requests  int     `json:"requests"`
	CostUSD   float64 `json:"cost_usd"`
}

// GetUsageDashboard builds the admin AI dashboard.
func (q *Queries) GetUsageDashboard(ctx context.Context, today gametime.Date, now time.Time) (*UsageDashboard, error) {
	d := &UsageDashboard{Daily: []DailySpend{}, ByModel: []ModelUsage{}, Latency: []LatencyStat{}, FailureKinds: []FailureKind{},
		RecentFailures: []FailureRow{}, GenerationCosts: []GenerationCost{}}
	monthStart := gametime.Date{Year: today.Year, Month: today.Month, Day: 1}
	since := today.AddDays(-29)

	var cacheRead, cacheDenominator, evalRead, evalDenominator int64
	err := q.db.QueryRow(ctx, `
		SELECT COALESCE(sum(cost_usd) FILTER (WHERE usage_date = $1), 0)::float8,
		       COALESCE(sum(cost_usd) FILTER (WHERE usage_date >= $2), 0)::float8,
		       count(*) FILTER (WHERE usage_date >= $3),
		       count(*) FILTER (WHERE NOT success AND created_at > $4::timestamptz - interval '24 hours'),
		       count(*) FILTER (WHERE NOT success AND usage_date >= $3),
		       COALESCE(sum(cache_read_tokens) FILTER (WHERE usage_date >= $3), 0),
		       COALESCE(sum(input_tokens + cache_read_tokens + cache_write_tokens) FILTER (WHERE usage_date >= $3), 0),
		       COALESCE(sum(cache_read_tokens) FILTER (WHERE usage_date >= $3 AND purpose LIKE 'evaluation%'), 0),
		       COALESCE(sum(input_tokens + cache_read_tokens + cache_write_tokens) FILTER (WHERE usage_date >= $3 AND purpose LIKE 'evaluation%'), 0),
		       count(*) FILTER (WHERE usage_date >= $3 AND purpose LIKE 'evaluation%' AND success),
		       COALESCE(sum(cost_usd) FILTER (WHERE usage_date >= $3 AND purpose LIKE 'evaluation%'), 0)::float8
		FROM ai_usage WHERE usage_date >= LEAST($2, $3)`,
		dateArg(today), dateArg(monthStart), dateArg(since), now).
		Scan(&d.SpendToday, &d.SpendMonth, &d.Requests30d, &d.Failures24h, &d.Failures30d,
			&cacheRead, &cacheDenominator, &evalRead, &evalDenominator, &d.EvalRequests30d, &d.AvgCostPerEvalReq)
	if err != nil {
		return nil, err
	}
	evalCost := d.AvgCostPerEvalReq
	if cacheDenominator > 0 {
		d.CacheHitRate = float64(cacheRead) / float64(cacheDenominator)
	}
	if evalDenominator > 0 {
		d.EvalCacheHitRate = float64(evalRead) / float64(evalDenominator)
	}
	if d.EvalRequests30d > 0 {
		d.AvgCostPerEvalReq = evalCost / float64(d.EvalRequests30d)
	} else {
		d.AvgCostPerEvalReq = 0
	}
	if err := q.db.QueryRow(ctx, `SELECT count(*) FROM guesses WHERE created_at > $1::timestamptz - interval '30 days'`, now).Scan(&d.Guesses30d); err != nil {
		return nil, err
	}
	if d.Guesses30d > 0 {
		d.AvgCostPerGuess = evalCost / float64(d.Guesses30d)
	}

	rows, err := q.db.Query(ctx, `
		SELECT to_char(usage_date, 'YYYY-MM-DD'), sum(cost_usd)::float8, count(*)
		FROM ai_usage WHERE usage_date >= $1 GROUP BY usage_date ORDER BY usage_date`, dateArg(since))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r DailySpend
		if err := rows.Scan(&r.Date, &r.CostUSD, &r.Requests); err != nil {
			rows.Close()
			return nil, err
		}
		d.Daily = append(d.Daily, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = q.db.Query(ctx, `
		SELECT model, purpose, count(*), sum(input_tokens), sum(output_tokens), sum(thinking_tokens),
		       sum(cache_write_tokens), sum(cache_read_tokens), sum(cost_usd)::float8
		FROM ai_usage WHERE usage_date >= $1 GROUP BY model, purpose ORDER BY sum(cost_usd) DESC, model, purpose`, dateArg(since))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m ModelUsage
		if err := rows.Scan(&m.Model, &m.Purpose, &m.Requests, &m.InputTokens, &m.OutputTokens, &m.ThinkingTokens,
			&m.CacheWriteTokens, &m.CacheReadTokens, &m.CostUSD); err != nil {
			rows.Close()
			return nil, err
		}
		d.ByModel = append(d.ByModel, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = q.db.Query(ctx, `
		SELECT purpose, count(*), avg(latency_ms)::float8,
		       percentile_cont(0.5) WITHIN GROUP (ORDER BY latency_ms)::float8,
		       percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms)::float8,
		       percentile_cont(0.99) WITHIN GROUP (ORDER BY latency_ms)::float8
		FROM ai_usage WHERE usage_date >= $1 AND success GROUP BY purpose ORDER BY purpose`, dateArg(since))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var l LatencyStat
		if err := rows.Scan(&l.Purpose, &l.Count, &l.AvgMS, &l.P50MS, &l.P95MS, &l.P99MS); err != nil {
			rows.Close()
			return nil, err
		}
		d.Latency = append(d.Latency, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = q.db.Query(ctx, `
		SELECT error_kind, count(*) FROM ai_usage WHERE NOT success AND usage_date >= $1
		GROUP BY error_kind ORDER BY count(*) DESC`, dateArg(since))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var f FailureKind
		if err := rows.Scan(&f.Kind, &f.Count); err != nil {
			rows.Close()
			return nil, err
		}
		d.FailureKinds = append(d.FailureKinds, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = q.db.Query(ctx, `
		SELECT created_at, purpose, model, error_kind, http_status, request_id
		FROM ai_usage WHERE NOT success ORDER BY created_at DESC LIMIT 20`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var f FailureRow
		if err := rows.Scan(&f.At, &f.Purpose, &f.Model, &f.Kind, &f.HTTPStatus, &f.RequestID); err != nil {
			rows.Close()
			return nil, err
		}
		d.RecentFailures = append(d.RecentFailures, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = q.db.Query(ctx, `
		SELECT m.id, m.title, m.status, count(u.id), COALESCE(sum(u.cost_usd), 0)::float8
		FROM mysteries m JOIN ai_usage u ON u.mystery_id = m.id AND u.purpose NOT LIKE 'evaluation%'
		GROUP BY m.id ORDER BY max(u.created_at) DESC LIMIT 30`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var g GenerationCost
		if err := rows.Scan(&g.MysteryID, &g.Title, &g.Status, &g.Requests, &g.CostUSD); err != nil {
			rows.Close()
			return nil, err
		}
		d.GenerationCosts = append(d.GenerationCosts, g)
	}
	rows.Close()
	return d, rows.Err()
}

// MysteryCounts returns the number of daily mysteries per status and source.
func (q *Queries) MysteryCounts(ctx context.Context) (map[string]int, error) {
	rows, err := q.db.Query(ctx, `
		SELECT status || ':' || source, count(*) FROM mysteries WHERE kind = 'daily' GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// --- audit and operational state ------------------------------------------

// AuditEvent is an administrative action.
type AuditEvent struct {
	ID         int64           `json:"id"`
	At         time.Time       `json:"at"`
	Actor      string          `json:"actor"`
	Action     string          `json:"action"`
	TargetType string          `json:"target_type"`
	TargetID   string          `json:"target_id"`
	Details    json.RawMessage `json:"details"`
}

// InsertAudit records an administrative action.
func (q *Queries) InsertAudit(ctx context.Context, actorID *string, actorName, action, targetType, targetID string, details any) error {
	if details == nil {
		details = map[string]any{}
	}
	_, err := q.db.Exec(ctx, `
		INSERT INTO admin_audit_events (actor_user_id, actor_name, action, target_type, target_id, details)
		VALUES ($1, $2, $3, $4, $5, $6)`, actorID, actorName, action, targetType, targetID, mustJSON(details))
	return err
}

// ListAudit returns the most recent audit events.
func (q *Queries) ListAudit(ctx context.Context, limit int) ([]AuditEvent, error) {
	rows, err := q.db.Query(ctx, `
		SELECT id, created_at, actor_name, action, target_type, target_id, details
		FROM admin_audit_events ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEvent{}
	for rows.Next() {
		var e AuditEvent
		var details []byte
		if err := rows.Scan(&e.ID, &e.At, &e.Actor, &e.Action, &e.TargetType, &e.TargetID, &details); err != nil {
			return nil, err
		}
		e.Details = details
		out = append(out, e)
	}
	return out, rows.Err()
}

// SchedulerState is the last run of a background task.
type SchedulerState struct {
	Name      string     `json:"name"`
	LastRunAt *time.Time `json:"last_run_at"`
	LastOKAt  *time.Time `json:"last_ok_at"`
	LastError string     `json:"last_error"`
	Instance  string     `json:"instance"`
}

// RecordSchedulerRun stores the outcome of a background task run.
func (q *Queries) RecordSchedulerRun(ctx context.Context, name, instance string, now time.Time, runErr error) error {
	msg := ""
	var okAt *time.Time
	if runErr != nil {
		msg = runErr.Error()
		if len(msg) > 500 {
			msg = msg[:500]
		}
	} else {
		okAt = &now
	}
	_, err := q.db.Exec(ctx, `
		INSERT INTO scheduler_state (name, last_run_at, last_ok_at, last_error, instance) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (name) DO UPDATE SET last_run_at = EXCLUDED.last_run_at,
		    last_ok_at = COALESCE(EXCLUDED.last_ok_at, scheduler_state.last_ok_at),
		    last_error = EXCLUDED.last_error, instance = EXCLUDED.instance`, name, now, okAt, msg, instance)
	return err
}

// ListSchedulerState returns the state of all background tasks.
func (q *Queries) ListSchedulerState(ctx context.Context) ([]SchedulerState, error) {
	rows, err := q.db.Query(ctx, `SELECT name, last_run_at, last_ok_at, last_error, instance FROM scheduler_state ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SchedulerState{}
	for rows.Next() {
		var s SchedulerState
		if err := rows.Scan(&s.Name, &s.LastRunAt, &s.LastOKAt, &s.LastError, &s.Instance); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// OperationalCounts are headline numbers for the admin overview.
type OperationalCounts struct {
	Players          int `json:"players"`
	Users            int `json:"users"`
	AttemptsToday    int `json:"attempts_today"`
	SolvedToday      int `json:"solved_today"`
	GuessesToday     int `json:"guesses_today"`
	LeaderboardToday int `json:"leaderboard_today"`
}

// GetOperationalCounts returns headline activity numbers.
func (q *Queries) GetOperationalCounts(ctx context.Context, today gametime.Date) (*OperationalCounts, error) {
	c := &OperationalCounts{}
	err := q.db.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM players),
		       (SELECT count(*) FROM users),
		       (SELECT count(*) FROM attempts WHERE started_game_date = $1),
		       (SELECT count(*) FROM attempts WHERE completed_game_date = $1 AND status = 'solved'),
		       (SELECT count(*) FROM guesses g JOIN attempts a ON a.id = g.attempt_id WHERE a.started_game_date = $1),
		       (SELECT count(*) FROM leaderboard_entries WHERE game_date = $1)`, dateArg(today)).
		Scan(&c.Players, &c.Users, &c.AttemptsToday, &c.SolvedToday, &c.GuessesToday, &c.LeaderboardToday)
	return c, err
}

// CountJobsSince counts jobs with a trigger created at or after since.
func (q *Queries) CountJobsSince(ctx context.Context, trigger string, since time.Time) (int, error) {
	var n int
	err := q.db.QueryRow(ctx, `SELECT count(*) FROM generation_jobs WHERE trigger = $1 AND created_at >= $2`, trigger, since).Scan(&n)
	return n, err
}

// GetJob returns one job.
func (q *Queries) GetJob(ctx context.Context, id string) (*Job, error) {
	return scanJob(q.db.QueryRow(ctx, `SELECT `+jobCols+` FROM generation_jobs WHERE id = $1`, id))
}

// DeleteStaleAuthTokens removes used or long-expired one-time tokens.
func (q *Queries) DeleteStaleAuthTokens(ctx context.Context, now time.Time) (int64, error) {
	tag, err := q.db.Exec(ctx, `DELETE FROM auth_tokens WHERE expires_at < $1 OR used_at IS NOT NULL`, now.Add(-24*time.Hour))
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// DeleteOldUsage removes AI usage rows older than the retention window.
func (q *Queries) DeleteOldUsage(ctx context.Context, before time.Time) (int64, error) {
	tag, err := q.db.Exec(ctx, `DELETE FROM ai_usage WHERE created_at < $1`, before)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
