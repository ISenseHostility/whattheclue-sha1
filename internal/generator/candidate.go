// Package generator produces original mysteries with a multi-stage Claude
// pipeline: generate, validate structure, blind-solve, critique, repair or
// reject. Generation and critical review are always separate requests so a
// candidate is never approved by the request that wrote it.
package generator

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/isensehostility/whattheclue/internal/store"
)

// Categories are the supported mystery categories.
var Categories = []string{
	"crime", "psychological", "coincidence", "accident", "hidden_identity",
	"technology", "historical", "dark_humor", "misunderstanding", "seemingly_supernatural",
}

// CategoryLabels are human-readable names used in prompts and the admin UI.
var CategoryLabels = map[string]string{
	"crime":                  "Crime",
	"psychological":          "Psychological mystery",
	"coincidence":            "Strange coincidence",
	"accident":               "Accident",
	"hidden_identity":        "Hidden identity",
	"technology":             "Technology",
	"historical":             "Historical mystery",
	"dark_humor":             "Dark humour",
	"misunderstanding":       "Unexpected misunderstanding",
	"seemingly_supernatural": "Supernatural-seeming situation with a logical explanation",
}

// ValidCategory reports whether c is a known category.
func ValidCategory(c string) bool {
	_, ok := CategoryLabels[c]
	return ok
}

// CandidateFragment is one paragraph of a candidate solution.
type CandidateFragment struct {
	Body          string   `json:"body"`
	RequiredFacts []string `json:"required_facts"`
	OptionalFacts []string `json:"optional_facts"`
	Criteria      string   `json:"criteria"`
}

// Candidate is a mystery as produced by the generator, a seed file or an admin edit.
type Candidate struct {
	Kind           string              `json:"kind,omitempty"`
	Title          string              `json:"title"`
	Category       string              `json:"category"`
	Difficulty     int                 `json:"difficulty"`
	Story          string              `json:"story"`
	Question       string              `json:"question"`
	PremiseSummary string              `json:"premise_summary"`
	Fragments      []CandidateFragment `json:"fragments"`
}

// candidateSchema is the structured-output schema for generation and repair.
// Length and count limits are enforced in ValidateStructure, because JSON
// Schema length constraints are not part of structured outputs.
var candidateSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"title":           map[string]any{"type": "string"},
		"category":        map[string]any{"type": "string", "enum": Categories},
		"difficulty":      map[string]any{"type": "integer", "enum": []int{1, 2, 3, 4, 5}},
		"story":           map[string]any{"type": "string"},
		"question":        map[string]any{"type": "string"},
		"premise_summary": map[string]any{"type": "string"},
		"fragments": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"body":           map[string]any{"type": "string"},
					"required_facts": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"optional_facts": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"criteria":       map[string]any{"type": "string"},
				},
				"required":             []string{"body", "required_facts", "optional_facts", "criteria"},
				"additionalProperties": false,
			},
		},
	},
	"required":             []string{"title", "category", "difficulty", "story", "question", "premise_summary", "fragments"},
	"additionalProperties": false,
}

func wordCount(s string) int { return len(strings.Fields(s)) }

// Limits for structural validation. The targets given to the model are
// narrower (story 25–65 words, solution 90–180 words); the hard limits leave a
// little slack so good mysteries are not thrown away over two words.
const (
	minStoryWords    = 18
	maxStoryWords    = 80
	minSolutionWords = 75
	maxSolutionWords = 220
	minFragmentWords = 8
	minFragments     = 3
	maxFragments     = 6
	maxRequiredFacts = 3
)

// Normalise trims whitespace throughout the candidate.
func (c *Candidate) Normalise() {
	c.Title = strings.TrimSpace(c.Title)
	c.Story = strings.TrimSpace(c.Story)
	c.Question = strings.TrimSpace(c.Question)
	c.PremiseSummary = strings.TrimSpace(c.PremiseSummary)
	c.Category = strings.TrimSpace(strings.ToLower(c.Category))
	for i := range c.Fragments {
		f := &c.Fragments[i]
		f.Body = strings.TrimSpace(f.Body)
		f.Criteria = strings.TrimSpace(f.Criteria)
		f.RequiredFacts = cleanList(f.RequiredFacts)
		f.OptionalFacts = cleanList(f.OptionalFacts)
	}
}

func cleanList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// SolutionWords returns the total word count of all fragments.
func (c *Candidate) SolutionWords() int {
	n := 0
	for _, f := range c.Fragments {
		n += wordCount(f.Body)
	}
	return n
}

// ValidateStructure checks everything about a candidate that code can check.
// It returns a list of concrete problems (empty when the candidate is sound).
func ValidateStructure(c *Candidate) []string {
	var issues []string
	add := func(format string, args ...any) { issues = append(issues, fmt.Sprintf(format, args...)) }

	if n := utf8.RuneCountInString(c.Title); n < 3 || n > 80 {
		add("title must be 3–80 characters (is %d)", n)
	}
	if !ValidCategory(c.Category) {
		add("category %q is not one of the supported categories", c.Category)
	}
	if c.Difficulty < 1 || c.Difficulty > 5 {
		add("difficulty must be between 1 and 5 (is %d)", c.Difficulty)
	}
	if n := wordCount(c.Story); n < minStoryWords || n > maxStoryWords {
		add("the player-facing story has %d words; aim for 25–65", n)
	}
	if n := utf8.RuneCountInString(c.Question); n < 2 || n > 160 {
		add("the question must be 2–160 characters")
	} else if !strings.HasSuffix(c.Question, "?") {
		add("the question must end with a question mark")
	}
	if c.PremiseSummary == "" || utf8.RuneCountInString(c.PremiseSummary) > 400 {
		add("premise_summary must be a single sentence of at most 400 characters")
	}
	if n := len(c.Fragments); n < minFragments || n > maxFragments {
		add("the solution must have 3–6 fragments (has %d)", n)
	}
	if n := c.SolutionWords(); len(c.Fragments) > 0 && (n < minSolutionWords || n > maxSolutionWords) {
		add("the complete solution has %d words; aim for 90–180", n)
	}
	seenBody := map[string]bool{}
	for i, f := range c.Fragments {
		label := fmt.Sprintf("fragment %d", i+1)
		if n := wordCount(f.Body); n < minFragmentWords {
			add("%s is too short to carry discoverable information (%d words)", label, n)
		}
		if utf8.RuneCountInString(f.Body) > 1000 {
			add("%s is longer than 1000 characters", label)
		}
		key := strings.ToLower(f.Body)
		if seenBody[key] {
			add("%s repeats another fragment", label)
		}
		seenBody[key] = true
		if len(f.RequiredFacts) == 0 {
			add("%s has no required facts", label)
		}
		if len(f.RequiredFacts) > maxRequiredFacts {
			add("%s has %d required facts; use at most %d so it stays discoverable", label, len(f.RequiredFacts), maxRequiredFacts)
		}
		for _, fact := range f.RequiredFacts {
			if utf8.RuneCountInString(fact) > 240 {
				add("%s has a required fact longer than 240 characters", label)
			}
		}
		if f.Criteria == "" {
			add("%s has no evaluation criteria", label)
		}
	}
	return issues
}

// ToMystery converts a validated candidate into a storable mystery.
func (c *Candidate) ToMystery(status, source string) *store.Mystery {
	m := &store.Mystery{
		Kind:           c.Kind,
		Status:         status,
		Source:         source,
		Title:          c.Title,
		Story:          c.Story,
		Question:       c.Question,
		Difficulty:     c.Difficulty,
		Category:       c.Category,
		PremiseSummary: c.PremiseSummary,
		Language:       "en",
	}
	if m.Kind == "" {
		m.Kind = "daily"
	}
	for i, f := range c.Fragments {
		m.Fragments = append(m.Fragments, store.Fragment{
			Position: i + 1, Body: f.Body, RequiredFacts: f.RequiredFacts, OptionalFacts: f.OptionalFacts, Criteria: f.Criteria,
		})
	}
	return m
}

// FromMystery converts a stored mystery back into a candidate (for revision).
func FromMystery(m *store.Mystery) *Candidate {
	c := &Candidate{Kind: m.Kind, Title: m.Title, Category: m.Category, Difficulty: m.Difficulty, Story: m.Story,
		Question: m.Question, PremiseSummary: m.PremiseSummary}
	for _, f := range m.Fragments {
		c.Fragments = append(c.Fragments, CandidateFragment{Body: f.Body, RequiredFacts: f.RequiredFacts, OptionalFacts: f.OptionalFacts, Criteria: f.Criteria})
	}
	return c
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// StorageCopy returns a copy of a (possibly malformed) candidate that satisfies
// the database constraints, so that rejected candidates can be kept for review
// exactly once, whatever the model produced.
func (c *Candidate) StorageCopy() *Candidate {
	out := *c
	out.Title = truncateRunes(out.Title, 120)
	if utf8.RuneCountInString(out.Title) < 2 {
		out.Title = "Untitled candidate"
	}
	out.Story = truncateRunes(out.Story, 1200)
	if utf8.RuneCountInString(out.Story) < 20 {
		out.Story = strings.TrimSpace(out.Story + " (no usable story was produced)")
	}
	out.Question = truncateRunes(out.Question, 200)
	if utf8.RuneCountInString(out.Question) < 2 {
		out.Question = "What happened?"
	}
	if out.Difficulty < 1 || out.Difficulty > 5 {
		out.Difficulty = 3
	}
	if !ValidCategory(out.Category) {
		out.Category = Categories[0]
	}
	out.PremiseSummary = truncateRunes(out.PremiseSummary, 600)
	out.Fragments = nil
	for i, f := range c.Fragments {
		if i >= maxFragments {
			break
		}
		f.Body = truncateRunes(f.Body, 1200)
		if utf8.RuneCountInString(f.Body) < 10 {
			f.Body = strings.TrimSpace(f.Body + " (incomplete fragment)")
		}
		if len(f.RequiredFacts) == 0 {
			f.RequiredFacts = []string{"(no required fact was provided)"}
		}
		if f.OptionalFacts == nil {
			f.OptionalFacts = []string{}
		}
		out.Fragments = append(out.Fragments, f)
	}
	return &out
}
