---
name: audit-code-quality
description: Proactive scan of a codebase for security, linting, architectural integrity, and coherence across code and documentation.
---

## What I do
- Run static analysis tools to identify technical debt, security vulnerabilities, and logic smells.
- Review code for internal coherence across logic, architecture, and style.
- Review documentation for coherence with the code and with other documentation.

## When to use me
- After a large refactor or feature addition.
- Before a release or a series of commits.
- During "Friday maintenance" tasks to clean up technical debt.

## Execution Rules

### Phase 0: Rule Context
- Read the shared rule index (`agent-dev-env/rules/rules.md`) plus the project's own `rules/` directory, and load only the rules relevant to the code and documentation being audited.
- Apply them as constraints, not a checklist: each finding should name the rule it violates, when one applies.
- Relevant rules commonly include `documentation-standards.md`, `env-standards.md`, `database-standards.md`, `migration-standards.md`, `container-standards.md`, `scripting-standards.md`, and `git-workflow.md`.

### Phase 1: Static Analysis
- Run project-standard linting, type checking, and security tools; use the toolchain that matches the stack.
- **TypeScript/Node:** `npm run lint`, `npm run typecheck`, `npm audit` (plus the project's formatter check).
- **Go:** `gofmt -l .` (or `goimports -l .`) for formatting drift, `go vet ./...`, `staticcheck ./...`, `golangci-lint run ./...`, and `govulncheck ./...` for known vulnerabilities.
- **Runtime checks (where the project supports them):** `go test -race ./...` for Go; the project's unit/integration suite for any stack.
- Capture the output and parse it for high-severity issues.

### Phase 2: Coherence Review

**Code**
- **Logic:** the same concept is implemented one way; no duplicated or divergent logic; consistent error handling, validation, and return shapes; no dead or unreachable paths.
- **Architecture:** boundaries and layering are respected; one mapping point per entity; dependencies point in one direction; submodule and service boundaries are not crossed ad hoc.
- **Lifecycle:** no migration logic, legacy-schema handling, or compatibility shims in the application, scripts, or containers (see `migration-standards.md`).
- **Style:** naming, file layout, and patterns match the surrounding code; no mixed conventions for the same job.

**Documentation** (per `documentation-standards.md`)
- Each fact has one source of truth; documents reference it instead of repeating it.
- Submodule documentation stays scoped to its submodule; parent documents do not restate or override it.
- Documentation does not contradict the implementation, and does not present removed or planned behavior as current.
- Documents do not contradict each other; stale paths, links, names, and examples are flagged.
- Plan and future-design documents are clearly marked as such.

### Phase 3: Prioritization
- Group issues by severity:
    - **High:** Security vulnerabilities, runtime crashes, documentation that contradicts behavior in a way that risks data loss or misconfiguration.
    - **Medium:** Inconsistent logic or architecture, deprecated syntax, contradictory documentation.
    - **Low:** Isolation, robustness, or minor correctness gaps that do not break behavior.
    - **Nit:** Naming, formatting, minor documentation gaps.

### Phase 4: Remediation Strategy
- **Crucial:** Never fix more than 5 issues in a single commit.
- If an issue is "architectural" (e.g., deeply coupled components), do not fix it immediately. Use `architect-feature` to plan a refactor instead.

### Phase 5: Reporting (Replaces Memory)
Create a formal report file (working material: it persists across rebuilds and is not published documentation):
- **Path:** `docs/tmp/YYYY-MM-DD-audit-report.md`
- **Required Template:**
  - **Scope:** Files/modules audited.
  - **Rules applied:** The agent-dev-env rules loaded for this audit.
  - **Summary:** High/Medium/Low/Nit severity count.
  - **Findings:** Bulleted list of specific issues (file + line + nature).
  - **Coherence:** Code and documentation inconsistencies, with the source of truth each one violates.
  - **Recommendations:** Actionable next steps for the next refactoring sprint.
