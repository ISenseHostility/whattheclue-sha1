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
	// Yes/no answers are labelled on the held-out set too, so that prompt
	// changes tuned on the answer set can be checked on unseen mysteries.
	answers := map[string]int{}
	labelled := 0
	for _, m := range d.Mysteries {
		for _, c := range m.Cases {
			if c.Answer != "" {
				labelled++
				answers[c.Answer]++
			}
		}
	}
	if labelled < total*9/10 {
		t.Errorf("only %d of %d cases have an answer label", labelled, total)
	}
	for _, want := range []string{"yes", "no", "irrelevant", AnswerNone} {
		if answers[want] < 5 {
			t.Errorf("%d held-out cases expect %q", answers[want], want)
		}
	}
	for _, want := range []string{"side_detail", "false_premise", "meta", "open_question"} {
		if categories[want] < len(d.Mysteries) {
			t.Errorf("category %q has %d cases, want one per mystery", want, categories[want])
		}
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
	if r.AnswersMisleading+r.AnswersMissing != len(r.AnswerMisses) {
		t.Errorf("%d misleading + %d missing != %d wrong answers", r.AnswersMisleading, r.AnswersMissing, len(r.AnswerMisses))
	}
	for _, m := range r.AnswerMisses {
		if (m.Got == AnswerNone) != (m.Kind == AnswerMissing) {
			t.Errorf("%q: got %s but classified %s", m.Guess, m.Got, m.Kind)
		}
	}
	if md := Markdown([]*Report{r}, d); !strings.Contains(md, "Yes/no answers") {
		t.Error("the markdown report has no answer column")
	}

	// A second run on the same recorder counts only its own usage (its cost
	// differs: it reads the prompt cache the first run wrote).
	r2 := Run(context.Background(), cfg, client, rec, d, cfg.Evaluation, 4, testutil.Logger())
	if r2.InputTok != r.InputTok || r2.OutputTok != r.OutputTok {
		t.Errorf("second run counted %d/%d tokens, first run %d/%d", r2.InputTok, r2.OutputTok, r.InputTok, r.OutputTok)
	}
}

func TestAlternativeAnswers(t *testing.T) {
	c := Case{Answer: "no", AlsoAccept: []string{"irrelevant"}}
	if !c.Accepts("no") || !c.Accepts("irrelevant") || c.Accepts("yes") || c.Accepts(AnswerNone) {
		t.Error("Accepts is wrong")
	}
	if got := c.expectedAnswer(); got != "no or irrelevant" {
		t.Errorf("expectedAnswer = %q", got)
	}
	frags := `[{"body":"b","required_facts":["f"],"optional_facts":[],"criteria":"c"},{"body":"b","required_facts":["f"],"optional_facts":[],"criteria":"c"},{"body":"b","required_facts":["f"],"optional_facts":[],"criteria":"c"}]`
	dataset := func(cs string) []byte {
		return []byte(`{"version":1,"mysteries":[{"id":"x","title":"t","story":"s","question":"q?","fragments":` + frags + `,"cases":[` + cs + `]}]}`)
	}
	if _, err := Parse(dataset(`{"guess":"g","expect":[],"category":"c","answer":"no","also_accept":["irrelevant"]}`)); err != nil {
		t.Errorf("a valid alternative was rejected: %v", err)
	}
	for name, cs := range map[string]string{
		"no main answer": `{"guess":"g","expect":[],"category":"c","also_accept":["no"]}`,
		"unknown label":  `{"guess":"g","expect":[],"category":"c","answer":"no","also_accept":["maybe"]}`,
		"same as answer": `{"guess":"g","expect":[],"category":"c","answer":"no","also_accept":["no"]}`,
		"duplicate":      `{"guess":"g","expect":[],"category":"c","answer":"no","also_accept":["irrelevant","irrelevant"]}`,
	} {
		if _, err := Parse(dataset(cs)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestMarkdownSummarisesRepeatedRuns(t *testing.T) {
	d := &Dataset{Version: 1, Mysteries: []Mystery{{Cases: make([]Case, 2)}}}
	run := func(n, right int, misses ...AnswerMiss) *Report {
		r := &Report{Model: "m", Effort: "medium", Provider: "mock", Run: n, Cases: 2, Exact: 2, Answers: 2, AnswersRight: right,
			ByCategory: map[string]Counts{"question": {}}, ExactByCat: map[string][2]int{"question": {2, 2}}, AnswerMisses: misses}
		for _, m := range misses {
			if m.Kind == AnswerMissing {
				r.AnswersMissing++
			} else {
				r.AnswersMisleading++
			}
		}
		return r
	}
	wrong := AnswerMiss{Mystery: "M", Category: "question", Guess: "Is it a train", Expected: "yes", Got: "irrelevant", Kind: AnswerMisleading}
	missing := AnswerMiss{Mystery: "M", Category: "question", Guess: "Is it a train", Expected: "yes", Got: AnswerNone, Kind: AnswerMissing}
	md := Markdown([]*Report{run(1, 1, wrong), run(2, 2), run(3, 1, missing)}, d)
	for _, want := range []string{
		"| Run |", "### Across runs", "| m | medium | 3 | 2.0/2 |", "1.3 (1–2)/2",
		"### m (medium effort, mock provider, 3 runs)", "| question | 6/6 | 0 | 0 |",
		`"Is it a train" — expected yes, got irrelevant (1 of 3 runs)`, `"Is it a train" — expected yes, got none (1 of 3 runs)`,
	} {
		if !strings.Contains(md, want) {
			t.Errorf("report lacks %q:\n%s", want, md)
		}
	}
	single := Markdown([]*Report{run(1, 1, wrong)}, d)
	if strings.Contains(single, "Across runs") || strings.Contains(single, "| Run |") {
		t.Errorf("a single run is reported as repeated:\n%s", single)
	}
	if !strings.Contains(single, `"Is it a train" — expected yes, got irrelevant`+"\n") {
		t.Errorf("single-run line changed:\n%s", single)
	}
}
