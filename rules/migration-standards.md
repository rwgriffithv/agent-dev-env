# Migration Standards

Schema and data migrations are exceptional maintenance work, not part of the normal application lifecycle.

Deploy the current shape; migrate the old data separately. A migration is
tooling, not a feature; the application lifecycle stays migration-free;
breaking changes move forward, not sideways; and the parent project owns the
tooling. Once the old data has moved to the current shape, the migration is
discarded - it is not shipped, scheduled, or executed by the running system.

Initialization is not migration: creating the current schema and baseline
content on a fresh database, or deliberately wiping old data and recreating it
in the current shape, does not upgrade or import the old data. See
`seeding-standards.md` §6.

---

# 1. Migration Is Temporary Tooling

- A migration is tooling created for one specific change, run deliberately by an operator, and then discarded or archived.
- The supported application lifecycle - build, deploy, start, serve, back up - must work with no migration logic present.
- Migration tooling lives with the project that owns the data, outside the deployed application, its images, and its containers.

---

# 2. Never in the Application Lifecycle

Do not put migration logic in:

- application runtime code (startup, request handling, data-access layers, framework hooks)
- bootstrap, setup, deploy, or backup scripts
- container entrypoints, `CMD` / `ENTRYPOINT`, health checks, or image build steps
- environment loading (no legacy variable aliases or dual-format parsing)

The application reads one schema and one configuration shape: the current one.

---

# 3. No Backwards-Compatibility Layers

- Do not add legacy-schema detection, table rebuilds, data backfills, dual reads or writes, or compatibility shims to the application.
- Do not keep removed columns, variables, or endpoints alive “just in case”.
- Backwards compatibility is acceptable when it is cheap and intentional, but it is not a priority and must never be designed into the application lifecycle.
- When a breaking change is made on purpose, update code, schema, configuration, and documentation to the new shape in the same change. Move forward, not sideways.

---

# 4. Parent Project Owns Migration Tooling

The consuming (parent) project provides dedicated migration tooling, separate from the application:

- versioned, repeatable migration files or scripts
- an explicit command an operator runs
- a record of what has been applied
- documentation of the breaking change

A migration must:

- run against a backup (see `database-standards.md` §7)
- be transactional where the database supports it
- be verified afterwards (`integrity_check`, row counts, spot checks)
- have a rollback path (the backup)

---

# 5. Enforcement

- Code review rejects migration logic in application, deployment, or container code.
- Projects may add CI checks that fail when migration patterns appear in runtime paths.
- Audits (`audit-code-quality`) report runtime migration logic as a finding.
- A schema change is a breaking change: plan the migration, run it, then deploy the new version.
