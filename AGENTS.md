# AGENTS.md

Notes for coding agents and human contributors working in this repository.

## What this is

WhatTheClue is a daily lateral-thinking mystery game. One Go binary serves a
REST API and an embedded SvelteKit frontend; PostgreSQL is the only other
component. Claude (Anthropic Messages API, official Go SDK) judges guesses and
writes mysteries. Read `docs/architecture.md` before making structural changes.

## Commands

```bash
make deps        # go mod download + npm ci (web, e2e)
make web         # build the frontend into internal/webui/dist (required before the binary serves pages)
make build       # frontend + bin/whattheclue
make run         # build and serve on :8080 with the mock AI provider
make lint        # gofmt check, go vet, golangci-lint, eslint, svelte-check
make test        # Go tests incl. database integration (needs PostgreSQL)
make e2e         # Playwright (desktop + phone) against a real server with the mock provider
make check       # lint + test + e2e: run this before you say something works
make docker      # production image
make stack-config  # render both Swarm stacks
```

Go tests need a PostgreSQL role allowed to create databases
(`TEST_DATABASE_URL`, default `postgres://wtc:wtc@127.0.0.1:5432/postgres?sslmode=disable`).
Each test gets its own database through `internal/testutil`.

## Layout

| Path | Contents |
|---|---|
| `cmd/whattheclue` | entry point, subcommands |
| `internal/config` | every environment variable is read and validated here, nowhere else |
| `internal/store` | all SQL; other packages do not write queries |
| `internal/game` | rules, scoring, leaderboard, statistics |
| `internal/evaluator` | referee prompt, schema, response validation, verdict cache |
| `internal/generator` | generation pipeline and quality gate |
| `internal/scheduler` | periodic work and the job worker |
| `internal/ai` | Anthropic client wrapper, usage, cost, budget |
| `internal/ai/fakeanthropic` | mock provider (fake Messages API server) |
| `internal/httpapi` | routes, middleware, error mapping, static frontend |
| `internal/db/migrations` | Goose SQL migrations |
| `web/` | SvelteKit frontend |
| `e2e/` | Playwright tests, screenshot script |
| `deploy/` | Swarm stacks and deployment guide |

## Rules that must not be broken

1. **Never leak the hidden solution.** No API response, HTML, accessibility
   label, log line, error message or client-side store may contain text,
   length, word count, required facts or criteria of a fragment the requesting
   player has not discovered. Admin endpoints are the only exception. If you
   add a field to a game response, add a case to the leak tests
   (`internal/httpapi/api_test.go`, `e2e/tests/security.spec.ts`).
2. **Anthropic only, through the official Go SDK.** No other provider, no
   OpenAI-compatible layer, no raw HTTP client for model calls. All calls go
   through `internal/ai.Client` so that usage, cost, budget, concurrency and
   timeouts apply.
3. **No silent model substitution.** If a model call fails, the feature fails
   visibly. Do not add fallbacks beyond the existing explicit, opt-in
   evaluation fallback.
4. **No sampling parameters.** Do not send `temperature`, `top_p` or `top_k`.
   Use adaptive thinking and `output_config.effort`. The mock rejects requests
   that break this, so tests will catch it.
5. **The mock provider never runs in production** and never replaces a failed
   real call. Do not weaken the checks in `internal/config`.
6. **A failed evaluation costs the player nothing.** A guess is stored and
   counted only together with a valid verdict, in one transaction.
7. **Evaluation is independent of the player.** Do not put a player's
   progress into the referee prompt or the verdict cache key.
8. **Published mysteries are immutable.** Do not add code paths that edit a
   mystery after its date has started.
9. **Server-side authorisation for everything.** Hiding a button is not access
   control. Every admin route uses the `admin()` option.
10. **No secrets in the repository, the frontend or the logs.** New settings
    go through `internal/config` (which gives them a `_FILE` form for free)
    and are documented in `.env.example`.
11. **No default credentials.**

## Conventions

- Go: standard library first; errors are wrapped with context; handlers return
  `(value, error)` and never write responses directly; SQL is parameterised and
  lives in `internal/store`; time comes from the injected calendar
  (`internal/gametime`), never `time.Now()` in game logic, so tests can move
  the clock.
- Migrations: add a new numbered file; never edit an applied migration. Keep
  each release compatible with the previous one (two versions overlap during a
  rolling update).
- Frontend: Svelte 5 runes, TypeScript strict, imports through `#lib/...` with
  explicit file extensions. No inline `style=""` attributes and no inline
  scripts (the Content-Security-Policy forbids them). Do not name a variable
  `state` (it shadows the rune). Use the existing design tokens in
  `web/src/app.css`; both themes must pass the axe checks.
- User-facing text: plain, short, no blame. Errors say what happened and what
  to do next.
- Changing the referee prompt or schema: bump `PromptVersion` in
  `internal/evaluator` (it is part of the verdict cache key) and run
  `whattheclue bench`.
- Tests accompany changes. Behaviour visible to a player gets a Playwright
  test; rules get Go tests against a real database.

## Things that look odd but are intentional

- `GET /api/v1/me` is the only endpoint that creates a session.
- Reset and verification tokens are in the URL fragment, read by the frontend
  and posted in a request body.
- The Dockerfile has no shell in the final stage; the health check is
  `whattheclue healthcheck`.
- `internal/seed/mysteries.json` is public development content and is disabled
  by default in production.
- Rate limits are in memory because the service runs as exactly one replica.
- Workflows check out with `GIT_DEFAULT_HASH=sha256` because the repository uses
  SHA-256 object names.

## Before you finish

Run `make check`. Report what you ran and what the result was; if something
could not be run (no database, no API key), say so plainly instead of assuming
it passes. Update `docs/` and `.env.example` when behaviour or configuration
changes.
