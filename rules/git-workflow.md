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

# 5. Branching & Safety Rules

## 5.1 Protected Branches

Never use:

- `git push -f` on `main` or `master`

---

## 5.2 Safe Context Switching

If unsure or switching tasks:

- use `git stash` instead of temporary commits

---

## 5.3 History Correction Policy

If changes are already pushed:

- use `git revert`
- do NOT rewrite shared history with `reset --hard`

---

# 6. Ignore Rules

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
