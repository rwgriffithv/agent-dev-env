---
name: design-change
description: Design a change and produce an operator-approved blueprint before implementation.
---

## What I do
- Frame the problem, goals, non-goals, acceptance criteria, and constraints.
- Research existing patterns and external unknowns only when they affect the design.
- Compare at least two viable options with trade-offs and select one.
- Map affected files, breaking data and API changes, risks, validation, recovery, and host
  verification.
- Apply `agent-dev-env/rules/migration-standards.md`: record breaking changes and never
  design around migration, backwards compatibility, or version safety.
- Write the working blueprint with an `Operator Approval Required` section.
- Stop for operator approval; hand complex plans to `review-council`.

## When to use me
Use before a feature, schema change, refactor, or infrastructure change that needs a design
decision and an approved blueprint. Do not use for trivial edits or when an approved plan
already exists.

## Execution Rules

- **Working artifacts:** **hard constraint** — maintain the plan at
  `docs/tmp/YYYY-MM-DDTHHMMSSZ-PLAN-<title>.md` following
  `agent-dev-env/rules/agent-artifacts.md` §4.

### Phase 1: Frame and Research
- **Plan:** before research or analysis, create the working blueprint named in Working
  artifacts; record the frame, selected rules, and verified research findings there as
  they are established.
- **Input:** restate the problem, goals, non-goals, acceptance criteria, and constraints.
- **Ambiguity:** if requirements are contradictory, incomplete, or unclear, apply
  `operator-approval.md` before designing.
- **Approval triggers:** apply `operator-approval.md` when a design choice is controversial,
  structure or ownership is unclear, or the change touches a high-impact boundary.
- **Rule routing:** start from `agent-dev-env/rules/rules.md`; load only the rules the
  routing policy selects for the task type and scope, including
  `agent-dev-env/rules/migration-standards.md` when the change touches schema, data,
  configuration, or API shape, and `source-of-truth-standards.md` when it defines or
  changes facts, contracts, rules, skills, or documentation. List the selected rules in
  the plan.
- **Research:** use `explore-code` when existing patterns or boundaries matter. Use
  `web-research` only for external APIs, versions, or unknowns that change the design.
- **Substrate:** the shared rule router and the working plan; name any shared tooling,
  services, or project rules the change depends on.

### Phase 2: Compare Options
- **Options:** for any non-trivial change, present at least two viable approaches with
  trade-offs, cost, risk, and operational recovery.
- **No compatibility bias:** do not make compatibility, migration, or version-safety
  machinery a design requirement; prefer principled designs that reduce future breakage
  without speculative complexity.
- **YAGNI:** remove speculative mechanisms; prefer the smallest design that meets the
  acceptance criteria.
- **Decision:** select one option and record it, the trade-offs, and why the alternatives
  were rejected in the blueprint before starting the next phase.
- **Lightweight mode:** use the short plan only when every reduced-flow criterion in
  [`README.md` §Reduced Flow](../../README.md#reduced-flow) holds. Skip the full option
  analysis and `review-council`; record the reduced-flow decision in the blueprint. If any
  criterion fails, use the full flow.

### Phase 3: Finalize the Blueprint
- **Consolidate:** complete any remaining required sections in the blueprint created in
  Phase 1 and reconcile every decision recorded in Phases 1-2; do not wait until this
  phase to write verified work.
- **Required sections:** context; goals and non-goals; acceptance criteria; options;
  decision; file map; data, configuration, and API changes (mark breaking changes
  explicitly); risks; validation plan; rollback; host verification; rules applied;
  `Operator Approval Required`.
- **Breaking changes:** record each breaking change and update current-shape consumers,
  tests, and documentation in the same change.
- **Owning sources:** name the authoritative owner for each changed fact, contract,
  configuration shape, schema, rule, or documentation claim, and update that owner;
  other places link to it (`agent-dev-env/rules/source-of-truth-standards.md`).
- **Owner and check impact:** identify machine-verifiable contracts, the checks or tests
  that enforce them, and whether the checker or self-consistency tests must change with
  the owner (`agent-dev-env/rules/source-of-truth-standards.md` §4 and §5).
- **File map:** use relevant source paths; identify the owning repository or working tree
  for each path and likely logical concerns, but leave exact commit boundaries and commit
  count to `implement-change` as work evolves. Never assume a framework layout such as
  `app/`.
- **Host verification:** when the change affects deployment, runtime configuration,
  containers, services, or behavior not observable in the dev environment, define the
  operator-run checks on the target host (prerequisites, build/deploy/run commands, expected
  results, rollback, environment differences). Rollback or recovery uses the current shape
  or a revert. Mark it not applicable with a reason otherwise.
- **Approval record:** apply `operator-approval.md`; record every item needing direction with
  options, recommendation, impact, and `Pending` status.
- **Model role:** use the primary reasoning model.

### Phase 4: Approve and Hand Off
- **Review routing:** apply `review-council`'s `When to use me` section to decide whether the
  blueprint needs adversarial review. If it applies, hand the blueprint to `review-council`;
  the final approval gate is after synthesis. `review-council` owns the path and format of
  its review artifacts; do not prescribe them here (see
  `agent-dev-env/rules/agent-artifacts.md`). Otherwise present the blueprint for operator
  approval before implementation.
- **Stop:** do not write implementation code before the operator approves the plan.
- **Durable record:** after approval, summarize accepted decisions in the project's
  documentation layout per `documentation-standards.md`. Not every change needs a permanent
  record: update an existing design document when one covers the area, and create a new one
  only when the decision needs a permanent reference. Use a stable kebab-case filename
  without a date prefix and put the date in the header. Link durable source paths, not the
  working blueprint.

**Validation and completion**
- The blueprint contains every required section and lists the selected rules.
- Migration policy is satisfied.
- Source-of-truth requirements are satisfied.
- At least two options were compared, or the reduced-flow criteria are met.
- Every required approval item has a status and an operator answer, or is explicitly deferred.
- The host-verification plan is present or marked not applicable.
- No implementation code was written.
- The blueprint is handed to `review-council` or presented for approval.
- The blueprint was created before research and maintained incrementally through every
  phase, satisfying `agent-artifacts.md` §4 at handoff.
- The file map identifies owning repositories and leaves exact commit boundaries/count to
  implementation.
