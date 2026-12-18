# Troubleshooting

Start with three things:

```bash
docker service ps <stack>_app --no-trunc      # is the task running? why did the last one stop?
docker service logs --tail 100 <stack>_app    # JSON logs; configuration errors are listed in full
curl -s https://<host>/readyz ; curl -s https://<host>/version
```

In Portainer the same information is under *Services → app → Tasks / Logs*.
`<stack>` is the stack name, for example `whattheclue` or `whattheclue-staging`.

## The container does not start

| Log message | Meaning and fix |
|---|---|
| `invalid configuration:` followed by a list | Every problem is listed with the variable name. Fix them all and update the stack. |
| `AI_PROVIDER=mock is not allowed when APP_ENV=production` | Use `AI_PROVIDER=anthropic` and provide the key. |
| `ANTHROPIC_API_KEY (or ANTHROPIC_API_KEY_FILE) is required` | `ANTHROPIC_API_KEY` is missing or empty in the stack variables. |
| `SESSION_SECRET … must be at least 32 characters` | Generate one: `openssl rand -hex 32`. |
| `connect to the database: database not reachable` | The database is not up yet (Swarm restarts the app until it is), `POSTGRES_PASSWORD` differs from the one the volume was initialised with, or the two services do not share the internal network. |
| `password authentication failed` | The database volume was created with another password. Either set `POSTGRES_PASSWORD` back to the old value or change the role's password inside PostgreSQL. |
| Task state `Rejected`, "No such image" | The tag does not exist in the registry, or the node cannot pull (add the registry credentials in Portainer). |
| Task state `Pending`, "no suitable node" | No node has the label from `DB_PLACEMENT_CONSTRAINT` (`docker node update --label-add whattheclue.db=true <node>`). |
| `invalid interpolation format` when deploying | A required stack variable is not set (`APP_IMAGE_TAG`, `APP_PUBLIC_URL`, `PROXY_NETWORK`, `TRUSTED_PROXIES`). |
| `network … not found` | `PROXY_NETWORK` does not name an existing overlay network. |

## The site is unreachable or shows 502

- From the NPM container: `curl -s http://whattheclue-app:8080/readyz`.
  - *Could not resolve host*: NPM and the app are not on the same network, or
    the alias differs from `APP_NETWORK_ALIAS`.
  - *Connection refused* or a timeout: the app task is not running or not
    healthy yet.
- NPM runs as a plain container and cannot join the network: the overlay
  network must be created with `--attachable`.
- The proxy host's scheme must be `http` and the port `8080`.

## The update did not happen

- `curl -s https://<host>/version` shows the commit that is running.
- `docker service inspect <stack>_app -f '{{.UpdateStatus.State}}: {{.UpdateStatus.Message}}'`.
  `rollback_completed` means the new version failed its health check and
  Swarm went back to the previous one; the reason is in the logs of the failed
  task (`docker service ps --no-trunc`, then `docker service logs`).
- Portainer only redeploys when the stack is updated. Changing a variable
  without *Update the stack* does nothing.

## The game

| Symptom | Cause and fix |
|---|---|
| "No mystery today" | Nothing approved is scheduled for today. *Admin → Schedule* shows the gap; *Admin → Jobs* shows whether generation is running or failing. Approve a pending mystery or press *Generate*. With `MYSTERY_AUTO_APPROVE=false` someone has to approve. |
| The log repeats `no mystery is scheduled for today` | Same as above; the scheduler logs it every minute until it is fixed. |
| Generation jobs fail | Open the job under *Admin → Jobs* for the error. Common: invalid API key (401), no credit or rate limit (429), model name not available to the key (404), budget used up. Jobs are retried up to `MYSTERY_GENERATION_MAX_ATTEMPTS` times. |
| Many generated mysteries are rejected | That is the quality gate working. The reasons are in each mystery's review history. If nothing ever passes, check that the validation model is the intended one. |
| Guesses return "The referee couldn't judge your guess just now" | The provider failed or timed out. The guess was not counted. *Admin → AI* shows failed requests and latency. |
| Guesses return "The referee is resting for today" | `AI_DAILY_BUDGET_USD` was reached. Raise it and redeploy, or wait for midnight (game time zone). |
| Guesses return "Too many guesses from your network" for everybody | `TRUSTED_PROXIES` is wrong, so all players share the proxy's IP. Set it to the proxy network's subnet. |
| The day changes at the wrong time | `APP_TIMEZONE`. |
| A published mystery has a mistake | Published mysteries are locked on purpose so nobody's game changes under them. Fix the source for the future; it cannot be edited after its day has started. |

## Accounts

| Symptom | Cause and fix |
|---|---|
| Login works but the next page is logged out | Cookies are `Secure` but the site is opened over HTTP, or the proxy does not send `X-Forwarded-Proto` / is not in `TRUSTED_PROXIES`. |
| "Your session could not be verified" on every form | `APP_PUBLIC_URL` does not match the address in the browser (the origin check fails). |
| No emails arrive | `SMTP_HOST` empty (email is off), wrong `SMTP_TLS` mode for the port (587 → `starttls`, 465 → `tls`), or `SMTP_FROM` not accepted by the relay. Failures are logged with the reason. |
| Forgotten administrator password | `whattheclue admin create` cannot overwrite an account. Use the reset email, or create a second administrator and change the first one's role. |
| Staging and production log each other out | They must use different `SESSION_COOKIE_NAME` values when they share a parent domain (the defaults already differ). |

## Performance

- Guess latency is almost entirely the model's response time. *Admin → AI*
  shows averages and percentiles per model.
- If guesses queue up at peak time, raise `AI_MAX_CONCURRENT_REQUESTS` (and
  check the rate limits of the API key).
- Check the prompt-cache hit rate in *Admin → AI*. A low rate on a busy day
  means the cached prefix is too short for the model's minimum or changes
  between requests.
- The app uses little memory (about 110 MB under the load test). If the
  container is killed for memory, raise `APP_MEMORY_LIMIT`.

## Local development

| Symptom | Fix |
|---|---|
| `Run 'make web' first` | The frontend build is embedded in the binary; build it once. |
| Go tests are skipped or fail to connect | Start PostgreSQL and set `TEST_DATABASE_URL` to a role that may create databases. |
| Playwright cannot find a browser | `cd e2e && npx playwright install chromium`. |
| The page footer says "mock AI" | That is `AI_PROVIDER=mock`, the default for `make run` and Compose. |
