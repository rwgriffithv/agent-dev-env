# Documentation Standards

These rules define how documentation is written, scoped, verified, and maintained.

Documentation is part of the system it describes. It must be accurate,
scoped, verified, and non-redundant: a description of the repository it
belongs to, no contradictions with the implementation, and examples and links
that are proven to work.

---

# 1. Single Source of Truth

Apply `source-of-truth.md` to every documentation claim. In
documentation:

- Keep documentation sources nearby and unique: no overlapping documents maintain
  the same information.
- When two documents disagree, reconcile them in the same change: at least one is
  wrong.
- **Configuration tables:** the `.env*.example` files own variable names and
  their defaults; Compose files and Dockerfiles own build args and
  interpolation. READMEs and architecture docs link to those files instead of
  restating the lists. A doc may explain a variable's purpose, but not maintain
  a second default table. Configuration layering and format selection are owned
  by `config.md`.

---

# 2. Scope and Ownership

- Documentation stays within the scope of the repository that owns it.
- Dependency documentation is the source of truth for the dependency: its implementation,
  configuration, interfaces, recommended/required patterns, and general usage. This includes
  shared toolkits and submodules.
- Consuming repositories reference dependency documentation. They do not duplicate it, summarize it
  away, or override it.
- If a consuming repository's document conflicts with dependency documentation, the dependency
  documentation wins for facts and patterns owned by the dependency.
- Consuming repositories document only their local integration, decisions, examples, and usage.
- Follow the repository's existing structure and naming; do not introduce alternative canonical
  paths.
- Do not mix host, container, and service contexts without labeling each step.

## 2.1 Documentation Flows Up From Dependencies

Documentation authority flows logically upward through the dependency graph: a dependency defines
the general contract and pattern, and each consumer references it and documents only its own
application of it.

- Put a recommended or required pattern in the dependency that owns it, once, as a generic
  contract. Consumers that follow the pattern link to that owner instead of restating the policy
  or maintaining parallel instructions.
- A dependency repository must remain agnostic about its consumers: do not name, enumerate, or
  describe specific downstream or parent projects, per-consumer configurations, or consumer-owned
  UI, state, or routes in dependency documentation. Prefer "consumer project" (or "consuming
  app/project") for clarity; generic role terms such as "parent", "parent project", and
  "consumer project" are acceptable synonyms that mean the consuming project as a role.
  Generic consumer-project architecture guidance and structural recommendations are allowed.
- Document consumer-specific integration, values, and examples in the consuming repository. If a
  dependency pattern needs a local explanation, state only the local application or consequence and
  link to the owning pattern.
- When consolidating repeated guidance, move the shared pattern down to its owning dependency and
  leave references in each consumer; do not maintain one copy in the dependency that lists every
  consumer variant.
- Ownership and reference discipline are governed by `source-of-truth.md`.

---

# 3. Consistency With Implementation

- Documentation must not contradict the current implementation.
- Describe what the system does today, not what it used to do or might do later.
- Do not document removed behavior, old layouts, or backwards compatibility the code no longer
  provides.
- Record breaking changes in the plan or report (`migration.md`); do not add
  migration or compatibility guides.
- Plan and future-design documents are the only exception. Mark them explicitly as plans and keep
  them separate from current-behavior documentation.
- When documentation and implementation differ, fix the documentation or the implementation in the
  same change.
- Incorrect documentation is worse than missing documentation.

---

# 4. Match the Document to Its Purpose

Use one primary mode per document:

- **Tutorial** - a guided learning path for a newcomer.
- **How-to guide** - steps that accomplish a specific goal.
- **Reference** - complete, factual description of interfaces, options, and behavior.
- **Explanation** - background, rationale, and design decisions.

This is the Diátaxis distinction. Do not mix modes without a clear reason; move unrelated content to
the document that owns it.

---

# 5. User-Centric Structure

- Answer "How do I start?" before explaining architecture.
- Every primary document includes a Quick Start: minimal, executable steps that assume no prior
  context.
- Make content skimmable: descriptive headings, meaningful link text, and the key concept first in
  each paragraph or list item.
- Put background and design details after usage instructions.

---

# 6. Copy-Paste Examples

- Examples are complete, tagged, and real. Avoid pseudocode and partial snippets unless the context
  requires them.
- Every command is executable as written in the environment it claims.
- Show expected output when it helps a reader confirm success.
- Prefer a few common workflows over an example for everything.

---

# 7. Environment Clarity

- Distinguish host steps from container or runtime steps, and label them explicitly.
- State which environment each command runs in and what it assumes is installed.
- Do not mix contexts within a single procedure.

## 7.1 Toolkit README Contract

Each toolkit README states:

- the canonical lifecycle order and which script owns each stage;
- which artifacts bootstrap symlinks or copies, including the default mode and
  `--copy` behavior (executable lifecycle scripts and shared skills are always
  symlinked);
- the facade's command list, if the toolkit provides one;
- env-file ownership and that the `.env*.example` files are the authoritative
  variable lists.

Link cross-cutting design records instead of duplicating the owner table.

---

# 8. Verification and Proof of Correctness

Documentation is verified like code:

- Run every command and example as written; fix or remove anything that fails.
- Never document a workflow you have not executed or otherwise verified.
- Resolve every link, anchor, and cross-reference. Run the shared checker from the
  workspace root: `node agent-dev-env/scripts/check-docs.mjs --root .`. It checks
  local links (including tracked `web-deploy-env` Markdown), anchors, section
  references, shared-rule format, project rule indexes, skill templates, and the
  canonical OpenCode instruction contract; CI and the lifecycle skills run it
  when documentation, rules, or skills change.
- Review documentation against the implementation in the same change that alters behavior.
- If a claim cannot be verified, mark it as unverified or remove it. Do not present guesses as
  facts.
- Check ownership and check maintenance belong to
  `source-of-truth.md` §4 and §5; update the checker or tests in the
  same change when a machine-verifiable contract changes.

---

# 9. Narrow, Actionable Content

- Document what a reader needs to use or maintain the system.
- One topic per document; one canonical document per topic.
- Prefer short, directive prose over speculative or historical explanation.
- If a detail belongs to another document or repository, link to it.
- Keep links and relative paths valid.

---

# 10. Maintenance

- Documentation is part of every change that alters behavior, configuration, or interfaces.
- Remove stale content instead of annotating it.
- Do not duplicate documentation in code comments. Keep comments local to the code they explain.
- Keep documentation discoverable: link it from where a reader will look for it.
