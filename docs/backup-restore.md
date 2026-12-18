# Backups, restore and data retention

All state is in PostgreSQL. The application container holds nothing that
needs backing up; the image and the stack files can always be recreated from
the repository and the registry. Passwords and keys are stack variables in
Portainer; keep a copy somewhere safe separately (a password manager), because
they are in neither the repository nor the database dump.

## What to back up

| What | Where | How |
|---|---|---|
| Database | volume `whattheclue_production_db` on the labelled node | `pg_dump`, daily |
| Passwords and keys | Portainer stack variables | keep the values in a password manager |
| Other stack variables | Portainer stack | export or copy the variable list after each change |

The database contains email addresses, password hashes, session token hashes
and the solutions of unreleased mysteries. Treat dumps as confidential:
encrypt them and restrict access.

## Backing up

One-off, from a manager or the database node:

```bash
DB=$(docker ps -q -f name=whattheclue_db)
docker exec "$DB" pg_dump -U whattheclue -d whattheclue -Fc > whattheclue-$(date +%F).dump
```

For staging use `-f name=whattheclue-staging_db` and the user and database
`whattheclue_staging`. Adjust the names if you changed them.

A daily job on the database node (cron), keeping 14 days locally:

```bash
#!/bin/sh
# /usr/local/bin/whattheclue-backup
set -eu
DIR=/var/backups/whattheclue
mkdir -p "$DIR"
DB=$(docker ps -q -f name=whattheclue_db)
[ -n "$DB" ] || { echo "database container not found" >&2; exit 1; }
OUT="$DIR/whattheclue-$(date +%F-%H%M).dump"
docker exec "$DB" pg_dump -U whattheclue -d whattheclue -Fc > "$OUT.tmp"
mv "$OUT.tmp" "$OUT"
find "$DIR" -name 'whattheclue-*.dump' -mtime +14 -delete
```

```
# /etc/cron.d/whattheclue-backup
15 3 * * * root /usr/local/bin/whattheclue-backup
```

Copy the dumps to another machine or object storage (rclone, restic, borg).
A backup that stays on the node that holds the database does not protect
against losing that node. `pg_dump` takes a consistent snapshot while the game
keeps running.

Point-in-time recovery (WAL archiving) is not configured. With a daily dump,
up to a day of play can be lost in a disaster. If that is too much, run the
job more often or use a managed PostgreSQL and set `DATABASE_URL` to it.

## Restoring

Into the existing, running database (replaces its contents):

```bash
# 1. Stop the app so nothing writes during the restore
docker service scale whattheclue_app=0

# 2. Restore
DB=$(docker ps -q -f name=whattheclue_db)
docker exec -i "$DB" pg_restore -U whattheclue -d whattheclue \
  --clean --if-exists --no-owner --single-transaction < whattheclue-2026-01-01.dump

# 3. Start the app again; it applies any newer migrations at start-up
docker service scale whattheclue_app=1
```

Onto a new node or an empty volume: deploy the stack (the database starts
empty), scale the app to 0 before it has served traffic, restore as above,
scale back to 1.

After a restore:

- Players who registered or played after the backup lose that progress.
- Sessions created after the backup no longer exist; those players are simply
  guests again and can log in.
- Daily numbering and schedules are whatever the backup contained. Check
  *Admin → Schedule*: if the backup is older than the buffer, some past dates
  may have no mystery and today's may be missing. The scheduler assigns
  approved mysteries to today and the coming days automatically within a
  minute; it never invents assignments for past dates.
- Restore a dump with an image at least as new as the one that made it. An
  older image does start on a newer schema (that is what makes a one-step
  image rollback possible) and logs a warning about it, but it is only
  guaranteed to work one release back.

### Test the restore

A backup is only known to work once it has been restored. Do this
periodically on staging or locally:

```bash
createdb wtc_restore_test
pg_restore -d wtc_restore_test --no-owner whattheclue-2026-01-01.dump
DATABASE_URL=postgres://…/wtc_restore_test AI_PROVIDER=mock ./bin/whattheclue migrate status
```

This procedure was exercised during development against a local PostgreSQL
16 database: play a guess, `pg_dump -Fc`, `pg_restore` into a new database,
drop the original, start the server on the restored copy. The player's
session, the attempt and the guess count were intact (see `docs/testing.md`).

## Migrations and rollbacks

- Migrations run forward automatically at start-up. They are written to be
  compatible with the previous release, so rolling back the **image** by one
  version is safe without touching the database.
- There are no automatic down migrations. To undo a schema change, restore
  the backup taken before the upgrade. Take a dump before deploying a release
  whose notes mention a migration.

## Data retention

| Data | Kept for | Removed by |
|---|---|---|
| Guest players with no activity | `GUEST_RETENTION_DAYS` (default 400) after last activity | hourly housekeeping |
| Sessions | `SESSION_DURATION` (default 400 days), extended while in use | hourly housekeeping after expiry |
| Password-reset and verification tokens | 1 hour / 48 hours validity; rows removed after expiry or use | hourly housekeeping |
| Accounts, their attempts, guesses, statistics | until the account is deleted | the player, under *Account → Delete account* |
| Guess texts | with the attempt they belong to | deleted with the player or account |
| Stored referee verdicts | with the mystery; keyed by a hash of the guess, not linked to a player | deleted with the mystery |
| AI usage records | 13 months | hourly housekeeping |
| Admin audit log | not removed automatically | manual |
| Application logs | 5 × 10 MB per container (json-file rotation) | Docker |
| Backups | your policy (the example keeps 14 days) | your job |

Personal data held: for guests, nothing but a random session and their play
history; an optional leaderboard name. For accounts: username, email address,
password hash. IP addresses are not stored; a keyed hash of the IP appears in
request logs and on the player row (for the new-session limit). There are no third-party
trackers, analytics or advertising cookies.

Deleting an account removes the user, the player, sessions, attempts, guesses
and leaderboard entries immediately. Backups made before the deletion still
contain the data until they expire.
