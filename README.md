# Agent Development Environment

A version-controlled **agentic development toolkit** designed to be included as a **Git submodule** in software projects.

Rather than duplicating prompts, agent configuration, development containers, and workflows across repositories, `agent-dev-env` provides a shared foundation that multiple projects can consume while maintaining their own application code and project-specific guidance.

The result is a consistent AI-assisted development environment that can evolve independently of the applications that use it.

## Used in Practice

This is a general-purpose toolkit, not a component of any single application.
The reference project [web-starter-app](https://github.com/rwgriffithv/web-starter-app)
is the demo use case and the place where the complete parent-project flows
(setup, devcontainer, deployment, and the optional remote dev shell) are
validated end to end, including its CI workflows. Other repositories consume
the same submodule independently; use `web-starter-app` for a full example, not
as the only supported context.

---

# Architecture

A project using `agent-dev-env` typically looks like this:

```text
parent-project/
│
├── client/
├── package.json
├── AGENTS.md                 # Project-specific agent guidance
├── rules/                    # Project-specific rules
│
├── agent-dev-env/            # Git submodule
│   ├── .devcontainer/
│   ├── remote-dev/
│   ├── rules/
│   ├── scripts/
│   └── skills/
│
├── .devcontainer/            # Bootstrapped runtime
└── .opencode/
    └── skills -> agent-dev-env/skills
```

The parent repository owns the application.

`agent-dev-env` provides the shared runtime, reusable agent capabilities, and common engineering standards.

---

# What This Repository Provides

The toolkit contains six primary components:

| Component | Purpose |
| --- | --- |
| **Configuration** | Setup the host with dependencies and bootstrap project configs. |
| **Dev Container** | A reproducible development environment for OpenCode and local AI development. |
| **Skills** | Reusable Standard Operating Procedures (SOPs) that teach the agent how to perform engineering tasks. |
| **Rules** | Shared engineering standards and coding conventions applied across projects. |
| **Scripts** | Bootstrap and maintenance utilities for installing and updating the environment. |
| **Remote Dev Shell** | Optional, opt-in browser terminal into a dedicated development container. |

Because these components live in a shared repository, improvements can be rolled out across multiple projects simply by updating the Git submodule.

---

# Repository Structure

```text
agent-dev-env/
├── .devcontainer/      # Shared development environments
├── .github/            # CI workflows
├── remote-dev/         # Optional remote shell stack (Go app + Compose)
├── rules/              # Shared engineering rules
├── scripts/            # Bootstrap and maintenance scripts
├── skills/             # Reusable OpenCode skills
├── AGENTS.md           # Shared agent guidance
└── README.md
```

---

# Host Requirements

| Dependency | Required | Purpose |
|---|---|---|
| **Docker** | Yes | Build and run containers. Setup scripts use it for deployment. |
| **Ollama** | Optional | Local LLM inference. Opt-in via `setup-host.sh --install-ollama`; no models are downloaded. See [Local Ollama Models](#local-ollama-models-optional). |
| **VS Code** | Recommended | Dev Container support. Any Dev Container-compatible editor works. |

---

# Installing into a Project

Add the submodule to your repository:

```bash
git submodule add <repository-url> agent-dev-env
git submodule update --init --recursive

```

### 1. Configuration

Create/update the `.env` file in your project root if your project needs one. `agent-dev-env` requires no environment variables of its own; secrets such as tunnel tokens are injected by the consuming project through `.env` or the host environment. `web-deploy-env/scripts/bootstrap.sh` creates `.env` and the per-service files from the shared `web-deploy-env/deploy/compose/.env*.example` templates when they are absent; agent bootstrap never overwrites them.

`agent-dev-env` scripts source the shared lifecycle libraries from `web-deploy-env/scripts/lib/`, so check out `web-deploy-env` as a sibling submodule. The shared contract is documented in `web-deploy-env/docs/lifecycle-scripts.md` (in that sibling repository).

### 2. Setup and Bootstrap

Setup host dependencies and bootstrap the parent repository in dependency order (run on host, not in devcontainer):

```bash
./web-deploy-env/scripts/setup-host.sh   # Docker/Compose preflight and pinned image cache
./web-deploy-env/scripts/bootstrap.sh    # builds the shared base images (required by devcontainer)
./agent-dev-env/scripts/setup-host.sh    # add --install-ollama for optional local inference
./agent-dev-env/scripts/bootstrap.sh
```

`bootstrap.sh` symlinks devcontainer templates and `remote-dev.sh` by default, so toolkit updates propagate. Pass `--copy` to place project-owned copies of devcontainer templates instead; a copied file is not overwritten by a later run without `--force`. Existing lifecycle script targets are preserved unless `--force` replaces them with a symlink. Shared skills are always symlinked — never copy them. Env files are created from examples, never copied, and `--force` never touches them.

The setup and bootstrap processes are idempotent. Deployment-only hosts do not
run this toolkit: use the parent orchestrator's `--deploy-only` (Compose) or
`--k3s` (K3s fleet) mode so `agent-dev-env` is skipped entirely.
- By default the devcontainer builds on `local/web-deploy-dev-base:latest` from `web-deploy-env` (override the registry-relative name with `AGENT_DEV_BASE_IMAGE`). Deployment does not include `agent-dev-env`. `web-deploy-env` is required: it provides the base images and the shared `scripts/lib/` lifecycle libraries.
- Image and toolchain ownership follows the shared `web-deploy-env` owners: Node is pinned in `web-deploy-env/docker/Dockerfile.ts-base` (with build-only dependencies in `Dockerfile.ts-build`), Go in `web-deploy-env/docker/Dockerfile.go-build`, Debian runtime in `web-deploy-env/docker/Dockerfile.go-base`, and external image refs in `web-deploy-env/deploy/service-catalog.json`; there is no central versions file. `bootstrap.sh` builds the agent image as `agent-dev-env:latest` from `web-deploy-dev-base:latest`; `configure.sh` compares the container's `node --version` with the Node owner Dockerfile and fails on a mismatch, and the remote-dev entrypoint runs the same check before serving the shell. Local images are `:latest` only: after pulling toolkit updates (and after base Dockerfile changes), run `web-deploy-env/scripts/bootstrap.sh --force` then `agent-dev-env/scripts/bootstrap.sh --force`.
- OpenCode session state lives in `~/.local/share/opencode` and is bind-mounted from `.opencode-state/` in the project workspace, so sessions and handoffs survive devcontainer teardown and can be resumed after a rebuild. `configure.sh` verifies the data mount in every container and both XDG mounts in the local devcontainer. The local devcontainer fails hard if a mount is missing; the remote-dev entrypoint runs the data-mount check first and refuses to start if it fails. The remote-dev container keeps its runtime state per-container by design. The directory is gitignored; configuration is regenerated by `configure.sh`. Never delete `.opencode-state/` or the container's data directory as cleanup.
- The OpenCode CLI is pinned via the `OPENCODE_VERSION` build arg and installed from `@opencode/cli` (OpenCode v2) in `.devcontainer/base/Dockerfile`. The agent image is `:latest` only, so bump it intentionally and rerun `bootstrap.sh --force`, then rebuild the devcontainer. OpenCode v2 reads `opencode.json`; the config uses the V2 `providers`, `compaction`, `mcp.servers`, and `permissions` fields.
- MCP server versions are pinned in `.devcontainer/base/opencode.json`; update pins intentionally.
- The devcontainer image includes `shellcheck`. Validate shell scripts with `shellcheck -x` locally; CI runs the same `shellcheck -x` invocation on every script and test - see `rules/scripting.md` §10. Cross-toolkit script tests such as `scripts/tests/remote-dev_test.sh` require the sibling `web-deploy-env` checkout; `agent-dev-env` CI checks out `web-deploy-env` beside this repository and runs the test. `agent-dev-env` CI also covers ShellCheck and the `remote-dev` Go, JavaScript, and browser E2E suites; the parent remote-dev workflow keeps its pinned-submodule ShellCheck, validation regression tests, init, and Compose validation checks.
- The Go toolchain, native build dependencies (C compiler, `pkg-config`, libvips and Opus headers, `ffmpeg`), and PostgreSQL 17 server/client tools come from the `web-deploy-env` development base (`web-deploy-dev-base` inherits `web-deploy-go-build` and copies Node/npm from `web-deploy-ts-build`; the Go owner is `web-deploy-env/docker/Dockerfile.go-build` and the Node owner is `web-deploy-env/docker/Dockerfile.ts-base`). It also includes pinned Helm, `yq`, Docker CLI, and the Compose plugin for config-only Compose/K3s checks, but no Docker daemon or host socket and no deployment/cluster lifecycle tooling. This image adds editor/agent-facing Go tooling (`gopls`, `staticcheck`, `golangci-lint`, `govulncheck`, `delve`, `air`) alongside Node.js. Go is for backend services; the web app stays TypeScript. The development base inherits `/etc/profile.d/go.sh` so login shells (tmux, VS Code terminals) keep the Go paths after Debian `/etc/profile` resets `PATH`; `configure.sh` reports the detected Go toolset in its summary.
- The shared devcontainer is framework-agnostic and tool-neutral: it supplies general runtime and agent/editor tooling only. Project language and framework packages (TypeScript, Vue, linters, formatters, test runners, and browser automation) are application dependencies owned by each project's manifest and lockfile and installed locally with the project's package manager.
- The image installs Google Chrome (for the Playwright MCP). It intentionally ships no Playwright Chromium: during container creation, `configure.sh` installs Chromium from the project's local Playwright CLI when dependencies are already present, so the browser matches the installed Playwright version. Project E2E wrappers may manage their own browser cache; after dependency changes, rerun the project's browser install command or rebuild the container.
- The devcontainer intentionally does **not** mount `/var/run/docker.sock`; host setup/deploy/backup run on the host (the scripts refuse to run inside a container).
- Dev Containers CLI >= 0.92.0 is recommended; older versions print a benign `InvalidDefaultArgInFrom` warning while building their own `updateUID.Dockerfile`.

> **Important:** These scripts run on the **host machine**, not inside a devcontainer.
> They install system packages, optionally install/configure Ollama, and set up project symlinks —
> all operations that belong on the host. If you attempt to run them inside a
> devcontainer, they will abort with a clear error message.
>
> Devcontainer initialization is handled by the `postCreateCommand` defined in
> `.devcontainer/base/devcontainer.json`, which runs `configure.sh` on container start.

---

# Local Ollama Models (Optional)

`agent-dev-env` does not select a default model and does not download local models. Remote models are chosen in the OpenCode CLI; local inference is entirely opt-in.

To use Ollama:

1. Install and configure Ollama on the host (optional):

   ```bash
   ./agent-dev-env/scripts/setup-host.sh --install-ollama
   ```

   On systemd hosts this binds Ollama to the Docker bridge gateway (for example
   `172.17.0.1:11434`), not `0.0.0.0`, so devcontainers can reach it without LAN
   exposure. The local devcontainer already maps `host.docker.internal` to that
   gateway; the script prints the resolved address. It never pulls models.

2. Pull the model you want (example only):

   ```bash
   ollama pull qwen2.5-coder:7b
   ```

3. Register it under `providers.ollama.models` in your project's `opencode.json` (or the generated global config), then select it in the OpenCode model picker:

   ```json
   {
     "providers": {
       "ollama": {
         "models": {
           "qwen2.5-coder:7b": { "name": "Qwen 2.5 Coder 7B" }
         }
       }
     }
   }
   ```

   The shared config already defines the Ollama provider endpoint, so you only add the model you pulled.

See [`skills/local-ollama/SKILL.md`](skills/local-ollama/SKILL.md) for the agent-specific
guardrails. Ollama has no authentication: never expose port `11434` publicly.

---

# Remote Dev Shell (Optional)

`agent-dev-env/remote-dev/` provides an opt-in browser terminal into a
dedicated development container, reachable through a Cloudflare Tunnel. It is
independent of VS Code, never started by `setup.sh`/`deploy.sh`, and uses the
shared auth and speech services under `web-deploy-env/services/`, a local
PostgreSQL cluster provisioned by the shared `web-deploy-env/docker/initdb`
owner, and the shared Caddy and cloudflared components from `web-deploy-env`.

From the parent project root on the Docker host:

```bash
./setup.sh                 # build the base images first
./remote-dev.sh init       # create .env.remote-dev, secrets, and state
$EDITOR .env.remote-dev    # set domain, tunnel token, username, password
./remote-dev.sh validate   # domain/fingerprint + Compose model
./remote-dev.sh up
```

`init` creates the file from `.env.remote-dev.example` with the required
values empty, secrets/states generated, and the DB password fingerprint
recorded; a fresh run exits nonzero with `REMOTE_DEV_DOMAIN is required` until
the domain is set. `init`/`validate`/`up` validate the domain before Compose
interpolation and refuse changed role passwords on an initialized data dir
with explicit reset instructions. `remote-dev` inherits the shared image
lineage (Go build consumes `web-deploy-go-build:latest`, runtime inherits
`agent-dev-env`), keeps a checked byte-equal local copy of the shared Caddy
edge policy (no runtime sibling bind mount), and uses catalog-aligned service
budgets/wait for speech warm-up. The script recommends `rdev.<your-domain>`.
The signed-in account gets a full shell as `developer` in a container that
mounts the live project root; read the security and trust model in
[`remote-dev/README.md`](remote-dev/README.md) before enabling it on a host
that contains production secrets.

---

# Project Customization

Projects are expected to define their own behavior without modifying the shared toolkit.

## Project Rules

Create Markdown files inside:

```text
rules/
```

These contain project-specific standards such as:

* architecture decisions
* coding conventions
* deployment requirements
* testing expectations

OpenCode's instruction sources are defined in [`opencode.json`](.devcontainer/base/opencode.json).
The shared router in [`rules/rules.md`](rules/rules.md) directs the agent to load the
shared rules in `agent-dev-env/rules/` and the project-specific rules in `rules/` that
apply to the task.

## Project Agent Context

Use:

```text
AGENTS.md
```

to describe:

* project purpose
* architecture overview
* preferred workflows
* important implementation notes

This gives the agent repository-specific context without modifying the shared toolkit.

---

# Skills

The `skills/` directory contains reusable capabilities shared across repositories. Skills
are substrate-aware: they may rely on the tooling in `agent-dev-env` and services documented
in `web-deploy-env`, but project-specific conventions belong in the project's `rules/`.

The operator-gated flow in [Operator Workflow](#operator-workflow) applies to the core
lifecycle skills: `design-change`, `review-council`, `implement-change`, and `audit-change`.
Supporting skills are used within a stage or independently. Operator announcements are
owned by [`rules/rules.md`](rules/rules.md#5-operator-announcements); model roles are in
[`rules/meta-engineering.md`](rules/meta-engineering.md) §5.

Supporting skills: [`explore-code`](skills/explore-code/SKILL.md),
[`web-research`](skills/web-research/SKILL.md),
[`diagnose-failure`](skills/diagnose-failure/SKILL.md),
[`verify-ui`](skills/verify-ui/SKILL.md),
[`update-dependencies`](skills/update-dependencies/SKILL.md), and
[`local-ollama`](skills/local-ollama/SKILL.md).

---

# Operator Workflow

This is the operator-facing procedure for the skill lifecycle. Model roles are in
[`rules/meta-engineering.md`](rules/meta-engineering.md) §5; approval recording is in
[`rules/operator-approval.md`](rules/operator-approval.md); working artifact locations are
in [`rules/agent-artifacts.md`](rules/agent-artifacts.md). The agent can carry
work between stages in a session, but it must stop at every gate. There is no fully
automated design-to-audit pipeline. After `implement-change`, the agent continues directly
into `audit-change` unless an approval item is pending; it does not wait for a separate
prompt to start the audit. During implementation and audit the agent creates local
incremental commits unless the operator opts out, and never pushes; the lifecycle ends with
the operator pushing after all audits are complete and approved.

## Full Flow

The full flow is the default. The sequence is
[`design-change`](skills/design-change/SKILL.md),
[`review-council`](skills/review-council/SKILL.md) for complex changes, operator approval,
[`implement-change`](skills/implement-change/SKILL.md),
[`audit-change`](skills/audit-change/SKILL.md), host verification, and the operator's final
push. Each stage hands its artifact to the next: the plan is reviewed and approved, then
implemented with local incremental commits, then audited (including repository CI coverage
and the conditional un-pushed commit-history pass), then verified on the host, then pushed
by the operator after approval.

As the operator:

1. Review the plan from `design-change`; for a complex change, review the synthesized plan
   after `review-council` and resolve contested choices.
2. Answer every required item in `Operator Approval Required` using
   [`rules/operator-approval.md`](rules/operator-approval.md).
3. Review the handoff from `implement-change`; local incremental commits follow
   [`rules/git-workflow.md`](rules/git-workflow.md) unless the operator opted out and are
   never pushed. Stop if scope or design drifted.
4. Review the audit report from `audit-change`, including findings, the CI coverage matrix
   and local or operator check results, the commit-history pass result, and the final local
   commit series; dispose of findings per that skill and approve the report when all audit
   passes are complete.
5. Run the host verification using `implement-change`'s handoff; record the result per
   `audit-change`.
6. Push the approved local commits in the handed-off order. The agent never pushes.

## Reduced Flow

Use the reduced flow only when all of these hold:

- one logical change with a small, localized diff, typically one or two files;
- no breaking public API, schema, data/configuration, auth or security, deployment,
  infrastructure, dependency, or cross-service change;
- no material design trade-off; the change is obvious and reversible;
- existing checks cover the behavior and no new test harness is needed;
- requirements are clear;
- you confirm the task is lightweight.

The sequence is `design-change`, operator approval, `implement-change`, one `audit-change`
pass, host verification, and the operator's final push after audit approval. It skips
`review-council`; each stage still hands its artifact to the next. The local-commit and
no-push rules are the same as in the full flow.

As the operator:

1. Review the lightweight plan from `design-change`; it records the reduced-flow decision
   and keeps the approval gate.
2. Answer the approval items and confirm the reduced flow is still appropriate.
3. Review the handoff from `implement-change`; local incremental commits remain unpushed.
   Stop if the diff outgrows the reduced flow.
4. Review the single audit pass per `audit-change`, including the CI coverage matrix and
   the commit-history pass result; decide whether to run another pass or promote to the
   full flow, and approve when ready.
5. Run the host verification as in the full flow.
6. Push the approved local commits in the handed-off order. The agent never pushes.

If the change outgrows these criteria, or `audit-change` reports a High/Medium/Low or
structural finding, stop and decide whether to run another pass or promote.

---

# Development Workflow

For a typical project:

1. Clone the repository.
2. Initialize Git submodules.
3. Run each submodule's setup-host and bootstrap scripts (host machine only).
4. Open the project in VS Code.
5. Reopen in the Dev Container.
6. Install the project's dependencies in the container with its lockfile command, then
   use the project's local deployment and E2E commands for feature testing.
7. Launch OpenCode.

> Steps 3-5 are intentionally separate: setup/bootstrap prepare the host, the
> devcontainer provides the isolated runtime. The scripts include a safety guard
> that aborts if run inside a devcontainer.

```bash
opencode
```

### Where agents write

Agent artifacts follow `rules/agent-artifacts.md`:

- **Session state and context** — the workspace `.opencode-state/` mount, managed by OpenCode; survives rebuilds.
- **Disposable scratch** — `/tmp/opencode/`; container-local and discarded on rebuild.
- **Working documents** — the project's `docs/tmp/`, with UTC timestamp-prefixed names owned by the creating skill; survives rebuilds and is gitignored.

---

# Security & Trust Boundary

The devcontainer is designed for **trusted local development** and does **not** mount the host Docker socket. Host setup, deploy, and backup run on the host, and the scripts refuse to run inside a devcontainer.

- **No Docker socket** (`/var/run/docker.sock`): not mounted, so the container cannot control the host Docker daemon. The inherited Docker CLI and Compose plugin are for config-only checks such as `docker compose config`/`docker compose version` and cannot reach a daemon. If a project truly needs in-container Docker daemon operations, map the host socket/group deliberately and treat the container as host-root.
- **Host gateway** (`host.docker.internal:host-gateway`): lets the container reach host services such as Ollama on `11434`. Do not expose untrusted workloads with this route available.
- **Ollama exposure** (local development only): with `--install-ollama`, `setup-host.sh` binds Ollama to the Docker bridge gateway (for example `172.17.0.1:11434`) on systemd hosts, so containers can reach it but the LAN cannot. Ollama has **no authentication**; never expose it to the public internet or through a tunnel/reverse proxy, and never bind it to `0.0.0.0`. If other containers on the host are untrusted, restrict the bridge address with a host firewall.
- **Secrets** (tunnel tokens): injected via `.env`/environment variables. `.env` is gitignored; never commit it or bake secrets into images.
- **Deployed services** expose only the app behind Caddy/Cloudflare; health endpoints stay on Caddy localhost (see `web-deploy-env`).

---

# Updating the Toolkit

To receive improvements to the shared development environment, update the Git submodule:

```bash
git submodule update --remote
```

If the update changes the runtime configuration, rerun bootstrap:

```bash
./agent-dev-env/scripts/bootstrap.sh
```

Projects automatically retain their own `rules/`, `AGENTS.md`, and application code.

---

# Dependency and Version Ownership

The shared audit and update workflow is owned by
[`skills/update-dependencies/SKILL.md`](skills/update-dependencies/SKILL.md).
This map lists `agent-dev-env`-owned pin locations and checks; the owning files hold
the version values. The devcontainer build is the source of truth for the tools it
installs, and CI mirrors those pins. The devcontainer is intentionally daemonless
with no Docker socket: image builds, bootstraps, deployments, and daemon-required
host checks run on the host/CI, while config-only Compose/K3s checks run in the
container with its pinned CLI tools.

| Pin class | Authoritative owner(s) | Mirrors / references | Agent audit / operator verification |
|---|---|---|---|
| OpenCode CLI | `.devcontainer/base/Dockerfile` (`OPENCODE_VERSION`) | This README's tooling notes | Verify configuration compatibility in the rebuilt devcontainer; host rebuild with `./agent-dev-env/scripts/bootstrap.sh --force` from the parent project, then rebuild the devcontainer (operator). |
| Go editor/agent tools (`gopls`, `staticcheck`, `golangci-lint`, `govulncheck`, `dlv`, `air`) | `.devcontainer/base/Dockerfile` | Staticcheck installs in `web-deploy-env/.github/workflows/ci.yml` (must match devcontainer) | Run Go checks and verify `go version`/tool paths in a login shell; host rebuild and devcontainer rebuild are operator-run. |
| MCP servers | `.devcontainer/base/opencode.json` | This README's MCP note | Validate the OpenCode configuration in the rebuilt devcontainer; host rebuild is operator-run. |
| Remote-dev Go toolchain | `web-deploy-env/docker/Dockerfile.go-build` (`GO_VERSION`, owner image `web-deploy-go-build:latest`) | `remote-dev/go.mod` (module Go version); `remote-dev/Dockerfile` consumes `GO_BUILD_IMAGE=web-deploy-go-build:latest`; remote-dev README references | Run `go test -race ./...`, `go build ./...`, `go vet ./...`, JavaScript tests, and E2E in the devcontainer; `web-deploy-env/scripts/checks/image-lineage.sh` checks lineage; image build/rebuild is operator-run. |
| Remote-dev Go module dependencies | `remote-dev/go.mod`, `remote-dev/go.sum` | — | Audit with `go list -m -u all`/`govulncheck ./...` where available; run the Go checks above. |
| Remote-dev E2E npm dependencies | `remote-dev/e2e/package.json`, `remote-dev/e2e/package-lock.json` | — | Run `npm ci`, browser install, and `npm test` in `remote-dev/e2e` in the devcontainer. |
| Agent/remote-dev container images | `web-deploy-env/docker/Dockerfile.ts-base` (Node), `Dockerfile.ts-build` (Node build), `Dockerfile.go-base` (Debian runtime), `Dockerfile.go-build` (Go build), `Dockerfile.dev-base` (dev tooling), `web-deploy-env/deploy/service-catalog.json` (external refs); `.devcontainer/base/Dockerfile`; `remote-dev/Dockerfile` | `remote-dev/docker-compose.yml` consumes derived service refs/budgets; agent image inherits `web-deploy-dev-base:latest`; remote-dev runtime inherits the agent image and its Go build stage consumes `web-deploy-go-build:latest` via `GO_BUILD_IMAGE`; no independent Node/Go image literal; `checks/image-lineage.sh` checks lineage/refs | Host build/rebuild and remote-dev checks follow the toolkit and remote-dev READMEs (operator); run `web-deploy-env/scripts/bootstrap.sh --force` before rebuilding dependent images; never run Docker daemon/build operations from the devcontainer. |
| Agent CI mirrors and actions | `.github/workflows/ci.yml`, `.github/workflows/remote-dev.yml` (Node mirror and pinned sibling `web-deploy-env` checkout commit) | Parent `.nvmrc` owns the consuming project's Node pin; devcontainer owns its tool pins | Run the workflow's local equivalents in the devcontainer; remote CI runs after operator push. |
| Unpinned system packages (ShellCheck, Chrome, libraries) | `.devcontainer/base/Dockerfile` apt installs and inherited `web-deploy-dev-base` | — | Report as base-image refresh items only; ShellCheck follows the Debian package. Operator rebuilds images with `bootstrap.sh --force`. |

---

# Design Philosophy

`agent-dev-env` separates **agent infrastructure** from **application development**.

The toolkit provides:

* a shared runtime
* reusable agent skills
* common engineering standards

Each project contributes:

* application code
* project-specific rules
* repository-specific agent context

This separation allows improvements to the AI development environment to be shared across repositories while preserving each project's own conventions and requirements.
