# Base Dev Container

This directory contains the reference implementation of the base development environment used by the `agent-dev-env` toolkit.

These files define the shared runtime that is bootstrapped into projects consuming `agent-dev-env`.

## Files

| File                | Purpose                                                                                                       |
| ------------------- | ------------------------------------------------------------------------------------------------------------- |
| `devcontainer.json` | Defines the VS Code Dev Container configuration and runtime settings.                                         |
| `Dockerfile`        | Builds the container image with the OpenCode CLI, ShellCheck, Chrome (for the Playwright MCP), and supporting dependencies. |
| `configure.sh`      | Configures OpenCode inside the container after creation or content updates.                                   |
| `opencode.json`     | OpenCode configuration: provider endpoints (no default model), MCP servers, permissions, and instruction sources. The Playwright MCP runs headless with `--no-sandbox`, since containers cannot create the namespaces Chrome's sandbox needs. |

---

## Configuration

The build process for this dev container is configurable using environment variables.
[`Dockerfile`](Dockerfile) owns the build arguments, their defaults, and the image
resolution logic. The default base image is provided by the companion `web-deploy-env`
deployment toolkit; it is a default, not a hard dependency, and you may point
`AGENT_DEV_BASE_IMAGE` at any Debian-based image under your registry prefix that carries
the toolchains you need. The shared lineage is owned by
`web-deploy-env/docker/Dockerfile.ts-base` (Node runtime),
`web-deploy-env/docker/Dockerfile.ts-build` (Node build dependencies),
`web-deploy-env/docker/Dockerfile.go-base` (Debian runtime),
`web-deploy-env/docker/Dockerfile.go-build` (Go toolchain/build dependencies),
and `web-deploy-env/docker/Dockerfile.dev-base` (development tooling);
this Dockerfile declares no Node or Go version literal and inherits
`web-deploy-dev-base`. The inherited Docker CLI and Compose plugin support
config-only checks; the container has no Docker daemon or host socket.

This devcontainer is development-only. Agentic/editor tooling, Chrome, and Playwright are
layered here and never flow into deployment images; deployment stacks do not include
`agent-dev-env`.

### How to Override

Export the build arguments in your shell before launching the dev container; see
[`Dockerfile`](Dockerfile) for the current argument names and defaults.

```bash
# Example: Using a custom registry for your base images
export IMAGE_REGISTRY=ghcr.io/my-custom-org
# Rebuild the container in VS Code after setting these
```

The devcontainer build resolves `${localEnv:...}` from the host process environment. A value in `.env` configures the toolkit's `bootstrap.sh`, but it is **not** visible to the devcontainer build; export the same value in the shell (or set it in your shell profile) to keep both paths consistent.

### Persistent OpenCode state

OpenCode splits its state across two XDG directories:

| Path | Contents |
| --- | --- |
| `~/.local/share/opencode` | Sessions, snapshots, tool output (SQLite database plus supporting directories) |
| `~/.local/state/opencode` | Prompt history, TUI state, locks, PTY service files |

The devcontainer bind-mounts `${localWorkspaceFolder}/.opencode-state` onto the data directory and `${localWorkspaceFolder}/.opencode-state/state` onto the state directory, both created by `initializeCommand`, so sessions, history, and terminal state survive container teardown and can be resumed after a rebuild.

Only the data directory may be shared with another container. Sessions live in the SQLite database there, so a session started in the `remote-dev` container appears in this container's `/sessions` list (aliases `/resume` and `/continue`) and can be continued, and the reverse. Both containers must expose the project at the same path, `/workspaces/<project-directory-name>`. The runtime state directory must stay per-container: sharing `service.json` makes each TUI conclude its server was replaced and restart in a loop.

- The data directory is gitignored and excluded from Docker build contexts. It contains conversation history and may contain sensitive output: never commit or share it.
- Keep it on a local filesystem; SQLite WAL mode does not work reliably on network filesystems.
- OpenCode configuration (`~/.config/opencode`) is intentionally not persisted: `configure.sh` owns it and regenerates it from the toolkit defaults.
- The image pre-creates both XDG parents and owns them as `developer`, so a missing mount never leaves root-owned directories behind.
- `configure.sh` verifies that the data directory is the workspace bind mount and, in the local devcontainer, that the runtime state directory is too. It also compares the running `node --version` with `web-deploy-env/docker/Dockerfile.ts-base` and fails on a mismatch. The local devcontainer fails hard if a mount is missing or the runtime differs: continuing would silently write sessions to the container layer or run the wrong runtime. The remote-dev entrypoint runs the data-mount and Node-runtime checks before configuration and refuses to start if either fails; only the data mount is checked there because its runtime state is deliberately per-container.
- When `configure.sh` reports a missing mount, rebuild the container with the current configuration; sessions written to the container layer before that rebuild are not carried over.

### Scratch directory

The image creates `/tmp/opencode` with mode `0700`, owned by `developer`. Tooling and the agent use it for temporary files that should not live in the workspace; it is container-local and discarded on rebuild. See `rules/agent-artifacts.md` for the full policy on session state, scratch, and working documents.

### Permission policy

[`opencode.json`](opencode.json) owns the shell permission rules. They are an accident
guard, not a security boundary: shell matching is literal glob text, so flag reordering or
alternate binaries can bypass a rule, and the container itself is unprivileged with no
Docker socket. Saved "Allow always" approvals from the client remain project-scoped and
cannot override a deny.

---

## Responsibilities

The base dev container is responsible for providing the shared runtime used by every project, including:

* a reproducible development container
* the OpenCode CLI
* the Go toolchain, editor/agent Go tools, PostgreSQL 17 server/client tools,
  and pinned Helm/`yq`/Docker CLI + Compose plugin inherited from the shared
  development base, available in login and non-login shells
* ShellCheck for static analysis of shell scripts
* Google Chrome (stable) for the Playwright MCP
* Playwright Chromium installed from each project's local Playwright CLI when
  dependencies are present (`configure.sh`); project wrappers may manage their own cache
* connectivity to a locally running Ollama instance (models are user-supplied; none are bundled)
* shared MCP server configuration
* the default OpenCode runtime configuration

The base container does not select a default model or download local models. Remote models are chosen in the OpenCode CLI; local Ollama models are opt-in and documented in the toolkit README.

Agent behavior is defined elsewhere in the `agent-dev-env` toolkit through the `rules/`, `skills/`, and `AGENTS.md` resources, which are linked into the consuming project during the bootstrap process.

Keeping the runtime separate from the agent's behavior allows the development environment and the agent toolkit to evolve independently.

---

## Customization

Changes made in this directory affect the runtime for every project using this toolkit.

Typical changes include:

* updating the base container image
* adding common development tools
* configuring shared MCP servers
* updating the default OpenCode configuration

Changes to coding standards, workflows, or agent behavior should instead be made in the toolkit's `rules/`, `skills/`, or `AGENTS.md` resources.
