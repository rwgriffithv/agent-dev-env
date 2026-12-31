#!/usr/bin/env bash
#
# remote-dev-entrypoint.sh
#
# Runs the workspace configuration once for `serve`, then execs the binary.
# `seed` and `healthcheck` bypass configuration so they stay fast and do not
# depend on the workspace contents.
#
set -euo pipefail

command="${1:-serve}"

if [[ "$command" == "serve" ]]; then
  workdir="${REMOTE_DEV_WORKDIR:-/workspaces/project}"
  config="${HOME}/.config/opencode/opencode.json"
  configure="${workdir}/agent-dev-env/.devcontainer/base/configure.sh"
  if [[ ! -x "$configure" ]]; then
    echo "remote-dev: missing workspace configuration at $configure; refusing to start" >&2
    exit 1
  fi
  run_configure() {
    (
      pushd "$workdir" >/dev/null || exit 1
      trap 'popd >/dev/null 2>&1 || true' EXIT
      "$@"
    )
  }
  # Fail closed when the shared OpenCode data directory is not the workspace
  # bind mount: continuing would write sessions to the container layer.
  if ! run_configure "$configure" --check-state; then
    echo "remote-dev: persistent OpenCode state is not mounted; refusing to start" >&2
    exit 1
  fi
  # The shared base owns the Node pin; a stale image must not serve the shell.
  if ! run_configure "$configure" --check-runtime; then
    echo "remote-dev: Node runtime does not match the workspace pin; refusing to start" >&2
    exit 1
  fi
  if [[ ! -f "$config" ]]; then
    echo "remote-dev: configuring ephemeral home..." >&2
    # Run in a child shell: exports inside configure.sh (including .env) must
    # not leak into the long-running app process.
    if ! run_configure env REMOTE_DEV_NO_PLAYWRIGHT=1 "$configure"; then
      echo "remote-dev: workspace configuration failed; continuing with the shell" >&2
    fi
  fi
fi

exec /usr/local/bin/remote-dev "$@"
