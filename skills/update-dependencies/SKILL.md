---
name: update-dependencies
description: Audit and update code, toolchain, tool, and image pins with verification and operator gates.
---

## What I do
- Inventory and audit pinned dependencies across package manifests, runtimes and
  toolchains, dev/agent/CI tools, container base images, and deployment images.
- Report external data artifacts such as model archives or datasets as potential
  updates only; never modify them.
- Write a timestamped dependency report for every run, including audit-only runs.
- Explicitly ask the operator for approval of protected pin candidates using the
  `Operator Approval Required` table, or direct them to review those items in the report
  when updates are held.
- Apply approved updates one logical dependency group at a time with verification and
  targeted rollback.
- Create local atomic commits per repository and one combined parent submodule-gitlink
  commit; never push.
- Run only devcontainer-verifiable checks and hand image builds and host verification to
  the operator.

## When to use me
Use to audit or update pinned code dependencies, tooling, toolchains, or container and
deployment image versions. Do not use to change application behavior or update external
data artifacts; those require a separate `design-change`.

## Execution Rules

- **Operator announcement:** announce `Skill: update-dependencies | Rules: <selected-rules>` at
  entry before substantive work, and announce every invoked or handed-off skill and its rules
  the same way before it proceeds; list only rules selected for the task.
- **Working artifacts:** create and maintain the dependency report per
  `agent-dev-env/rules/agent-artifacts.md` §4.

### Phase 1: Scope, Inventory, and Audit
- **Rule routing:** start from `agent-dev-env/rules/rules.md`; load only relevant shared
  and project rules, including `operator-approval.md`, `agent-artifacts.md`,
  `git-workflow.md`, `source-of-truth-standards.md`, `documentation-standards.md`, and
  `container-standards.md`. Use `migration-standards.md` when an update is breaking.
- **Model role:** operator-selected; use a code-optimized model for mechanical updates
  and the primary reasoning model for compatibility or design decisions.
- **Substrate:** the shared rule router; project rules, README/owner maps, package
  managers, and CI supply paths and commands.
- **Scope:** audit all pin classes by default; the operator may narrow the run to a
  class, repository, or logical dependency group.
- **Pin classes:**
  - Package dependencies: package manifests and lockfiles for each package manager
    (npm, Go modules, etc.).
  - Runtime and toolchain pins: language, runtime, and toolchain pins and coordinated
    runtime lineages across manifests, Dockerfiles, CI, and docs.
  - Dev, agent, and CI tools: editor/agent/static-analysis tools, fetched tool pins, and
    CI action pins. The installed development environment is the source of truth for
    tools it owns; CI mirrors those pins unless project docs name another owner.
  - Container images: Dockerfile base images and Compose/infrastructure/deployment
    image tags. Preserve the project's tag, digest, and `:latest` policies; do not
    invent a pin policy.
  - External data artifacts: model archives, datasets, weights, and other
    content-addressed artifacts. **Report-only:** investigate and report candidates;
    never edit them or their checksum/license files in this skill. State that an
    actual update requires a separate `design-change`.
  - Unpinned system packages: report as base-image refresh items; do not invent version
    pins.
- **Owner discovery:** read project rules, README/owner maps, and CI; identify every
  authoritative owner, required mirror, and documentation reference. Update all
  owners, mirrors, docs, and required tests together; treat examples and fixtures as
  non-owners unless they assert the pin. Keep the skill free of downstream paths.
- **Audit:** use project-documented audit commands and authoritative upstream sources
  (release notes, registries, security advisories). Use stable releases unless the
  operator requests otherwise. For each pin record the current pin, candidate,
  compatibility or breaking-change notes, security findings, and recommendation.
  Never guess a candidate for an unpinned package.
- **Report-only artifacts:** external data artifact findings include evaluation risks
  (quality, compatibility, license, resource profile) and a separate-design-change
  requirement; no update path exists for them in this skill.

### Phase 2: Preflight and Approval
- Read project rules, README/owner maps, and CI for update, tidy, verification,
  rebuild, deploy, and host-verification commands; read release notes and
  breaking-change notices before editing anything.
- Confirm no pre-existing staged or unstaged changes to tracked files in every
  affected repository; preserve pre-existing untracked and ignored files and never
  stage or modify them. Stop and ask the operator if tracked changes exist or an
  untracked file overlaps the update paths.
- **Approval:** apply `operator-approval.md` before editing any runtime or toolchain
  pin, dev/agent/CI tool or action pin, container base image, deployment or
  infrastructure image, major or breaking package update, dependency swap, or lockfile
  policy change. For each protected candidate, record an `Operator Approval Required`
  item with stable ID, decision, options/recommendation, impact, `Pending` status, and a
  blank operator answer, then **explicitly ask the operator to approve, reject, or defer
  it before editing it**. Do not rely only on a final report mention or assume a pending
  item is rejected or approved. Package patch/minor updates may proceed only when
  non-breaking and within existing project policy.
- **Grouping:** handle one logical dependency group at a time — one dependency/version
  set plus all coupled owners, mirrors, docs, and tests across repositories. Related
  cross-ecosystem pins move together and the commit body explains the coupling.
- **External artifacts:** remain report-only; do not edit them or place them in an
  update sequence. Reference the separate `design-change` requirement in the report.

### Phase 3: Update, Verify, and Commit
- Apply one approved logical group (or permitted package patch/minor) across every
  owning repository and mirror. Update authoritative owners first, then mirrors and
  docs; when the development environment is the source of truth for a tool, update it
  before CI. Preserve project image-tag, local-image, and lockfile policies; never add
  migration, alias, or compatibility logic.
- **Checks:** run the narrowest relevant check, then the project-defined full
  verification set for the affected area. The project supplies commands; npm and Go
  commands are examples, not defaults. Use `verify-ui` when UI behavior is affected.
- **Docker and host boundary:** the devcontainer may be Dockerless by design. Never
  invoke Docker, build images, deploy, or run host-only checks. For changes requiring
  an image build or host behavior, run the agent-verifiable checks and record an
  operator host-verification package from project docs: prerequisites, exact
  build/rebuild/deploy commands, expected results, and rollback. Mark it `Operator`
  pending before push.
- **Failure:** roll back only files this skill touched; never discard unrelated work.
  If operator host verification fails later, fix or revert only the affected local
  commit(s) before push.
- **Commit:** stage only the logical update's files, inspect `git status` and
  `git diff --staged`, and stop if unrelated files appear. Commit per repository as
  `chore(deps): update <dependency> to <version>` or a scoped summary; explain
  cross-ecosystem coupling in the body. Follow `git-workflow.md`: record each
  repository's workflow base, finalize submodule commits before updating parent
  gitlinks, and never push. Commit parent-owned files with their logical update; at
  the end of a run create one combined parent `chore(submodules): update dependency
  pins` commit for submodule gitlinks changed in that run.
- **Report-only boundary:** external data artifacts remain unchanged in every phase.

### Phase 4: Report and Handoff
- Always write `docs/tmp/YYYY-MM-DDTHHMMSSZ-dependencies-report.md` (owned by this
  skill; registered in `agent-artifacts.md` §4), even when no update is applied.
- Include the scope and classes; an audit table with current pin → candidate →
  decision/reason → approval/commit; an `Operator Approval Required` table covering
  every protected candidate with options/recommendation, impact, status, and operator
  answer; approval answers and breaking changes; external data artifact candidates
  marked `separate design-change required` and never changed; unpinned system-package
  refresh notes; checks run verbatim with results; the operator host-verification
  package (prerequisites, commands, expected results, rollback) marked `Operator`
  pending; local commit series with workflow bases, the combined parent gitlink commit,
  push order, deferred updates, and "not pushed".
- In the handoff message, explicitly ask the operator to review the report and answer
  every `Pending` item in `Operator Approval Required`. Never describe a pending item
  as approved or applied.
- Update a project changelog only for release-facing changes when project docs
  require it.
- Stop after the report and handoff. The operator runs host verification and owns the
  push gate; never push. On host failure, fix or revert affected local commits before
  push.

**Validation and completion**
- Every pin class was audited and reported, or explicitly excluded by operator scope;
  the dependency report exists with all required sections.
- External data artifacts are reported only and remain unchanged; any actual update
  points to a separate `design-change`.
- Required approvals were explicitly requested and recorded before edits; no pending or
  rejected protected item was edited; unrelated work and pre-existing files were
  preserved.
- The handoff explicitly directs the operator to review and answer every pending item
  in `Operator Approval Required`.
- All owners, mirrors, docs, and required tests were updated together; the development
  environment remains the source of truth and CI mirrors it.
- Every update group passed all available agent checks or was rolled back;
  Docker/host checks are recorded `Operator` pending before push, not claimed passed.
- Each repository's commits are atomic and limited to its logical update; submodule
  commits precede one combined parent gitlink commit at run end; no push was
  performed.
- Results, deferred updates, host handoff, workflow bases, commit series, and push
  order were reported.
