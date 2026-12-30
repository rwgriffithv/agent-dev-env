# Remote-dev browser E2E

Playwright coverage for the BFF login, session, CSRF, asset, live terminal, and
speech capability paths. The fixture runs the real `web.Server` over TLS with
an in-memory auth service and the real local PTY/tmux terminal backend. It
requires `tmux` on `PATH` (the devcontainer and CI provide it) and needs no
Docker, OpenCode, real auth, or speech service.

```bash
npm ci
npm test          # wrapper: build Go fixture, ensure Chromium, run Playwright
npm run e2e:install
```

`scripts/run-e2e.mjs` sets `PLAYWRIGHT_BROWSERS_PATH` to
`.cache/ms-playwright`, preflights `127.0.0.1:18080`, builds
`cmd/e2e-server` with the `e2e` build tag, then launches the local Playwright
CLI. `playwright.config.ts` starts the prebuilt fixture on
`https://127.0.0.1:18080` with a self-signed certificate and ignores HTTPS
errors for the fixture only.

Covered:

- signed-out redirect, generic login page/title/content, login, terminal shell,
  versioned assets, logout;
- terminal-ready state, shell input and output through the browser WebSocket,
  local PTY, and tmux session, and tmux session persistence across a browser
  reload;
- Clear-first keybar order, absent tmux key, Voice top-left header placement,
  and Buffer-mode clearing through the shared handler;
- OSC 52 clipboard decoding through the shared clipboard path, including
  chunk-split writes, ignored malformed/unsupported payloads, and no rendered
  escape text;
- mobile touch key-bar focus preservation, keyboard-key toggle, keyboard
  activation refocus, paste prompt fallback, and key-bar startup/visibility
  refit;
- missing-CSRF and unauthenticated capability rejection;
- successful capability shape, `Cache-Control: no-store`, absence of a
  `speech_phrases` capability, and absence of the management token or session
  credential.

The fixture isolates its tmux state with a per-run `TMUX_TMPDIR` and unique
session name and kills the session on shutdown. Not covered here: live audio,
microphone/AEC, real-device Android soft-keyboard behavior and full visual
layout, and the real tunnel or deployed edge path. Those remain manual checks
against the deployed stack. The Go `httptest` suite remains the authority for
the forged/missing-Origin matrix.
