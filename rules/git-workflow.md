# Git Workflow & Commit Standards

This project treats Git as a **production-grade audit system**, not just version control.

All commits must be intentional, traceable, and reproducible.

---

# 1. Core Principles

- Git history is a source of truth
- Every commit should be understandable in isolation
- History must remain stable and auditable
- Safety and traceability override convenience

---

# 2. Pre-Commit Analysis (Mandatory)

Before creating any commit, you MUST explicitly inspect repository state.

## 2.1 Required Checks

Run and review:

- `git status` → determine staged vs unstaged changes
- `git diff --staged` → inspect exact commit contents

Never assume what is staged based on prior context or conversation history.

---

## 2.2 Code Validation

Before committing:

- ensure code compiles successfully
- ensure tests pass (if applicable)
- report only checks actually run; record unavailable checks and run the
  closest available alternative
- never claim an unrun check passed

Only allow broken builds if explicitly marked as:

> WIP (Work In Progress)

---

## 2.3 No Blind Commits

Do NOT commit:

- without inspecting staged diff
- without understanding file changes
- based solely on task completion assumptions

---

# 3. Conventional Commits Standard

All commits MUST follow the Conventional Commits specification:

```

type(scope): short imperative description

```

---

## 3.1 Allowed Types

- `feat` → new feature
- `fix` → bug fix
- `refactor` → structural code changes (no behavior change)
- `chore` → tooling, maintenance, dependencies, dev environment
- `docs` → documentation changes only
- `test` → test updates or additions
- `style` → formatting-only changes

---

## 3.2 Examples

Correct:

- `feat(auth): implement JWT refresh rotation`
- `fix(db): resolve SQLite connection timeout during startup`

Incorrect:

- `updated database logic`
- `fix bug`
- `stuff`

---

## 3.3 Message Quality Rule

Commit messages must:

- describe intent, not activity
- be imperative (“add”, “fix”, “remove”, “refactor”)
- be specific enough to understand impact without code inspection

---

# 4. Atomic Commits

Each commit must represent a single logical change.

## 4.1 Rules

- do NOT mix features and refactors in one commit
- do NOT combine formatting with logic changes
- avoid `git add .` unless changes are truly atomic

If multiple changes exist:

- split into separate staged commits
- isolate concerns using targeted `git add <file>`

---

# 5. Local Commit Series and Push Gate

During a planned change, implementation and audit create intentional local commits
(unless the operator opts out) that stay unpushed until the operator approves the final
audit. Unverified work stays in the working tree; each commit represents a verified
increment.

## 5.1 Workflow Base and Commit Grouping

- Before the first implementation commit, record each affected repository's starting
  commit and preserve existing staged, unstaged, and untracked work.
- Decide commit boundaries and count as verified work lands. Plans identify scope and
  likely concerns, not a fixed commit layout; splitting, folding, or regrouping local
  commits within approved scope is an implementation detail, not scope drift.
- Commit with targeted staging only. Never include unrelated changes; stop and ask if
  unrelated edits overlap the files or hunks being committed.
- Finalize submodule commits before updating the parent repository's gitlink commit.

## 5.2 Unpushed History Consolidation

- Only commits created by the current workflow since its recorded base may be
  squashed, reworded, or regrouped before push.
- Never rewrite pushed commits or pre-existing local commits owned by the operator.
  Verify candidate commits are absent from remote-tracking refs; if provenance is
  unclear, stop and ask.
- Squash fixups, checkpoints, noisy iterations, and slices of one logical change into
  their owning commit. Keep distinct logical changes separate; do not squash merely
  to reduce commit count.
- Consolidation must preserve the final tree. If content changes are needed, treat
  them as fixes and re-audit rather than hiding them in a rewrite.

## 5.3 Operator Push Gate

- During the change lifecycle, neither implementation nor audit pushes.
- After all audit passes complete and the operator approves the audit report and
  final local commit series, the operator pushes. Hand off each repository's commit
  list and push order; never push on the operator's behalf.
- If a change is already pushed, follow the history correction policy in Branching &
  Safety Rules: revert rather than rewrite shared history.

---

# 6. Branching & Safety Rules

## 6.1 Protected Branches

Never use:

- `git push -f` on `main` or `master`

---

## 6.2 Safe Context Switching

If unsure or switching tasks:

- use `git stash` instead of temporary commits

---

## 6.3 History Correction Policy

If changes are already pushed:

- use `git revert`
- do NOT rewrite shared history with `reset --hard`

---

# 7. Ignore Rules

Prefer broad patterns over enumerating specific files. A new instance of a
secret or generated file must be ignored without another `.gitignore` edit.

Pair each broad ignore with the narrowest exception needed for committed
templates. The env-file layout is the model:

```gitignore
.env
.env.*
!.env*.example
```

`.env.*` covers every real service file (`.env.app`, `.env.remote-dev`, …),
while `!.env*.example` keeps every template (`.env.example`,
`.env.app.example`) committable. Listing `.env.app` and `.env.remote-dev`
separately would require an edit per new service, and `!.env.*.example` misses
`.env.example`.
