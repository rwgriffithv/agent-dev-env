# Base Dev Container

This directory contains the reference implementation of the base development environment used by the `agent-dev-env` toolkit.

These files define the shared runtime that is bootstrapped into projects consuming `agent-dev-env`.

## Files

| File                | Purpose                                                                                                       |
| ------------------- | ------------------------------------------------------------------------------------------------------------- |
| `devcontainer.json` | Defines the VS Code Dev Container configuration and runtime settings.                                         |
| `Dockerfile`        | Builds the container image with the OpenCode CLI, ShellCheck, Chrome (for the Playwright MCP), and supporting dependencies. |
| `configure.sh`      | Configures OpenCode inside the container after creation or content updates.                                   |
| `opencode.json`     | OpenCode configuration: provider endpoints (no default model), MCP servers, permissions, and instruction sources. |
| `playwright-mcp.json` | Playwright MCP browser settings: Chrome with its sandbox disabled, since containers cannot create the required namespaces. |

---

## Configuration

The build process for this dev container is configurable using environment variables. These variables allow you to point the build process to custom registries or alternative base images while maintaining sensible defaults.

| Variable | Description | Default |
| --- | --- | --- |
| `IMAGE_REGISTRY` | The registry or organization prefix used for pulling base images. | `local` |
| `AGENT_DEV_BASE_IMAGE` | The registry-relative image name to use as the build foundation. | `web-deploy-dev-base:latest` |

The default base image is provided by the companion `web-deploy-env` deployment toolkit. The name is resolved against `IMAGE_REGISTRY`, so `IMAGE_REGISTRY` is the single prefix for every base image. That is a default, not a hard dependency: you may replace it with any Debian-based image that already carries the toolchains you need by publishing it under your registry prefix.

This devcontainer is development-only. Agentic/editor tooling, Chrome, and Playwright are layered here and never flow into deployment images; deployment stacks do not include `agent-dev-env`.

### How to Override

To customize these values, **export them in your shell** before launching the dev container:

```bash
# Example: Using a custom registry for your base images
export IMAGE_REGISTRY=ghcr.io/my-custom-org
# Rebuild the container in VS Code after setting these
```

The devcontainer build resolves `${localEnv:...}` from the host process environment. A value in `.env` configures the toolkit's `bootstrap.sh`, but it is **not** visible to the devcontainer build; export the same value in the shell (or set it in your shell profile) to keep both paths consistent.

### Resolution Logic

The build process resolves the base image using a chained fallback mechanism:

1. It first checks for an explicit `AGENT_DEV_BASE_IMAGE`.
2. If unset or empty, it defaults to `web-deploy-dev-base:latest`.
3. `IMAGE_REGISTRY` is always prefixed; if it is also missing, it defaults to `local`.

This allows for seamless local development while providing the flexibility to switch between custom base images without modifying the `Dockerfile`.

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
- `configure.sh` verifies that the data directory is the workspace bind mount and, in the local devcontainer, that the runtime state directory is too. It also compares the running `node --version` with `web-deploy-env/Dockerfile.ts-base` and fails on a mismatch. The local devcontainer fails hard if a mount is missing or the runtime differs: continuing would silently write sessions to the container layer or run the wrong runtime. The remote-dev entrypoint runs the data-mount and Node-runtime checks before configuration and refuses to start if either fails; only the data mount is checked there because its runtime state is deliberately per-container.
- A container created before these mounts existed has ephemeral state. Rebuild once to adopt the mounts; sessions created in the old container cannot be recovered by the rebuild, but the old stopped container's data directory can be copied out with `docker cp` before it is removed.

### Scratch directory

The image creates `/tmp/opencode` with mode `0700`, owned by `developer`. Tooling and the agent use it for temporary files that should not live in the workspace; it is container-local and discarded on rebuild. See `rules/agent-artifacts.md` for the full policy on session state, scratch, and working documents.

### Permission policy

`opencode.json` allows shell commands by default and layers a short blacklist on top, so routine work runs without prompts:

- **Denied:** `sudo`, `su`, `mkfs*`, `dd`, `mount`, `umount`, `shutdown`, `reboot`, `rm -rf` against `.opencode-state` or `~/.local/share/opencode`, `rm -f` against `opencode.db*`, `git push --force*`, `git push -f`, and edits under `.git/`.
- **Ask:** `git push`, `ssh`, and `scp`, which affect remotes or other hosts.

This is an accident guard, not a security boundary. Shell matching is literal glob text, so flag reordering or alternate binaries can bypass a rule; the container itself is unprivileged with no Docker socket. Saved "Allow always" approvals from the client remain project-scoped and cannot override a deny.

---

## Responsibilities

The base dev container is responsible for providing the shared runtime used by every project, including:

* a reproducible development container
* the OpenCode CLI
* the Go toolchain and editor/agent Go tools inherited from the shared
  development base, available in login and non-login shells
* ShellCheck for static analysis of shell scripts
* Google Chrome (stable) for the Playwright MCP
* Playwright browser sync from each project's `@playwright/test` (run by `configure.sh`)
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
