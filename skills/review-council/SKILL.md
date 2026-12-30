---
name: review-council
description: Run multi-model adversarial blueprint critiques and adjudicate trade-offs.
---

## What I do
- Review an existing working blueprint (`docs/tmp/YYYY-MM-DDTHHMMSSZ-PLAN-<title>.md`) before
  implementation.
- Dispatch parallel, read-only critiques from three models with distinct adversarial lenses.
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

- **Operator announcement:** announce `Skill: review-council | Rules: <selected-rules>` at entry
  before substantive work, and announce every invoked or handed-off skill and its rules the
  same way before it proceeds; list only rules selected for the task.
- **Working artifacts:** create and maintain the review records and updated blueprint per
  `agent-dev-env/rules/agent-artifacts.md` §4.

### Phase 1: Preflight
- **Input:** read the target blueprint and treat it as the only design artifact under review.
- **Freshness:** confirm the blueprint reflects the latest `design-change` output before
  dispatching critiques.
- **Rules:** start from `agent-dev-env/rules/rules.md`; load only the rules the routing policy
  selects for the blueprint's task type and scope, including
  `agent-dev-env/rules/migration-standards.md` when the blueprint touches schema, data,
  configuration, or API shape, and `source-of-truth-standards.md` when it defines or
  changes facts, contracts, rules, skills, or documentation.
- **Substrate:** subagent dispatch with read-only reviews; the shared rule router.
- **Models:** fill three critic roles with available models that meet the characteristics
  below. Default examples are suggestions, not requirements:
  - Architecture critic: systems design, boundaries, and failure modes; deep reasoning and
    large context (200k+ preferred). Example: `opencode/big-pickle`.
  - Edge-case critic: logic flaws, edge cases, and test gaps; fluent code reading and large
    context (200k+ preferred). Example: `opencode/muse-ember-1.1-free`.
  - Systemic critic: cross-file coupling and over-engineering; large context (200k+
    preferred) and a different model family from the other critics. Example:
    `opencode/flint-v1.1-free`.
- **Availability:** confirm the chosen models are available. If one is unavailable, stop and
  ask the operator for an approved substitute that meets the same characteristics. Do not
  substitute silently and do not use the primary model as a critic.
- **Privacy:** model providers may retain, log, or train on prompts. Check the data policy
  of every selected model before dispatch, and let the operator decide whether the exposure
  is acceptable. Redact or withhold secrets, credentials, customer data, and sensitive
  proprietary material; stop and ask if safe redaction is not possible.

### Phase 2: Parallel Critiques
- Dispatch three independent, read-only subagents concurrently, one per critic role. Instruct
  each to attack flaws and over-engineering; do not write implementation code or merge designs.
- **Read-only:** prefer reviewers with edit and shell permissions denied. If the harness
  cannot enforce that, state that the critiques are read-only by instruction.
- Require each critic to return findings with severity, evidence, the affected blueprint
  section, a recommendation, and whether the finding is a defect or a trade-off.
- **Migration-policy lens:** instruct critics to apply
  `agent-dev-env/rules/migration-standards.md`; flag compatibility or migration machinery
  as overengineering and flag only undocumented breaking changes or incomplete current-shape
  updates.
- **Ownership lens:** instruct critics to apply
  `agent-dev-env/rules/source-of-truth-standards.md`; flag parallel definitions, copied
  policy, stale references, and unverified generated copies as defects or overengineering.
- **Persist on completion:** the orchestrator writes each critique verbatim, one at a time as
  that critic completes, to
  `docs/tmp/YYYY-MM-DDTHHMMSSZ-REVIEW-<plan-title>-<role>.md`. `<plan-title>` is the
  blueprint title after the leading timestamp and `PLAN-` and before `.md`, sanitized to
  `[a-z0-9-]`; the roles are `architecture`, `edge-cases`, and `systemic`. Each file uses
  the completion time for its leading UTC timestamp and records the plan path, critic
  model, UTC date, lens, and the returned text. Create `docs/tmp` if needed. Critics stay
  read-only; never give them the write.

### Phase 3: Conflict Extraction
- Group findings into Convergent Defects (flagged by multiple critics) and Contested
  Trade-Offs (conflicting recommendations). Keep single-critic findings as open risks.
- Do not stitch incompatible designs into a bloated compromise; preserve disagreement for
  synthesis.

### Phase 4: Synthesis and Plan Update
- **Model role:** the primary reasoning model performs the final adversarial, YAGNI, and
  failure-mode pass. Do not name or hardcode an adjudicator model.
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
- Every critic-model substitution is recorded and meets the role characteristics.
- The selected rules were checked.
- Each critic's review was persisted verbatim under `docs/tmp/` before synthesis.
- The primary model's synthesis and the proposed decisions are recorded.
- Migration policy is satisfied.
- Source-of-truth requirements are satisfied.
- The `Operator Approval Required` section lists every pending item with options,
  recommendation, impact, and status.
- The operator's answers and approval are recorded, and the plan is marked approved.
- No implementation code was written before approval.
