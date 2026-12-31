---
name: implement-change
description: Execute an approved blueprint with scope control, verification, and a host handoff.
---

## What I do
- Execute an approved blueprint without redesigning or adding scope.
- Map plan items to files, checks, and small coherent increments.
- Create local incremental commits under `agent-dev-env/rules/git-workflow.md`, observing
  its operator push gate.
- Maintain the plan's implementation status.
- Discover and run the project's real validation commands.
- Stop on drift, ambiguity, or a new operator-approval trigger.
- Produce a completion summary and the host-verification package.

## When to use me
Use after the operator approves a blueprint and before `audit-change`. Do not use to design,
re-plan, or fix unrelated issues.

## Execution Rules

- **Working artifacts:** **hard constraint** — maintain the implementation status in
  the approved plan file created by `design-change`, following
  `agent-dev-env/rules/agent-artifacts.md` §4.

### Phase 1: Preflight
- **Blueprint:** read the approved plan; confirm it exists and matches the approved scope.
- **Gate:** confirm no required `Operator Approval Required` item is `Pending`.
- **Tree and baseline:** inspect the working tree and local history in each affected
  repository; identify pre-existing changes and any operator commit opt-out, and record the
  workflow baseline required by `agent-dev-env/rules/git-workflow.md`.
- **Git workflow:** follow `agent-dev-env/rules/git-workflow.md`; commit mechanics,
  grouping, history safety, and the push gate belong to that rule.
- **Validation:** discover the project's commands from its rules, README, and CI. `npm test`,
  `npm run lint`, and `go test ./...` are examples, not defaults.
- **Substrate:** the shared rule router (including `git-workflow.md`); the project supplies
  its build, test, and lint commands.
- **Lightweight mode:** if the approved plan is a reduced-flow plan, re-check the criteria in
  [`README.md` §Reduced Flow](../../README.md#reduced-flow) before starting. If the diff grows
  beyond a small, localized change, stop and ask the operator whether to promote to the full
  flow.
- **Model role:** use the operator-selected code-optimized model; do not use the primary
  reasoning model for bulk implementation.

### Phase 2: Build the Checklist
- Derive one task per plan item; map each task to files and the narrowest relevant check.
- Order tasks so each increment is independently verifiable.
- **Commit boundaries:** group tasks into independently verifiable increments and adjust
  commit boundaries as work lands under `agent-dev-env/rules/git-workflow.md`; keep the
  checklist current.
- Record anything the plan leaves ambiguous; stop and return to `design-change` instead of
  guessing.

### Phase 3: Implement and Verify Increments
- Implement the smallest coherent increment.
- Run the narrowest check that proves it; broaden only when the increment touches shared
  behavior.
- **Docs, rules, and skills checker:** when the change touches docs, rules, or skills, run
  `node agent-dev-env/scripts/check-docs.mjs --root .` unconditionally from the workspace
  root and record the result; when none changed, record
  `Not applicable (no docs/rules/skills changed)`.
- **Local commit:** once an increment verifies, commit it locally following
  `agent-dev-env/rules/git-workflow.md`; never bypass the rule's opt-out or push gate.
- **Plan status:** record each increment's commit hashes and any regrouping in the
  approved plan's implementation status.
- Record the result and keep the diff limited to the plan.
- **Scope rule:** do not fix unrelated issues; record them for `audit-change` or a new plan.
- **Deviation rule:** if the plan is wrong or incomplete, or requirements or approved
  behavior change, stop and return to `design-change` or `review-council`; do not silently
  redesign.
- **Operator approval:** apply `operator-approval.md` when requirements or scope drift, a
  rule conflict appears, or a structural decision is needed.

### Phase 4: Final Verification and Handoff
- Run the project's full applicable checks against the final committed state; report pass/fail
  and any unavailable check.
- **Host handoff:** produce the host-verification package for the operator to run on the
  host: prerequisites, build/deploy/run commands, expected results, rollback, and
  environment differences. Mark it not applicable with a reason when the change is dev-only.
- **Plan status:** finalize the plan's implementation status, including deferred items and
  residual risks.
- **Summary:** map every plan item to its change and check; list the local commit series by
  repository, deviations, deferred items, and residual risks.
- **Commit finalization:** prepare each affected repository's workflow base and final HEAD
  for handoff under `agent-dev-env/rules/git-workflow.md`, including any operator opt-out.
  Leave commit-history consolidation to `audit-change`.
- **Handoff:** pass the summary, checks, local commit series/base, opt-out status when
  applicable, and host package to `audit-change`. If no operator approval item is pending,
  continue directly into `audit-change` in the same operator request; do not stop for a
  separate prompt merely to begin the audit.

**Validation and completion**
- The operator approval is recorded and no required item is `Pending`.
- The model role and the discovered validation commands are recorded.
- Every plan item is implemented or explicitly deferred with operator approval.
- The plan's implementation status satisfies `agent-artifacts.md` §4 and records
  implementation status for every item, deviations, and any deferred items.
- All required checks pass or exceptions are documented.
- The docs/rules/skills checker passed, or the handoff records
  `Not applicable (no docs/rules/skills changed)`.
- The local commit series and workflow base per affected repository are recorded, or the
  operator's opt-out is recorded.
- The host-verification package is complete or marked not applicable.
- No unapproved scope was added and no push was performed.
- The completion summary and handoff are recorded.
