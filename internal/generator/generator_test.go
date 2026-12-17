package generator_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/isensehostility/whattheclue/internal/ai"
	"github.com/isensehostility/whattheclue/internal/ai/fakeanthropic"
	"github.com/isensehostility/whattheclue/internal/generator"
	"github.com/isensehostility/whattheclue/internal/seed"
	"github.com/isensehostility/whattheclue/internal/store"
	"github.com/isensehostility/whattheclue/internal/testutil"
)

type lookup struct {
	recent []store.RecentSummary
	titles map[string]bool
}

func (l *lookup) RecentSummaries(context.Context, int) ([]store.RecentSummary, error) {
	return l.recent, nil
}

func (l *lookup) TitleExists(_ context.Context, title string) (bool, error) {
	return l.titles[strings.ToLower(title)], nil
}

func setup(t *testing.T, lk *lookup, overrides ...string) (*generator.Pipeline, *fakeanthropic.Server, *testutil.Recorder) {
	t.Helper()
	fake, url := testutil.Fake(t)
	cfg := testutil.Config(t, overrides...)
	rec := &testutil.Recorder{}
	cal, _ := testutil.Calendar(t, "2026-03-10 12:00")
	client, err := ai.NewClient(ai.Options{Config: cfg, BaseURL: url, APIKey: "mock-key", Provider: "mock", Recorder: rec, Calendar: cal, Logger: testutil.Logger()})
	if err != nil {
		t.Fatal(err)
	}
	if lk == nil {
		lk = &lookup{}
	}
	return generator.NewPipeline(client, cfg, lk, testutil.Logger()), fake, rec
}

func tasks(fake *fakeanthropic.Server) []string {
	var out []string
	for _, r := range fake.Requests() {
		out = append(out, r.Task)
	}
	return out
}

func sound(t *testing.T) *generator.Candidate {
	t.Helper()
	list, err := seed.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	for i := range list {
		if list[i].Kind == "daily" {
			c := list[i]
			c.Fragments = append([]generator.CandidateFragment(nil), c.Fragments...)
			return &c
		}
	}
	t.Fatal("no daily seed")
	return nil
}

func TestValidateStructure(t *testing.T) {
	if issues := generator.ValidateStructure(sound(t)); len(issues) != 0 {
		t.Fatalf("sound candidate has issues: %v", issues)
	}
	cases := map[string]struct {
		mutate func(*generator.Candidate)
		want   string
	}{
		"two fragments":      {func(c *generator.Candidate) { c.Fragments = c.Fragments[:2] }, "3–6 fragments"},
		"seven fragments":    {func(c *generator.Candidate) { c.Fragments = append(c.Fragments, c.Fragments...)[:7] }, "3–6 fragments"},
		"no required facts":  {func(c *generator.Candidate) { c.Fragments[1].RequiredFacts = nil }, "fragment 2 has no required facts"},
		"too many facts":     {func(c *generator.Candidate) { c.Fragments[0].RequiredFacts = []string{"a", "b", "c", "d"} }, "at most 3"},
		"no criteria":        {func(c *generator.Candidate) { c.Fragments[2].Criteria = "" }, "fragment 3 has no evaluation criteria"},
		"filler fragment":    {func(c *generator.Candidate) { c.Fragments[0].Body = "It happened." }, "too short"},
		"duplicate fragment": {func(c *generator.Candidate) { c.Fragments[1].Body = strings.ToUpper(c.Fragments[0].Body) }, "repeats another fragment"},
		"question mark":      {func(c *generator.Candidate) { c.Question = "Explain what happened." }, "question mark"},
		"long story":         {func(c *generator.Candidate) { c.Story = strings.Repeat("word ", 120) }, "player-facing story"},
		"short story":        {func(c *generator.Candidate) { c.Story = "A man died." }, "player-facing story"},
		"unknown category":   {func(c *generator.Candidate) { c.Category = "romance" }, "category"},
		"difficulty":         {func(c *generator.Candidate) { c.Difficulty = 9 }, "difficulty"},
		"missing premise":    {func(c *generator.Candidate) { c.PremiseSummary = "" }, "premise_summary"},
		"bloated solution":   {func(c *generator.Candidate) { c.Fragments[0].Body = strings.Repeat("padding ", 300) }, "complete solution"},
		"empty title":        {func(c *generator.Candidate) { c.Title = "" }, "title"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := sound(t)
			tc.mutate(c)
			issues := strings.Join(generator.ValidateStructure(c), "\n")
			if !strings.Contains(issues, tc.want) {
				t.Errorf("issues = %q, want mention of %q", issues, tc.want)
			}
		})
	}
}

func critique(mutate func(*generator.Critique)) *generator.Critique {
	raw := `{"scores":{"logic":5,"fairness":4,"originality":4,"surprise":4,"clarity":4,"discoverability":4},
	"solution_uniqueness":"dominant","alternative_explanations":[],"contradictions":[],"spoiler_leaks":[],
	"fragment_assessments":[{"fragment":1,"discoverable":"yes","independent":true,"filler":false,"note":""},
	{"fragment":2,"discoverable":"with_effort","independent":true,"filler":false,"note":""},
	{"fragment":3,"discoverable":"with_effort","independent":true,"filler":false,"note":""}],
	"similar_to_recent":{"is_similar":false,"title":""},"moderation":{"acceptable":true,"concern":""},
	"difficulty":3,"verdict":"approve","required_changes":[],"summary":"fine"}`
	var c generator.Critique
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		panic(err)
	}
	if mutate != nil {
		mutate(&c)
	}
	return &c
}

func TestDecideGate(t *testing.T) {
	cases := map[string]struct {
		mutate func(*generator.Critique)
		want   string
	}{
		"clean approval":                  {nil, generator.DecisionApprove},
		"policy violation":                {func(c *generator.Critique) { c.Moderation.Acceptable = false }, generator.DecisionReject},
		"near duplicate":                  {func(c *generator.Critique) { c.SimilarToRecent.IsSimilar = true }, generator.DecisionReject},
		"editor rejects":                  {func(c *generator.Critique) { c.Verdict = "reject" }, generator.DecisionReject},
		"illogical":                       {func(c *generator.Critique) { c.Scores.Logic = 2 }, generator.DecisionReject},
		"unfair":                          {func(c *generator.Critique) { c.Scores.Fairness = 1 }, generator.DecisionReject},
		"a retold classic":                {func(c *generator.Critique) { c.Scores.Originality = 1 }, generator.DecisionReject},
		"lenient approve, logic 3":        {func(c *generator.Critique) { c.Scores.Logic = 3 }, generator.DecisionRevise},
		"lenient approve, contested":      {func(c *generator.Critique) { c.SolutionUniqueness = "contested" }, generator.DecisionRevise},
		"lenient approve, contradiction":  {func(c *generator.Critique) { c.Contradictions = []string{"the door was both locked and open"} }, generator.DecisionRevise},
		"lenient approve, spoiler":        {func(c *generator.Critique) { c.SpoilerLeaks = []string{"the title gives it away"} }, generator.DecisionRevise},
		"lenient approve, filler":         {func(c *generator.Critique) { c.FragmentAssessments[1].Filler = true }, generator.DecisionRevise},
		"lenient approve, undiscoverable": {func(c *generator.Critique) { c.FragmentAssessments[2].Discoverable = "unlikely" }, generator.DecisionRevise},
		"lenient approve, overlap":        {func(c *generator.Critique) { c.FragmentAssessments[2].Independent = false }, generator.DecisionRevise},
		"fragment not assessed":           {func(c *generator.Critique) { c.FragmentAssessments = c.FragmentAssessments[:2] }, generator.DecisionRevise},
		"assessment of a ghost fragment":  {func(c *generator.Critique) { c.FragmentAssessments[0].Fragment = 7 }, generator.DecisionRevise},
		"dull":                            {func(c *generator.Critique) { c.Scores.Surprise = 2 }, generator.DecisionRevise},
		"editor asks for revision":        {func(c *generator.Critique) { c.Verdict = "revise"; c.RequiredChanges = []string{"tighten"} }, generator.DecisionRevise},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, reasons := generator.Decide(critique(tc.mutate), 3)
			if got != tc.want {
				t.Errorf("decision = %s (%v), want %s", got, reasons, tc.want)
			}
			if got != generator.DecisionApprove && len(reasons) == 0 {
				t.Error("a non-approval must carry reasons")
			}
		})
	}
}

func TestPickCategoryPrefersTheLeastUsed(t *testing.T) {
	var recent []store.RecentSummary
	for _, c := range generator.Categories {
		if c == "historical" {
			continue
		}
		recent = append(recent, store.RecentSummary{Category: c}, store.RecentSummary{Category: c})
	}
	recent = append(recent, store.RecentSummary{Category: "historical"})
	if got := generator.PickCategory(recent); got != "historical" {
		t.Errorf("PickCategory = %q, want historical", got)
	}
	if got := generator.PickCategory(nil); !generator.ValidCategory(got) {
		t.Errorf("PickCategory(nil) = %q", got)
	}
}

func TestPipelineApprovesASoundCandidate(t *testing.T) {
	p, fake, rec := setup(t, nil)
	out, err := p.Run(context.Background(), generator.Input{Category: "technology"})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Approved || out.Rounds != 1 {
		t.Fatalf("approved=%v rounds=%d reason=%q", out.Approved, out.Rounds, out.Reason)
	}
	if issues := generator.ValidateStructure(out.Candidate); len(issues) > 0 {
		t.Errorf("approved candidate is structurally invalid: %v", issues)
	}

	// Generation and critical review are separate Claude requests.
	got := strings.Join(tasks(fake), ",")
	if got != "generate-mystery,blind-solve,critique-mystery" {
		t.Errorf("request sequence = %s", got)
	}
	reqs := fake.Requests()
	for _, r := range reqs {
		if r.Model != "claude-sonnet-5-5" || r.Effort != "high" || r.MaxTokens != 16000 || r.ThinkingTyp != "adaptive" || !r.HasSchema || !r.Stream {
			t.Errorf("%s: model %q effort %q max %d thinking %q schema %v stream %v", r.Task, r.Model, r.Effort, r.MaxTokens, r.ThinkingTyp, r.HasSchema, r.Stream)
		}
		for _, k := range []string{"temperature", "top_p", "top_k"} {
			if _, ok := r.Raw[k]; ok {
				t.Errorf("%s sends unsupported sampling parameter %s", r.Task, k)
			}
		}
	}
	// The blind solver must not see the solution.
	blind := reqs[1]
	for _, f := range out.Candidate.Fragments {
		if strings.Contains(blind.User, f.Body) || strings.Contains(blind.User, f.RequiredFacts[0]) {
			t.Error("the blind solver was shown part of the solution")
		}
	}
	if !strings.Contains(reqs[2].User, out.Candidate.Fragments[0].Body) {
		t.Error("the editor was not shown the solution")
	}

	purposes := map[string]int{}
	for _, u := range rec.All() {
		purposes[u.Purpose]++
		if !u.Success || u.InputTokens == 0 || u.OutputTokens == 0 {
			t.Errorf("usage row incomplete: %+v", u)
		}
	}
	if purposes[ai.PurposeGeneration] != 1 || purposes[ai.PurposeBlindSolve] != 1 || purposes[ai.PurposeCritique] != 1 {
		t.Errorf("usage purposes = %v", purposes)
	}
	if len(out.Reviews) != 2 || out.Reviews[0].Stage != "blind_solve" || out.Reviews[1].Stage != "critique" {
		t.Errorf("reviews = %+v", out.Reviews)
	}
}

func TestPipelineRepairsAWeakCandidate(t *testing.T) {
	p, fake, _ := setup(t, nil)
	out, err := p.Run(context.Background(), generator.Input{Instructions: "please " + fakeanthropic.MarkerWeak})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Approved {
		t.Fatalf("not approved: %s", out.Reason)
	}
	if out.Rounds != 3 {
		t.Errorf("rounds = %d, want 3 (structural repair, editorial repair, approval)", out.Rounds)
	}
	repairs := 0
	for _, task := range tasks(fake) {
		if task == "repair-mystery" {
			repairs++
		}
	}
	if repairs != 2 {
		t.Errorf("repair requests = %d, want 2 (%v)", repairs, tasks(fake))
	}
	if len(out.Reviews) < 4 {
		t.Errorf("review trail too short: %d entries", len(out.Reviews))
	}
}

func TestPipelineGivesUpWhenRepairsRunOut(t *testing.T) {
	p, _, _ := setup(t, nil, "MYSTERY_MAX_REPAIR_ROUNDS=1")
	out, err := p.Run(context.Background(), generator.Input{Instructions: fakeanthropic.MarkerWeak})
	if err != nil {
		t.Fatal(err)
	}
	if out.Approved || out.Reason == "" {
		t.Fatalf("approved=%v reason=%q; a candidate that is still weak must be rejected with a reason", out.Approved, out.Reason)
	}
}

func TestPipelineRejectsAnUnoriginalCandidate(t *testing.T) {
	p, fake, _ := setup(t, nil)
	out, err := p.Run(context.Background(), generator.Input{Instructions: fakeanthropic.MarkerUnoriginal})
	if err != nil {
		t.Fatal(err)
	}
	if out.Approved {
		t.Fatal("a retold classic was approved")
	}
	if !strings.Contains(out.Reason, "originality") && !strings.Contains(out.Reason, "editor rejected") {
		t.Errorf("reason = %q", out.Reason)
	}
	for _, task := range tasks(fake) {
		if task == "repair-mystery" {
			t.Error("a rejected candidate was sent for repair")
		}
	}
}

func TestPipelineRejectsPremiseSeenRecently(t *testing.T) {
	p, _, _ := setup(t, nil)
	first, err := p.Run(context.Background(), generator.Input{Category: "technology"})
	if err != nil || !first.Approved {
		t.Fatalf("first run: %v %+v", err, first)
	}
	// The same premise under another title is already in the catalogue.
	lk := &lookup{recent: []store.RecentSummary{{Title: "Something Else Entirely", Category: first.Candidate.Category, Premise: first.Candidate.PremiseSummary}}}
	p2, fake, _ := setup(t, lk)
	fake.SetOverride("generate-mystery", func(*fakeanthropic.Request) *fakeanthropic.Override {
		b, _ := json.Marshal(first.Candidate)
		return &fakeanthropic.Override{Text: string(b)}
	})
	out, err := p2.Run(context.Background(), generator.Input{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Approved || !strings.Contains(out.Reason, "too similar") {
		t.Errorf("approved=%v reason=%q", out.Approved, out.Reason)
	}
}

func TestPipelineRenamesOnTitleClash(t *testing.T) {
	p, _, _ := setup(t, nil)
	first, err := p.Run(context.Background(), generator.Input{Category: "technology"})
	if err != nil || !first.Approved {
		t.Fatalf("first run: %v", err)
	}
	lk := &lookup{titles: map[string]bool{strings.ToLower(first.Candidate.Title): true}}
	p2, fake, _ := setup(t, lk)
	fake.SetOverride("generate-mystery", func(*fakeanthropic.Request) *fakeanthropic.Override {
		b, _ := json.Marshal(first.Candidate)
		return &fakeanthropic.Override{Text: string(b)}
	})
	out, err := p2.Run(context.Background(), generator.Input{})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Approved || strings.EqualFold(out.Candidate.Title, first.Candidate.Title) {
		t.Errorf("approved=%v title=%q reason=%q", out.Approved, out.Candidate.Title, out.Reason)
	}
}

func TestPipelineTreatsProviderFailureAsRetryableError(t *testing.T) {
	p, fake, _ := setup(t, nil)
	fake.SetOverride("critique-mystery", func(*fakeanthropic.Request) *fakeanthropic.Override { return &fakeanthropic.Override{Status: 400} })
	out, err := p.Run(context.Background(), generator.Input{})
	if err == nil {
		t.Fatalf("no error; outcome %+v", out)
	}
	fake.SetOverride("critique-mystery", func(*fakeanthropic.Request) *fakeanthropic.Override {
		return &fakeanthropic.Override{Text: `{"verdict":"approve"}`}
	})
	if _, err := p.Run(context.Background(), generator.Input{}); err == nil {
		t.Fatal("a critique that does not match the schema was accepted")
	}
}

func TestReviseStartsFromTheSourceMystery(t *testing.T) {
	p, fake, _ := setup(t, &lookup{titles: map[string]bool{}})
	src := sound(t)
	out, err := p.Run(context.Background(), generator.Input{Source: src, IgnoreTitle: src.Title, Instructions: "Make the question sharper."})
	if err != nil {
		t.Fatal(err)
	}
	got := tasks(fake)
	if len(got) == 0 || got[0] != "repair-mystery" {
		t.Fatalf("request sequence = %v, want it to start with repair-mystery", got)
	}
	if !strings.Contains(fake.Requests()[0].User, "Make the question sharper.") {
		t.Error("editor instructions were not passed to the reviser")
	}
	if out.Candidate == nil || out.Candidate.Title != src.Title {
		t.Errorf("revised candidate = %+v", out.Candidate)
	}
}
