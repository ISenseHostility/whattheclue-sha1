# Implementation checklist

Status against the brief, section by section. **Done** means implemented and
covered by tests that were run. **Blocked** means it could not be verified in
the build environment; the reason is given. Test results are in
[`testing.md`](testing.md).

## 2. Technology stack

- [x] Go backend, REST/JSON API
- [x] SvelteKit + TypeScript frontend, static build embedded in the Go binary
- [x] Tailwind CSS with custom design tokens
- [x] PostgreSQL for state, sessions and coordination (advisory locks, job leases)
- [x] Goose migrations, applied at start-up under a lock
- [x] Playwright end-to-end tests
- [x] Multi-stage Docker image; Docker Swarm stacks for Portainer
- [x] No Redis, message broker, microservices or Kubernetes

## 3. Branding and visual identity

- [x] Name, tagline, wordmark, favicon, touch icon, social preview image
- [x] Dark theme by default, light theme, follows the system and remembers the choice
- [x] Self-hosted fonts; no third-party requests
- [x] Redacted-document look for the hidden solution

## 4. Core gameplay

- [x] Daily story and question, 3 to 6 hidden fragments shown as redaction bars
- [x] Free-text guesses; each accepted guess costs one point
- [x] Fragments uncovered in place; one guess can uncover several
- [x] Solved when every fragment is found; result screen with score
- [x] Give up: reveals the story, no score, no leaderboard entry
- [x] Progress survives refresh and follows the account between devices
- [x] Countdown to the next mystery
- [x] Hidden text, lengths and criteria never sent to the client

## 5. Guess evaluation

- [x] Claude judges each guess against every fragment (structured output, validated on the server)
- [x] Paraphrases and other languages are a matter for the model; vague, partial, restating and keyword-list guesses reveal nothing by rule
- [x] Already-found fragments are reported as such and still cost the guess
- [x] Prompt-injection defence: guess isolated as untrusted input, output limited to verdicts
- [x] Provider failure, timeout, invalid output or exhausted budget: clear message, no point charged
- [x] Idempotent submissions; concurrent submissions serialised per attempt
- [x] Player-independent verdicts with a per-mystery verdict cache
- [ ] **Blocked:** judging quality measured against the real models (no API key)

## 6. AI mystery generation

- [x] Pipeline: write → structural validation → blind solve → critical review → quality gate → repair or reject
- [x] Generation and review are separate Claude requests
- [x] Only approved mysteries are stored as playable; rejected ones are kept for the record and never scheduled
- [x] Variety: category rotation, recent summaries in the prompt, unique titles
- [x] Never triggered by a public request; background worker with leases, retries and a daily job limit
- [ ] **Blocked:** generate and review 20 or more real candidates (no API key). The pipeline was exercised end to end with the mock provider.

## 7. Daily scheduling

- [x] One mystery per date in `APP_TIMEZONE`; sequential public numbers
- [x] Buffer of `MYSTERY_BUFFER_DAYS`, refilled automatically
- [x] Published mysteries are locked (application and database triggers)
- [x] Future mysteries cannot be retrieved
- [x] Safe with two instances during a rolling update
- [x] Alert in the admin area and in the log when today has no mystery

## 8. Statistics and streaks

- [x] Played, solved, average guesses, best result, distribution, current and longest streak
- [x] Streak rules across midnight and daylight-saving changes
- [x] Archive and tutorial play never affect streaks

## 9. Previous mysteries

- [x] Archive with filters, search, ordering and per-player status
- [x] Past mysteries are fully playable and recorded separately from official results

## 10. Optional authentication

- [x] Guest play without an account
- [x] Register, log in (username or email), log out, change password, delete account
- [x] Guest progress kept on registration and merged conservatively on login
- [x] Password reset and email verification by email (when SMTP is configured)
- [x] Argon2id, HttpOnly session cookie, CSRF protection, throttling, no account enumeration

## 11. Daily leaderboard

- [x] Ranked by fewest guesses, then earliest finish; only same-day solves
- [x] Guests join by choosing a display name; can be disabled
- [x] Optional email verification requirement
- [x] Past days are frozen and browsable; own position shown

## 12. Sharing

- [x] Spoiler-free result text with an emoji grid and link
- [x] Copy to clipboard and the system share sheet where available
- [x] Social preview metadata without solution content

## 13. Pages

- [x] Today, archive, archived mystery, leaderboard, statistics, how to play (interactive tutorial), account, login, register, password reset, email verification, about, privacy, terms, not found
- [x] Admin: overview, mysteries, review and edit, schedule, AI usage, jobs, audit log

## 14. User experience

- [x] Mobile first; tested at phone, tablet and desktop sizes
- [x] Immediate feedback while the referee decides; clear loading, empty and error states
- [x] Keyboard operable, visible focus, screen-reader announcements, reduced motion
- [x] WCAG 2 A/AA checks with axe in both themes

## 15. Backend and database

- [x] Normalised schema with constraints and indexes; one migration set
- [x] Transactions and row locks around every state change
- [x] Pagination on list endpoints
- [x] Health, readiness and version endpoints; structured JSON logs; graceful shutdown

## 16. Configuration

- [x] Everything through environment variables, validated at start-up
- [x] `_FILE` variant for every variable (Docker secrets)
- [x] `.env.example`, `deploy/production.env.example`, `deploy/staging.env.example`
- [x] `APP_LOCALE` is validated and used for date and time formatting; the interface text is English only

## 17. Docker and Swarm

- [x] Multi-stage Dockerfile, distroless, non-root, 30 MB, health check, `SIGTERM` handling
- [x] `docker-compose.yml` for local use
- [x] `deploy/stack.production.yml`: one replica, start-first updates, automatic rollback, restart policy, resource limits
- [x] No host ports; app on the external proxy network with a configurable alias; database on an internal network only
- [x] Persistent database volume with a configurable placement constraint; limits documented; no claim of high availability
- [x] Deployed for real on a single-node Swarm: rolling update and rollback observed

## 18. Staging

- [x] Separate stack, database, volume, secrets, cookie name, AI key and budget
- [x] `noindex`, robots.txt disallow, visible staging label
- [x] Runs alongside production (verified)

## 19. Nginx Proxy Manager

- [x] Documented proxy hosts, network requirements, trusted proxies, access list for staging
- [ ] **Blocked:** tried against a real Nginx Proxy Manager (not available in the build environment)

## 20. CI/CD

- [x] GitHub Actions: Go lint and tests with PostgreSQL, frontend lint, type check and build, Playwright, image build, Trivy scan, stack rendering (all green on the branch)
- [x] Publishing with immutable tags to a configurable registry (runs on `main` and release tags)
- [x] Optional Portainer webhook for staging; production only by manual trigger
- [x] Manual *Release main* workflow: builds the tip of `main`, pushes to `registry.jarno.cc`, calls the Portainer webhook (checked with actionlint; not run)
- [ ] **Blocked:** the publish and deploy jobs themselves have not run (they need `main`, a tag or a manual trigger)

## 21. Automated testing

- [x] Backend scenarios from the brief (see `testing.md` for the mapping)
- [x] Browser scenarios from the brief on desktop and phone
- [x] Deterministic mock provider behind the real SDK
- [x] Benchmark dataset (135 labelled guesses) and benchmark command
- [ ] **Blocked:** live evaluation tests and benchmark results for Haiku and Sonnet (no API key)

## 22. Playtesting and refinement

- [x] Application run locally and played through Playwright at three sizes
- [x] Screenshots of all major screens reviewed; issues found were fixed
- [x] 11 original seed mysteries (10 daily, 1 tutorial), validated by hand and by the structural checks
- [x] Seeds are development content; production solutions exist only in the production database
- [ ] **Blocked:** assessing fairness and puzzle quality with the real models

## 23. Security and reliability

- [x] Review of the listed risks, documented in `security.md`
- [x] Security headers and a strict Content-Security-Policy
- [x] Per-player, per-IP and global limits; daily AI budget with graceful degradation
- [x] Usage, cost, latency and failure tracking; admin dashboard
- [x] Data retention, backup, restore and troubleshooting documented; restore drill performed

## 24. Performance

- [x] One small instance; small frontend bundle; no polling on player pages
- [x] Indexes and pagination; mysteries cached in memory per instance with a short lifetime
- [x] Load test with the mock provider, documented in `load-test.md`

## 25. Deliverables

- [x] Source, migrations, tests, Dockerfile, Compose file, stacks, environment templates, workflows
- [x] `README.md` with the thirteen how-to sections, `AGENTS.md`
- [x] Architecture, security, backup and restore, troubleshooting, testing, benchmark and load-test documents
- [x] Screenshots

## AI provider requirements

- [x] Native Anthropic Messages API through the official Go SDK; no other provider or compatibility layer
- [x] `claude-sonnet-5-5` at high effort for generation and validation; `claude-haiku-5-5` at medium effort for evaluation; all configurable
- [x] Adaptive thinking, `output_config.effort`, native structured outputs with JSON Schema, server-side validation
- [x] No `temperature`, `top_p` or `top_k`
- [x] Prompt caching for the evaluation instructions and mystery context; nothing player-specific is cached
- [x] Usage tracking: input, output, thinking, cache-write and cache-read tokens without double counting
- [x] No silent model or provider substitution; optional explicit evaluation fallback, off by default
- [x] API key from a variable or a Docker secret file; separate configuration per environment
- [x] Mock provider for development and tests only; refused in production
- [x] Admin dashboard: spend per day and month, cost per mystery, cost per guess, tokens by model, cache hit rate, latency, failures, generated and rejected counts, quality assessments, buffer, current configuration
- [x] Admin controls: generate, review, revise, preview, approve, reject, schedule
- [ ] **Blocked:** any live request to Anthropic (no API key)
