---
name: audit-change
description: Audit a change against its plan and rules until a fresh audit leaves only a few Nits.
---

## What I do
- Audit the delivered change and the area it touches for defects, drift, and incoherence.
- Check plan adherence, architecture, documentation, and test coverage.
- Run the project's static analysis and verification commands.
- Classify findings by severity and loop fixes until a fresh audit leaves only a few Nits.
- Record findings, dispositions, and host verification in an audit report,
  handing off operator-run host checks explicitly.

## When to use me
Use after `implement-change` and before declaring the change complete; also for periodic
maintenance of an area. Do not use to design a fix that needs a structural decision.

## Execution Rules

### Phase 1: Rule and Plan Context
- Read `agent-dev-env/rules/rules.md` and the project's `rules/`; load only the rules relevant
  to the change and the area being audited.
- Read the approved plan and the implementation summary; confirm the audit scope.
- **Model role:** use the primary reasoning model; prefer deep reasoning and large context
  (200k+). Mechanical fixes may be delegated to the code-optimized model, but the primary
  re-audits.
- **Substrate:** the shared rule router, the `docs/tmp/` audit report, and the project's
  configured checks.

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
- **Plan adherence:** every plan item implemented, no scope creep, docs and tests updated.
- **Code coherence:** one implementation per concept; consistent validation, errors, and
  return shapes; respected boundaries; no dead or unreachable paths.
- **Lifecycle:** no migration logic, legacy-schema handling, or compatibility shims.
- **Documentation:** one source of truth; no contradictions with behavior; stale paths,
  names, and examples flagged.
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
  audit. Keep each fix atomic and follow `git-workflow.md`; do not mix unrelated fixes.
  Repeat with a fresh audit after each fix pass; continue until the final fresh audit leaves
  only a few Nits.
- **Single-pass mode:** for a reduced-flow plan recorded in the approved plan, first re-check
  the criteria in `agent-dev-env/rules/meta-engineering.md` §8.2; if any fails, stop and ask
  the operator to promote. Otherwise audit once, apply only trivial in-scope Nits, report all
  other findings, and stop. Do not auto-loop; the operator decides whether to run another
  pass or promote to the full flow.

### Phase 5: Report and Host Verification
- Write `docs/tmp/YYYY-MM-DD-audit-report.md` with scope, plan reference, rules, commands,
  loop count, findings with severity and disposition, an `E2E` row with command, result, and
  waiver reason, host-verification result (including the operator checklist/package link
  when host checks remain), and next steps.
- **Host gate:** Docker/Compose, Caddy, live SMTP/DNS, target-host deployment, and
  backup/restore checks are the operator's responsibility on the host. The agent does not
  run them in the dev container. Record `Operator` (pending host execution by the operator)
  with a reference to the host-verification package/checklist and the reason. When the
  operator reports a result, record `Passed` or `Failed`. The change is not complete while a
  required host check is `Failed`; `Operator` is a handoff, not final host completion. Use
  `Waived` only when host verification is not applicable, with the reason.
- Present the report, operator host-verification handoff, and residual Nits to the operator.

**Validation and completion**
- The audit report exists with scope, rules, commands, findings, and next steps.
- Every finding has a severity and a disposition.
- High, Medium, and Low findings are resolved or explicitly accepted; the final fresh audit
  leaves only a few Nits.
- Architectural findings are handed to `design-change`.
- E2E is `Passed` or explicitly `Waived` with a reason; a required `Failed` blocks completion.
- Host verification is `Passed`, explicitly `Waived` with a reason, or `Operator` with a
  complete host-verification package/checklist for the operator to run on the host; a
  required `Failed` blocks completion.
- No unrelated fixes are mixed into the audit.
