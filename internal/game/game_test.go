package game_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/isensehostility/whattheclue/internal/ai/fakeanthropic"
	"github.com/isensehostility/whattheclue/internal/game"
	"github.com/isensehostility/whattheclue/internal/gametime"
	"github.com/isensehostility/whattheclue/internal/store"
	"github.com/isensehostility/whattheclue/internal/testapp"
)

var (
	ctx   = context.Background()
	today = game.Target{}
)

func start(t *testing.T, overrides ...string) *testapp.Harness {
	t.Helper()
	h := testapp.New(t, "2026-03-10 12:00", overrides...)
	h.Seed()
	return h
}

// referee makes the mock return these verdicts (fragment id, verdict pairs;
// unlisted fragments are not identified) for every guess that follows. Called
// with no pairs, it restores the mock's own judgement.
func referee(h *testapp.Harness, pairs ...string) {
	if len(pairs) == 0 {
		h.Mock.SetOverride("evaluate-guess", nil)
		return
	}
	type ev struct {
		ID      string `json:"fragment_id"`
		Verdict string `json:"verdict"`
	}
	out := struct {
		Form        string `json:"form"`
		Answer      string `json:"answer"`
		Evaluations []ev   `json:"evaluations"`
		Assessment  string `json:"guess_assessment"`
	}{Form: "no_claim", Answer: "irrelevant", Assessment: "specific"}
	for i := 0; i+1 < len(pairs); i += 2 {
		out.Evaluations = append(out.Evaluations, ev{pairs[i], pairs[i+1]})
	}
	b, _ := json.Marshal(out)
	h.Mock.SetOverride("evaluate-guess", func(*fakeanthropic.Request) *fakeanthropic.Override {
		return &fakeanthropic.Override{Text: string(b)}
	})
}

func guess(t *testing.T, h *testapp.Harness, a game.Actor, target game.Target, text string) *game.GuessResult {
	t.Helper()
	res, err := h.App.Game.SubmitGuess(ctx, a, target, text, testapp.Key())
	if err != nil {
		t.Fatalf("guess %q: %v", text, err)
	}
	return res
}

// nextDay moves the clock to noon of the following day and runs the scheduler.
func nextDay(h *testapp.Harness) {
	d := h.Cal.Today().AddDays(1)
	h.Clock.Set(d.StartIn(h.Cal.Loc).Add(12 * time.Hour))
	h.Tick()
}

func TestStateNeverLeaksUndiscoveredText(t *testing.T) {
	h := start(t)
	a := h.Guest()
	st := h.State(a, today)
	seed := h.SeedByTitle(st.Title)

	if st.Kind != "daily" || st.Status != "not_started" || st.FragmentCount != len(seed.Fragments) || len(st.Fragments) != st.FragmentCount {
		t.Fatalf("state = %+v", st)
	}
	secrets := func() (out []string) {
		for _, f := range seed.Fragments {
			out = append(out, f.Body, f.Criteria)
			out = append(out, f.RequiredFacts...)
			out = append(out, f.OptionalFacts...)
		}
		return append(out, seed.PremiseSummary)
	}
	dump := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	contains := func(js, secret string) bool {
		enc, _ := json.Marshal(secret)
		return secret != "" && strings.Contains(js, string(enc[1:len(enc)-1]))
	}
	js := dump(st)
	for _, s := range secrets() {
		if contains(js, s) {
			t.Fatalf("fresh state contains hidden text %q", s)
		}
	}
	for _, f := range st.Fragments {
		if f.Text != nil || f.Discovered {
			t.Fatalf("fragment %d is exposed before any guess", f.Position)
		}
	}
	// Nothing about the length of a hidden paragraph may be derivable.
	for _, key := range []string{"length", "words", "chars", "required_facts", "criteria", "premise", "category"} {
		if strings.Contains(js, `"`+key) {
			t.Errorf("state JSON carries a %q field", key)
		}
	}

	// After uncovering the first fragment only that text is visible.
	res := guess(t, h, a, today, h.Answers(st.Title)[0])
	js = dump(res)
	if !contains(js, seed.Fragments[0].Body) {
		t.Fatalf("the uncovered fragment is missing from the response: %s", js)
	}
	for i, f := range res.State.Fragments {
		if f.Discovered != (f.Text != nil) {
			t.Errorf("fragment %d: discovered=%v but text present=%v", i+1, f.Discovered, f.Text != nil)
		}
		if !f.Discovered && contains(js, seed.Fragments[i].Body) {
			t.Errorf("fragment %d leaked", i+1)
		}
	}
	for _, f := range seed.Fragments {
		if contains(js, f.Criteria) || contains(js, f.RequiredFacts[0]) && f.RequiredFacts[0] != h.Answers(st.Title)[0] {
			t.Error("evaluation criteria or required facts leaked")
		}
	}
}

func TestGuessFeedbackAndScoring(t *testing.T) {
	h := start(t)
	a := h.Guest()
	title := h.State(a, today).Title
	answers := h.Answers(title)

	miss := guess(t, h, a, today, "a clown stole every bicycle in town")
	if miss.Guess.Outcome != store.OutcomeNone || miss.Guess.Message != "No new discoveries." || miss.State.GuessCount != 1 || miss.State.Status != "in_progress" {
		t.Errorf("miss = %+v", miss.Guess)
	}

	hit := guess(t, h, a, today, answers[0])
	if hit.Guess.Revealed < 1 || hit.State.GuessCount != 2 || hit.State.FoundCount != hit.Guess.Revealed {
		t.Fatalf("hit = %+v, found %d", hit.Guess, hit.State.FoundCount)
	}
	// A correct statement is answered "yes" like a correct question.
	wantMsg := "Yes. You uncovered part of the story."
	if hit.Guess.Revealed > 1 {
		wantMsg = fmt.Sprintf("Yes. You uncovered %d parts of the story.", hit.Guess.Revealed)
	}
	if hit.Guess.Message != wantMsg {
		t.Errorf("message = %q, want %q", hit.Guess.Message, wantMsg)
	}
	if hit.State.Fragments[0].GuessSeq == nil || *hit.State.Fragments[0].GuessSeq != 2 {
		t.Errorf("fragment 1 is not attributed to guess 2: %+v", hit.State.Fragments[0])
	}

	// Saying the same thing in other words costs a point but reveals nothing new.
	referee(h, "f1", "identified")
	again := guess(t, h, a, today, "Truly: "+answers[0])
	referee(h)
	if again.Guess.Outcome != store.OutcomeAlready || again.Guess.Message != "You've already uncovered that part." || again.State.GuessCount != 3 {
		t.Errorf("repeat = %+v (count %d)", again.Guess, again.State.GuessCount)
	}

	// The guess list is returned in order, with texts and outcomes.
	st := h.State(a, today)
	if len(st.Guesses) != 3 || st.Guesses[0].Seq != 1 || st.Guesses[2].Seq != 3 || st.Guesses[0].Text != "a clown stole every bicycle in town" {
		t.Errorf("guesses = %+v", st.Guesses)
	}
}

func TestMessages(t *testing.T) {
	cases := []struct {
		outcome  string
		revealed int
		want     string
	}{
		{store.OutcomeDiscovered, 1, "You uncovered part of the story."},
		{store.OutcomeDiscovered, 2, "You uncovered 2 parts of the story."},
		{store.OutcomeDiscovered, 4, "You uncovered 4 parts of the story."},
		{store.OutcomeNone, 0, "No new discoveries."},
		{store.OutcomeAlready, 0, "You've already uncovered that part."},
		{store.OutcomeWarm, 0, "Warm — you're onto something. Be more specific."},
	}
	for _, c := range cases {
		if got := game.Message(c.outcome, c.revealed, ""); got != c.want {
			t.Errorf("Message(%s, %d) = %q, want %q", c.outcome, c.revealed, got, c.want)
		}
	}
	answers := []struct {
		outcome  string
		revealed int
		answer   string
		want     string
	}{
		{store.OutcomeNone, 0, "yes", "Yes. No new discoveries."},
		{store.OutcomeNone, 0, "no", "No. No new discoveries."},
		{store.OutcomeNone, 0, "irrelevant", "That doesn't matter to the story. No new discoveries."},
		{store.OutcomeDiscovered, 1, "yes", "Yes. You uncovered part of the story."},
		{store.OutcomeWarm, 0, "yes", "Yes. Warm — you're onto something. Be more specific."},
	}
	for _, c := range answers {
		if got := game.Message(c.outcome, c.revealed, c.answer); got != c.want {
			t.Errorf("Message(%s, %d, %s) = %q, want %q", c.outcome, c.revealed, c.answer, got, c.want)
		}
	}
}

func TestYesNoQuestions(t *testing.T) {
	h := start(t)
	a := h.Guest()
	tut := game.Target{Tutorial: true}

	// Through the mock's own judgement. A question is a guess like any other:
	// it costs one point and can be warm or uncover a part as well.
	steps := []struct {
		text   string
		answer string
	}{
		{"Is there someone in the room?", "yes"},
		{"Is his wife hiding in the room?", "no"},
		{"Is it raining outside?", "irrelevant"},
		// Statements are answered too: true, false or beside the point.
		{"He saw something odd in the photo", "no"},
		{"Why did he flee?", ""},
	}
	for i, s := range steps {
		res := guess(t, h, a, tut, s.text)
		if res.Guess.Answer != s.answer || res.State.GuessCount != i+1 {
			t.Errorf("%q: answer %q (count %d), want %q", s.text, res.Guess.Answer, res.State.GuessCount, s.answer)
		}
	}
	// A question that also states a part of the story uncovers it.
	hit := guess(t, h, a, tut, "Was a person hiding under his bed?")
	if hit.Guess.Answer != "yes" || hit.Guess.Outcome != store.OutcomeDiscovered || hit.Guess.Message != "Yes. You uncovered part of the story." {
		t.Errorf("question that uncovers = %+v", hit.Guess)
	}
	// Answers and their messages survive a reload of the game.
	st := h.State(a, tut)
	if st.Guesses[0].Answer != "yes" || st.Guesses[0].Message != "Yes. No new discoveries." || st.Guesses[1].Answer != "no" || st.Guesses[3].Answer != "no" || st.Guesses[4].Answer != "" {
		t.Errorf("stored guesses = %+v", st.Guesses)
	}

	// A one-word question never gets an answer: single keywords must not be a
	// way to probe the hidden story.
	if res := guess(t, h, a, tut, "hand?"); res.Guess.Answer != "" {
		t.Errorf("one-word question answered %q", res.Guess.Answer)
	}
}

func TestWarmGuess(t *testing.T) {
	h := start(t)
	a := h.Guest()
	tut := game.Target{Tutorial: true}

	// Through the mock's own judgement: on the right track (someone hiding,
	// but not under the bed) is warm, and counted like any other guess.
	close := guess(t, h, a, tut, "someone was hiding in his room")
	if close.Guess.Outcome != store.OutcomeWarm || close.Guess.Revealed != 0 || close.State.FoundCount != 0 || close.State.GuessCount != 1 {
		t.Fatalf("close guess = %+v, found %d", close.Guess, close.State.FoundCount)
	}
	if close.Guess.Message != "Yes. Warm — you're onto something. Be more specific." {
		t.Errorf("message = %q", close.Guess.Message)
	}
	// The warm outcome survives a reload of the game.
	if st := h.State(a, tut); st.Guesses[0].Outcome != store.OutcomeWarm || st.Guesses[0].Message != close.Guess.Message {
		t.Errorf("stored guess = %+v", st.Guesses[0])
	}

	// With scripted verdicts, the order of precedence.
	b := h.Guest()
	steps := []struct {
		text    string
		verdict []string
		want    string
	}{
		// A single keyword is never warm: it must not be a way to probe the story.
		{"hiding", []string{"f2", "partially_identified"}, store.OutcomeNone},
		{"he looked at the picture closely", []string{"f2", "partially_identified"}, store.OutcomeWarm},
		// Uncovering something beats being close to something else.
		{"there was a man under the bed", []string{"f2", "identified", "f3", "partially_identified"}, store.OutcomeDiscovered},
		// Being close to a part the player already has is no longer news.
		{"a burglar hid beneath the bed", []string{"f2", "partially_identified"}, store.OutcomeNone},
		// A restatement that is also close to a hidden part is still a useful hint.
		{"the man under the bed scared him off", []string{"f2", "identified", "f3", "partially_identified"}, store.OutcomeWarm},
		{"he saw the man under the bed", []string{"f2", "identified"}, store.OutcomeAlready},
	}
	for _, s := range steps {
		referee(h, s.verdict...)
		if got := guess(t, h, b, tut, s.text); got.Guess.Outcome != s.want {
			t.Errorf("%q with %v: outcome %q, want %q", s.text, s.verdict, got.Guess.Outcome, s.want)
		}
	}
	referee(h)
}

func TestOneGuessCanUncoverSeveralFragments(t *testing.T) {
	h := start(t)
	a := h.Guest()
	answers := h.Answers(h.State(a, today).Title)
	res := guess(t, h, a, today, answers[0]+". "+answers[1])
	if res.Guess.Revealed < 2 || res.State.GuessCount != 1 {
		t.Fatalf("combined guess revealed %d fragments for %d points", res.Guess.Revealed, res.State.GuessCount)
	}
	if res.Guess.Message != fmt.Sprintf("Yes. You uncovered %d parts of the story.", res.Guess.Revealed) {
		t.Errorf("message = %q", res.Guess.Message)
	}
}

func TestInputValidation(t *testing.T) {
	h := start(t)
	a := h.Guest()
	g := h.App.Game
	cases := []struct {
		text, key string
		want      error
	}{
		{"", testapp.Key(), game.ErrEmptyGuess},
		{"   \t\n ", testapp.Key(), game.ErrEmptyGuess},
		{"ab", testapp.Key(), game.ErrGuessTooShort},
		{strings.Repeat("a", h.Cfg.MaxGuessLength+1), testapp.Key(), game.ErrGuessTooLong},
		{"a fine guess", "short", game.ErrBadKey},
		{"a fine guess", "has spaces in the key", game.ErrBadKey},
		{"a fine guess", strings.Repeat("k", 81), game.ErrBadKey},
	}
	for _, c := range cases {
		if _, err := g.SubmitGuess(ctx, a, today, c.text, c.key); !errors.Is(err, c.want) {
			t.Errorf("SubmitGuess(%.20q, %.12q) = %v, want %v", c.text, c.key, err, c.want)
		}
	}
	if st := h.State(a, today); st.GuessCount != 0 || st.Status != "not_started" {
		t.Errorf("invalid input changed the game: %+v", st)
	}
	if len(h.Mock.Requests()) != 0 {
		t.Error("invalid input reached the AI provider")
	}
}

func TestIdempotentRetriesNeverChargeTwice(t *testing.T) {
	h := start(t)
	a := h.Guest()
	key := testapp.Key()
	first, err := h.App.Game.SubmitGuess(ctx, a, today, "the gardener hid the key", key)
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.App.Game.SubmitGuess(ctx, a, today, "the gardener hid the key", key)
	if err != nil {
		t.Fatal(err)
	}
	if first.Replayed || !second.Replayed || second.Guess.Seq != first.Guess.Seq || second.State.GuessCount != 1 {
		t.Errorf("first %+v, second %+v (count %d)", first, second, second.State.GuessCount)
	}
}

func TestConcurrentSubmissions(t *testing.T) {
	h := start(t)
	a := h.Guest()

	// Twenty copies of the same request (double clicks, retries): one point.
	key := testapp.Key()
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for range 20 {
		wg.Go(func() {
			_, err := h.App.Game.SubmitGuess(ctx, a, today, "the lighthouse keeper lied", key)
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil && !errors.Is(err, game.ErrDuplicateGuess) {
			t.Errorf("concurrent duplicate: %v", err)
		}
	}
	if st := h.State(a, today); st.GuessCount != 1 || len(st.Guesses) != 1 {
		t.Fatalf("after 20 identical requests: count %d, %d guesses", st.GuessCount, len(st.Guesses))
	}

	// Twenty different guesses at once: twenty points, consecutive sequence numbers.
	for i := range 20 {
		wg.Go(func() {
			if _, err := h.App.Game.SubmitGuess(ctx, a, today, fmt.Sprintf("parallel theory number %d about pigeons", i), testapp.Key()); err != nil {
				t.Errorf("parallel guess %d: %v", i, err)
			}
		})
	}
	wg.Wait()
	st := h.State(a, today)
	if st.GuessCount != 21 || len(st.Guesses) != 21 {
		t.Fatalf("count %d, %d guesses, want 21", st.GuessCount, len(st.Guesses))
	}
	for i, g := range st.Guesses {
		if g.Seq != i+1 {
			t.Fatalf("guess %d has seq %d", i, g.Seq)
		}
	}
}

func TestAIFailureCostsNothing(t *testing.T) {
	h := start(t)
	a := h.Guest()
	guess(t, h, a, today, "the first ordinary guess")

	key := testapp.Key()
	for _, token := range []string{"[mock:overloaded]", "[mock:invalid]", "[mock:foreign-id]", "[mock:refusal]"} {
		_, err := h.App.Game.SubmitGuess(ctx, a, today, "my theory "+token, key)
		var evalErr *game.EvaluationError
		if !errors.As(err, &evalErr) {
			t.Fatalf("%s: err = %v, want an EvaluationError", token, err)
		}
		st := h.State(a, today)
		if st.GuessCount != 1 || len(st.Guesses) != 1 || st.FoundCount != 0 {
			t.Fatalf("%s: the failed evaluation changed the game: count %d", token, st.GuessCount)
		}
	}
	// The same key can be retried once the provider is back.
	res, err := h.App.Game.SubmitGuess(ctx, a, today, "my theory without trouble", key)
	if err != nil || res.State.GuessCount != 2 || res.Replayed {
		t.Fatalf("retry: %+v, %v", res, err)
	}
}

func TestDuplicateGuessIsRejectedWithoutCharge(t *testing.T) {
	h := start(t)
	a := h.Guest()
	guess(t, h, a, today, "The butler swapped the paintings")
	before := len(h.Mock.Requests())
	for _, variant := range []string{"The butler swapped the paintings", "the BUTLER   swapped the paintings!!", " the butler swapped the paintings. "} {
		if _, err := h.App.Game.SubmitGuess(ctx, a, today, variant, testapp.Key()); !errors.Is(err, game.ErrDuplicateGuess) {
			t.Errorf("%q: err = %v, want ErrDuplicateGuess", variant, err)
		}
	}
	if st := h.State(a, today); st.GuessCount != 1 {
		t.Errorf("guess count = %d", st.GuessCount)
	}
	if len(h.Mock.Requests()) != before {
		t.Error("a duplicate guess was sent to the AI provider")
	}
	// Another player may of course try the same words.
	if _, err := h.App.Game.SubmitGuess(ctx, h.Guest(), today, "The butler swapped the paintings", testapp.Key()); err != nil {
		t.Errorf("other player: %v", err)
	}
}

func TestSolvingProducesAnOfficialResult(t *testing.T) {
	h := start(t)
	a := h.Account("ada")
	st := h.Solve(a, today, 2)

	if st.Status != "solved" || !st.Official || st.FoundCount != st.FragmentCount {
		t.Fatalf("state = %+v", st)
	}
	for _, f := range st.Fragments {
		if f.Text == nil || !f.Discovered {
			t.Errorf("fragment %d is not shown after solving", f.Position)
		}
	}
	if st.Streak == nil || st.Streak.Current != 1 || !st.Streak.SolvedToday {
		t.Errorf("streak = %+v", st.Streak)
	}
	if st.Rank == nil || st.Rank.Rank != 1 || st.Rank.Total != 1 {
		t.Errorf("rank = %+v", st.Rank)
	}
	if st.Share == nil {
		t.Fatal("no share summary")
	}
	want := fmt.Sprintf("WhatTheClue #%d — solved in %d guesses", st.Number, st.GuessCount)
	if !strings.HasPrefix(st.Share.Text, want) {
		t.Errorf("share text = %q, want prefix %q", st.Share.Text, want)
	}
	seed := h.SeedByTitle(st.Title)
	for _, f := range seed.Fragments {
		if strings.Contains(st.Share.Text, f.Body) || strings.Contains(st.Share.Text, f.RequiredFacts[0]) {
			t.Error("the share text contains a spoiler")
		}
	}
	if strings.Contains(st.Share.Text, st.Title) {
		t.Error("the share text reveals the title")
	}
	if !strings.Contains(st.Share.Text, h.Cfg.PublicBase()) {
		t.Errorf("share text lacks the public URL: %q", st.Share.Text)
	}

	if _, err := h.App.Game.SubmitGuess(ctx, a, today, "one more for luck", testapp.Key()); !errors.Is(err, game.ErrCompleted) {
		t.Errorf("guess after solving: %v", err)
	}
	if _, err := h.App.Game.GiveUp(ctx, a, today); !errors.Is(err, game.ErrCompleted) {
		t.Errorf("give up after solving: %v", err)
	}
	if again := h.State(a, today); again.GuessCount != st.GuessCount || again.Status != "solved" {
		t.Errorf("state changed after completion: %+v", again)
	}
}

func TestGivingUpForfeitsScoreStreakAndLeaderboard(t *testing.T) {
	h := start(t)
	a := h.Account("grace")
	h.Miss(a, today, 3)
	st, err := h.App.Game.GiveUp(ctx, a, today)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != "gave_up" || st.Official || st.Rank != nil {
		t.Fatalf("state = status %s official %v rank %+v", st.Status, st.Official, st.Rank)
	}
	for _, f := range st.Fragments {
		if f.Text == nil {
			t.Errorf("fragment %d is not revealed after giving up", f.Position)
		}
		if f.Discovered {
			t.Errorf("fragment %d is marked as discovered by the player", f.Position)
		}
	}
	if st.Streak == nil || st.Streak.Current != 0 {
		t.Errorf("streak = %+v", st.Streak)
	}
	lb, err := h.App.Game.Leaderboard(ctx, a, gametime.Date{}, 1, 25)
	if err != nil {
		t.Fatal(err)
	}
	if lb.Total != 0 || lb.Me != nil || lb.Hint != "gave_up" {
		t.Errorf("leaderboard = total %d, me %+v, hint %q", lb.Total, lb.Me, lb.Hint)
	}
	if _, err := h.App.Game.SubmitGuess(ctx, a, today, "wait, I know it now", testapp.Key()); !errors.Is(err, game.ErrCompleted) {
		t.Errorf("guess after giving up: %v", err)
	}
	// Giving up twice is harmless.
	if st2, err := h.App.Game.GiveUp(ctx, a, today); err != nil || st2.Status != "gave_up" {
		t.Errorf("second give up: %v", err)
	}
	stats, err := h.App.Game.Stats(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if stats.GaveUp != 1 || stats.Solved != 0 || stats.OfficialSolved != 0 || stats.BestScore != nil {
		t.Errorf("stats = %+v", stats)
	}
}

func TestArchivePlayNeverAffectsOfficialResults(t *testing.T) {
	h := start(t)
	a := h.Account("linus")
	first := h.State(a, today).Number
	nextDay(h)
	nextDay(h)

	// Day three: play day one from the archive.
	st := h.Solve(a, game.Target{Number: first}, 0)
	if st.Kind != "archive" || st.Status != "solved" || st.Official || st.CountsForDay {
		t.Fatalf("archive solve: kind %s official %v counts %v", st.Kind, st.Official, st.CountsForDay)
	}
	if st.Rank != nil {
		t.Errorf("archive solve got a rank: %+v", st.Rank)
	}
	if st.Streak != nil && st.Streak.Current != 0 {
		t.Errorf("archive solve produced a streak: %+v", st.Streak)
	}
	lb, err := h.App.Game.Leaderboard(ctx, a, gametime.MustParse(st.Date), 1, 25)
	if err != nil {
		t.Fatal(err)
	}
	if lb.Total != 0 || !lb.Final || lb.Hint != "not_official" {
		t.Errorf("past leaderboard: total %d final %v hint %q", lb.Total, lb.Final, lb.Hint)
	}
	stats, _ := h.App.Game.Stats(ctx, a)
	if stats.Solved != 1 || stats.OfficialSolved != 0 || stats.Streak.Current != 0 || stats.Streak.Longest != 0 {
		t.Errorf("stats = %+v", stats)
	}

	// Today's mystery is still official.
	now := h.Solve(a, today, 0)
	if !now.Official || now.Streak.Current != 1 {
		t.Errorf("today: official %v streak %+v", now.Official, now.Streak)
	}
}

func TestMidnightRollover(t *testing.T) {
	h := testapp.New(t, "2026-03-10 23:58")
	h.Seed()
	a := h.Account("night-owl")
	before := h.State(a, today)
	if !before.CountsForDay {
		t.Fatal("a fresh daily attempt should count for the day")
	}
	if got := before.NextMysteryAt.In(h.Cal.Loc).Format("2006-01-02 15:04"); got != "2026-03-11 00:00" {
		t.Errorf("next mystery at %s", got)
	}
	answers := h.Answers(before.Title)
	guess(t, h, a, today, answers[0])

	// The clock passes midnight while the player is still thinking.
	h.Clock.Advance(5 * time.Minute)
	h.Tick()

	after := h.State(a, today)
	if after.Number == before.Number || after.Status != "not_started" || after.Title == before.Title {
		t.Fatalf("after midnight 'today' is still %q (#%d)", after.Title, after.Number)
	}
	// The unfinished attempt is still there, as an archive game.
	old := h.State(a, game.Target{Number: before.Number})
	if old.Kind != "archive" || old.Status != "in_progress" || old.FoundCount == 0 || old.CountsForDay {
		t.Fatalf("yesterday's attempt: %+v", old)
	}
	done := h.Solve(a, game.Target{Number: before.Number}, 0)
	if done.Official || done.Rank != nil {
		t.Errorf("finishing after midnight must not be official: official=%v rank=%+v", done.Official, done.Rank)
	}
	if lb, _ := h.App.Game.Leaderboard(ctx, a, gametime.MustParse(before.Date), 1, 25); lb.Total != 0 {
		t.Errorf("yesterday's frozen leaderboard gained %d entries", lb.Total)
	}
}

func TestStreaks(t *testing.T) {
	h := start(t)
	a := h.Account("marie")

	streak := func() game.StreakView {
		t.Helper()
		stats, err := h.App.Game.Stats(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		return stats.Streak
	}

	h.Solve(a, today, 0) // day 1
	nextDay(h)
	if s := streak(); s.Current != 1 || !s.AtRisk || s.SolvedToday {
		t.Errorf("morning of day 2: %+v", s)
	}
	h.Solve(a, today, 1) // day 2
	nextDay(h)
	st := h.Solve(a, today, 0) // day 3
	if st.Streak.Current != 3 || st.Streak.Longest != 3 {
		t.Fatalf("after three days: %+v", st.Streak)
	}

	nextDay(h) // day 4: skipped
	nextDay(h) // day 5
	if s := streak(); s.Current != 0 || s.Longest != 3 {
		t.Errorf("after a missed day: %+v", s)
	}
	// Catching up on the missed day in the archive does not repair the streak.
	missed := h.State(a, today).Number - 1
	h.Solve(a, game.Target{Number: missed}, 0)
	if s := streak(); s.Current != 0 {
		t.Errorf("archive play repaired the streak: %+v", s)
	}
	st = h.Solve(a, today, 0)
	if st.Streak.Current != 1 || st.Streak.Longest != 3 {
		t.Errorf("new streak: %+v", st.Streak)
	}

	nextDay(h) // day 6: give up
	if _, err := h.App.Game.GiveUp(ctx, a, today); err != nil {
		t.Fatal(err)
	}
	nextDay(h)
	if s := streak(); s.Current != 0 {
		t.Errorf("giving up kept the streak alive: %+v", s)
	}
}

func TestLeaderboardRanking(t *testing.T) {
	h := start(t)
	// Scores: bob and cat tie for first, dan is third (not second), eve fourth.
	type entry struct {
		name   string
		misses int
	}
	players := []entry{{"dan", 2}, {"bob", 0}, {"eve", 5}, {"cat", 0}}
	scores := map[string]int{}
	actors := map[string]game.Actor{}
	for _, p := range players {
		a := h.Account(p.name)
		actors[p.name] = a
		scores[p.name] = h.Solve(a, today, p.misses).GuessCount
		h.Clock.Advance(time.Minute)
	}
	lb, err := h.App.Game.Leaderboard(ctx, actors["dan"], gametime.Date{}, 1, 25)
	if err != nil {
		t.Fatal(err)
	}
	if lb.Total != 4 || len(lb.Rows) != 4 || !lb.IsToday || lb.Final {
		t.Fatalf("leaderboard = %+v", lb)
	}
	want := []struct {
		name string
		rank int
	}{{"bob", 1}, {"cat", 1}, {"dan", 3}, {"eve", 4}}
	for i, w := range want {
		row := lb.Rows[i]
		if row.Name != w.name || row.Rank != w.rank || row.Score != scores[w.name] || row.Guest {
			t.Errorf("row %d = %+v, want %s at rank %d with %d", i, row, w.name, w.rank, scores[w.name])
		}
		if row.Me != (w.name == "dan") {
			t.Errorf("row %d: me=%v", i, row.Me)
		}
	}
	if lb.Me == nil || lb.Me.Rank != 3 || lb.Hint != "" {
		t.Errorf("own row = %+v, hint %q", lb.Me, lb.Hint)
	}

	// The public rows expose nothing but a display name, a score and a time.
	js, _ := json.Marshal(lb.Rows)
	for _, a := range actors {
		if strings.Contains(string(js), a.PlayerID) {
			t.Error("leaderboard rows contain a player id")
		}
	}
	if strings.Contains(string(js), "@") || strings.Contains(string(js), "email") {
		t.Errorf("leaderboard rows contain an email address: %s", js)
	}

	// Pagination.
	p2, err := h.App.Game.Leaderboard(ctx, actors["dan"], gametime.Date{}, 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	if p2.Pages != 2 || len(p2.Rows) != 1 || p2.Rows[0].Name != "eve" || p2.Rows[0].Rank != 4 {
		t.Errorf("page 2 = %+v", p2)
	}

	// A spectator who has not played is told so.
	if lb, _ := h.App.Game.Leaderboard(ctx, h.Account("zed"), gametime.Date{}, 1, 25); lb.Hint != "not_played" || lb.Me != nil {
		t.Errorf("spectator hint = %q", lb.Hint)
	}
	// Future dates do not exist.
	if _, err := h.App.Game.Leaderboard(ctx, actors["dan"], h.Cal.Today().AddDays(1), 1, 25); !errors.Is(err, game.ErrNoMystery) {
		t.Errorf("future leaderboard: %v", err)
	}
}

func TestGuestsJoinTheLeaderboardOnlyByChoice(t *testing.T) {
	h := start(t)
	g := h.Guest()
	h.Solve(g, today, 0)
	lb, _ := h.App.Game.Leaderboard(ctx, g, gametime.Date{}, 1, 25)
	if lb.Total != 0 || lb.Hint != "guest_no_alias" {
		t.Fatalf("guest without alias: total %d hint %q", lb.Total, lb.Hint)
	}

	h.Account("Hopper")
	for _, bad := range []string{"", "x", "admin", "The Official One", "hopper", "<script>", strings.Repeat("n", 30), "semi;colon", "trailing-"} {
		if bad == "" {
			continue
		}
		if _, err := h.App.Game.SetGuestAlias(ctx, g, bad); !errors.Is(err, game.ErrInvalidAlias) {
			t.Errorf("alias %q: err = %v", bad, err)
		}
	}
	alias, err := h.App.Game.SetGuestAlias(ctx, g, "  Curious   Cat ")
	if err != nil || alias != "Curious Cat" {
		t.Fatalf("alias = %q, %v", alias, err)
	}
	g.GuestAlias = &alias
	lb, _ = h.App.Game.Leaderboard(ctx, g, gametime.Date{}, 1, 25)
	if lb.Total != 1 || lb.Rows[0].Name != "Curious Cat" || !lb.Rows[0].Guest || lb.Me == nil {
		t.Fatalf("after opting in: %+v", lb)
	}

	// Opting out removes today's entry.
	if _, err := h.App.Game.SetGuestAlias(ctx, g, ""); err != nil {
		t.Fatal(err)
	}
	g.GuestAlias = nil
	if lb, _ = h.App.Game.Leaderboard(ctx, g, gametime.Date{}, 1, 25); lb.Total != 0 {
		t.Errorf("after opting out: total %d", lb.Total)
	}

	// Accounts cannot set a guest alias.
	if _, err := h.App.Game.SetGuestAlias(ctx, h.Account("turing"), "Alan"); !errors.Is(err, game.ErrNotAllowed) {
		t.Errorf("account alias: %v", err)
	}
}

func TestPastLeaderboardsAreFrozen(t *testing.T) {
	h := start(t)
	winner := h.Account("first")
	h.Solve(winner, today, 0)
	late := h.Guest()
	h.Solve(late, today, 0)
	day := h.Cal.Today()
	nextDay(h)

	// A guest who opts in a day later does not appear on yesterday's board.
	alias, err := h.App.Game.SetGuestAlias(ctx, late, "Latecomer")
	if err != nil {
		t.Fatal(err)
	}
	late.GuestAlias = &alias
	lb, err := h.App.Game.Leaderboard(ctx, late, day, 1, 25)
	if err != nil {
		t.Fatal(err)
	}
	if lb.Total != 1 || lb.Rows[0].Name != "first" || !lb.Final || lb.IsToday {
		t.Errorf("yesterday's board changed: %+v", lb)
	}
	if lb.NextDate == nil || *lb.NextDate != h.Cal.Today().String() || lb.PrevDate != nil {
		t.Errorf("navigation: prev %v next %v", lb.PrevDate, lb.NextDate)
	}
}

func TestGuestLeaderboardCanBeDisabled(t *testing.T) {
	h := start(t, "GUEST_LEADERBOARD_ENABLED=false")
	g := h.Guest()
	if _, err := h.App.Game.SetGuestAlias(ctx, g, "Sneaky"); !errors.Is(err, game.ErrNotAllowed) {
		t.Errorf("alias with guests disabled: %v", err)
	}
	h.Solve(g, today, 0)
	if lb, _ := h.App.Game.Leaderboard(ctx, g, gametime.Date{}, 1, 25); lb.Total != 0 || lb.Hint != "guests_disabled" || lb.GuestsListed {
		t.Errorf("leaderboard = total %d hint %q", lb.Total, lb.Hint)
	}
}

func TestFutureMysteriesAreUnreachable(t *testing.T) {
	h := start(t)
	a := h.Guest()
	st := h.State(a, today)
	if st.NextNumber != nil {
		t.Errorf("today's state links to mystery #%d, which is in the future", *st.NextNumber)
	}
	for _, n := range []int{st.Number + 1, st.Number + 5, 9999} {
		if _, err := h.App.Game.GetState(ctx, a, game.Target{Number: n}); !errors.Is(err, game.ErrNoMystery) {
			t.Errorf("GetState(#%d) = %v, want ErrNoMystery", n, err)
		}
		if _, err := h.App.Game.SubmitGuess(ctx, a, game.Target{Number: n}, "peeking ahead", testapp.Key()); !errors.Is(err, game.ErrNoMystery) {
			t.Errorf("SubmitGuess(#%d) = %v", n, err)
		}
		if _, err := h.App.Game.GiveUp(ctx, a, game.Target{Number: n}); !errors.Is(err, game.ErrNoMystery) {
			t.Errorf("GiveUp(#%d) = %v", n, err)
		}
	}
	page, err := h.App.Game.Archive(ctx, a, store.ArchiveFilter{}, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Items[0].Number != st.Number || !page.Items[0].IsToday {
		t.Errorf("archive lists %d mysteries on day one: %+v", page.Total, page.Items)
	}
	nextDay(h)
	if page, _ = h.App.Game.Archive(ctx, a, store.ArchiveFilter{}, 1, 50); page.Total != 2 {
		t.Errorf("archive lists %d mysteries on day two", page.Total)
	}
}

func TestArchiveFiltersAndStatuses(t *testing.T) {
	h := start(t)
	a := h.Account("reader")
	h.Solve(a, today, 0) // day 1 solved
	nextDay(h)
	if _, err := h.App.Game.GiveUp(ctx, a, today); err != nil { // day 2 gave up
		t.Fatal(err)
	}
	nextDay(h)
	h.Miss(a, today, 1) // day 3 in progress
	nextDay(h)          // day 4 untouched

	all, err := h.App.Game.Archive(ctx, a, store.ArchiveFilter{}, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	if all.Total != 4 {
		t.Fatalf("total = %d", all.Total)
	}
	got := map[string]int{}
	for _, it := range all.Items {
		got[it.Status]++
	}
	if got["solved"] != 1 || got["gave_up"] != 1 || got["in_progress"] != 1 || got["not_started"] != 1 {
		t.Errorf("statuses = %v", got)
	}
	if all.Items[0].Number < all.Items[3].Number {
		t.Error("default order should be newest first")
	}
	for _, status := range []string{"solved", "gave_up", "in_progress", "not_started"} {
		p, err := h.App.Game.Archive(ctx, a, store.ArchiveFilter{Status: status}, 1, 50)
		if err != nil {
			t.Fatal(err)
		}
		if p.Total != 1 || p.Items[0].Status != status {
			t.Errorf("filter %s: %+v", status, p.Items)
		}
	}
	title := all.Items[1].Title
	p, _ := h.App.Game.Archive(ctx, a, store.ArchiveFilter{Query: strings.ToUpper(title[:6])}, 1, 50)
	if p.Total < 1 || p.Items[0].Title != title && p.Total == 1 {
		t.Errorf("search for %q: %+v", title[:6], p.Items)
	}
	paged, _ := h.App.Game.Archive(ctx, a, store.ArchiveFilter{}, 2, 3)
	if paged.Pages != 2 || len(paged.Items) != 1 {
		t.Errorf("page 2 of 3-per-page: %+v", paged)
	}
	// Another player sees the same mysteries but none of this player's progress.
	other, _ := h.App.Game.Archive(ctx, h.Guest(), store.ArchiveFilter{}, 1, 50)
	for _, it := range other.Items {
		if it.Status != "not_started" || it.Score != nil {
			t.Errorf("stranger sees progress on #%d: %+v", it.Number, it)
		}
	}
}

func TestTutorialIsSeparateFromStatistics(t *testing.T) {
	h := start(t)
	a := h.Account("novice")
	tut := game.Target{Tutorial: true}
	st := h.State(a, tut)
	if st.Kind != "tutorial" || st.Number != 0 || st.Date != "" {
		t.Fatalf("tutorial state = %+v", st)
	}
	done := h.Solve(a, tut, 1)
	if done.Official || done.Rank != nil || done.Streak != nil && done.Streak.Current != 0 {
		t.Errorf("tutorial result counted: official %v rank %+v streak %+v", done.Official, done.Rank, done.Streak)
	}
	stats, err := h.App.Game.Stats(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Played != 0 || stats.Solved != 0 || stats.TotalGuesses != 0 || len(stats.History) != 0 {
		t.Errorf("the tutorial appears in statistics: %+v", stats)
	}
	if page, _ := h.App.Game.Archive(ctx, a, store.ArchiveFilter{}, 1, 50); page.Total != 1 {
		t.Errorf("the tutorial appears in the archive (total %d)", page.Total)
	}
	reset, err := h.App.Game.ResetTutorial(ctx, a)
	if err != nil || reset.Status != "not_started" || reset.GuessCount != 0 {
		t.Errorf("reset = %+v, %v", reset, err)
	}
}

func TestStatistics(t *testing.T) {
	h := start(t)
	a := h.Account("counter")
	s1 := h.Solve(a, today, 0).GuessCount
	nextDay(h)
	s2 := h.Solve(a, today, 3).GuessCount
	nextDay(h)
	h.Miss(a, today, 2)
	if _, err := h.App.Game.GiveUp(ctx, a, today); err != nil {
		t.Fatal(err)
	}
	nextDay(h)
	h.Miss(a, today, 1)

	stats, err := h.App.Game.Stats(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Played != 4 || stats.Solved != 2 || stats.GaveUp != 1 || stats.InProgress != 1 || stats.OfficialSolved != 2 {
		t.Errorf("counts = %+v", stats)
	}
	if stats.SolveRate < 0.66 || stats.SolveRate > 0.67 {
		t.Errorf("solve rate = %v", stats.SolveRate)
	}
	best := min(s1, s2)
	if stats.BestScore == nil || *stats.BestScore != best {
		t.Errorf("best = %v, want %d", stats.BestScore, best)
	}
	if stats.AverageScore == nil || *stats.AverageScore != float64(s1+s2)/2 {
		t.Errorf("average = %v, want %v", stats.AverageScore, float64(s1+s2)/2)
	}
	if stats.Streak.Current != 0 || stats.Streak.Longest != 2 {
		t.Errorf("streak = %+v", stats.Streak)
	}
	total := 0
	for _, b := range stats.Distribution {
		total += b.Count
	}
	if total != 2 || len(stats.Distribution) != 10 {
		t.Errorf("distribution = %+v", stats.Distribution)
	}
	if len(stats.History) != 4 || stats.History[0].Status != "in_progress" {
		t.Errorf("history = %+v", stats.History)
	}
	if empty, _ := h.App.Game.Stats(ctx, h.Guest()); empty.Played != 0 || empty.AverageScore != nil {
		t.Errorf("fresh player stats = %+v", empty)
	}
}

func TestVerdictCacheNeverSharesPlayerState(t *testing.T) {
	h := start(t)
	a, b := h.Guest(), h.Guest()
	answer := h.Answers(h.State(a, today).Title)[0]
	ra := guess(t, h, a, today, answer)
	calls := len(h.Mock.Requests())
	rb := guess(t, h, b, today, answer)
	if len(h.Mock.Requests()) != calls {
		t.Error("the second identical guess was not served from the verdict cache")
	}
	if ra.Guess.Revealed != rb.Guess.Revealed || rb.State.GuessCount != 1 || rb.State.FoundCount != ra.State.FoundCount {
		t.Errorf("a: %+v, b: %+v", ra.Guess, rb.Guess)
	}
	// Progress stays per player: b's later guesses do not show up for a.
	h.Miss(b, today, 2)
	if st := h.State(a, today); st.GuessCount != 1 || len(st.Guesses) != 1 {
		t.Errorf("player a sees %d guesses", len(st.Guesses))
	}
}

func TestNoMysteryPublished(t *testing.T) {
	h := testapp.New(t, "2026-03-10 12:00")
	if _, err := h.App.Game.GetState(ctx, h.Guest(), today); !errors.Is(err, game.ErrNoMystery) {
		t.Errorf("empty database: %v", err)
	}
}
