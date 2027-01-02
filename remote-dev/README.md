# Remote Dev Shell

An opt-in, mobile-friendly browser terminal into the project's development
container. It is part of `agent-dev-env` and is **never** started by
`setup.sh`, `deploy.sh`, or `down.sh`.

The stack runs a dedicated devcontainer (derived from `agent-dev-env`), a local
PTY attached to `tmux`, a local PostgreSQL cluster backing the private `auth`
service and self-hosted `speech` service (STT with phrase matching, interrupt,
and TTS), Caddy, and a Cloudflare Tunnel. The browser holds only `HttpOnly`
session cookies and short-lived speech capabilities; it never talks to auth or
Docker directly.

> **Trust model:** the signed-in account gets a full shell as `developer`
> inside a container that mounts the live project root. Treat it as a trusted
> local shell on this checkout, not as a sandboxed multi-tenant user. See
> [Security](#security).

---

## Quick start

Runs on the Docker **host**, not inside a devcontainer. Run these from the parent project root:

```bash
# 1. Build the base images if they are not present yet.
./setup.sh

# 2. Create the env file, generated secrets, and state directories.
#    The file is copied from .env.remote-dev.example; required values start empty.
#    A fresh init creates these then exits nonzero with
#    "REMOTE_DEV_DOMAIN is required" until step 3 sets a valid domain.
./remote-dev.sh init

# 3. Edit the env file (it is mode 600 and gitignored).
$EDITOR .env.remote-dev
#    REMOTE_DEV_DOMAIN=          # bare public hostname (lowercase, no scheme/port/path)
#    REMOTE_DEV_TUNNEL_TOKEN=    # Cloudflare Tunnel token
#    REMOTE_DEV_USERNAME=        # single account name or email
#    REMOTE_DEV_PASSWORD=        # required; set a long, unique value

# 4. Validate the domain/fingerprint and Compose model.
./remote-dev.sh validate

# 5. Build, seed the one account, and start the stack.
./remote-dev.sh up
```

Open `https://<REMOTE_DEV_DOMAIN>` and sign in with the configured username and
password. `rdev.<your-domain>` is the recommended hostname.

Cloudflare dashboard setup:

1. Create a tunnel and copy its token into `REMOTE_DEV_TUNNEL_TOKEN`.
2. Add a public hostname for `rdev.<your-domain>` whose service is
   `http://caddy:80`.
3. Point DNS at the tunnel (the dashboard creates the CNAME).

Do **not** create a separate Cloudflare Access policy. Edge authentication is
deliberately not part of this stack; the tunnel plus the app password login is
the perimeter.

### Commands

| Command | Effect |
|---|---|
| `./remote-dev.sh init` | Create `.env.remote-dev` from the example when absent (active required values ship empty), generate missing service and PostgreSQL secrets, create the PostgreSQL data and auth signing-key dirs and `.opencode-state`, record the DB password fingerprint, ensure the env file is ignored, and validate `REMOTE_DEV_DOMAIN` (a fresh run creates the file then exits nonzero until the domain is set). Idempotent; existing values are never overwritten and missing generated secrets are filled in. |
| `./remote-dev.sh up` | Validate `REMOTE_DEV_DOMAIN` and the initialized DB password fingerprint before Compose interpolation, build images, start PostgreSQL, provision initial auth signing keys, start auth and speech, run the seed job, start (or restart) the stack, wait for health within the catalog speech budget (600s), print the URL. Other consumer values pass through empty and are validated by the consuming process. A seed failure leaves any previously running stack serving. |
| `./remote-dev.sh down` | Stop only this Compose project. Keeps the workspace, PostgreSQL data, and auth signing keys. |
| `./remote-dev.sh logs [service]` | Follow logs (`postgres`, `tunnel`, `caddy`, `auth`, `speech`, `remote-dev`, `seed`). |
| `./remote-dev.sh status` | Show container status (including stopped services) and the URL. |
| `./remote-dev.sh validate` | Validate the domain and DB password fingerprint, then check the Compose model without printing secrets. Requires a valid domain and an initialized env/state; other consumer values may remain empty. |
| `./remote-dev.sh shell` | Open a shell in the project workspace inside the `remote-dev` container. |

`validate` is a diagnostic, not a lifecycle stage: it checks the declared
domain and DB password fingerprint first (failing before any Compose
interpolation on an empty/invalid domain or changed initialized role
passwords), then checks the Compose model. Other consumer-owned values forward
empty without placeholder injection; `validate` does not validate
username/password/tokens or start the stack, and `up` proceeds to the consuming
processes for their configuration validation and readiness.

The script always passes `-p`, `-f`, and `--project-directory`, and passes
`--env-file` when the file exists. It never reads the primary `.env`. The
Compose project name is
`<directory>-remote-dev-<domain-slug>-<hash8>`, so it cannot collide with the
primary deployment. `up` derives it every run and writes
`REMOTE_DEV_PROJECT_NAME` to the env file for the other commands and direct
Compose use, matching `deploy.sh`. **Run `./remote-dev.sh down` before changing
`REMOTE_DEV_DOMAIN` or renaming the directory**; the new name does not tear down
the previous project.

`down`, `status`, `logs`, and `shell` do not require the domain or secret
values, so teardown stays reachable after a cleared value. `init`, `validate`,
and `up` require a valid bare-hostname `REMOTE_DEV_DOMAIN` before any Compose
interpolation because it is both the public origin input and the Compose
project identity; a single label, scheme, path, port, or uppercase/space-
containing hostname is refused (case is normalized to lowercase). Username,
password, token, and tunnel-protocol rules remain with their consuming
processes. If `.env.remote-dev` is lost, restore it before running stack
commands. Do not run `init` to recover a running stack; it creates a new env
file and new generated secrets.

`up` uses the shared `wait_for_services` helper from `web-deploy-env`, which
polls `docker compose ps --all`; an exited or created service fails the wait
instead of being hidden. On failure the message points at `status`, which shows
the stopped container, and `logs`. The seed job runs with `run --rm`, so it is
gone before the long-running stack is checked.

---

## Configuration

The committed template is [`.env.remote-dev.example`](.env.remote-dev.example).
`./remote-dev.sh init` is the supported way to create the parent root
`.env.remote-dev`; it copies the example bytes verbatim, so active required
values start empty. Existing values are never overwritten, modified, merged, or
migrated; `init` only fills in missing generated secrets. It documents every
value; the parent root `.env.remote-dev` is the runtime file. Compose reads it for interpolation only: it is never passed as
`env_file`, but it lives inside the read-write live-root mount, so the remote
shell can read it (see [Security](#security)).

Scripts and Compose do not preflight the app/seed/tunnel consumer values or
scan for placeholders; those pass through to the consuming processes and fail
there. The script-owned preflight is limited to deployment identity and local
state safety: a valid `REMOTE_DEV_DOMAIN` before interpolation and the
initialized PostgreSQL password fingerprint described below. A tunnel token or
hostname rejected by Cloudflare fails in the tunnel container.

The shared configuration model and format-selection rules are in
[`../rules/config.md`](../rules/config.md).
This section covers only the remote-dev-specific values.

Required:

| Variable | Meaning |
|---|---|
| `REMOTE_DEV_DOMAIN` | Public hostname, bare hostname only (no scheme or port). |
| `REMOTE_DEV_TUNNEL_TOKEN` | Cloudflare Tunnel token. Secret. |
| `REMOTE_DEV_USERNAME` | The single account's username. |
| `REMOTE_DEV_PASSWORD` | The account password. Long and unique. |

Required values start empty and are validated by the consuming process:
`LoadServe`/`LoadSeed` own the remote-dev app/seed inputs, auth and speech own
their service configuration (an empty management token disables that
management API and is reported by the service), and cloudflared owns the tunnel
token and transport protocol. The lifecycle script preflights only
`REMOTE_DEV_DOMAIN` in `init`/`validate`/`up` (bare fully-qualified hostname,
normalized to lowercase, no scheme/port/path) before interpolation; other
consumer values are never preflighted or placeholder-scanned.

Generated by `init` when missing:

| Variable | Meaning |
|---|---|
| `REMOTE_DEV_AUTH_API_TOKEN` | Auth management token: `seed` uses it to register the client, reconcile the account, and register speech capability purposes. |
| `REMOTE_DEV_SPEECH_API_TOKEN` | Speech management token: `seed` uses it to read the capability contract and verify the configured interrupt phrase profile. Never given to the long-running app. |
| `REMOTE_DEV_POSTGRES_PASSWORD` | PostgreSQL superuser password consumed by the shared initdb owner. |
| `REMOTE_DEV_AUTH_DB_PASSWORD` | Auth role password; Compose derives the auth `DATABASE_URL` DSN from it. |
| `REMOTE_DEV_SPEECH_DB_PASSWORD` | Speech role password; Compose derives the speech `DATABASE_URL` DSN from it. |
| `REMOTE_DEV_MEDIA_DB_PASSWORD`, `REMOTE_DEV_MESSAGE_DB_PASSWORD`, `REMOTE_DEV_APP_DB_PASSWORD` | Role passwords required by the shared initdb owner; this stack does not run the media, message, or app services (accepted shared-initdb role superset). |

Optional values and their defaults are owned by
[`.env.remote-dev.example`](.env.remote-dev.example); this section lists only
their remote-dev-specific purpose.
`REMOTE_DEV_PROJECT_NAME` is written by `up` (see [Commands](#commands)).
Speech-specific values:

| Variable | Meaning |
|---|---|
| `REMOTE_DEV_SPEECH_PORT` | Speech service port on the backend network; no host port. |
| `REMOTE_DEV_SPEECH_URL` | Base URL the app uses to know speech is configured and the seed uses for the management contract. |
| `REMOTE_DEV_SPEECH_INTERRUPT_PROFILE` | Interrupt phrase profile the BFF mints for `speech_interrupt`; the remote-dev speech service seeds it (`stop`, `cancel`) on first boot and the seed verifies it exists and is enabled. Primary deployments seed the same default `interrupt` profile through their own app seed. See [Speech server configuration and data](../../web-deploy-env/docs/speech-server.md) for speech configuration and seeding. |

PostgreSQL and auth-key storage:

| Variable | Meaning |
|---|---|
| `REMOTE_DEV_POSTGRES_USER` | PostgreSQL superuser; defaults to `postgres`. |
| `REMOTE_DEV_POSTGRES_DATA_DIR` | Host directory for the local PostgreSQL cluster; defaults to `<project>/agent-dev-env/data/postgres`. |
| `REMOTE_DEV_AUTH_KEY_DIR` | Host directory for auth signing keys (mode `0700`); defaults to `<project>/agent-dev-env/data/auth-keys`. Serving auth mounts it read-only; only the one-shot `auth-keys` provisioning job mounts it writable. |

Speech settings and phrase profiles live in PostgreSQL; no audio, transcripts,
or TTS output is persisted.

The workspace is mounted at `/workspaces/<parent-directory-name>` (for example
`/workspaces/my-app`), matching the local VS Code devcontainer so
OpenCode sessions can be resumed in either container. If the directory name is
not a safe path segment, it falls back to `/workspaces/project`. Set
`REMOTE_DEV_WORKSPACE_NAME` to override.

`init` creates missing files from the example and generates missing auth,
speech, and PostgreSQL secrets in the file, like the `web-deploy-env`
bootstrap. The env file is the durable owner of generated secrets; a shell
export is a per-invocation override and is never persisted. `up` never
generates a secret: `LoadSeed` rejects missing seed tokens, while auth and
speech report a disabled management API when their tokens are empty, and the
initdb owner fails on missing PostgreSQL role passwords.

The shared `web-deploy-env/docker/initdb` owner always requires all five role
passwords plus the superuser password on first cluster initialization, so
`init` generates all six even though only auth and speech run here. The media,
message, and app roles/databases are unused but deliberately populated by that
single owner.

Once the PostgreSQL data directory is initialized, the superuser and five role
passwords are baked into the cluster's first-boot provisioning. `init`,
`validate`, and `up` keep a mode-600 fingerprint at
`agent-dev-env/data/.remote-dev-db-passwords` (data-directory path + SHA-256 of
the password set). If the password values or data-directory path change after
initialization, the script refuses with reset instructions: stop the stack
(`./remote-dev.sh down`), then either restore the previous passwords in
`.env.remote-dev` or delete the dedicated data directory (destroying the
remote-dev auth/speech data) and rerun `./remote-dev.sh init`. Changing a
password before the first `up` (uninitialized data directory) is allowed and
updates the fingerprint.

The env file path is fixed at the parent root: `<parent>/.env.remote-dev`.
Stack commands do not accept a path override, so `init`, `up`, `status`,
and `down` always agree on the same file.

Values are parsed by both the lifecycle script and Compose. Quote values that
contain spaces, `#`, or `$` (single quotes keep them literal); an unquoted `#`
starts a comment.

`REMOTE_DEV_TUNNEL_PROTOCOL` selects the cloudflared transport. The example file
owns the default and the accepted values; cloudflared validates the passed
value. QUIC is usually faster, but its long-lived tunnel connection can wedge on
lossy or mobile/NAT paths, making the public URL intermittently unreachable
while every container still reports healthy. Use QUIC only to test the faster
transport.

If you use local Ollama from the remote shell, `setup-host.sh --install-ollama`
binds it to the Docker bridge gateway (the script prints the address, usually
`172.17.0.1:11434`). The remote-dev stack does not add a host-gateway alias, so
point the client at that bridge address. The shared OpenCode provider config
uses `host.docker.internal`; the local devcontainer maps it, and in the remote
shell you can either use the bridge address or add
`extra_hosts: ["host.docker.internal:host-gateway"]` to the `remote-dev` service
(it resolves to the same address and adds no exposure).

### Username and password rotation

Rotate credentials by stopping the stack first, editing the env file, and
starting it again:

```bash
./remote-dev.sh down
$EDITOR .env.remote-dev      # change REMOTE_DEV_USERNAME and/or REMOTE_DEV_PASSWORD
./remote-dev.sh up
```

`up` runs the idempotent seed job before starting the stack, so the account
reconciles and the app reads the new configuration in the same start:

- This is a **one-user application**. When the configured username is absent and
  auth holds exactly one other non-deleted account, the seed treats that account
  as the previous name and renames it in place. Treat the auth database as
  dedicated to this app; do not share it with unrelated accounts.
- A changed **username** renames the existing account in place, preserving its
  `sub` (and any downstream role assignments keyed by it). It does not create a
  second account.
  The rename revokes the account's sessions first, so a browser holding the old
  session cookie must sign in again with the new name. If the configured
  username is absent and auth holds more than one account, the seed refuses
  rather than guessing which one to rename. Extra accounts alongside the
  configured one are warned about and left untouched; they cannot sign in
  because the app only accepts `REMOTE_DEV_USERNAME`.
- A changed **password** updates the hash and revokes outstanding sessions.
- Because the stack was stopped first, live terminal and tmux sessions end;
  the workspace, `.opencode-state`, PostgreSQL data, and auth signing keys
  persist. Sign in again and open a new shell. A password changed directly
  through the auth management API while the app runs still ends live sessions
  at the next revalidation tick.

#### Extra accounts

The seed refuses to guess when `REMOTE_DEV_USERNAME` is absent and auth holds
more than one non-deleted account, and the error lists them. Extra accounts
alongside the configured one are also warned about and left untouched. Remove
an extra account deliberately, then run `up` again:

```bash
# Use the same parser as remote-dev.sh; sourcing the env file would expand
# characters in a password.
. web-deploy-env/scripts/lib/env.sh
load_env .env.remote-dev
export REMOTE_DEV_WORKSPACE_DIR="$PWD"
export REMOTE_DEV_POSTGRES_DATA_DIR="${REMOTE_DEV_POSTGRES_DATA_DIR:-$PWD/agent-dev-env/data/postgres}"
export REMOTE_DEV_AUTH_KEY_DIR="${REMOTE_DEV_AUTH_KEY_DIR:-$PWD/agent-dev-env/data/auth-keys}"

compose() {
  docker compose -f agent-dev-env/remote-dev/docker-compose.yml \
    --project-directory "$PWD" --profile seed "$@"
}

# List active accounts: read "sub" and "username" from the JSON items.
compose run --rm --entrypoint bash seed -c \
  'curl -fsS -H "Authorization: Bearer $AUTH_API_TOKEN" \
    "$AUTH_URL/auth/api/v1/admin/users?limit=50"'

# Soft-delete the extra sub; repeat with ?purge=true to remove it for good.
compose run --rm -e SUB='<extra-sub>' --entrypoint bash seed -c \
  'curl -fsS -X DELETE -H "Authorization: Bearer $AUTH_API_TOKEN" \
    "$AUTH_URL/auth/api/v1/admin/users/$SUB"'
```

---

## Architecture

```text
Browser (xterm.js, key bar, voice)
   |  HTTPS + WSS, host-only cookies
   v
Cloudflare edge -- CNAME rdev.example.com -- Cloudflare Tunnel
   |
   v  frontend (non-internal)
cloudflared (REMOTE_DEV_TUNNEL_TOKEN)
   |
   v
caddy  -- HTTP site http://<REMOTE_DEV_DOMAIN>
   |      headers, CF-Connecting-IP preserved, forwarded headers stripped
   |      /speech/* --> speech:8083 (client assets, recognition, synthesis)
   |      /*         --> remote-dev:8080
   v  workspace (non-internal, egress)
remote-dev:8080  (BFF + local PTY/tmux; no Docker socket)
   |
   +--> auth:8082    (backend, internal)  login / session lookup / logout
   +--> speech:8083  (backend, internal)  capability BFF / speech client proxy
   |         |
   |         +--> postgres:5432  (backend, internal; auth and speech databases)
   |
   +-- local PTY --> tmux session (allow-passthrough on) --> bash -l
```

Services: `postgres`, `tunnel`, `caddy`, `auth`, `speech`, `remote-dev`, plus
one-shot `auth-keys` and `seed` profiles. Networks: `frontend`, `workspace`
(needed for npm/Go/model APIs), and `backend` (internal; PostgreSQL, auth, and
speech only, reached by Caddy, the app's BFF for auth, the seed, and the
one-shot key provisioning job). There are no host ports. Auth signing keys are
provisioned before auth starts and mounted read-only to the serving replica.
The speech service has a 2 GB memory / 2 CPU profile matching the accepted G2
deployment; its models are baked into the image, and its settings and phrase
profiles live in PostgreSQL.

The browser mints its short-lived speech capabilities through
`POST /api/speech/capability` (session cookie, same-origin `Origin`, CSRF).
The BFF calls auth with the browser's own session token; the speech management
token is seed-only and never enters the app container or the browser. Caddy
proxies `/speech/*`, hides `/speech/api*` and `/speech/healthz`, flushes
streaming synthesis, and disables compression for speech routes.

The seed reads `GET /speech/api/v1/capability-contract`, registers every
exposed purpose in auth (including `speech_stt`, `speech_interrupt`,
`speech_phrases`, and `speech_tts` on the release image) with `remote-dev` as a
session minter, and verifies the configured interrupt phrase profile exists and
is enabled. Remote-dev's capability BFF mints only `speech_stt`,
`speech_interrupt`, and `speech_tts`; it ignores capability request bodies and
its voice UI does not configure phrase detection. Drift in speech-owned
fields, a missing or disabled profile, or an unavailable speech service fails
the seed closed before the stack starts.

**Exposure:** remote-dev is an **app/BFF**. Its terminal, login, and
capability-minting endpoints are edge-facing through Caddy; auth and speech
management APIs remain backend-only. The shared speech data plane and client
assets follow the deployment's
[Service Exposure Model](../../web-deploy-env/docs/service-exposure.md): the
browser connects directly to `/speech/recognition` and `/speech/synthesis`
with short-lived capabilities minted by `POST /api/speech/capability`. The BFF
does not proxy audio, and the browser never receives a management token.

Image layering (owners in `web-deploy-env`):

```text
web-deploy-ts-base:latest (owns Node; docker/Dockerfile.ts-base)
  -> web-deploy-ts-build:latest (build-only Node dependencies; Dockerfile.ts-build)
web-deploy-go-base:latest (owns Debian trixie runtime; docker/Dockerfile.go-base)
  -> web-deploy-go-build:latest (owns Go; internal golang stage; Dockerfile.go-build)
       -> web-deploy-dev-base:latest (inherits go-build + copies Node from ts-build)
            -> agent-dev-env:latest (adds tmux, OpenCode, Chrome, Go tools)
                 -> <project>-remote-dev:latest (adds the root-owned binary)
  -> <project>-speech:latest (speech runtime: server, sherpa/piper, models)
web-deploy-go-build:latest -> remote-dev Go build stage (static binary)
```

The remote-dev runtime derives from `agent-dev-env` and its Go build stage
consumes `web-deploy-go-build:latest` via the registry-relative
`GO_BUILD_IMAGE`; it declares no independent Go/Node version literal. The
speech build stage uses `web-deploy-go-build` and its runtime runs on
`web-deploy-go-base`, so it does not inherit the agent toolchain or Chrome.
External `postgres`, `cloudflared`, and `caddy` refs and service budgets are
checked derived literals from `web-deploy-env/deploy/service-catalog.json`
(byte-equality of the local edge-policy copy and lineage are checked by
`validators/caddy-policy.sh` / `validators/image-lineage.sh` against the pinned sibling
commit). The remote-dev app binary and entrypoint are root-owned `0755`; its
runtime user is `developer`.

Local images are `:latest` only. The agent image is built as
`agent-dev-env:latest` from `web-deploy-dev-base:latest`; after pulling toolkit
updates, run `bootstrap.sh --force` and rebuild the container. `configure.sh`
verifies that the running Node version matches the `web-deploy-env` pin, and
the remote-dev entrypoint runs the same check before serving the shell.

The image chain is also the toolchain contract: `web-deploy-go-build` owns Go
and `web-deploy-dev-base` inherits it, and the agent image adds `gofmt`,
`gopls`, `staticcheck`, `golangci-lint`, `govulncheck`, `dlv`, and `air`. The
Go build base installs `/etc/profile.d/go.sh`, inherited by the dev base, so
the `bash -l` tmux shell keeps the Go paths after Debian `/etc/profile` resets
`PATH`. `configure.sh` prints the detected Go toolset, and the remote-dev image
build verifies the same tools are present. After pulling toolkit changes, run
`web-deploy-env/scripts/bootstrap.sh --force` and
`agent-dev-env/scripts/bootstrap.sh --force` in that order so the rebuilt
`web-deploy-go-build:latest` and `web-deploy-dev-base:latest` exist before the
remote-dev image builds.

The design record and rationale are in [Architecture](docs/architecture.md).

---

## Terminal behavior

- `/ws` is authenticated; the Origin must match the configured domain.
- `/ws` always attaches the fixed tmux session. The client sends no command,
  argv, path, user, or container name; tab selection uses only a validated
  tmux window ID.
- The fixed session is created with `tmux new-session -d -s <session> -c
  /workspaces/<workspace-name> -- bash -l` when it does not exist. Before
  attaching, the backend runs `tmux set-option -gw allow-passthrough on` so
  OSC 52 sequences from visible panes reach xterm.js, then attaches with
  `tmux attach-session -t =<session>`. The explicit `-c` applies when the app
  creates the session, so a new shell starts in the workspace even when the
  tmux server was started elsewhere. Attaching to an existing session does not
  change its cwd; if an operator-created session has the wrong cwd, recreate it
  or `cd` to the workspace inside it.
- Disconnecting detaches tmux; the shell and running OpenCode TUI survive.
  Reconnecting attaches again.
- One active browser socket per account. A second connection immediately
  replaces the first (close code `4001`), so a sleeping phone can reconnect
  without waiting for the idle timeout. A replaced client shows a Take over
  button instead of a dead end.
- Idle timeout (default 30 minutes without client activity) closes the socket,
  not tmux.
- The server pings every 5 seconds to stay below short proxy idle timers.
  Cloudflare WARP proxy mode closes an idle connection after roughly 10 seconds;
  a 30-second ping left an idle terminal in a reconnect loop. The browser
  reconnects when the socket has been silent for 75 seconds, including on tab
  resume.
- Every 5 minutes the server rechecks `GET /sessions/current`. If the auth
  identity no longer matches the configured account, the socket closes with
  code `4004`. If auth rejects the session (expired or revoked), it closes with
  code `4003` and the browser reconnects; a reconnect resolves the same cookie
  and, on `401`/`403`, lands on `/login`. There is no refresh step.
- A shell `exit` closes the socket with code `4005`; the browser shows the
  reconnect overlay and does not auto-reconnect.
- A failed upgrade (for example, an expired session) reaches the browser as
  close code `1006` with no HTTP status. After a few retries the client probes
  `GET /api/session/status` instead of navigating blindly: the probe resolves
  the current session, and only a real `401`/`403` sends the browser to
  `/login`. A transport drop alone never reloads the page.
- Every socket close logs `cause`, `code`, `duration_ms`, `bytes_in`, and
  `bytes_out`, so a churn report can be attributed instead of guessed.
- Output uses terminal flow control: the writer has a fixed queue and applies
  backpressure to the PTY when the browser renders slower than the TUI
  produces. Output is delayed, not dropped or disconnected; a peer that stops
  reading is closed by the 10 s write timeout.
- Input is bounded by a 10 s PTY write deadline. A shell that stops reading
  input closes the socket with `terminal_write_failed`; it cannot pin the
  handler or its tmux client.
- Frames are binary PTY bytes in both directions plus small JSON control
  messages:
  - Client to server: `resize` (`cols` and `rows` required, each 1–1000),
    `scroll` (`lines` required integer, clamped to ±24; positive scrolls toward
    older output), `scroll-end` (no `lines`; cancels the app-owned scroll copy
    mode), and `ping`.
  - Server to client: `ready` and `pane` (`alternate`, `mouse`, and `opencode`
    booleans; `opencode` is true only when the active pane is confirmed to be
    the OpenCode TUI), `pong`, `error` (`code` and `message`), `exit` (`code`),
    and `ping` every 5 seconds. Any inbound frame counts as liveness; the
    client's 75-second watchdog marks the socket dead.
- `/healthz` checks `tmux` and the workspace; it does not depend on auth. The
  container healthcheck also requires the HTTP listener to answer that route on
  `127.0.0.1:<port>`, so a wedged server is reported unhealthy.

#### Close codes

| Code | Cause | Client behavior |
|---|---|---|
| `1006` | The upgrade failed or the transport dropped without a close frame. | Retries; after several failures it probes `/api/session/status`. Only a real `401`/`403` navigates to `/login`. |
| `4000` | Idle timeout with no client activity. tmux keeps running. | Shows Reconnect and Reset; reconnecting attaches the shell again. |
| `4001` | A newer WebSocket replaced this one. | Offers **Take over**. |
| `4002` | The terminal could not start, or a control frame was invalid or too large. | Shows Reset; check the container logs for the cause. |
| `4003` | Auth rejected the session at revalidation (expired or revoked). | Reconnects; a `401`/`403` lands on `/login`. |
| `4004` | The session belongs to a different account than the configured one. | Navigates to `/login`; sign in again. |
| `4005` | The shell exited. | Shows Reconnect and Reset; does not auto-reconnect. |
| `4006` | The app-owned scroll copy mode could not be cancelled before a key, so the key was dropped. | Shows Reconnect; reconnecting resumes input. |

If `tmux` is missing, the app exits with an actionable error. Rebuild the base
image (`./agent-dev-env/scripts/bootstrap.sh`) after adding it.

---

## Mobile

The UI is mobile-first: full-viewport terminal, safe-area insets, a sticky key
bar, `visualViewport` resizing, touch scrolling, and reconnect with backoff.
The terminal is vendored xterm.js 6.0.0 with `@xterm/addon-fit` 0.11.0 (MIT;
license files are in the static directory). No CDN is used.

Key bar: **Clear** first, then Esc, Tab, Shift+Tab, arrows, Home/End,
PgUp/PgDn, Ctrl/Alt latches, Ctrl+C/D, paste, copy (mouse only), and font size.
Clear applies the `^A ^K` macro to the current input line in both shell and
Buffer modes. On desktop the bar starts hidden; toggle it from the top bar.
Tapping a key-bar button on touch preserves the terminal's focus and
soft-keyboard state; the **⌨** key is the explicit focus/keyboard toggle, and
the manual Paste prompt fallback still focuses the terminal after the prompt
closes. Showing or hiding the bar refits the terminal and sends the new size to
the PTY. The bar has no tmux prefix button; the tmux prefix remains available
from the keyboard or the Ctrl latch.

Touch scrolling: drag one finger vertically over the terminal. Inside the
OpenCode TUI or any mouse-tracking app, the gesture is translated into wheel
events aimed at the transcript above the composer, so the app scrolls and the
page stays fixed. In a plain shell it is a server-side tmux scrollback gesture:
positive drag-down means older output, the server enters copy mode, and typing
cancels the scroll gesture's copy mode before the key is sent. A copy mode
entered manually with the tmux prefix is user-owned; leave it with `q` or
`Escape`. A reconnect may clear a leftover pane mode as best-effort recovery.
Shell mode adds an 8 px bottom clearance on coarse pointers for Gboard's
divider; TUI and mouse modes are unchanged. Pinch
zoom is disabled on the terminal; use the key bar A−/A+ buttons to change the
font size. The local xterm scrollbar is not tmux history; use the drag gesture
or the wheel.

Desktop **Copy** is in the top bar. Select text with the mouse: in a shell an
ordinary drag selects; in a mouse-tracking app use Shift-drag (Option-drag on
macOS). In OpenCode and other TUI apps that emit OSC 52, dragging and releasing
copies the selection to the browser clipboard through tmux passthrough and
xterm.js's OSC 52 handler, using the same shared clipboard path. Only standard
clipboard (`c`/default) writes up to 1 MiB are honored; malformed, oversized,
or unsupported payloads are ignored, and only clipboard failures show a status
message. The topbar **Copy** control remains the fallback for xterm selections:
Copy appears only when text is selected and uses the shared clipboard path with
a status message on success or failure. It runs over the same HTTP origin; no
terminal bytes are sent.

Touch devices do not use long-press selection. A long-press fires xterm.js's
`contextmenu` handler, which copies the selection into its hidden textarea;
Android can then re-commit that value as duplicated input while typing, often
after a quick reconnect. The keybar Copy button is hidden on touch for the same
reason and remains available with a mouse; the topbar Copy control is
desktop-only.

IME suggestions are handled separately. xterm.js 6.0.0 diffs its hidden
textarea as if text were only appended, so a Gboard/SwiftKey word replacement
(`insertReplacementText`) makes it re-send the whole line. `app.js` captures
keyCode 229 IME edits on the terminal host, compares the textarea with what was
already sent, erases the difference with backspaces, and sends only the new
suffix. CJK composition still goes through xterm. On screens up to 720 px the
cursor blink is off and scrollback is 2000 lines, because OpenCode redraws the
full alternate screen on every keystroke.

Printable typed or dictated text is coalesced for 100 ms (or 256 characters)
and then sent in one frame, reducing WebSocket frames and PTY writes while
typing fast. Enter, Tab, Esc, arrows, Ctrl/Alt, paste, and key-bar actions still
flush immediately, so autocomplete, `vim`, and tmux keep their normal behavior.

The top bar **Buffer** toggle opens a client-side editor over the terminal.
Typed text appears there instead of going to the PTY; dictated utterances
append at the end with a separating space and are not submitted until you send
them. A finalized segment that ends with a spoken `enter`, `send`, or `submit`
sends the whole box with one Enter. A dictated segment can also end with a
spoken punctuation command; see
[Spoken punctuation](#spoken-punctuation-dictation).

Buffer is a hard input boundary: control keys, paste, and navigation never send
the buffer to the PTY. Only Enter, the **→** button, toggling Buffer off, or a
trailing spoken `enter`/`send`/`submit` transmits text. Editing is
readline-style:

| Key | Action |
|---|---|
| `Ctrl-A` / Home | Move to the start |
| `Ctrl-E` / End | Move to the end |
| `Ctrl-B` / Left | Move one code point left |
| `Ctrl-F` / Right | Move one code point right |
| `Ctrl-K` | Cut from the caret to the end |
| `Ctrl-U` | Cut from the start to the caret |
| `Ctrl-W` | Cut the previous word |
| `Ctrl-Y` | Yank the last cut at the caret |
| `Ctrl-D` / Delete | Delete at the caret |
| Backspace | Delete before the caret |

A visible caret marks the edit point, and the box is focusable, so keyboard and
screen-reader users can edit it without focusing xterm's hidden textarea. On a
touch device the box is a display surface: tapping it focuses the box, not the
on-screen keyboard. Tap the **⌨** key to return focus to the terminal before
typing with the virtual keyboard; other key-bar keys preserve the existing
focus and keyboard state instead of opening or closing the keyboard.
Pasting while Buffer is active inserts at the caret and converts CRLF/CR/LF to
spaces; it never uses xterm's bracketed-paste path. The key bar's **Clear**
button empties the buffer through the same `^A ^K` editing path (the caret
moves to the start and the line is cut to the end kill buffer), leaves Buffer
on, and works the same way in the shell by sending `^A ^K` to the PTY. The key
bar's Esc, Tab, arrows, Home/End, `^C`, and `^D` keys remain explicit terminal
actions and do not flush or send the buffer. If the socket is not open nothing
is lost: the text stays and the mode stays on.

The **→** button sends the whole box as one frame with no newline; Enter sends
the text and the newline as separate frames, matching typed input, so a TUI
composer such as OpenCode submits instead of treating the newline as pasted
text. Both clear the box and leave Buffer on; the toggle is the only way off,
and toggling it off sends the visible contents first. Empty Enter sends a bare
newline; an empty arrow only focuses the terminal.

The box holds at most 8,000 code points. The counter shows `used/8000`; at the
cap it turns red and a status line says further text is not added, and inserted
text or a paste is truncated at a code-point boundary rather than auto-sent. A
dictated segment that does not fit is refused as a whole and leaves the box
unchanged; if it was a submit segment, the status says the submit was not
applied and nothing was added, and a bare `enter` or the **→** button still
sends the box. The cap
applies only while Buffer is on and keeps one buffer frame well
under the 64 KiB WebSocket read limit. The preference is off by default and
stored in `localStorage` (a storage failure falls back to the session default
instead of breaking the page).

The remote Compose service sets OpenCode's documented inline CLI-settings
override (`OPENCODE_CLI_CONFIG_CONTENT`) to `{"animations":false}`. `animations`
is a TUI setting, so it belongs to CLI config rather than `opencode.json`.
OpenCode's usage-limit upsell is a full-screen, 30 fps truecolor animation; on
a phone xterm.js paints that in the DOM, so a repaint every frame can lock or
crash the browser tab.
Disabling interface animations keeps the dialog and its text usable without
that burst. Spinners and transitions inside the remote TUI are static as a
result; the local devcontainer is unaffected.

Test in Chrome on a real Android device, not only emulation. Supported browsers
are Chrome on desktop and Chrome on Android; there is no device matrix and other
browsers are out of scope for this deployment.

---

## Tabs, OpenCode, and voice

The tab switcher and voice controls are always part of the frontend; there is
no backend feature flag and no deployment variant that removes them. Voice
controls appear when the shared speech client loads, but speech remains
disabled until the browser proves the Opus support each enabled feature needs.

- **Tabs:** the **Tabs** button opens a compact, horizontally scrolling row of
  the current tmux windows. Each button shows the window's tmux index; the
  active window is highlighted and **+** creates and selects a login-shell
  window in the workspace. Selecting a tab, creating one, pressing `Escape`, or
  clicking outside the row closes it. `GET /api/tabs` is a read-only snapshot
  taken on open; it returns an empty list when the session is not running, and
  **+** creates the session with one window. Select and new use
  `POST /api/tabs/select` and `/api/tabs/new` (auth + CSRF). The popup does not
  poll; reopen it to refresh.
- **OpenCode:** launch it by typing `opencode` in any tab. There is no
  dedicated OpenCode button, endpoint, or URL target; it is a normal shell
  command. The Tabs popup lists the resulting tmux window like any other.
- **Dictation:** one **Voice** toggle in the top-left header cluster,
  immediately after the status/brand group and outside the scrolling action
  row. While it is on, the shared client streams Opus to the self-hosted
  `/speech/recognition` service and transcribes continuously; no browser
  speech service receives audio. The pinned ASR model emits uppercase text
  without sentence punctuation; the remote-dev formatter lowercases a fully
  uppercase finalized segment and leaves mixed-case output unchanged. Ordinary
  text never presses Enter: with
  Buffer off, each finalized utterance is sent immediately with a trailing
  space; with Buffer on, utterances append to the visible box with a separating
  space and are sent only when you press Enter or the arrow. A spoken `enter`,
  `send`, or `submit` at the end of a finalized segment submits the preceding
  text (Buffer off) or the whole box (Buffer on) with exactly one Enter; see
  [Spoken punctuation](#spoken-punctuation-dictation). A finalized segment
  that is just `clear` clears the current input line with the same shared
  `^A ^K` action as the key bar Clear button; see
  [Spoken clear command](#spoken-clear-command-dictation).
  While the active pane is the OpenCode TUI, known skill names followed by
  `skill` are rewritten to their exact registered hyphenated IDs (see
  [Spoken skill names](#spoken-skill-names-dictation)). While that pane shows
  an OpenCode form prompt and Buffer is off, dictated text dismisses the form
  with one `Escape` (the tool receives its dismissal) and, after the matching
  close event, sends the transcript through the normal composer path; while a
  permission prompt is open, dictation is held with a status notice and never
  approves or rejects automatically. Prompt state comes from structured
  OpenCode events, works whenever Voice has STT or TTS, and is skipped in
  Buffer mode.
  Hidden tabs stop capture and resume when the page is visible. A microphone
  or capture failure disables dictation with a notice while reading can remain
  available.
- **TTS:** the same toggle reads new assistant text for the current root
  OpenCode session, sentence by sentence, as it streams. The app subscribes
  read-only to the TUI's local OpenCode event API and relays only
  `session.text.delta` and `session.text.ended` assistant text events plus
  structured `form.*` and `permission.*` prompt open/close events through
  authenticated `GET /api/voice/stream`; `session.viewed` selects the root
  session and is not spoken. Prompt open events are read once as form title,
  field titles/descriptions, options (including the custom free-text option),
  or permission action/resources/message/choices; close events clear state and
  are not spoken. Form answers, permission replies, shell stdout/stderr, tool
  calls, reasoning, and subagent sessions are never spoken. Prompt state uses
  live events only, so a prompt opened before the voice stream connects or
  across a reconnect is not tracked. Each sentence is sent to the self-hosted
  `/speech/synthesis` service and decoded from the framed Opus stream; playback
  starts before the whole reply is synthesized. TTS needs the TUI's OpenCode
  service; if it is not running the toggle still dictates and the title shows
  that it is waiting.
  The shared client switches recognition to interrupt mode while reading. With echo
  cancellation available, a configured phrase stops playback and aborts
  synthesis, then recognition returns to STT. When AEC is unavailable or
  reports false, interruption is disabled with a notice and dictation becomes
  half-duplex (capture is paused during playback). Echo cancellation is the
  only echo defense; a genuine `stop` or `cancel` interrupts even when the
  reply contains that word. Set
  `localStorage.setItem('rd-voice-debug', '1')` and load with `?voice-debug=1`
  for status, length, and error-code logs; text is never logged. Nothing is
  stored or sent back to OpenCode, and there is no backend enable flag.
- **Opus only:** capture and playback use WebCodecs Opus at 48 kHz. There is no
  PCM16 client path and no fallback to browser `SpeechRecognition` or
  `speechSynthesis`. If Opus capture is unavailable, STT and interruption are disabled
  with a notice; if Opus playback is unavailable, TTS is disabled with a
  notice. If neither remains, the toggle turns off and says speech is
  unavailable.
- **Capabilities:** the page posts to `/api/speech/capability` with the session
  cookie, same-origin `Origin`, and CSRF header. The BFF mints short-lived
  `speech_stt`, `speech_interrupt`, and `speech_tts` tokens through auth and returns
  them with `Cache-Control: no-store`; it never requests `speech_phrases` even
  when the shared speech service exposes it. The browser never receives the auth
  session token or either management token. The page refetches capabilities
  after a background/foreground cycle or takeover resume.
- If only speech recognition is unavailable (for example, the microphone is
  blocked or Opus capture is unsupported), the toggle stays on for TTS and the
  title says dictation is unavailable instead of turning the mode off.

### One terminal owner by design

remote-dev is a single-user, single-active-client application. One WebSocket owns
the terminal and one voice stream follows that owner. A second connection takes
over: the old socket closes with `4001`, its page pauses voice without
reconnecting the stream, and taking the terminal back resumes voice. There are no
read-only viewers, multiple sockets, or listen-only voice. This is intentional:
one user, one shell, no split input and no stale streams. Takeover is expected,
not an error; the replaced client offers **Take over** and must not affect input,
resize, scroll, or voice after it loses ownership.

Copy-mode ownership follows the same rule. The app cancels only the copy mode its
own scroll gesture created. A mode entered manually with the tmux prefix is
user-owned and is left for the user to exit with `q` or `Escape`; a reconnect may
clear a leftover pane mode as best-effort recovery.

### Spoken punctuation (dictation)

Dictation recognizes a small set of English spoken commands at the **end of a
finalized segment**. Say the command instead of the mark:

| Say at the end of a segment | Result |
|---|---|
| `period`, `full stop` | `.` |
| `comma` | `,` |
| `question mark` | `?` |
| `exclamation point`, `exclamation mark` | `!` |
| `colon` | `:` |
| `semicolon` | `;` |

`enter`, `send`, and `submit` are end-of-segment submit commands, not
punctuation. The command word is stripped, the remaining text is formatted, and
exactly one Enter follows: with Buffer off the text is sent immediately; with
Buffer on the remaining text is appended to the box and the whole box is sent.
Saying only the command sends a bare Enter (or submits the current box). A
prose sentence that ends in one of these words submits too (`I will send` sends
`I will`); review in the Buffer when that matters.

The command must be the last word or phrase; `a period of time` and other
mid-sentence uses are left alone. English only: other recognition languages
pass through unchanged, and the table is not localized. Pauses do **not** add
punctuation or submit by themselves.

Every ordinary segment is sent with one trailing space; a Buffer-on segment
also gets one leading space when the box does not already end in whitespace.
The rule is per segment and stateless, so a mark spoken as its own segment is
separated by a space (`hello` then `period` gives `hello . `) and a later mark
can follow an existing one. Within one segment, an existing `.`, `!`, or `?` is
kept and not doubled; weaker trailing punctuation (comma, colon, semicolon) is
replaced by the spoken mark. The next segment is not capitalized automatically.
Other newline commands are not supported; in Buffer mode a newline sends the
box.

A sentence that legitimately ends with one of these words is a known false
positive: `I studied the period` becomes `I studied the.`. The buffer is
editable, and `full stop` is unambiguous when the word itself is intended.

### Spoken clear command (dictation)

A finalized segment whose entire content is `clear` (case-insensitive, with
optional trailing engine punctuation) clears the current input line using the
same shared `^A ^K` action as the key bar **Clear** button. With Buffer on it
empties the visible buffer through the buffer editor and leaves Buffer on; with
Buffer off it sends `^A ^K` to the PTY so readline clears the current shell
line. The command must be the whole segment: `clear the screen`,
`please clear`, `clearance`, and `clear send` (which submits the text `clear`)
do not trigger it. Spoken punctuation such as `clear period` inserts `clear.`
as ordinary text. In a non-shell TUI the macro is still sent literally; use the
application's own clear or close controls if it interprets `^A`/`^K`
differently.

### Spoken skill names (dictation)

When the active pane is the OpenCode TUI, dictation rewrites a spoken skill name
followed by the word `skill` to the exact ID OpenCode registered. It works in
PTY and Buffer modes and composes with punctuation and submit commands:

| Say | Result |
|---|---|
| `design change skill` | `design-change skill` |
| `review council skill` | `review-council skill` |
| `please use the design change skill to review this` | `please use the design-change skill to review this` |
| `design change skill period` | `design-change skill.` |
| `design change skill enter` (Buffer off) | `design-change skill` plus one Enter |

Matching is deliberately narrow: only IDs registered for the workspace match,
frontmatter display names do not, and a standalone `skill` must follow the name.
`design change skills`, `design change skill's`, `design change skill-set`, and
unknown phrases are unchanged; the surrounding text and the word `skill` are
preserved. A name split across two dictated segments is not joined.

The rewrite applies only while the active pane is confirmed to be the OpenCode
TUI; a shell or another TUI is never rewritten, and a reconnect, tab switch, or
failed pane query keeps it off until the pane is confirmed again. Launch
`opencode` directly (a wrapper that reports `node`/`bun` is not detected) and
allow up to one 3-second pane poll after launch. The catalog is scoped to the
workspace, so a TUI started in a subdirectory may register a different skill
set. If the catalog is unavailable, dictation still works without blocking on
it.

See [Skill-name normalization internals](docs/skill-name-normalization.md) for
the detection, catalog, matching, and refresh mechanics, and
[Voice dictation internals](docs/voice-dictation.md) for the pipeline, action
contract, and buffer lifetimes.

---

## Security

- Cloudflare Tunnel for transport and origin authentication; no Cloudflare
  Access. Use a strong unique password.
- No Docker socket, no exec broker, no container discovery. The inherited
  Docker CLI/Compose plugin is for config-only checks and cannot reach a
  daemon.
- Non-root `developer`, `cap_drop: ALL`, `no-new-privileges`, no privileged
  mode, no host namespaces, no devices, no host ports.
- The filesystem is writable on purpose: this is a devcontainer (`apt`, `npm`
  installs, caches, shell history). A read-only rootfs would break it.
- The app and shell share one UID and container. There is no privilege boundary
  between them. The seed-job split keeps secrets out of the app's process
  environment, but it is not a confidentiality boundary: the app can read the
  mounted `.env.remote-dev` if it is compromised.
- The live root is mounted read-write. The shell can read `.env*` (including
  this stack's secrets), `data/`, and uncommitted work. Do not deploy this on a
  host whose project root contains secrets you would not expose to a remote
  shell.
- The remote-dev PostgreSQL data directory (`agent-dev-env/data/postgres`) and
  auth signing-key directory (`agent-dev-env/data/auth-keys`, mode `0700` with
  key files mode `0600`) are deconflicted from the consuming app's `./data`. The
  live-root shell shares the internal `backend` network with PostgreSQL and can
  read the database credentials and key files under the accepted trust model;
  the management tokens in `.env.remote-dev` already let it call both service
  APIs. The project-local placement is backup and reset hygiene, not a
  shell-compromise boundary. Consuming app data is separate and untouched.
- The app environment contains no password, management token, signing key, or
  tunnel token. It receives only the domain, username, auth client ID, auth
  URL, speech URL and interrupt phrase profile, log level, and terminal
  settings. The mounted env file still exposes those secrets to the app
  process.
- The tunnel token is in `.env.remote-dev` and `cloudflared`; the password is in
  `.env.remote-dev` and the one-shot `seed`; the auth management token is in
  `.env.remote-dev`, `auth`, and `seed`; the speech management token is in
  `.env.remote-dev`, `speech`, and `seed`; the auth signing keys are provisioned
  under the auth key directory and mounted read-only to auth; PostgreSQL role
  passwords are in `.env.remote-dev` and the service DSNs. A shell compromise
  is therefore equivalent to compromise of the remote-dev services, their
  databases, and the tunnel.
- Speech exposure follows the deployment's
  [Service Exposure Model](../../web-deploy-env/docs/service-exposure.md): the
  speech management API and `/speech/healthz` are backend-only, while
  recognition and synthesis are edge-public and capability-gated and the
  versioned client assets are edge-public and anonymous. Caddy proxies those
  public routes and hides `/speech/api*` and `/speech/healthz`. The browser
  holds only short-lived `speech_stt`, `speech_interrupt`, and `speech_tts`
  capability tokens minted by the app BFF; remote-dev does not request
  `speech_phrases`. It never receives an auth session token or either
  management token.
- `CF-Connecting-IP` is read only from a private peer (Caddy), validated as an
  IP literal, and asserted as `X-Client-IP` toward auth. Caddy strips
  client-supplied `X-Client-IP` and `X-Forwarded-For`; the app never reads
  `X-Client-IP` from the edge.
- Logs contain auth events, session open/close, tab list/select/create events,
  speech start/stop and error codes, and failures. They never contain
  passwords, tokens, terminal output, transcripts, or TTS input text.

### Shared state and cross-container resume

The workspace and the OpenCode data directory (`.opencode-state`, mounted at
`~/.local/share/opencode`) are shared with the local VS Code container. Sessions
live in the SQLite database under that directory, so a session started here
appears in the local container's `/sessions` list (aliases `/resume` and
`/continue`) and can be continued there, and the reverse. Resume needs no export
or import. Both containers must expose the project at the same path,
`/workspaces/<project-directory-name>`; `remote-dev.sh` derives that name from
the project directory. Multiple OpenCode sessions inside one container are
normal. Never delete `.opencode-state` or the container's data directory as
cleanup: it is the host's session database, not a disposable cache.

OpenCode's runtime state directory (`~/.local/state/opencode`, which holds the
managed-service registration in `service.json`, locks, and PTY files) is
deliberately **not** shared. If two containers share it, each TUI sees the
other's service registration, decides it was replaced, and restarts its server
in a loop ("Restarting service… your session will resume automatically.").
Each container therefore keeps its own ephemeral runtime state; prompt history
and TUI preferences in the remote container reset on recreate.

Avoid running OpenCode against the shared data directory from both containers
at the same time. SQLite WAL tolerates concurrent access, but version skew or a
session change in one process can confuse the other. Stop or idle one
environment when switching.

The remote stack does not start the application dev server; its PostgreSQL
cluster serves only auth and speech and publishes no host port.

### Teardown and backups

`./remote-dev.sh down` stops only this project. The PostgreSQL data directory
(`agent-dev-env/data/postgres`, gitignored) contains the auth and speech
databases: auth account and password hashes, sessions, settings, audit rows,
speech settings, phrase profiles, and schema/seed metadata. The auth signing
key directory (`agent-dev-env/data/auth-keys`, gitignored, mode `0700`) holds
`keys.json` and the private key files. Both live project-local under
`agent-dev-env/data`, separate from the consuming app's data, and neither is part
of the parent deployment's backup workflow. This development stack has no online
backup/restore workflow.

Deleting the PostgreSQL data directory while the stack is down resets both
service databases to empty; the next `up` lets the shared initdb owner recreate
the roles and logical databases, and the services self-initialize the current
schema and first-boot seeds. Deleting the auth key directory makes the next
`up` provision a fresh signing key. Deleting both is a **full auth reset**, not
part of a normal rotation: change credentials with `down`, edit the env file,
and `up`. A full reset creates one account with a new `sub`, so state keyed by
the old `sub` is orphaned and all sessions are gone.

For a manual developer copy, stop the stack so the PostgreSQL files and keys
are consistent, archive `agent-dev-env/data/postgres` and
`agent-dev-env/data/auth-keys` together (the PostgreSQL directory may require
host permissions), and start it again. Never copy a live PostgreSQL data
directory. Restore the database and matching keys together.

Container home is ephemeral: shell history, caches, `apt install`, global npm
installs, generated OpenCode config, and OpenCode runtime state (prompt
history, TUI preferences) are lost on recreate. The workspace and the
`.opencode-state` data directory persist.

---

## Tests

Run `go test ./...` from `agent-dev-env/remote-dev`. Besides the Go packages,
`TestVoiceTextScript`, `TestVoiceScript`, `TestOpenCodeVoiceScript`, and
`TestClientLogicScript` run the committed Node tests
`internal/web/testdata/voice-text.test.js`, `internal/web/testdata/voice.test.js`,
`internal/web/testdata/opencode-voice.test.js`, and
`internal/web/testdata/client-logic.test.js` with Node's built-in `node --test`
runner. Those tests are JavaScript because the shipped helpers are browser
JavaScript, and a Go copy could drift. CI and the devcontainer install Node, so
the tests are required there; a minimal host without `node` on `PATH` skips them
instead of failing. The same suite covers the dictated skill-name normalizer;
`go test ./...` covers the catalog route, the OpenCode skill client, the
capability BFF, the pane command parser, and the `opencode` publisher flag.
The shared Opus controller and AudioWorklet have their own `node --test` suite
under `web-deploy-env/services/speech-server/clientassets/`. Visual layout and
responsiveness, live WebCodecs audio, AEC, and the WebSocket transport remain
manual Chrome checks on desktop and Android.

### Browser E2E

The browser suite lives in `agent-dev-env/remote-dev/e2e/`. It builds a
build-tagged Go fixture (`cmd/e2e-server`) that runs the real `web.Server` over
TLS at `https://127.0.0.1:18080` with an in-memory auth service and the real
local PTY/tmux terminal backend. `tmux` must be on `PATH` (the devcontainer and
CI provide it). It covers signed-out redirects, the generic login page and
login/logout, the terminal shell and versioned assets, live shell input/output
through the browser WebSocket and tmux session, tmux session persistence across
a browser reload, CSRF and session rejection on the capability BFF, the
successful capability shape with `Cache-Control: no-store`, the absence of any
`speech_phrases` capability, the absence of any management token, the
Clear-first keybar order, the absence of the tmux key, Voice placement in the
top-left cluster, touch key-bar focus preservation, keyboard toggling and
activation refocus, the paste prompt fallback, key-bar startup/toggle refit,
and Buffer-mode clearing through the shared handler.

```bash
cd agent-dev-env/remote-dev/e2e
npm ci
npm test                 # wrapper: build fixture, ensure Chromium, run Playwright
```

The wrapper keeps Chromium under `e2e/.cache/ms-playwright`, preflights port
18080, and builds the fixture before Playwright's web-server timeout. CI runs
the same `npm test` after installing Chromium, system dependencies, and `tmux`.
The fixture isolates its tmux state in a per-run `TMUX_TMPDIR` and unique
session and cleans it up on shutdown, so local runs do not touch existing tmux
sessions. It does not need Docker, OpenCode, real auth, or the speech service;
DOM layout, live audio, AEC, and the real tunnel remain manual checks.

### Manual verification (operator)

To validate the domain/fingerprint and Compose model without starting anything,
after setting `REMOTE_DEV_DOMAIN` in `.env.remote-dev`, run:

```bash
./remote-dev.sh validate        # domain/fingerprint + Compose model (seed profile)
```

It must print `Compose configuration is valid.` An empty/invalid domain is
refused before Compose interpolation; username, password, tokens, and tunnel
protocol still pass through empty and fail in the consuming process when `up`
starts the stack.

CI `.github/workflows/remote-dev.yml` checks out the pinned `web-deploy-env`
sibling commit and runs Go/JS/ShellCheck/Playwright tests, the Compose model
with a mode-600 env stand-in, `validators/caddy-policy.sh`,
`validators/image-lineage.sh`, `caddy validate` against the committed local policy
copy, and the offline single-host smoke checks. Live stack verification on a
Docker host uses the manual steps below (no CI secrets are used).

Run the remaining checks on the Docker host; the live checks assume
`./remote-dev.sh up` is running. They cover the pinned edge images, the live
tunnel, browser behavior, and the host-side guards. Supported browsers are
**Chrome on desktop and Chrome on Android**; other browsers are out of scope.

```bash
./remote-dev.sh status          # every service running/healthy, including stopped
./remote-dev.sh logs tunnel     # no reconnect loop; Ctrl-C to stop
```

- **Caddy config:** from the project root, validate the committed Caddyfile with
  the pinned image:

  ```bash
  docker run --rm \
    -e REMOTE_DEV_DOMAIN=rdev.example.com \
    -e REMOTE_DEV_APP_PORT=8080 \
    -v "$PWD/agent-dev-env/remote-dev/Caddyfile:/etc/caddy/Caddyfile:ro" \
    -v "$PWD/agent-dev-env/remote-dev/caddy/edge-policy.caddy:/etc/caddy/edge-policy.caddy:ro" \
    caddy:2.11.9-alpine caddy validate --config /etc/caddy/Caddyfile
  ```

  Expected: `Valid configuration`. Also run the source policy check from the
  parent root:

  ```bash
  bash web-deploy-env/scripts/validators/caddy-policy.sh \
    --root web-deploy-env \
    --copy agent-dev-env/remote-dev/caddy/edge-policy.caddy \
    --derived-caddyfile agent-dev-env/remote-dev/Caddyfile
  bash web-deploy-env/scripts/validators/image-lineage.sh \
    --root web-deploy-env --agent-root agent-dev-env
  ```
- **Single-host smoke:** after `up`, verify `./remote-dev.sh status` shows all
  long-running services healthy (respecting catalog start/stop budgets: auth
  20s, speech 25s, caddy/tunnel 30s, postgres 30s), `curl -fsS` succeeds against
  the app `/healthz` inside the container network (or through the tunnel), and
  `down` exits cleanly while preserving data. `./remote-dev.sh validate` must
  pass with a valid domain and fail on a changed initialized role password.
- **Pinned images:** `./remote-dev.sh status` must show `caddy` and
  `remote-dev` healthy and `tunnel` running. The tunnel image has no healthcheck,
  so `running` is the expected state there. Inspect the Caddy healthcheck (it
  uses `wget --spider` from the pinned image):

  ```bash
  docker inspect --format '{{json .State.Health}}' \
    "$(docker ps -q --filter label=com.agent-dev-env.role=caddy)"
  ```

  A read-only `cloudflared` that cannot write scratch space restarts; check
  `docker inspect --format '{{.RestartCount}}'` for the tunnel container and
  `./remote-dev.sh logs tunnel`.
- **Live tunnel:** open `https://<REMOTE_DEV_DOMAIN>` from a desktop and the
  Android device. The shell WebSocket and the voice SSE stream both work, and
  the tunnel logs show a connected tunnel rather than a reconnect loop.
- **Credential rotation:** stop the stack, change `REMOTE_DEV_PASSWORD` (or
  `REMOTE_DEV_USERNAME`), and run `./remote-dev.sh up`. The old browser must not
  resume the session: signing in requires the new credential, a password change
  revokes sessions, and a username rename revokes them before the rename. There
  is no refresh cookie to replay.
- **Data-dir/domain/fingerprint guards:** on a disposable host, run
  `REMOTE_DEV_POSTGRES_DATA_DIR=/tmp ./remote-dev.sh init` and
  `REMOTE_DEV_AUTH_KEY_DIR=/tmp ./remote-dev.sh init` with a valid
  `REMOTE_DEV_DOMAIN=rdev.example.test`; each must refuse the existing `1777`
  directory instead of re-moding it. Also run
  `REMOTE_DEV_POSTGRES_DATA_DIR=./data/postgres ./remote-dev.sh init` (and the
  same with `REMOTE_DEV_AUTH_KEY_DIR`) to confirm a project-local path outside
  `agent-dev-env/data` is refused, and set either variable to `..` to confirm
  an ancestor of the project is refused. `REMOTE_DEV_DOMAIN=` and
  `REMOTE_DEV_DOMAIN=https://rdev.example.test` must fail before Compose
  interpolation. On a disposable initialized data dir, change
  `REMOTE_DEV_AUTH_DB_PASSWORD` and run `./remote-dev.sh validate`; it must
  refuse with reset instructions. Do not point the real stack at `/tmp`.
- **UID/GID:** `id -u` and `id -g` should be `1000`; otherwise `up` warns and
  the bind mounts must still be writable by UID 1000 inside the container.
- **Image pins:** re-check with `docker buildx imagetools inspect` (or
  `docker pull`) when a pin changes; the Compose/Dockerfile tags remain the
  source of truth.

In **Chrome on desktop**, verify:

1. Open the public URL signed out: `/login` has no visible heading/title or
   workspace label, a neutral `Sign in` document title, and no product name or
   access details. Sign in and open the shell.
2. Resize the window; the terminal refits and the page stays usable. Toggle
   **Keys** on and off; confirm the terminal fills the area with no blank gap
   when hidden and no clipping when shown. Confirm the key bar has no tmux
   button. Confirm **Voice** appears in the top-left cluster after the
   status/brand group when the speech client loads.
3. Paste into the shell and copy a selection with **Copy**; confirm the status
   message, that the selection survives the top-bar click, and that Shift-drag
   (Option-drag on macOS) selects inside OpenCode. In OpenCode, drag across a
   line and release; confirm the TUI copy toast and paste the exact selected
   text (including UTF-8) elsewhere. Scroll a plain
   shell with the wheel: older output appears, typing returns to the prompt, and
   no `q` is needed.
4. Open **Tabs**, switch windows, create one with **+**, and confirm the active
   tab and terminal focus; test `Escape` and an outside click close it.
5. Start `opencode` in a tab and confirm it runs normally.
6. Toggle **Buffer**, type several lines, and verify the caret: `Ctrl-A`/`Ctrl-E`/`Ctrl-B`/`Ctrl-F`, Home/End, `Ctrl-K`/`Ctrl-U`/`Ctrl-W` cut, `Ctrl-Y` yanks, and Backspace/Delete edit at the caret. Tap **Clear** (the first key-bar button) and confirm the box empties, the counter returns to `0/8000`, Buffer stays on, and subsequent text still sends. Paste a multi-line block and confirm it inserts at the caret as spaces and does not execute. Send with the arrow and with Enter; each send clears the box, stays in Buffer mode, and reaches the shell once. In OpenCode, confirm Enter submits the composer rather than inserting a newline. A second empty Enter sends a bare newline. Type another line, toggle Buffer off, and confirm that text is sent once. In a plain shell, type a line and tap **Clear**; confirm `^A ^K` clears the line without executing it.
7. Toggle **Voice** from the top-left cluster: grant microphone access, dictate
   into the shell and the OpenCode composer, hear assistant prose sentence by
   sentence, confirm tool and reasoning output is silent, and toggle off to
   stop. Confirm the browser sent Opus to `/speech/recognition` and
   `/speech/synthesis`; no browser speech service or on-device TTS voice is
   involved. Then:
   - In DevTools, confirm `POST /api/speech/capability` returns the configured
     `stt`/`interrupt`/`tts` blocks with `Cache-Control: no-store` and no auth or
     management token. Confirm `/speech/client/v1/speech-client.js` and
     `capture-worklet.js` load with a JavaScript MIME type and revalidated cache
     headers (`Cache-Control: public, no-cache` plus an `ETag`). The bootstrap
     URL carries the deployment asset version (`?v=`), and the worklet inherits
     it.
   - During reading, say a configured phrase (`stop` or `cancel` by default).
     Playback must stop, queued sentences must not resume, and dictation must
     return.
   - With speakers, confirm the app's own TTS does not interrupt itself. If
     echo cancellation is unavailable, confirm the AEC notice, that reading
     continues, and that interruption is off (half-duplex dictation).
   - If a browser without the required WebCodecs Opus support is available,
     confirm the affected feature disables with a notice and starts no PCM16 or
     browser-speech fallback. With neither Opus feature available, Voice turns
     off and the notice says speech is unavailable.
8. With Voice on, dictate `first sentence period` with Buffer on and off;
   confirm the mark is inserted, `a period of time` is unchanged, and ordinary
   text is not submitted. Repeat with `comma`, `question mark`, and
   `exclamation point`. Pause before saying `period`; confirm the mark is
   appended as ordinary text (`hello . `) rather than joined to the last word.
   Dictate `list files enter` in both modes and confirm the command word is
   removed and exactly one Enter is sent; with Buffer off the text is sent
   immediately, and with Buffer on it is appended and the whole box is sent.
   Confirm `return` is ordinary text. Say a dedicated `clear` segment in both
   modes and confirm the same clearing behavior as the **Clear** button; say
   `clear the screen`, `please clear`, and `clear send` and confirm they do
   not clear (the last submits the text `clear`). Also dictate a segment that
   does not fit the Buffer cap and confirm the whole segment is refused with
   the box unchanged; a bare `enter` still sends the box.
9. With Voice on and `opencode` active at the workspace root, dictate
   `design change skill` with Buffer off; confirm the composer receives
   `design-change skill ` and no Enter. Repeat with Buffer on (not submitted),
   dictate `design change skill enter`, and confirm one Enter. Then dictate
   `please use the review council skill to audit
   this`; confirm both IDs are hyphenated. Confirm `unknown skill` and
   `design change skills` are unchanged, and that the same phrase in a shell
   tab is unchanged. In DevTools, block `/api/skills`, reload while OpenCode is
   active, and confirm dictation still works with no normalization; then unblock
   and reload, confirm normalization works, block the refresh without reloading,
   and confirm the last successful catalog is still used.
10. With Voice on and OpenCode active at the workspace root, trigger a TUI form
    prompt and a permission prompt. Confirm TTS reads the form title, field
    descriptions, options, and custom free-text option once, after assistant
    text, and reads the permission action, resources, and choices. With Buffer
    off, dictate while the form is open and confirm it dismisses and the
    transcript appears in the composer; submit it with keys or a spoken
    `enter`/`send`/`submit`. While the permission prompt is open, dictate and
    confirm no keys or text are sent and a status notice explains to choose
    with keys; approve or reject with keys and confirm dictation resumes. With
    Buffer on, confirm prompt dictation stays in the Buffer. Switch the viewed
    root session and confirm stale prompt routing clears; a prompt opened
    before Voice/stream connects is not tracked by design.
11. With Voice on, open a second tab and take over the terminal. Confirm the
    first tab shows the takeover overlay, pauses voice, and does not reconnect
    its voice stream; click **Take over** in the first tab and confirm voice
    resumes without a reconnect loop.

In **Chrome on Android** (not only desktop emulation), verify:

1. Open the public URL signed out and confirm the login page has no visible
   heading/title or product/workspace wording and a neutral document title.
   Sign in and open the shell.
2. Open **Tabs** with the keyboard hidden and shown; switch windows, create one
   with **+**, and confirm the popup scrolls sideways rather than wrapping and
   that the terminal accepts input afterward.
3. Key bar: Clear is the first key; Ctrl/Alt are sticky and appear further
   down the row; Esc, Tab, arrows, PgUp/PgDn, paste, and copy work; there is no
   tmux button. Tap Clear in a shell and in Buffer mode and confirm each clears
   the current input line. With the keyboard hidden, tap Esc, Tab, an arrow,
   Clear, Ctrl/Alt, a font key, and Paste (when the clipboard API succeeds):
   the keyboard stays hidden and the action takes effect. With the keyboard
   shown, those taps keep it open; **⌨** toggles focus and the keyboard.
   Confirm **Voice** is in the fixed top-left cluster after the status dot,
   separated from the scrolling action buttons. Toggle **Keys** on and off and
   confirm the terminal refits with no gap when hidden and no overlap when
   shown.
4. Rotate portrait/landscape with the keyboard open; the terminal refits and
   the page does not scroll away.
5. Drag inside the TUI to scroll it; the page stays fixed. In a plain shell,
   drag down to see older output and type to return to the prompt; confirm the
   extra bottom clearance does not appear in the TUI. PgUp/PgDn works.
6. Type with Gboard or SwiftKey, including a suggestion tap and fast typing;
   text is not duplicated or replayed after a reconnect.
7. Toggle **Buffer**, type several lines, and verify the caret with Gboard and,
   if available, a hardware keyboard (`Ctrl-A/E/B/F`, `Ctrl-K/U/W`, `Ctrl-Y`,
   Backspace/Delete). The key-bar arrows and Home/End are explicit terminal
   keys, not caret movement. Use the key-bar Paste button with a multi-line
   clipboard and confirm it inserts at the caret as spaces without executing.
   Send with the arrow button or Enter; each send clears the box and Buffer
   stays on. In OpenCode, confirm Enter submits the composer rather than
   inserting a newline. Type another line, toggle off, and confirm it is sent
   once. Dictate with Buffer on across pauses and confirm the segments
   accumulate and are not submitted. Lower the cap in a local build (or paste an
   at-cap string) and confirm the counter, status, truncation, and
   responsiveness; confirm a dictated segment that does not fit is refused
   whole. Restore the constant.
8. Toggle **Voice**: grant microphone access, dictate into the shell and the
   OpenCode composer, hear assistant prose sentence by sentence, confirm tool
   and reasoning output is silent, toggle off to stop, and background/foreground
   the browser without duplicate or stale speech. Confirm the microphone stops
   while hidden and speech resumes from a fresh capability mint on return.
9. With Voice and Buffer on, dictate across pauses and end segments with
   `period` and `comma`; confirm the marks are inserted, `a period of time` is
   unchanged, the next segment is separated correctly, and Buffer stays on.
   Repeat with Buffer off and confirm ordinary segments get one trailing space
   and no Enter. Dictate `list files send` and confirm the text is submitted
   once with one Enter. Say a standalone `clear` segment in both modes and
   confirm it clears the buffer or shell line respectively.
10. With `opencode` active, dictate `design change skill` with Buffer on and
    off; confirm `design-change skill` and that the same phrase in a shell tab
    is unchanged.
11. Switch to a CJK IME (Chinese, Japanese, or Korean), compose a word, choose a
    candidate, and replace it; only the delta reaches the shell.
12. Lock/unlock the phone or switch apps; the watchdog reconnects and no stale
    input is replayed.

---

## Troubleshooting

| Symptom | Check |
|---|---|
| `Base image ... not found` | Run `./setup.sh` or `agent-dev-env/scripts/bootstrap.sh` first. |
| Auth build cannot find `web-deploy-go-base` | Keep `REMOTE_DEV_IMAGE_REGISTRY` equal to the `IMAGE_REGISTRY` used by `setup.sh`, and rebuild the base images there. |
| `PostgreSQL did not become healthy` | Inspect `./remote-dev.sh logs postgres`; confirm `REMOTE_DEV_POSTGRES_DATA_DIR` is a dedicated directory, the generated PostgreSQL passwords are present in `.env.remote-dev`, and no previous cluster on another port conflicts. |
| `REMOTE_DEV_DOMAIN is required` or invalid-domain error | Set a lowercase bare fully-qualified hostname in `.env.remote-dev` (no scheme, port, path, wildcard, or single label); a fresh `init` creates the environment then exits this way until the domain is set. |
| PostgreSQL role password fingerprint refusal | The data dir was initialized with different passwords or path. Stop the stack, restore the previous password values in `.env.remote-dev`, or delete the dedicated data directory (auth/speech data reset) and rerun `./remote-dev.sh init`; the script prints the exact instructions. |
| `.opencode-state` is not writable / sessions fail to save | The bind mount must be owned/writable by UID 1000 (`developer`); check `stat -c %u .opencode-state`, run `sudo chown -R 1000:1000 .opencode-state` (or recreate it as the matching user), and recreate the container if needed. Never delete `.opencode-state` to recover: it is the session database. |
| `Auth signing key provisioning failed` | Inspect the `auth-keys` output; confirm `REMOTE_DEV_AUTH_KEY_DIR` is mode `0700` and writable by UID 1000, and that PostgreSQL is healthy before rerunning `up`. |
| `Base image` rebuilt but stack unchanged | `./remote-dev.sh up` rebuilds the derived image. |
| Login says "temporarily unavailable" | `./remote-dev.sh logs auth`; confirm auth is healthy. |
| Login works, terminal says unavailable | `./remote-dev.sh logs remote-dev`; confirm `tmux` is in the image and the workspace mount exists. |
| `up` fails with a service not healthy, or a service exits right after start | `./remote-dev.sh status` lists stopped containers (`compose ps --all`), so an `exited` or `created` service is visible instead of hidden. Inspect it with `./remote-dev.sh logs <service>`. Missing or invalid consumer config (username, password, tokens, protocol) fails in that consumer rather than in the lifecycle script; fix `.env.remote-dev` and rerun `up`. |
| Tunnel hostname returns 502 | `./remote-dev.sh logs caddy tunnel`; confirm the dashboard service is `http://caddy:80`. |
| Tunnel URL returns 530/524 or intermittently times out while the stack is healthy | Cloudflare reached the edge but could not complete the request through the tunnel; the app logs stay silent because the request never arrives. Confirm the app locally (`./remote-dev.sh shell`, then `curl -m 5 -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8080/login`) and Caddy→app (`docker exec <caddy> wget -qO- -T 5 http://remote-dev:8080/login`). Restart the tunnel container (`docker restart <tunnel>`). If you opted into `REMOTE_DEV_TUNNEL_PROTOCOL=quic`, a wedged QUIC connection can cause this; remove the override and recreate the tunnel. On the default HTTP/2 path, check the tunnel and edge configuration instead. |
| Cannot write the workspace | The container runs as UID 1000. Check `stat -c %u .` and make the bind mount writable by that UID. |
| Account says banned or soft-deleted | The seed refuses to launder a deliberate ban or deletion. Resolve it in auth deliberately. |
| Terminal says "scroll copy mode could not be cancelled" | The app-owned scroll copy mode outlived its cancel budget. Typing retries the cancel; if the retry also fails the socket closes with `4006`. Reconnect to resume input. A manual tmux copy mode is user-owned; leave it with `q` or `Escape`. |
| `up` says `auth has N accounts` | More than one non-deleted account exists and the configured name is absent. The error lists them; remove the extra deliberately with [Extra accounts](#extra-accounts), then rerun `up`. |
| `remote-dev.sh` refuses to run | It is host-only; unset `REMOTE_CONTAINERS`/`CODESPACES`. |
| Playwright browsers are missing | The entrypoint sets `REMOTE_DEV_NO_PLAYWRIGHT=1` to avoid re-downloading on every recreate. Run `npx playwright install chromium` inside the shell when needed. |
| OpenCode repeatedly says "Restarting service…" | Another container is sharing `~/.local/state/opencode` (the managed-service registration in `service.json`). Keep runtime state per-container; only `.opencode-state` data may be shared. |
| A session from the other container is missing | Confirm both containers mount the same `.opencode-state` and use `/workspaces/<project-directory-name>`; compare `opencode debug paths db` and `opencode session list` in each. |
| `remote-dev` exits with "persistent OpenCode state is not mounted" | The `.opencode-state` bind mount is missing or does not resolve to the workspace source. Recreate the container with `./remote-dev.sh up`; do not run it with ephemeral state. |
| Sessions disappeared after a cleanup or rebuild | Check that the host `.opencode-state/opencode.db` still exists. Never delete `.opencode-state` or `~/.local/share/opencode` as cleanup; they are the same bind-mounted database. The local devcontainer's `configure.sh` fails instead of silently running with ephemeral state. Rebuild the container with the current configuration when the mount is missing. |
| All local sessions are missing after a devcontainer rebuild | The session database was deleted or the container started without the `.opencode-state` bind mounts. `configure.sh` fails instead of silently using the container layer. Never run `rm -rf .opencode-state` or clean it as a test fixture; use `/tmp/opencode/` for disposable state. |
| `opencode session list` is empty | Sessions are project-scoped. Run it from `/workspaces/<project-directory-name>`; `./remote-dev.sh shell` starts there. |
| Phone drag scrolls the page, not the TUI | The touch-to-wheel bridge is in `static/mobile.js`; reload once so the page gets the current content-hashed asset URLs, and confirm `#terminal` has `touch-action: none`. In a shell the drag uses the server-side tmux scroll path; in the TUI it uses the touch-to-wheel bridge. Use the key bar PgUp/PgDn as a fallback. |
| Scrolling still runs old code after a rebuild | Static assets whose URL carries the current `?v=` are cached for a year; unversioned or stale-version requests revalidate. The app owns the header and sends `no-store` for a missing asset, so a transient 404 is not pinned. The HTML is `no-store`, so one reload picks up the new URLs. |
| Android types text twice or re-inserts text after a reconnect | xterm.js keeps a hidden textarea for IME input. A pasted value or a long-press selection (its `contextmenu` path) can stay there and be committed later. The app cancels the default paste insertion, suppresses touch `contextmenu`, and clears the textarea on socket open/close; touch long-press selection and the Copy key are disabled. Reload once after upgrading. |
| Tapping a Gboard/SwiftKey suggestion or typing fast reprints the current line | xterm.js 6.0.0 assumes its hidden textarea is append-only, so an IME word replacement re-sends the whole line. `app.js` mirrors keyCode 229 edits and sends only the difference. Rebuild the remote-dev image and reload once; the fixed asset is content-hashed. |
| Mobile typing feels laggy but desktop is fine | This is client-side: the DOM renderer, full-screen OpenCode redraws, IME event work, keyboard/resize churn, and mobile RTT. The server logs show no `write_error`; output flow control applies backpressure rather than disconnecting. Mobile disables cursor blink and lowers scrollback. The DOM renderer was kept after real-device testing; WebGL is deliberately not shipped. If lag returns, profile the client renderer and redraw volume before changing the server. |
| Voice toggle is missing or does nothing | The shared client asset failed to load. Confirm `/speech/client/v1/speech-client.js` returns `200` with a JavaScript MIME type through Caddy, `./remote-dev.sh status` shows `speech` healthy, and the page CSP still allows same-origin scripts. The toggle stays hidden rather than falling back to browser speech. |
| Voice says "Speech could not start" after a rebuild | The shared client is served by the speech service, not the remote-dev binary. It revalidates with an `ETag`, and remote-dev loads it with the current `?v=`. If a browser or proxy serves a stale cached copy, confirm the script URL and response headers; a private window or clearing site data removes the cached entry. |
| Voice says speech is unavailable | The browser lacks the WebCodecs Opus support the enabled features need. Check `AudioEncoder.isConfigSupported` and `AudioDecoder.isConfigSupported` in DevTools. There is no PCM16 or browser-speech fallback by design; use Chrome on desktop or Android. |
| Dictation is unavailable but reading works | Check the microphone permission, the `speech_stt`/`speech_interrupt` capability response, and the configured interrupt profile. A `POST /api/speech/capability` `503` means the BFF could not mint; check auth and `./remote-dev.sh logs remote-dev`. A profile that is missing or disabled fails the seed, not the browser. Remote-dev does not mint `speech_phrases`; phrase detection profiles are request-scoped and adopted by consumers that support them. |
| Reading replies fails or stops after a few words | Check `POST /api/speech/capability` includes `tts`, then `./remote-dev.sh logs speech` and the browser Network panel for `/speech/synthesis`. Load with `?voice-debug=1` (or `localStorage.setItem('rd-voice-debug','1')`) for error codes and lengths; text is never logged. A malformed/truncated synthesis stream fails closed and clears the remaining sentences. |
| Interruption does not work, or TTS interrupts itself | With speakers, AEC must be available; otherwise the app disables interruption with an `aec_unavailable` notice and dictation is half-duplex. Confirm the capability profile is `interrupt` and the microphone still reports `echoCancellation: true`. A headset isolates output and is the expected fallback. |
| Terminal or voice reconnects every ~10 seconds, but the stack is healthy | A client-side Cloudflare WARP proxy can close idle connections after roughly 10 seconds. Check for `Cf-Warp-Tag-Id` in the Caddy request headers and run `warp-cli status` on the client. Exclude this hostname from WARP, switch WARP out of proxy mode, or use a client without WARP. The server sends terminal and SSE heartbeats every 5 seconds so idle connections survive short proxy timers. |
| Voice stops when the phone screen locks or Chrome is backgrounded | This is intentional: the page stops capture and playback while hidden and starts a fresh capability/session when visible. If it does not resume on return, reload once so the current content-hashed voice asset loads. Chrome may refuse the microphone without a user gesture. |
| A spoken `period` or `comma` is sent literally, or a word is replaced | Spoken punctuation is English-only and matches only the final word or phrase of a finalized segment. Check the recognition language; `a period of time` is intentionally unchanged. A sentence-final `period` is the known false positive: edit the buffer or say `full stop` when the word is literal. |
| A spoken skill name is not hyphenated | Normalization runs only while the active pane is the OpenCode TUI (foreground command `opencode`, alternate screen), uses the exact IDs registered for the workspace, and needs the skill-catalog request to have succeeded. The catalog depends on the TUI's local OpenCode service, just like TTS, so confirm OpenCode is running and its service is discoverable. Launch `opencode` directly (a wrapper that reports `node`/`bun` is not detected), wait one 3-second pane poll after launch, and launch at the workspace root; a TUI started in a subdirectory may register a different skill set. Unknown names, plural `skills`, and `skill's`/`skill-set` are unchanged by design. After a failed tab action, re-select the tab or reconnect to re-arm normalization. |
| Skill normalization still uses an old catalog after adding a skill | The catalog refreshes when OpenCode becomes active and when the page becomes visible; a failed refresh keeps the last successful list. Reload the page or switch away and back to the OpenCode pane to force a refresh. |
| Dictation does not behave as expected while an OpenCode prompt is open | Prompt routing uses live OpenCode prompt events and applies only while Buffer is off and the active pane is the OpenCode TUI. A form dismisses with `Escape` and sends the transcript to the composer after the close event; a permission prompt holds dictation with a status notice so `Enter` or `Escape` cannot approve or reject it automatically. A prompt opened before Voice or the event stream connected is not tracked by design; dismiss or answer it with keys, or switch the viewed session and retry. |
| Voice ignores OpenCode prompt speech or routing after a rebuild | An already-open page can reconnect its terminal and voice streams without reloading its scripts. Reload the page once so the content-hashed generic/OpenCode voice, terminal, and logic assets load, then retry with Voice on. |
| Buffer stops accepting text | The counter is at `8000/8000` and the status says the buffer is full. Press Enter or the arrow to send and clear it, or Backspace to free room. A dictated segment that does not fit is refused as a whole; for a submit segment the status says the submit was not applied. The box is unchanged, so re-dictate after clearing. |
| A dictated sentence submits unexpectedly | `enter`, `send`, and `submit` are trailing submit commands in both Buffer modes; a sentence ending in one of those words submits. Rephrase it, or use the Buffer to review before sending. |

---

## Files

| Path | Purpose |
|---|---|
| `cmd/remote-dev/` | `serve`, `seed`, `healthcheck`. |
| `internal/config/` | Env parsing, domain/session validation. |
| `internal/identity/` | Auth client, cookies, CSRF, single-account check, seed reconciliation, speech purpose registration and capability minting. |
| `internal/terminal/` | Fixed tmux session and tab controls, local PTY, resize, session reset. |
| `internal/opencode/` | Loopback OpenCode client: TTS event relay and the exact skill catalog. |
| `internal/web/` | Routes, WebSocket bridge, speech capability BFF, templates, voice assets, vendored xterm.js. |
| `docs/` | Component design records: [architecture](docs/architecture.md), [voice dictation internals](docs/voice-dictation.md), and [skill-name normalization internals](docs/skill-name-normalization.md). |
| `../../web-deploy-env/services/speech-server/clientassets/` | Shared Opus browser client and AudioWorklet, owned and served by the speech service. |
| `Dockerfile` | Go build stage from `web-deploy-go-build:latest` (`GO_BUILD_IMAGE`) + runtime stage from the agent image. |
| `caddy/edge-policy.caddy` | Checked byte-equal local copy of the shared web-deploy-env edge-policy snippet. |
| `entrypoint.sh` | Workspace configuration for `serve`, then exec. |
| `docker-compose.yml` | PostgreSQL, auth, speech, Caddy, tunnel, remote-dev, one-shot key provisioning and seed profiles, networks, hardening, healthchecks. |
| `Caddyfile` | Site, WebSocket/speech proxy, streaming flush, headers, client-IP contract. |
| `../scripts/remote-dev.sh` | Host lifecycle script (linked to the parent root). |

The browser client in `internal/web/static/` is a single terminal screen, not a
general SPA: it is embedded, CSP-restricted, and split into focused modules, and
`go.md` §6 permits a browser terminal as an exception to the size
guidance. If it grows routing or a reusable component library, migrate it to a
TypeScript project instead of extending the exception.
