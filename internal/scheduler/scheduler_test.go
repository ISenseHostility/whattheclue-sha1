package scheduler_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/isensehostility/whattheclue/internal/ai/fakeanthropic"
	"github.com/isensehostility/whattheclue/internal/game"
	"github.com/isensehostility/whattheclue/internal/gametime"
	"github.com/isensehostility/whattheclue/internal/scheduler"
	"github.com/isensehostility/whattheclue/internal/store"
	"github.com/isensehostility/whattheclue/internal/testapp"
)

var ctx = context.Background()

func schedule(t *testing.T, h *testapp.Harness, days int) []store.ScheduleRow {
	t.Helper()
	today := h.Cal.Today()
	rows, err := h.Store.Schedule(ctx, today, today.AddDays(days))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func assigned(rows []store.ScheduleRow) (n int) {
	for _, r := range rows {
		if r.MysteryID != nil {
			n++
		}
	}
	return n
}

// drain runs queued generation jobs until none is runnable.
func drain(t *testing.T, h *testapp.Harness) (ran int) {
	t.Helper()
	for range 50 {
		ok, err := h.App.Scheduler.RunOneJob(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			return ran
		}
		ran++
	}
	t.Fatal("job queue did not drain")
	return ran
}

func jobs(t *testing.T, h *testapp.Harness) []store.Job {
	t.Helper()
	list, err := h.Store.ListJobs(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func dailySeeds(h *testapp.Harness) (n int) {
	for _, s := range h.Seeds {
		if s.Kind == "daily" {
			n++
		}
	}
	return n
}

func TestApprovedMysteriesGetOneDateEach(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00")
	h.Seed()
	n := dailySeeds(h)
	rows := schedule(t, h, 20)

	seen := map[string]string{}
	for i, r := range rows {
		if i < n {
			if r.MysteryID == nil || r.Number == nil || *r.Number != i+1 {
				t.Fatalf("day %d (%s) = %+v, want mystery #%d", i, r.Date, r, i+1)
			}
			if prev, dup := seen[*r.MysteryID]; dup {
				t.Fatalf("mystery %s is scheduled on %s and %s", *r.Title, prev, r.Date)
			}
			seen[*r.MysteryID] = r.Date
			// Only the mystery whose date has arrived is locked.
			if r.Locked != (i == 0) {
				t.Errorf("%s: locked = %v", r.Date, r.Locked)
			}
		} else if r.MysteryID != nil {
			t.Errorf("%s has a mystery although the supply was exhausted", r.Date)
		}
	}
	// Neighbouring days should not share a category while alternatives exist.
	same := 0
	for i := 1; i < n; i++ {
		if *rows[i].Category == *rows[i-1].Category {
			same++
		}
	}
	if same > 1 {
		t.Errorf("%d pairs of consecutive days share a category", same)
	}

	// Running the scheduler again changes nothing.
	h.Tick()
	h.Tick()
	again := schedule(t, h, 20)
	for i := range rows {
		if (rows[i].MysteryID == nil) != (again[i].MysteryID == nil) || rows[i].MysteryID != nil && *rows[i].MysteryID != *again[i].MysteryID {
			t.Fatalf("%s changed between ticks", rows[i].Date)
		}
	}
}

func TestExactlyOneMysteryPerDate(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00")
	h.Seed()
	rows := schedule(t, h, 5)
	epoch, err := h.Store.EnsureEpoch(ctx, h.Cal.Today())
	if err != nil {
		t.Fatal(err)
	}
	// A second mystery for a taken date is refused.
	ok, err := h.Store.AssignDate(ctx, gametime.MustParse(rows[2].Date), *rows[3].MysteryID, nil, epoch)
	if err != nil || ok {
		t.Errorf("assigning a scheduled mystery to a taken date: ok=%v err=%v", ok, err)
	}
	// The same mystery cannot be given a second date.
	free := h.Cal.Today().AddDays(40)
	ok, err = h.Store.AssignDate(ctx, free, *rows[3].MysteryID, nil, epoch)
	if err != nil || ok {
		t.Errorf("assigning one mystery to two dates: ok=%v err=%v", ok, err)
	}
	var n int
	if err := h.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT game_date FROM daily_assignments GROUP BY game_date HAVING count(*) > 1) x`).Scan(&n); err != nil || n != 0 {
		t.Errorf("dates with more than one mystery: %d (%v)", n, err)
	}
	if _, err := h.Store.Pool.Exec(ctx, `INSERT INTO daily_assignments (game_date, mystery_id, number) VALUES ($1, $2, 999)`, rows[2].Date, *rows[3].MysteryID); err == nil {
		t.Error("the database accepted a second row for a date")
	}
}

func TestOnlyApprovedMysteriesCanBeScheduled(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00")
	h.Seed()
	c := h.SeedByTitle("The Quiet Applause")
	epoch, _ := h.Store.EnsureEpoch(ctx, h.Cal.Today())
	for _, status := range []string{store.MysteryPending, store.MysteryRejected} {
		m := c.ToMystery(status, "manual")
		m.Title = "Unapproved " + status
		var id string
		err := h.Store.Tx(ctx, func(q *store.Queries) (err error) {
			id, err = q.InsertMystery(ctx, m, h.Cal.Now())
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := h.Store.AssignDate(ctx, h.Cal.Today().AddDays(30), id, nil, epoch); err == nil {
			t.Errorf("a %s mystery was scheduled (ok=%v)", status, ok)
		}
	}
	// And the scheduler itself never picks them.
	h.Tick()
	if rows := schedule(t, h, 40); assigned(rows) != dailySeeds(h) {
		t.Errorf("%d days scheduled, want %d", assigned(rows), dailySeeds(h))
	}
}

func TestPublishedMysteriesAreImmutable(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00")
	h.Seed()
	rows := schedule(t, h, 3)
	published, future := *rows[0].MysteryID, *rows[2].MysteryID
	exec := func(sql string, args ...any) error {
		_, err := h.Store.Pool.Exec(ctx, sql, args...)
		return err
	}

	for name, err := range map[string]error{
		"edit title":        exec(`UPDATE mysteries SET title = 'Changed' WHERE id = $1`, published),
		"edit story":        exec(`UPDATE mysteries SET story = 'Changed' WHERE id = $1`, published),
		"unlock":            exec(`UPDATE mysteries SET locked = false WHERE id = $1`, published),
		"reject":            exec(`UPDATE mysteries SET status = 'rejected' WHERE id = $1`, published),
		"delete mystery":    exec(`DELETE FROM mysteries WHERE id = $1`, published),
		"edit fragment":     exec(`UPDATE mystery_fragments SET body = 'Changed' WHERE mystery_id = $1`, published),
		"delete fragment":   exec(`DELETE FROM mystery_fragments WHERE mystery_id = $1`, published),
		"add fragment":      exec(`INSERT INTO mystery_fragments (mystery_id, position, body, required_facts, optional_facts, criteria) VALUES ($1, 6, 'x', '[]', '[]', 'x')`, published),
		"move date":         exec(`UPDATE daily_assignments SET game_date = game_date + 60 WHERE mystery_id = $1`, published),
		"swap mystery":      exec(`UPDATE daily_assignments SET mystery_id = $2 WHERE mystery_id = $1`, published, future),
		"delete assignment": exec(`DELETE FROM daily_assignments WHERE mystery_id = $1`, published),
	} {
		if err == nil {
			t.Errorf("%s: the database allowed changing a published mystery", name)
		}
	}
	// The store API refuses as well.
	if err := h.Store.Unassign(ctx, h.Cal.Today(), h.Cal.Today()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Unassign(today) = %v", err)
	}
	m, err := h.Store.GetMysteryFull(ctx, published)
	if err != nil {
		t.Fatal(err)
	}
	m.Title = "Rewritten"
	if err := h.Store.Tx(ctx, func(q *store.Queries) error { return q.ReplaceMysteryContent(ctx, m, h.Cal.Now()) }); err == nil {
		t.Error("ReplaceMysteryContent succeeded on a published mystery")
	}

	// A future mystery can still be edited and unscheduled …
	if err := exec(`UPDATE mysteries SET title = 'Edited before publication' WHERE id = $1`, future); err != nil {
		t.Errorf("editing a future mystery: %v", err)
	}
	if err := h.Store.Unassign(ctx, gametime.MustParse(rows[2].Date), h.Cal.Today()); err != nil {
		t.Errorf("unscheduling a future mystery: %v", err)
	}
	// … until its day arrives.
	h.Tick()
	h.Clock.Set(h.Cal.Today().AddDays(2).StartIn(h.Cal.Loc).Add(time.Minute))
	h.Tick()
	today := schedule(t, h, 0)[0]
	if today.MysteryID == nil || !today.Locked {
		t.Fatalf("the mystery of the new day is not locked: %+v", today)
	}
	if err := exec(`UPDATE mysteries SET title = 'Too late' WHERE id = $1`, *today.MysteryID); err == nil {
		t.Error("a mystery was edited after its publication date arrived")
	}
}

func TestBufferIsRefilledByGenerationJobs(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00", "MYSTERY_GENERATION_ENABLED=true", "MYSTERY_BUFFER_DAYS=14")
	h.Seed() // today + 9 future days; the first tick also queues the missing jobs
	ahead := dailySeeds(h) - 1
	want := 14 - ahead

	queued := jobs(t, h)
	if len(queued) != want {
		t.Fatalf("%d jobs queued, want %d (buffer 14, %d days ahead)", len(queued), want, ahead)
	}
	for _, j := range queued {
		if j.Status != "queued" || j.Trigger != "buffer" {
			t.Errorf("job = %+v", j)
		}
	}
	// Ticking again while jobs are pending must not queue more.
	h.Tick()
	if n := len(jobs(t, h)); n != want {
		t.Fatalf("a second tick grew the queue to %d jobs", n)
	}
	if len(h.Mock.Requests()) != 0 {
		t.Fatal("generation ran inside the scheduler tick instead of the job worker")
	}

	if ran := drain(t, h); ran != want {
		t.Fatalf("ran %d jobs, want %d", ran, want)
	}
	for _, j := range jobs(t, h) {
		if j.Status != "succeeded" || j.Outcome == nil || *j.Outcome != scheduler.OutcomeApproved || j.ResultMysteryID == nil {
			t.Errorf("job %s: status %s outcome %v error %v", j.ID, j.Status, j.Outcome, j.LastError)
		}
		if j.CostUSD <= 0 {
			t.Errorf("job %s has no recorded AI cost", j.ID)
		}
	}
	h.Tick()
	b, err := h.Store.GetBufferStatus(ctx, h.Cal.Today())
	if err != nil {
		t.Fatal(err)
	}
	if b.ScheduledAhead != 14 || !b.TodayAssigned || b.ActiveJobs != 0 {
		t.Errorf("buffer = %+v, want 14 days ahead", b)
	}
	if n := len(jobs(t, h)); n != want {
		t.Errorf("a full buffer still queued jobs (%d total)", n)
	}

	// Generated mysteries carry their review trail and metadata.
	var reviews, withQuality int
	if err := h.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM mystery_reviews`).Scan(&reviews); err != nil {
		t.Fatal(err)
	}
	if err := h.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM mysteries WHERE source = 'ai' AND quality IS NOT NULL AND generation IS NOT NULL`).Scan(&withQuality); err != nil {
		t.Fatal(err)
	}
	if reviews < 2*want || withQuality != want {
		t.Errorf("reviews = %d, mysteries with quality data = %d (want %d)", reviews, withQuality, want)
	}

	// A day later one day of buffer is used up, so exactly one job is queued.
	h.Clock.Advance(24 * time.Hour)
	h.Tick()
	if n := len(jobs(t, h)); n != want+1 {
		t.Errorf("after one day %d jobs exist, want %d", n, want+1)
	}
}

func TestGenerationNeverRunsOnAVisit(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00", "MYSTERY_GENERATION_ENABLED=true")
	// No seeds, no scheduler tick: a visitor arrives at an empty site.
	if _, err := h.App.Game.GetState(ctx, h.Guest(), game.Target{}); !errors.Is(err, game.ErrNoMystery) {
		t.Fatalf("err = %v", err)
	}
	v := h.Visitor()
	if res := v.Do("GET", "/api/v1/mysteries/today", nil); res.Status != 404 || res.Code() != "no_mystery" {
		t.Fatalf("GET today on an empty site: %d %s", res.Status, res.Body)
	}
	if len(h.Mock.Requests()) != 0 || len(jobs(t, h)) != 0 {
		t.Error("a visit triggered generation")
	}
}

func TestWithoutAutoApprovalCandidatesWaitForReview(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00", "MYSTERY_GENERATION_ENABLED=true", "MYSTERY_AUTO_APPROVE=false", "MYSTERY_BUFFER_DAYS=11")
	h.Seed()
	if ran := drain(t, h); ran != 2 {
		t.Fatalf("ran %d jobs, want 2", ran)
	}
	h.Tick()
	b, _ := h.Store.GetBufferStatus(ctx, h.Cal.Today())
	if b.PendingReview != 2 || b.ScheduledAhead != dailySeeds(h)-1 {
		t.Errorf("buffer = %+v; unreviewed mysteries must not be scheduled", b)
	}
	for _, j := range jobs(t, h) {
		if j.Outcome == nil || *j.Outcome != scheduler.OutcomePending {
			t.Errorf("job outcome = %v", j.Outcome)
		}
	}
	// Mysteries awaiting review count as supply, so no further jobs are queued.
	h.Tick()
	if n := len(jobs(t, h)); n != 2 {
		t.Errorf("%d jobs after review backlog, want 2", n)
	}
}

func TestRejectedCandidatesAreKeptButNeverScheduled(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00")
	h.Seed()
	instr := fakeanthropic.MarkerUnoriginal
	id, err := h.Store.EnqueueJob(ctx, "admin", nil, &instr, nil, nil, 3, h.Cal.Now())
	if err != nil {
		t.Fatal(err)
	}
	drain(t, h)
	job, err := h.Store.GetJob(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != "succeeded" || job.Outcome == nil || *job.Outcome != scheduler.OutcomeRejected || job.ResultMysteryID == nil {
		t.Fatalf("job = %+v", job)
	}
	m, err := h.Store.GetMysteryFull(ctx, *job.ResultMysteryID)
	if err != nil {
		t.Fatal(err)
	}
	if m.Status != store.MysteryRejected || m.RejectionReason == nil || *m.RejectionReason == "" {
		t.Errorf("rejected mystery = status %s reason %v", m.Status, m.RejectionReason)
	}
	h.Tick()
	for _, r := range schedule(t, h, 30) {
		if r.MysteryID != nil && *r.MysteryID == m.ID {
			t.Errorf("the rejected mystery was scheduled on %s", r.Date)
		}
	}
}

func TestFailedJobsAreRetriedWithBackoffThenGiveUp(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00")
	h.Seed()
	h.Mock.SetOverride("critique-mystery", func(*fakeanthropic.Request) *fakeanthropic.Override {
		return &fakeanthropic.Override{Status: 400}
	})
	id, err := h.Store.EnqueueJob(ctx, "admin", nil, nil, nil, nil, 2, h.Cal.Now())
	if err != nil {
		t.Fatal(err)
	}
	if ran := drain(t, h); ran != 1 {
		t.Fatalf("ran %d jobs on the first pass, want 1 (the retry is delayed)", ran)
	}
	job, _ := h.Store.GetJob(ctx, id)
	if job.Status != "queued" || job.Attempts != 1 || job.LastError == nil || !job.RunAfter.After(h.Cal.Now()) {
		t.Fatalf("after first failure: %+v", job)
	}
	if strings.Contains(*job.LastError, "sk-") || len(*job.LastError) > 400 {
		t.Errorf("last_error = %q", *job.LastError)
	}

	// The provider recovers; after the backoff the job succeeds.
	h.Mock.SetOverride("critique-mystery", nil)
	h.Clock.Advance(2 * time.Minute)
	if ran := drain(t, h); ran != 1 {
		t.Fatalf("retry did not run")
	}
	job, _ = h.Store.GetJob(ctx, id)
	if job.Status != "succeeded" || job.Attempts != 2 {
		t.Fatalf("after retry: status %s attempts %d error %v", job.Status, job.Attempts, job.LastError)
	}

	// A job that keeps failing is closed after its last attempt.
	h.Mock.SetOverride("generate-mystery", func(*fakeanthropic.Request) *fakeanthropic.Override {
		return &fakeanthropic.Override{Status: 400}
	})
	id2, _ := h.Store.EnqueueJob(ctx, "admin", nil, nil, nil, nil, 2, h.Cal.Now())
	drain(t, h)
	h.Clock.Advance(10 * time.Minute)
	drain(t, h)
	job, _ = h.Store.GetJob(ctx, id2)
	if job.Status != "failed" || job.Attempts != 2 || job.FinishedAt == nil {
		t.Fatalf("exhausted job: %+v", job)
	}
	h.Clock.Advance(time.Hour)
	if ran := drain(t, h); ran != 0 {
		t.Error("a failed job was picked up again without an explicit retry")
	}
	// An operator can retry it.
	h.Mock.SetOverride("generate-mystery", nil)
	if err := h.Store.RetryJob(ctx, id2, h.Cal.Now()); err != nil {
		t.Fatal(err)
	}
	drain(t, h)
	if job, _ = h.Store.GetJob(ctx, id2); job.Status != "succeeded" {
		t.Errorf("after manual retry: %+v", job)
	}
}

func TestAbandonedJobsAreReclaimedAfterTheLeaseExpires(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00")
	h.Seed()
	id, _ := h.Store.EnqueueJob(ctx, "admin", nil, nil, nil, nil, 3, h.Cal.Now())
	// A worker on another instance claims the job and then dies.
	claimed, err := h.Store.ClaimJob(ctx, "dead-instance", h.Cal.Now(), 10*time.Minute)
	if err != nil || claimed.ID != id {
		t.Fatalf("claim: %+v, %v", claimed, err)
	}
	if ran := drain(t, h); ran != 0 {
		t.Fatal("a job with a live lease was claimed by a second worker")
	}
	// The dead worker can no longer complete it once someone else owns it.
	h.Clock.Advance(11 * time.Minute)
	if ran := drain(t, h); ran != 1 {
		t.Fatal("the expired lease was not reclaimed")
	}
	if ok, _ := h.Store.CompleteJob(ctx, id, "dead-instance", "approved", nil, h.Cal.Now()); ok {
		t.Error("the previous owner completed a job it no longer holds")
	}
	if job, _ := h.Store.GetJob(ctx, id); job.Status != "succeeded" || job.Attempts != 2 {
		t.Errorf("job = %+v", job)
	}
}

func TestDailyJobLimitCapsSpending(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00", "MYSTERY_GENERATION_ENABLED=true", "MYSTERY_BUFFER_DAYS=30", "MYSTERY_GENERATION_DAILY_JOB_LIMIT=3")
	h.Seed()
	h.Tick()
	h.Tick()
	if n := len(jobs(t, h)); n != 3 {
		t.Errorf("%d jobs queued, want the daily limit of 3", n)
	}
	// The limit resets at the next local midnight.
	drain(t, h)
	h.Clock.Advance(24 * time.Hour)
	h.Tick()
	if n := len(jobs(t, h)); n != 6 {
		t.Errorf("%d jobs after the next day, want 6", n)
	}
}

func TestBudgetPausesGeneration(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00", "MYSTERY_GENERATION_ENABLED=true", "AI_DAILY_BUDGET_USD=0.01")
	// Spend the whole day's budget.
	if err := h.Store.InsertUsage(ctx, store.UsageRecord{Purpose: "generation", Provider: "mock", Model: "claude-sonnet-5-5", Success: true, CostUSD: 0.02, UsageDate: h.Cal.Today()}); err != nil {
		t.Fatal(err)
	}
	h.Seed()
	if n := len(jobs(t, h)); n != 0 {
		t.Errorf("%d jobs were queued although the daily budget is spent", n)
	}
	// A manually queued job is postponed, not failed, and makes no AI request.
	id, _ := h.Store.EnqueueJob(ctx, "admin", nil, nil, nil, nil, 3, h.Cal.Now())
	drain(t, h)
	job, _ := h.Store.GetJob(ctx, id)
	if job.Status != "queued" || job.Attempts != 0 || !job.RunAfter.After(h.Cal.NextMidnight()) {
		t.Errorf("job = status %s attempts %d run_after %s", job.Status, job.Attempts, job.RunAfter)
	}
	if len(h.Mock.Requests()) != 0 {
		t.Error("an AI request was made after the budget was exhausted")
	}
}

func TestConcurrentTicksDoNotDoubleSchedule(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00", "MYSTERY_GENERATION_ENABLED=true", "MYSTERY_BUFFER_DAYS=14")
	if _, err := h.Store.EnsureEpoch(ctx, h.Cal.Today()); err != nil {
		t.Fatal(err)
	}
	h.Seed()
	before := len(jobs(t, h))
	h.Clock.Advance(24 * time.Hour)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if err := h.App.Scheduler.Tick(ctx); err != nil {
				t.Errorf("tick: %v", err)
			}
		})
	}
	wg.Wait()
	if n := len(jobs(t, h)); n != before+1 {
		t.Errorf("12 concurrent ticks queued %d jobs, want 1", n-before)
	}
	// Workers racing for the queue each get a different job.
	var mu sync.Mutex
	ran := 0
	for range 8 {
		wg.Go(func() {
			ok, err := h.App.Scheduler.RunOneJob(ctx)
			if err != nil {
				t.Errorf("worker: %v", err)
			}
			if ok {
				mu.Lock()
				ran++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	total := len(jobs(t, h))
	if ran != total {
		t.Errorf("%d workers ran a job for %d queued jobs", ran, total)
	}
	var dup int
	_ = h.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT title FROM mysteries GROUP BY lower(title) HAVING count(*) > 1) x`).Scan(&dup)
	if dup != 0 {
		t.Errorf("%d titles were generated twice", dup)
	}
}

func TestMissingMysteryForTodayIsFilledAsSoonAsOneIsApproved(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00")
	h.Tick() // nothing to schedule
	if _, err := h.App.Game.GetState(ctx, h.Guest(), game.Target{}); !errors.Is(err, game.ErrNoMystery) {
		t.Fatalf("err = %v", err)
	}
	h.Seed()
	if st, err := h.App.Game.GetState(ctx, h.Guest(), game.Target{}); err != nil || st.Number != 1 {
		t.Fatalf("state = %+v, %v", st, err)
	}
}

func TestSchedulerRecordsItsRuns(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00")
	h.Seed()
	states, err := h.Store.ListSchedulerState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, s := range states {
		got[s.Name] = true
	}
	for _, want := range []string{"assign_dates", "lock_published", "replenish_buffer", "cleanup"} {
		if !got[want] {
			t.Errorf("no run recorded for %s (have %v)", want, got)
		}
	}
}
