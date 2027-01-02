# Rule Loading & Context Routing Policy

This file defines how rules should be interpreted in this system.

Its purpose is to reduce context overload by ensuring rules are applied selectively rather than
treated as a single always-on prompt.

---

# 1. Core Principle

Rules are not a flat checklist.

They are a **retrieval system for reasoning constraints**.

Do NOT treat all rule files as simultaneously active.

Instead, only apply rules relevant to the current task.

---

# 2. Rule Sources

There are two rule sources:

## 2.1 Shared Toolkit Rules

`agent-dev-env/rules/*.md`

- baseline engineering standards
- scripting and infrastructure safety
- general development practices

Stable and reusable across projects.

---

## 2.2 Project Rules

`rules/*.md`

- architecture decisions
- framework conventions
- project-specific constraints
- domain or application logic

These take precedence over shared rules for files the project owns. They do not
override submodule-owned behavior; apply the submodule's own rules to its files.

---

# 3. Rule Usage Policy

## 3.1 No global rule activation

Do not mentally load all rules at once.

This causes:

- context overload
- conflicting instructions
- reduced reasoning quality

Only apply relevant rules for the task at hand.

---

## 3.2 Rule selection

When working:

1. Identify task type (for example): automation/scripting, architecture/design,
   feature work, debugging, refactoring, documentation, review/audit.

2. Identify target and scope:
   - parent project, inside its repository working tree
   - submodules, inside their repository working trees
   - temporary work, outside any repository

3. Select relevant rules:
   - use `agent-dev-env/rules/` for infrastructure, general principles, and work on submodule files
   - use `rules/` for parent-project application work
   - when work spans parent and submodules, apply each set to the files it governs; neither
     overrides the other
   - when work defines, changes, or repeats a fact, contract, schema,
     configuration shape, rule, skill, or documentation claim, include
     `source-of-truth.md`
   - relax repository conventions (layout, docs, commits, tests) for temporary work; safety,
     secrets, and destructive-operation rules always apply

4. Apply only the selected rules.

---

# 4. OpenCode Instruction Injection

OpenCode's instruction sources are owned by `agent-dev-env/.devcontainer/base/opencode.json`.
The policy is that the canonical configuration lists explicit relative path strings, with
no globs, and includes `AGENTS.md` and `agent-dev-env/rules/rules.md`. That keeps the shared
router always injected and makes project instructions explicit.

This rule owns the policy; the configuration owns the list. Bootstrap and force-refresh
behavior belongs to the toolkit README and bootstrap scripts.

---

# 5. Operator Announcements

The agent announces its active skill and selected rules so the operator can see which
constraints are in effect.

- Before substantive work in a skill, announce with the label
  `**Operator announcement:**` and the format
  `Skill: <skill-id> | Rules: <selected-rules>`.
- At every skill invocation or handoff, announce the invoked or handed-off skill and its
  selected rules the same way before it proceeds.
- List only the rules selected for the task.
- Render `<selected-rules>` as a comma-separated list of selected rule filenames
  (project rule paths when applicable), or `none` when no rule applies; keep the
  announcement on one line without links or extra labels.

This rule is the single owner of the announcement contract. Skills and documentation
reference it instead of restating it.

---

# 6. Rule Index

The shared rules directory contains:

| Rule | Applies to |
|---|---|
| `agent-artifacts.md` | Where agents write and maintain artifacts: persistent session state (`.opencode-state/`), disposable scratch (`/tmp/opencode/`), and working documents (`docs/tmp/`), with the general incremental-artifact contract, decision order, UTC timestamp filename prefix, and naming owners |
| `client-ip.md` | Real client IP behind proxies/tunnels: private-peer trust, CF-Connecting-IP at the edge (never X-Forwarded-For), X-Client-IP only for backend-only services, validation |
| `config.md` | Configuration layering, format selection, precedence, secrets, first-boot seeds, validation ownership, contract checks, parent-owned service composition, deployment backup configuration |
| `container.md` | Container images and Compose: users, layers, privileges, filesystem, network exposure, Dockerfile vs. Compose responsibilities, Compose interpolation guards, healthchecks, dev-only agent state |
| `css.md` | Frontend visual standards: visual hierarchy and shared primitives, form/control layout and states, stylesheet ownership and slot hooks, naming, specificity, tokens, responsive layout/media, rendered verification |
| `database.md` | Schema design, naming, current-shape changes, queries, scoped SQLite standards, PostgreSQL requirements, transactions/locks/timeouts, live-settings notifications, initialization, online backups/restores |
| `documentation.md` | Documentation scope and accuracy: documentation ownership, dependency-authoritative documentation flow, submodule ownership, consistency with implementation, Quick Start first, toolkit README contract, project rule index, link and verification checks |
| `env.md` | Environment files: ownership split, naming, required/optional/generated/first-boot values, empty-is-unset, shell overrides, secrets, initialization |
| `git-workflow.md` | Branch, atomic incremental local commit series, unpushed-history squash safety, operator push gate, ignore-pattern, and review conventions |
| `go.md` | Go backend services: stdlib-first, explicit error wrapping, context propagation, dependency injection, package design, concurrency and shutdown, table-driven tests |
| `logging.md` | Service logging: structured stdout output, generic `LOG_LEVEL`, access-log silence, stable fields, privacy, and logging tests |
| `mcp-etiquette.md` | Using MCP tools and external tool servers; database inspection and mutation safety |
| `meta-engineering.md` | Rule and skill authoring and format, the `SKILL.md` template, model roles, and self-healing maintenance |
| `migration.md` | Migration policy: principled breaking changes; no lifecycle migration or compatibility logic; current-shape backups |
| `operator-approval.md` | Operator approval gates: stop conditions, question format, approval records, and statuses for design, review, implementation, and audit |
| `resource-protection.md` | Server-owned rate limiting and capacity protection: authority, key selection, bounded state, HTTP/WebSocket response contracts, ownership, and verification |
| `scripting.md` | Shell scripts: strict mode, script shapes, shared libraries, script directory layout/imports, ShellCheck, idempotency, safety guards, consumer-config pass-through |
| `seeding.md` | General service initialization: schema/settings self-init, initial content/accounts, idempotency, one-shot jobs, credentials, failure semantics, no migration logic in seeding, storage, testing |
| `shell-output.md` | Agent shell output capture: retain full output only when needed, bound noisy commands, preserve exit status, and limit token and disk consumption |
| `simplicity.md` | Simplicity and lifecycle: match guarantees to teardown, best-effort operations, one owner per cleanup, dead code and compatibility shims, speculative machinery, defensive-check boundaries |
| `source-of-truth.md` | Cross-cutting ownership: one authoritative owner per fact, contract, rule, or document claim; references instead of restatements; generated-copy and check verification; conflict resolution; design, review, and audit enforcement |
| `typescript.md` | TypeScript web applications: strict types, runtime boundary validation and mapping, explicit UI state and form contracts, code structure/readability, bounded external calls, unit/boundary testability |
| `vue.md` | Vue 3 SPAs (Vite, Pinia, Vue Router): SFC structure, view/form composition and UI state rendering, feature/API/store boundaries, Pinia setup stores, router guards, accessibility, async lifecycle, component/E2E testing |

Project rules live in the project's own `rules/` directory; its `AGENTS.md` contains a
`## Project Rules` section that links every rule file exactly once.
