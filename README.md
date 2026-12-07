# Agent Development Environment

A version-controlled **agentic development toolkit** designed to be included as a **Git submodule** in software projects.

Rather than duplicating prompts, agent configuration, development containers, and workflows across repositories, `agent-dev-env` provides a shared foundation that multiple projects can consume while maintaining their own application code and project-specific guidance.

The result is a consistent AI-assisted development environment that can evolve independently of the applications that use it.

---

# Architecture

A project using `agent-dev-env` typically looks like this:

```text
parent-project/
│
├── src/
├── package.json
├── AGENTS.md                 # Project-specific agent guidance
├── rules/                    # Project-specific rules
│
├── agent-dev-env/            # Git submodule
│   ├── .devcontainer/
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

The toolkit contains five primary components:

| Component | Purpose |
| --- | --- |
| **Configuration** | Setup the host with dependencies and bootstrap project configs. |
| **Dev Container** | A reproducible development environment for OpenCode and local AI development. |
| **Skills** | Reusable Standard Operating Procedures (SOPs) that teach the agent how to perform engineering tasks. |
| **Rules** | Shared engineering standards and coding conventions applied across projects. |
| **Scripts** | Bootstrap and maintenance utilities for installing and updating the environment. |

Because these components live in a shared repository, improvements can be rolled out across multiple projects simply by updating the Git submodule.

---

# Repository Structure

```text
agent-dev-env/
├── .devcontainer/      # Shared development environments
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
| **Ollama** | Yes | Local LLM inference. `setup-host.sh` can install it when passed `--install-ollama` (official install script). |
| **VS Code** | Recommended | Dev Container support. Any Dev Container-compatible editor works. |

---

# Installing into a Project

Add the submodule to your repository:

```bash
git submodule add <repository-url> agent-dev-env
git submodule update --init --recursive

```

### 1. Configuration

Create/update the `.env` file in your project root if your project needs one. `agent-dev-env` requires no environment variables of its own; secrets such as tunnel tokens are injected by the consuming project through `.env` or the host environment.

### 2. Setup and Bootstrap

Setup host dependencies and bootstrap the parent repository (run on host, not in devcontainer):

```bash
./agent-dev-env/scripts/setup-host.sh --install-ollama --pull-models   # optional flags
./web-deploy-env/scripts/bootstrap.sh   # builds local/web-deploy-base:latest (required by devcontainer)
./agent-dev-env/scripts/bootstrap.sh

```

The setup and bootstrap processes are idempotent.
- `agent-dev-env` devcontainer build depends on `local/web-deploy-base:latest` (or `PROD_BASE_IMAGE`).
- The OpenCode CLI is pinned via the `OPENCODE_VERSION` build arg and installed from `@opencode/cli` (OpenCode v2) in `.devcontainer/base/Dockerfile`; bump it intentionally and rebuild the devcontainer. OpenCode v2 reads the existing V1-format `opencode.json`.
- MCP server versions are pinned in `.devcontainer/base/opencode.json`; update pins intentionally.
- The devcontainer image includes `shellcheck`. Validate shell scripts with `shellcheck -x` locally; CI runs plain `shellcheck` on every script (no `-x`, because CI checkouts have no operator `.env` to follow), so scripts must pass both invocations - see `rules/scripting-standards.md` §10.
- The image installs Google Chrome (for the Playwright MCP). It intentionally ships no Playwright Chromium: `configure.sh` installs the browser from the project's local `@playwright/test`, so browsers always match the project version after dependency bumps.
- The devcontainer intentionally does **not** mount `/var/run/docker.sock`; host setup/deploy/backup run on the host (the scripts refuse to run inside a container).
- Dev Containers CLI >= 0.92.0 is recommended; older versions print a benign `InvalidDefaultArgInFrom` warning while building their own `updateUID.Dockerfile`.

> **Important:** These scripts run on the **host machine**, not inside a devcontainer.
> They install system packages, configure Ollama, pull models, and set up project symlinks —
> all operations that belong on the host. If you attempt to run them inside a
> devcontainer, they will abort with a clear error message.
>
> Devcontainer initialization is handled by the `postCreateCommand` defined in
> `.devcontainer/devcontainer.json`, which runs `configure.sh` on container start.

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

OpenCode loads both the shared rules provided by `agent-dev-env` and the project's own rules.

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

The `skills/` directory contains reusable capabilities that are intended to work across many repositories.

Examples include:

* researching APIs or libraries
* scaffolding new features
* performing dependency updates
* running Playwright-based UI verification

Unlike rules, skills are generally shared between projects rather than customized per repository.

---

# Development Workflow

For a typical project:

1. Clone the repository.
2. Initialize Git submodules.
3. Run each submodule's setup-host and bootstrap scripts (host machine only).
4. Open the project in VS Code.
5. Reopen in the Dev Container.
6. Launch OpenCode.

> Steps 3-5 are intentionally separate: setup/bootstrap prepare the host, the
> devcontainer provides the isolated runtime. The scripts include a safety guard
> that aborts if run inside a devcontainer.

```bash
opencode
```

---

# Security & Trust Boundary

The devcontainer is designed for **trusted local development** and does **not** mount the host Docker socket. Host setup, deploy, and backup run on the host, and the scripts refuse to run inside a devcontainer.

- **No Docker socket** (`/var/run/docker.sock`): not mounted, so the container cannot control the host Docker daemon. If a project truly needs in-container Docker, add the CLI and map the host Docker group deliberately, and treat the container as host-root.
- **Host gateway** (`host.docker.internal:host-gateway`): lets the container reach host services such as Ollama on `11434`. Do not expose untrusted workloads with this route available.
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
