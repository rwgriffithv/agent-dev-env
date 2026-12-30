---
name: audit-change
description: Audit a change against its plan and rules until a fresh audit leaves only a few Nits.
---

## What I do
- Audit the delivered change, its area, or the current project state for defects, drift, and
  incoherence.
- Check plan adherence when a plan exists, architecture, documentation, and test coverage.
- Verify changes against `agent-dev-env/rules/migration-standards.md`, including recorded
  breaking changes and absence of migration or compatibility logic.
- Verify CI coverage across every affected repository and submodule: workflow triggers,
  path filters, job equivalents, and local or operator execution results.
- Run the project's static analysis and verification commands.
- Review the unpushed workflow commit series when present and consolidate noisy commits into
  their owning logical commits.
- Classify findings by severity and loop fixes until a fresh audit leaves only a few Nits.
- Record findings, commit-history results, dispositions, and host verification in an audit
  report, handing off operator-run host checks and the final operator push gate explicitly.

## When to use me
Use after `implement-change` and before declaring the change complete; also for periodic
maintenance or a current-state audit of an area. Do not use to design a fix that needs a
structural decision.

## Execution Rules

- **Working artifacts:** create or open the audit report before substantive audit work and
  keep it current as findings, decisions, and progress are verified, per
  `agent-dev-env/rules/agent-artifacts.md` §4.

### Phase 1: Rule and Plan Context
- **Entry:** begin directly from the `implement-change` handoff when no approval item is
  pending; a separate operator prompt is not needed to start the audit. Open the audit
  report path named in Phase 6 and record the scope and selected rules before substantive
  audit work.
- Read `agent-dev-env/rules/rules.md` and the project's `rules/`; load only the rules relevant
  to the change and the area being audited, including
  `agent-dev-env/rules/source-of-truth-standards.md` when auditing facts, contracts, rules,
  skills, or documentation.
- Read the approved plan and implementation handoff when present; confirm the audit scope.
  For periodic or current-state audits without a plan, define and record the audit scope
  directly in the report.
- **Commit-series provenance:** when the plan or handoff records each affected repository's
  workflow base and local commits, carry that range into the commit-history pass. Otherwise
  the history pass is not applicable unless the operator explicitly scopes commit cleanup.
- **Model role:** use the primary reasoning model; mechanical fixes may be delegated to the
  code-optimized model, but the primary re-audits.
- **Substrate:** the shared rule router (including `git-workflow.md`), the `docs/tmp/` audit
  report, and the project's configured checks and CI workflows.

### Phase 2: Static and Coherence Audit
- Run the project's configured lint, type-check, security, and test commands; discover them
  from project rules, README, and CI. npm and Go command lists are examples, not defaults.
- **E2E gate:** after lint, type-check, and unit tests, discover the project's E2E command
  from project rules, README, package manifests, and CI. Prefer the command CI runs over an
  interactive or UI variant; run every applicable suite (for example parent and submodule)
  with a bounded, non-interactive timeout. Record each command verbatim, including its
  working directory. Run them when present, using the project's documented setup. Do not
  substitute a custom one-off command. npm and Playwright examples are illustrative, not
  mandatory; Go and other project types are first-class.
- **E2E failure handling:** a failing or unrun E2E suite is a finding. If the environment
  cannot run it (for example, no browser and no install path), the audit records the exact
  failure and asks the operator whether to waive it; it does not silently skip.
- **Docs, rules, and skills checker:** when the change touches docs, rules, or skills, run
  `node agent-dev-env/scripts/check-docs.mjs --root .` unconditionally from the workspace
  root and record the command and result. When none changed, record
  `Not applicable (no docs/rules/skills changed)`.
- **CI coverage:** discover every CI workflow in each affected repository, including
  parent and submodule repositories. Record per-repository and per-job triggers, path
  filters, the local equivalent command, and whether the job applies to the audited change.
  Verify path filters route changed files to the required jobs; a filter gap, missing
  local-equivalent coverage, or unrun required job is a finding. Run each applicable local
  equivalent with the CI command, build tags, and environment where possible, and record
  it verbatim. Jobs requiring Docker, host-only, or otherwise unavailable tooling are
  recorded as `Operator` pending host or CI execution with the exact workflow/job
  reference; never mark them passed or omit them. Reconcile any failing remote CI run on
  the audited commits as a finding until fixed or explicitly waived by the operator.
- **Plan adherence:** when a plan exists, every plan item is implemented, with no scope
  creep, and docs and tests are updated.
- **Code coherence:** one implementation per concept; consistent validation, errors, and
  return shapes; respected boundaries; no dead or unreachable paths.
- **Migration and lifecycle:** apply `agent-dev-env/rules/migration-standards.md`. Do not
  report recorded intentional breaking changes as findings; verify current-shape consumers,
  docs, and tests are updated and report any forbidden lifecycle logic as a finding.
- **Source ownership and documentation:** apply
  `agent-dev-env/rules/source-of-truth-standards.md`; flag parallel owners, copied policy,
  stale references, unverified generated copies, contradictions with behavior, and stale
  paths, names, or examples.
- **Host verification:** host checks that need the target host or host-only tooling
  (Docker/Compose, Caddy, live SMTP/DNS, deployment, backup/restore) are the operator's
  responsibility and are run by the operator on the host, not by the agent in the
  dev container. The agent checks that the host-verification package exists and records
  these checks as `Operator` pending host execution; it never marks operator-run checks
  `Passed` locally. Treat a host check that fails when actually run as a finding.

### Phase 3: Prioritize and Decide
- **High:** security, data loss, runtime failure, or documentation that dangerously misleads.
- **Medium:** inconsistent logic or architecture, deprecated syntax, contradictory docs.
- **Low:** robustness or minor correctness gaps that do not break behavior.
- **Nit:** naming, formatting, and minor documentation gaps.
- Record fix-versus-accept and architectural decisions in `Operator Approval Required` using
  `operator-approval.md`.

### Phase 4: Fix and Re-Audit
- **Full loop:** fix High, Medium, Low, and Nit findings unless the operator explicitly accepts
  them. Attempt Nits each pass; do not defer them solely because they are Nits. Delegate
  mechanical fixes to the code-optimized model when useful; re-audit after every delegated
  fix. Route architectural findings back to `design-change`; do not refactor inside the
  audit. Keep each fix atomic and follow `agent-dev-env/rules/git-workflow.md`. Commit audit
  fixes locally only when that rule's workflow commit policy applies or the operator
  requests commits; in a standalone current-state audit, leave fixes uncommitted unless the
  operator asks. Do not mix unrelated fixes. Repeat with a fresh audit after each fix pass;
  continue until the final fresh audit leaves only a few Nits.
- **Single-pass mode:** for a reduced-flow plan recorded in the approved plan, first re-check
  the criteria in [`README.md` §Reduced Flow](../../README.md#reduced-flow); if any fails,
  stop and ask the operator to promote. Otherwise audit once, apply only trivial in-scope
  Nits, report all other findings, and stop. Do not auto-loop; the operator decides whether
  to run another pass or promote to the full flow.

### Phase 5: Conditional Un-pushed Commit History Pass
- **Applicability:** run this pass only when the audit is part of a planned change with a
  recorded workflow base and local commit series, or when the operator explicitly scopes
  commit-history cleanup. For a periodic or current-state audit without a recorded series,
  record `Not applicable` with the reason and continue; do not inspect, squash, or rewrite
  pre-existing unpushed history.
- **Scope and safety:** review the workflow-local `base..HEAD` range in each affected
  repository, including audit fix commits, applying the scope, provenance, and rewrite
  safety rules in `agent-dev-env/rules/git-workflow.md`. If the operator scopes a
  current-state cleanup, agree the base and range before rewriting. If provenance is unclear
  or a candidate falls outside the rule's rewrite scope, record a finding or approval item
  and ask the operator.
- **Review:** apply the consolidation criteria in `agent-dev-env/rules/git-workflow.md` to
  identify commits that should be squashed, reworded, or split, and flag mixed concerns or
  invalid commit messages as findings.
- **Consolidate:** perform only the local-history consolidation permitted by
  `agent-dev-env/rules/git-workflow.md`, in its required repository order. Verify the final
  tree matches the audited tree; if consolidation requires content changes, treat them as
  findings and loop through Phase 4.
- **Record:** capture each repository's workflow base, final HEAD, final local commit series,
  history findings and dispositions, and push order for the report.

### Phase 6: Report and Host Verification
- Finalize the audit report at `docs/tmp/YYYY-MM-DDTHHMMSSZ-audit-report.md` opened in
  Phase 1, with scope, plan reference when present, rules, commands, loop count, findings
  with severity and disposition, recorded breaking changes (or none), an `E2E` row with
  command,
  result, and waiver reason, a CI coverage matrix for every affected repository and workflow
  job (trigger/path-filter check, local equivalent command and result, remote CI result,
  or `Operator` pending execution), the commit-history pass result (`Passed` or
  `Not applicable` with reason), the final local commit series and push order when
  applicable, the host-verification result (including the operator checklist/package link
  when host checks remain), and next steps.
- **Operator approval and push gate:** present the report, findings, residual Nits,
  commit-history result, final local commit series, push order, and host-verification
  handoff. Stop for operator approval after all audit passes are complete, then hand off the
  operator push gate defined in `agent-dev-env/rules/git-workflow.md`; this skill does not
  push.
- **Host gate:** Docker/Compose, Caddy, live SMTP/DNS, target-host deployment, and
  backup/restore checks are the operator's responsibility on the host. The agent does not
  run them in the dev container. Record `Operator` (pending host execution by the operator)
  with a reference to the host-verification package/checklist and the reason. When the
  operator reports a result, record `Passed` or `Failed`. The change is not complete while a
  required host check is `Failed`; `Operator` is a handoff, not final host completion. Use
  `Waived` only when host verification is not applicable, with the reason.

**Validation and completion**
- The audit report exists with scope, rules, commands, findings, commit-history result, and
  next steps.
- Every finding has a severity and a disposition.
- Migration policy is satisfied; intentional breaking changes are not findings by
  themselves.
- Source-of-truth requirements are satisfied.
- The docs/rules/skills checker passed, or the audit records
  `Not applicable (no docs/rules/skills changed)`.
- High, Medium, and Low findings are resolved or explicitly accepted; the final fresh audit
  leaves only a few Nits.
- Architectural findings are handed to `design-change`.
- E2E is `Passed` or explicitly `Waived` with a reason; a required `Failed` blocks completion.
- The CI coverage matrix covers every affected repository, workflow, and job; applicable
  local equivalents are `Passed` or `Waived` with a reason, unrun host/CI-only jobs are
  `Operator` pending execution, and no required job is silently omitted.
- The commit-history pass is `Passed` or `Not applicable` with a reason. When passed,
  consolidation complied with `agent-dev-env/rules/git-workflow.md`, the final tree matches
  the audited tree, and the final local commit series and push order are recorded.
  Current-state audits left pre-existing unpushed history untouched.
- Host verification is `Passed`, explicitly `Waived` with a reason, or `Operator` with a
  complete host-verification package/checklist for the operator to run on the host; a
  required `Failed` blocks completion.
- The operator approval and push gate is presented, and no push was performed.
- No unrelated fixes are mixed into the audit.
