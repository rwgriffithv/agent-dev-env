# Scripting & Automation Standards

This document defines general best practices for writing reliable Bash scripts in any environment that uses AI-assisted or automated development workflows.

These standards apply to all scripts intended for automation, infrastructure management, or development tooling.

---

# 1. Safety First

All scripts must begin with:

```bash
set -euo pipefail
```

This ensures:

* immediate failure on errors
* prevention of undefined variables
* safer pipeline execution

Scripts must never silently ignore failures.

---

# 2. Idempotency (Critical Requirement)

Scripts must be safe to run multiple times without causing unintended side effects.

They must:

* not duplicate files, symlinks, or configuration
* not corrupt existing state
* converge toward a stable final state

When modifying filesystem state:

* check existence before creating resources
* overwrite explicitly and safely when necessary
* prefer `ln -sfn` for symlinks
* avoid unconditional `rm -rf` unless explicitly guarded

Idempotency ensures scripts are safe in CI, containers, and bootstrap environments.

---

# 3. Non-Destructive Behavior

Scripts must never permanently destroy or silently overwrite important data.

Avoid modifying without explicit intent:

* project source code
* configuration files
* environment variables or secrets
* user-managed directories

If destructive operations are required:

* require explicit confirmation or flags
* log clearly what will be removed or replaced
* prefer backup-before-replace patterns

---

# 4. Environment Assumptions & Portability

Assume a Linux-like environment unless explicitly stated otherwise.

Guidelines:

* Use `#!/usr/bin/env bash` or `#!/bin/bash`
* Prefer POSIX-compatible constructs where reasonable
* Avoid platform-specific utilities unless required
* Assume standard GNU coreutils are available in development environments

Do not over-optimize for portability unless needed.

---

# 5. Error Handling & Observability

Scripts must provide clear and actionable feedback.

* Use descriptive `echo` messages for major steps
* Send error messages to `stderr` (`>&2`) when appropriate
* Avoid silent failures or suppressed errors

Example:

```bash
echo "❌ Operation failed: unable to create directory" >&2
```

---

# 6. Permissions & Executables

When creating or modifying executable scripts:

* ensure correct permissions using `chmod +x`
* do not assume Git preserves executable flags across environments
* explicitly set permissions when generating scripts in automation

---

# 7. Filesystem Operations

All filesystem operations must be deterministic and explicit.

Guidelines:

* prefer explicit paths over relative assumptions
* avoid hidden side effects or implicit state changes
* avoid recursive deletions unless strictly required and guarded

For symlinks:

* prefer `ln -sfn` for safe replacement behavior
* verify target paths before linking when possible

---

# 8. Logging & Readability

Scripts should be readable during execution.

Recommended practices:

* prefix major steps with clear markers (`🚀`, `✓`, `❌`)
* group operations into labeled sections for complex scripts
* avoid overly compressed one-liners for critical logic
* ensure output is understandable without reading the source

---

# 9. Bootstrap & Automation Safety

In automated environments (CI, containers, dev tooling):

* scripts must remain backward-compatible when possible
* changes should be additive rather than breaking
* avoid assumptions about prior state unless explicitly validated
* do not run schema or data migrations from scripts; migration tooling is separate (see `migration-standards.md`)

---

# 10. Static Analysis

All shell scripts must pass ShellCheck before being committed.

Run:

```bash
shellcheck -x path/to/script.sh
```

Requirements:

* use `-x` so sourced files are analyzed too
* zero findings: fix the script instead of suppressing warnings
* if a suppression is unavoidable, use a targeted `# shellcheck disable=SC####` with a justification comment
* run the same check locally that CI runs; do not rely on CI to catch findings

ShellCheck is provided by the shared development container. Other languages should use their ecosystem's standard linter and type checker.

### Sourcing Operator Env Files and SC1091

Scripts commonly load operator configuration with a guarded source:

```bash
set -a
# Guarded source; following scripting standards.
# shellcheck disable=SC1091
[[ -f .env ]] && . .env
set +a
```

This pattern is the approved way to source `.env`:

* Sourcing executes the file, so only source **operator-provided, gitignored** files (mode `600`, see `env-standards.md`) — never committed project files. Guard the source with an existence test and scope exports with `set -a`/`set +a`; absence must be a no-op in every environment.
* The `# shellcheck disable=SC1091` directive goes **directly above the guarded source line**, bare (code only — trailing prose breaks directive parsing), with a one-line pointer justification above it (`# Guarded source; following scripting standards.` — no section numbers, so rule reorganizations never stale the comment). Keep script comments as pointers to this rule, never restatements of it: the rule is the single source of truth, and copied rationale in every script drifts. This is the one routinely justified suppression: an operator `.env` does not exist in CI checkouts, and a CI run without `-x` cannot follow it — the note would fail every clean-checkout run. The same applies to system data files sourced as data (e.g. `/etc/os-release` after an existence check).
* Suppress narrowly: one code, one line, one known literal filename. No file-wide or repo-wide disables (including `.shellcheckrc` `disable=` lines) — a genuinely missing source elsewhere must still fail. Do not add trailing prose after the directive code on the same line; put the justification above it.
* Scripts must pass **both** invocations: plain `shellcheck script.sh` in a clean checkout with no `.env` present, and `shellcheck -x script.sh` where the file exists (followed and analyzed normally — the directive only silences the not-following note). Do not commit a dummy `.env` (or `.env.ci` copied into place) to satisfy ShellCheck; absence is handled by the guard, and a committed `.env` is an env-standards violation waiting to leak a real secret.
* Keep CI parity: if CI runs a different ShellCheck version or without `-x`, simulate that exact invocation (clean directory, no operator files) before committing changes to source lines.

---

# 11. Core Principle

Scripts should behave as:

> deterministic transformations from an unknown state → a known good state

They must be safe to run in development, CI, and automated bootstrap environments without requiring manual intervention.
