# WhatTheClue

**One mystery. Every day. Every guess counts.**

WhatTheClue is a daily lateral-thinking mystery game for the browser. Every day
all players get the same short, strange story and one question. The explanation
is hidden, split into three to six redacted parts. Players type what they think
happened in their own words; an AI referee decides which parts of the solution
the guess has really identified and uncovers them. Players can also ask yes/no
questions ("Is there a train?"). The referee answers every question and every
theory with yes, no or "doesn't matter". Every guess or question costs a point.
Solve the mystery in as few guesses as possible.

| | | |
|---|---|---|
| ![Today's mystery on a phone](docs/screenshots/mobile-02-daily-in-progress.jpg) | ![Solved](docs/screenshots/mobile-04-solved.jpg) | ![Light theme](docs/screenshots/mobile-11-light-in-progress.jpg) |

![Desktop](docs/screenshots/desktop-02-daily-in-progress.jpg)

More screenshots (phone, tablet, desktop, both themes, admin area) are in
[`docs/screenshots`](docs/screenshots/README.md).

## What is in the box

- **The game:** daily mystery, archive of past mysteries, interactive tutorial,
  leaderboard for the day, personal statistics and streaks, spoiler-free
  sharing, dark and light themes, keyboard and screen-reader support.
- **Accounts are optional:** guests play immediately; registering keeps the
  history and merges what the guest already played.
- **AI:** Claude judges guesses, writes new mysteries and reviews them in a
  separate request before they can be published. Only the native Anthropic
  Messages API is used, through the official Go SDK.
- **Administration:** review, edit, approve, reject, revise and schedule
  mysteries; test the referee; AI spend, token, cache and latency dashboard;
  job queue; audit log.
- **Operations:** one Go binary with the frontend embedded, one container,
  PostgreSQL as the only dependency, Swarm stacks for production and staging.

## Documentation

| Topic | Where |
|---|---|
| Deploying with Portainer, Swarm and Nginx Proxy Manager | [`deploy/README.md`](deploy/README.md) |
| How it is built and why | [`docs/architecture.md`](docs/architecture.md) |
| Security model and review | [`docs/security.md`](docs/security.md) |
| Backups, restore, data retention | [`docs/backup-restore.md`](docs/backup-restore.md) |
| Troubleshooting | [`docs/troubleshooting.md`](docs/troubleshooting.md) |
| Test suites and their latest results | [`docs/testing.md`](docs/testing.md) |
| Referee benchmark (Haiku vs Sonnet) | [`docs/benchmark.md`](docs/benchmark.md) |
| Load test | [`docs/load-test.md`](docs/load-test.md) |
| Implementation checklist against the brief | [`docs/CHECKLIST.md`](docs/CHECKLIST.md) |
| Notes for coding agents and contributors | [`AGENTS.md`](AGENTS.md) |

---

## 1. Run locally

### With Docker (nothing else to install)

```bash
docker compose up --build
# http://localhost:8080
```

This starts PostgreSQL and the app with the **mock AI provider**, the bundled
seed mysteries and five days of archive. No API key is needed. To catch
outgoing email (verification, password reset) as well:

```bash
SMTP_HOST=mail docker compose --profile mail up --build
# messages: http://localhost:8025/messages
```

### Without Docker

Requirements: Go 1.26, Node.js 22, PostgreSQL 15 or newer.

```bash
createuser --pwprompt whattheclue        # password: whattheclue (local only)
createdb --owner whattheclue whattheclue
cp .env.example .env                     # optional; the defaults work
make deps                                # Go modules and npm packages
make run                                 # builds the frontend and the binary, then serves
# http://localhost:8080
```

`make run` uses `APP_ENV=development`, `AI_PROVIDER=mock` and the database URL
above unless `.env` or the environment says otherwise. Migrations run at
start-up. For frontend work with hot reload, keep the server running and start
`make dev-web` (Vite on port 5173, proxying `/api` to port 8080).

The binary has a few subcommands: `serve`, `migrate up|status`, `seed`,
`admin create|promote|demote`, `bench`, `healthcheck`, `smtp-sink`, `version`.
Run `./bin/whattheclue help` for details.

## 2. Run the tests

```bash
make lint         # gofmt, go vet, golangci-lint (when installed), eslint, svelte-check
make test         # Go unit and database integration tests
make e2e          # Playwright browser tests on desktop and phone viewports
make check        # all of the above
```

- **Go tests** need a PostgreSQL role that may create databases; every test
  gets its own database. The default connection is
  `postgres://wtc:wtc@127.0.0.1:5432/postgres?sslmode=disable`; override it
  with `TEST_DATABASE_URL`. `make test-short` skips the database tests.
- **Browser tests** build the binary, create a throw-away database
  (`E2E_POSTGRES_ADMIN_URL`, same default as above, or point `E2E_DATABASE_URL`
  at an empty database), start the server with the mock provider and a local
  mail catcher, and run against it. First-time setup: `cd e2e && npm ci &&
  npx playwright install chromium`.
- No test calls the real Anthropic API. The mock provider is an in-process
  HTTP server that speaks the Messages API, so the tests exercise the real SDK
  client, request building, structured-output parsing, usage accounting, retry
  and error handling.

Results of the latest run are recorded in [`docs/testing.md`](docs/testing.md).

## 3. Configure the AI provider

Production uses the Anthropic API and nothing else.

```bash
AI_PROVIDER=anthropic
ANTHROPIC_API_KEY=sk-ant-…            # or ANTHROPIC_API_KEY_FILE=/run/secrets/…
```

| Task | Variables | Default |
|---|---|---|
| Writing mysteries | `AI_GENERATION_MODEL` / `_EFFORT` / `_MAX_TOKENS` | `claude-sonnet-5-5` / `high` / `16000` |
| Reviewing mysteries (separate request) | `AI_VALIDATION_MODEL` / `_EFFORT` / `_MAX_TOKENS` | `claude-sonnet-5-5` / `high` / `16000` |
| Judging guesses | `AI_EVALUATION_MODEL` / `_EFFORT` / `_MAX_TOKENS` | `claude-haiku-5-5` / `medium` / `2048` |

Other settings: `AI_DAILY_BUDGET_USD` (default 10), `AI_MAX_CONCURRENT_REQUESTS`
(10), `AI_GENERATION_TIMEOUT_SECONDS` (300), `AI_EVALUATION_TIMEOUT_SECONDS`
(30), `AI_PROMPT_CACHING_ENABLED` (true), `MYSTERY_BUFFER_DAYS` (14),
`MYSTERY_GENERATION_ENABLED` (true), `MYSTERY_AUTO_APPROVE` (true).

Things worth knowing:

- **No silent substitution.** If the configured model is unavailable, the
  request fails and the player is told to try again; the guess is not counted.
  `AI_FALLBACK_ENABLED=true` explicitly allows guess evaluation (and only
  that) to retry once on `AI_FALLBACK_MODEL`; it is off by default and every
  fallback call is logged and shown separately in the admin dashboard.
- **Budget.** When the estimated spend of the day reaches the budget,
  generation stops first (it may use 60 % of the budget), then evaluation.
  Players see a clear "try again later" message; nothing is charged to their
  score. Prices come from a built-in table that can be corrected with
  `AI_PRICING_JSON`.
- **Mock provider.** `AI_PROVIDER=mock` is a deterministic simulator for
  development and tests. It is refused when `APP_ENV=production`, it is
  announced in the logs and the page footer, and it never stands in for Claude
  when the real provider fails.
- Staging and production have separate keys, models, budgets and usage,
  because they are separate deployments with separate databases.

## 4. Configure PostgreSQL

Either one URL:

```bash
DATABASE_URL=postgres://user:password@host:5432/dbname?sslmode=disable
```

or separate values, which is convenient with Docker secrets:

```bash
POSTGRES_HOST=db
POSTGRES_PORT=5432
POSTGRES_DB=whattheclue
POSTGRES_USER=whattheclue
POSTGRES_PASSWORD_FILE=/run/secrets/postgres_password
POSTGRES_SSLMODE=disable          # use "require" or stricter for a remote database
```

The schema is managed with Goose migrations embedded in the binary. They run
automatically at start-up under an advisory lock, or by hand with
`whattheclue migrate up` / `migrate status`. The role needs to own its
database; the `pgcrypto` extension is not required (PostgreSQL 13+ provides
`gen_random_uuid()`).

## 5. Create the initial administrator

There are no default accounts or passwords.

```bash
# Local
ADMIN_PASSWORD='choose-a-long-password' ./bin/whattheclue admin create \
  --username admin --email you@example.com

# In a running container (prompts for the password on standard input)
docker exec -it <app-container> /whattheclue admin create --username admin --email you@example.com
```

The password must be 10 to 128 characters. Alternatively set
`ADMIN_BOOTSTRAP_USERNAME`, `ADMIN_BOOTSTRAP_EMAIL` and
`ADMIN_BOOTSTRAP_PASSWORD` (or `_FILE`) for the first start. Existing accounts
are changed with `admin promote --username …` and `admin demote --username …`.
The admin area is at `/admin`.

## 6. Build and publish the image

```bash
make docker                                      # whattheclue:sha-<commit>
make docker-push IMAGE=registry.example.com/whattheclue   # build and push that tag
```

The image is a multi-stage build: Node builds the frontend, Go compiles one
static binary with the frontend embedded, and the result is copied into a
distroless base. It is about 30 MB, runs as a non-root user, contains no shell,
compiler or development dependency, has a health check and stops gracefully on
`SIGTERM`. Base images can be replaced with the `NODE_IMAGE`, `GO_IMAGE` and
`RUNTIME_IMAGE` build arguments (for a registry mirror).

The manual *Release main* workflow does the same for the tip of `main`
(`sha-<12 hex>`) and pushes to `registry.jarno.cc`; see section 11.

## 7. Deploy staging through Portainer

## 8. Deploy production through Portainer

## 9. Connect Nginx Proxy Manager

These three are described step by step in [`deploy/README.md`](deploy/README.md).
In short:

1. Label the database node.
2. Add a stack in Portainer from `deploy/stack.staging.yml` or
   `deploy/stack.production.yml`, load the matching `*.env.example`, and set
   `APP_IMAGE_TAG`, `APP_PUBLIC_URL`, `PROXY_NETWORK`, `TRUSTED_PROXIES`,
   `POSTGRES_PASSWORD`, `SESSION_SECRET` and `ANTHROPIC_API_KEY`.
3. In Nginx Proxy Manager add a proxy host: scheme `http`, forward hostname
   `whattheclue-app` (production) or `whattheclue-staging-app` (staging), port
   `8080`, request a Let's Encrypt certificate, enable Force SSL. Put an access
   list on staging.
4. Create an administrator (section 5).

The stacks publish no host ports. Only the app joins the proxy network; the
database stays on a private internal network.

## 10. Configure environment variables

[`.env.example`](.env.example) lists every variable with its default and a
short explanation. The deployment templates
[`deploy/production.env.example`](deploy/production.env.example) and
[`deploy/staging.env.example`](deploy/staging.env.example) contain the subset
the stacks use.

- Every variable also accepts a `NAME_FILE` form that reads the value from a
  file, so any secret can be a Docker secret. The Swarm stacks in `deploy/`
  pass passwords and keys as plain stack variables.
- The app validates its configuration at start-up and exits with a list of
  every problem it found.
- **Changes take effect only after a restart or redeploy.** In Portainer:
  change the value, then *Update the stack*.

Required in staging and production: `APP_PUBLIC_URL`, the database settings,
`SESSION_SECRET` (at least 32 characters; `openssl rand -hex 32`),
`ANTHROPIC_API_KEY` when `AI_PROVIDER=anthropic`, and `TRUSTED_PROXIES`.

The most used groups:

| Group | Variables |
|---|---|
| Application | `APP_NAME`, `APP_ENV`, `APP_PORT`, `APP_PUBLIC_URL`, `APP_TIMEZONE`, `APP_LOCALE`, `APP_LOG_LEVEL`, `APP_NOINDEX` |
| Image (stack level) | `APP_IMAGE`, `APP_IMAGE_TAG`, `APP_NETWORK_ALIAS`, `PROXY_NETWORK` |
| Database | `DATABASE_URL` or `POSTGRES_HOST`, `POSTGRES_PORT`, `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_SSLMODE`, `DATABASE_MAX_CONNS` |
| AI | `AI_PROVIDER`, `ANTHROPIC_API_KEY`, `ANTHROPIC_BASE_URL`, `AI_GENERATION_*`, `AI_VALIDATION_*`, `AI_EVALUATION_*`, `AI_FALLBACK_*`, `AI_PROMPT_CACHING_ENABLED`, `AI_*_TIMEOUT_SECONDS`, `AI_MAX_CONCURRENT_REQUESTS`, `AI_DAILY_BUDGET_USD` |
| Mysteries | `MYSTERY_BUFFER_DAYS`, `MYSTERY_GENERATION_ENABLED`, `MYSTERY_AUTO_APPROVE`, `SEED_MYSTERIES`, `SEED_BACKFILL_DAYS` |
| Sessions and accounts | `SESSION_SECRET`, `SESSION_COOKIE_NAME`, `SESSION_DURATION`, `SESSION_COOKIE_SECURE`, `REGISTRATION_ENABLED`, `GUEST_LEADERBOARD_ENABLED`, `EMAIL_VERIFICATION_REQUIRED` |
| Email | `SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM`, `SMTP_TLS` |
| Network | `TRUSTED_PROXIES`, `RATE_LIMIT_ENABLED` and the `RATE_LIMIT_*` limits |

The day changes at midnight in `APP_TIMEZONE` (default `Europe/Amsterdam`).

## 11. Rolling deployments

Nothing is built, tested or deployed automatically. Run `make check` before
merging to `main`; there is no CI workflow that does it for you.

- **Release main** (`.github/workflows/release-main.yml`) is started by hand.
  It builds the tip of `main`, pushes it to `registry.jarno.cc` under an
  immutable `sha-<12 hex>` tag and calls the Portainer webhook.
- **Deploy** (`.github/workflows/deploy.yml`), also manual, redeploys a tag
  that is already in the registry, for example to roll back. The same can be
  done in Portainer by changing `APP_IMAGE_TAG` and updating the stack.

Swarm starts the new container first, waits for it to be healthy, then stops
the old one, which finishes its requests before exiting. If the new container
does not become healthy, Swarm rolls back by itself. Details, including the
optional Portainer webhooks, are in
[`deploy/README.md`](deploy/README.md#6-updating-rolling-deployments).

## 12. Back up and restore

```bash
# Back up (custom format, compressed)
docker exec $(docker ps -q -f name=whattheclue_db) \
  pg_dump -U whattheclue -d whattheclue -Fc > whattheclue-$(date +%F).dump

# Restore into an empty database
docker exec -i $(docker ps -q -f name=whattheclue_db) \
  pg_restore -U whattheclue -d whattheclue --clean --if-exists --no-owner < whattheclue-2026-01-01.dump
```

Everything that matters is in PostgreSQL; the app container holds no state.
Scheduling, retention, restore drills and what a restore means for sessions
are covered in [`docs/backup-restore.md`](docs/backup-restore.md).

## 13. Troubleshooting

| Symptom | Likely cause |
|---|---|
| The container exits immediately | Invalid configuration. The log lists every problem. |
| "No mystery today" | No approved mystery is scheduled. Check *Admin → Schedule* and *Admin → Jobs*; on a fresh production database the generator needs a few minutes. |
| Guesses answer "try again later" | The AI provider failed or the daily budget is used up. See *Admin → AI*. The guess was not counted. |
| Everybody is rate limited together | `TRUSTED_PROXIES` does not contain the proxy's address, so all players share one IP. |
| 502 from Nginx Proxy Manager | NPM and the app do not share the proxy network, or the forward hostname is not the app's alias. |
| Login does not stick | The site is opened over HTTP while cookies are `Secure`, or `APP_PUBLIC_URL` does not match the address in the browser. |

More in [`docs/troubleshooting.md`](docs/troubleshooting.md).

---

## Project layout

```
cmd/whattheclue/     entry point and subcommands
internal/
  app/               wiring: configuration → store → AI client → services → HTTP
  config/            environment configuration and validation
  db/                connection pool and embedded Goose migrations
  store/             all SQL
  game/              game rules: attempts, guesses, scoring, leaderboard, statistics
  evaluator/         referee prompt, structured output schema, response validation
  generator/         mystery writing, blind solving, critical review, quality gate
  scheduler/         daily assignment, buffer replenishment, job worker, housekeeping
  ai/                Anthropic client wrapper, usage and cost accounting, budget
  ai/fakeanthropic/  the mock provider: a fake Messages API server for dev and tests
  auth/, mail/, ratelimit/, gametime/, seed/, bench/
  httpapi/           REST API, middleware, security headers, static frontend
  webui/             embedded frontend build
web/                 SvelteKit + TypeScript + Tailwind frontend (static build)
e2e/                 Playwright tests and the screenshot script
tools/loadtest/      load test for the mock provider
deploy/              Swarm stacks, environment templates, deployment guide
docs/                architecture, security, operations, test and benchmark results
```

## Limitations

- The referee benchmark and every test in this repository ran against the mock
  provider; no Anthropic API key was available while it was built. The first
  thing to do with a key is `whattheclue bench` (see `docs/benchmark.md`).
- One app replica and one PostgreSQL instance; no high availability.
- Rate-limit counters live in memory, which is correct for one replica only.
- English interface. Guesses in other languages are understood by the
  referee; the interface is prepared for translation (`APP_LOCALE`) but ships
  with English only.
