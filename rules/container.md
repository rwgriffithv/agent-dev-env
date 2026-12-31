# Container Development Standards

These rules define best practices for Dev Container and Docker-based development environments.

Containers must be minimal, reproducible, safe, non-secret-bearing, and
consistent across projects, with fast rebuilds for iteration. They are
repeatable development substrates for AI-assisted coding, not production
deployments.

---

# 1. User Identity

- Use a non-root user for all runtime operations.
- The standard user is `developer` (UID/GID 1000 where applicable).
- Root access should only be used during image build steps for installing system dependencies.
- **Third-party images:** do not override a vendor image's configured default user. Its maintainers
  own the runtime contract (ports, writable paths, capabilities). Document the exception and harden
  what you control instead: `cap_drop: ALL`, `no-new-privileges`, `read_only: true` with `tmpfs` for
  the image's writable state.

Avoid running development processes as root.

---

# 2. Minimal Base Images

- Prefer lightweight base images (e.g. `*-slim` variants).
- Install only required system dependencies.
- Avoid bundling tools that are not directly needed for runtime or development workflows.

Goal: keep images small, fast to build, and predictable.

---

# 3. Docker Layer Efficiency

- Combine `apt-get update` and `apt-get install` in a single `RUN` step.
- Clean package caches in the same layer:
  - `rm -rf /var/lib/apt/lists/*`
- Create directories and assign ownership in the same `RUN` (one layer):
  `install -d -o developer -g developer /path`, or
  `mkdir -p /path && chown developer:developer /path`.
- Never `chown` files that came from an earlier layer in a separate step. Docker copies the complete
  content of every metadata-changed file into the new layer, so a later `chown -R` duplicates the
  data and inflates the image. Prefer creating files with their final owner, and restrict recursive
  ownership changes to paths created in the same layer.
- Use `COPY --chmod=<mode>` when a copied file's mode must differ from its source (for example an
  entrypoint script). It sets the mode in the copy instruction instead of adding a separate
  `RUN chmod` layer. BuildKit, the supported builder, is required.
- Clean tool caches produced by installs (Go module/build cache, npm cache, compiler output) in the
  same `RUN` that creates them.

This reduces image size and improves build caching behavior.

## 3.1 Dockerfile formatting

Keep every Dockerfile in the repository in one shape so diffs stay reviewable:

- Uppercase instruction keywords; one blank line between instruction blocks; comments sit directly
  above the instruction they explain.
- Multi-line instructions: continuation lines are indented 4 spaces, the previous line ends with
  `\`, and each continued shell command starts with `&&`. Split one command's arguments (e.g. an apt
  package list) with a trailing `\` instead.
- `apt-get` always uses this shape - one package per line and the cache cleanup as the last indented
  continuation, never at column 0:

  ```dockerfile
  RUN apt-get update && apt-get install -y --no-install-recommends \
      package-a \
      package-b \
      && rm -rf /var/lib/apt/lists/*
  ```

- `ENV`: one variable per instruction as `ENV KEY=value`; when setting several at once use `ENV \`
  with one `KEY=value` per indented line.
- `ARG`s that configure the base image go before the first `FROM`; stage-specific `ARG`s go inside
  the stage that uses them.
- Multi-stage builds name every stage (`AS build`, `AS prod`) and put the runtime stage last.
- Runtime stages order their final instructions as: `WORKDIR` → install/copy artifacts →
  `USER <non-root>` → `EXPOSE` → `CMD`. `USER` is the last user switch and `CMD` (exec form) is the
  last instruction.
- Start each Dockerfile with a short header comment: purpose, build context, and an example build
  command when Compose does not build it.
- No `HEALTHCHECK` instruction - healthchecks belong in Compose (see section 9).

---

# 4. Environment Variables

`env.md` is the source of truth for how environment variables are read, defaulted, and
treated when empty. `config.md` owns the surrounding layering and format-selection rules.
Apply the **Empty is unset** rule everywhere in container configuration, including build args set
from env vars.

- Never hardcode secrets or environment-specific values in images.
- Bridge host values into `devcontainer.json` with the default form, so empty falls back:

  ```json
  "${localEnv:VARIABLE_NAME:default_value}"
  ```

- Forward build args through Compose interpolation with the empty-aware form:
  `IMAGE_REGISTRY=${IMAGE_REGISTRY:-local}`. A bare `${VAR}` - or an explicit `--build-arg VAR=` -
  overrides the Dockerfile `ARG` default with an empty string.
- Dockerfile `ARG` defaults are the last line of defense; any caller forwarding an env var must
  normalize it with `:-`.
- Assume secrets are injected from the host environment, not baked into images.
- Load service-specific env files only. `env_file` names the service's own file(s); shared values
  from `.env` are forwarded explicitly under `environment:` after the `env_file` list. Never list
  the shared `.env` in a service's `env_file` when it also holds another service's secrets or the
  tunnel token.
- Do not use Compose `:?` required-value guards or synthetic placeholders for consumer-owned
  configuration; forward empty values with `:-` (or bare `${VAR}`) so the consuming process performs
  its validation (`config.md` §7). Reserve `:?` for script-owned invariants the invoking
  lifecycle always supplies to target the stack or mounts safely (project identity, workspace/data
  paths, for example `name: "${DEPLOYMENT_NAME:?required}"`).
- Quote interpolated YAML scalars with double quotes when the value is a whole scalar or may contain
  spaces, `:`, `#`, or other YAML-significant characters: `name: "${DEPLOYMENT_NAME:?required}"`,
  `KEY: "${VALUE}"`.
- Never single-quote a value containing `${...}`; single quotes disable interpolation. List-form
  `environment:` entries (`- KEY=${VALUE}`) are already scalars; quote only if the value can contain
  `#` or leading/trailing spaces.

---

# 5. Workspace Path

* VS Code defaults the workspace to `/workspaces/<repo-name>`. Do not override this.
* All tools and scripts should use relative paths from the workspace root.
* Do not bake the workspace path into generated configuration; prefer CLI flags or
  workspace-relative paths over workspace-absolute file paths.

---

# 6. Runtime Privileges

- Run the final container as a non-root user. Root is acceptable only in intermediate build stages
  (e.g., installing dependencies) and must not survive into the runtime stage.
- Set `no-new-privileges` on runtime containers.
- Drop all Linux capabilities and add back only what is genuinely required (for example
  `NET_BIND_SERVICE` when binding a privileged port).

---

# 7. Filesystem

- Prefer a read-only root filesystem for runtime containers; provide `tmpfs` for writable scratch
  paths (`/tmp`, framework caches).
- Mount only the data directories a service actually needs. Application code should be read-only to
  the runtime user.
- Own bind mounts with the container's UID/GID (`chown 1000:1000`) rather than making them
  world-writable (`chmod 0777`). Document a `sudo chown` fallback when the host user differs.
- Development images that run agentic tooling may persist agent state to the host through bind
  mounts so sessions survive container teardown. That state is development data only: keep it
  outside the build context and out of version control, and never include it in deployment images.

---

# 8. Network Exposure

- Publish only ports that must be reachable from outside. Prefer private or tunnel-based ingress
  over host port mappings.
- Never route administrative or management APIs through the public proxy; reach them over an
  internal network.
- For deployments built on `web-deploy-env`, classify services and routes
  against its
  [service exposure model](../../web-deploy-env/docs/service-exposure.md) and
  link to it from consuming docs; do not restate the public/private taxonomy
  here.
- Pin externally pulled images to explicit versions; never rely on `latest` for a deployed service.
  Locally built base images may use `:latest` as an exception, since the same host builds and
  consumes them. Version ownership, base inheritance, derived declarations, and CI tool pins are
  owned by Image Lineage and Toolchain Ownership (section 11).

---

# 9. Dockerfile vs. Compose Responsibilities

Dockerfiles define image contents; Compose defines how images run. Keep the split strict:

- **Dockerfile** — build stages, base images, system packages, application artifacts, the runtime
  user, and the image entrypoint/command. It must not encode runtime orchestration.
- **Compose** — service topology, healthchecks, restart policy, networks and ports, volumes and bind
  mounts, environment, logging, and security settings (`security_opt`, `cap_drop`/`cap_add`,
  `read_only`, `tmpfs`, `depends_on`).

Healthchecks belong in `docker-compose.yml`, not in a Dockerfile `HEALTHCHECK` instruction. Compose
owns the runtime contract, so health probes, intervals, and retries stay visible and adjustable next
to the service they guard.

Deployment scripts that wait for readiness must use `docker compose ps --all` (or an equivalent that
includes stopped containers). Without `--all`, Compose omits a service that exited immediately and
the wait can report success with a dead service. Treat `created`, `exited`, and `dead` as not ready.
Run one-shot jobs with `--rm` before the wait; a completed job left in the project is a stopped
container and should fail it. Keep the wait in one shared helper rather than reimplementing the loop
per script.

---

# 10. No Runtime Migration Logic

- Containers start into the current schema. Never run migration, upgrade, version-safety,
  or compatibility logic from an entrypoint, `CMD`, startup hook, or image build step
  (`migration.md`).
- Containers do not handle breaking schema changes; reset or reinitialize current-shape
  data outside the image.

---

# 11. Image Lineage and Toolchain Ownership

- Pin each toolchain version in the Dockerfile that builds the image or base that provides it.
  Development, deployment, and supporting images inherit or consume those owner images instead of
  repeating version ARGs, base tags, or build stages.
- Derived declarations in templates, Compose files, Helm charts, CI workflows, and parent
  configuration are verified copies: each names its owner and is checked against it
  (`source-of-truth.md` §3). Do not add a central versions file or checker constant mirror as a
  parallel owner.
- Own external upstream images that cannot inherit from a project-built base in the project's
  service catalog or manifest, pin them to explicit versions, and verify explicit literals in
  consumers against that owner.
- Pin CI and helper tools at the workflow or owner that installs them, or bake them into an
  existing owned image; do not use unpinned installer fetches. A tool version shared by multiple
  workflows has one owner and a check.
- Do not use floating tags for externally pulled or deployed images. Locally built base images may
  use `:latest` only as the exception in section 8.
- Parent projects own app-specific build tools, dependencies, custom bases, and toolchain
  versions through custom Dockerfiles, layers, or base-image overrides; defaults in shared bases
  remain unchanged.
