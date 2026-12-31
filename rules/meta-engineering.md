# Meta-Engineering & Agent Self-Improvement

This rule owns maintenance of the shared rules and skills: rule and skill authoring,
the `SKILL.md` template, model-role definitions, and self-healing maintenance. Repository
mission and bootstrap safety belong to `AGENTS.md`; routing belongs to `rules.md`;
OpenCode configuration belongs to `.devcontainer/base/opencode.json`; lifecycle and
approval belong to `README.md` and `operator-approval.md`; verification belongs to
`git-workflow.md`, `documentation.md`, and the verification sections of the
lifecycle skills. Do not repeat those facts here.

---

# 1. OpenCode Authoring References

When designing Skills or Rules, align with OpenCode's official behavior:

- https://opencode.ai/docs/
- https://opencode.ai/docs/skills/
- https://opencode.ai/docs/rules/

Do not assume undocumented behavior. Prefer explicit, conservative implementations.

---

# 2. Skills (`skills/`)

Skills define reusable agent capabilities (SOPs) across repositories.

## 2.1 Requirements

- must be self-contained
- must not assume downstream project structure
- must declare shared-substrate requirements
- must not encode business logic
- must follow OpenCode `SKILL.md` format
- must use a lowercase kebab-case ID that matches its directory
- when a skill persists a working document, its Execution Rules must contain
  exactly one top-level, non-fenced `**Working artifacts:**` bullet in the
  Execution Rules preamble before the first phase; the bullet states the artifact
  path and any local existence condition, marks the requirement as a **hard
  constraint**, references `agent-artifacts.md` §4 for maintenance policy, and is
  the only place in the skill that states the artifact path
- must not duplicate a rule; route to the owning rule through `rules.md`
- must clearly define:
  - purpose
  - execution steps
  - validation criteria
  - completion condition

## 2.2 Constraints

Skills are substrate-aware and project-agnostic. They may rely on the tooling shipped by
`agent-dev-env` and the services documented in `web-deploy-env/`, and must declare those
requirements. They must not assume a downstream project's layout, script names, package or
module names, schema, CI provider, deployment target, or domain vocabulary. Stack-specific
commands may appear as labeled examples, not mandatory project commands. Project conventions
belong in the project's `rules/`.

## 2.3 SKILL.md Template

Every skill must follow this exact format:

```markdown
---
name: <skill-name>
description: <one-line description of what the skill does>
---

## What I do
- <concise bullet-list of responsibilities>
- <each bullet is one capability>

## When to use me
<one-to-two sentence guidance on when to invoke this skill>

## Execution Rules
- **Working artifacts:** **hard constraint** — when the skill persists a working document,
  maintain the <artifact> at <path> following
  `agent-dev-env/rules/agent-artifacts.md` §4; state any local existence condition here
  and do not repeat the path or restate policy elsewhere in the skill.
- <specific operational constraints>
- <validation criteria>
- <completion conditions>
```

Files must use YAML frontmatter with exactly `name` and `description` keys, followed by
exactly three sections: "What I do", "When to use me", and "Execution Rules". Section
headers must be exact — no parenthetical variations.

`### Phase N: <name>` subsections are allowed only inside `Execution Rules` for sequential
execution phases. No other H3 subsections; use bold lead-ins or lists elsewhere.

---

# 3. Rule File Format

Every shared rule is plain Markdown (no YAML frontmatter) and follows this shape so rules
stay skimmable and cross-referenceable:

- File names are lowercase kebab-case subject names with `.md`; do not add a `-standards`
  suffix. Rule titles keep their natural subject title.
- One unnumbered `# Title` H1 naming the subject.
- Sequential numbered H1 sections `# N. Title` starting at 1 with no gaps.
- Optional sequential `## N.M Title` subsections under the matching `N`, and optional
  sequential `### N.M.K Title` subsections under the matching `N.M`; no other heading
  levels.
- Ignore headings inside fenced code blocks when applying this grammar.
- Lead with purpose and principles. Put the governing idea, priorities, and core
  principles before detailed procedures, edge cases, and reference material; a reader
  should understand the rule's intent before its mechanics. Do not leave the only
  statement of a principle in a closing summary.
- Prose lines must be at most 100 Unicode code points. The limit exempts blank lines,
  headings, lines inside fenced code blocks, Markdown table rows, and lines containing a
  single non-wrappable token (bare URL, Markdown link destination, or inline code span)
  that by itself exceeds 100 code points.
- Enforced format invariants are the `-standards` filename check, heading grammar and
  numbering, no frontmatter, the 100-code-point prose limit, and exact `rules.md` index
  synchronization. Blank-line spacing, bullet marker choice, `---` separators, and table
  formatting are not enforced by `agent-dev-env/scripts/check-docs.mjs`.
- One blank line around headings, fenced code blocks, and lists; tables for enumerations
  of parallel facts.
- Directive voice ("must", "never"), with the rationale kept short.
- Project-agnostic: no project names, business logic, or repository layouts; stack
  standards for the shared substrate are allowed. The sole exception is naming the two
  foundational submodules, `agent-dev-env` and `web-deploy-env`, because every downstream
  project builds on them.
- When a rule file is added, renamed, or gains a major section, update its line in
  `rules.md`. Every shared rule file other than `rules.md` must appear exactly once in the
  Rule Index.
- Keep each principle in its owning rule or skill; other rules and skills reference it
  instead of restating it (`source-of-truth.md`).

---

# 4. Maintenance and Self-Healing

- Follow `source-of-truth.md` when adding, moving, or removing a rule, skill,
  template, contract, or documented fact. Update the owner first, then consumers,
  checks, and tests in the same change; remove obsolete copies instead of keeping
  compatibility aliases (`migration.md`).
- Keep domain rules and skills within their ownership boundaries. Mission, bootstrap
  safety, routing, configuration, lifecycle, approvals, verification, and migration are
  owned by the files named in this rule's introduction.
- Machine-verifiable structural contracts belong to the shared checker
  (`agent-dev-env/scripts/check-docs.mjs`) and its tests under `agent-dev-env/scripts/tests/`.
  The checker is a verified implementation of the owners, not a second owner. When an
  owner changes its template, rule format, model-role labels, announcement literals, or
  configuration contract, update the checker and its self-consistency tests in the same
  change.
- Subagent dispatch that assigns a persisted working document hands the subagent the
  artifact path and a binding to the `agent-artifacts.md` §4 hard constraint;
  task-specific write restrictions stay in the dispatching skill.

---

# 5. Model Roles

Select models by the role's characteristics, not a fixed ID, except where a skill names
default critics (`review-council`). Those defaults are examples; substitution is explicit,
recorded, and never silent.

- **Primary reasoning:** deep multi-step reasoning and planning, strong repository
  understanding, high SWE-bench Verified or equivalent agentic coding results, large
  context (200k+ preferred), and reliable tool use.
- **Code-optimized:** strong patch generation and tool use, high SWE-bench/agentic results,
  large context (200k+ preferred; 64k minimum for small, localized changes), and enough
  speed for iteration. It must not be the expensive primary reasoning model.
- **Operator-selected:** the operator chooses the model for the task. Apply these role
  characteristics to any delegated task phase rather than assuming an automatic default.
- **Critics:** architecture, edge-case, and systemic lenses; deep reasoning and large
  context (200k+ preferred); prefer different model families for diversity. Never use the
  primary model as a critic.
