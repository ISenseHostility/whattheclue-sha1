package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/isensehostility/whattheclue/internal/ai"
	"github.com/isensehostility/whattheclue/internal/config"
	"github.com/isensehostility/whattheclue/internal/db"
	"github.com/isensehostility/whattheclue/internal/evaluator"
	"github.com/isensehostility/whattheclue/internal/gametime"
	"github.com/isensehostility/whattheclue/internal/generator"
	"github.com/isensehostility/whattheclue/internal/store"
)

func (s *Server) audit(r *http.Request, c *reqCtx, q *store.Queries, action, targetType, targetID string, details any) error {
	u := c.user()
	return q.InsertAudit(r.Context(), &u.ID, u.Username, action, targetType, targetID, details)
}

func (s *Server) contentChanged() {
	s.game.InvalidateCache()
	if s.sched != nil {
		s.sched.Wake()
	}
}

type modelView struct {
	Model     string `json:"model"`
	Effort    string `json:"effort"`
	MaxTokens int    `json:"max_tokens"`
}

func (s *Server) aiConfigView() map[string]any {
	mv := func(m config.ModelConfig) modelView { return modelView{m.Model, m.Effort, m.MaxTokens} }
	out := map[string]any{
		"provider":                   s.cfg.AIProvider,
		"generation":                 mv(s.cfg.Generation),
		"validation":                 mv(s.cfg.Validation),
		"evaluation":                 mv(s.cfg.Evaluation),
		"fallback_enabled":           s.cfg.FallbackEnabled,
		"prompt_caching_enabled":     s.cfg.PromptCaching,
		"evaluation_cache_enabled":   s.cfg.EvaluationCacheOn,
		"daily_budget_usd":           s.cfg.AIDailyBudgetUSD,
		"generation_budget_share":    s.cfg.AIGenerationShare,
		"max_concurrent_requests":    s.cfg.AIMaxConcurrent,
		"generation_timeout_seconds": int(s.cfg.GenerationTimeout.Seconds()),
		"evaluation_timeout_seconds": int(s.cfg.EvaluationTimeout.Seconds()),
		"generation_enabled":         s.cfg.GenerationEnabled,
		"auto_approve":               s.cfg.AutoApprove,
		"buffer_days":                s.cfg.BufferDays,
		"max_repair_rounds":          s.cfg.MaxRepairRounds,
		"evaluation_prompt_version":  evaluator.PromptVersion,
		"generation_prompt_version":  generator.PromptVersion,
	}
	if s.cfg.FallbackEnabled {
		out["fallback"] = mv(s.cfg.Fallback)
	}
	return out
}

func (s *Server) budget(r *http.Request) *ai.BudgetStatus {
	if s.ai == nil {
		return nil
	}
	b, err := s.ai.Budget(r.Context())
	if err != nil {
		return nil
	}
	return &b
}

func (s *Server) adminOverview(r *http.Request, c *reqCtx) (any, error) {
	ctx := r.Context()
	today := s.cal.Today()
	buffer, err := s.st.GetBufferStatus(ctx, today)
	if err != nil {
		return nil, err
	}
	counts, err := s.st.MysteryCounts(ctx)
	if err != nil {
		return nil, err
	}
	jobs, err := s.st.JobCounts(ctx)
	if err != nil {
		return nil, err
	}
	tasks, err := s.st.ListSchedulerState(ctx)
	if err != nil {
		return nil, err
	}
	ops, err := s.st.GetOperationalCounts(ctx, today)
	if err != nil {
		return nil, err
	}
	budget := s.budget(r)

	type alert struct {
		Level   string `json:"level"`
		Message string `json:"message"`
	}
	alerts := []alert{}
	if !buffer.TodayAssigned {
		alerts = append(alerts, alert{"critical", "No mystery is scheduled for today. Approve or schedule one now."})
	}
	ready := buffer.ScheduledAhead + buffer.ApprovedUnassigned
	switch {
	case ready < 3:
		alerts = append(alerts, alert{"critical", fmt.Sprintf("Only %d approved future mysteries are ready (target %d).", ready, s.cfg.BufferDays)})
	case ready < s.cfg.BufferDays:
		alerts = append(alerts, alert{"warning", fmt.Sprintf("%d approved future mysteries are ready; the target is %d.", ready, s.cfg.BufferDays)})
	}
	if buffer.PendingReview > 0 {
		alerts = append(alerts, alert{"info", fmt.Sprintf("%d generated mysteries are waiting for your review.", buffer.PendingReview)})
	}
	if !s.cfg.GenerationEnabled {
		alerts = append(alerts, alert{"info", "Automatic generation is switched off (MYSTERY_GENERATION_ENABLED=false)."})
	}
	if budget != nil && budget.Exhausted {
		alerts = append(alerts, alert{"critical", "Today's AI budget is used up. Guess evaluation is paused until midnight."})
	} else if budget != nil && budget.GenerationPaused {
		alerts = append(alerts, alert{"warning", "Mystery generation is paused for today: its share of the AI budget is used up."})
	}
	if jobs["failed"] > 0 {
		alerts = append(alerts, alert{"warning", fmt.Sprintf("%d generation jobs have failed. See the jobs list.", jobs["failed"])})
	}
	for _, t := range tasks {
		if t.LastError != "" {
			alerts = append(alerts, alert{"warning", fmt.Sprintf("Background task %q reported an error on its last run.", t.Name)})
		}
	}
	if s.cfg.AIProvider == "mock" {
		alerts = append(alerts, alert{"info", "This environment uses the mock AI provider. Evaluations and generated mysteries are not produced by Claude."})
	}
	return map[string]any{
		"today":          today.String(),
		"now":            s.cal.Now().UTC(),
		"timezone":       s.cfg.Timezone.String(),
		"environment":    s.cfg.Env,
		"buffer":         buffer,
		"buffer_target":  s.cfg.BufferDays,
		"buffer_ready":   ready,
		"mystery_counts": counts,
		"job_counts":     jobs,
		"tasks":          tasks,
		"activity":       ops,
		"budget":         budget,
		"ai":             s.aiConfigView(),
		"alerts":         alerts,
		"build":          s.build,
	}, nil
}

func (s *Server) adminListMysteries(r *http.Request, c *reqCtx) (any, error) {
	q := r.URL.Query()
	status := q.Get("status")
	switch status {
	case "", "all", "scheduled", "published", "unscheduled", store.MysteryPending, store.MysteryApproved, store.MysteryRejected:
	default:
		return nil, errBadRequest
	}
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	const size = 20
	items, total, err := s.st.ListMysteries(r.Context(), status, size, (page-1)*size)
	if err != nil {
		return nil, err
	}
	return map[string]any{"items": items, "total": total, "page": page, "page_size": size, "pages": (total + size - 1) / size}, nil
}

type mysteryDetail struct {
	*store.Mystery
	GameDate  *string        `json:"game_date"`
	Reviews   []store.Review `json:"reviews"`
	Issues    []string       `json:"structural_issues"`
	Published bool           `json:"published"`
}

func (s *Server) mysteryDetail(r *http.Request, id string) (*mysteryDetail, error) {
	if !validUUID(id) {
		return nil, errNotFound
	}
	m, err := s.st.GetMysteryFull(r.Context(), id)
	if err != nil {
		return nil, err
	}
	reviews, err := s.st.ListReviews(r.Context(), id)
	if err != nil {
		return nil, err
	}
	d := &mysteryDetail{Mystery: m, Reviews: reviews, Issues: generator.ValidateStructure(generator.FromMystery(m))}
	if d.Issues == nil {
		d.Issues = []string{}
	}
	if m.GameDate != nil {
		v := m.GameDate.String()
		d.GameDate = &v
		d.Published = !m.GameDate.After(s.cal.Today())
	}
	return d, nil
}

func validUUID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, r := range id {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if r != '-' {
				return false
			}
			continue
		}
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

func (s *Server) adminGetMystery(r *http.Request, c *reqCtx) (any, error) {
	return s.mysteryDetail(r, r.PathValue("id"))
}

func validationErr(issues []string) *apiError {
	return &apiError{Status: http.StatusUnprocessableEntity, Code: "validation", Message: strings.Join(issues, " "), Fields: map[string]string{"mystery": strings.Join(issues, "\n")}}
}

func (s *Server) adminCreateMystery(r *http.Request, c *reqCtx) (any, error) {
	var in struct {
		generator.Candidate
		Approve bool `json:"approve"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	cand := in.Candidate
	cand.Kind = "daily"
	cand.Normalise()
	if issues := generator.ValidateStructure(&cand); len(issues) > 0 {
		return nil, validationErr(issues)
	}
	status := store.MysteryPending
	if in.Approve {
		status = store.MysteryApproved
	}
	ctx := r.Context()
	var id string
	err := s.st.Tx(ctx, func(q *store.Queries) error {
		var err error
		if id, err = q.InsertMystery(ctx, cand.ToMystery(status, "manual"), s.cal.Now()); err != nil {
			return err
		}
		return s.audit(r, c, q, "mystery.create", "mystery", id, map[string]any{"title": cand.Title, "status": status})
	})
	if db.IsUniqueViolation(err) {
		return nil, validationErr([]string{"Another mystery already uses this title."})
	}
	if err != nil {
		return nil, err
	}
	s.contentChanged()
	d, err := s.mysteryDetail(r, id)
	if err != nil {
		return nil, err
	}
	return created{d}, nil
}

var errPublished = newErr(http.StatusConflict, "published", "This mystery has been published and can no longer be changed.")

func (s *Server) adminUpdateMystery(r *http.Request, c *reqCtx) (any, error) {
	id := r.PathValue("id")
	cur, err := s.mysteryDetail(r, id)
	if err != nil {
		return nil, err
	}
	if cur.Locked || cur.Published {
		return nil, errPublished
	}
	var cand generator.Candidate
	if err := decode(r, &cand); err != nil {
		return nil, err
	}
	cand.Kind = cur.Kind
	cand.Normalise()
	if issues := generator.ValidateStructure(&cand); len(issues) > 0 {
		return nil, validationErr(issues)
	}
	ctx := r.Context()
	err = s.st.Tx(ctx, func(q *store.Queries) error {
		m := cand.ToMystery(cur.Status, cur.Source)
		m.ID = id
		if err := q.ReplaceMysteryContent(ctx, m, s.cal.Now()); err != nil {
			return err
		}
		return s.audit(r, c, q, "mystery.update", "mystery", id, map[string]any{"title": cand.Title})
	})
	if db.IsUniqueViolation(err) {
		return nil, validationErr([]string{"Another mystery already uses this title."})
	}
	if db.IsCheckViolation(err) || errors.Is(err, store.ErrNotFound) {
		return nil, errPublished
	}
	if err != nil {
		return nil, err
	}
	s.contentChanged()
	return s.mysteryDetail(r, id)
}

func (s *Server) adminApprove(r *http.Request, c *reqCtx) (any, error) {
	id := r.PathValue("id")
	cur, err := s.mysteryDetail(r, id)
	if err != nil {
		return nil, err
	}
	if cur.Kind != "daily" {
		return nil, errBadRequest
	}
	if cur.Locked {
		return nil, errPublished
	}
	if len(cur.Issues) > 0 {
		return nil, validationErr(append([]string{"Fix these problems before approving:"}, cur.Issues...))
	}
	ctx := r.Context()
	u := c.user()
	err = s.st.Tx(ctx, func(q *store.Queries) error {
		if err := q.SetMysteryStatus(ctx, id, store.MysteryApproved, nil, &u.ID, s.cal.Now()); err != nil {
			return err
		}
		verdict := "approve"
		if err := q.InsertReview(ctx, id, nil, store.Review{Round: 0, Stage: "admin", Verdict: &verdict, Details: []byte(`{}`), Model: &u.Username}); err != nil {
			return err
		}
		return s.audit(r, c, q, "mystery.approve", "mystery", id, map[string]any{"title": cur.Title})
	})
	if db.IsUniqueViolation(err) {
		return nil, validationErr([]string{"Another active mystery already uses this title. Change the title first."})
	}
	if err != nil {
		return nil, err
	}
	s.contentChanged()
	return s.mysteryDetail(r, id)
}

func (s *Server) adminReject(r *http.Request, c *reqCtx) (any, error) {
	id := r.PathValue("id")
	var in struct {
		Reason string `json:"reason"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(in.Reason)
	if len(reason) > 1000 {
		return nil, errBadRequest
	}
	if reason == "" {
		reason = "Rejected by an administrator."
	}
	cur, err := s.mysteryDetail(r, id)
	if err != nil {
		return nil, err
	}
	if cur.Kind != "daily" {
		return nil, errBadRequest
	}
	if cur.Locked || cur.Published {
		return nil, errPublished
	}
	ctx := r.Context()
	u := c.user()
	err = s.st.Tx(ctx, func(q *store.Queries) error {
		if cur.Mystery.GameDate != nil {
			if err := q.Unassign(ctx, *cur.Mystery.GameDate, s.cal.Today()); err != nil {
				return err
			}
		}
		if err := q.SetMysteryStatus(ctx, id, store.MysteryRejected, &reason, &u.ID, s.cal.Now()); err != nil {
			return err
		}
		verdict := "reject"
		if err := q.InsertReview(ctx, id, nil, store.Review{Round: 0, Stage: "admin", Verdict: &verdict, Details: mustJSON(map[string]string{"reason": reason}), Model: &u.Username}); err != nil {
			return err
		}
		return s.audit(r, c, q, "mystery.reject", "mystery", id, map[string]any{"title": cur.Title, "reason": reason})
	})
	if errors.Is(err, store.ErrNotFound) {
		return nil, errPublished
	}
	if err != nil {
		return nil, err
	}
	s.contentChanged()
	return s.mysteryDetail(r, id)
}

func (s *Server) adminRevise(r *http.Request, c *reqCtx) (any, error) {
	id := r.PathValue("id")
	var in struct {
		Instructions string `json:"instructions"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	instr := strings.TrimSpace(in.Instructions)
	if len(instr) > 2000 {
		return nil, errBadRequest
	}
	cur, err := s.mysteryDetail(r, id)
	if err != nil {
		return nil, err
	}
	if cur.Kind != "daily" {
		return nil, errBadRequest
	}
	if cur.Locked || cur.Published {
		return nil, errPublished
	}
	ctx := r.Context()
	u := c.user()
	var jobID string
	err = s.st.Tx(ctx, func(q *store.Queries) error {
		var ip *string
		if instr != "" {
			ip = &instr
		}
		var err error
		if jobID, err = q.EnqueueJob(ctx, "revise", nil, ip, &id, &u.ID, s.cfg.GenerationMaxTries, s.cal.Now()); err != nil {
			return err
		}
		return s.audit(r, c, q, "mystery.revise", "mystery", id, map[string]any{"title": cur.Title, "job_id": jobID})
	})
	if err != nil {
		return nil, err
	}
	if s.sched != nil {
		s.sched.Wake()
	}
	return created{map[string]any{"job_id": jobID}}, nil
}

func (s *Server) adminSchedule(r *http.Request, c *reqCtx) (any, error) {
	id := r.PathValue("id")
	var in struct {
		Date string `json:"date"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	date, err := gametime.ParseDate(in.Date)
	if err != nil {
		return nil, invalid("invalid_date", "Dates must look like 2026-03-14.")
	}
	today := s.cal.Today()
	if date.Before(today) {
		return nil, invalid("invalid_date", "A mystery cannot be scheduled in the past.")
	}
	if date.After(today.AddDays(366)) {
		return nil, invalid("invalid_date", "Schedule at most one year ahead.")
	}
	cur, err := s.mysteryDetail(r, id)
	if err != nil {
		return nil, err
	}
	if cur.Kind != "daily" || cur.Status != store.MysteryApproved {
		return nil, newErr(http.StatusConflict, "not_approved", "Only approved mysteries can be scheduled.")
	}
	if cur.Locked || cur.Published {
		return nil, errPublished
	}
	ctx := r.Context()
	err = s.st.Tx(ctx, func(q *store.Queries) error {
		epoch, err := q.EnsureEpoch(ctx, today)
		if err != nil {
			return err
		}
		taken, err := q.Schedule(ctx, date, date)
		if err != nil {
			return err
		}
		if len(taken) == 1 && taken[0].MysteryID != nil && *taken[0].MysteryID != id {
			if taken[0].Locked || !date.After(today) {
				return newErr(http.StatusConflict, "date_published", "That date already has a published mystery.")
			}
			// The mystery that held this date goes back to the pool; the
			// scheduler gives it the next free date.
			if err := q.Unassign(ctx, date, today); err != nil {
				return err
			}
		}
		if cur.Mystery.GameDate != nil && *cur.Mystery.GameDate != date {
			if err := q.Unassign(ctx, *cur.Mystery.GameDate, today); err != nil {
				return err
			}
		}
		if cur.Mystery.GameDate == nil || *cur.Mystery.GameDate != date {
			u := c.user()
			ok, err := q.AssignDate(ctx, date, id, &u.ID, epoch)
			if err != nil {
				return err
			}
			if !ok {
				return newErr(http.StatusConflict, "date_taken", "That date could not be assigned. Reload and try again.")
			}
		}
		return s.audit(r, c, q, "mystery.schedule", "mystery", id, map[string]any{"title": cur.Title, "date": date.String()})
	})
	if err != nil {
		return nil, err
	}
	s.contentChanged()
	return s.mysteryDetail(r, id)
}

func (s *Server) adminUnschedule(r *http.Request, c *reqCtx) (any, error) {
	id := r.PathValue("id")
	cur, err := s.mysteryDetail(r, id)
	if err != nil {
		return nil, err
	}
	if cur.Mystery.GameDate == nil {
		return s.mysteryDetail(r, id)
	}
	if cur.Locked || cur.Published {
		return nil, errPublished
	}
	ctx := r.Context()
	err = s.st.Tx(ctx, func(q *store.Queries) error {
		if err := q.Unassign(ctx, *cur.Mystery.GameDate, s.cal.Today()); err != nil {
			return err
		}
		return s.audit(r, c, q, "mystery.unschedule", "mystery", id, map[string]any{"title": cur.Title, "date": cur.Mystery.GameDate.String()})
	})
	if errors.Is(err, store.ErrNotFound) {
		return nil, errPublished
	}
	if err != nil {
		return nil, err
	}
	s.game.InvalidateCache()
	return s.mysteryDetail(r, id)
}

// adminTestGuess lets an administrator preview how the referee judges a guess
// against any mystery, including unpublished ones.
func (s *Server) adminTestGuess(r *http.Request, c *reqCtx) (any, error) {
	id := r.PathValue("id")
	var in struct {
		Guess string `json:"guess"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	text, err := s.game.CleanGuess(in.Guess)
	if err != nil {
		return nil, err
	}
	cur, err := s.mysteryDetail(r, id)
	if err != nil {
		return nil, err
	}
	if len(cur.Fragments) == 0 {
		return nil, validationErr([]string{"This mystery has no fragments."})
	}
	if ok, wait := s.limiter.Allow("admin-test:"+c.user().ID, 30, time.Minute); !ok {
		return nil, tooMany(wait, "")
	}
	// The ID is left empty so preview verdicts are never cached or attributed.
	res, err := s.eval.Evaluate(r.Context(), &evaluator.Mystery{Title: cur.Title, Story: cur.Story, Question: cur.Question, Fragments: cur.Fragments}, text)
	if err != nil {
		kind := ai.KindOf(err)
		if kind == "" {
			kind = "invalid_response"
		}
		return nil, newErr(http.StatusServiceUnavailable, "evaluation_unavailable", "The evaluation failed ("+kind+").")
	}
	return map[string]any{"identified": res.Identified, "partial": res.Partial, "assessment": res.Assessment, "model": res.Model}, nil
}

func (s *Server) adminGenerate(r *http.Request, c *reqCtx) (any, error) {
	var in struct {
		Category     string `json:"category"`
		Instructions string `json:"instructions"`
		Count        int    `json:"count"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Count == 0 {
		in.Count = 1
	}
	if in.Count < 1 || in.Count > 5 || len(in.Instructions) > 2000 {
		return nil, errBadRequest
	}
	if in.Category != "" && !generator.ValidCategory(in.Category) {
		return nil, invalid("invalid_category", "Unknown category.")
	}
	ctx := r.Context()
	u := c.user()
	ids := []string{}
	err := s.st.Tx(ctx, func(q *store.Queries) error {
		var cat, instr *string
		if in.Category != "" {
			cat = &in.Category
		}
		if v := strings.TrimSpace(in.Instructions); v != "" {
			instr = &v
		}
		for i := 0; i < in.Count; i++ {
			id, err := q.EnqueueJob(ctx, "admin", cat, instr, nil, &u.ID, s.cfg.GenerationMaxTries, s.cal.Now())
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return s.audit(r, c, q, "generation.request", "job", ids[0], map[string]any{"count": in.Count, "category": in.Category})
	})
	if err != nil {
		return nil, err
	}
	if s.sched != nil {
		s.sched.Wake()
	}
	return created{map[string]any{"job_ids": ids}}, nil
}

func (s *Server) adminJobs(r *http.Request, c *reqCtx) (any, error) {
	jobs, err := s.st.ListJobs(r.Context(), 60)
	if err != nil {
		return nil, err
	}
	counts, err := s.st.JobCounts(r.Context())
	if err != nil {
		return nil, err
	}
	return map[string]any{"jobs": jobs, "counts": counts}, nil
}

func (s *Server) adminRetryJob(r *http.Request, c *reqCtx) (any, error) {
	id := r.PathValue("id")
	if !validUUID(id) {
		return nil, errNotFound
	}
	ctx := r.Context()
	err := s.st.Tx(ctx, func(q *store.Queries) error {
		if err := q.RetryJob(ctx, id, s.cal.Now()); err != nil {
			return err
		}
		return s.audit(r, c, q, "job.retry", "job", id, nil)
	})
	if errors.Is(err, store.ErrNotFound) {
		return nil, newErr(http.StatusConflict, "not_retryable", "Only failed or cancelled jobs can be retried.")
	}
	if err != nil {
		return nil, err
	}
	if s.sched != nil {
		s.sched.Wake()
	}
	return map[string]any{"ok": true}, nil
}

func (s *Server) adminCancelJob(r *http.Request, c *reqCtx) (any, error) {
	id := r.PathValue("id")
	if !validUUID(id) {
		return nil, errNotFound
	}
	ctx := r.Context()
	err := s.st.Tx(ctx, func(q *store.Queries) error {
		if err := q.CancelJob(ctx, id, s.cal.Now()); err != nil {
			return err
		}
		return s.audit(r, c, q, "job.cancel", "job", id, nil)
	})
	if errors.Is(err, store.ErrNotFound) {
		return nil, newErr(http.StatusConflict, "not_cancellable", "Only queued jobs can be cancelled.")
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

func (s *Server) adminUsage(r *http.Request, c *reqCtx) (any, error) {
	d, err := s.st.GetUsageDashboard(r.Context(), s.cal.Today(), s.cal.Now())
	if err != nil {
		return nil, err
	}
	counts, err := s.st.MysteryCounts(r.Context())
	if err != nil {
		return nil, err
	}
	buffer, err := s.st.GetBufferStatus(r.Context(), s.cal.Today())
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"usage":          d,
		"budget":         s.budget(r),
		"ai":             s.aiConfigView(),
		"mystery_counts": counts,
		"buffer":         buffer,
		"buffer_target":  s.cfg.BufferDays,
	}, nil
}

func (s *Server) adminScheduleView(r *http.Request, c *reqCtx) (any, error) {
	today := s.cal.Today()
	rows, err := s.st.ScheduleWithPinned(r.Context(), today.AddDays(-7), today.AddDays(s.cfg.BufferDays+14))
	if err != nil {
		return nil, err
	}
	pool, err := s.st.UnassignedApproved(r.Context())
	if err != nil {
		return nil, err
	}
	return map[string]any{"today": today.String(), "days": rows, "unscheduled_approved": len(pool)}, nil
}

func (s *Server) adminAudit(r *http.Request, c *reqCtx) (any, error) {
	events, err := s.st.ListAudit(r.Context(), 100)
	if err != nil {
		return nil, err
	}
	return map[string]any{"events": events}, nil
}
