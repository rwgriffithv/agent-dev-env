---
name: review-council
description: Run multi-model adversarial blueprint critiques and adjudicate trade-offs.
---

## What I do
- Review an existing working blueprint (`docs/tmp/YYYY-MM-DDTHHMMSSZ-PLAN-<title>.md`) before
  implementation.
- Dispatch parallel critiques from three models with distinct adversarial lenses, each bound
  to an orchestrator-assigned review artifact.
- Persist each critic's review under the parent project's `docs/tmp/` so reviews survive
  devcontainer restarts and rebuilds.
- Separate convergent defects from contested trade-offs without merging incompatible designs.
- Apply `agent-dev-env/rules/migration-standards.md` as a review criterion: validate
  recorded breaking changes and flag migration or compatibility machinery as overengineering.
- Synthesize the critiques, update the plan with proposed decisions, and record pending
  operator-approval items.
- Stop for operator approval before implementation.

## When to use me
Use after `design-change` produces a blueprint for a complex feature, schema change,
refactor, or cross-boundary change. Do not use for trivial edits, for the reduced flow, or to
re-review a plan whose structural decisions are settled.

## Execution Rules

- **Working artifacts:** apply `agent-dev-env/rules/agent-artifacts.md` §4 to the assigned
  review artifacts and the updated blueprint.
- **Model role:** use the `critics` role for the three review lenses and the
  `primary reasoning` role for synthesis and adjudication.

### Phase 1: Preflight
- **Input:** read the target blueprint and treat it as the only design artifact under review.
- **Freshness:** confirm the blueprint reflects the latest `design-change` output before
  dispatching critiques.
- **Rules:** start from `agent-dev-env/rules/rules.md`; load only the rules the routing policy
  selects for the blueprint's task type and scope, including
  `agent-dev-env/rules/migration-standards.md` when the blueprint touches schema, data,
  configuration, or API shape, and `source-of-truth-standards.md` when it defines or
  changes facts, contracts, rules, skills, or documentation.
- **Substrate:** subagent dispatch; the shared rule router; the assigned review artifacts.
- **Models:** fill three critic roles with available models that meet the `critics` role
  characteristics in `agent-dev-env/rules/meta-engineering.md` §5. Default examples are
  suggestions, not requirements:
  - Architecture critic: systems design, boundaries, and failure modes. Example:
    `opencode/big-pickle`.
  - Edge-case critic: logic flaws, edge cases, and test gaps. Example:
    `opencode/muse-ember-1.1-free`.
  - Systemic critic: cross-file coupling and over-engineering. Example:
    `opencode/flint-v1.1-free`.
- **Availability:** confirm the chosen models are available. If one is unavailable, stop and
  ask the operator for an approved substitute that meets the same role and follows the
  substitution and diversity policy in `agent-dev-env/rules/meta-engineering.md` §5; record
  every substitution explicitly.
- **Privacy:** model providers may retain, log, or train on prompts. Check the data policy
  of every selected model before dispatch, and let the operator decide whether the exposure
  is acceptable. Redact or withhold secrets, credentials, customer data, and sensitive
  proprietary material; stop and ask if safe redaction is not possible.

### Phase 2: Parallel Critiques
- **Dispatch:** before dispatch, assign each critic a unique review-artifact path under the
  parent project's `docs/tmp/`: `YYYY-MM-DDTHHMMSSZ-REVIEW-<plan-title>-<role>.md`, using
  the assignment time for the leading UTC timestamp and creating `docs/tmp` if needed.
  `<plan-title>` is the blueprint title after the leading timestamp and `PLAN-` and before
  `.md`, sanitized to `[a-z0-9-]`; roles are `architecture`, `edge-cases`, and `systemic`.
- **Write-scoped directives:** dispatch three independent general subagents concurrently,
  one per critic role. Give each critic its assigned review-artifact path, task-specific
  write restrictions, and an explicit binding to
  `agent-dev-env/rules/agent-artifacts.md` §4 for maintaining that artifact; do not restate
  the incremental-update contract in the dispatch prompt. Instruct each critic to write only
  its assigned review artifact, never edit source, plans, configuration, or other artifacts,
  and not run shell commands or launch child subagents. Instruct each to attack flaws and
  over-engineering; do not write implementation code or merge designs. Require each critic
  to return the final review text.
- **Record format:** each critic's review artifact records the plan path, critic model, UTC
  date, lens, and findings with severity, evidence, the affected blueprint section, a
  recommendation, and whether the finding is a defect or a trade-off.
- **Verification:** after each critic completes, verify that its assigned review artifact
  contains the returned review and that no unrelated tracked files changed in the working
  tree. If an unrelated tracked file changed, stop and report the scope violation to the
  operator. Write scope is directive-enforced and verified after completion; no critic
  profile is added to OpenCode configuration.
- **Migration-policy lens:** instruct critics to apply
  `agent-dev-env/rules/migration-standards.md`; flag compatibility or migration machinery
  as overengineering and flag only undocumented breaking changes or incomplete current-shape
  updates.
- **Ownership lens:** instruct critics to apply
  `agent-dev-env/rules/source-of-truth-standards.md`; flag parallel definitions, copied
  policy, stale references, and unverified generated copies as defects or overengineering.
  Ask whether any rule, document, or plan claims a check or enforcement exists without
  naming the concrete mechanism or file, and require an owner or removal of the claim.
- **Persistence:** each critic maintains its own assigned review artifact; the orchestrator
  verifies the completed record before synthesis.

### Phase 3: Conflict Extraction
- Group findings into Convergent Defects (flagged by multiple critics) and Contested
  Trade-Offs (conflicting recommendations). Keep single-critic findings as open risks.
- Do not stitch incompatible designs into a bloated compromise; preserve disagreement for
  synthesis.

### Phase 4: Synthesis and Plan Update
- The primary reasoning model performs the final adversarial, YAGNI, and failure-mode pass;
  do not name or hardcode an adjudicator model.
- Maintain the working blueprint under `agent-dev-env/rules/agent-artifacts.md` §4 as
  synthesis proceeds.
- Check each finding against the selected rules, the actual failure mode, and the cost of the
  proposed mechanism.
- Reject proposed migration, version-safety, compatibility, or old-backup-restore machinery
  per `agent-dev-env/rules/migration-standards.md`.
- Reject proposed parallel definitions or duplicate owners; require references to the
  owning source (`agent-dev-env/rules/source-of-truth-standards.md`).
- Update the working blueprint with proposed decisions, rejected alternatives, and rationale.
- Record every item needing operator direction in `Operator Approval Required` using
  `operator-approval.md`; leave required items `Pending`.
- Do not write implementation code.

### Phase 5: Operator Approval and Handoff
- Present the updated blueprint, convergent defects, contested A/B choices, and pending items.
- Stop for explicit operator answers and approval.
- After approval, record the answers, mark the plan approved, and hand it to
  `implement-change`; this skill does not implement.
- **Reduced flow:** if a reduced-flow task reaches this skill, it is no longer lightweight;
  confirm with the operator and use the full flow.

**Validation and completion**
- All three critic perspectives were evaluated.
- Every critic-model substitution is recorded and meets the role in
  `agent-dev-env/rules/meta-engineering.md` §5.
- Each critic was assigned a unique review-artifact path before dispatch and returned the
  final review text recorded in it.
- The orchestrator verified each assigned artifact and that no unrelated tracked files
  changed.
- The selected rules were checked.
- Each critic's final review was persisted verbatim in its assigned artifact under
  `docs/tmp/` before synthesis.
- The primary model's synthesis and the proposed decisions are recorded.
- Migration policy is satisfied.
- Source-of-truth requirements are satisfied.
- The `Operator Approval Required` section lists every pending item with options,
  recommendation, impact, and status.
- The operator's answers and approval are recorded, and the plan is marked approved.
- No implementation code was written before approval.
