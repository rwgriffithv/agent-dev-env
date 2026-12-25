---
name: update-dependencies
description: Update project dependencies atomically with verification, rollback, and commits.
---

## What I do
- Audit one dependency ecosystem for updates and vulnerabilities.
- Update one dependency at a time and keep the change atomic.
- Verify with the project's build, test, lint, and audit commands.
- Roll back only the files touched when verification fails.
- Commit each verified update automatically, with staged-diff inspection.

## When to use me
Use to update a library, patch a vulnerability, or keep a project's dependencies current.
Do not use to change application behavior or update unrelated tooling.

## Execution Rules

### Phase 1: Scope and Audit
- **Ecosystem:** identify one package-manager family and its manifests (npm/Node, Go modules,
  etc.). Handle one ecosystem per commit. If related dependencies span ecosystems (a shared
  protocol, a generated client/server pair, or versions that must move together), include
  them in one commit, verify each ecosystem separately, and explain the coupling in the
  commit body.
- **Audit:** list outdated dependencies and known vulnerabilities. npm examples:
  `npm outdated`, `npm audit`; Go examples: `go list -m -u all`, `govulncheck ./...`. These
  are examples; use the project's commands.
- **Selection:** choose one dependency at a time unless the operator approves a related group.
- **Substrate:** the shared rule router; the project supplies its package manager, lockfile,
  and verification commands.
- **Model role:** operator-selected; use the code-optimized or primary model as appropriate.

### Phase 2: Preflight
- Read project rules, README, and CI for update, tidy, and verification commands.
- Confirm a clean working tree and index; stop and ask the operator before proceeding if
  either is dirty.
- Read release notes or breaking-change notices before changing anything.
- Apply `operator-approval.md` before a major-version update, a dependency swap, or a change
  to the lockfile policy.

### Phase 3: Update and Verify
- Update one dependency, then run the narrowest relevant check and the project's full
  verification set for the affected area.
- **npm examples:** `npm install <package>@latest`, `npm run test`, `npm run lint`.
- **Go examples:** `go get <module>@vX.Y.Z`, `go mod tidy`, `go build ./...`,
  `go vet ./...`, `go test ./...` (add `-race` for concurrent code).
- **Major versions:** expect import-path or API changes; update call sites and tests.
- **UI-affecting updates:** use `verify-ui` for the affected flow when the dependency changes
  browser behavior or rendering.
- **Success:** stage only the manifests and lockfiles for the update, inspect `git status` and
  `git diff --staged`, and stop if the staged diff contains unrelated files. Then commit as
  `chore(deps): update <package> to <version>` (use a scoped summary for a related group).
- **Failure:** roll back only the files this skill changed; never discard unrelated work.

### Phase 4: Report
- List updated packages and versions, checks run, commits created, and anything deferred.
- Record durable notes using the timestamped working-document convention in
  `agent-artifacts.md` §4 (prefer `docs/tmp/`); update the project's changelog only for
  release-facing changes.
- Do not push.

**Validation and completion**
- One ecosystem per commit, or the cross-ecosystem coupling is explained.
- Every update passed the project's verification set, or was rolled back.
- No unrelated files were reverted or modified.
- Major-version and breaking updates have operator approval.
- Each successful update has an atomic commit containing only its manifest and lockfile.
- No push was performed.
- The result and deferred updates are reported.
