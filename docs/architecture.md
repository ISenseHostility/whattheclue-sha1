# Architecture

## Overview

```
Browser ── HTTPS ──► Nginx Proxy Manager ── HTTP (overlay network) ──► whattheclue (one container)
                                                                          │   ├─ REST API  /api/v1/…
                                                                          │   ├─ static frontend (embedded)
                                                                          │   ├─ scheduler + generation worker
                                                                          │   └─ Anthropic client ──► api.anthropic.com
                                                                          ▼
                                                                      PostgreSQL
```

One Go binary serves the API, the prebuilt SvelteKit frontend (embedded with
`go:embed`), and runs the background work. PostgreSQL holds all state and is
also the coordination mechanism. There is no cache server, message broker or
second service.

| Layer | Choice |
|---|---|
| Backend | Go 1.26, standard `net/http` router, `pgx` |
| Frontend | SvelteKit (static adapter), Svelte 5, TypeScript, Tailwind CSS 4 |
| Database | PostgreSQL, Goose migrations embedded in the binary |
| AI | Anthropic Messages API through the official Go SDK |
| Tests | Go tests with real PostgreSQL, Playwright, axe-core |
| Packaging | Multi-stage Docker build, distroless runtime, Docker Swarm stacks |

## Request path

`internal/httpapi` wraps every API handler in the same middleware chain:
request id → panic recovery → security headers → access log → body size limit →
session lookup → origin and CSRF checks (state-changing methods) → rate limits →
handler → JSON response. Errors are typed; handlers return a value or an error
and never write the response themselves, so error bodies have one shape:

```json
{"error": {"code": "rate_limited", "message": "…", "fields": {…}}}
```

The frontend is a static single-page build. The server substitutes a few
public values (name, public URL, robots policy, environment) into `index.html`
once at start-up and computes the Content-Security-Policy hashes for the inline
bootstrap scripts, so the same image serves every environment.

## Players, accounts and sessions

- Every visitor gets a `players` row the first time the frontend calls
  `GET /api/v1/me`. That is the only endpoint that creates a session, which
  keeps crawlers and health checks from filling the table.
- A session is a random 256-bit token in an `HttpOnly`, `SameSite=Lax` cookie.
  Only its SHA-256 hash is stored.
- Registering attaches a `users` row to the current player, so everything the
  guest already played is kept. Logging in on a device that has guest progress
  merges it into the account: for a mystery both have played, the account's
  own attempt wins; attempts the account has not played are adopted.
- Passwords are hashed with Argon2id. Reset and verification links carry a
  random token in the URL fragment (never sent to the server in a request line
  or `Referer`); only token hashes are stored and they are single use.

## The game

Tables: `mysteries` (story, question, metadata), `mystery_fragments` (the
hidden solution parts with their required facts and judging criteria),
`daily_assignments` (date → mystery, with the public number), `attempts` (one
per player and mystery), `guesses`, `discovered_fragments`,
`leaderboard_entries`.

Submitting a guess (`internal/game`):

1. Validate and normalise the text; check rate limits.
2. Lock the attempt row (`SELECT … FOR UPDATE`). A repeated idempotency key
   returns the stored result, so a double click or a retry after a network
   error never costs two points.
3. Ask the evaluator which fragments the guess identifies.
4. In the same transaction: store the guess, mark newly discovered fragments,
   increase the score by one, and complete the attempt if everything is found.
5. Return the new state. Text of a fragment is included only when the player
   has discovered it (or has finished the mystery).

If the evaluator fails (provider error, timeout, invalid output, budget used
up), nothing is stored and the score does not change.

**The hidden solution never leaves the server early.** The API returns, per
fragment, only its position and whether it is discovered. Redaction bars in
the frontend are drawn with fixed, position-based widths, so neither the HTML,
the accessibility tree nor the JSON reveals the length or wording of hidden
text. Mysteries scheduled for a future date are not addressable at all.

**Days.** A game day runs from midnight to midnight in `APP_TIMEZONE`
(`internal/gametime`). The scheduler assigns approved mysteries to dates;
once a date has started its mystery is locked: the application refuses to
edit it and database triggers refuse too.

**Leaderboard.** Solving the daily mystery on its own day creates one entry
per player: fewest guesses first, then earliest finish. Archive plays and
abandoned attempts are not ranked.

## The referee (`internal/evaluator`)

- One request per new guess to the evaluation model (`claude-haiku-5-5`,
  medium effort by default) with adaptive thinking and a JSON Schema
  structured output: the form of the guess, its yes/no answer, and a verdict
  per fragment (`identified`, `partial`, `none`).
- The system prompt holds the fixed judging rules, then the mystery with all
  fragments, required facts and criteria. Both blocks are marked for prompt
  caching. The player's guess is the only thing in the user turn, wrapped and
  labelled as untrusted text; the rules tell the model to judge it and never to
  follow it.
- The server validates the response: every fragment exactly once, known ids
  only, known verdicts only. Anything else counts as a failed evaluation; one
  retry, then an error to the player.
- **Verdicts do not depend on the player.** The model is not told what a
  player has already found; the game layer works out what is new. That makes
  verdicts safe to store and reuse: `guess_evaluations` is keyed by mystery,
  a hash of the normalised guess, and the prompt version plus model. No private
  state of one player can leak into another player's result, because none is
  ever part of the request or the cache key.
- Only `identified` reveals a fragment. Restating the story, vague guesses,
  keyword lists and partially right answers reveal nothing.
- A `partial` verdict on a fragment the player has not uncovered yet marks the
  guess **warm** (guess outcome `warm`, 🟧 in the share grid), unless the same
  guess uncovers something. The marker does not say which part it is close to,
  and a one-word guess is never warm. Precedence: discovered, warm, already,
  none.
- **Yes/no answers.** Every guess gets an answer, whether it is a question
  ("Is there a train?") or a statement ("a train makes it play"). The referee
  first returns the `form` of the guess, judged from its wording alone:
  `yes_no`, `open_question` ("why did he leave?") or `no_claim` (text that
  says nothing about the story, a bare list of words, a manipulation
  attempt). It then always returns `answer`: `yes`, `no` or `irrelevant` (the
  story leaves it open and it does not matter). The answer is shown only for a
  `yes_no` guess. Keeping the form apart from the answer means the model
  cannot avoid a hard question by calling it unanswerable, and the rules for
  verdicts (vague guesses and guesses that list alternatives uncover nothing)
  do not decide whether a guess is answered. The schema lists the fields in
  that order (form, answer, verdicts) on purpose, because the model writes
  them in schema order. The
  answer is stored on the guess (`guesses.answer`, NULL when there is none)
  and shown before the outcome ("No. No new discoveries."). Answering does not
  change how a guess is judged for fragments: it costs one point and can be
  warm or uncover a part. A manipulation attempt or a one-word guess never
  gets an answer. A guess the referee finds on the right track (warm or
  uncovering a part) matters to the story, so the server drops an
  `irrelevant` answer that comes with such a verdict rather than show
  "doesn't matter" next to it. Like the verdicts, the answer depends only on
  the mystery and the text, so it is cached with them.

## Writing mysteries (`internal/generator`, `internal/scheduler`)

The scheduler keeps `MYSTERY_BUFFER_DAYS` of approved mysteries ahead. When
the buffer is short it queues generation jobs; a worker takes them one at a
time. Each job is a pipeline of separate Claude requests:

1. **Write** (generation model, high effort, streamed): story, question,
   category, difficulty, fragments with required facts and criteria. The
   prompt includes summaries of recent mysteries to avoid repeats.
2. **Structural validation** in Go: lengths, fragment count, facts per
   fragment, no solution text leaking into the story, unique title, and so on.
3. **Blind solve** (validation model, separate request): the model sees only
   the story and question, as a player would, and proposes explanations.
4. **Critical review** (validation model, separate request): an editor
   persona scores logic, fairness, originality, surprise, clarity and
   discoverability, checks each fragment for filler, overlap and
   discoverability, and compares the blind explanations with the intended
   solution.
5. **Quality gate** in Go: fixed thresholds on those scores and findings give
   approve, revise or reject. A revision goes back to the writer with the
   reasons, at most `MYSTERY_MAX_REPAIR_ROUNDS` times.

Approved candidates are stored as `approved` (or `pending_review` when
`MYSTERY_AUTO_APPROVE=false`), with the scores, the review history and the
cost. Administrators can do every step by hand: generate, read the reviews,
test the referee against a mystery, edit, ask the model for a revision,
approve, reject, schedule, unschedule.

## The AI client (`internal/ai`)

One wrapper around the SDK is used for every request. It:

- builds the request: model, `max_tokens`, adaptive thinking, effort, the JSON
  Schema output format, cache breakpoints; it never sends `temperature`,
  `top_p` or `top_k`;
- limits concurrency (`AI_MAX_CONCURRENT_REQUESTS`) and applies per-purpose
  timeouts; long generation requests are streamed;
- retries overload and rate-limit responses with backoff;
- records every call in `ai_usage`: purpose, model, input, output, thinking,
  cache-write and cache-read tokens (each counted once), latency, status,
  estimated cost, and the mystery or job it belongs to;
- enforces the daily budget before each call, keeping part of it for guesses;
- never switches model or provider by itself. The optional evaluation
  fallback is a separate, explicitly enabled call with its own usage records.

The mock provider (`internal/ai/fakeanthropic`) is a small HTTP server that
implements the Messages API closely enough for the SDK: it validates the
requests it receives (it rejects sampling parameters, for example), returns
structured output, usage numbers and cache accounting, and can be told to fail
in specific ways. The application talks to it through the same client and SDK
as to Anthropic; only the base URL differs. It cannot be enabled in production.

## Background work and coordination

Everything periodic runs in `internal/scheduler`, once a minute by default:
assign dates, lock published mysteries, replenish the buffer, housekeeping
(expired sessions, stale guests, used tokens, old usage rows).

Coordination uses PostgreSQL only:

- migrations run under a session-level advisory lock;
- each scheduler pass runs under a transaction-level advisory lock, so two
  instances never do the same pass;
- generation jobs are leased with `FOR UPDATE SKIP LOCKED` and a lease time,
  so a job is processed once and is picked up again if a worker dies.

This is what makes the brief overlap of two containers during a rolling
update safe.

## Frontend

`web/` is a SvelteKit application built to static files. State lives in a few
small rune-based stores (session, game, theme, toasts). The game screen is one
component that renders the story, the redacted solution, the guess form and
the result of each guess; it works from the API state alone, so a reload or a
second device shows the same game.

Nothing sensitive is kept in the browser. The session is an `HttpOnly`
cookie; `localStorage` holds only the theme choice.

Accessibility is part of the test suite: axe-core checks every main page in
both themes against WCAG 2 A and AA, and the Playwright tests drive the game
by keyboard and check focus handling, live-region announcements and reduced
motion.

## Decisions and trade-offs

- **One replica.** Rate limits are in memory and the scheduler is built for a
  small deployment. The app tolerates a second instance during updates but is
  not meant to be scaled out. This was chosen over adding Redis.
- **No server-side model fallback.** The brief forbids silently substituting
  a model. A failed evaluation is shown as a temporary error and costs
  nothing; the optional fallback is explicit, limited to evaluation, and
  visible in the usage records.
- **Verdict cache in PostgreSQL** in addition to prompt caching: identical
  guesses are common on a daily puzzle, and a stored verdict is both free and
  consistent between players.
- **Seeds are development content.** `internal/seed/mysteries.json` is in the
  public repository, so its solutions are public. Production defaults to
  `SEED_MYSTERIES=false` and plays only generated or privately entered
  mysteries, which exist only in the production database.
- **Distroless image.** No shell in the container; the health check and all
  administration go through subcommands of the binary.
