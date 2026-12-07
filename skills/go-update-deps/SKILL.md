---
name: go-update-deps
description: A safe, atomic protocol for updating Go module dependencies with automated build, vet, and test verification and rollback.
---

## What I do
- Audit Go module dependencies for updates and known vulnerabilities.
- Execute updates in an isolated, atomic manner.
- Run the build, vet, and test suite to verify stability.
- Automatically revert changes if verification fails.

## When to use me
Use this skill whenever you need to update a Go module, patch a vulnerability, or keep a Go project's dependencies current.

## Execution Rules

### Phase 1: Audit
- Execute `go list -m -u all` to identify available module updates (a bracketed `[new version]` marks an upgrade).
- Execute `govulncheck ./...` to surface known vulnerabilities.
- **Constraint:** Do not update all modules at once. Select one specific module to update per iteration.

### Phase 2: Pre-Update Snapshot
- Ensure the repository is clean (`git status`), so `go.mod` and `go.sum` can be restored exactly.
- Query `manage-memory` to see if there are existing notes about this dependency (e.g., "Note: Updating X broke Y in the past").

### Phase 3: The Update & Verify Loop
1.  **Update:** Run `go get <module>@latest` (or a pinned `@vX.Y.Z`), then `go mod tidy`.
    - For a major-version bump, expect an import path change (`/v2`, `/v3`) and update the imports accordingly.
2.  **Verify:** Run the full toolchain on the affected packages (or `./...`).
    - Execute `go build ./...`.
    - Execute `go vet ./...`.
    - Execute `go test ./...` (add `-race` when the code is concurrent, `-count=1` to bypass the test cache).
3.  **Decision:**
    - **If Success:** Stage the changes, commit with a clear message (e.g., "chore: update <module> to <version>"), and proceed to Phase 4.
    - **If Failure:** Immediately trigger the **Rollback Protocol**.

### Phase 4: Rollback Protocol
- Execute: `git checkout -- go.mod go.sum`
- Execute: `go mod download` (to restore the module cache state).
- Report the failure to the user, including the build/test output logs.

### Phase 5: Knowledge Persistence
- If the update is successful, use `manage-memory` to log the change.
- **Tagging:** Use `tags: ["dependency-update", "chore"]`.
- This ensures that if the update causes issues later, you can easily trace which dependency version change introduced the regression.
