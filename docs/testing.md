# Tests and results

Everything below was actually run; nothing is assumed. Where something could
not be run, it is listed under "Not run" with the reason.

Environment for the local runs: Linux x86-64, 4 vCPU, Go 1.26.12, Node 22,
PostgreSQL 16, Chromium (Playwright 1.63), Docker 29. Date of the final runs:
17–18 December 2026.

## Summary

| Suite | Command | Result |
|---|---|---|
| Go formatting and vet | `gofmt -l`, `go vet` | clean |
| golangci-lint 2.16 (staticcheck, gosec, errcheck, errorlint, …) | `golangci-lint run` | 0 issues |
| Go unit and database integration tests | `REQUIRE_DB=1 go test ./cmd/... ./internal/... ./tools/...` | **152 tests + 50 subtests passed, 0 failed, 0 skipped** |
| Same with the race detector | `go test -race …` | all packages pass |
| Frontend type check | `npm run check` | 0 errors, 0 warnings (351 files) |
| Frontend lint | `npm run lint` | clean |
| Frontend production build | `npm run build` | succeeds, no source maps |
| Browser end-to-end | `npx playwright test` | **91 passed** (72 desktop, 19 phone), 0 failed, 0 flaky, 36 s |
| Accessibility (axe-core, WCAG 2 A/AA) | part of the browser suite | no violations on any main page, dark and light |
| Docker image build | `docker build` | succeeds, 30 MB, non-root, healthy |
| Local Compose stack | `docker compose --profile mail up` | app and database healthy, mail catcher reachable |
| Swarm stacks | `docker stack deploy` on a single-node Swarm | both stacks deploy and run side by side; rolling update and automatic rollback observed |
| Load test (mock provider) | `go run ./tools/loadtest` | 5,500 requests, 0 errors (see `load-test.md`) |
| Backup and restore drill | `pg_dump` / `pg_restore` | restored database serves the same session and progress |

## Go tests by package

| Package | Tests | What they cover |
|---|---|---|
| `internal/game` | 26 | correct, incorrect, multi-fragment, warm and already-discovered guesses; yes/no questions and their answers; completion; giving up; idempotent retries; duplicate guesses; concurrent submissions; failed evaluations cost nothing; streaks; midnight rollover; archive rules; leaderboard ranking and freezing; future mysteries unreachable |
| `internal/httpapi` | 33 | every public endpoint; hidden-solution leak checks; sessions, CSRF and origin checks; registration, login, logout, password change and reset, email verification; guest-to-account merge; admin authorisation; admin mystery lifecycle; rate limits; security headers; error shapes |
| `internal/evaluator` | 15 | request shape, prompt caching and isolation of the guess; paraphrase fixtures; prompt-injection fixtures; invalid model output (retry once, then fail); unknown fragment ids; provider failures returned, never guessed; verdict cache per mystery, tamper-proof; one-word guesses never partial; question answers validated, never given to a manipulation attempt or a one-word question; the fallback only when explicitly enabled and never cached |
| `internal/generator` | 11 (+33) | structural validation rules; quality gate thresholds; repair rounds; blind solve and review as separate requests; category rotation |
| `internal/scheduler` | 15 | date assignment; buffer replenishment; publishing lock; job leases; abandoned jobs reclaimed; retry with backoff; two instances ticking concurrently do not double-schedule (rolling-deployment coordination); budget pauses generation |
| `internal/ai` | 12 | SDK request building (no sampling parameters, adaptive thinking, effort, structured output); usage accounting without double counting cache tokens; cost; budget; concurrency limit; retries; timeouts; refusals and truncation; an unknown model is an error, never substituted |
| `internal/ai/fakeanthropic` | 6 | the mock provider itself, including that keyword stuffing does not uncover everything and how it answers yes/no questions |
| `internal/gametime` | 6 (+12) | local midnight, daylight-saving transitions in both directions, streak calculation across a DST weekend |
| `internal/config` | 10 (+5) | defaults, `_FILE` secrets, production safety checks (mock refused, weak secret, insecure cookies, missing key), locale validation |
| `internal/auth` | 8 | Argon2id hashing, password rules, tokens, keyed IP hash |
| `internal/mail` | 6 | SMTP delivery against the local sink, header-injection neutralised, templates |
| `internal/ratelimit` | 4 | windows, concurrency safety |
| `internal/bench` | 4 | dataset integrity, metric calculation |
| `internal/seed` | 2 | every seed mystery passes the same structural validation as generated ones |

Database constraints (unique scores per attempt, immutability triggers,
one assignment per date) are exercised through the game, scheduler and API
tests, which run against real PostgreSQL databases created per test.

## Browser tests

| File | Covers |
|---|---|
| `gameplay.spec.ts` (desktop and phone) | first visit as a guest; wrong then right guesses; several parts in one guess; an already-found part; a full mystery to the solved screen; refresh in the middle keeps progress; giving up reveals the solution; countdown to the next mystery; loading state while the referee decides; provider failure and unusable output show an error and cost nothing; lost connection offers a retry; rate-limit message; not-found page |
| `mobile.spec.ts` (phone) | the daily mystery fits without sideways scrolling; a whole mystery with touch; the menu reaches every page |
| `accounts.spec.ts` | register, log out, log in; guest progress carried into the account; progress on a second device; change password; password reset by email (single-use link); email verification by link; same answer for unknown accounts and wrong passwords; delete account |
| `archive.spec.ts` | list, filters, search, ordering, neighbours; playing a past mystery is recorded but does not touch streak or leaderboard; future numbers are not reachable |
| `leaderboard.spec.ts` | a registered player appears on today's board; guests join only by choice; giving up keeps a player off; moving between days; statistics reflect what was played |
| `sharing.spec.ts` | the copied result is spoiler-free; system share sheet where available; social preview metadata contains no solution |
| `tutorial.spec.ts` | rules, guided practice case, warm marker, yes/no questions and their answers, replay; practice never touches statistics or the leaderboard; about, privacy and terms pages |
| `themes-a11y.spec.ts` | theme follows the system and remembers a manual choice; axe checks on every page and in-game state, both themes; keyboard-only play; visible focus and named controls; live announcements; reduced motion; labelled forms |
| `security.spec.ts` | strict security headers; no script, style or policy errors during a full game; no response during play contains an undiscovered part; criteria and internal fields hidden; referee manipulation uncovers nothing; guesses rendered as text; CSRF and origin checks; staging marked and not indexed; operational endpoints expose no configuration |
| `admin.spec.ts` | closed to guests and players; overview; generate with the mock pipeline, test the referee, approve and schedule; reject with a reason; write a mystery by hand with validation; published mysteries are locked; AI dashboard; jobs and audit log |

## Playtesting and visual review

The application was run locally and driven with Playwright the way a player
would, at phone (390 px), tablet (820 px) and desktop (1440 px) sizes, in both
themes. 39 screenshots are kept in `docs/screenshots`. Complete playthroughs
were done with different strategies: direct statements, yes/no style
questions, vague guesses, keyword lists, and giving up.

Changes that came out of this:

- the full story stayed redacted after giving up (a real bug: the frontend
  looked at the wrong field); fixed and covered by a test;
- the tutorial page had two top-level headings; fixed;
- the amber tag failed the contrast check in the light theme; colour adjusted;
- the tablet header wrapped onto two lines; navigation now collapses earlier;
- admin tables wrapped numbers; fixed;
- the admin schedule hid mysteries pinned further ahead than the buffer; fixed;
- seed mysteries were scheduled in a different order on every fresh database;
  now deterministic;
- validation problems in the manual mystery form could be off-screen; they now
  scroll into view and take focus;
- several wording changes in error and empty states.

What this playtesting can and cannot say: it confirms that the interface
communicates progress, that completion, streak and leaderboard rules behave as
described, and that the game is comfortable on a phone. It **cannot** say
whether Claude's judging feels fair or whether generated mysteries are
satisfying, because the referee and the writer were the mock provider. The 11
seed mysteries were written and checked by hand against the same structural
rules the generator must pass.

## Deployment verification

On a single-node Swarm with the image built from the committed Dockerfile:

- staging stack with the mock provider: database and app healthy, migrations
  and seeds applied, `/readyz` ready, no published ports, app on both
  networks, database unreachable from the proxy network;
- rolling update to a new tag: the new task was healthy before the old one
  received `SIGTERM`; the old one logged "shutdown signal received; draining"
  and "shutdown complete";
- an update with an invalid setting: Swarm reported `rollback_completed`, the
  healthy task kept serving throughout;
- production stack next to staging with a placeholder key and generation
  disabled: both ran side by side with separate networks, volumes, secrets
  and aliases (the stacks have since moved the passwords and keys from Swarm
  secrets to stack variables; that form was rendered, not deployed); production sent no `X-Robots-Tag: noindex`, staging did;
- `admin create` inside the production container;
- the image refuses `APP_ENV=production` with the mock provider.

This also found a real defect before release: hyphens inside
`${VAR:?message}` broke variable interpolation in `docker stack deploy`, so the
image tag resolved to part of the error message. The messages were simplified.

## Not run, and why

| What | Why | What to do |
|---|---|---|
| Any request to the real Anthropic API: live evaluation tests, the Haiku-versus-Sonnet benchmark, generating and reviewing 20 or more real candidate mysteries, measuring prompt-cache hit rates and real costs | No Anthropic API key was available in the build environment | `whattheclue bench` with a key (see `benchmark.md`); then generate on staging with `MYSTERY_AUTO_APPROVE=false` and review the candidates in the admin area |
| Portainer UI and stack webhooks; Nginx Proxy Manager, Let's Encrypt, Force SSL | Not available in the build environment | Follow `deploy/README.md` on staging first |
| Routing through the Swarm service's virtual IP | The test kernel had no IPVS module; the app was reached by task address instead | Covered by the first staging deployment |
| Multi-node Swarm | Single node available | Check placement after labelling the database node |
| `govulncheck` locally | The vulnerability database host was not reachable from the build environment | Run it from a machine that can reach `vuln.go.dev` |
| The *Release main* and *Deploy* workflows | They are started by hand and need the registry and webhook secrets | First run after merging to `main` |
| Real SMTP relay | No relay available; delivery was tested against a local SMTP sink | Send a password-reset mail on staging |
| Browsers other than Chromium | Only Chromium was installed | Add Firefox and WebKit projects to `e2e/playwright.config.ts` |
