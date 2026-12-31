# Seeding and Initialization Standards

Initial content is part of the service, not the deployment script.

This rule defines how a service creates the data it needs on a fresh database:
the current schema, default settings, and initial accounts or reference
content. It is a general database/service standard, not an auth-specific one.
It does not cover migration or compatibility logic (see `migration.md`)
or application data imports.

---

# 1. Ownership

- The service that owns the database owns its schema, default settings, and
  initial content. No other service writes them.
- Host tooling provisions only empty, correctly-owned data directories,
  env/secret files, and (for PostgreSQL only) empty logical databases and login
  roles under `database.md` §11. It never creates or writes a database file,
  schema, or content. The env-file contract and configuration layering are
  owned by `env.md` and `config.md`; this rule owns the seed content and
  execution.
- Seeding uses the owning service's API, validation, hashing, and audit path.
  A seed job that is part of that service may use the service's own data layer;
  deployment scripts and external seed jobs never write another service's rows
  directly.
- Service-specific usage (endpoints, token model, admin bootstrap, commands)
  belongs in that service's documentation. This rule defines the general
  behavior only.

---

# 2. Three Stages

| Stage | Owner | Contract |
|---|---|---|
| Provision | Host tooling | Empty dirs, env, and (PostgreSQL only) empty logical DBs/roles per `database.md` §11; no schema or content |
| Self-initialize | Service startup | Current schema; missing settings rows; empty is valid |
| Seed content | Service-owned seed step | Initial accounts/content; idempotent; env-driven |

Schema and settings self-initialization details belong to `database.md` §8;
PostgreSQL database/role provisioning boundaries belong to §11. This rule
covers the seed stage and its ordering.

---

# 3. Idempotency and Enforcement

- Create initial content only when the target is absent.
- Existing rows are respected untouched by default: no update, re-create, or
  repair.
- A named account explicitly configured by the deployment may be enforced on
  every seed run: active state, password, role. The reset must be idempotent
  and must touch only that account.
- Never launder a deliberate ban, soft-delete, or ambiguous multi-account
  state. Fail with an actionable error and instructions. A named account's
  deactivation may be reversed by its configured enforcement, but revoke tokens
  before reactivating it.
- Empty is valid. A fresh data directory must be a functioning state; missing
  optional seed values skip creation rather than inventing defaults.
- Secrets come from the owning env file; no production defaults, generated
  passwords, or baked-in credentials.

---

# 4. Execution

- Prefer a one-shot process from the same release/image when seed credentials
  must not enter the long-running app process.
- Run it after the dependency it calls is healthy and before the dependent app
  serves. A seed failure stops the start/deploy (fail closed).
- One-shot admin processes use the same codebase, config, dependencies, and
  image as the app: same image, different command.
- Do not run seed work in request handling, health checks, image builds, or
  long-running app startup when it requires seed credentials.
- A dev-only app-startup fallback is acceptable when it is explicitly scoped
  to development, documented, and absent from the production path. Its failure
  behavior must be explicit, and it must not silently manufacture accounts.
  Production seeds fail closed.
- Use `docker compose run --rm` or an equivalent job so no stopped seed
  container remains for health checks.

---

# 5. Failure and Logging

- Retry only transient dependency failures; validation/auth rejections fail
  immediately.
- Log created/exists/skipped/unavailable outcomes with the configured
  identifier, never passwords or tokens.
- Seeding failure must not silently create a different account or fall back to
  a default credential.

---

# 6. No Migration Logic

- Old databases and configs are wiped when the shape changes; create the current
  schema fresh.
- Seeding code never adds migration or compatibility logic
  (`migration.md`); "no migration" does not prohibit schema or API
  changes.

---

# 7. Storage

- Persistent state lives in a dedicated, deconflicted data root owned by the
  service. Never share one directory between services or reuse another
  service's root.
- Project-local paths are preferred when the deployment model allows them;
  otherwise use a dedicated mounted volume.
- Ignore runtime data in version control; document ownership, mode, backup,
  and reset behavior.
- `down` must not delete data; reset is an explicit, documented destructive
  action.

---

# 8. Testing

- Empty database: the service starts and seeding creates the expected content.
- Second run: idempotent; no duplicate rows; unchanged values stay unchanged.
- Existing data: untouched except the named enforced account.
- Named account: banned, inactive, soft-deleted, and extra-account cases have
  explicit outcomes; no implicit unban or restore.
- Missing credentials: skip or fail as documented. A deployed environment must
  never fall back to a default password; a development-only fallback is allowed
  only under the explicit conditions in §4.
- Validation goes through the service, not a hand-written SQL fixture.

---

# 9. Documentation

- The service owns its usage guidance: endpoints, token model, admin
  bootstrap, and the exact seed command.
- General rules (this file) define behavior; service docs define the concrete
  interface. Link between them instead of copying endpoint lists or variable
  defaults.
- Document the lifecycle entry point, failure behavior, and how to reset data.
