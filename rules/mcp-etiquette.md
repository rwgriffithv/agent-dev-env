# MCP Etiquette & Tool Usage Guidelines

This document defines how to efficiently use MCP tools (search, web-fetch, playwright).

MCP tools are expensive external system calls. Skills are the preferred
abstraction layer; every call must be purposeful, minimal in scope, and
predictable in output to minimize cost, latency, and context usage.

---

# 1. Tool Selection Priority

Before using any MCP tool, consider whether a higher-level **Skill** already solves the problem.

## 1.1 Skills (Highest Priority)

If a relevant Skill exists:

- prefer executing the Skill first
- Skills may internally use MCP tools
- do NOT manually re-implement Skill workflows unless necessary

Skills are the primary orchestration layer over MCP tools.

---

## 1.2 Local Documentation (Preferred fallback)

- `docs/` and `docs/tmp/`

Use when:

- the information belongs to the project and should already be documented
- continuing prior work

Prefer the source of truth over a summary (`source-of-truth.md`).

---

## 1.3 External Discovery

- web search (`websearch`)

Use when:

- information is not available locally
- documentation or external references are needed

Prefer precise queries.

---

## 1.4 Targeted Retrieval

- `web-fetch`

Use ONLY when:

- a specific URL is already identified

Do NOT:

- fetch entire domains
- crawl multiple pages
- retrieve large unfiltered content

---

## 1.5 Execution / Validation

- `playwright`

Use only when:

- UI must be validated
- frontend behavior must be verified
- application is already running

Do NOT use for speculation.

---

# 2. Standard Workflow (Preferred Pattern)

When information is missing:

1. Check if a relevant **Skill** exists → use it if available
2. Check `docs/` and `docs/tmp/` for the answer
3. Use web search (`websearch`) for precise discovery if needed
4. Select a single authoritative URL
5. Use `web-fetch` on that URL
6. Extract only required information
7. Proceed with implementation

Do not skip directly to raw tool usage when Skills exist.

---

# 3. Database and SQL Safety Rules

When inspecting SQLite or PostgreSQL databases (for example with the `sqlite3`
CLI or `psql`):

## 3.1 Schema Awareness

Always inspect schema before querying.

## 3.2 Read Queries

- Use `LIMIT 10` for exploratory queries
- Avoid unbounded outputs

## 3.3 Write Safety

Before executing:

- `UPDATE`
- `DELETE`
- `TRUNCATE`
- `DROP`

You must:

1. run a `SELECT` to confirm target rows or objects
2. verify impact and scope on the intended database and schema
3. only then execute mutation

Never assume state. Prefer read-only queries and bound exploratory output.

---

# 4. Search Discipline

When using web search (`websearch`):

- prefer specific queries over generic ones
- include version/framework context when relevant
- avoid repeating identical queries

If results are unclear:

- refine query instead of repeating
- narrow scope before expanding

---

# 5. Error Handling & Recovery

If an MCP tool fails:

- do NOT retry identical calls repeatedly
- adjust one variable at a time (query, endpoint, parameters)
- switch tools if appropriate

If failure persists:

- stop automation
- explain the issue
- propose a manual fallback

Do not hallucinate tool outputs.
