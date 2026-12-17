package generator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/isensehostility/whattheclue/internal/ai"
	"github.com/isensehostility/whattheclue/internal/config"
	"github.com/isensehostility/whattheclue/internal/store"
)

// Lookup is the read access the pipeline needs.
type Lookup interface {
	RecentSummaries(ctx context.Context, limit int) ([]store.RecentSummary, error)
	TitleExists(ctx context.Context, title string) (bool, error)
}

// Pipeline runs the generation stages.
type Pipeline struct {
	ai     ai.Completer
	cfg    *config.Config
	lookup Lookup
	log    *slog.Logger
}

// NewPipeline creates a pipeline.
func NewPipeline(client ai.Completer, cfg *config.Config, lookup Lookup, log *slog.Logger) *Pipeline {
	if log == nil {
		log = slog.Default()
	}
	return &Pipeline{ai: client, cfg: cfg, lookup: lookup, log: log}
}

// Input describes one pipeline run.
type Input struct {
	Category     string     // target category; empty lets the pipeline choose
	Instructions string     // optional editor instructions
	Source       *Candidate // when set, revise this mystery instead of writing a new one
	IgnoreTitle  string     // title that may already exist (the mystery being revised)
	JobID        *string
}

// BlindSolve is the independent solver's output.
type BlindSolve struct {
	Explanations []struct {
		Explanation  string `json:"explanation"`
		Plausibility string `json:"plausibility"`
	} `json:"explanations"`
	HardestDetails []string `json:"hardest_details"`
}

// Critique is the editor's assessment.
type Critique struct {
	Scores struct {
		Logic           int `json:"logic"`
		Fairness        int `json:"fairness"`
		Originality     int `json:"originality"`
		Surprise        int `json:"surprise"`
		Clarity         int `json:"clarity"`
		Discoverability int `json:"discoverability"`
	} `json:"scores"`
	SolutionUniqueness      string   `json:"solution_uniqueness"`
	AlternativeExplanations []string `json:"alternative_explanations"`
	Contradictions          []string `json:"contradictions"`
	SpoilerLeaks            []string `json:"spoiler_leaks"`
	FragmentAssessments     []struct {
		Fragment     int    `json:"fragment"`
		Discoverable string `json:"discoverable"`
		Independent  bool   `json:"independent"`
		Filler       bool   `json:"filler"`
		Note         string `json:"note"`
	} `json:"fragment_assessments"`
	SimilarToRecent struct {
		IsSimilar bool   `json:"is_similar"`
		Title     string `json:"title"`
	} `json:"similar_to_recent"`
	Moderation struct {
		Acceptable bool   `json:"acceptable"`
		Concern    string `json:"concern"`
	} `json:"moderation"`
	Difficulty      int      `json:"difficulty"`
	Verdict         string   `json:"verdict"`
	RequiredChanges []string `json:"required_changes"`
	Summary         string   `json:"summary"`
}

// Decisions of the approval gate.
const (
	DecisionApprove = "approve"
	DecisionRevise  = "revise"
	DecisionReject  = "reject"
)

// Outcome is the result of a pipeline run that did not fail technically.
type Outcome struct {
	Candidate  *Candidate
	Approved   bool
	Reason     string
	Rounds     int
	Reviews    []store.Review
	Quality    map[string]any
	Generation map[string]any
}

// Decide applies the approval gate to a critique. The editor model's verdict
// alone is not enough: the scores and findings must also clear fixed
// thresholds, so a lenient "approve" cannot wave through a flawed candidate.
func Decide(c *Critique, fragments int) (decision string, reasons []string) {
	if !c.Moderation.Acceptable {
		return DecisionReject, []string{"content policy: " + c.Moderation.Concern}
	}
	if c.SimilarToRecent.IsSimilar {
		return DecisionReject, []string{"too similar to a recent mystery: " + c.SimilarToRecent.Title}
	}
	if c.Verdict == DecisionReject {
		return DecisionReject, []string{"editor rejected: " + c.Summary}
	}
	s := c.Scores
	if s.Logic <= 2 || s.Fairness <= 2 || s.Originality <= 1 {
		return DecisionReject, []string{fmt.Sprintf("core scores too low (logic %d, fairness %d, originality %d)", s.Logic, s.Fairness, s.Originality)}
	}
	if s.Logic < 4 {
		reasons = append(reasons, fmt.Sprintf("logic score %d is below 4", s.Logic))
	}
	if s.Fairness < 4 {
		reasons = append(reasons, fmt.Sprintf("fairness score %d is below 4", s.Fairness))
	}
	for name, v := range map[string]int{"originality": s.Originality, "surprise": s.Surprise, "clarity": s.Clarity, "discoverability": s.Discoverability} {
		if v < 3 {
			reasons = append(reasons, fmt.Sprintf("%s score %d is below 3", name, v))
		}
	}
	if c.SolutionUniqueness == "contested" {
		reasons = append(reasons, "an alternative explanation is as plausible as the intended solution")
	}
	for _, x := range c.Contradictions {
		reasons = append(reasons, "contradiction: "+x)
	}
	for _, x := range c.SpoilerLeaks {
		reasons = append(reasons, "spoiler leak: "+x)
	}
	seen := map[int]bool{}
	for _, fa := range c.FragmentAssessments {
		seen[fa.Fragment] = true
		switch {
		case fa.Fragment < 1 || fa.Fragment > fragments:
			reasons = append(reasons, fmt.Sprintf("assessment refers to fragment %d, which does not exist", fa.Fragment))
		case fa.Filler:
			reasons = append(reasons, fmt.Sprintf("fragment %d is filler: %s", fa.Fragment, fa.Note))
		case fa.Discoverable == "unlikely":
			reasons = append(reasons, fmt.Sprintf("fragment %d cannot realistically be discovered: %s", fa.Fragment, fa.Note))
		case !fa.Independent:
			reasons = append(reasons, fmt.Sprintf("fragment %d overlaps with another fragment: %s", fa.Fragment, fa.Note))
		}
	}
	for i := 1; i <= fragments; i++ {
		if !seen[i] {
			reasons = append(reasons, fmt.Sprintf("fragment %d was not assessed", i))
		}
	}
	if c.Verdict == DecisionApprove && len(reasons) == 0 {
		return DecisionApprove, nil
	}
	for _, x := range c.RequiredChanges {
		reasons = append(reasons, x)
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "editor asked for a revision: "+c.Summary)
	}
	return DecisionRevise, reasons
}

// PickCategory chooses the category that is least represented among recent mysteries.
func PickCategory(recent []store.RecentSummary) string {
	counts := map[string]int{}
	for _, r := range recent {
		counts[r.Category]++
	}
	best, bestN := Categories[0], int(^uint(0)>>1)
	// Rotate the starting point so ties do not always resolve to the first category.
	offset := len(recent) % len(Categories)
	for i := range Categories {
		c := Categories[(i+offset)%len(Categories)]
		if counts[c] < bestN {
			best, bestN = c, counts[c]
		}
	}
	return best
}

func (p *Pipeline) policy() string {
	if strings.TrimSpace(p.cfg.ModerationPolicy) != "" {
		return p.cfg.ModerationPolicy
	}
	return DefaultModerationPolicy
}

func wrapInput(lead string, payload any) string {
	b, _ := json.MarshalIndent(payload, "", "  ")
	return lead + "\n\n<input>\n" + string(b) + "\n</input>"
}

func (p *Pipeline) call(ctx context.Context, purpose string, model config.ModelConfig, system, user string, schema map[string]any, jobID *string, out any) error {
	resp, err := p.ai.Complete(ctx, ai.Request{
		Purpose: purpose,
		Model:   model,
		System:  []ai.SystemBlock{{Text: system, Cache: true}},
		User:    user,
		Schema:  schema,
		Timeout: p.cfg.GenerationTimeout,
		Stream:  true,
		JobID:   jobID,
	})
	if err != nil {
		return err
	}
	if err := ai.DecodeStrict(resp.Text, out); err != nil {
		return fmt.Errorf("%s returned output that does not match the schema: %w", purpose, err)
	}
	return nil
}

func (p *Pipeline) generate(ctx context.Context, in Input, category string, recent []store.RecentSummary) (*Candidate, error) {
	payload := map[string]any{
		"category":             category,
		"category_description": CategoryLabels[category],
		"content_policy":       p.policy(),
		"recent_mysteries":     recent,
	}
	if s := strings.TrimSpace(in.Instructions); s != "" {
		payload["editor_instructions"] = s
	}
	var c Candidate
	if err := p.call(ctx, ai.PurposeGeneration, p.cfg.Generation, generateSystem, wrapInput("Write one new mystery.", payload), candidateSchema, in.JobID, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

func (p *Pipeline) repair(ctx context.Context, in Input, c *Candidate, problems []string, recent []store.RecentSummary) (*Candidate, error) {
	payload := map[string]any{
		"candidate":        c,
		"problems_to_fix":  problems,
		"content_policy":   p.policy(),
		"recent_mysteries": recent,
	}
	var out Candidate
	if err := p.call(ctx, ai.PurposeRepair, p.cfg.Generation, repairSystem, wrapInput("Revise this mystery so that every listed problem is fixed.", payload), candidateSchema, in.JobID, &out); err != nil {
		return nil, err
	}
	out.Kind = c.Kind
	return &out, nil
}

func (p *Pipeline) blindSolve(ctx context.Context, in Input, c *Candidate) (*BlindSolve, error) {
	// Only what a player sees goes into this request.
	payload := map[string]any{"title": c.Title, "situation": c.Story, "question": c.Question}
	var out BlindSolve
	if err := p.call(ctx, ai.PurposeBlindSolve, p.cfg.Validation, blindSolveSystem, wrapInput("Solve this mystery.", payload), blindSolveSchema, in.JobID, &out); err != nil {
		return nil, err
	}
	if len(out.Explanations) == 0 {
		return nil, errors.New("blind_solve returned no explanations")
	}
	return &out, nil
}

func (p *Pipeline) critique(ctx context.Context, in Input, c *Candidate, blind *BlindSolve, recent []store.RecentSummary) (*Critique, error) {
	payload := map[string]any{
		"candidate":                c,
		"blind_solver_explanation": blind,
		"recent_mysteries":         recent,
		"content_policy":           p.policy(),
	}
	var out Critique
	if err := p.call(ctx, ai.PurposeCritique, p.cfg.Validation, critiqueSystem, wrapInput("Review this candidate mystery.", payload), critiqueSchema, in.JobID, &out); err != nil {
		return nil, err
	}
	if err := out.validate(); err != nil {
		return nil, fmt.Errorf("critique returned an incomplete assessment: %w", err)
	}
	return &out, nil
}

// validate checks that a decoded critique is complete. Structured outputs
// already enforce the schema; this is the server-side check that does not
// depend on it, so a truncated or partial assessment is a retryable technical
// failure and never an editorial decision.
func (c *Critique) validate() error {
	s := c.Scores
	for name, v := range map[string]int{"logic": s.Logic, "fairness": s.Fairness, "originality": s.Originality, "surprise": s.Surprise, "clarity": s.Clarity, "discoverability": s.Discoverability} {
		if v < 1 || v > 5 {
			return fmt.Errorf("score %s is %d, outside 1–5", name, v)
		}
	}
	switch c.Verdict {
	case DecisionApprove, DecisionRevise, DecisionReject:
	default:
		return fmt.Errorf("unknown verdict %q", c.Verdict)
	}
	switch c.SolutionUniqueness {
	case "unique", "dominant", "contested":
	default:
		return fmt.Errorf("unknown solution_uniqueness %q", c.SolutionUniqueness)
	}
	for _, fa := range c.FragmentAssessments {
		switch fa.Discoverable {
		case "yes", "with_effort", "unlikely":
		default:
			return fmt.Errorf("unknown discoverable value %q", fa.Discoverable)
		}
	}
	return nil
}

func rawJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func strPtr(s string) *string { return &s }

// Run executes the pipeline. A returned error is a technical failure that may
// be retried; a weak candidate is not an error but an Outcome with Approved=false.
func (p *Pipeline) Run(ctx context.Context, in Input) (*Outcome, error) {
	recent, err := p.lookup.RecentSummaries(ctx, 40)
	if err != nil {
		return nil, fmt.Errorf("load recent mysteries: %w", err)
	}
	if recent == nil {
		recent = []store.RecentSummary{}
	}
	category := in.Category
	if !ValidCategory(category) {
		category = PickCategory(recent)
	}
	out := &Outcome{Generation: map[string]any{
		"prompt_version":    PromptVersion,
		"generation_model":  p.cfg.Generation.Model,
		"generation_effort": p.cfg.Generation.Effort,
		"validation_model":  p.cfg.Validation.Model,
		"validation_effort": p.cfg.Validation.Effort,
		"target_category":   category,
		"revision_of_title": in.IgnoreTitle,
	}}
	genModel, valModel := p.cfg.Generation.Model, p.cfg.Validation.Model
	version := PromptVersion

	var cand *Candidate
	if in.Source != nil {
		problems := []string{"The editor asked for this mystery to be improved."}
		if s := strings.TrimSpace(in.Instructions); s != "" {
			problems = []string{s}
		}
		cand, err = p.repair(ctx, in, in.Source, problems, recent)
	} else {
		cand, err = p.generate(ctx, in, category, recent)
	}
	if err != nil {
		return nil, err
	}

	maxRounds := p.cfg.MaxRepairRounds + 1
	for round := 1; ; round++ {
		cand.Normalise()
		out.Candidate, out.Rounds = cand, round

		issues := ValidateStructure(cand)
		if cand.Title != "" && !strings.EqualFold(cand.Title, in.IgnoreTitle) {
			exists, err := p.lookup.TitleExists(ctx, cand.Title)
			if err != nil {
				return nil, err
			}
			if exists {
				issues = append(issues, fmt.Sprintf("the title %q is already used by another mystery; choose a different title", cand.Title))
			}
		}
		if len(issues) > 0 {
			out.Reviews = append(out.Reviews, store.Review{Round: round, Stage: "critique", Verdict: strPtr(DecisionRevise),
				Details: rawJSON(map[string]any{"structural_issues": issues}), Model: strPtr("structural-validation"), PromptVersion: &version})
			if round >= maxRounds {
				out.Reason = "structural problems remained after repair: " + strings.Join(issues, "; ")
				out.Quality = map[string]any{"decision": DecisionReject, "structural_issues": issues}
				return out, nil
			}
			if cand, err = p.repair(ctx, in, cand, issues, recent); err != nil {
				return nil, err
			}
			continue
		}

		blind, err := p.blindSolve(ctx, in, cand)
		if err != nil {
			return nil, err
		}
		crit, err := p.critique(ctx, in, cand, blind, recent)
		if err != nil {
			return nil, err
		}
		decision, reasons := Decide(crit, len(cand.Fragments))
		out.Reviews = append(out.Reviews,
			store.Review{Round: round, Stage: "blind_solve", Details: rawJSON(blind), Model: &valModel, PromptVersion: &version},
			store.Review{Round: round, Stage: "critique", Verdict: strPtr(decision),
				Details: rawJSON(map[string]any{"critique": crit, "gate_reasons": reasons}), Model: &valModel, PromptVersion: &version},
		)
		out.Quality = map[string]any{
			"decision":            decision,
			"scores":              crit.Scores,
			"solution_uniqueness": crit.SolutionUniqueness,
			"editor_difficulty":   crit.Difficulty,
			"summary":             crit.Summary,
			"gate_reasons":        reasons,
			"rounds":              round,
		}
		p.log.Info("mystery candidate reviewed", "round", round, "decision", decision, "category", cand.Category,
			"logic", crit.Scores.Logic, "fairness", crit.Scores.Fairness, "originality", crit.Scores.Originality)

		switch decision {
		case DecisionApprove:
			if crit.Difficulty >= 1 && crit.Difficulty <= 5 {
				cand.Difficulty = crit.Difficulty // the independent estimate wins over the author's
			}
			out.Approved = true
			out.Generation["rounds"] = round
			_ = genModel
			return out, nil
		case DecisionReject:
			out.Reason = strings.Join(reasons, "; ")
			out.Generation["rounds"] = round
			return out, nil
		}
		if round >= maxRounds {
			out.Reason = fmt.Sprintf("still not good enough after %d repair round(s): %s", p.cfg.MaxRepairRounds, strings.Join(reasons, "; "))
			out.Quality["decision"] = DecisionReject
			out.Generation["rounds"] = round
			return out, nil
		}
		if cand, err = p.repair(ctx, in, cand, reasons, recent); err != nil {
			return nil, err
		}
	}
}
