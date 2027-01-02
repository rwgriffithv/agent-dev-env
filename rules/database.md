# Database Standards

Baseline rules for schema design, naming, and data access. Sections §1-§10 apply
to SQLite and generalize to server databases; §11 defines PostgreSQL for shared
deployed services and supersedes SQLite defaults there.

A good schema is explicitly typed and constrained, consistently named, designed
for the current data shape, accessed through one mapping layer, and backed up
consistently. Keep it boring and explicit: prefer the simplest design a future
maintainer can read in five minutes. Clever schemas are harder to change, back
up, and reason about than clever application code.

---

# 1. Naming

Use `snake_case` for every database identifier. No camelCase, no PascalCase, no spaces.

| Object | Convention | Example |
|---|---|---|
| Table | plural noun | `users`, `media_variants` |
| Column | singular noun | `created_at`, `original_name` |
| Primary key | `id` | `id` |
| Foreign key | `<referenced_table_singular>_id` | `user_id` |
| Timestamp | `<event>_at` | `created_at`, `deleted_at` |
| Boolean | `is_*` / `has_*` | `is_active`, `has_access` |
| Index | `idx_<table>_<columns>` | `idx_media_created` |
| Unique constraint | `uq_<table>_<columns>` | `uq_users_email` |
| Foreign key constraint | `fk_<table>_<referenced>` | `fk_media_variants_media` |

Avoid reserved words (`order`, `user`, `group`) as identifiers. Prefer full words over
abbreviations.

---

# 2. The Boundary Rule

The database is `snake_case`. Application types are `camelCase` (TypeScript) or the language's
idiom.

**Map rows to domain objects in exactly one place** (the data-access layer). Never leak raw driver
rows into handlers or UI, and never rename columns ad hoc at call sites.

- Define an explicit row type matching the query result.
- Define an explicit domain type matching the API.
- Convert between them in one function per entity.

If a field is `original_name` in SQL, it is `originalName` in the domain type, and the mapping lives
in the repository module. Do not mix the two shapes anywhere else.

---

# 3. Schema Design

- Declare `NOT NULL`, defaults, and `CHECK` constraints explicitly. Let the database enforce
  invariants it can enforce.
- Use foreign keys with deliberate `ON DELETE` behavior (`RESTRICT` by default; `CASCADE` only for
  owned child rows).
- Use `INTEGER PRIMARY KEY` (or a text key) intentionally; document natural vs surrogate keys.
- For SQLite, use `STRICT` tables where supported, and store one logical type per column.
- Store timestamps consistently: UTC ISO-8601 text or integer epoch. Pick one per project.
- For SQLite, store booleans as `INTEGER 0/1`. Store money as integer minor units, never floats.
- Do not hide core, queryable fields in a JSON blob. JSON is for genuinely schema-less extras.
- Normalize first. Denormalize only with a measured reason.

---

# 4. Schema Changes

Schema changes are normal, encouraged improvements when they make the model
more principled and consistent; apply `migration.md` to every change.
In this rule:

- Never add or run migration, auto-upgrade, schema-version, or compatibility
  logic in application code or scripts.
- Every schema is reproducible from an empty database. `CREATE TABLE IF NOT EXISTS`
  initializes the current schema; it is not a migration strategy.
- Do not keep old columns, fields, dual reads/writes, legacy-schema handling, or
  compatibility shims in the application.
- Update schema, queries, mappings, tests, and documentation to the current
  shape in the same change.

---

# 5. Queries and Access

- **Parameterized queries only.** Never interpolate values into SQL. Allow-list dynamic identifiers
  (table/column names) when they cannot be parameters.
- Reuse prepared statements in hot paths.
- Select only the columns you use; avoid `SELECT *` outside the row-mapping layer.
- Always bound list queries (`LIMIT`, pagination, time windows).
- Use a transaction for multi-step writes. Keep transactions short and free of network I/O.
- In SQLite, use `BEGIN IMMEDIATE` for read-then-write flows to take the write lock up front.
- Batch inserts inside a single transaction.
- Measure slow queries with `EXPLAIN QUERY PLAN`; add indexes for real filters and sort orders, not
  speculative ones.

---

# 6. SQLite Pragmas

Apply on every connection (they are per-connection unless noted):

```sql
PRAGMA journal_mode = WAL;      -- persistent, set once per database
PRAGMA synchronous = NORMAL;    -- safe with WAL
PRAGMA foreign_keys = ON;       -- off by default; must be set per connection
PRAGMA busy_timeout = 5000;     -- wait for locks instead of failing immediately
```

- Keep a small number of long-lived connections; SQLite has one writer at a time.
- Close connections on shutdown.
- Do not put a SQLite file on a network filesystem.

---

# 7. Backups and Integrity

PostgreSQL backups and restore drills follow §11. For SQLite:

- Never copy a live SQLite file with `cp`. Use `sqlite3 .backup` or `VACUUM INTO`.
- If file copy is unavoidable, include `-wal` and `-shm` and accept the risk.
- Back up every database in the deployment, not just the primary one.
- Backups cover the current shape for same-shape disaster recovery only; never use
  restore as a migration or rollback path (`migration.md`).
- Run `PRAGMA integrity_check` after restore.
- Test restores of current-shape backups; an untested backup is a guess.

---

# 8. Initialization

Services own initialization of their own data; deployment tooling provisions
only empty directories and, for PostgreSQL, empty logical databases and roles
under §11; it never writes schemas or content. Service code is the only thing
allowed to initialize its own database, and only at initialization: the
application owns its structure and must self-initialize when the database is
missing or empty. The schema/settings bootstrap pattern is:

- **Provision (tooling):** bootstrap/deployment tooling creates empty,
  correctly-owned data directories and secret files; for PostgreSQL it also
  provisions empty logical databases and login roles under §11. It never
  creates or writes database files, schemas, or content - schema knowledge
  belongs to the service.
- **Self-initialize (service startup):** on startup the service creates the
  current schema (`CREATE TABLE IF NOT EXISTS` is bootstrap, not a migration
  strategy - see §4). Default settings rows are seeded per missing key from
  the environment; once a row exists, the database is authoritative and env
  changes never rewrite it.
- **Empty is valid:** a fresh, empty data directory must be a functioning
  state (health checks pass, first account creatable). Schema changes follow §4
  and `migration.md`; never add startup upgrade logic.

Initial accounts, reference content, one-shot seed jobs, and their credential
and failure rules follow `seeding.md`. Keep this section limited to
the schema/settings bootstrap so there is one seeding standard, not two.

Whether a value belongs in the environment or the settings store is a
configuration-layer decision governed by `config.md`; this section
owns only the initialization mechanics.

---

# 9. Security and Privacy

- No secrets, tokens, or passwords in plaintext columns; hash credentials with a purpose-built
  function.
- Apply least privilege: the application user gets only the operations it needs.
- Treat stored user content as untrusted on read as well as write.
- Log identifiers, not sensitive row contents.

---

# 10. Testing

- Give each test its own temporary database (or `:memory:` where the driver supports sharing).
- Run the real schema bootstrap in tests, not a hand-written subset.
- Test constraint behavior (duplicates, foreign keys, cascades), not only happy paths.
- Clean up temporary files.

---

# 11. PostgreSQL

PostgreSQL is required for networked or shared deployed services, multi-replica
coordination, concurrent writers, and HA, backup, or point-in-time recovery
needs. SQLite remains appropriate only for single-process, local, embedded
tooling and other genuinely non-deployed cases; keep it out of deployed shared
services. Services use one PostgreSQL implementation without dialect
abstractions, dual DSN parsing, runtime driver flags, or SQLite fallbacks.

## 11.1 Provisioning and Schema

- The PostgreSQL provisioning allowlist is roles and empty logical databases
  only: one dedicated least-privilege login role per service database. It never
  creates schemas, tables, settings rows, or content, and no service uses the
  cluster superuser for runtime traffic.
- Services own current-shape schema SQL executed on startup under a per-service
  PostgreSQL advisory lock; initialization and first-boot seed gates share that
  atomic lock and budget. `CREATE TABLE/INDEX IF NOT EXISTS` initializes the
  current shape only, never a migration or legacy-shape detector.
- No migration framework, schema-version table, dual engine, or `*_DB_PATH`
  alias exists. Breaking schema changes use an explicit operator reset and
  recreate path (`migration.md`).

## 11.2 Types and Dialect

- Use `timestamptz` for timestamps, `boolean` for flags, `bigint GENERATED BY
  DEFAULT AS IDENTITY` for integer surrogate keys, `jsonb` for JSON, and text
  for opaque IDs. Map stored values to unchanged wire formats in the one
  mapping layer.
- Replace SQLite-only constructs with PostgreSQL equivalents: `lower(...)`
  unique indexes for case-insensitive uniqueness, standard `CHECK`, foreign-key,
  and unique/partial-index constraints, `ON CONFLICT`, `RETURNING` instead of
  last-insert ID, `octet_length`, `chr`, `strpos`, regex checks, and explicit
  casts. Avoid extension dependencies unless provisioned by the deployment.
- Evaluate expiries, lease windows, rate-limit windows, retention cutoffs, stale
  thresholds, and lifecycle timestamps with database `now()` or
  `clock_timestamp()` inside the statement, never caller or pod clocks. Tests
  with a skewed application clock must prove database time controls decisions.

## 11.3 Transactions, Locks, and Timeouts

- Assume concurrent writers. Use explicit `SELECT ... FOR UPDATE`, atomic
  conditional `UPDATE ... WHERE`, `INSERT ... ON CONFLICT`, unique
  constraints, `SKIP LOCKED` claims, and advisory locks for every read-then-write
  or check-then-insert path; never depend on single-writer serialization.
- Keep pool connections bounded and separate lock-reserve connections from the
  query pool. Session advisory locks use validated lock connections, unlock in
  every exit path, close on cancellation or unlock error, and pair with durable
  leases or fencing tokens so paused processes cannot hold critical sections.
- Bound lock waits and statements: `lock_timeout`, `statement_timeout`,
  `idle_in_transaction_session_timeout`, and TCP keepalives. Define one global
  row-lock order in service code, keep transactions short, and fail closed with
  bounded retry only inside a request or startup deadline.

## 11.4 Live Settings and Cache Invalidation

Live settings live in the owning service's database. A settings write bumps its
version metadata and emits `pg_notify` inside the same transaction. Each
service replica keeps an immutable local request-path snapshot and exactly one
dedicated `LISTEN/NOTIFY` listener connection outside query and lock pools:

- Signal only; fetch state through a repeatable-read snapshot of version and
  content digest. Run a no-lost-wakeup loop: subscribe before fetching and
  recheck after, so a notification between snapshot and listen cannot vanish.
- Deduplicate reloads by content digest, not version alone; failover or restore
  can reuse a version number with different content. Reload unconditionally
  after reconnect or listener failure and fall back to a bounded periodic
  resync (60 s or less, with jitter) when notifications are absent.
- Security, credential, entitlement, and rate-limiter checks read fresh
  authoritative rows or ceilings; never serve authorization decisions from a
  stale settings snapshot. Writes recheck under row lock and return protection
  responses per `resource-protection.md`.
- Reject per-request settings queries (latency and database load), version-only
  deduplication (unsafe after failover or restore), and high-rate polling
  (load without timely invalidation). Transactional notifications keep one
  durable owner, one listener per replica, and immediate invalidation.

## 11.5 Online Backups, Restore, and Drills

- Back up online without stopping or quiescing writers: fleet PostgreSQL uses
  `pgBackRest` base backups plus continuous WAL archiving for PITR; single-host
  deployments use online `pg_dump` with reconciliation for per-database
  snapshots. Exclude temporary scratch and test data, and never copy a live
  cluster data directory with file copy tools. Writer-stop backups and
  snapshot-only schemes are rejected when availability or PITR is required.
- Deployment configuration owns `BACKUP_PERIOD` (positive `Nh`/`Nd` duration,
  default `24h`; `off` disables scheduling), `BACKUP_RETENTION_DAYS` (default
  `7`), and `BACKUP_MAX_BYTES`; `BACKUP_RETENTION_COUNT` does not exist. The
  backup script or timer is the single schedule and retention owner.
- Keep multiple complete restore points; never overwrite or prune down to a
  single latest backup. Retain WAL for the newest successful base and PITR
  range; prune only after a successful backup, oldest eligible first,
  protecting the newest complete restorable set and referenced catalog
  entries; refuse a space quota that would remove it. Single-latest overwrite
  is rejected because one corrupt backup must not destroy every recovery point.
- Restore is same-shape current-shape disaster recovery only, never a schema
  migration or automatic upgrade path. Verify manifest, checksums, release
  pairing, and current shape before serving; reconcile database state with
  media, keys, and cross-service references, and require operator sign-off for
  non-empty reports. Test restore and PITR drills regularly.
- Auth signing keys are the only archive encrypted with `age`; restore treats
  the auth database and matching key archive as a required pair. Database and
  media backups rely on restrictive host permissions, export allowlists, and
  mandatory encrypted off-cluster copies. Encrypting every archive is rejected:
  it would require the offline identity for every restore and complicate
  automation without removing encrypted off-cluster copies. Container registry
  data is never part of deployment backups; image digests are recorded as
  release metadata and release pairing is verified before restore.

## 11.6 Testing

- Test against real PostgreSQL with the real schema bootstrap, constraint
  behavior, concurrent writers, row locks, advisory locks, fencing, and
  transactional notification invalidation.
- Run each store with a skewed application clock and assert database time
  controls expiry, admission, and rate-limit decisions; test reconnect, full
  reload, digest dedupe, and fallback resync.
- Test restore drills with manifest, checksum, pairing, reconciliation, and
  retention-floor assertions. Run schema initialization against an empty
  database in tests and clean up test databases or schemas.
