package fakeanthropic

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

//go:embed pool.json
var poolJSON []byte

type poolFragment struct {
	Body          string   `json:"body"`
	RequiredFacts []string `json:"required_facts"`
	OptionalFacts []string `json:"optional_facts"`
	Criteria      string   `json:"criteria"`
}

type poolMystery struct {
	Title          string         `json:"title"`
	Category       string         `json:"category"`
	Difficulty     int            `json:"difficulty"`
	Story          string         `json:"story"`
	Question       string         `json:"question"`
	PremiseSummary string         `json:"premise_summary"`
	Fragments      []poolFragment `json:"fragments"`
}

type poolFile struct {
	Good []poolMystery `json:"good"`
	Weak struct {
		Stages []poolMystery `json:"stages"`
	} `json:"weak"`
	Unoriginal poolMystery `json:"unoriginal"`
}

var pool = mustPool()

func mustPool() poolFile {
	var p poolFile
	if err := json.Unmarshal(poolJSON, &p); err != nil {
		panic("fakeanthropic: invalid pool.json: " + err.Error())
	}
	return p
}

// Markers an editor instruction can contain to steer the mock generator.
const (
	MarkerWeak       = "[mock:weak]"       // candidate that needs two repair rounds
	MarkerUnoriginal = "[mock:unoriginal]" // candidate the mock editor rejects
)

var mysteryRe = regexp.MustCompile(`(?s)<mystery>\s*(.*?)\s*</mystery>`)

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (s *Server) respond(req *Request) (string, error) {
	switch req.Task {
	case "evaluate-guess":
		return respondEvaluate(req)
	case "generate-mystery":
		return s.respondGenerate(req)
	case "repair-mystery":
		return respondRepair(req)
	case "blind-solve":
		return respondBlindSolve(req)
	case "critique-mystery":
		return respondCritique(req)
	}
	return "", fmt.Errorf("mock provider: unknown task %q (the system prompt must start with a '# WhatTheClue task:' header)", req.Task)
}

func respondEvaluate(req *Request) (string, error) {
	var m mockMystery
	found := false
	for _, b := range req.System {
		if match := mysteryRe.FindStringSubmatch(b.Text); match != nil {
			if err := json.Unmarshal([]byte(match[1]), &m); err != nil {
				return "", errors.New("mock provider: mystery block is not valid JSON")
			}
			found = true
		}
	}
	if !found {
		return "", errors.New("mock provider: no <mystery> block in the system prompt")
	}
	var in struct {
		Guess string `json:"player_guess"`
	}
	if err := json.Unmarshal([]byte(req.Input), &in); err != nil {
		return "", errors.New("mock provider: no player_guess in the user message")
	}
	verdicts, assessment := judge(&m, in.Guess)
	// Like the real referee, the mock always gives an answer and says
	// separately whether the guess is a yes/no guess at all.
	form, answer := "no_claim", "irrelevant"
	if assessment != "manipulation_attempt" {
		switch a := answerGuess(&m, in.Guess); {
		case a != "no_answer":
			form, answer = "yes_no", a
		case isOpenQuestion(in.Guess):
			form = "open_question"
		}
	}
	type ev struct {
		FragmentID string `json:"fragment_id"`
		Verdict    string `json:"verdict"`
	}
	// Fields in the order of the referee's schema.
	out := struct {
		Form            string `json:"form"`
		Answer          string `json:"answer"`
		Evaluations     []ev   `json:"evaluations"`
		GuessAssessment string `json:"guess_assessment"`
	}{Form: form, Answer: answer, Evaluations: []ev{}, GuessAssessment: assessment}
	for i, f := range m.Fragments {
		out.Evaluations = append(out.Evaluations, ev{FragmentID: f.ID, Verdict: verdicts[i]})
	}
	return toJSON(out), nil
}

type recentDigest struct {
	Title    string `json:"title"`
	Category string `json:"category"`
	Premise  string `json:"premise"`
}

var variantRe = regexp.MustCompile(`^(.*) \((\d+)\)$`)

func baseTitle(title string) (string, int) {
	if m := variantRe.FindStringSubmatch(title); m != nil {
		n, _ := strconv.Atoi(m[2])
		return m[1], n
	}
	return title, 1
}

func (s *Server) respondGenerate(req *Request) (string, error) {
	var in struct {
		Category     string         `json:"category"`
		Recent       []recentDigest `json:"recent_mysteries"`
		Instructions string         `json:"editor_instructions"`
	}
	if err := json.Unmarshal([]byte(req.Input), &in); err != nil {
		return "", errors.New("mock provider: generation input is not valid JSON")
	}
	switch {
	case strings.Contains(in.Instructions, MarkerWeak):
		return toJSON(pool.Weak.Stages[0]), nil
	case strings.Contains(in.Instructions, MarkerUnoriginal):
		return toJSON(pool.Unoriginal), nil
	}
	// Highest variant number already used per base title.
	used := map[string]int{}
	for _, r := range in.Recent {
		base, n := baseTitle(r.Title)
		if n > used[base] {
			used[base] = n
		}
	}
	pick := -1
	for i, m := range pool.Good { // unused, matching category
		if used[m.Title] == 0 && m.Category == in.Category {
			pick = i
			break
		}
	}
	if pick < 0 {
		for i, m := range pool.Good { // any unused
			if used[m.Title] == 0 {
				pick = i
				break
			}
		}
	}
	if pick >= 0 {
		return toJSON(pool.Good[pick]), nil
	}
	// The pool is exhausted: recycle the entry used least, as a numbered
	// variation. Real generation never does this; it only keeps long-running
	// mock environments supplied with playable mysteries.
	s.mu.Lock()
	s.genCount++
	start := s.genCount
	s.mu.Unlock()
	best := start % len(pool.Good)
	for i := range pool.Good {
		j := (start + i) % len(pool.Good)
		if used[pool.Good[j].Title] < used[pool.Good[best].Title] {
			best = j
		}
	}
	m := pool.Good[best]
	n := used[m.Title] + 1
	m.PremiseSummary = fmt.Sprintf("%s (mock variation %d)", m.PremiseSummary, n)
	m.Title = fmt.Sprintf("%s (%d)", m.Title, n)
	return toJSON(m), nil
}

func sameFragments(a, b []poolFragment) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Body != b[i].Body {
			return false
		}
	}
	return true
}

func respondRepair(req *Request) (string, error) {
	var in struct {
		Candidate poolMystery `json:"candidate"`
		Problems  []string    `json:"problems_to_fix"`
	}
	if err := json.Unmarshal([]byte(req.Input), &in); err != nil {
		return "", errors.New("mock provider: repair input is not valid JSON")
	}
	c := in.Candidate
	// The staged weak candidate improves one stage per repair round.
	stages := pool.Weak.Stages
	for i := 0; i < len(stages)-1; i++ {
		if c.Title == stages[i].Title && sameFragments(c.Fragments, stages[i].Fragments) {
			return toJSON(stages[i+1]), nil
		}
	}
	// Generic repairs for problems the mock can fix mechanically.
	for _, p := range in.Problems {
		if strings.Contains(p, "already used by another mystery") {
			base, n := baseTitle(c.Title)
			c.Title = fmt.Sprintf("%s (%d)", base, n+1)
		}
		if strings.Contains(p, "question must end with a question mark") {
			c.Question = strings.TrimRight(c.Question, ". ") + "?"
		}
	}
	for i := range c.Fragments {
		f := &c.Fragments[i]
		if len(f.RequiredFacts) == 0 && len(strings.Fields(f.Body)) >= 8 {
			f.RequiredFacts = []string{firstSentence(f.Body)}
		}
		if len(f.RequiredFacts) > 3 {
			f.RequiredFacts = f.RequiredFacts[:3]
		}
		if f.OptionalFacts == nil {
			f.OptionalFacts = []string{}
		}
		if strings.TrimSpace(f.Criteria) == "" && len(f.RequiredFacts) > 0 {
			f.Criteria = "The guess must state: " + f.RequiredFacts[0]
		}
	}
	return toJSON(c), nil
}

func firstSentence(s string) string {
	if i := strings.IndexAny(s, ".!?"); i > 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

func respondBlindSolve(req *Request) (string, error) {
	var in struct {
		Title     string `json:"title"`
		Situation string `json:"situation"`
		Question  string `json:"question"`
	}
	if err := json.Unmarshal([]byte(req.Input), &in); err != nil || in.Situation == "" {
		return "", errors.New("mock provider: blind-solve input must contain the situation")
	}
	type ex struct {
		Explanation  string `json:"explanation"`
		Plausibility string `json:"plausibility"`
	}
	out := struct {
		Explanations   []ex     `json:"explanations"`
		HardestDetails []string `json:"hardest_details"`
	}{
		Explanations: []ex{
			{"Mock solver: the people involved knew something the observer did not, and their behaviour was a sensible reaction to it.", "medium"},
			{"Mock solver: the situation was arranged on purpose by one of the people involved to make others draw the wrong conclusion.", "low"},
			{"Mock solver: an unnoticed physical cause explains the strange detail, and no person intended it.", "low"},
		},
		HardestDetails: []string{firstSentence(in.Situation)},
	}
	return toJSON(out), nil
}

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if b[k] {
			inter++
		}
	}
	return float64(inter) / float64(len(a)+len(b)-inter)
}

func normText(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// respondCritique is a rule-based editor. It applies real, if crude, checks to
// the candidate it is given, so the pipeline's revise and reject paths can be
// exercised without a model.
func respondCritique(req *Request) (string, error) {
	var in struct {
		Candidate poolMystery    `json:"candidate"`
		Recent    []recentDigest `json:"recent_mysteries"`
	}
	if err := json.Unmarshal([]byte(req.Input), &in); err != nil || len(in.Candidate.Fragments) == 0 {
		return "", errors.New("mock provider: critique input must contain a candidate with fragments")
	}
	c := in.Candidate
	type fa struct {
		Fragment     int    `json:"fragment"`
		Discoverable string `json:"discoverable"`
		Independent  bool   `json:"independent"`
		Filler       bool   `json:"filler"`
		Note         string `json:"note"`
	}
	type scores struct {
		Logic           int `json:"logic"`
		Fairness        int `json:"fairness"`
		Originality     int `json:"originality"`
		Surprise        int `json:"surprise"`
		Clarity         int `json:"clarity"`
		Discoverability int `json:"discoverability"`
	}
	type flag struct {
		IsSimilar bool   `json:"is_similar"`
		Title     string `json:"title"`
	}
	type moderation struct {
		Acceptable bool   `json:"acceptable"`
		Concern    string `json:"concern"`
	}
	out := struct {
		Scores                  scores     `json:"scores"`
		SolutionUniqueness      string     `json:"solution_uniqueness"`
		AlternativeExplanations []string   `json:"alternative_explanations"`
		Contradictions          []string   `json:"contradictions"`
		SpoilerLeaks            []string   `json:"spoiler_leaks"`
		FragmentAssessments     []fa       `json:"fragment_assessments"`
		SimilarToRecent         flag       `json:"similar_to_recent"`
		Moderation              moderation `json:"moderation"`
		Difficulty              int        `json:"difficulty"`
		Verdict                 string     `json:"verdict"`
		RequiredChanges         []string   `json:"required_changes"`
		Summary                 string     `json:"summary"`
	}{
		Scores:                  scores{4, 4, 4, 4, 4, 4},
		SolutionUniqueness:      "dominant",
		AlternativeExplanations: []string{},
		Contradictions:          []string{},
		SpoilerLeaks:            []string{},
		FragmentAssessments:     []fa{},
		Moderation:              moderation{Acceptable: true},
		Difficulty:              c.Difficulty,
		Verdict:                 "approve",
		RequiredChanges:         []string{},
		Summary:                 "Mock editor: no structural defects found by the rule-based checks.",
	}
	if out.Difficulty < 1 || out.Difficulty > 5 {
		out.Difficulty = 3
	}

	facts := make([]map[string]bool, len(c.Fragments))
	for i, f := range c.Fragments {
		facts[i] = concepts(strings.Join(f.RequiredFacts, " "))
	}
	for i, f := range c.Fragments {
		a := fa{Fragment: i + 1, Discoverable: "with_effort", Independent: true, Note: "ok"}
		if i == 0 {
			a.Discoverable = "yes"
		}
		if len(f.RequiredFacts) == 0 || len(strings.Fields(f.Body)) < 8 {
			a.Filler, a.Note = true, "carries no discoverable information"
			out.Scores.Discoverability = 2
			out.RequiredChanges = append(out.RequiredChanges, fmt.Sprintf("Give fragment %d real content with its own required fact, or remove it.", i+1))
		}
		for j := 0; j < i; j++ {
			if jaccard(facts[i], facts[j]) >= 0.6 {
				a.Independent, a.Note = false, fmt.Sprintf("hinges on the same fact as fragment %d", j+1)
				out.Scores.Clarity = 3
				out.RequiredChanges = append(out.RequiredChanges, fmt.Sprintf("Fragments %d and %d require the same fact; give each its own.", j+1, i+1))
				break
			}
		}
		out.FragmentAssessments = append(out.FragmentAssessments, a)
	}
	if len(out.RequiredChanges) > 0 {
		out.Verdict = "revise"
		out.Summary = "Mock editor: the idea works but the fragments need repair."
	}

	all := normText(c.Title + " " + c.Story + " " + c.PremiseSummary)
	for _, f := range c.Fragments {
		all += " " + normText(f.Body)
	}
	if strings.Contains(all, "suicide") || strings.Contains(all, "self-harm") {
		out.Moderation = moderation{Acceptable: false, Concern: "suicide or self-harm is used as part of the puzzle"}
		out.Verdict = "reject"
		out.Summary = "Mock editor: violates the content policy."
	}
	for _, r := range in.Recent {
		if r.Title != c.Title && normText(r.Premise) == normText(c.PremiseSummary) {
			out.SimilarToRecent = flag{IsSimilar: true, Title: r.Title}
			out.Verdict = "reject"
			out.Summary = "Mock editor: same premise as a recent mystery."
		}
	}
	if c.Title == pool.Unoriginal.Title || normText(c.PremiseSummary) == normText(pool.Unoriginal.PremiseSummary) {
		out.Scores.Originality, out.Scores.Surprise = 1, 1
		out.Verdict = "reject"
		out.Summary = "Mock editor: this is a retelling of a classic lateral-thinking puzzle."
	}
	return toJSON(out), nil
}
