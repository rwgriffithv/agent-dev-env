# Skill-name normalization internals

This note is the maintainer-facing design record for the dictation feature that
rewrites spoken skill names to OpenCode's exact registered IDs. The component
[README](../README.md) owns the user-facing behavior, examples, and
troubleshooting. [Voice dictation internals](voice-dictation.md) owns the
segment pipeline, action contract, and buffer lifetimes. This document owns the
detection, catalog, matching, and refresh mechanics that those records
deliberately do not restate.

## Why it exists

OpenCode registers skills by exact, path-derived IDs. A skill directory named
`design-change` has the ID `design-change`; dictation produces
`design change skill`, which names the skill incorrectly. The browser
post-processor rewrites a known ID's spoken words to the exact hyphenated ID and
keeps the trailing word `skill`:

```text
design change skill  ->  design-change skill
review council skill ->  review-council skill
```

The rewrite runs inside the dictation pipeline after sanitization and spoken
punctuation conversion, before routing to the PTY or Buffer, so it composes with
trailing submit commands; see [voice dictation internals](voice-dictation.md)
for the pipeline and action contract, and the [README](../README.md) for the
user-facing example table.

## Scope gate: is this the OpenCode TUI?

The gate is the active tmux pane's foreground command plus alternate-screen
mode. `#{pane_current_command}` is added as a sixth `list-panes` field; the
parser rejects anything other than exactly six tab-separated fields.

`isOpenCodeCommand` trims the value, takes the last `/` or `\` path component,
strips an optional `.exe` suffix, and compares case-insensitively with
`opencode`. A wrapper whose foreground command is `node` or `bun` is not
detected; that is a documented limitation, not a fallback.

The server derives one `paneFlags` value per pane query:

```go
type paneFlags struct {
    Alternate bool
    Mouse     bool
    OpenCode  bool
}
```

`OpenCode` is true only when the pane is known and its command matches. Startup,
a session reset, a slow tmux start, or a failed query must never arm it:
unknown state is `false`.

The `ready` and `pane` control messages carry `opencode` alongside `alternate`
and `mouse`. `panePublisher` is the single writer and suppresses duplicates by
comparing all three flags. The gate fails closed:

- `clearOpenCode()` republishes the last known `alternate`/`mouse` with
  `opencode:false`.
- A failed `refreshPaneLocked` query calls it instead of returning silently.
- `clearPaneLocked`, `resetSession`, and the start of a tab switch clear the
  flag; a successful query can republish true.
- `app.js` parses the explicit `opencode` boolean and forwards normalized pane
  changes and resets through `terminalEffects.onPaneChange/onPaneReset`. The
  OpenCode adapter (`opencode-voice.js`) owns the browser `openCodePane` flag:
  it starts false and is reset when the facade reports WebSocket open/close or
  a pending tab select/new request. Active prompt state is not cleared by a
  pane reset.
- `app.js` owns the pane alternate flag; normalization requires
  `openCodePane && terminal.getInputContext().alternate`, so a stale command on
  a shell prompt cannot arm it.

The browser reset is deliberate: a Buffer-off dictation segment is typed into
the PTY without Enter, and a submit command can execute it, so a stale gate
could rewrite text that is about to reach a shell. Buffer-on text stays visible
and reviewable before it is sent. A failed tab action leaves the gate false
until the next pane transition, a successful re-select, or a reconnect; the
consequence is missed normalization, never rewritten input on an unconfirmed
pane.

## Catalog contract

The browser must not guess hyphenation or scan skill directories. The exact IDs
come from the running OpenCode service:

1. `internal/opencode.Client.Skills(ctx)` calls the local
   `GET /api/skill?location[directory]=<workdir>` with the same Basic auth,
   loopback redirect policy, JSON accept header, 10-second HTTP timeout, and
   4 MiB body bound as the existing session calls. The deep-object location is
   required; a top-level `?directory=` is ignored by `/api/skill`.
2. The client decodes `data` leniently: entries without a non-empty string `id`
   are skipped, and `data:null` is an empty catalog. One malformed entry does
   not discard the catalog.
3. `GET /api/skills` is the authenticated, read-only browser boundary. It uses
   the existing `authorizeSession` check (no CSRF for a read), filters IDs to the
   portable kebab grammar `^[a-z0-9]+(-[a-z0-9]+)*$` with a 64-character limit,
   deduplicates, sorts lexicographically, and caps at 256 IDs.
4. Success returns `{"skills":[...]}` with an explicit empty array; source
   failure or a nil source returns `503 {"success":false,"error":"skills_unavailable"}`
   using the existing `apiResult` envelope. The response is `no-store`.
5. Only IDs leave the service boundary. Names, content, and frontmatter are
   discarded; the handler logs the error without skill bodies or transcript
   text.

The catalog is scoped to `config.Workdir`, matching the existing TTS session
scope. A TUI launched in a subdirectory may resolve different project skills;
that is a documented limitation unless pane-cwd scoping is added later.

## Matching contract

`normalizeSkillNames(text, skills)` is pure and lives in
`internal/web/static/opencode-voice-logic.js` (loaded after generic
`client-logic.js`):

- A null/non-array catalog returns the text unchanged. It copies, filters to
  non-empty strings of at most 64 characters, and sorts longest-first. It never
  mutates the caller's array.
- Each ID is split on `-`; its words are joined into a pattern with `\s+`, so
  spoken whitespace variants match. Each ID is escaped before regex
  construction.
- The leading boundary is `(^|[^\w-])` and the suffix is `(\s+skill)`, both
  captured and preserved. The trailing guard is `(?![\w'-])`, so `skills`,
  `skill's`, and `skill-set` do not match.
- The replacement inserts the exact ID while preserving the leading character,
  the whitespace, and the spoken word `skill` (including its case).
- Longest-first order makes overlapping IDs deterministic. IDs are applied
  sequentially; an already-normalized phrase is unchanged, and a multi-word ID
  no longer matches because its spoken form requires whitespace, not hyphens.
- Frontmatter display names are not matched. The recognition language is not
  gated: the trigger and catalog IDs are English, and a non-English segment that
  happens to contain them is still safe to map.

`skillCatalogFromPayload(payload)` returns `null` for a malformed shape
(treated as a failed refresh), `[]` for a valid empty catalog, and otherwise an
array of string IDs. It never throws for JSON-shaped input.

Generic `dictationAction` has no OpenCode options. It accepts one optional
provider-neutral `transform(text)` as its sixth argument, called after spoken
punctuation conversion and before the action decision; a non-function is
ignored and a throwing/non-string transform falls back to the untransformed
text. The OpenCode adapter supplies a transform wrapping
`normalizeSkillNames(text, dictationSkills)` only when its
`openCodePane && alternate` gate is armed (Buffer mode still normalizes while
that pane gate is armed; prompt routing separately bypasses when Buffer is on).
The action contract itself is owned by [voice dictation internals](voice-dictation.md).

## Browser refresh lifecycle

`opencode-voice.js` owns the fetch/retry effects; `opencode-voice-logic.js`
owns the pure parsing and matching decisions.

- **Triggers:** the OpenCode pane flag transitions false -> true (through the
  terminal facade's pane-change notification), Voice starts while the flag is
  true (`onVoiceStarted` from the generic runtime), and the page becomes
  visible while the flag is true (`onVisibilityVisible` from the generic
  runtime). Skill refresh does not require alternate-screen mode; normalization
  itself still requires `openCodePane && alternate`.
- **Single flight:** one `/api/skills` request at a time; triggers during a
  request are coalesced.
- **Success:** replace the page-session catalog. A valid empty array clears it.
- **Failure:** the first failure (no prior success) leaves the list empty; a
  later failure keeps the last successful list. A malformed payload is a failed
  refresh, not an empty catalog.
- **Retry:** at most one retry after 5 seconds while `openCodePane` remains true;
  after that, wait for the next trigger. A new trigger resets the retry budget
  and cancels a pending retry.
- **Non-blocking:** the fetch never blocks dictation; a segment uses the catalog
  that is currently in memory.
- **Scope changes:** stopping OpenCode keeps the list; the next false -> true
  transition refreshes it.

## Code map and tests

| Concern | Code |
|---|---|
| Pane command and strict parsing | `internal/terminal/terminal.go` |
| Detection, flags, fail-closed publisher | `internal/web/scroll.go` |
| OpenCode `/api/skill` client | `internal/opencode/client.go` |
| Authenticated `/api/skills` route | `internal/web/handlers.go`, `server.go` |
| Pure normalizer and payload parser | `internal/web/static/opencode-voice-logic.js` |
| Browser pane feed and reset facade | `internal/web/static/app.js` |
| Browser pane flag, gate, fetch, retry | `internal/web/static/opencode-voice.js` |
| Voice-start and visibility triggers, composition | `internal/web/static/voice-core.js`, `internal/web/static/voice.js` |

Coverage: `go test ./...` covers the pane parser, publisher transitions,
OpenCode client, and catalog route; `node --test internal/web/testdata/*.test.js`
covers the normalizer, payload parser, adapter lifecycle, and composition with
the generic dictation pipeline (`client-logic.test.js`, `opencode-voice.test.js`,
`voice.test.js`). Browser lifecycle and speech behavior remain host-verified
because the repository has no DOM/WebSocket fixture.
