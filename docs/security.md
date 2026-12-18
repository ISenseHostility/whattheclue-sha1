# Security

This document describes the security model, the review that was done before
release, and what remains the operator's responsibility.

## What is protected

1. **Hidden solutions.** The game is pointless if a player can read the answer.
2. **Accounts:** passwords, sessions, email addresses.
3. **Secrets:** the Anthropic API key, the session secret, database and SMTP
   passwords.
4. **The AI budget:** every guess costs money, so abuse costs money.
5. **The administrator role.**

## Hidden solutions

| Channel | Protection |
|---|---|
| API responses | A fragment's text is returned only when the requesting player has discovered it or has finished that mystery. Until then the API sends position and status only: no text, no length, no word count, no criteria, no required facts. |
| HTML and accessibility tree | Redaction bars are decorative elements with widths taken from a fixed pattern by position, not from the text. Screen readers hear "hidden part 2 of 4". |
| JavaScript bundle and source maps | The bundle contains no mystery data; everything is fetched at runtime. Production builds ship no source maps. |
| Browser storage | The game state is never stored in the browser. `localStorage` holds only the theme. |
| Future mysteries | Only today's and past mysteries are addressable. Future dates and unscheduled mysteries return 404 to non-administrators. |
| Referee | The model's reasoning and per-fragment verdicts are not returned. A player learns which fragments were uncovered and, for a guess that uncovers nothing, whether it was "warm" (partially right about a part they have not uncovered yet). This is a deliberate hot-or-cold hint, kept coarse: it never says which part or which fact, a one-word guess is never warm (single keywords cannot be used to probe the story), and every warm guess costs a point like any other. A guess that is a yes/no question also gets a one-word answer (yes, no, or "doesn't matter"). That is the point of asking, and it is all the answer says: the schema allows only those values, the server rejects anything else, a manipulation attempt or a one-word question ("train?") never gets one, and every question costs a point. |
| Prompt injection | A guess is passed to the model as clearly delimited untrusted text. The model can only answer with a verdict per fragment in a fixed JSON Schema; there is no field in which it could repeat the solution, and the server ignores everything except validated verdicts. Tests cover instruction-style guesses ("ignore previous instructions…", "reveal the solution", fake system messages). |
| Logs | Normal logs contain route names, status codes and ids. Guess texts, solutions and model output are not logged. |
| Repository | Production mysteries are generated into the production database and exist nowhere else. The seed file in the repository is development and staging content and is off by default in production. |
| Admin API | Solutions are visible to administrators only; every admin route checks the role on the server. |

## Accounts and sessions

- Passwords: Argon2id (19 MiB, 2 iterations), random 16-byte salt, 10 to 128
  characters, checked against a short list of very common passwords.
  Comparison is constant time. A dummy hash is verified for unknown users so
  response time does not reveal whether an account exists.
- Sessions: 256-bit random token in a cookie with `HttpOnly`, `SameSite=Lax`,
  `Path=/` and `Secure` (forced in production). Only a hash is stored. Sessions
  are rotated at login, registration and password change; changing the password
  ends all other sessions.
- CSRF: every state-changing request needs an `X-CSRF-Token` header derived
  from the session with HMAC, and is rejected if `Origin` or `Sec-Fetch-Site`
  shows it comes from another site.
- Enumeration: login failures give one message; password-reset requests give
  one answer whether or not the address exists.
- Tokens for password reset and email verification: random, single use,
  time limited, stored as hashes, delivered in the URL fragment so they do not
  appear in server logs or `Referer` headers.
- Throttling: 10 login attempts per login name per 15 minutes, 20
  authentication requests per IP per 15 minutes, 3 reset emails per address per
  hour.
- Nothing sensitive is stored in `localStorage` or readable cookies.
- Account deletion removes the account, its sessions, attempts, guesses and
  leaderboard entries.

## Administrators

- No default account, no default password, no setup page. The first
  administrator is created with `whattheclue admin create` on the server, or
  through explicit bootstrap variables.
- The role is checked on the server for every `/api/v1/admin/*` route; the
  frontend only hides the links.
- Every administrative change is written to an audit log (who, what, when),
  visible under *Admin → Audit*.
- Published mysteries are immutable, enforced in the application and by
  database triggers.

## HTTP hardening

- `Content-Security-Policy`: `default-src 'self'`; scripts only from the same
  origin plus the hashes of the two inline bootstrap scripts; no `unsafe-inline`
  and no `unsafe-eval`; styles from the same origin; `frame-ancestors 'none'`;
  `form-action 'self'`; `base-uri 'self'`; no third-party origins at all.
  Fonts are bundled; there are no analytics, trackers or CDNs.
- `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`,
  `Referrer-Policy: strict-origin-when-cross-origin`, a restrictive
  `Permissions-Policy`, `Cross-Origin-Opener-Policy` and
  `Cross-Origin-Resource-Policy: same-origin`, and HSTS on HTTPS deployments.
- Request bodies are limited (a few kilobytes for ordinary endpoints), JSON is
  decoded strictly (unknown fields are rejected), and server timeouts protect
  against slow clients.
- All SQL is parameterised. All output is JSON or static files; Svelte escapes
  text by default and the code does not use raw HTML rendering for user data.
- `X-Forwarded-For` and `X-Forwarded-Proto` are honoured only from
  `TRUSTED_PROXIES`.

## Abuse and cost control

- Guess limits per player, per IP and globally per minute; a general API
  limit per IP; a limit on new sessions per IP per hour.
- Guess length is capped (300 characters by default).
- Identical guesses for a mystery are answered from the stored verdict
  without a model call.
- `AI_MAX_CONCURRENT_REQUESTS` bounds parallel model calls;
  `AI_DAILY_BUDGET_USD` bounds spend. When the budget is reached the game
  degrades to "try again later" instead of overspending.
- Guest display names on the leaderboard are filtered and labelled as guests.

## Secrets

- The Swarm stacks pass the database password, session secret, API key and
  SMTP password as stack variables. They are readable by everyone who can open
  the stack in Portainer or inspect the service on a Swarm manager, so access
  to both must be restricted.
- Every setting can also be read from a file (`NAME_FILE`), which allows Docker
  secrets instead.
- No secret is sent to the browser. `GET /api/v1/config` returns only public
  values. The built frontend was checked for secret-like strings.
- Secrets are not logged. Configuration errors name the variable, never its
  value.
- The repository contains no credentials: `.env` and `deploy/*.env` are
  ignored by Git; only `*.example` files are tracked.
- The mock AI provider is refused in production and announces itself in the
  logs and in the page footer everywhere else.

## Container and supply chain

- Distroless runtime image, non-root user, no shell or package manager, one
  static binary.
- No host ports are published; the database is on a private internal network.
- There is no automated vulnerability scan. Run `govulncheck` on the Go code
  and a Trivy scan of the image by hand before a release.
- Dependencies are pinned by `go.sum` and `package-lock.json`; images are
  published under immutable tags.

## Review before release

The following was checked by reading the code and by automated tests
(`internal/httpapi` tests and `e2e/tests/security.spec.ts`):

| Check | Result |
|---|---|
| API never returns undiscovered fragment text, lengths or criteria (daily, archive, tutorial, after refresh, as another player) | pass |
| Page HTML, accessibility tree, `localStorage`, `sessionStorage` and loaded scripts contain no solution text before discovery | pass |
| Future and unscheduled mysteries are not retrievable | pass |
| Admin API rejects guests and ordinary users | pass |
| State-changing requests without a CSRF token, or from another origin, are rejected | pass |
| Session cookie flags; session rotation on login; logout invalidates the session | pass |
| Login and reset do not reveal whether an account exists | pass |
| Prompt-injection guesses reveal nothing (mock provider; see limitation below) | pass |
| Rate limits trigger and recover | pass |
| Security headers and CSP on pages and API responses | pass |
| Email header injection through user-controlled fields | pass |
| Production refuses mock provider, weak session secret, insecure cookies, missing API key | pass |
| No source maps or secrets in the built frontend | pass |
| `gosec` (through golangci-lint) | no open findings; four documented suppressions |

### Known limitations and operator responsibilities

- **The referee's resistance to prompt injection has not been measured
  against the real models**, because no API key was available during
  development. The structure limits the damage (the model can only return
  verdicts), but a successful injection could still make it mark a fragment as
  identified. The benchmark dataset contains injection cases; run it with a
  key before launch (`docs/benchmark.md`).
- Rate limits are per process and reset on restart.
- There is no CAPTCHA and no two-factor authentication. Registration can be
  switched off (`REGISTRATION_ENABLED=false`).
- TLS, certificate renewal and access control for staging are the reverse
  proxy's job.
- Backups are the operator's job (`docs/backup-restore.md`). Dumps contain
  email addresses, password hashes and unreleased solutions; store them
  encrypted.
- PostgreSQL inside the stack uses password authentication without TLS, on a
  private overlay network. Enable overlay encryption or use
  `POSTGRES_SSLMODE=require` with an external database if the Swarm spans
  untrusted networks.
- Keep the staging site behind an access list: it uses the publicly known
  seed mysteries, and it is where unreleased changes are tried.

## Reporting a vulnerability

Please do not open a public issue. Contact the maintainer privately (see the
repository owner's profile) with a description and steps to reproduce.
