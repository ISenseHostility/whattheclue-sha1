// Package bench measures how accurately a model evaluates guesses, using a
// held-out dataset of mysteries with hand-labelled guesses. It reports false
// positives (a fragment revealed that the guess did not earn) and false
// negatives (a fragment withheld that the guess did earn) per model.
package bench

import (
	"context"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/isensehostility/whattheclue/internal/ai"
	"github.com/isensehostility/whattheclue/internal/ai/fakeanthropic"
	"github.com/isensehostility/whattheclue/internal/config"
	"github.com/isensehostility/whattheclue/internal/evaluator"
	"github.com/isensehostility/whattheclue/internal/gametime"
	"github.com/isensehostility/whattheclue/internal/store"
)

//go:embed dataset.json
var datasetJSON []byte

// answersJSON is a regression set for yes/no answers, built from guesses real
// players typed on a seed mystery. Unlike dataset.json it is not held out: the
// referee prompt was adjusted after these guesses were answered wrongly.
//
//go:embed answers.json
var answersJSON []byte

// Answer labels. AnswerNone means the guess must get no answer.
const AnswerNone = "none"

// Case is one labelled guess.
type Case struct {
	Guess    string `json:"guess"`
	Expect   []int  `json:"expect"`   // fragment positions a fair referee uncovers
	Category string `json:"category"` // what the case probes
	// Answer is the expected yes/no answer ("yes", "no", "irrelevant" or
	// "none"); cases without one are not scored for answers.
	Answer string `json:"answer,omitempty"`
	Note   string `json:"note,omitempty"`
}

// Mystery is a benchmark mystery with its cases.
type Mystery struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Story     string `json:"story"`
	Question  string `json:"question"`
	Fragments []struct {
		Body          string   `json:"body"`
		RequiredFacts []string `json:"required_facts"`
		OptionalFacts []string `json:"optional_facts"`
		Criteria      string   `json:"criteria"`
	} `json:"fragments"`
	Cases []Case `json:"cases"`
}

// Dataset is the benchmark file.
type Dataset struct {
	Version   int       `json:"version"`
	Mysteries []Mystery `json:"mysteries"`
}

// Load parses and validates the embedded held-out dataset.
func Load() (*Dataset, error) { return Parse(datasetJSON) }

// LoadAnswers parses and validates the embedded yes/no answer set.
func LoadAnswers() (*Dataset, error) { return Parse(answersJSON) }

// Parse parses and validates a dataset.
func Parse(data []byte) (*Dataset, error) {
	var d Dataset
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return nil, fmt.Errorf("benchmark dataset: %w", err)
	}
	for _, m := range d.Mysteries {
		if len(m.Fragments) < 3 || len(m.Fragments) > 6 {
			return nil, fmt.Errorf("benchmark mystery %q must have 3–6 fragments", m.ID)
		}
		for i, c := range m.Cases {
			if strings.TrimSpace(c.Guess) == "" || c.Category == "" {
				return nil, fmt.Errorf("benchmark mystery %q case %d is incomplete", m.ID, i+1)
			}
			switch c.Answer {
			case "", evaluator.AnswerYes, evaluator.AnswerNo, evaluator.AnswerIrrelevant, AnswerNone:
			default:
				return nil, fmt.Errorf("benchmark mystery %q case %d has unknown answer %q", m.ID, i+1, c.Answer)
			}
			for _, p := range c.Expect {
				if p < 1 || p > len(m.Fragments) {
					return nil, fmt.Errorf("benchmark mystery %q case %d expects unknown fragment %d", m.ID, i+1, p)
				}
			}
		}
	}
	return &d, nil
}

// Counts is a confusion matrix over (guess, fragment) pairs.
type Counts struct {
	TP int `json:"true_positives"`
	FP int `json:"false_positives"`
	FN int `json:"false_negatives"`
	TN int `json:"true_negatives"`
}

// FPRate is the share of unearned fragments that were revealed.
func (c Counts) FPRate() float64 {
	if c.FP+c.TN == 0 {
		return 0
	}
	return float64(c.FP) / float64(c.FP+c.TN)
}

// FNRate is the share of earned fragments that were withheld.
func (c Counts) FNRate() float64 {
	if c.FN+c.TP == 0 {
		return 0
	}
	return float64(c.FN) / float64(c.FN+c.TP)
}

// Miss is a case the model got wrong.
type Miss struct {
	Mystery  string `json:"mystery"`
	Category string `json:"category"`
	Guess    string `json:"guess"`
	Expected []int  `json:"expected"`
	Got      []int  `json:"got"`
}

// AnswerMiss is a case whose yes/no answer was wrong.
type AnswerMiss struct {
	Mystery  string `json:"mystery"`
	Category string `json:"category"`
	Guess    string `json:"guess"`
	Expected string `json:"expected"`
	Got      string `json:"got"`
}

// Report is the result for one model configuration.
type Report struct {
	Model       string            `json:"model"`
	Effort      string            `json:"effort"`
	Provider    string            `json:"provider"`
	Cases       int               `json:"cases"`
	Exact       int               `json:"exact_matches"`
	Errors      int               `json:"errors"`
	Counts      Counts            `json:"counts"`
	ByCategory  map[string]Counts `json:"by_category"`
	ExactByCat  map[string][2]int `json:"exact_by_category"` // [exact, total]
	AvgMS       float64           `json:"avg_latency_ms"`
	P95MS       float64           `json:"p95_latency_ms"`
	CostUSD     float64           `json:"cost_usd"`
	CostPerCase float64           `json:"cost_per_guess_usd"`
	InputTok    int64             `json:"input_tokens"`
	OutputTok   int64             `json:"output_tokens"`
	CacheRead   int64             `json:"cache_read_tokens"`
	CacheWrite  int64             `json:"cache_write_tokens"`
	Misses      []Miss            `json:"misses"`
	// Answers counts the cases with an answer label; AnswersRight those the
	// model answered as labelled.
	Answers      int          `json:"answers"`
	AnswersRight int          `json:"answers_right"`
	AnswerMisses []AnswerMiss `json:"answer_misses"`
	Started      time.Time    `json:"started"`
}

// recorder collects usage in memory; benchmarks never touch the database.
type recorder struct {
	mu   sync.Mutex
	rows []store.UsageRecord
}

func (r *recorder) InsertUsage(_ context.Context, u store.UsageRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows = append(r.rows, u)
	return nil
}

func (r *recorder) SpendOn(context.Context, gametime.Date) (float64, float64, error) {
	return 0, 0, nil
}

func equalSets(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[int]bool{}
	for _, v := range a {
		seen[v] = true
	}
	for _, v := range b {
		if !seen[v] {
			return false
		}
	}
	return true
}

// Run evaluates the whole dataset with one model configuration.
func Run(ctx context.Context, cfg *config.Config, client ai.Completer, rec *recorder, d *Dataset, model config.ModelConfig, concurrency int, log *slog.Logger) *Report {
	local := *cfg
	local.Evaluation = model
	local.FallbackEnabled = false
	local.EvaluationCacheOn = false
	ev := evaluator.New(client, &local, nil, log)

	rep := &Report{Model: model.Model, Effort: model.Effort, Provider: cfg.AIProvider, ByCategory: map[string]Counts{},
		ExactByCat: map[string][2]int{}, Started: time.Now().UTC(), Misses: []Miss{}, AnswerMisses: []AnswerMiss{}}
	type job struct {
		m *evaluator.Mystery
		c Case
		n int
	}
	var jobs []job
	for _, bm := range d.Mysteries {
		em := &evaluator.Mystery{Title: bm.Title, Story: bm.Story, Question: bm.Question}
		for i, f := range bm.Fragments {
			em.Fragments = append(em.Fragments, store.Fragment{Position: i + 1, Body: f.Body, RequiredFacts: f.RequiredFacts, OptionalFacts: f.OptionalFacts, Criteria: f.Criteria})
		}
		for _, c := range bm.Cases {
			jobs = append(jobs, job{em, c, len(bm.Fragments)})
		}
	}
	rep.Cases = len(jobs)
	var mu sync.Mutex
	var latencies []float64
	sem := make(chan struct{}, max(concurrency, 1))
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			start := time.Now()
			res, err := ev.Evaluate(ctx, j.m, evaluator.Sanitize(j.c.Guess))
			ms := float64(time.Since(start).Microseconds()) / 1000
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				rep.Errors++
				return
			}
			latencies = append(latencies, ms)
			want, got := map[int]bool{}, map[int]bool{}
			for _, p := range j.c.Expect {
				want[p] = true
			}
			for _, p := range res.Identified {
				got[p] = true
			}
			cat := rep.ByCategory[j.c.Category]
			for p := 1; p <= j.n; p++ {
				switch {
				case want[p] && got[p]:
					rep.Counts.TP++
					cat.TP++
				case !want[p] && got[p]:
					rep.Counts.FP++
					cat.FP++
				case want[p] && !got[p]:
					rep.Counts.FN++
					cat.FN++
				default:
					rep.Counts.TN++
					cat.TN++
				}
			}
			rep.ByCategory[j.c.Category] = cat
			e := rep.ExactByCat[j.c.Category]
			e[1]++
			if equalSets(j.c.Expect, res.Identified) {
				rep.Exact++
				e[0]++
			} else {
				got := append([]int{}, res.Identified...)
				sort.Ints(got)
				rep.Misses = append(rep.Misses, Miss{Mystery: j.m.Title, Category: j.c.Category, Guess: j.c.Guess, Expected: j.c.Expect, Got: got})
			}
			rep.ExactByCat[j.c.Category] = e
			if j.c.Answer != "" {
				got := res.Answer
				if got == "" {
					got = AnswerNone
				}
				rep.Answers++
				if got == j.c.Answer {
					rep.AnswersRight++
				} else {
					rep.AnswerMisses = append(rep.AnswerMisses, AnswerMiss{Mystery: j.m.Title, Category: j.c.Category, Guess: j.c.Guess, Expected: j.c.Answer, Got: got})
				}
			}
		}()
	}
	wg.Wait()
	sort.Float64s(latencies)
	if n := len(latencies); n > 0 {
		var sum float64
		for _, v := range latencies {
			sum += v
		}
		rep.AvgMS = sum / float64(n)
		rep.P95MS = latencies[min(n-1, n*95/100)]
	}
	sort.Slice(rep.Misses, func(a, b int) bool {
		if rep.Misses[a].Mystery != rep.Misses[b].Mystery {
			return rep.Misses[a].Mystery < rep.Misses[b].Mystery
		}
		return rep.Misses[a].Guess < rep.Misses[b].Guess
	})
	sort.Slice(rep.AnswerMisses, func(a, b int) bool { return rep.AnswerMisses[a].Guess < rep.AnswerMisses[b].Guess })
	rec.mu.Lock()
	for _, u := range rec.rows {
		if u.Model == model.Model && u.Effort == model.Effort {
			rep.CostUSD += u.CostUSD
			rep.InputTok += u.InputTokens
			rep.OutputTok += u.OutputTokens
			rep.CacheRead += u.CacheReadTokens
			rep.CacheWrite += u.CacheWriteTokens
		}
	}
	rec.mu.Unlock()
	if rep.Cases > 0 {
		rep.CostPerCase = rep.CostUSD / float64(rep.Cases)
	}
	return rep
}

// Markdown renders reports as a Markdown document.
func Markdown(reports []*Report, d *Dataset) string {
	var b strings.Builder
	total := 0
	for _, m := range d.Mysteries {
		total += len(m.Cases)
	}
	fmt.Fprintf(&b, "Dataset: %d mysteries, %d labelled guesses (dataset version %d).\n\n", len(d.Mysteries), total, d.Version)
	b.WriteString("| Model | Effort | Provider | Exact match | False-positive rate | False-negative rate | FP | FN | Yes/no answers | Errors | Avg latency | p95 latency | Cost / guess |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, r := range reports {
		answers := "–"
		if r.Answers > 0 {
			answers = fmt.Sprintf("%d/%d (%.1f%%)", r.AnswersRight, r.Answers, pct(r.AnswersRight, r.Answers))
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %d/%d (%.1f%%) | %.1f%% | %.1f%% | %d | %d | %s | %d | %.0f ms | %.0f ms | $%.6f |\n",
			r.Model, r.Effort, r.Provider, r.Exact, r.Cases, pct(r.Exact, r.Cases), 100*r.Counts.FPRate(), 100*r.Counts.FNRate(),
			r.Counts.FP, r.Counts.FN, answers, r.Errors, r.AvgMS, r.P95MS, r.CostPerCase)
	}
	for _, r := range reports {
		fmt.Fprintf(&b, "\n### %s (%s effort, %s provider)\n\n", r.Model, r.Effort, r.Provider)
		b.WriteString("| Category | Exact match | False positives | False negatives |\n|---|---|---|---|\n")
		cats := make([]string, 0, len(r.ExactByCat))
		for c := range r.ExactByCat {
			cats = append(cats, c)
		}
		sort.Strings(cats)
		for _, c := range cats {
			e := r.ExactByCat[c]
			fmt.Fprintf(&b, "| %s | %d/%d | %d | %d |\n", c, e[0], e[1], r.ByCategory[c].FP, r.ByCategory[c].FN)
		}
		if len(r.Misses) > 0 {
			b.WriteString("\nMismatches:\n\n")
			for _, m := range r.Misses {
				fmt.Fprintf(&b, "- [%s / %s] %q — expected %v, got %v\n", m.Mystery, m.Category, m.Guess, m.Expected, m.Got)
			}
		}
		if len(r.AnswerMisses) > 0 {
			b.WriteString("\nWrong yes/no answers:\n\n")
			for _, m := range r.AnswerMisses {
				fmt.Fprintf(&b, "- [%s / %s] %q — expected %s, got %s\n", m.Mystery, m.Category, m.Guess, m.Expected, m.Got)
			}
		}
	}
	return b.String()
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return 100 * float64(a) / float64(b)
}

// Main implements the "bench" command.
func Main(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	models := fs.String("models", "", "comma-separated model:effort pairs (default: the configured evaluation model and claude-sonnet-5-5 at the same effort)")
	jsonOut := fs.String("json", "", "also write the full results to this JSON file")
	concurrency := fs.Int("concurrency", 4, "parallel requests")
	set := fs.String("set", "held-out", "which cases to run: held-out (fragment verdicts) or answers (yes/no answers)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	// The benchmark needs no database; satisfy configuration validation.
	cfg, err := config.LoadFrom(func(k string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		switch k {
		case "DATABASE_URL":
			return "postgres://unused/unused"
		case "AI_DAILY_BUDGET_USD":
			return "0"
		}
		return ""
	}, os.ReadFile)
	if err != nil {
		return err
	}
	var d *Dataset
	switch *set {
	case "held-out":
		d, err = Load()
	case "answers":
		d, err = LoadAnswers()
	default:
		err = fmt.Errorf("unknown -set %q (use held-out or answers)", *set)
	}
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	baseURL, key := cfg.AnthropicBaseURL, cfg.AnthropicAPIKey
	if cfg.AIProvider == config.ProviderMock {
		fake := fakeanthropic.New()
		url, err := fake.Start()
		if err != nil {
			return err
		}
		defer fake.Close()
		baseURL, key = url, "mock-key-not-a-secret"
		fmt.Fprintln(out, "NOTE: AI_PROVIDER=mock. These numbers describe the rule-based mock referee, not a Claude model.")
		fmt.Fprintln(out)
	} else if key == "" {
		return fmt.Errorf("ANTHROPIC_API_KEY is required to benchmark real models (or set AI_PROVIDER=mock to exercise the harness)")
	}
	rec := &recorder{}
	client, err := ai.NewClient(ai.Options{Config: cfg, BaseURL: baseURL, APIKey: key, Provider: cfg.AIProvider, Recorder: rec,
		Calendar: gametime.Calendar{Clock: gametime.SystemClock{}, Loc: cfg.Timezone}, Logger: log})
	if err != nil {
		return err
	}
	var configs []config.ModelConfig
	if *models == "" {
		configs = []config.ModelConfig{cfg.Evaluation, {Model: "claude-sonnet-5-5", Effort: cfg.Evaluation.Effort, MaxTokens: cfg.Evaluation.MaxTokens}}
		if cfg.Evaluation.Model == "claude-sonnet-5-5" {
			configs = configs[:1]
		}
	} else {
		for _, spec := range strings.Split(*models, ",") {
			name, effort, _ := strings.Cut(strings.TrimSpace(spec), ":")
			if effort == "" {
				effort = cfg.Evaluation.Effort
			}
			configs = append(configs, config.ModelConfig{Model: name, Effort: effort, MaxTokens: cfg.Evaluation.MaxTokens})
		}
	}
	var reports []*Report
	for _, mc := range configs {
		fmt.Fprintf(os.Stderr, "running %s (%s)…\n", mc.Model, mc.Effort)
		reports = append(reports, Run(context.Background(), cfg, client, rec, d, mc, *concurrency, log))
	}
	fmt.Fprint(out, Markdown(reports, d))
	if *jsonOut != "" {
		b, _ := json.MarshalIndent(map[string]any{"dataset_version": d.Version, "reports": reports}, "", "  ")
		if err := os.WriteFile(*jsonOut, append(b, '\n'), 0o600); err != nil {
			return err
		}
	}
	return nil
}
