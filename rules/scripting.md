# Scripting & Automation Standards

This document defines general best practices for writing reliable Bash scripts in any environment
that uses AI-assisted or automated development workflows.

Scripts must behave as deterministic transformations from an unknown state to
a known good state, and must be safe to run in development, CI, and automated
bootstrap environments without manual intervention. These standards apply to
all scripts intended for automation, infrastructure management, or development
tooling.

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

Scripts must never silently ignore failures. This requirement applies to entry
scripts (stage scripts, operational tools, orchestrators, and facades). Sourced
libraries under `scripts/lib/` are function-only and never change caller shell
options; see §13.

**Safety guards must match the actual privilege and trust boundary.** A script runs as the invoking
user; a `.env` owned by that user is configuration, not an attacker. Validate the few shapes a typo
can turn destructive (filesystem root, home directory, project root, project source) instead of
enumerating system paths the user cannot modify anyway. Keep the guard small, user-scoped, and
documented with that rationale.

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

Operational tools such as backup and restore are repeatable but not necessarily
convergent: a backup creates a new archive on every run, and a restore is a
one-way action guarded by explicit safety checks for current-shape recovery.
Classify them with §12 rather than forcing stage-script semantics on them.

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
* Quote variable expansions and paths (`"${VAR}"`, `"$dir/file"`); unquoted expansions are
  word-split and glob-expanded. Quote `.env` values that contain spaces or shell metacharacters.
* **Principled exception — deliberate word splitting:** a variable that is intentionally a command
  plus arguments, or a list of flags, must be split on purpose. Model it as an array, which keeps
  the intent explicit and satisfies the quoting rule:

  ```bash
  compose_cmd=(docker compose)
  "${compose_cmd[@]}" up -d

  flags=()
  [[ "$force" == true ]] && flags+=(--force)
  command "${flags[@]}"
  ```

  If an array is genuinely impossible (for example, reusing a command string that is already
  joined), add a local `# shellcheck disable=SC2086` with a one-line reason. Never disable SC2086
  globally or unquote arbitrary data.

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

For changing directories:

* use `pushd`/`popd` instead of `cd` when a script must change its working directory, and restore
  the caller's directory before exit (for example with a `trap ... EXIT`). Reserve plain `cd` for
  subshells used only to resolve a path (`dir="$(cd -- "$dir" && pwd)"`) and for scripts whose
  explicit purpose is to change the caller's directory.

---

# 8. Logging & Readability

Scripts should be readable during execution.

Recommended practices:

* prefix major steps with clear markers (`🚀`, `✓`, `❌`)
* group operations into labeled sections for complex scripts
* avoid overly compressed one-liners for critical logic
* ensure output is understandable without reading the source

## 8.1 Shared Logging

Lifecycle scripts source `web-deploy-env/scripts/lib/logging.sh` and use
`info`, `success`, `warn`, `fail`, and `section`; do not copy the colored block
into a script. Warnings and failures go to `stderr`; color is disabled when the
target stream is not a terminal or `NO_COLOR` is set; `fail` exits `1`.

Two exceptions are explicit and local:

* an orchestrator that runs before submodules are available keeps a minimal
  local logger;
* operational tools such as backup/restore keep a prefixed logger when their
  output is consumed by cron or an operator's log.

Document either exception in the script; do not create a third logging style.

---

# 9. Bootstrap & Automation Safety

In automated environments (CI, containers, dev tooling):

* target the current interface and data/configuration shape; breaking script changes
  are normal when they improve safety or clarity
* update every affected caller, configuration, and documentation in the same change;
  never keep compatibility, version-safety, or fallback paths
* avoid assumptions about prior state unless explicitly validated against the current contract
* never run migration or old-backup-restore logic from scripts
  (`migration.md`)

## 9.1 Lifecycle State vs. Shell Overrides

Bootstrap and lifecycle commands often run from different shells. Generate and
persist durable configuration and secrets in the owning env file; never copy a
shell export into the file, and never assume an export survives to the next
command. A shell value is a per-invocation override, not storage.

`env.md` §7 owns the data contract; this section defines only the
script-side behavior.

## 9.2 Consumer Configuration Pass-Through

Follow `config.md` §7 for validation ownership. A lifecycle script
passes consumer-owned configuration through; it does not preflight required
values, formats, ranges, enumerations, token/secret presence, or placeholder
lists that belong to an application or service.

- Keep only guards required by script logic, host/filesystem safety, or
  deployment/project identity and path invariants (for example a non-empty
  domain needed to derive a Compose project name, a safe workspace segment, or
  a validated host data directory).
- Do not synthesize inert placeholder values to satisfy Compose guards. Leave
  consumer-owned values empty so the consuming process reports its own
  authoritative error; required template fields ship empty
  (`env.md` §4.1).
- A shell export is a per-invocation override. Do not reject it because it
  differs from an env-file value, and never copy it back into the file; see
  `env.md` §7 for the data contract.
- Bootstrap may warn about values the operator still needs to set, but
  warnings never fail the script and never use a placeholder list.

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
* if a suppression is unavoidable, use a targeted `# shellcheck disable=SC####` with a justification
  comment
* run the same check locally that CI runs; do not rely on CI to catch findings

ShellCheck is provided by the shared development container. Other languages should use their
ecosystem's standard linter and type checker.

## 10.1 Sourcing Operator Env Files and SC1091

Scripts commonly load operator configuration with a guarded source:

```bash
set -a
# Guarded source; following scripting standards.
# shellcheck disable=SC1091
[[ -f .env ]] && . .env
set +a
```

This pattern is the approved way to source `.env`:

* Sourcing executes the file, so only source **operator-provided, gitignored** files (mode `600`,
  see `env.md`) as configuration — never committed project configuration or templates. Trusted
  repository libraries are loaded by path with a static `source=` directive under §13. Guard the
  operator source with an existence test and scope exports with `set -a`/`set +a`; absence must be
  a no-op in every environment.
* The `# shellcheck disable=SC1091` directive goes **directly above the guarded source line**, bare
  (code only — trailing prose breaks directive parsing), with a one-line pointer justification above
  it (`# Guarded source; following scripting standards.` — no section numbers, so rule
  reorganizations never stale the comment). Keep script comments as pointers to this rule, never
  restatements of it: the rule is the single source of truth (`source-of-truth.md`), and
  copied rationale in every script drifts. This is the one routinely justified suppression: an
  operator `.env` does not exist in CI checkouts, and a CI run without `-x` cannot follow it — the
  note would fail every clean-checkout run. The same applies to system data files sourced as data
  (e.g. `/etc/os-release` after an existence check).
* Suppress narrowly: one code, one line, one known literal filename. No file-wide or repo-wide
  disables (including `.shellcheckrc` `disable=` lines) — a genuinely missing source elsewhere must
  still fail. Do not add trailing prose after the directive code on the same line; put the
  justification above it.
* Scripts must pass **both** invocations: plain `shellcheck script.sh` in a clean checkout with no
  `.env` present, and `shellcheck -x script.sh` where the file exists (followed and analyzed
  normally — the directive only silences the not-following note). Do not commit a dummy `.env` (or
  `.env.ci` copied into place) to satisfy ShellCheck; absence is handled by the guard, and a
  committed `.env` is an env rule violation waiting to leak a real secret.
* Keep CI parity: if CI runs a different ShellCheck version or without `-x`, simulate that exact
  invocation (clean directory, no operator files) before committing changes to source lines.

---

# 11. Argument Parsing

Every script that accepts flags must parse the whole argument list with the same
loop shape, so flags can appear in any order and unknown input fails loudly:

```bash
usage() {
    cat <<EOF
Usage: script.sh [options]

Options:
  --flag      Description
  -h, --help  Show this help
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --flag)
            FLAG=true
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            printf 'Unknown option: %s\n' "$1" >&2
            exit 1
            ;;
    esac
    shift
done
```

Requirements:

* `-h`/`--help` prints the usage block and exits `0`.
* Unknown options fail with a message on `stderr` and a non-zero exit.
* Extra positional arguments are either consumed deliberately or rejected.
* Do not inspect only `$1`; parse the whole list so flags can appear in any order.

---

# 12. Script Shapes

Classify a script before changing it:

| Shape | Contract | Repeatability |
|---|---|---|
| **Stage script** | One lifecycle stage. Callable by an orchestrator, CI, or a human. No hidden ordering. | Convergent: a second run makes no unintended state change. |
| **Operational tool** | Explicit operator action with its own safety guards. Not part of setup/deploy. | Repeatable but not convergent: backup creates a new archive; restore is one-way current-shape recovery and requires guarded, empty targets. |
| **Stack facade** | One optional, self-contained stack with a multi-command UX. Delegates work to libraries and stage scripts. | Command-specific; state-changing commands converge, read-only commands do not change state. |
| **Orchestrator** | Ordered delegation only. Resolves entry points and invokes them in dependency order. | Convergent by delegation; never reimplements idempotency. |

Argument UX follows the shape. A stage script, operational tool, or
orchestrator has one operation per invocation and accepts `--flags` that modify
it; it does not grow bare subcommands. A stack facade selects its operation with
a first-token `<command>` (§17). Flags select *how* one operation runs; commands
select *what* runs.

A stage script does not assume it is called by the orchestrator. The
orchestrator does not embed stage logic.

---

# 13. Shared Libraries

Shared toolkit libraries live in the owning toolkit's `scripts/lib/` (in this
project, the cross-toolkit libraries are under `web-deploy-env/scripts/lib/`).
`agent-dev-env` scripts may source those libraries; both submodules must be
checked out. `agent-dev-env/scripts/lib/paths.sh` is the single resolver for
that dependency.

* Libraries define functions only. No top-level execution, variable or constant
  assignments, source-time command substitutions, `set -e` changes, or side
  effects at source time; the caller keeps `set -euo pipefail`. Compute helper
  paths inside the function that uses them.
* A library that logs requires the shared logger; document its dependencies in
  the file header. Keep pure parsers/loaders free of logging and write layers
  separate from read layers: `env.sh` is the read-only parser/loader, while
  `env-init.sh` owns writes and generation.
* The caller passes its own context: file paths, project identity, and command
  arrays. A library must not infer the project root or Compose project from the
  current working directory.
* Keep static `# shellcheck source=` directives for every sourced library so
  `shellcheck -x` follows it. The dynamic choice of a library directory does
  not replace the static directive.
* A toolkit that sources a sibling toolkit's libraries uses one resolver with
  one actionable error message. Check the requested libraries, not a hardcoded
  superset, so version skew names the missing file.
* Shared helpers do not call `exit` from inside command substitution; `fail`
  inside `$(...)` only exits the subshell. Call guards directly.

## 13.1 Script Subdirectories and Imports

Organize a toolkit's `scripts/` tree by role, with names that make the roles
distinct:

* **Entrypoints:** lifecycle stages, operational tools, facades, and
  orchestrators live at `scripts/` top level or in a mode/domain subdirectory
  (for example `scripts/k3s/`). They remain executable and own strict mode and
  their own argument parsing.
* **Libraries:** function-only shared shell libraries and small stdlib Python
  helpers live in `scripts/lib/` under §13. Do not place executable
  validators, tests, or standalone entrypoints in `lib/`.
* **Validators:** standalone current-state validators live in
  `scripts/validators/`. They validate current inputs, renders, required
  current files, and structural contracts and may be invoked by CI,
  orchestrators, or operators. They are not regression tests and must not be
  repository migration/history scanners (`migration.md`).
* **Tests:** regression/self-tests live in `scripts/tests/`, with fixtures under
  `scripts/tests/fixtures/` when needed. Tests verify libraries, scripts, and
  validators and may invoke validators; validators must not invoke tests.
* Avoid ambiguous sibling directory names that imply the same role (for
  example `checks/` alongside `tests/`). Prefer purpose names such as
  `validators/` and `tests/`. Directory renames are current-shape changes:
  update callers, CI globs, package entries, tests, and documentation together;
  do not keep compatibility wrappers, symlinks, or fallback aliases.
* Resolve imports from the script's own location (`BASH_SOURCE[0]`) or an
  explicit toolkit/project root passed by the caller; never rely on the current
  working directory. Use explicit paths and static `# shellcheck source=`
  directives for every sourced library, and keep one resolver per
  cross-toolkit dependency (for example `agent-dev-env/scripts/lib/paths.sh`
  for `web-deploy-env/scripts/lib/`). Tests source the same owning libraries as
  the code under test instead of duplicating helper logic; invoke Python helpers
  by explicit path from their owning toolkit, not via `sys.path` or cwd
  assumptions.

---

# 14. Compose Identity

Every script that calls Docker Compose builds one pinned command array:

```bash
compose_cmd=(
  docker compose
  -p "$PROJECT_NAME"
  -f "$PROJECT_DIR/docker-compose.yml"
  --project-directory "$PROJECT_DIR"
  --env-file "$PROJECT_DIR/.env"
)
```

* `-p` is the single project identity. Do not also export
  `COMPOSE_PROJECT_NAME`; it is lower precedence and creates a second identity
  source. Export values only because the Compose file interpolates them in
  `name:` or labels.
* Use absolute paths for `-f`, `--project-directory`, and `--env-file`.
  Compose resolves a relative `--env-file` against the current working
  directory, and relative paths in the Compose file follow the project
  directory.
* Teardown is the one exception to the env-file rule: if the env file may be
  lost, omit `--env-file` when it is absent, but keep `-p`, `-f`, and
  `--project-directory` pinned.
* Pass the array to shared helpers (for example a health wait); helpers do not
  rebuild or infer the command.
* Verify that the Compose file exists and point the operator at the bootstrap
  script when it is missing.

---

# 15. Env-File Initialization

`env.md` owns the data contract; this section owns the script-side
behavior. The parent additive step in §15.1 is the only exception to
copy-on-create.

* Toolkit bootstrap: copy the matching `<file>.example` only when the real file
  is absent. Never overwrite, modify, merge, migrate, or repair an existing
  real file.
* For co-owned `.env.app` and `.env.seed` creation, copy the toolkit template
  and parent example guidance verbatim in order: `.env.app` uses the toolkit
  template followed by the parent `.env.example` when present; `.env.seed`
  uses the parent `.env.seed.example` when present and otherwise falls back to
  the toolkit template.
* An active (uncommented) assignment in an example is required and ships
  empty. Never put a plausible placeholder in a required assignment: it can
  pass a non-empty check and reach a service as if it were real configuration.
  Copy the example bytes verbatim into the new file; the script does not
  rewrite, blank, or filter active values. Full-line comments and commented
  examples are preserved. Optional and generated values stay commented.
* The write helpers are `random_hex`, `persist_env_value`, `ensure_env_secret`,
  `init_env_file_from_example`, `init_env_file_from_examples`, and
  `append_missing_env_keys` in `env-init.sh`; `env.sh` stays the read-only
  parser/loader.
* Generate a missing secret only when the key is absent or empty. Fill an
  active empty assignment, otherwise the first commented `# KEY=` assignment,
  otherwise append.
* Create the file atomically in the same directory, enforce mode `600`, and
  fail loudly if the mode cannot be enforced.
* `--force` never overwrites, modifies, or deletes an env file. It may replace
  project-owned templates and rebuild images.
* Machine-generated single-line values (hex secrets, slugs) are the expected
  input to the writer. Values needing spaces, `#`, or `$` are quoted by the
  caller.

## 15.1 Parent Additive Initialization

Fresh `.env.app` and `.env.seed` files already include the parent example
guidance through toolkit creation. The parent-owned step described in `env.md`
§4.2 may add newly introduced missing active keys from the parent's matching
example to existing `.env.app` and `.env.seed` files:

* read keys with the shared `env.sh` parser (`parse_env_line`), so `export`,
  leading whitespace, comments, and empty values agree with every other
  consumer;
* add only keys that are absent; never change an existing value, comment, or
  order;
* append empty assignments and handle a missing final newline safely;
* write one temporary file in the same directory and replace atomically; enforce
  mode `600` even when no key is added;
* be idempotent and fail loudly when the real file or example is missing;
* call `append_missing_env_keys <example> <target>` in `env-init.sh`; do not
  reimplement parsing, grep, or sed in the caller;
* never add a key that is already defined in the other file (`.env.app` vs
  `.env.seed`), because the seed job loads both and the later file wins.

---

# 16. Copy vs Symlink

`--copy` applies only to declarative artifacts that bootstrap syncs to the
project root: Compose files, reverse-proxy configuration, `.dockerignore`,
devcontainer templates, and a default Dockerfile only when the project has not
selected or created one. Those artifacts are symlinked by default and copied
with `--copy`. `--force` may replace synced templates, but a project-owned
Dockerfile selection and app-owned route policy are never overwritten.
Executable lifecycle scripts and shared skills are always symlinked. Env files
are created from examples, not treated as copyable lifecycle artifacts.

Copying a script forks security-sensitive logic and silently stops receiving
fixes. Keep one implementation in the toolkit and invoke it through the link or
path.

---

# 17. Subcommand Dispatch

A stack facade parses the first token as a command; the remaining arguments
belong to that command. It supports `help`, `-h`, and `--help`, prints usage and
exits non-zero on an unknown command, and validates per-command arity. A facade
delegates to libraries and stage scripts; it does not reimplement them. Do not
mix the facade's command dispatch with the flag loop in §11.
