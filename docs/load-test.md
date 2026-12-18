# Load test

`tools/loadtest` simulates players against a server that runs the **mock AI
provider**. It measures the application and the database, not Claude: the mock
answers after a fixed delay, so the numbers show what the server adds on top
of the model's own latency and how it behaves when requests queue.

Each simulated player loads the page, creates a session (`/api/v1/me`), loads
today's mystery, submits six guesses, then opens the leaderboard and their
statistics. Half of the guesses are unique (they reach the model); the other
half are phrases shared between players (answered from the stored verdict
after the first time).

The tool refuses any target that is not a loopback address unless
`--allow-remote` is given.

## How to run

```bash
# Terminal 1: a server with the mock provider and a simulated model latency
APP_ENV=development AI_PROVIDER=mock MOCK_AI_LATENCY_MS=250 \
RATE_LIMIT_ENABLED=false MYSTERY_GENERATION_ENABLED=false \
DATABASE_URL=postgres://… ./bin/whattheclue serve

# Terminal 2
go run ./tools/loadtest --players 500 --concurrency 100 --guesses 6
```

Flags: `--url`, `--players`, `--concurrency`, `--guesses`, `--unique`
(share of unique guesses), `--think` (pause before each guess), `--timeout`.

## Results

Machine: 4 vCPU, 16 GB RAM, PostgreSQL 16 on the same host, Go 1.26, one
server process. Mock model latency 250 ms. Date: 2026-12-17.

### Run 1: default AI concurrency (10)

500 players, 100 at a time, 6 guesses each. 5,500 requests in 39.9 s
(138 requests/s). **0 errors.**

| Endpoint | Count | 2xx | p50 | p95 | p99 | max |
|---|---|---|---|---|---|---|
| `GET /` | 500 | 500 | 0 ms | 31 ms | 46 ms | 47 ms |
| `GET /api/v1/me` | 500 | 500 | 1 ms | 44 ms | 54 ms | 60 ms |
| `GET /api/v1/daily` | 500 | 500 | 1 ms | 43 ms | 53 ms | 67 ms |
| `POST …/guesses` | 3,000 | 3,000 | 1,056 ms | 2,535 ms | 2,539 ms | 2,562 ms |
| `GET /api/v1/leaderboard` | 500 | 500 | 2 ms | 4 ms | 6 ms | 11 ms |
| `GET /api/v1/stats` | 500 | 500 | 1 ms | 3 ms | 4 ms | 6 ms |

Guess latency here is queueing: 100 players are guessing at once but only 10
model calls run in parallel (`AI_MAX_CONCURRENT_REQUESTS=10`), each taking
250 ms. The limit does what it is for; nothing fails, requests wait.

### Run 2: AI concurrency 50

Same load with `AI_MAX_CONCURRENT_REQUESTS=50`. 5,500 requests in 8.5 s
(649 requests/s). **0 errors.**

| Endpoint | Count | 2xx | p50 | p95 | p99 | max |
|---|---|---|---|---|---|---|
| `GET /` | 500 | 500 | 1 ms | 18 ms | 20 ms | 28 ms |
| `GET /api/v1/me` | 500 | 500 | 3 ms | 34 ms | 36 ms | 39 ms |
| `GET /api/v1/daily` | 500 | 500 | 2 ms | 44 ms | 50 ms | 63 ms |
| `POST …/guesses` | 3,000 | 3,000 | 292 ms | 509 ms | 551 ms | 573 ms |
| `GET /api/v1/leaderboard` | 500 | 500 | 3 ms | 12 ms | 18 ms | 27 ms |
| `GET /api/v1/stats` | 500 | 500 | 2 ms | 10 ms | 16 ms | 28 ms |

The median guess takes 292 ms, of which 250 ms is the simulated model. The
server and database add roughly 40 ms at 350 guesses per second. Resident
memory of the server at the end of the run: 114 MB.

### Run 3: rate limits on

100 players from one IP address with `RATE_LIMIT_ENABLED=true`, 50 at a time.
740 requests in 1.1 s. **0 errors (5xx); 453 requests answered 429.**

| Endpoint | Count | 2xx | 429 |
|---|---|---|---|
| `GET /` | 100 | 100 | 0 |
| `GET /api/v1/me` | 100 | 60 | 40 |
| `GET /api/v1/daily` | 60 | 60 | 0 |
| `POST …/guesses` | 360 | 40 | 320 |
| `GET /api/v1/leaderboard` | 60 | 14 | 46 |
| `GET /api/v1/stats` | 60 | 13 | 47 |

Exactly 40 guesses were accepted, the per-IP limit per minute; the general
per-IP API limit (300 per minute) stopped the rest. A single address cannot
run up the AI bill.

## Reading the numbers

- Reads are cheap: single-digit milliseconds at the median, well under 100 ms
  at the 99th percentile on a small machine.
- Guess throughput is bounded by `AI_MAX_CONCURRENT_REQUESTS` divided by the
  model's latency. With a real model answering in one to three seconds and the
  default of 10, expect about 3 to 10 new guesses per second before guesses
  start to wait; repeated guesses are served from stored verdicts and do not
  count against that. Raise the setting together with the rate limits of the
  API key.
- These runs say nothing about Anthropic's latency, rate limits or error
  rates. That needs a test with a real key, at a scale you are willing to pay
  for.
