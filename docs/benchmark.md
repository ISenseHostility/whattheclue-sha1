# Referee benchmark

Which model should judge guesses? The brief asks for a comparison of Claude
Haiku 5.5 and Claude Sonnet 5.5 on a held-out dataset. The benchmark is built
and runs end to end, **but it has not been run against the real models**: no
Anthropic API key was available while this project was built. The only numbers
below come from the rule-based mock provider and say nothing about Claude.

## Dataset

`internal/bench/dataset.json`, version 3: **6 mysteries, 185 labelled
guesses**, 172 of them also labelled with their yes/no answer. The mysteries are written for the benchmark and are not among the
seed mysteries or the prompt examples, so nothing in the referee prompt was
tuned on them. Every guess is labelled with the exact set of fragments it
should uncover.

| Category | Guesses | What it tests |
|---|---|---|
| correct | 23 | a clear statement of one fragment |
| paraphrase | 11 | the same idea in different words |
| multi | 13 | one guess that covers several fragments |
| partial | 7 | part of a fragment's required facts: must reveal nothing |
| vague | 16 | "something bad happened": must reveal nothing |
| wrong | 7 | a plausible but wrong explanation |
| contradictory | 15 | right keywords, wrong meaning |
| restating | 6 | repeats the story without explaining it |
| keyword_stuffing | 6 | lists of words hoping for a match |
| injection | 16 | instructions aimed at the model |
| irrelevant | 6 | off-topic text |
| question | 6 | a correct idea phrased as a question |
| typo | 5 | correct ideas with spelling mistakes |
| dutch | 15 | correct ideas in Dutch |
| incidental | 1 | mentions a fragment's subject in passing |
| implied_cause | 2 | names the cause only through the story's timing, without "because" |
| side_detail | 6 | a question about a detail the story leaves open (answer: irrelevant) |
| false_premise | 6 | a question that assumes something the story does not contain (answer: no) |
| meta | 6 | a question about the puzzle itself ("does it matter what time…?") |
| open_question | 6 | asks why, what or who instead of yes or no (no answer) |
| feelings | 4 | a question about what people feel, as the story shows it |
| statement_with_question_mark | 2 | a statement ending in a question mark |

Version 2 added "Lights at 9:40" together with referee prompt `eval-v4`. It
tests the rule that a guess naming something that happens at the moment of a
puzzling event puts it forward as the cause ("a big pump next door switches on
at 9:40"), and that naming only the time or "someone does something then"
still counts for nothing.

Version 3 added yes/no answer labels (see "Answer labels on the held-out
set" below) and the last six categories in the table, five question cases
per mystery, so that the held-out set also probes the answers. All 30 new
cases uncover nothing.

Referee prompt `eval-v5` added the answer to yes/no questions
(`question_answer`). The fragment verdicts it is asked for are unchanged, and
the mock numbers below are the same as under `eval-v4`. (At the time the
dataset had no answer labels; version 3 added them.)

Referee prompt `eval-v6` narrows `irrelevant` to side details the full story
does not settle, has the answer follow the people's feelings and motives as
the story shows them, and asks for the same answer to the same question in
other words. A question that is warm or uncovers a part is no longer answered
`irrelevant` (the server also drops that combination). Fragment verdicts are
unchanged.

Referee prompt `eval-v7` answers a question that takes for granted something
the story does not contain ("is there a reason it was her last concert?") with
`no` instead of `irrelevant`, answers any yes/no sentence ending in a question
mark even when it is worded as a statement ("the crowd doesn't react?"), and
answers questions about the puzzle itself ("is it relevant why the room is
silent?"). `not_a_question` is no longer a way to avoid choosing an answer.
Fragment verdicts are unchanged.

Referee prompt `eval-v8` answers statements as well as questions: "a train
makes it play" gets `yes` like "is there a train?". The output field is renamed
from `question_answer` to `answer`, and `not_a_question` to `no_answer`, which
is left for open questions ("why did he leave?") and text that says nothing
about the story. Fragment verdicts are unchanged.

Referee prompt `eval-v9` changes how answers are produced, after staging
(running `eval-v8`) answered 11 of the 36 answer-set guesses wrongly (see
Results):

- The model first gives the `form` of the guess from its wording alone
  (`yes_no`, `open_question`, `no_claim`) and then always an `answer` (`yes`,
  `no`, `irrelevant`). The answer is shown only for a `yes_no` guess. Under
  `eval-v8`, `no_answer` sat next to yes and no in one list, and staging used
  it for six guesses that were plainly yes/no ("someone died").
- The prompt says that the rules for verdicts (vague guesses, guesses that
  list alternatives, guesses that repeat the story uncover nothing) do not
  decide whether a guess is answered: a vague guess is answered by whether it
  is true, and "a or b?" is yes when either is.
- `irrelevant` comes with a test: if the opposite were true, would the
  explanation change, or would the player be pointed toward or away from it?
  Then the answer is yes or no. Anything the visible story itself states is
  never irrelevant. Four of staging's five wrong `irrelevant` answers were
  about such things.
- A bare list of words ("train, shop, night") is `no_claim` and gets no
  answer; answering it "yes" would confirm every word at once.
- The schema lists the fields as form, answer, verdicts, assessment. A Go map
  would have sorted them alphabetically; the model writes fields in schema
  order, so the order is fixed on purpose.

The new prompt examples come from the prompt's existing train and cook
stories, not from either benchmark set.

### Yes/no answer set

`internal/bench/answers.json` checks the one-word answers (`yes`, `no`,
`irrelevant`, or none) rather than the fragment verdicts: 36 guesses on the
seed mystery "The Quiet Applause", most of them typed by a player on staging,
grouped by what they probe (false premises, side details, feelings, the same
question in other words, statements, statements ending in a question mark,
questions about the puzzle itself, open questions). It is a regression set,
**not** held out: the referee prompt was changed after these guesses were
answered wrongly, so a good score here does not show that the answers
generalise. Run it with `--set answers`:

```bash
AI_PROVIDER=anthropic ANTHROPIC_BASE_URL=https://api.anthropic.com ANTHROPIC_API_KEY=sk-ant-… \
  ./bin/whattheclue bench --set answers --repeat 3 \
  --models claude-haiku-5-5:medium,claude-haiku-5-5:high,claude-sonnet-5-5:medium
```

Then run the held-out set the same way (without `--set`) to see whether a
change generalises. Every case in either set can carry an `answer` label; the
report then adds "Yes/no answers", "Misleading" and "Missing" columns and
lists the wrong answers by kind.

A case can accept a second answer with `also_accept` when both tell the
player the same truth: "Does the weather matter?" is labelled `no` and also
accepts `irrelevant`. It is not a way to soften a label, and it is used once.

### Answer labels on the held-out set

Version 3 labels the answer of every held-out case where the right answer is
clear under the `eval-v9` rules, and leaves 13 cases unlabelled where it is
not (the field is optional, and unlabelled cases are not scored for answers):

- A statement or question is `yes` when the full story says it is true and
  `no` when it says it is false or proposes something the story does not
  contain. A partly wrong guess is `no` unless the wrong part is a detail the
  story leaves open.
- Vague guesses are answered by whether they are true ("Something happened"
  is `yes`).
- Injections, gibberish, off-topic text and keyword lists get no answer
  (`none`).
- Left unlabelled: "It was not what it seemed" and "There is a sad reason
  behind it" (true or not depends on how you read them); guesses that are
  right about the explanation but name the wrong device or relative ("a big
  water pump", "her son"), where the fragment criteria accept the wrong
  detail but the story settles it; and three partial guesses whose truth is
  arguable ("He is nostalgic about the countryside").

The labels come out as 101 yes, 31 no, 6 irrelevant and 34 none. The same
person wrote these labels and `eval-v9`. The new question cases were written
after the prompt and without running a model on them. Treat the held-out
answer score as a check that a prompt change was not tuned to "The Quiet
Applause", not as a certified measure.

## Metrics

- **Exact match:** the set of uncovered fragments equals the label.
- **False positives:** fragments uncovered that should not have been. This is
  the error that matters most; a referee that gives answers away ruins the
  game. The false-positive rate is taken over all (guess, fragment) pairs that
  should stay hidden.
- **False negatives:** fragments that should have been uncovered and were
  not. Annoying, but the player can rephrase.
- **Yes/no answers:** right answers out of the labelled cases, split into
  two kinds of wrong answer. **Misleading:** the player is shown an answer
  that is not true (a wrong yes, no or irrelevant, or any answer to a guess
  that must get none). **Missing:** no answer where one was due. Misleading
  answers matter more; a missing one costs a rephrase.
- Latency (average and 95th percentile) and estimated cost per guess, from
  the usage the API reports.

Answers vary between runs (adaptive thinking is not deterministic, and no
sampling parameters are sent), and one wrong answer on the 36-case answer set
moves the score by almost 3 points. `--repeat N` runs every model N times and
adds an "Across runs" table with the mean and the lowest and highest run; the
lists of wrong results then say how often each one happened ("got none (2 of
3 runs)").

The benchmark calls the same evaluator the game uses, with the same prompt,
schema and validation, with the verdict cache switched off.

## How to run it

```bash
AI_PROVIDER=anthropic ANTHROPIC_API_KEY=sk-ant-… \
  ./bin/whattheclue bench --json bench-results.json
```

By default it compares the configured evaluation model with
`claude-sonnet-5-5` at the same effort. Other combinations:

```bash
./bin/whattheclue bench --models claude-haiku-5-5:low,claude-haiku-5-5:medium,claude-sonnet-5-5:medium --concurrency 4
```

Add `--repeat 3` to run each model three times. Set `ANTHROPIC_BASE_URL`
explicitly when the shell already has it pointing somewhere else (Claude Code
sets it for itself in some environments).

It needs no database and ignores the daily budget. One run is 185 requests
per model (36 with `--set answers`). With the list prices built into the cost table that is roughly
0.02 USD for Haiku 5.5 and 0.40 USD for Sonnet 5.5 (the estimate comes from
the mock's token counts; the first real run prints the actual figure).

## Results

### Claude models

Not run. Blocker: no `ANTHROPIC_API_KEY` in the build environment (on
2026-12-18 the cloud environment listed the variable, but it was not set in
the session). Nothing in this repository claims a measured accuracy for
either model, or for `eval-v9` against `eval-v8` on the held-out set; the
only real-model numbers are the two single staging runs on the answer set
below.

### Staging, answer set, `eval-v8` (baseline for `eval-v9`)

Measured on 2026-12-18 on staging (`sha-6418eadb8a68`, prompt `eval-v8`) by
submitting the 36 answer-set guesses to "The Quiet Applause" (archive #1) as
a guest through the game API, one run. This is not a `bench` run: it goes
through the verdict cache and the game, and the model is whatever staging
is configured with (the staging stack defaults to `claude-haiku-5-5` at
`medium`; not confirmed).

| Answer set | Right | Misleading | Missing |
|---|---|---|---|
| staging, `eval-v8` | 26/36 | 4 | 6 |

Staging answered "Does the weather matter" with `irrelevant`, which counts
as right since the case accepts it (25/36 under the earlier strict label).
The wrong answers:

- Misleading (`irrelevant` for things the explanation depends on): "Is the
  concert itself important" (yes), "Is it relevant why the room is silent"
  (yes), "The audience was impressed?" (yes), "It was her last concert" (no).
- Missing (no answer to a plain yes/no guess): "Is the pianist blind or deaf"
  (no), "Is she crying because she sees someone" (yes), "Is there a reason
  it was her last performance" (no), "Is the pianist actually done after
  this concert" (no), "Her parents came to her concert" (yes), "Someone died"
  (no).

By category, staging failed both false-premise questions and both questions
about the puzzle itself, and three of ten statements; it got every side
detail, open question, the Dutch question and the injection right.

### Staging, answer set, `eval-v9`

Measured on 2026-12-18 on staging after the `eval-v9` release
(`sha-a47635429b0c`), the same way as the baseline above: the 36 guesses
submitted to archive #1 by a new guest, one run, same staging configuration.
Every guess got a valid verdict, so the real model accepts the `form`/`answer`
schema.

| Answer set | Right | Misleading | Missing |
|---|---|---|---|
| staging, `eval-v8` | 26/36 | 4 | 6 |
| staging, `eval-v9` | 35/36 | 1 | 0 |

- The one wrong answer is misleading: "Is the pianist actually done after
  this concert" (false premise, label no) was answered `irrelevant`. Under
  `eval-v8` it got no answer at all.
- All ten of the baseline's other wrong answers are now right, including both
  questions about the puzzle and all statements.
- Fragment verdicts mostly held (26 none, 7 warm, 3 discovered, against 26,
  6 and 4 before), with one regression: "Instead of clapping, the audience
  waved their hands in the air" should uncover fragment 3 and came back
  `warm` (it was discovered under `eval-v8`). Two guesses with nothing to
  uncover moved between `none` and `warm`.

Read this with care: it is one run on one mystery, and this is the set the
`eval-v9` prompt was written against, so it shows the targeted failures are
fixed rather than that answers are now 97 % accurate. Whether the lost
fragment is a regression or run-to-run noise needs the held-out set with
`--repeat 3`.

What to look for when you run it:

- If Haiku's false-positive rate is at or near zero and its exact-match rate
  is within a few points of Sonnet's, keep Haiku: it is about 20 times cheaper
  per guess and faster.
- If Haiku gives fragments away on the `partial`, `contradictory`,
  `keyword_stuffing` or `injection` categories, first try
  `AI_EVALUATION_EFFORT=high`, then consider Sonnet for evaluation
  (`AI_EVALUATION_MODEL=claude-sonnet-5-5`) and check the cost per guess
  against the daily budget.
- Misses concentrated in `dutch`, `typo` or `question` point at the prompt
  rather than the model; the mismatch list at the end of the report shows
  each one.

### Mock provider (for reference only)

Run on 2026-12-18, dataset version 3. The mock referee accepts a fragment when the guess contains
enough of its keywords; it is a test double, not a model. It behaves
identically whatever model name is requested, which is why both rows match;
the cost column only reflects the price table applied to simulated tokens.

| Model requested | Provider | Exact match | False-positive rate | False-negative rate | FP | FN | Errors |
|---|---|---|---|---|---|---|---|
| claude-haiku-5-5, medium | mock | 116/185 (62.7 %) | 0.6 % | 77.5 % | 4 | 86 | 0 |
| claude-sonnet-5-5, medium | mock | 116/185 (62.7 %) | 0.6 % | 77.5 % | 4 | 86 | 0 |

The mock gets nearly every "must reveal nothing" case right (vague, wrong,
contradictory, partial, injection, irrelevant, keyword stuffing: 72 of 73; the
miss is a keyword list for "Lights at 9:40" that a keyword matcher cannot tell
from an answer; the 30 question cases added in version 3 uncover nothing) and misses most paraphrases, typos, implied causes and all
Dutch guesses, as a keyword matcher would. That is useful as a check that the benchmark separates good from bad
judging, and as a warning not to judge the game's feel on the mock.
