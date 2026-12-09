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
  if [[ ! -f "$config" && -x "$configure" ]]; then
    echo "remote-dev: configuring ephemeral home..." >&2
    # Run in a child shell: exports inside configure.sh (including .env) must
    # not leak into the long-running app process.
    if ! ( cd "$workdir" && REMOTE_DEV_NO_PLAYWRIGHT=1 "$configure" ); then
      echo "remote-dev: workspace configuration failed; continuing with the shell" >&2
    fi
  fi
fi

exec /usr/local/bin/remote-dev "$@"
