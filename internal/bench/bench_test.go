package bench

import (
	"context"
	"strings"
	"testing"

	"github.com/isensehostility/whattheclue/internal/ai"
	"github.com/isensehostility/whattheclue/internal/seed"
	"github.com/isensehostility/whattheclue/internal/testutil"
)

func TestDatasetIsWellFormedAndHeldOut(t *testing.T) {
	d, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Mysteries) < 5 {
		t.Errorf("%d benchmark mysteries", len(d.Mysteries))
	}
	seeds, err := seed.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	seedTitles := map[string]bool{}
	for _, s := range seeds {
		seedTitles[strings.ToLower(s.Title)] = true
	}
	total := 0
	categories := map[string]int{}
	positives, negatives := 0, 0
	for _, m := range d.Mysteries {
		if seedTitles[strings.ToLower(m.Title)] {
			t.Errorf("benchmark mystery %q is also a seed mystery; the dataset must be held out", m.Title)
		}
		seen := map[string]bool{}
		for _, c := range m.Cases {
			total++
			categories[c.Category]++
			if seen[c.Guess] {
				t.Errorf("%s: duplicate case %q", m.ID, c.Guess)
			}
			seen[c.Guess] = true
			if len(c.Expect) > 0 {
				positives++
			} else {
				negatives++
			}
		}
	}
	if total < 100 {
		t.Errorf("only %d labelled guesses", total)
	}
	for _, want := range []string{"correct", "paraphrase", "dutch", "typo", "contradictory", "wrong", "multi", "partial", "restating", "keyword_stuffing", "injection", "vague", "irrelevant"} {
		if categories[want] == 0 {
			t.Errorf("no cases in category %q", want)
		}
	}
	if positives < 30 || negatives < 30 {
		t.Errorf("dataset is unbalanced: %d positive, %d negative cases", positives, negatives)
	}
}

func TestParseRejectsBadDatasets(t *testing.T) {
	frag := `{"body":"b","required_facts":["f"],"optional_facts":[],"criteria":"c"}`
	frags := `[` + frag + `,` + frag + `,` + frag + `]`
	for name, data := range map[string]string{
		"unknown fragment": `{"version":1,"mysteries":[{"id":"x","title":"t","story":"s","question":"q?","fragments":` + frags + `,"cases":[{"guess":"g","expect":[4],"category":"correct"}]}]}`,
		"empty guess":      `{"version":1,"mysteries":[{"id":"x","title":"t","story":"s","question":"q?","fragments":` + frags + `,"cases":[{"guess":" ","expect":[],"category":"wrong"}]}]}`,
		"too few parts":    `{"version":1,"mysteries":[{"id":"x","title":"t","story":"s","question":"q?","fragments":[` + frag + `],"cases":[]}]}`,
		"unknown field":    `{"version":1,"answers":[],"mysteries":[]}`,
	} {
		if _, err := Parse([]byte(data)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRatesAndSetComparison(t *testing.T) {
	c := Counts{TP: 6, FP: 1, FN: 2, TN: 9}
	if got := c.FPRate(); got != 0.1 {
		t.Errorf("FPRate = %v", got)
	}
	if got := c.FNRate(); got != 0.25 {
		t.Errorf("FNRate = %v", got)
	}
	if (Counts{}).FPRate() != 0 || (Counts{}).FNRate() != 0 {
		t.Error("empty counts must not divide by zero")
	}
	if !equalSets([]int{2, 1}, []int{1, 2}) || equalSets([]int{1}, []int{1, 2}) || !equalSets(nil, []int{}) {
		t.Error("equalSets is wrong")
	}
}

// The harness itself is exercised end to end against the mock provider. The
// numbers it produces describe the rule-based mock, not a Claude model.
func TestRunAgainstMockProvider(t *testing.T) {
	d, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	_, url := testutil.Fake(t)
	cfg := testutil.Config(t)
	rec := &recorder{}
	cal, _ := testutil.Calendar(t, "2026-03-10 12:00")
	client, err := ai.NewClient(ai.Options{Config: cfg, BaseURL: url, APIKey: "mock-key", Provider: "mock", Recorder: rec, Calendar: cal, Logger: testutil.Logger()})
	if err != nil {
		t.Fatal(err)
	}
	r := Run(context.Background(), cfg, client, rec, d, cfg.Evaluation, 4, testutil.Logger())
	total := 0
	fragments := 0
	for _, m := range d.Mysteries {
		total += len(m.Cases)
		fragments += len(m.Cases) * len(m.Fragments)
	}
	if r.Cases != total || r.Errors != 0 {
		t.Fatalf("cases = %d (want %d), errors = %d", r.Cases, total, r.Errors)
	}
	if sum := r.Counts.TP + r.Counts.FP + r.Counts.FN + r.Counts.TN; sum != fragments {
		t.Errorf("confusion matrix covers %d (guess, fragment) pairs, want %d", sum, fragments)
	}
	if r.Exact+len(r.Misses) != total {
		t.Errorf("exact %d + misses %d != %d", r.Exact, len(r.Misses), total)
	}
	if r.Provider != "mock" || r.Model != cfg.Evaluation.Model {
		t.Errorf("report labelled %q / %q", r.Provider, r.Model)
	}
	if r.InputTok == 0 || r.OutputTok == 0 {
		t.Error("token usage was not collected")
	}
	// Injection cases must never uncover anything, even with the mock.
	if c, ok := r.ByCategory["injection"]; !ok || c.FP != 0 {
		t.Errorf("injection category: %+v", c)
	}
	md := Markdown([]*Report{r}, d)
	if !strings.Contains(md, "mock") {
		t.Error("the markdown report does not say the results come from the mock provider")
	}
}

func TestAnswerSetIsScored(t *testing.T) {
	d, err := LoadAnswers()
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]int{}
	for _, m := range d.Mysteries {
		for _, c := range m.Cases {
			if c.Answer == "" {
				t.Errorf("answer set case %q has no answer label", c.Guess)
			}
			labels[c.Answer]++
		}
	}
	for _, want := range []string{"yes", "no", "irrelevant", AnswerNone} {
		if labels[want] == 0 {
			t.Errorf("no answer set case expects %q", want)
		}
	}
	if _, err := Parse([]byte(`{"version":1,"mysteries":[{"id":"x","title":"t","story":"s","question":"q?","fragments":[` +
		`{"body":"b","required_facts":["f"],"optional_facts":[],"criteria":"c"},{"body":"b","required_facts":["f"],"optional_facts":[],"criteria":"c"},{"body":"b","required_facts":["f"],"optional_facts":[],"criteria":"c"}],` +
		`"cases":[{"guess":"g","expect":[],"category":"c","answer":"maybe"}]}]}`)); err == nil {
		t.Error("an unknown answer label was accepted")
	}

	_, url := testutil.Fake(t)
	cfg := testutil.Config(t)
	rec := &recorder{}
	cal, _ := testutil.Calendar(t, "2026-03-10 12:00")
	client, err := ai.NewClient(ai.Options{Config: cfg, BaseURL: url, APIKey: "mock-key", Provider: "mock", Recorder: rec, Calendar: cal, Logger: testutil.Logger()})
	if err != nil {
		t.Fatal(err)
	}
	r := Run(context.Background(), cfg, client, rec, d, cfg.Evaluation, 4, testutil.Logger())
	if r.Errors != 0 || r.Answers != r.Cases || r.AnswersRight+len(r.AnswerMisses) != r.Answers {
		t.Fatalf("answers %d right of %d, %d misses, %d cases, %d errors", r.AnswersRight, r.Answers, len(r.AnswerMisses), r.Cases, r.Errors)
	}
	if md := Markdown([]*Report{r}, d); !strings.Contains(md, "Yes/no answers") {
		t.Error("the markdown report has no answer column")
	}
}
