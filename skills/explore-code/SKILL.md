---
name: explore-code
description: Research and verify concepts across documentation and source code in the repository.
---

## What I do
- Map directory structure, trace dependencies, and verify implementation details.
- Answer "how" and "why" questions with file and line evidence.
- Flag discrepancies between documentation and behavior, and state uncertainty.

## When to use me
Use to locate implementations, understand dependency chains, or verify code patterns before
designing or changing them.

## Execution Rules

- **Operator announcement:** announce `Skill: explore-code | Rules: <selected-rules>` at entry
  before substantive work, and announce every invoked or handed-off skill and its rules the
  same way before it proceeds; list only rules selected for the task.

### Phase 1: Source Discovery
- **Model role:** primary reasoning model; prefer deep reasoning and large context (200k+).
- **Substrate:** the shared rule router; the project's source tree and search tooling.
- **Docs:** find README files, `docs/`, and relevant Markdown without scanning dependencies.
- **Code:** search the project's source files with the project's search tooling. Go examples:
  `go list ./...` enumerates packages and `go doc <pkg> <Symbol>` reads an API. These are
  examples; use the language's equivalent when it differs.
- **Constraint:** do not guess file locations; use search output.

### Phase 2: Contextual Analysis
- Read the identified files; trace the call path and data flow that answer the question.
- **Rules:** route through `agent-dev-env/rules/rules.md` and the project's `rules/`; load
  only the rules that govern the files in scope. Do not assume a per-directory `rules/` file.
- **Boundaries:** note the module, service, or package boundary the implementation crosses.

### Phase 3: Synthesis
- Answer the question with concrete file and line evidence.
- **Validation:** state any discrepancy between documentation and code, and any uncertainty
  or unverified assumption.
- **Completion:** the answer names the relevant paths, the behavior found, and the limits of
  the investigation.

**Validation and completion**
- The answer is supported by file and line evidence, not assumption.
- Selected rules are named when they constrain the conclusion.
- Discrepancies and uncertainty are explicit.
- No files were modified.
