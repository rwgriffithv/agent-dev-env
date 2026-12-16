# Remote-dev browser E2E

Playwright coverage for the BFF login, session, CSRF, asset, and speech
capability paths. The fixture runs the real `web.Server` over TLS with an
in-memory auth service and a fake terminal; it needs no Docker, tmux, OpenCode,
or speech service.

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

- signed-out redirect, login, terminal shell, versioned assets, logout;
- Clear-first keybar order and Buffer-mode clearing through the shared handler;
- missing-CSRF and unauthenticated capability rejection;
- successful capability shape, `Cache-Control: no-store`, absence of a
  `speech_phrases` capability, and absence of the management token or session
  credential.

Not covered here: live audio, microphone/AEC, WSS transport, visual layout and
responsiveness, pointer actionability under the fixture overlay, and the real
tunnel. Those remain manual checks against the deployed stack. The Go
`httptest` suite remains the authority for the forged/missing-Origin matrix.
