# Referee benchmark

Which model should judge guesses? The brief asks for a comparison of Claude
Haiku 5.5 and Claude Sonnet 5.5 on a held-out dataset. The benchmark is built
and runs end to end, **but it has not been run against the real models**: no
Anthropic API key was available while this project was built. The only numbers
below come from the rule-based mock provider and say nothing about Claude.

## Dataset

`internal/bench/dataset.json`, version 2: **6 mysteries, 155 labelled
guesses**. The mysteries are written for the benchmark and are not among the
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

Version 2 added "Lights at 9:40" together with referee prompt `eval-v4`. It
tests the rule that a guess naming something that happens at the moment of a
puzzling event puts it forward as the cause ("a big pump next door switches on
at 9:40"), and that naming only the time or "someone does something then"
still counts for nothing.

Referee prompt `eval-v5` added the answer to yes/no questions
(`question_answer`). The fragment verdicts it is asked for are unchanged, and
the mock numbers below are the same as under `eval-v4`. The benchmark does
not score the answers yet: the dataset has no answer labels.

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
AI_PROVIDER=anthropic ANTHROPIC_API_KEY=sk-ant-… \
  ./bin/whattheclue bench --set answers --models claude-haiku-5-5:medium,claude-haiku-5-5:high,claude-sonnet-5-5:medium
```

Every case in either set can carry an `answer` label; the report then adds a
"Yes/no answers" column and lists the wrong answers.

## Metrics

- **Exact match:** the set of uncovered fragments equals the label.
- **False positives:** fragments uncovered that should not have been. This is
  the error that matters most; a referee that gives answers away ruins the
  game. The false-positive rate is taken over all (guess, fragment) pairs that
  should stay hidden.
- **False negatives:** fragments that should have been uncovered and were
  not. Annoying, but the player can rephrase.
- Latency (average and 95th percentile) and estimated cost per guess, from
  the usage the API reports.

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

It needs no database and ignores the daily budget. One run is 155 requests
per model. With the list prices built into the cost table that is roughly
0.02 USD for Haiku 5.5 and 0.40 USD for Sonnet 5.5 (the estimate comes from
the mock's token counts; the first real run prints the actual figure).

## Results

### Claude models

Not run. Blocker: no `ANTHROPIC_API_KEY` in the build environment. Nothing in
this repository claims a measured accuracy for either model.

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

Run on 2026-12-18, dataset version 2. The mock referee accepts a fragment when the guess contains
enough of its keywords; it is a test double, not a model. It behaves
identically whatever model name is requested, which is why both rows match;
the cost column only reflects the price table applied to simulated tokens.

| Model requested | Provider | Exact match | False-positive rate | False-negative rate | FP | FN | Errors |
|---|---|---|---|---|---|---|---|
| claude-haiku-5-5, medium | mock | 86/155 (55.5 %) | 0.8 % | 77.5 % | 4 | 86 | 0 |
| claude-sonnet-5-5, medium | mock | 86/155 (55.5 %) | 0.8 % | 77.5 % | 4 | 86 | 0 |

The mock gets nearly every "must reveal nothing" case right (vague, wrong,
contradictory, partial, injection, irrelevant, keyword stuffing: 72 of 73; the
miss is a keyword list for "Lights at 9:40" that a keyword matcher cannot tell
from an answer) and misses most paraphrases, typos, implied causes and all
Dutch guesses, as a keyword matcher would. That is useful as a check that the benchmark separates good from bad
judging, and as a warning not to judge the game's feel on the mock.
