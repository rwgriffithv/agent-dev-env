---
name: architect-feature
description: High-level design and planning protocol for complex feature implementation.
---

## What I do
- Break down complex requirements into technical tasks.
- Enforce design consistency with project constraints.

## When to use me
Use before implementing a complex feature or refactor that needs a design, a pattern choice, and a user-approved blueprint before any code is written.

## Execution Rules

### Phase 1: Design Phase
- Request the user's intent. Analyze requirements.
- Use `explore-code` to ensure the new architecture fits existing patterns (don't reinvent the wheel).
- Use `web-research` to search for external documentation or resources on the Internet about the APIs or functionality that may be used.

### Phase 2: Pattern Selection
- Choose a design pattern (e.g., Repository Pattern, Factory, HOC).
- **Justification:** Write a 3-sentence justification for why this approach is better than the alternative.

### Phase 3: The Blueprint
- Create a `docs/tmp/PLAN-<title>.md` file (working material: it persists across rebuilds and is not published documentation).
- Map out the files that need to be created or modified.
- Load and list any rules that apply to this plan (starting from `agent-dev-env/rules/rules.md`).


### Phase 4: Approval
- **Stop.** Present the `docs/tmp/PLAN-<title>.md` blueprint to the user.
- **Requirement:** Do not generate code until the user approves the blueprint.


### Phase 5: Documentation (Replaces Memory)
Keep the working plan in `docs/tmp/`; record the durable design separately:
- **Path:** follow the project's documentation layout (for example, `docs/architecture/`) and `documentation-standards.md`.
- **Filename:** `<kebab-case-feature>.md`; do not prefix it with a date. Record the date in the document header instead.
- **Required Template:**
  - **Date:** When the design was recorded.
  - **Context:** Why we are building this.
  - **Design Decisions:** Trade-offs and patterns used (e.g., Factory, Observer).
  - **Blueprint:** Links to relevant files in `app/`.
  - **Compliance:** Checklist verifying this plan meets project rules.
