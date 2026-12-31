---
name: web-research
description: Conduct web research and synthesize external documentation using web search and fetch.
---

## What I do
- Run targeted external discovery and extract only the technical detail the question needs.
- Verify source authority, version, and applicability.
- Reconcile findings with local rules and call out conflicts.
- Persist a research note only when the result must survive the session.

## When to use me
Use when the answer depends on external documentation, library versions, APIs, or standards
that are not present in the local codebase.

## Execution Rules

- **Working artifacts:** **hard constraint** — when persisted, maintain the research
  note at `docs/tmp/YYYY-MM-DDTHHMMSSZ-<topic>-research.md` following
  `agent-dev-env/rules/agent-artifacts.md` §4.

### Phase 1: Targeted Discovery
- **Persistence:** when the result must survive the session, open the research note named
  in Working artifacts before substantive discovery; if the need arises later, open it and
  transfer verified source details immediately.
- **Model role:** primary reasoning model.
- **Tool discipline:** follow `mcp-etiquette.md` for search and fetch; do not restate it here.
- **Substrate:** `websearch` and `web-fetch`; the research note when persisted.
- **Queries:** use specific versioned terms and prefer official documentation, source
  repositories, and vendor release notes.
- **Budget:** stop when the question is answered; the number of searches and fetches is
  driven by the ambiguity, not a fixed cap.

### Phase 2: Source Validation
- Record title, URL, publication or version date, and why the source is authoritative in
  the research note when persisted.
- Prefer primary sources over tutorials and aggregators.
- Confirm the source applies to the project's version; flag when it does not.

### Phase 3: Synthesis and Local Validation
- Summarize only the findings that answer the question.
- **Rules:** compare findings with `agent-dev-env/rules/rules.md` and the project's `rules/`.
- **Conflict:** when external guidance conflicts with local standards, state the conflict and
  the trade-off instead of silently choosing one.
- **Note contents:** record the question, sources, findings, conflicts, and remaining
  uncertainty in a persisted research note; otherwise keep the result in the response.

**Validation and completion**
- Each material claim cites a source with URL and version or date.
- Conflicts with local rules are explicit.
- The answer states what is still uncertain.
- Any persisted research note satisfies `agent-artifacts.md` §4 and does not live in a
  rule or skill.
