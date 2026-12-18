---
name: implement-change
description: Execute an approved blueprint with scope control, verification, and a host handoff.
---

## What I do
- Execute an approved blueprint without redesigning or adding scope.
- Map plan items to files, checks, and small coherent increments.
- Update the plan's implementation status as work progresses.
- Discover and run the project's real validation commands.
- Stop on drift, ambiguity, or a new operator-approval trigger.
- Produce a completion summary and the host-verification package.

## When to use me
Use after the operator approves a blueprint and before `audit-change`. Do not use to design,
re-plan, or fix unrelated issues.

## Execution Rules

### Phase 1: Preflight
- **Blueprint:** read the approved plan; confirm it exists and matches the approved scope.
- **Gate:** confirm no required `Operator Approval Required` item is `Pending`.
- **Tree:** inspect the working tree; understand existing changes and do not overwrite user
  work.
- **Validation:** discover the project's commands from its rules, README, and CI. `npm test`,
  `npm run lint`, and `go test ./...` are examples, not defaults.
- **Substrate:** the shared rule router; the project supplies its build, test, and lint
  commands.
- **Lightweight mode:** if the approved plan is a reduced-flow plan, re-check the criteria in
  `agent-dev-env/rules/meta-engineering.md` §8.2 before starting. If the diff grows beyond a
  small, localized change, stop and ask the operator whether to promote to the full flow.
- **Model role:** use the operator-selected code-optimized model. Prefer strong patch
  generation and tool use, high SWE-bench/agentic results, and large context (200k+ preferred;
  64k minimum for small, localized changes). Do not use the primary reasoning model for bulk
  implementation.

### Phase 2: Build the Checklist
- Derive one task per plan item; map each task to files and the narrowest relevant check.
- Order tasks so each increment is independently verifiable.
- Record anything the plan leaves ambiguous; stop and return to `design-change` instead of
  guessing.

### Phase 3: Implement and Verify Increments
- Implement the smallest coherent increment.
- Run the narrowest check that proves it; broaden only when the increment touches shared
  behavior.
- Update the plan's implementation status after each verified increment.
- Record the result and keep the diff limited to the plan.
- **Scope rule:** do not fix unrelated issues; record them for `audit-change` or a new plan.
- **Deviation rule:** if the plan is wrong or incomplete, stop and return to `design-change`
  or `review-council`; do not silently redesign.
- **Operator approval:** apply `operator-approval.md` when the plan drifts, scope grows, a
  rule conflict appears, or a structural decision is needed.

### Phase 4: Final Verification and Handoff
- Run the project's full applicable checks; report pass/fail and any unavailable check.
- **Host handoff:** produce the host-verification package for the operator to run on the
  host: prerequisites, build/deploy/run commands, expected results, rollback, and
  environment differences. Mark it not applicable with a reason when the change is dev-only.
- **Plan status:** finalize the plan's implementation status, including deferred items and
  residual risks.
- **Summary:** map every plan item to its change and check; list deviations, deferred items,
  and residual risks.
- **Commit:** do not commit unless the operator asks; if asked, follow `git-workflow.md`.
- **Handoff:** pass the summary, checks, and host package to `audit-change`.

**Validation and completion**
- The operator approval is recorded and no required item is `Pending`.
- The model role and the discovered validation commands are recorded.
- Every plan item is implemented or explicitly deferred with operator approval.
- The plan records implementation status for every item and any deferred items.
- All required checks pass or exceptions are documented.
- The host-verification package is complete or marked not applicable.
- No unapproved scope was added.
- The completion summary and handoff are recorded.
