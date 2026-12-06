# Container Development Standards

These rules define best practices for Dev Container and Docker-based development environments.

They ensure containers remain reproducible, minimal, and safe for AI-assisted development workflows.

---

# 1. User Identity

- Use a non-root user for all runtime operations.
- The standard user is `developer` (UID/GID 1000 where applicable).
- Root access should only be used during image build steps for installing system dependencies.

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

This reduces image size and improves build caching behavior.

---

# 4. Environment Variables

`env-standards.md` is the source of truth for how environment variables are read, defaulted, and treated when empty. Apply its **Empty is unset** rule everywhere in container configuration, including build args set from env vars.

- Never hardcode secrets or environment-specific values in images.
- Bridge host values into `devcontainer.json` with the default form, so empty falls back:
  ```json
  "${localEnv:VARIABLE_NAME:default_value}"
  ```
- Forward build args through Compose interpolation with the empty-aware form: `IMAGE_REGISTRY=${IMAGE_REGISTRY:-local}`. A bare `${VAR}` - or an explicit `--build-arg VAR=` - overrides the Dockerfile `ARG` default with an empty string.
- Dockerfile `ARG` defaults are the last line of defense; any caller forwarding an env var must normalize it with `:-`.
- Assume secrets are injected from the host environment, not baked into images.

---

# 5. Workspace Path

* VS Code defaults the workspace to `/workspaces/<repo-name>`. Do not override this.
* All tools and scripts should use relative paths from the workspace root.
* The `configure.sh` resolves `__WORKSPACE__` placeholders dynamically via `$(pwd)`.

---

# 6. Runtime Privileges

- Run the final container as a non-root user. Root is acceptable only in intermediate build stages (e.g., installing dependencies) and must not survive into the runtime stage.
- Set `no-new-privileges` on runtime containers.
- Drop all Linux capabilities and add back only what is genuinely required (for example `NET_BIND_SERVICE` when binding a privileged port).

---

# 7. Filesystem

- Prefer a read-only root filesystem for runtime containers; provide `tmpfs` for writable scratch paths (`/tmp`, framework caches).
- Mount only the data directories a service actually needs. Application code should be read-only to the runtime user.
- Own bind mounts with the container's UID/GID (`chown 1000:1000`) rather than making them world-writable (`chmod 0777`). Document a `sudo chown` fallback when the host user differs.

---

# 8. Network Exposure

- Publish only ports that must be reachable from outside. Prefer private or tunnel-based ingress over host port mappings.
- Never route administrative or management APIs through the public proxy; reach them over an internal network.
- Pin image versions explicitly; do not rely on `latest` for deployed services.

---

# 9. Migration-Free Lifecycle

- Containers start into the current schema. Never run schema or data migrations from an entrypoint, `CMD`, startup hook, or image build step.
- Migration tooling is separate operator tooling; see `migration-standards.md`.

---

# 10. Guiding Principle

Containers should be:

* minimal
* reproducible
* non-secret-bearing
* consistent across all projects
* optimized for fast rebuild and iteration

They are not production deployments — they are **repeatable development substrates for AI-assisted coding systems**.
