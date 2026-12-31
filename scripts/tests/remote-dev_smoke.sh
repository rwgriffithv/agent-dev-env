#!/usr/bin/env bash
#
# Single-host remote-dev smoke checks.
#
#   --offline  Render the remote-dev Compose model with a mode-600 synthetic
#              env stand-in and assert the security/ownership subset. Needs
#              Docker Compose v2 and python3; no images are built or started.
#   --live     With the stack already started by ./remote-dev.sh up, assert
#              every long-running service is healthy and the internal health
#              endpoints answer. Needs a configured .env.remote-dev at the
#              parent project root and Docker.
#
# Dummy values are intentionally non-secret and never derived from a real env.
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd -- "${SCRIPT_DIR}/../.." && pwd)"
MODE="${1:---offline}"
[[ "$MODE" == "--offline" || "$MODE" == "--live" ]] || {
    printf 'usage: %s [--offline|--live]\n' "$0" >&2
    exit 2
}

fail() {
    printf 'FAIL: %s\n' "$*" >&2
    exit 1
}

require_compose() {
    command -v docker >/dev/null 2>&1 || fail 'docker is required'
    docker info >/dev/null 2>&1 || fail 'Docker daemon is not reachable'
    docker compose version >/dev/null 2>&1 || fail 'Docker Compose v2 is required'
}

if [[ "$MODE" == "--offline" ]]; then
    command -v python3 >/dev/null 2>&1 || fail 'python3 is required'
    require_compose
    tmp="$(mktemp -d)"
    trap 'rm -rf "$tmp"' EXIT
    project="${tmp}/project"
    mkdir -p "$project/agent-dev-env" "$project/web-deploy-env" "${tmp}/data/postgres" "${tmp}/data/auth-keys"
    ln -s "$ROOT/remote-dev" "${project}/agent-dev-env/remote-dev"
    ln -s "$(cd -- "${ROOT}/.." && pwd)/web-deploy-env" "${project}/web-deploy-env"
    env_file="${tmp}/remote-dev.env"
    install -m 600 "${ROOT}/remote-dev/.env.remote-dev.example" "$env_file"
    cat >>"$env_file" <<ENV
REMOTE_DEV_PROJECT_NAME=ci-remote-dev
REMOTE_DEV_DOMAIN=rdev.example.invalid
REMOTE_DEV_TUNNEL_TOKEN=ci-dummy-tunnel-token
REMOTE_DEV_USERNAME=ci-user
REMOTE_DEV_PASSWORD=ci-dummy-account-password
REMOTE_DEV_WORKSPACE_DIR=${project}
REMOTE_DEV_POSTGRES_DATA_DIR=${tmp}/data/postgres
REMOTE_DEV_AUTH_KEY_DIR=${tmp}/data/auth-keys
REMOTE_DEV_AUTH_API_TOKEN=ci-dummy-auth-token
REMOTE_DEV_SPEECH_API_TOKEN=ci-dummy-speech-token
REMOTE_DEV_POSTGRES_PASSWORD=ci-dummy-postgres-password
REMOTE_DEV_AUTH_DB_PASSWORD=ci-dummy-auth-db-password
REMOTE_DEV_MEDIA_DB_PASSWORD=ci-dummy-media-db-password
REMOTE_DEV_MESSAGE_DB_PASSWORD=ci-dummy-message-db-password
REMOTE_DEV_SPEECH_DB_PASSWORD=ci-dummy-speech-db-password
REMOTE_DEV_APP_DB_PASSWORD=ci-dummy-app-db-password
ENV
    docker compose -p ci-remote-dev \
        -f "${project}/agent-dev-env/remote-dev/docker-compose.yml" \
        --project-directory "$project" \
        --env-file "$env_file" \
        --profile seed config --format json >"${tmp}/model.json" || {
        fail 'remote-dev Compose model failed to render'
    }

    python3 - "${tmp}/model.json" <<'PY' || fail 'remote-dev Compose model failed smoke assertions'
import json
import sys
from pathlib import Path

model = json.loads(Path(sys.argv[1]).read_text())
services = model.get("services", {})
failures = []
expected = {"postgres", "tunnel", "caddy", "auth", "speech", "remote-dev", "auth-keys", "seed"}
if set(services) != expected:
    failures.append(f"services {sorted(services)} != {sorted(expected)}")
for name, service in services.items():
    if service.get("ports"):
        failures.append(f"{name} publishes host ports")
    if service.get("privileged"):
        failures.append(f"{name} is privileged")
    if service.get("network_mode") == "host" or service.get("pid") == "host":
        failures.append(f"{name} uses a host namespace")
    if name not in {"caddy"} and service.get("user") == "root":
        failures.append(f"{name} runs as root")
images = {
    "postgres": "postgres:17.6-trixie",
    "tunnel": "cloudflare/cloudflared:2026.12.2",
    "caddy": "caddy:2.11.9-alpine",
}
for name, expected_image in images.items():
    if services.get(name, {}).get("image") != expected_image:
        failures.append(f"{name} image drifted from catalog")
remote_env = services.get("remote-dev", {}).get("environment", {}) or {}
if not isinstance(remote_env, dict):
    failures.append("remote-dev environment is not a mapping")
else:
    for key, value in remote_env.items():
        upper = key.upper()
        if any(token in upper for token in ("PASSWORD", "API_TOKEN", "SIGNING", "TUNNEL_TOKEN")):
            failures.append(f"remote-dev long-running env exposes {key}")
        if value and any(token in str(value) for token in ("dummy-token", "dummy-password")):
            failures.append(f"remote-dev long-running env contains a secret-like value for {key}")
mounts = services.get("caddy", {}).get("volumes", []) or []
targets = {item.get("target") for item in mounts if isinstance(item, dict)}
if "/etc/caddy/edge-policy.caddy" not in targets:
    failures.append("caddy does not mount the local derived edge-policy copy")
if "/etc/caddy/Caddyfile" not in targets:
    failures.append("caddy does not mount the local Caddyfile")
text = json.dumps(model)
if "docker.sock" in text:
    failures.append("Compose model references docker.sock")
for failure in failures:
    print(f"FAIL: {failure}", file=sys.stderr)
sys.exit(1 if failures else 0)
PY
    printf 'remote-dev offline smoke passed\n'
    exit 0
fi

# Live mode: inspect the already-started stack without changing state.
require_compose
parent="$(cd -- "${ROOT}/.." && pwd)"
[[ -f "${parent}/.env.remote-dev" ]] || fail "missing ${parent}/.env.remote-dev"
# shellcheck source=../../web-deploy-env/scripts/lib/env.sh
# shellcheck disable=SC1091
source "${parent}/web-deploy-env/scripts/lib/env.sh"
load_env "${parent}/.env.remote-dev"
: "${REMOTE_DEV_PROJECT_NAME:?REMOTE_DEV_PROJECT_NAME must be set by remote-dev.sh up}"
compose=(docker compose -p "$REMOTE_DEV_PROJECT_NAME" \
    -f "${ROOT}/remote-dev/docker-compose.yml" \
    --project-directory "$parent" \
    --env-file "${parent}/.env.remote-dev")
for service in postgres auth speech remote-dev caddy; do
    container_id="$("${compose[@]}" ps -q "$service")"
    [[ -n "$container_id" ]] || fail "$service container is missing"
    status="$(docker inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$container_id")"
    [[ "$status" == "healthy" || "$status" == "running" ]] ||
        fail "$service is not healthy/running ($status)"
done
"${compose[@]}" exec -T caddy wget --no-verbose --tries=1 --spider http://localhost:80/healthz >/dev/null 2>&1 ||
    fail 'Caddy local health endpoint failed'
"${compose[@]}" exec -T remote-dev /usr/local/bin/remote-dev healthcheck >/dev/null 2>&1 ||
    fail 'remote-dev healthcheck failed inside the container'
printf 'remote-dev live smoke passed\n'
