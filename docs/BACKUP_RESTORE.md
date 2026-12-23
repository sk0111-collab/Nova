# Backup and Restore Runbook (P13-T5)

This runbook covers Nova's production data stores. It is written for the managed
infrastructure described by `deploy/terraform` and the Kubernetes deployment in
`deploy/k8s`.

## Scope and RPO/RTO targets

| Data                                                                            | Source of truth                                     | Backup method                                                          | Target RPO                                   | Target RTO                            |
| ------------------------------------------------------------------------------- | --------------------------------------------------- | ---------------------------------------------------------------------- | -------------------------------------------- | ------------------------------------- |
| PostgreSQL (`users`, messages metadata, social graph, moderation, outbox, etc.) | RDS Postgres 16 (`aws_db_instance.postgres`)        | Automated RDS snapshots + PITR; logical `pg_dump` before risky changes | <= 5 minutes (PITR) / <= 24h (snapshot-only) | <= 60 minutes                         |
| Redis (rate limits, WS tickets/presence, ephemeral caches)                      | ElastiCache Redis 7.1                               | Daily snapshots; treated as disposable                                 | 24h (best effort)                            | 30 minutes; acceptable to start empty |
| Private uploads (attachments)                                                   | S3 `NOVA_S3_PRIVATE_BUCKET`                         | S3 versioning + bucket encryption; cross-region replication optional   | near-zero for object versions                | 60 minutes                            |
| Public media (avatars/banners)                                                  | S3 `NOVA_S3_PUBLIC_BUCKET`                          | S3 versioning + bucket encryption                                      | near-zero for object versions                | 60 minutes                            |
| Secrets/config                                                                  | Secret manager / Kubernetes Secret (`nova-secrets`) | Manager-native versioning; never in git                                | 0 (versioned)                                | 30 minutes                            |
| Metrics/logs/traces                                                             | Prometheus/Grafana/OTel backend                     | Backend retention policy                                               | N/A (operational)                            | N/A                                   |

PostgreSQL is the only store that requires a tested point-in-time/logical restore
for application correctness. Redis can be rebuilt; S3 restore is object-version
or replica based.

## Preconditions

- Access to the target AWS account, RDS instance, ElastiCache replication group,
  and S3 buckets created by `deploy/terraform`.
- `kubectl` access to the `nova` namespace.
- A PostgreSQL client (`psql`, `pg_dump`) matching major version 16.
- The exact API image/tag being restored (migrations are embedded in the API
  image and also runnable via `cmd/migrate`).
- `NOVA_DB_URL` for the target environment (never paste it into tickets/logs).

For local/operator drills, the compose Postgres is `postgres://nova:nova_dev@localhost:5432/nova?sslmode=disable`
from `.env.example` / `deploy/docker-compose.yml`.

## Backup procedures

### PostgreSQL (managed / production)

RDS is provisioned by `deploy/terraform/main.tf` with:

- `backup_retention_period = 7` (configurable)
- `deletion_protection = true`
- encrypted storage
- automated backups/PITR window

Manual snapshot before a risky migration or release:

```sh
aws rds create-db-snapshot \
  --db-instance-identifier nova-postgres \
  --db-snapshot-identifier nova-postgres-manual-$(date +%Y%m%d-%H%M%S)
```

Logical backup (portable, used for drills and forensic exports):

```sh
pg_dump "$NOVA_DB_URL" \
  --format=plain \
  --no-owner \
  --no-privileges \
  --file "nova-$(date +%Y%m%d-%H%M%S).sql"
```

For large databases prefer `--format=custom` and `pg_restore --jobs`. The plain
format is acceptable for drills and small restores and is easy to inspect.

### PostgreSQL (local/dev)

```powershell
docker exec nova-postgres-1 pg_dump -U nova -d nova --format=plain --no-owner --no-privileges > nova-backup.sql
```

### Redis

Redis data is ephemeral (rate-limit counters, WS tickets/presence, short-lived
state). Rely on ElastiCache automatic snapshots. For a manual snapshot:

```sh
aws elasticache create-snapshot \
  --replication-group-id nova-redis \
  --snapshot-name nova-redis-manual-$(date +%Y%m%d-%H%M%S)
```

Restore is normally "start empty". Only restore a snapshot when reproducing a
stateful incident and after confirming the impact of stale counters/tickets.

### S3 object storage

Both buckets are versioned and encrypted (`deploy/terraform/main.tf`). Do not
disable versioning. Restore an object by selecting a previous version:

```sh
aws s3api list-object-versions --bucket "$NOVA_S3_PRIVATE_BUCKET" --prefix <key>
aws s3api copy-object --bucket "$NOVA_S3_PRIVATE_BUCKET" \
  --copy-source "$NOVA_S3_PRIVATE_BUCKET/<key>?versionId=<version>" \
  --key <key>
```

For accidental bucket-level damage, use replication/failover procedures owned by
infrastructure operations; document the chosen target in the environment's ops
notes.

## Restore procedures

### 1. Declare incident / maintenance window

- Follow `docs/INCIDENT_RESPONSE.md`.
- Announce write freeze for Postgres restores. Scale API/worker to 0 or enable
  maintenance mode to prevent split-brain writes:

```sh
kubectl -n nova scale deployment/nova-api --replicas=0
kubectl -n nova scale deployment/nova-worker --replicas=0
```

### 2. Restore PostgreSQL

**RDS snapshot restore (preferred for production):**

```sh
aws rds restore-db-instance-from-db-snapshot \
  --db-instance-identifier nova-postgres-restored \
  --db-snapshot-identifier <snapshot-id> \
  --db-subnet-group-name nova-postgres \
  --vpc-security-group-ids <sg-id>
```

Then point `NOVA_DB_URL` in `nova-secrets` at the restored endpoint, run the
migration job if schema version differs, and roll the API/worker.

**Logical restore (drill / portable):**

```sh
createdb -h <host> -U <user> -T template0 nova_restore
psql -h <host> -U <user> -d nova_restore -v ON_ERROR_STOP=1 -f nova-YYYYMMDD-HHMMSS.sql
```

Do not restore into a live database. Restore into a fresh database, verify, then
switch the application connection string.

### 3. Verify restored data

Run all checks before reopening traffic:

```sql
SELECT version, dirty FROM schema_migrations;
SELECT count(*) AS users FROM users;
SELECT count(*) AS conversations FROM conversations;
SELECT count(*) AS messages FROM messages;
SELECT count(*) AS outbox_pending FROM outbox WHERE delivered_at IS NULL;
```

Application checks:

```sh
curl -fsS https://api.nova.example/healthz
curl -fsS https://api.nova.example/readyz
kubectl -n nova logs deploy/nova-api --tail=100
```

Confirm:

- migration version matches the deployed API image;
- `dirty` is false;
- critical row counts are plausible for the restore point;
- `/readyz` returns 200;
- login, feed read, and one DM send/receive succeed (staging smoke).

### 4. Reconcile / reopen

- If schema is behind the deployed image, run migrations (`migrate up`) before
  scaling API.
- If schema is ahead of the image, roll image forward; do not force schema down
  in production without an incident-specific plan.
- Scale services back up:

```sh
kubectl -n nova scale deployment/nova-api --replicas=2
kubectl -n nova scale deployment/nova-worker --replicas=1
```

- Monitor `nova_http_errors_total`, `nova_http_request_duration_seconds`,
  `nova_outbox_pending`, and logs for 30 minutes.

## Migration safety

- Migrations are append-only and run by `apps/api/cmd/migrate` / `make migrate-up`.
- Take a snapshot/logical dump before every production migration.
- For a failed migration, capture `SELECT version, dirty FROM schema_migrations;`
  and the migration output. Use `migrate force <version>` only after reading the
  migration SQL and confirming whether it partially applied.
- Never edit an applied migration file; add a new migration.

## Restore drill log

### 2026-12-16 local logical restore drill (operator workstation)

**Purpose:** prove a logical Postgres backup can be restored into a fresh
database and that application data is readable after restore.

**Environment:**

- Host: Windows workstation, Docker Desktop / Docker Compose v5.7.0
- Postgres image: `postgres:16` (`nova-postgres-1`, healthy)
- Source DB: `nova` (compose default)
- Restore target: `nova_restore_drill` (fresh database)

**Steps and evidence:**

1. Confirmed source migration state:
   - `docker exec nova-postgres-1 psql -U nova -d nova -tAc "SELECT version, dirty FROM schema_migrations;"`
   - Result: `7|f`
2. Created a drill marker row:
   - `CREATE TABLE IF NOT EXISTS p13t5_restore_drill (id integer primary key, note text not null, created_at timestamptz not null default now());`
   - `INSERT INTO p13t5_restore_drill (id, note) VALUES (1, 'restore-drill-marker') ON CONFLICT (id) DO UPDATE SET note = EXCLUDED.note;`
   - Readback: `1|restore-drill-marker`
3. Took a logical backup:
   - `docker exec nova-postgres-1 pg_dump -U nova -d nova --format=plain --no-owner --no-privileges > C:\Users\user\AppData\Local\Temp\opencode\nova-restore-drill-20261216-210954\nova-20261216-210954.sql`
   - Exit code: `0`
   - Dump size: `78,697,146` bytes
4. Created a fresh restore target:
   - `DROP DATABASE IF EXISTS nova_restore_drill;` (did not exist)
   - `CREATE DATABASE nova_restore_drill OWNER nova;`
   - Exit codes: `0`, `0`
5. Restored with `ON_ERROR_STOP=1`:
   - `Get-Content ...\nova-20261216-210954.sql -Raw | docker exec -i nova-postgres-1 psql -U nova -d nova_restore_drill -v ON_ERROR_STOP=1 -q`
   - Exit code: `0`
6. Verified restored data:
   - `SELECT to_regclass('public.schema_migrations') IS NOT NULL;` => `t`
   - marker readback: `SELECT id,note FROM p13t5_restore_drill ORDER BY id;` => `1|restore-drill-marker`
   - `SELECT count(*) FROM users;` => `0` (local dev DB had no users at drill time)
   - restore completed without SQL errors (`ON_ERROR_STOP=1`).

**Result:** PASS (logical backup restored into a fresh database; marker row and
schema objects present after restore).

**Limitations / follow-ups:**

- This was a local logical drill on compose Postgres, not a managed RDS snapshot
  PITR drill. Run an RDS snapshot/PITR drill in staging before production launch.
- The drill did not switch application traffic; production cutover requires the
  maintenance window and smoke checks in sections above.
- Re-run the drill after any migration that changes backup/restore-sensitive
  objects (large tables, extensions, enums, custom types).
