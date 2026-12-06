# Database Standards

Baseline rules for schema design, naming, and data access. They apply to SQLite by default and generalize to server databases.

Keep the schema boring and explicit. Clever schemas are harder to migrate, back up, and reason about than clever application code.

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

Avoid reserved words (`order`, `user`, `group`) as identifiers. Prefer full words over abbreviations.

---

# 2. The Boundary Rule

The database is `snake_case`. Application types are `camelCase` (TypeScript) or the language's idiom.

**Map rows to domain objects in exactly one place** (the data-access layer). Never leak raw driver rows into handlers or UI, and never rename columns ad hoc at call sites.

- Define an explicit row type matching the query result.
- Define an explicit domain type matching the API.
- Convert between them in one function per entity.

If a field is `original_name` in SQL, it is `originalName` in the domain type, and the mapping lives in the repository module. Do not mix the two shapes anywhere else.

---

# 3. Schema Design

- Declare `NOT NULL`, defaults, and `CHECK` constraints explicitly. Let the database enforce invariants it can enforce.
- Use foreign keys with deliberate `ON DELETE` behavior (`RESTRICT` by default; `CASCADE` only for owned child rows).
- Use `INTEGER PRIMARY KEY` (or a text key) intentionally; document natural vs surrogate keys.
- Use SQLite `STRICT` tables where supported, and store one logical type per column.
- Store timestamps consistently: UTC ISO-8601 text or integer epoch. Pick one per project.
- Store booleans as `INTEGER 0/1`. Store money as integer minor units, never floats.
- Do not hide core, queryable fields in a JSON blob. JSON is for genuinely schema-less extras.
- Normalize first. Denormalize only with a measured reason.

---

# 4. Migrations

Migration is temporary tooling outside the application lifecycle; see `migration-standards.md`. In short:

- Never run migrations from the application, bootstrap/deploy scripts, or containers.
- Version schema changes; every change is reproducible from an empty database.
- Prefer forward-only migrations with a recorded version/table.
- `CREATE TABLE IF NOT EXISTS` is acceptable for bootstrap; it is not a migration strategy.
- Test migrations against a copy of production-shaped data.
- Destructive changes (drop/rename) require a backup and a rollback plan.
- Never edit a migration that has already run in an environment.
- Do not keep compatibility shims or legacy-schema handling in the application.

---

# 5. Queries and Access

- **Parameterized queries only.** Never interpolate values into SQL. Allow-list dynamic identifiers (table/column names) when they cannot be parameters.
- Reuse prepared statements in hot paths.
- Select only the columns you use; avoid `SELECT *` outside the row-mapping layer.
- Always bound list queries (`LIMIT`, pagination, time windows).
- Use a transaction for multi-step writes. Keep transactions short and free of network I/O.
- In SQLite, use `BEGIN IMMEDIATE` for read-then-write flows to take the write lock up front.
- Batch inserts inside a single transaction.
- Measure slow queries with `EXPLAIN QUERY PLAN`; add indexes for real filters and sort orders, not speculative ones.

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

- Never copy a live SQLite file with `cp`. Use `sqlite3 .backup` or `VACUUM INTO`.
- If file copy is unavoidable, include `-wal` and `-shm` and accept the risk.
- Back up every database in the deployment, not just the primary one.
- Run `PRAGMA integrity_check` after restore.
- Test restores; an untested backup is a guess.

---

# 8. Initialization

Services own initialization of their own data; deployment tooling provisions
empty directories only and never writes database content. Service code is the
only thing allowed to seed its own database, and only at initialization: the
application owns its structure and must never operate on a missing or empty
database. Every service follows the same pattern:

- **Provision (tooling):** bootstrap/deployment tooling creates empty,
  correctly-owned data directories and secret files. It never creates or
  writes database files - schema knowledge belongs to the service.
- **Self-initialize (service startup):** on startup the service creates the
  current schema (`CREATE TABLE IF NOT EXISTS` is bootstrap, not a migration
  strategy - see §4). Default settings rows are seeded per missing key from
  the environment; once a row exists, the database is authoritative and env
  changes never rewrite it.
- **Seed accounts only when absent:** initial content (e.g. a first admin
  account from env credentials) is created only when no accounts exist yet.
  Existing data is respected untouched: no updates, no re-creation, no
  "repair" writes. Credentials for seeded accounts come from the environment;
  never bake secret defaults into production code paths (dev-only defaults
  belong in clearly dev-scoped tooling, never in the service).
- **Validate through the service's own rules:** startup seeding uses the same
  validation as runtime writes (password policy, uniqueness, audit events
  where applicable). Direct database manipulation is offline operator
  tooling only, with no service guarantees.
- **Enforced deployment configuration is not seeding:** a named account
  explicitly configured by the deployment environment (e.g. the admin from
  `ADMIN_USERNAME`/`ADMIN_PASSWORD`) may be enforced on every startup -
  role and password - because the operator owns those values. Make the
  reset idempotent so a matching password changes nothing, document the
  override, and keep it to named accounts; other existing accounts stay
  untouched.
- **Failures are explicit:** retry only transient dependency failures (e.g. a
  sibling service not yet ready); surface validation/auth rejections
  immediately with an actionable log line. Seeding failure must not silently
  manufacture accounts, and success/skip/failure outcomes should be
  distinguishable in logs.
- **Empty is valid:** a fresh, empty data directory must be a functioning
  state (health checks pass, first account creatable). Schema changes are
  breaking changes handled by recreating data or by separate operator
  migration tooling - never by startup upgrade logic (§4,
  `migration-standards.md`).

---

# 9. Security and Privacy

- No secrets, tokens, or passwords in plaintext columns; hash credentials with a purpose-built function.
- Apply least privilege: the application user gets only the operations it needs.
- Treat stored user content as untrusted on read as well as write.
- Log identifiers, not sensitive row contents.

---

# 10. Testing

- Give each test its own temporary database (or `:memory:` where the driver supports sharing).
- Run the real schema/migrations in tests, not a hand-written subset.
- Test constraint behavior (duplicates, foreign keys, cascades), not only happy paths.
- Clean up temporary files.

---

# 11. Guiding Principle

A good schema is:

* explicitly typed and constrained
* consistently named
* migrated in versioned steps
* accessed through one mapping layer
* backed up consistently

Prefer the simplest design that a future maintainer can read in five minutes.
