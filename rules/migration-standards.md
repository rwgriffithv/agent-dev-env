# Migration Standards

Breaking schema, data, API, and configuration changes are normal, encouraged design
outcomes when they improve clarity, consistency, and correctness. Migration planning and
backwards compatibility are not design constraints.

**"No migration" means no migration, auto-upgrade, version-safety, legacy-shape detection,
or backwards-compatibility logic in the application lifecycle.** It does not mean avoiding
schema, data, or API changes. The software reads one current shape; old data, versions, and
backups are not carried forward or restored by the software.

Initialization is not migration: creating the current schema and baseline content on a fresh
database, or deliberately wiping old data and recreating it in the current shape, does not
upgrade or import the old data. See `seeding-standards.md` §6.

---

# 1. Design Principles

- Treat breaking schema, data, API, and configuration changes as first-class design options.
  Make them when they improve principled structure, consistency, or correctness; do not
  avoid them to preserve compatibility.
- Record every breaking change in the plan or audit report. Update every affected consumer,
  schema, configuration, test, and document to the current shape in the same change.
- Prefer coherent, robust designs that reduce future breaking churn through clear
  boundaries, naming, constraints, and ownership. That is design quality, not backwards
  compatibility.
- Still reject overengineering: do not add speculative abstraction, migration frameworks,
  version machinery, compatibility branches, or fallback shapes for hypothetical future
  change.
- Agents and humans do not design around migration. There is no migration requirement or
  migration path to preserve in application design.

---

# 2. Never in the Application Lifecycle

Do not put migration, auto-migration, version-safety, or compatibility logic in:

- application runtime code (startup, request handling, data-access layers, framework hooks)
- bootstrap, setup, deploy, seeding, backup, or restore scripts
- container entrypoints, `CMD` / `ENTRYPOINT`, health checks, or image build steps
- environment loading, configuration validation, or templates (no legacy aliases,
  dual-format parsing, or version branches)

The application reads one schema and one configuration shape: the current one. Updates are
applied explicitly by changing or resetting data, never by startup upgrade logic.

---

# 3. No Backwards Compatibility or Version Safety

- Do not add legacy-schema detection, schema-version tables or checks in app code, table
  rebuilds, data backfills, dual reads or writes, compatibility shims, legacy aliases, or
  fallback endpoints to the application lifecycle.
- Do not keep removed columns, variables, endpoints, fields, or old data shapes alive "just
  in case". Delete them and update the current shape and its consumers.
- Backwards compatibility is not a design goal and must not be designed into the
  application lifecycle. An existing external contract is implemented as its current
  requirement; it is not a reason to preserve old versions internally.
- Old data, old versions, and old backups are not restored by the software. Backup and
  restore are same-shape disaster recovery only; restoring an outdated backup into current
  software is unsupported and never a migration or rollback path.
- An operator may convert or migrate an outdated backup manually as a one-off external
  action. That manual work stays outside the application lifecycle; it is never part of
  software design, application code, images, containers, environment handling, or
  lifecycle scripting.

---

# 4. Breaking Changes and Current-Shape Data

- Deploy the current shape. For a breaking change, recreate or reinitialize current-shape
  data as needed instead of carrying old data forward; document the reset or breaking
  change for the operator.
- Do not require a schema-version track, upgrade path, backup rollback, or compatibility
  window before making a change. Those mechanisms are not prerequisites for design
  approval.
- Delete obsolete code, schema, configuration, tests, and documentation in the same change.
  Stale compatibility paths are defects, not safety nets.

---

# 5. Enforcement

- Code review rejects migration, version-safety, legacy-shape, compatibility, and
  old-backup-restore logic in application, deployment, container, script, or environment
  code.
- Projects may add CI checks that fail when migration or compatibility patterns appear in
  runtime, script, container, or environment paths.
- Audits (`audit-change`) report such logic as a finding and do not report intentional
  breaking changes as defects merely for breaking compatibility.
- Breaking changes must be recorded and coherently applied across code, schema,
  configuration, tests, and documentation.
