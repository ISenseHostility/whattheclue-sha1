// Package scheduler runs the background work of WhatTheClue: assigning
// approved mysteries to dates, keeping the buffer of future mysteries full,
// executing generation jobs, locking published mysteries and housekeeping.
// All coordination goes through PostgreSQL (advisory locks and job leases), so
// overlapping instances during a rolling deploy never do the same work twice.
package scheduler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/isensehostility/whattheclue/internal/ai"
	"github.com/isensehostility/whattheclue/internal/config"
	"github.com/isensehostility/whattheclue/internal/db"
	"github.com/isensehostility/whattheclue/internal/gametime"
	"github.com/isensehostility/whattheclue/internal/generator"
	"github.com/isensehostility/whattheclue/internal/store"
)

// Budgeter reports whether background generation may spend money.
type Budgeter interface {
	Budget(ctx context.Context) (ai.BudgetStatus, error)
}

// Runner is the generation pipeline.
type Runner interface {
	Run(ctx context.Context, in generator.Input) (*generator.Outcome, error)
}

// Scheduler owns the background loops.
type Scheduler struct {
	st       *store.Store
	cfg      *config.Config
	cal      gametime.Calendar
	pipeline Runner
	budget   Budgeter
	log      *slog.Logger
	instance string
	wake     chan struct{}
	lease    time.Duration

	// OnContentChange is called after mysteries were changed by a job.
	OnContentChange func()

	lastCleanup time.Time
}

// New creates a scheduler.
func New(st *store.Store, cfg *config.Config, cal gametime.Calendar, pipeline Runner, budget Budgeter, log *slog.Logger) *Scheduler {
	if log == nil {
		log = slog.Default()
	}
	host, _ := os.Hostname()
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix)
	return &Scheduler{
		st: st, cfg: cfg, cal: cal, pipeline: pipeline, budget: budget, log: log,
		instance: fmt.Sprintf("%s-%s", host, hex.EncodeToString(suffix)),
		wake:     make(chan struct{}, 1),
		// A job is reclaimed by another worker when its lease is not renewed.
		lease: 2 * time.Minute,
	}
}

// Wake nudges the job workers and the maintenance loop.
func (s *Scheduler) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run blocks until ctx is cancelled.
func (s *Scheduler) Run(ctx context.Context) {
	var wg sync.WaitGroup
	jobWake := make(chan struct{}, s.cfg.GenerationWorkers)
	for i := 0; i < s.cfg.GenerationWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.workerLoop(ctx, jobWake)
		}()
	}
	ticker := time.NewTicker(s.cfg.SchedulerInterval)
	defer ticker.Stop()
	for {
		if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("scheduler tick failed", "error", err)
		}
		for i := 0; i < s.cfg.GenerationWorkers; i++ {
			select {
			case jobWake <- struct{}{}:
			default:
			}
		}
		// Wake up exactly at local midnight so the new day's housekeeping
		// (locking the published mystery, topping up the buffer) is not late.
		untilMidnight := time.Until(s.cal.NextMidnight()) + 500*time.Millisecond
		midnight := time.NewTimer(max(untilMidnight, time.Second))
		select {
		case <-ctx.Done():
			midnight.Stop()
			wg.Wait()
			return
		case <-ticker.C:
		case <-s.wake:
		case <-midnight.C:
		}
		midnight.Stop()
	}
}

// Tick performs one round of maintenance. Only one instance runs it at a time.
func (s *Scheduler) Tick(ctx context.Context) error {
	ran, err := db.TryWithLock(ctx, s.st.Pool, "wtc:scheduler", func(ctx context.Context) error {
		var errs []error
		for _, task := range []struct {
			name string
			fn   func(context.Context) error
		}{
			{"assign_dates", s.AssignDates},
			{"lock_published", s.lockPublished},
			{"replenish_buffer", s.Replenish},
			{"cleanup", s.cleanup},
		} {
			err := task.fn(ctx)
			if recErr := s.st.RecordSchedulerRun(ctx, task.name, s.instance, s.cal.Now(), err); recErr != nil {
				s.log.Warn("record scheduler run", "task", task.name, "error", recErr)
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", task.name, err))
			}
		}
		return errors.Join(errs...)
	})
	if err != nil {
		return err
	}
	if !ran {
		s.log.Debug("scheduler tick skipped: another instance holds the lock")
	}
	return nil
}

// AssignDates gives every open date from today up to the buffer horizon an
// approved mystery, earliest date first. A date never gets two mysteries and a
// mystery never gets two dates (both enforced by unique constraints).
func (s *Scheduler) AssignDates(ctx context.Context) error {
	today := s.cal.Today()
	epoch, err := s.st.EnsureEpoch(ctx, today.AddDays(-s.cfg.SeedBackfillDays))
	if err != nil {
		return err
	}
	from := today
	if s.cfg.SeedBackfillDays > 0 && epoch.Before(today) {
		// Development convenience: give a fresh database an archive to browse.
		from = today.AddDays(-s.cfg.SeedBackfillDays)
		if from.Before(epoch) {
			from = epoch
		}
	}
	to := today.AddDays(s.cfg.BufferDays)
	taken, err := s.st.AssignedDates(ctx, from.AddDays(-2), to)
	if err != nil {
		return err
	}
	pool, err := s.st.UnassignedApproved(ctx)
	if err != nil {
		return err
	}
	assigned := 0
	for d := from; !d.After(to) && len(pool) > 0; d = d.AddDays(1) {
		if _, ok := taken[d]; ok {
			continue
		}
		// Prefer a category that differs from the two days before and the day after.
		avoid := map[string]bool{taken[d.AddDays(-1)]: true, taken[d.AddDays(-2)]: true, taken[d.AddDays(1)]: true}
		pick := 0
		for i, c := range pool {
			if !avoid[c.Category] {
				pick = i
				break
			}
		}
		c := pool[pick]
		ok, err := s.st.AssignDate(ctx, d, c.ID, nil, epoch)
		if err != nil {
			return fmt.Errorf("assign %s: %w", d, err)
		}
		pool = append(pool[:pick], pool[pick+1:]...)
		if ok {
			taken[d] = c.Category
			assigned++
		}
	}
	if assigned > 0 {
		s.log.Info("mysteries scheduled", "count", assigned)
	}
	if _, ok := taken[today]; !ok {
		s.log.Error("no mystery is scheduled for today; approve or generate one in the admin area", "date", today.String())
	}
	return nil
}

func (s *Scheduler) lockPublished(ctx context.Context) error {
	n, err := s.st.LockPublished(ctx, s.cal.Today())
	if err == nil && n > 0 {
		s.log.Info("published mysteries locked", "count", n)
		if s.OnContentChange != nil {
			s.OnContentChange()
		}
	}
	return err
}

// Replenish queues generation jobs until the supply of future mysteries
// (scheduled, approved, awaiting review or already being generated) reaches
// the configured buffer. Generation never happens in response to a visit.
func (s *Scheduler) Replenish(ctx context.Context) error {
	if !s.cfg.GenerationEnabled {
		return nil
	}
	today := s.cal.Today()
	b, err := s.st.GetBufferStatus(ctx, today)
	if err != nil {
		return err
	}
	supply := b.ScheduledAhead + b.ApprovedUnassigned + b.PendingReview + b.ActiveJobs
	need := s.cfg.BufferDays - supply
	if need <= 0 {
		return nil
	}
	if s.budget != nil {
		if st, err := s.budget.Budget(ctx); err == nil && st.GenerationPaused {
			s.log.Warn("buffer is below target but generation is paused by the daily AI budget",
				"missing", need, "spent_usd", st.SpentUSD, "limit_usd", st.LimitUSD)
			return nil
		}
	}
	// A daily cap stops a streak of rejected candidates from burning money.
	startOfDay := today.StartIn(s.cal.Loc)
	created, err := s.st.CountJobsSince(ctx, "buffer", startOfDay)
	if err != nil {
		return err
	}
	allowed := s.cfg.GenerationDailyJobs - created
	if allowed <= 0 {
		s.log.Warn("buffer is below target but today's generation job limit is reached", "missing", need, "limit", s.cfg.GenerationDailyJobs)
		return nil
	}
	n := min(need, allowed)
	for i := 0; i < n; i++ {
		if _, err := s.st.EnqueueJob(ctx, "buffer", nil, nil, nil, nil, s.cfg.GenerationMaxTries, s.cal.Now()); err != nil {
			return err
		}
	}
	s.log.Info("generation jobs queued to refill the buffer", "count", n, "scheduled_ahead", b.ScheduledAhead,
		"approved_unassigned", b.ApprovedUnassigned, "target", s.cfg.BufferDays)
	return nil
}

func (s *Scheduler) cleanup(ctx context.Context) error {
	if time.Since(s.lastCleanup) < time.Hour {
		return nil
	}
	s.lastCleanup = time.Now()
	now := s.cal.Now()
	sessions, err := s.st.DeleteExpiredSessions(ctx, now)
	if err != nil {
		return err
	}
	guests, err := s.st.DeleteStaleGuests(ctx, now, s.cfg.GuestRetentionDays)
	if err != nil {
		return err
	}
	tokens, err := s.st.DeleteStaleAuthTokens(ctx, now)
	if err != nil {
		return err
	}
	usage, err := s.st.DeleteOldUsage(ctx, now.AddDate(0, -13, 0))
	if err != nil {
		return err
	}
	if sessions+guests+tokens+usage > 0 {
		s.log.Info("housekeeping", "expired_sessions", sessions, "stale_guests", guests, "auth_tokens", tokens, "usage_rows", usage)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Job worker
// ---------------------------------------------------------------------------

func (s *Scheduler) workerLoop(ctx context.Context, wake <-chan struct{}) {
	poll := time.NewTicker(15 * time.Second)
	defer poll.Stop()
	for {
		for ctx.Err() == nil {
			worked, err := s.RunOneJob(ctx)
			if err != nil && ctx.Err() == nil {
				s.log.Error("generation worker", "error", err)
				break
			}
			if !worked {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		case <-wake:
		}
	}
}

// RunOneJob claims and executes at most one job. It reports whether a job was run.
func (s *Scheduler) RunOneJob(ctx context.Context) (bool, error) {
	job, err := s.st.ClaimJob(ctx, s.instance, s.cal.Now(), s.lease)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s.process(ctx, job)
	return true, nil
}

func backoff(attempt int) time.Duration {
	switch {
	case attempt <= 1:
		return time.Minute
	case attempt == 2:
		return 5 * time.Minute
	}
	return 20 * time.Minute
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *Scheduler) process(ctx context.Context, job *store.Job) {
	log := s.log.With("job_id", job.ID, "trigger", job.Trigger, "attempt", job.Attempts)
	log.Info("generation job started")

	// Keep the lease alive while the pipeline runs; if the lease is lost the
	// work is abandoned, because another worker now owns the job.
	jobCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var hb sync.WaitGroup
	hb.Add(1)
	go func() {
		defer hb.Done()
		t := time.NewTicker(s.lease / 3)
		defer t.Stop()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-t.C:
				ok, err := s.st.ExtendJobLease(jobCtx, job.ID, s.instance, s.cal.Now().Add(s.lease))
				if err == nil && !ok {
					log.Warn("job lease lost; abandoning work")
					cancel()
					return
				}
			}
		}
	}()
	defer hb.Wait()
	defer cancel()

	// Bookkeeping must still work when the process is shutting down.
	bg, bgCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer bgCancel()

	in := generator.Input{JobID: &job.ID, Category: deref(job.Category), Instructions: deref(job.Instructions)}
	var source *store.Mystery
	if job.Trigger == "revise" {
		if job.SourceMysteryID == nil {
			_ = s.st.FailJob(bg, job.ID, s.instance, "the mystery to revise no longer exists", s.cal.Now(), s.cal.Now())
			return
		}
		m, err := s.st.GetMysteryFull(bg, *job.SourceMysteryID)
		if err != nil || m.Locked || m.Kind != "daily" {
			msg := "the mystery to revise is published or no longer exists"
			// Not retryable: exhaust the attempts.
			_, _ = s.st.Pool.Exec(bg, `UPDATE generation_jobs SET attempts = max_attempts WHERE id = $1`, job.ID)
			_ = s.st.FailJob(bg, job.ID, s.instance, msg, s.cal.Now(), s.cal.Now())
			return
		}
		source = m
		in.Source = generator.FromMystery(m)
		in.IgnoreTitle = m.Title
	}

	out, err := s.pipeline.Run(jobCtx, in)
	now := s.cal.Now()
	if err != nil {
		switch {
		case ctx.Err() != nil:
			_ = s.st.ReleaseJob(bg, job.ID, s.instance, "interrupted by shutdown", now)
			log.Info("generation job released on shutdown")
		case ai.IsBudget(err):
			// Not the job's fault: try again after the next local midnight.
			_ = s.st.ReleaseJob(bg, job.ID, s.instance, "postponed: daily AI budget reached", s.cal.NextMidnight().Add(time.Minute))
			log.Warn("generation job postponed: daily AI budget reached")
		default:
			msg := "generation failed: " + ai.KindOf(err)
			if ai.KindOf(err) == "" {
				msg = "generation failed: " + truncate(err.Error(), 300)
			}
			_ = s.st.FailJob(bg, job.ID, s.instance, msg, now.Add(backoff(job.Attempts)), now)
			log.Warn("generation job failed", "error_kind", ai.KindOf(err), "error", truncate(err.Error(), 300))
		}
		return
	}

	outcome, mysteryID, err := s.persist(bg, job, source, out, now)
	if err != nil {
		_ = s.st.FailJob(bg, job.ID, s.instance, "could not store the result: "+truncate(err.Error(), 300), now.Add(backoff(job.Attempts)), now)
		log.Error("generation result could not be stored", "error", err)
		return
	}
	log.Info("generation job finished", "outcome", outcome, "mystery_id", deref(mysteryID), "rounds", out.Rounds, "reason", truncate(out.Reason, 200))
	if s.OnContentChange != nil {
		s.OnContentChange()
	}
	s.Wake() // schedule the new mystery right away
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Job outcomes.
const (
	OutcomeApproved = "approved"
	OutcomePending  = "pending_review"
	OutcomeRejected = "rejected"
	OutcomeRevised  = "revised"
	OutcomeKept     = "revision_rejected"
)

func (s *Scheduler) persist(ctx context.Context, job *store.Job, source *store.Mystery, out *generator.Outcome, now time.Time) (string, *string, error) {
	quality, _ := json.Marshal(out.Quality)
	generation, _ := json.Marshal(out.Generation)
	var outcome string
	var mysteryID *string
	err := s.st.Tx(ctx, func(q *store.Queries) error {
		if source != nil {
			id := source.ID
			mysteryID = &id
			outcome = OutcomeKept
			if out.Approved {
				m := out.Candidate.ToMystery(source.Status, source.Source)
				m.ID = source.ID
				if err := q.ReplaceMysteryContent(ctx, m, now); err != nil {
					return err
				}
				if err := q.SetMysteryQuality(ctx, source.ID, quality, generation); err != nil {
					return err
				}
				outcome = OutcomeRevised
			}
		} else {
			status := store.MysteryRejected
			outcome = OutcomeRejected
			cand := out.Candidate
			switch {
			case out.Approved && s.cfg.AutoApprove:
				status, outcome = store.MysteryApproved, OutcomeApproved
			case out.Approved:
				status, outcome = store.MysteryPending, OutcomePending
			default:
				cand = cand.StorageCopy()
			}
			m := cand.ToMystery(status, "ai")
			m.Generation, m.Quality = generation, quality
			if !out.Approved {
				reason := truncate(out.Reason, 1000)
				m.RejectionReason = &reason
			}
			id, err := q.InsertMystery(ctx, m, now)
			if err != nil {
				return err
			}
			mysteryID = &id
			if err := q.AttachUsageToMystery(ctx, job.ID, id); err != nil {
				return err
			}
		}
		for _, r := range out.Reviews {
			if err := q.InsertReview(ctx, *mysteryID, &job.ID, r); err != nil {
				return err
			}
		}
		ok, err := q.CompleteJob(ctx, job.ID, s.instance, outcome, mysteryID, now)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("job is no longer owned by this worker")
		}
		return nil
	})
	return outcome, mysteryID, err
}
