# Remote Dev Shell

## Date

2026-12-14

## Context

Developers need a usable shell from a phone or a browser without keeping a VS
Code client open. The existing local devcontainer is tied to VS Code and cannot
be reached remotely without exposing a Docker socket or adding an exec broker.
The alternative considered and rejected was an internet-facing app with
`/var/run/docker.sock`, label-based container discovery, and `docker exec`; a
socket in the web tier is host-root-equivalent and makes the security story
depend on broker correctness.

The capability belongs to `agent-dev-env` (remote access to a development
environment), not to application or deployment logic. `web-deploy-env` remains
the source of the auth and speech services, the shared edge-policy snippet,
the client-IP contract, and the image-lineage/toolchain owners
(`docker/Dockerfile.ts-base` for Node, `docker/Dockerfile.go-build` for Go,
`docker/Dockerfile.go-base` for the Debian runtime, and
`deploy/service-catalog.json` for external image refs). The stack is
deliberately opt-in: it is never created or started by `setup.sh`, `deploy.sh`,
or `down.sh`.

## Design Decisions

### Dedicated devcontainer, local PTY

A new `remote-dev` container is derived from the `agent-dev-env` image and is
independent of the local VS Code container. The Go app runs in that same
container as `developer`, prepares `tmux` session `<session>` with
`new-session -d -s <session> -c <workspace> -- bash -l` when absent, sets the
global window option `allow-passthrough on`, and attaches through a local PTY
with `tmux attach-session -t =<session>`, proxying bytes over WebSocket. The
`-c` applies when the session is created; attaching to an existing session
keeps its cwd. There is no Docker socket, no exec agent, no container
discovery, and no target allowlist. A shell compromise is bounded by the
container and its mounts. Disconnecting detaches tmux; the shell and any
OpenCode TUI survive.

### One shipped account, one seed job

The stack runs a local PostgreSQL cluster shared by its own auth container
(with its auth database, key directory, and management token) and the
self-hosted speech container (with its speech database and management token). A
one-shot `seed` job
registers the `remote-dev` first-party client, creates or reconciles the single
configured account, and reconciles the speech capability purposes and
`remote-dev` session minter before the long-running app is started or
restarted. `up` is the only path that runs it: credential rotation is `down`,
edit `.env.remote-dev`, `up`, so the app reads the new configuration in the
same start or restart.

The seed fetches the speech-owned capability contract, fails closed on
speech-owned drift, registers the exposed purposes in auth with `remote-dev`
as a session minter (including `speech_phrases` when the speech service exposes
it), and verifies the configured interrupt phrase profile exists and is
enabled. The speech management token is seed-only; the long-running app
receives only the speech URL and interrupt phrase profile. `up` starts
PostgreSQL, provisions initial auth signing keys, starts auth and speech, and
waits for health before running the seed; a failed seed leaves any previously
running stack serving.

The seed is lifecycle reconciliation, not a security boundary: a shell that can
read the management tokens in `.env.remote-dev` can call the same API directly.
The seed exists to keep the persistent account, rename, and rotation state
consistent.

A changed username renames that account in place (keeping its `sub`, and any
downstream role assignments keyed by it) rather than creating a second one, and
revokes its sessions first so an existing browser cookie cannot continue under
the new name. A changed
password invalidates outstanding sessions. If the configured name is absent and
several non-deleted accounts exist, seed refuses rather than guessing, and
extra accounts alongside the configured one are warned about but left untouched
(they cannot sign in because the app accepts only the configured username).
Seed fails on a
deliberate ban or soft-delete instead of laundering it, and resets the password
only when the value changes. The long-running app receives the domain,
username, auth client ID, auth URL, speech URL, interrupt phrase profile,
terminal settings, and log level as environment variables, but never the
password, auth or speech management tokens, signing key, or tunnel token in its
process environment. The mounted env file is still readable by the app process.
Compose owns the exact environment list.

### Password authentication, no edge IdP

The browser authenticates with username + password. The app sets one
`__Host-rd_session` cookie (`Secure`, `HttpOnly`, `SameSite=Lax`), enforces a
double-submit CSRF token and Origin checks, and compares the auth identity to
the configured account case-insensitively. The Origin check accepts the
configured `https://<domain>` and, because Chromium serializes
form-navigation POSTs as `Origin: null`, that literal value only when
`Sec-Fetch-Site: same-origin` is present (browser-set, page script cannot forge
it); a missing or foreign Origin is rejected. `Referrer-Policy` is
`same-origin` rather than `no-referrer` so the browser sends a real Origin;
both keep the URL off cross-origin requests. Live
WebSockets recheck `GET /sessions/current` every five minutes: a wrong-account
identity closes with `4004`, while a rejected session (expired or revoked)
closes with `4003` and the browser reconnects; a reconnect resolves the same
session cookie and `/login` takes over on `401`/`403`. There is no refresh token
or refresh step. Cloudflare
Access is not used: the perimeter is the tunnel plus the app login. The
anonymous `/login` surface is deliberately generic: it has no visible
product/workspace title or label, uses a neutral document title, and names no
product in its error copy; auth, session, CSRF, and timing behavior are
unchanged. Deep-link / single-use token login was considered and rejected
because it adds a second bearer surface and does not remove the account
password.

### Exposure model

remote-dev is an **app/BFF**: its terminal, login, and capability-minting
endpoints are edge-facing through Caddy, while the auth and speech management
APIs remain backend-only. The browser connects directly to the shared speech
data plane (`/speech/recognition`, `/speech/synthesis`) with short-lived
capabilities minted by `POST /api/speech/capability`; the BFF does not proxy
audio, and the browser never receives a management token. The shared
services' classes, rationale, and trade-offs are owned by the deployment's
[Service Exposure Model](../../../web-deploy-env/docs/service-exposure.md); this
record owns remote-dev's classification and usage.

### Live root and explicit trust

The live parent root is mounted read-write so uncommitted work is shared
immediately. That means the remote shell can read `.env*`, `data/`, and
deployment config, including this stack's own secrets. This is the accepted
trust model: the account is equivalent to a trusted local shell, not a
sandboxed multi-tenant user. `.env.remote-dev` lives at the parent root for
consistency with the other env files. The local PostgreSQL cluster defaults to
the project-local `agent-dev-env/data/postgres` path, and auth signing keys
default to `agent-dev-env/data/auth-keys`; both are deconflicted from the
consuming app's `./data`. The script allows project-local paths only under
`agent-dev-env/data/<subdir>` and still accepts a dedicated absolute path
outside the project (never an ancestor of the project or HOME). The shared
`web-deploy-env/docker/initdb` owner provisions only roles and empty logical
databases; auth and speech services self-initialize their own schemas,
settings, and phrase profiles, and no audio, transcripts, or TTS output is
persisted. The live-root shell can read the databases, but that is accepted:
the remote-dev container shares the internal `backend` network with PostgreSQL,
auth, and speech, and `.env.remote-dev` already contains the database
credentials and both management tokens while the auth key directory contains
the generated signing keys, so a shell compromise can manage accounts or speech
configuration through the APIs or forge tokens without reading the DB files.
The placement is backup/reset hygiene, not a shell-compromise boundary.
Consuming app data is separate and untouched. The app process shares the shell's
UID and mount, so the seed-job split keeps secrets out of its process
environment, not out of its filesystem.

### Shared session data, per-container runtime state

The OpenCode data directory (`~/.local/share/opencode`, bind-mounted from the
workspace `.opencode-state`) is shared with the local VS Code container. Sessions
live in the SQLite database there, so a session started in either container is
listed and can be continued in the other; resume needs no export or import.
Both containers must expose the project at the same path
(`/workspaces/<project-directory-name>`), which the remote workspace name
derives from the project directory. The local devcontainer verifies both XDG
mounts in `configure.sh`; never delete `.opencode-state` as cleanup, because it
is the host's session database.

The runtime state directory (`~/.local/state/opencode`) is not shared: it
contains the managed-service registration (`service.json`), locks, and PTY
files. Two containers sharing it each observe the other's registration, decide
their own server was replaced, and restart it in a loop. The remote container
therefore keeps runtime state on its ephemeral home; only the data directory
persists.

Ownership failure mode: the `.opencode-state` directory (container UID 1000, `developer`)
is host-owned and bind-mounted into the container.
If the host files are owned by a different UID (for example a root-owned clone
or a devcontainer created with another user), OpenCode cannot write its SQLite
database and locks and either fails to start or serves a read-only/broken
session store. `remote-dev.sh up` checks the Linux bind-mount owners and warns
when they differ from UID 1000; fix ownership with
`sudo chown -R 1000:1000 .opencode-state` (or recreate it as the matching
user). Never delete `.opencode-state` to recover: it is the durable session
database.

### Hardening without a read-only root

`remote-dev` runs as non-root `developer` with `cap_drop: ALL`,
`no-new-privileges`, `init: true`, no privileged mode, no host namespaces, no
devices, and no host ports. The filesystem is writable on purpose: it is a
development environment (`apt`, `npm install -g`, toolchain caches, shell
history, Playwright). A read-only rootfs would break the core purpose. The
critical control is the missing Docker socket. The app binary and entrypoint
are root-owned `0755`.

### Mobile first; voice as progressive enhancement

The terminal is xterm.js with a sticky mobile key bar, `visualViewport`
resizing, safe-area insets, touch scrolling, and reconnect with backoff. A
client watchdog reconnects after two missed server pings (including on tab
resume), and a failed upgrade probes `GET /api/session/status` before any
`/login` navigation, so a transport drop cannot become a page-reload loop.
Wheel/touch scrolling in a plain shell goes through a server-owned tmux
copy-mode path (older output, not bash history); typing cancels only the copy
mode that scroll gesture created, while a mode entered manually with the tmux
prefix is user-owned and is left for the user to exit. TUI and mouse-tracking
apps keep xterm's native wheel. Shell view adds an 8 px bottom clearance on
coarse pointers for Gboard. Output applies backpressure to the PTY instead of
dropping frames, and each client input frame carries a 10 s PTY write deadline
so a shell that stops reading closes that socket instead of pinning the handler.
OSC 52 clipboard writes from a visible pane pass through tmux
(`allow-passthrough on`) and are handled by the browser terminal parser through
the shared clipboard path; Shift-drag/Option-drag plus topbar Copy remains the
xterm-selection fallback. Touch long-press selection and copy are disabled
because xterm's `contextmenu` path writes the selection into its hidden
textarea, which Android can replay as input after a reconnect; desktop Copy and
the keybar Copy remain. Touch
key-bar taps suppress focus transfer and skip programmatic terminal focus,
preserving the soft-keyboard state; the keyboard key is the explicit toggle,
and the manual paste prompt fallback still focuses the terminal.
Showing or hiding the bar refits xterm and sends the new dimensions to the PTY.
The key bar has no tmux prefix button. IME word replacement is a separate path:
xterm.js 6.0.0 diffs its hidden textarea as append-only, so a Gboard
suggestion tap re-sends the whole line. `app.js` captures keyCode 229 edits on
the terminal host and sends only the textarea delta; CJK composition stays with
xterm. On screens up to 720 px the cursor does not blink and scrollback is 2000
lines, because OpenCode redraws the full alternate screen on each keystroke.
Printable typed/dictated text goes through the same input path; typing is
coalesced for 100 ms, and control keys, paste, and key-bar actions flush first
so interactive programs and autocomplete still work. A `Buffer` toggle switches
to a client-side editor over the terminal: typed and dictated text collects
there without auto-submitting, Enter sends it with a newline, and the arrow sends
it without one. Buffer is a hard input boundary: control keys, navigation, and
paste handled by the editor never send the buffer to the PTY; key-bar terminal
keys remain explicit raw actions; only Enter, the arrow, turning the toggle off,
or a standalone spoken `enter`/`send`/`submit` transmits the buffer. The editor
tracks a caret and supports readline-style movement, kill/yank, and
paste-at-caret. A **Clear** key-bar button is the first key and applies the
shared `^A ^K` macro to the current input line in both shell and Buffer modes;
a standalone spoken `clear` segment invokes the same clear operation, and the
`Ctrl`/`Alt` latches sit further down the bar. Both sends keep Buffer on; only
the toggle turns it off. The
[component README](../README.md) owns the buffer,
cap, editing, dictation, clear command, and spoken-punctuation details,
including the English-only command table. The toggle is a client preference,
not a server feature flag.

A `Tabs` toggle lists the fixed session's tmux windows from `GET /api/tabs`.
The list is server-backed and read-only: when the session is not running it
returns an empty list, and `POST /api/tabs/new` creates the session with one
shell window. Selection and creation use stable tmux window IDs validated
server-side; the browser never supplies a command or session name. OpenCode is
launched as a normal command in any tab; there is no dedicated button,
endpoint, or terminal target. The
[component README](../README.md) owns the
interaction details.

Mobile responsiveness remains client-bound (DOM rendering, redraw volume, IME
work, viewport churn, RTT), not server-bound. Real-device testing showed the
current DOM renderer and compact render budget are sufficient for normal
terminal output, so WebGL and a resize-handling rewrite are intentionally not
adopted; the one pathological exception is the animated usage-limit upsell,
handled as described below. The tab switcher and voice controls are always
part of the frontend; there is no backend feature flag or deployment variant
that removes them. Voice is feature-detected and loads the shared Opus client
from the speech service at `/speech/client/v1/speech-client.js`; the speech
image owns that source and consumers do not vendor or re-bundle it. The page
mints short-lived capabilities from `POST /api/speech/capability` with the
session cookie, same-origin `Origin`, and CSRF; the BFF calls auth with the
browser's own session token, mints `speech_stt`, `speech_interrupt`, and
`speech_tts` (never `speech_phrases`), ignores capability request bodies, and
returns only capabilities with `Cache-Control: no-store`. The voice UI does not
configure phrase detection. The browser never receives an auth session token or
either management token. Recognition streams Opus to `/speech/recognition` and
the read-aloud path streams framed Opus from `/speech/synthesis`; there is no
`SpeechRecognition` or `speechSynthesis` fallback. The remote-dev formatter
lowercases a fully uppercase finalized segment because the pinned ASR model
has no case information; mixed-case hypotheses pass through unchanged. If
required WebCodecs Opus support is missing, the affected feature is disabled
with a notice, and all speech is disabled when neither capture nor playback
remains usable.

The browser voice code keeps generic speech separate from OpenCode integration:
`voice-core.js` owns the shared speech-client lifecycle, preferences, queue,
interrupt, takeover, and visibility behavior; `voice-text.js` owns markdown
cleanup, sentence streaming, and utterance chunking; `opencode-voice.js` owns
the read-only `/api/voice/stream` connection, prompt state/routing, pane flag,
and `/api/skills` refresh; and `opencode-voice-logic.js` holds the pure
OpenCode validation, prompt speech/routing, and skill-name normalization
helpers. `app.js` remains the terminal/PTY/Buffer owner and exposes a narrow
terminal facade plus pane notifications; `voice.js` is the stateless
composition root that validates modules and wires these pieces through the
single `RemoteDev` namespace.

TTS subscribes to the TUI's existing managed OpenCode service and relays only
main assistant text and structured prompt open/close events for the current
root session. Prompt events cover Question forms and permission requests:
`form.created`/`settled` and `permission.asked`/replied are mapped to minimal
UI text and identifiers, with answers, replies, and tool metadata omitted.
TTS reads prompt titles, questions, options, and permission choices through
the existing speech queue; dictation dismisses a form with `Escape` before
using the normal composer path, and holds input while a permission prompt is
open so no automated key can approve or reject it. Prompt state is live-events
only, has no OpenCode mutation API, and the event stream opens whenever Voice
has STT or TTS so dictation-only mode still tracks prompts. The relay keeps the viewed
root across upstream reconnects, resumes it from the SSE `Last-Event-ID` after
a browser reconnect, and keeps one stream for the server (this deployment has
one account; a new stream replaces the old one). A superseded page pauses voice
instead of reconnecting; taking the terminal back resumes it, so voice follows
the same one-active-client model as the terminal. This is a design tenet, not a
limitation: one user, one shell, one voice stream, with no read-only viewers,
multiple sockets, or listen-only voice. Database/state writes, tool calls,
reasoning, subagent output, and shell output are never included. The component
README owns the endpoint, discovery, session-filtering, and privacy details.
The client switches recognition to interrupt mode while reading; with echo cancellation
available, a configured phrase stops playback and aborts synthesis, then
recognition returns to STT. When AEC is unavailable or reports false,
interruption is disabled with a notice and dictation becomes half-duplex.
Echo cancellation is the only echo defense; a genuine `stop` or `cancel`
interrupts even when the reply contains that word.
This is the read-only ceiling: it does not start a second `opencode serve`,
proxy chat, or write OpenCode state. A full structured API bridge is not
planned; the TUI remains the agent surface, and a write bridge would need its
own decision. The remote Compose service disables OpenCode interface
animations because the usage-limit upsell animates a full-screen frame at
30 fps, which the mobile DOM renderer cannot repaint continuously; the dialog
and text still render.

## Blueprint

Paths in the table are relative to the `agent-dev-env` repository root unless
noted.

| Path | Role |
|---|---|
| [`remote-dev/`](../) | Go app, image, Compose stack, Caddyfile, env template, component README. |
| [`scripts/remote-dev.sh`](../../scripts/remote-dev.sh) | Host-only `init`/`up`/`down`/`logs`/`status`/`validate`/`shell` command set. |
| [`scripts/bootstrap.sh`](../../scripts/bootstrap.sh) | Links `remote-dev.sh` into the parent root; does not create the env file or start the stack. |
| `remote-dev/docker-compose.yml` | `postgres`, `tunnel`, `caddy`, `auth`, `speech`, `remote-dev`, one-shot `auth-keys` and `seed` profiles; three networks (`frontend`, `workspace`, internal `backend`); catalog-derived external refs and aligned service budgets. |
| `remote-dev/caddy/edge-policy.caddy` | Checked byte-equal local copy of `web-deploy-env/deploy/compose/caddy/snippets/edge-policy.caddy`; no runtime sibling bind mount. |
| [`.github/workflows/remote-dev.yml`](../../.github/workflows/remote-dev.yml) | Pinned sibling checkout, Go/JS/shell/Playwright tests, Compose model, `caddy validate`, `validators/caddy-policy.sh`, `validators/image-lineage.sh`, and smoke/host verification. |
| `remote-dev/Caddyfile` | Site, WebSocket proxy, shared edge-policy import (byte-equal local derived copy `remote-dev/caddy/edge-policy.caddy`), local CSP/Referrer-Policy difference block, `/auth/*` 404, `/speech/*` proxy with `/speech/api*` and `/speech/healthz` hidden, streaming flush, speech compression exclusion. |
| `remote-dev/internal/` | `config`, `identity` (auth client, cookies, CSRF, seed and speech contract reconciliation), `terminal` (PTY/tmux), `opencode` (read-only service discovery/events), `web` (routes, WS, assets, speech capability BFF). |
| [`web-deploy-env/services/speech-server/`](../../../web-deploy-env/services/speech-server/) | Sibling submodule: self-hosted speech service; owns `/speech/client/v1/` browser assets, recognition, synthesis, and management contract. |
| [`web-deploy-env/docker/initdb/`](../../../web-deploy-env/docker/initdb/) | Shared single owner of per-service PostgreSQL login roles and empty logical databases; mounted read-only into the local `postgres` service. |
| `.devcontainer/base/Dockerfile` | Adds `tmux` to the base image. |
| [`remote-dev/README.md`](../README.md) | Source of truth for usage, security, mobile, voice, speech deployment/env, and troubleshooting. |

The Compose project name is `<directory>-remote-dev-<domain-slug>-<hash8>`,
derived by `web-deploy-env/scripts/lib/deployment-name.sh`. `up` derives it every
run and writes it to the env file for the other commands and direct Compose use,
matching `deploy.sh`; run `down` before changing the domain or directory name
because the new name does not tear down the previous project. The script
passes `-p`, `-f`, and `--project-directory`, and passes `--env-file` when the
file exists. The file is never
named `docker-compose.override.yml` and never placed at the parent root, so
Compose cannot auto-merge it into the primary stack.

`remote-dev.sh` owns the speech env defaults (`REMOTE_DEV_SPEECH_PORT`,
`REMOTE_DEV_SPEECH_URL`, `REMOTE_DEV_SPEECH_INTERRUPT_PROFILE`), PostgreSQL
and auth-key host defaults (`REMOTE_DEV_POSTGRES_DATA_DIR`,
`REMOTE_DEV_AUTH_KEY_DIR`), creates those directories, and generates missing
`REMOTE_DEV_AUTH_API_TOKEN`, `REMOTE_DEV_SPEECH_API_TOKEN`, PostgreSQL
superuser/role passwords in `.env.remote-dev` on `init`. The env file is
durable; a shell export overrides it for one invocation and is never persisted.
Missing required values are reported by the consuming process: `LoadSeed`
requires username, password, and both seed tokens, `LoadServe` validates
remote-dev inputs, and auth/speech report a disabled management API when their
token is empty. Compose derives the auth and speech `DATABASE_URL` DSNs from
the generated role passwords. Compose forwards consumer-owned values empty and
reserves `:?` for script-owned project/workspace/data-directory invariants, so
`validate` and teardown need no synthetic placeholders.

The script-owned identity and state guards are deliberately narrow:
`init`, `validate`, and `up` validate `REMOTE_DEV_DOMAIN` (non-empty, lowercase
normalized, bare fully-qualified hostname with no scheme/port/path) before any
Compose interpolation, matching the Go config boundary and the shared public
origin requirement. Once the PostgreSQL data directory is initialized, a
600-mode fingerprint file (`agent-dev-env/data/.remote-dev-db-passwords`)
records the data-directory path and a hash of the superuser and five role
passwords; changing a password or path without an explicit reset fails closed
with reset instructions (`down`, restore previous passwords or delete the data
directory, then `init`). This is script state/lifecycle safety, not validation
of app/seed/tunnel consumer values; those still pass through empty.

`init` creates the file from `.env.remote-dev.example` and, on a fresh host,
exits nonzero until `REMOTE_DEV_DOMAIN` is set because the same preflight
applies to `init`; the env file, generated secrets, data dirs, and fingerprint
are created first. `up` starts PostgreSQL, runs the one-shot `auth-keys` service
to provision and finalize signing keys, then starts auth with the key directory
mounted read-only. The speech service is attached only to the internal
`backend` network with a 2 GB / 2 CPU profile, read-only root, and the catalog
10-minute health start period for model warm-up; service health and stop-grace
budgets match `web-deploy-env/deploy/service-catalog.json`, and `up` waits 600
seconds for auth/speech and the final stack (covering the speech startup
budget). There are no host ports.

The shared `web-deploy-env/docker/initdb` owner requires all five role
passwords plus the superuser password on first cluster initialization. This
stack runs only auth and speech, so the media, message, and app role
passwords/databases are provisioned but unused: the shared-initdb role superset
is intentional single-owner behavior, and `init` generates all of them.

`REMOTE_DEV_TUNNEL_PROTOCOL` selects the cloudflared transport. The default and
accepted values are owned by `.env.remote-dev.example` and the component
README, and cloudflared validates the passed value. The default favors
reliability on lossy or mobile/NAT paths over QUIC throughput, because a wedged
long-lived QUIC connection makes the public URL intermittently unreachable
while every container still reports healthy.

## Intentional differences from the deployed contract

Remote-dev has a checked security/ownership subset, not full lifecycle parity.
The intentional differences from the deployed Compose/K3s contract are listed
here in one place (semantic review checks the local Caddy block against this
list; checkers enforce byte equality of the shared edge-policy copy and the
separate local-only header location):

- **Local development database/TLS:** a single local PostgreSQL container with
  no host port, `sslmode=disable` on the internal backend network, no
  backup/restore lifecycle, and local `agent-dev-env/data` storage.
- **Single replica and development services:** one replica of auth, speech,
  remote-dev, Caddy, and cloudflared; no media/message/app services; the
  catalog does not deploy remote-dev.
- **Shared-initdb role superset:** all five role passwords and logical databases
  are generated/provisioned by the shared `web-deploy-env/docker/initdb` owner
  even though only auth and speech run here; unused roles/DBs are accepted.
- **Form-local Caddy headers:** `Referrer-Policy: same-origin` and the strict
  remote-dev `Content-Security-Policy` live in `remote-dev/Caddyfile`'s local
  header block; all other security and client-IP headers come from the shared
  byte-equal `edge-policy.caddy` copy.
- **Writable development filesystem:** remote-dev runs as non-root `developer`
  with no Docker socket, no host ports, no privileges, and `cap_drop: ALL`,
  but keeps a writable root filesystem (unlike read-only deployed services)
  because it is the development environment.
- **Local budgets/wait:** shared service start/stop budgets align with the
  catalog; the script waits the catalog speech startup budget (600s) so cold
  model warm-up can finish on a single host.

## Compliance

- `go.md`: stdlib-first, explicit error wrapping, context
  propagation, constructor injection, `cmd/` entrypoint, table-driven tests,
  `go test -race`. The embedded remote-dev browser assets use the §6
  browser-terminal exception; the shared speech client is a service-owned
  plain-JS asset with pure helpers tested under Node. Both are verified by Node
  tests under `go test`.
- `container.md`: non-root runtime, root only for build copies,
  `cap_drop: ALL`, `no-new-privileges`, no socket, no host ports, healthchecks,
  logging rotation, documented third-party image exceptions (Caddy, cloudflared,
  PostgreSQL). Image lineage follows the shared owners: agent/remote-dev inherit
  `web-deploy-dev-base`/agent lineage, the remote-dev Go build consumes
  `web-deploy-go-build:latest` via `GO_BUILD_IMAGE`, and external image
  refs/budgets are catalog-derived and checked by `validators/image-lineage.sh`.
  The speech container is on the internal backend network, read-only, 2 GB /
  2 CPU, has no durable volume, and serves the shared client assets from the Go
  binary. PostgreSQL and auth are backend-only with no host ports.
- `env.md`: one `REMOTE_DEV_*` env file, mode 600, generated service and
  PostgreSQL secrets, `:-` Compose defaults, template committed and real file
  ignored; required values ship empty and consumers own validation, while a
  shell export is a per-invocation override that is never persisted. It is
  never passed as a service `env_file`, but the live-root mount still makes it
  readable by the shell. The speech management token is seed-only; the app
  receives only the speech URL and interrupt phrase profile.
- `client-ip.md`: Caddy strips client-supplied `X-Client-IP` and
  `X-Forwarded-For` and preserves `CF-Connecting-IP` from the trusted edge. The
  app reads that header only from a private peer, validates it, and asserts
  `X-Client-IP` toward auth. `X-Forwarded-For` is never read.
- `scripting.md`: `set -euo pipefail`, idempotent `init`, shared
  `web-deploy-env` libs, host-only guard, script-owned identity/path/state
  guards only (validated domain before interpolation, DB password fingerprint),
  consumer config pass-through without preflight, ShellCheck.
- `documentation.md`: component README is the usage source of truth;
  this record links rather than duplicates; no real domains, tokens,
  passwords, host paths, or logs.
- `database.md` / `seeding.md` /
  `migration.md`: the reused auth and speech services own and self-initialize
  their PostgreSQL databases; the shared initdb owner provisions only roles and
  empty logical databases; the one-shot seed is idempotent, env-driven, and
  fail-closed; no new schema or migration in the app lifecycle. PostgreSQL data
  and auth keys are project-local under `agent-dev-env/data`, deconflicted from
  the consuming app's `./data`. Initialized data dirs are fingerprinted so
  changed role passwords fail closed with an explicit reset path.
- `agent-artifacts.md`: implementation plan stays in ignored `docs/tmp/`; no
  scratch files are committed.
- `git-workflow.md`: parent, submodule, and docs changes are separate commit
  scopes.
