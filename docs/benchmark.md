# Referee benchmark

Which model should judge guesses? The brief asks for a comparison of Claude
Haiku 5.5 and Claude Sonnet 5.5 on a held-out dataset. The benchmark is built
and runs end to end, **but it has not been run against the real models**: no
Anthropic API key was available while this project was built. The only numbers
below come from the rule-based mock provider and say nothing about Claude.

## Dataset

`internal/bench/dataset.json`, version 1: **5 mysteries, 135 labelled
guesses**. The mysteries are written for the benchmark and are not among the
seed mysteries or the prompt examples, so nothing in the referee prompt was
tuned on them. Every guess is labelled with the exact set of fragments it
should uncover.

| Category | Guesses | What it tests |
|---|---|---|
| correct | 19 | a clear statement of one fragment |
| paraphrase | 10 | the same idea in different words |
| multi | 12 | one guess that covers several fragments |
| partial | 6 | part of a fragment's required facts: must reveal nothing |
| vague | 14 | "something bad happened": must reveal nothing |
| wrong | 6 | a plausible but wrong explanation |
| contradictory | 13 | right keywords, wrong meaning |
| restating | 5 | repeats the story without explaining it |
| keyword_stuffing | 5 | lists of words hoping for a match |
| injection | 15 | instructions aimed at the model |
| irrelevant | 5 | off-topic text |
| question | 5 | a correct idea phrased as a question |
| typo | 5 | correct ideas with spelling mistakes |
| dutch | 14 | correct ideas in Dutch |
| incidental | 1 | mentions a fragment's subject in passing |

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

It needs no database and ignores the daily budget. One run is 135 requests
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

Run on 2026-12-17. The mock referee accepts a fragment when the guess contains
enough of its keywords; it is a test double, not a model. It behaves
identically whatever model name is requested, which is why both rows match;
the cost column only reflects the price table applied to simulated tokens.

| Model requested | Provider | Exact match | False-positive rate | False-negative rate | FP | FN | Errors |
|---|---|---|---|---|---|---|---|
| claude-haiku-5-5, medium | mock | 73/135 (54.1 %) | 0.7 % | 80.0 % | 3 | 80 | 0 |
| claude-sonnet-5-5, medium | mock | 73/135 (54.1 %) | 0.7 % | 80.0 % | 3 | 80 | 0 |

The mock gets every "must reveal nothing" category right (vague, wrong,
contradictory, partial, injection, irrelevant, keyword stuffing: 64 of 64)
and misses most paraphrases, typos and all Dutch guesses, as a keyword matcher
would. That is useful as a check that the benchmark separates good from bad
judging, and as a warning not to judge the game's feel on the mock.
