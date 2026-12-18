# Deploying WhatTheClue with Portainer on Docker Swarm

Two independent stacks run on the same Swarm behind your existing Nginx Proxy
Manager (NPM):

| | Production | Staging |
|---|---|---|
| Stack file | `deploy/stack.production.yml` | `deploy/stack.staging.yml` |
| Variables template | `deploy/production.env.example` | `deploy/staging.env.example` |
| Public URL | `https://whattheclue.com` | `https://staging.whattheclue.com` |
| Alias on the proxy network | `whattheclue-app` | `whattheclue-staging-app` |
| Internal port | `8080` | `8080` |
| Database, volume, secrets | its own | its own |
| Session cookie | `wtc_session` | `wtc_staging_session` |
| AI key, models, budget, usage | its own | its own |
| Search engines | indexed | `noindex`, robots.txt disallows everything |
| Header label | none | "Staging" |

Both stacks use the same image; only the tag and the variables differ.

**What each stack contains**

- `app`: the single WhatTheClue container (API, frontend, scheduler, generation
  worker). Exactly one replica. It joins the stack's private `internal` network
  and the external NPM network. It publishes no host port.
- `db`: PostgreSQL 17 with a named volume. It joins only `internal`, which is an
  overlay network created with `internal: true`, so the database has no route
  to or from anything outside the stack.

**What is not included:** Nginx Proxy Manager, TLS certificates and the proxy
network itself. Those already exist on your side.

---

## 1. One-time preparation

Run these on a Swarm manager (or use Portainer's UI equivalents).

### 1.1 The proxy network

The app must share an overlay network with NPM. Find the network NPM uses:

```bash
docker network ls --filter driver=overlay
docker network inspect <name> -f '{{.Attachable}} {{range .IPAM.Config}}{{.Subnet}}{{end}}'
```

- If NPM runs as a **Swarm service**, any overlay network it is attached to works.
- If NPM runs as a **plain container** (`docker run` or Compose), the overlay
  network must be **attachable** (`docker network create -d overlay --attachable npm_proxy`),
  and the NPM container must be connected to it. A non-attachable overlay
  network cannot be joined by a standalone container.

Note the network **name** (→ `PROXY_NETWORK`) and its **subnet** (→ `TRUSTED_PROXIES`).

### 1.2 The database node

The database volume is local to one node. Label the node that should hold it:

```bash
docker node update --label-add whattheclue.db=true <node-name>
```

The default placement constraint is `node.labels.whattheclue.db == true`
(`DB_PLACEMENT_CONSTRAINT`). Staging may use the same node or another label.

### 1.3 Secrets

Create four Swarm secrets per environment (Portainer: *Secrets → Add secret*).
Names can be changed with the `SECRET_*` variables.

```bash
# Production
openssl rand -hex 32 | docker secret create whattheclue_production_postgres_password -
openssl rand -hex 32 | docker secret create whattheclue_production_session_secret -
printf '%s' "$ANTHROPIC_KEY"  | docker secret create whattheclue_production_anthropic_api_key -
printf '%s' "$SMTP_PASSWORD"  | docker secret create whattheclue_production_smtp_password -

# Staging (different values, different Anthropic key)
openssl rand -hex 32 | docker secret create whattheclue_staging_postgres_password -
openssl rand -hex 32 | docker secret create whattheclue_staging_session_secret -
printf '%s' "$STAGING_ANTHROPIC_KEY" | docker secret create whattheclue_staging_anthropic_api_key -
printf '%s' "$STAGING_SMTP_PASSWORD" | docker secret create whattheclue_staging_smtp_password -
```

- Swarm has no optional secrets. If you do not use email, create the
  `smtp_password` secret with any placeholder text; it is ignored while
  `SMTP_HOST` is empty. The same goes for the staging Anthropic key when staging
  runs with `AI_PROVIDER=mock`.
- Use a separate Anthropic API key (ideally a separate workspace) for staging so
  spend and rate limits are independent.
- The PostgreSQL password is only applied when the database volume is first
  initialised. To change it later, change it inside PostgreSQL as well
  (`ALTER ROLE … PASSWORD …`), then rotate the secret.
- Secrets are immutable. To rotate one, create a new secret under a new name,
  point the matching `SECRET_*` variable at it and update the stack.

### 1.4 The image

CI publishes `ghcr.io/<owner>/whattheclue` with immutable tags: `sha-<12 hex>`
for every commit on `main`, and `vX.Y.Z` for release tags. There is no `latest`.
If the registry is private, add it in Portainer under *Registries* so the nodes
can pull.

To build and push by hand instead:

```bash
make docker-push IMAGE=registry.example.com/whattheclue
```

---

## 2. Deploy staging through Portainer

1. *Stacks → Add stack*. Name: `whattheclue-staging`.
2. Build method: **Repository** (URL of this repository, compose path
   `deploy/stack.staging.yml`) or **Web editor** (paste the file).
3. Environment variables: *Load variables from .env file* with a copy of
   `deploy/staging.env.example`, then set at least:
   - `APP_IMAGE`, `APP_IMAGE_TAG`
   - `APP_PUBLIC_URL=https://staging.whattheclue.com`
   - `PROXY_NETWORK` and `TRUSTED_PROXIES` (from step 1.1)
4. *Deploy the stack*. The app waits for the database, applies migrations,
   loads the seed mysteries and becomes healthy in well under a minute.
5. Create the NPM proxy host (section 4) and an administrator (section 5).

Staging defaults: seed mysteries on, three days of archive, a five-day buffer,
a 2 USD daily AI budget. Set `AI_PROVIDER=mock` to run staging without spending
anything; guesses are then judged by a simple rule-based simulator, which is
useful for testing deployments but not for judging game quality.

## 3. Deploy production through Portainer

Same steps with `deploy/stack.production.yml`, the name `whattheclue`, and
`deploy/production.env.example`. Differences that matter:

- `AI_PROVIDER` is fixed to `anthropic`. The container refuses to start with
  the mock provider, without an API key, with a session secret shorter than 32
  characters, or without secure cookies.
- `SEED_MYSTERIES=false`. The seed mysteries are in the public repository, so
  their solutions are public; production should not use them. A fresh
  production database therefore has no mystery until the generator has produced
  one, which takes a few minutes after the first start. Until then the home
  page says that no mystery is available. To control the launch, start with
  `MYSTERY_AUTO_APPROVE=false`, review what was generated under
  *Admin → Mysteries*, approve, and check *Admin → Schedule*.
- Promote exactly the image tag that was tested on staging.

---

## 4. Nginx Proxy Manager

Create two proxy hosts (*Hosts → Proxy Hosts → Add Proxy Host*):

| Field | Production | Staging |
|---|---|---|
| Domain Names | `whattheclue.com` (and `www.whattheclue.com` if wanted) | `staging.whattheclue.com` |
| Scheme | `http` | `http` |
| Forward Hostname / IP | `whattheclue-app` | `whattheclue-staging-app` |
| Forward Port | `8080` | `8080` |
| Block Common Exploits | on | on |
| Websockets Support | not needed | not needed |
| SSL certificate | Request a new Let's Encrypt certificate | same |
| Force SSL | on | on |
| HTTP/2 Support | on | on |
| HSTS | optional (the app already sends HSTS) | optional |
| Access List | none | **recommended** (basic auth or an IP allow list) |

Notes:

- The scheme is `http` because TLS ends at NPM; traffic between NPM and the app
  stays on the overlay network.
- The forward hostname is the app's **alias on the proxy network**
  (`APP_NETWORK_ALIAS`). It resolves to the service's virtual IP, so NPM keeps
  working across rolling updates without a restart.
- An access list with basic auth on staging is compatible with the app: the
  app does not use the `Authorization` header.
- **Trusted proxies.** The app only believes `X-Forwarded-For` and
  `X-Forwarded-Proto` when the request comes from an address in
  `TRUSTED_PROXIES`. Set it to the subnet of the proxy network. If it is wrong,
  every player appears to come from NPM's address and the per-IP rate limits
  will throttle everybody together. NPM sets the forwarded headers by default.
- Long requests: a guess can take a few seconds while the model answers. NPM's
  default proxy timeouts (60 s) are sufficient.

Check from the NPM container that the name resolves and the app answers:

```bash
docker exec -it <npm-container> sh -c 'curl -s http://whattheclue-app:8080/readyz'
# {"status":"ready"}
```

---

## 5. Create the first administrator

There are no default credentials. Create an administrator inside the running
container; the password is read from standard input or `ADMIN_PASSWORD`, never
from the command line:

```bash
docker exec -it $(docker ps -q -f name=whattheclue_app) /whattheclue admin create \
  --username <name> --email <address>
# type the password (at least 10 characters) and press Enter
```

In Portainer: *Containers → the app container → Console*, command
`/whattheclue admin create --username <name> --email <address>`. The image has
no shell, so choose "Command" rather than `/bin/sh`.

Alternative for a first deployment: set `ADMIN_BOOTSTRAP_USERNAME`,
`ADMIN_BOOTSTRAP_EMAIL` and `ADMIN_BOOTSTRAP_PASSWORD_FILE` (a secret) on the
app service. The account is created at start-up if that username does not exist
yet. Remove the three variables afterwards.

An existing account can be promoted or demoted:

```bash
/whattheclue admin promote --username <name>
/whattheclue admin demote  --username <name>
```

---

## 6. Updating: rolling deployments

1. CI publishes a new tag (`sha-…` or `vX.Y.Z`).
2. In Portainer open the stack, change `APP_IMAGE_TAG`, choose
   *Update the stack*. (Or run the *Deploy* workflow in GitHub Actions, see
   below.)

What Swarm then does for the `app` service:

- starts **one new task first** (`order: start-first`) while the old one keeps
  serving;
- waits until the new task's health check (`/readyz`: database reachable,
  migrations applied) passes;
- switches the virtual IP to the new task and sends the old one `SIGTERM`; the
  old task stops accepting connections, finishes requests in flight for up to
  25 seconds (`stop_grace_period` is 40 s) and exits;
- watches the new task for 60 seconds (`monitor`). If it fails to start or
  becomes unhealthy, Swarm **rolls back automatically** to the previous image
  and configuration.

For a few seconds two app tasks run side by side. That is safe: scheduling and
generation are coordinated through PostgreSQL advisory locks and row locks, and
migrations take a lock too. Migrations must stay backward compatible with the
previous release for this overlap (add columns before using them; remove them
one release later).

The `db` service updates with `order: stop-first`, because two PostgreSQL
instances must never open the same data directory. Updating the database image
therefore means a short outage; schedule it.

**Configuration changes** (any variable or secret) are applied the same way:
change the value and update the stack. Environment variables are read once at
start-up, so nothing changes until the service is redeployed.

**Rollback by hand:** set `APP_IMAGE_TAG` back to the previous tag and update
the stack, or `docker service rollback <stack>_app`. Database migrations are
not rolled back automatically; see `docs/backup-restore.md`.

### Optional: deploy from GitHub Actions

Portainer can expose a webhook per stack (*Stack → Webhooks*, available for
stacks deployed from a Git repository). Store the URLs as repository secrets:

- `PORTAINER_STAGING_WEBHOOK_URL`
- `PORTAINER_PRODUCTION_WEBHOOK_URL`

Then:

- the **Deploy** workflow (*Actions → Deploy → Run workflow*) asks for an
  environment and an image tag, checks that the image exists and calls the
  webhook with `?APP_IMAGE_TAG=<tag>`. Production is only ever deployed this
  way, by a person; add required reviewers to the `production` environment in
  GitHub for a second pair of eyes.
- setting the repository variable `STAGING_AUTO_DEPLOY=true` makes every
  successful build on `main` call the staging webhook.

- the **Release main** workflow (*Actions → Release main → Run workflow*)
  does the whole thing in one step for a private registry: it builds the
  current tip of `main` (whichever branch is selected in the dialog), pushes
  `registry.jarno.cc/whattheclue:sha-<12 hex>` and calls the webhook of the
  chosen environment with `?APP_IMAGE=registry.jarno.cc/whattheclue&APP_IMAGE_TAG=<tag>`.
  It needs the secrets `RELEASE_REGISTRY_USERNAME` and
  `RELEASE_REGISTRY_PASSWORD` (separate from `REGISTRY_USERNAME` /
  `REGISTRY_PASSWORD`, so CI can keep publishing to its own registry), and
  it stops before building if a secret is missing. It does not run the
  tests; check that CI is green on `main` first. Add `registry.jarno.cc`
  under *Registries* in Portainer so the nodes can pull, and set
  `APP_IMAGE=registry.jarno.cc/whattheclue` in the stack so a manual stack
  update uses the same registry.

Whether Portainer applies variables passed in the webhook URL depends on its
edition and version. Check once on staging that the running tag changed
(`/version` shows the commit). If your Portainer ignores the parameter, change
`APP_IMAGE_TAG` in the stack editor instead; everything else stays the same.

---

## 7. Storage, node affinity and backups: the limits

- There is **one PostgreSQL instance and no replication. This setup does not
  provide database high availability.**
- The volume uses the `local` driver: the data lives on the labelled node's
  disk. If that node is down, the database (and so the game) is down until the
  node returns. Swarm will not move the database, because no other node
  satisfies the constraint, and that is intentional: on another node it would
  start with an empty volume.
- Moving the database to another node means: stop the stack, restore a backup
  on the new node (or copy the volume), move the label, start the stack.
- A volume plugin with shared storage (NFS, Ceph, a cloud volume) can be used
  by pre-creating the volume and setting `DB_VOLUME_NAME`; PostgreSQL on NFS
  needs care and is not tested here.
- The app is stateless. It can run on any node and is rescheduled freely.
- Backups are not automatic. Schedule `pg_dump` as described in
  `docs/backup-restore.md` and copy the dumps off the node.
- Rate-limit counters are kept in the app's memory. With exactly one replica
  this is correct; do not scale the app service beyond one replica.

---

## 8. Health checks and logs

| Endpoint | Meaning | Used by |
|---|---|---|
| `/healthz` | the process is running | manual checks |
| `/readyz` | database reachable and migrations applied | container health check, rolling updates |
| `/version` | version, commit and build time | verifying a deployment |

Logs are JSON on standard output (`docker service logs <stack>_app`, or
Portainer's log viewer), rotated by the `json-file` driver at 5 × 10 MB.

---

## 9. What was verified, and what was not

Verified on a single-node Swarm (Docker 29) with the image built from this
repository:

- both stack files render and deploy; both stacks run side by side with
  separate networks, volumes, secrets and aliases;
- no host ports are published; the database is not reachable from the proxy
  network; the app answers a container on the proxy network and reports
  `ready` (its alias resolved there too);
- the container runs as a non-root user and reports `healthy`;
- a new tag rolls out start-first (the new task became healthy before the old
  one received `SIGTERM` and logged a clean shutdown);
- an update that cannot start rolls back automatically and the old task keeps
  serving throughout;
- `admin create` works inside the container;
- production refuses to start with the mock provider.

Not verified here, because the test environment had no Nginx Proxy Manager, no
Portainer and no kernel IPVS module (Swarm's virtual IPs did not route there,
so the app was reached through its task address instead of the alias):

- the Portainer UI steps and stack webhooks;
- NPM proxy hosts, Let's Encrypt and Force SSL;
- routing through the service's virtual IP during a rolling update;
- a multi-node Swarm.

Check these once on staging before the first production deployment.
