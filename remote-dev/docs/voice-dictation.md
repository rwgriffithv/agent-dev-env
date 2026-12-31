# Voice dictation internals

This note is the maintainer-facing design record for how a finalized
speech-recognition segment becomes terminal or Buffer input. The component
[README](../README.md) owns the user-facing behavior, examples, and
troubleshooting. [Skill-name normalization internals](skill-name-normalization.md)
owns the OpenCode pane gate and skill catalog. The speech service's exposure
classes and trade-offs are owned by the deployment's
[Service Exposure Model](../../../web-deploy-env/docs/service-exposure.md).
This document owns the segment pipeline, action contract, buffer lifetimes,
spacing, cap, and failure semantics.

## Pipeline

The shared Opus speech controller
(`/speech/client/v1/speech-client.js`, owned by `speech-server`) delivers each
finalized raw `speech.v1` transcript to the generic `voice-core.js` runtime.
`voice-core.js` passes the transcript and page language to the injected
dictation callback wired by `voice.js` to `opencode-voice.js`. The OpenCode
adapter applies prompt-aware routing and optionally supplies a skill-name
transform, then calls the terminal facade
`terminalEffects.executeDictation(transcript, lang, transform)` in `app.js`.
`app.js` delegates the decision to the pure
`dictationAction(transcript, current, fullBuffer, maxChars, lang, transform)`
in `internal/web/static/client-logic.js` and performs the resulting effect.
Every segment, in both Buffer modes, goes through the same ordered pipeline:

1. **Sanitize** (`sanitizeTranscript`): strip complete ANSI CSI/OSC sequences
   and selected two-byte escapes, neutralize remaining C0/DEL/C1 controls,
   collapse whitespace, trim. An empty result is `none`.
2. **Normalize case** (`normalizeTranscriptCase`): if every cased letter in the
   segment is uppercase, lowercase the segment. The pinned ASR model has an
   uppercase vocabulary with no case information; mixed-case output from a
   future model passes through unchanged. The speech service itself preserves
   the engine's casing.
3. **Recognize a standalone clear command** (`isClearCommand`): if the whole
   sanitized/case-normalized segment is `clear`, case-insensitive, optionally
   followed by engine punctuation (`.,!?;:`), return `{action:"clear"}`
   immediately in both Buffer modes. This precedes submit stripping so
   `clear send` remains ordinary submit text for the word `clear`.
4. **Strip a trailing submit command** (`stripSubmitCommand`): the last word
   must be `enter`, `send`, or `submit`, case-insensitive, optionally followed
   by engine punctuation (`.,!?;:`). The command and its punctuation are
   removed; the remainder is trimmed. `return` is never a command.
5. **Format**: spoken punctuation (`punctuateTranscript`) at the end of the
   segment, then an optional provider-neutral `transform` supplied by the
   caller. The OpenCode adapter supplies skill-name normalization
   (`normalizeSkillNames`) only while its pane gate is armed; a throwing or
   non-string transform falls back to the untransformed text.
6. **Decide the effect** from the Buffer toggle, the current visible text, and
   the cap.

Pauses between segments are not word separators and carry no state. There is no
PTY line model, no prompt parser, and no cross-segment join state.

## Action contract

`dictationAction` returns one of:

| Action | Fields | Meaning |
|---|---|---|
| `none` | — | Drop the segment (empty after sanitization/formatting). |
| `clear` | — | Clear the current input line through the shared `^A ^K` action. |
| `emit` | `text` | Buffer off, ordinary text: send to the PTY without Enter. |
| `buffer` | `data` | Buffer on, ordinary text: append to the visible box. |
| `submit` | `target: "pty" \| "buffer"`, `text` | Send `text` to the target, then one Enter. |
| `limit` | `submit?: true` | Buffer-on append/submit would overflow; change nothing. |

`app.js` maps `clear` to `clearInput()`, the same function the key bar
**Clear** button calls. `clearInput()` sends the `^A ^K` macro through
`sendInput`: with Buffer on it feeds `bufferEdit`, which moves to the start and
cuts the whole line to the kill buffer, emptying the visible box; with Buffer
off `sendPtyData` flushes pending printable input and sends both control bytes
to the PTY. `app.js` maps `emit` and `submit`+`pty` to `sendPtyData` (the
batching half of the old `sendInput`), which cannot re-enter the Buffer branch.
`buffer` and `submit`+`buffer` move the caret to the end of the visible text
and call `handleFullBufferInput`. The target is part of the result so the
effect does not re-derive the mode.

## OpenCode prompt speech and routing

The OpenCode voice adapter (`opencode-voice.js`) owns the same
`/api/voice/stream` connection and its structured `prompt` open/close frames,
derived from OpenCode `form.created`, `form.replied`, `form.cancelled`,
`permission.asked`, and `permission.replied` events for the current root
session. The generic runtime starts the adapter whenever Voice is on and
either STT or TTS started, so prompt state is available in dictation-only mode;
prompt speech is queued through the generic runtime only when TTS is available.
Frames contain only prompt UI fields and identifiers, never form answers,
permission replies, or tool metadata.

Open prompt frames are spoken once through the same generic speech queue as
assistant text by the pure `promptSpeechText` helper in
`opencode-voice-logic.js`, which sanitizes controls and bounds fields, options,
and total text. Form speech reads the title, field titles/descriptions,
options/descriptions, and the custom free-text availability; permission speech
reads the action, resources, message, and choices. Close frames are not spoken.

`opencode-voice.js` keeps the bounded active-prompt and message-stream maps and
clears prompt state on close, viewed-session change, Voice off, terminal
takeover, hidden page, or SSE close/error; SSE `open` also clears message
streams, while `session` clears prompt state only. Late callbacks from a closed
or replaced EventSource are ignored. While Buffer is off and the active pane is
the OpenCode TUI, the pure `promptRoute` helper in `opencode-voice-logic.js`
classifies a dictated segment:

| Prompt | Route | Effect |
|---|---|---|
| Form | `dismiss-form` | Send one `Escape`, hold the transcript until the matching `form.cancelled` close frame, then route the held transcript through normal prompt policy and the composer pipeline. Later segments route normally. If the close frame does not arrive within 2 s, drop the held segment with a terminal status; a stale timeout cannot clear a newer hold. |
| Permission | `hold-permission` | Send no keys or text and show a status notice; permission decisions remain keyboard-only. |
| Any prompt with Buffer on, or no active OpenCode pane | `pass` | Leave the existing Buffer/PTY dictation path unchanged. |

Prompt state is learned from live events only. A prompt that was already open
when Voice/stream connected or that opened while the page was hidden or
disconnected is not known to the browser until a later prompt event; Buffer
mode remains a hard local input boundary, and the form is dismissed rather than
answered structurally. The adapter asks the terminal facade for key effects
(`sendEscape`, `showStatus`) and read-only Buffer/alternate context; `app.js`
owns terminal metadata and forwards normalized pane changes and resets, while
the adapter owns the OpenCode pane flag and its `opencode && alternate` gate.

## Spacing rule

The rule is per segment and stateless:

- An ordinary segment gets exactly one trailing space after formatting.
- A submit segment gets no trailing space; Enter follows it.
- Buffer on: a leading boundary space is added when the existing text is
  non-empty and does not already end in whitespace. This prevents typed `git`
  + dictated `status` from becoming `gitstatus`.

Accepted losses of the simple rule, compared with the removed smart joiner:

- a standalone spoken mark is separated by a space (`hello` then `period`
  gives `hello . `);
- no space is removed after an opening bracket, and duplicate marks can
  accumulate across segments;
- trailing spaces reach the PTY and are included in submitted text (shells
  tolerate them; exact-match inputs may not).

Within one segment, spoken punctuation still avoids doubling an existing
sentence-ending mark and replaces a weaker trailing mark.

## Buffer lifetimes

Buffer on and Buffer off are independent surfaces:

| Event | Visible Buffer (on) | Off-mode staging |
|---|---|---|
| Ordinary segment | Appended at the end; caret moves to the end. | Emitted immediately; nothing retained. |
| Standalone `clear` | Box emptied, caret 0, Buffer stays on; kill buffer holds the cleared text. | `^A ^K` sent to the PTY after pending input is flushed. |
| Submit segment | Remaining text appended, then the whole box and one Enter. | That segment's text and one Enter. |
| Manual Enter / arrow / toggle off | Sends the box (toggle off clears it on success). | Not applicable. |
| Voice off | Kept and still visible. | Nothing to keep. |
| Socket close / reconnect | Kept; the 100 ms transport batch is best-effort. | Batch lost; offline overlay signals it. |
| Tab switch / takeover | Kept; only the pane gate resets. | Nothing to keep. |
| Page reload | Lost. | Lost. |

The "invisible per-segment buffer" in Buffer-off mode is only the staging value
returned by the pure decision; it has no lifetime beyond the segment. Manual
typing in Buffer mode still edits at the caret; only voice appends at the end.

## Cap and limit

The 8,000-code-point cap applies only while Buffer is on, measured with
`bufferLength` (code points, surrogate pairs counted once) and
`bufferCap(maxChars)`. The whole append must fit: leading boundary space,
formatted text, and trailing space. A segment that does not fit is refused as a
whole with `limit`, the box is unchanged, and the status says the text was not
added; for a submit segment it says the submit was not applied. A bare submit
(empty text) always fits and flushes the box. The pre-check and `bufferEdit`/`insertBufferText` use the same metric, and a
composition test asserts that an accepted ordinary append is never truncated
at the same cap.

Buffer-off segments have no cap, matching the previous PTY path: nothing is
retained. Typical segments flush at the existing 256-character batch; a single
very long segment is still one frame, with the same WebSocket bound as pasted
PTY text.

## Submit failure semantics

The guarantee is best-effort, matching the existing transport:

- Buffer-on submit sends the text frame first. If it fails, the box is kept and
  the status says so. If the Enter frame then fails, the text has already been
  sent and the box cleared; a status tells the user to press Enter.
- Buffer-off submit is two PTY writes. A closed socket drops the pending batch
  and the offline overlay is the signal; there is no retry state.

## Known trade-offs

- A prose sentence ending in `enter`, `send`, or `submit` submits. In Buffer
  mode it sends and clears the whole box. The box is reviewable when that
  matters; a cap-refused submit suggests a bare command or manual send.
- Buffer-off typed-PTY text must end with a space for the next segment to
  separate correctly, because off mode deliberately keeps no terminal-line
  state. Buffer-on is recommended for mixed typing and dictation.
- The command word is matched at the end of one segment only; `enter enter`
  strips the final word and sends `enter` plus Enter.
- A standalone `clear` segment is a command in both modes, so a prose segment
  that is exactly the word `clear` clears the input line instead of typing it.
  Multi-word phrases such as `clear the screen`, `please clear`, and
  `clear send` are not clear commands.
- In a non-shell TUI, `clear` still sends the raw `^A ^K` macro; the TUI's own
  `^A`/`^K` bindings apply, and Buffer mode clears locally regardless.

## Removed helpers

`dictationJoiner`, `OPENING_END`, `CLOSING_START`, `punctuationOnlyAction`, the
`replace` action and its `app.js` case, and the old `pty` action are removed
with their tests and the `dictationJoiner` export. The leading boundary check is
a single `needsBoundarySpace` test, not a joiner.

## Code map and tests

| Concern | Code |
|---|---|
| Generic pipeline, action contract, spacing, cap, buffer/terminal helpers | `internal/web/static/client-logic.js` |
| Generic text stream, markdown cleanup, utterance chunking | `internal/web/static/voice-text.js` |
| Generic `speech.v1` finals, controller lifecycle, TTS queue/handoff, source status | `internal/web/static/voice-core.js` |
| OpenCode prompt validation/speech/routing, skill normalization, pane gate | `internal/web/static/opencode-voice-logic.js` |
| OpenCode SSE relay, prompt/message state, dismissal, skill fetch/retry | `internal/web/static/opencode-voice.js` |
| Composition and module validation | `internal/web/static/voice.js` |
| Shared Opus capture/playback and capability transport | `web-deploy-env/services/speech-server/clientassets/speech-client.js` |
| Terminal/PTY/Buffer effects and terminal facade | `internal/web/static/app.js` |
| Node coverage | `internal/web/testdata/client-logic.test.js`, `internal/web/testdata/voice-text.test.js`, `internal/web/testdata/voice.test.js`, `internal/web/testdata/opencode-voice.test.js`, `web-deploy-env/services/speech-server/clientassets/speech-client.test.js` |

`node --test internal/web/testdata/client-logic.test.js` covers routing,
spacing, boundary, cap composition, clear commands, the `^A ^K` buffer macro,
keybar/voice clear wiring, submit words, `return`, punctuation, transform
fallback, and the absent removed symbols. `voice-text.test.js` covers sentence
serialization, part keys, fences, truncation, and chunking.
`voice.test.js` covers generic controller construction, CSRF headers, raw-text
handoff, Opus-unsupported disable, queue bounds/chunking, phrase-interrupt
clearing, takeover, visibility background/foreground, saved-preference and
dictation-only source start, source status, stale start handling, and the
composition path through an OpenCode form dismissal. `opencode-voice.test.js`
covers skill catalog/normalization, prompt speech rendering/bounds and routing,
SSE frame validation and lifecycle, prompt/message state clearing, pane gate
and reset, skill refresh/retry, form hold/timeout/race behavior, permission
holds, and Buffer/off-pane bypass. `web-deploy-env/services/speech-server/clientassets/speech-client.test.js`
covers the Opus-only controller, capability validation, synthesis framing,
phrase-interrupt without text filtering, and start/stop lifecycle. Live AEC,
WebCodecs audio, the TUI composer, and browser behavior remain host-verified;
the repository has no browser audio fixture.
