#!/usr/bin/env bash
#
# scripts/remote-dev.sh
#
# Opt-in lifecycle for the remote development shell. This script is linked to
# the parent project root by agent-dev-env/scripts/bootstrap.sh. It is never
# called by setup.sh, deploy.sh, or down.sh.
#
#   ./remote-dev.sh init     create .env.remote-dev, secrets, state directories
#   ./remote-dev.sh up       build, seed, and start the stack
#   ./remote-dev.sh down     stop the stack (keeps auth data and workspace)
#   ./remote-dev.sh seed     rerun the one-shot account job (credential rotation)
#   ./remote-dev.sh logs     follow logs
#   ./remote-dev.sh status   show container status
#   ./remote-dev.sh config   validate the Compose file without printing secrets
#   ./remote-dev.sh shell    open a shell in the remote-dev container
#
set -euo pipefail

########################################
# Logging
########################################

GREEN="\033[0;32m"
YELLOW="\033[1;33m"
RED="\033[0;31m"
BLUE="\033[0;34m"
NC="\033[0m"

info() { echo -e "${BLUE}==>${NC} $*"; }
success() { echo -e "${GREEN}*${NC} $*"; }
warn() { echo -e "${YELLOW}*${NC} $*" >&2; }
fail() { echo -e "${RED}*${NC} $*" >&2; exit 1; }

########################################
# Pathing and shared libraries
########################################

SCRIPT_DIR="$(cd -- "$(dirname -- "$(readlink -f "${BASH_SOURCE[0]}")")" && pwd)"
SUBMODULE_DIR="$(cd -- "${SCRIPT_DIR}/.." && pwd)"
SHARED_LIB_DIR="${SUBMODULE_DIR}/../web-deploy-env/scripts/lib"

if [[ ! -f "${SHARED_LIB_DIR}/project-root.sh" ]] || [[ ! -f "${SHARED_LIB_DIR}/env.sh" ]] || [[ ! -f "${SHARED_LIB_DIR}/deployment-name.sh" ]] || [[ ! -f "${SHARED_LIB_DIR}/health.sh" ]]; then
    fail "web-deploy-env/scripts/lib not found next to agent-dev-env. Check out web-deploy-env as a sibling submodule."
fi

# shellcheck source=../../web-deploy-env/scripts/lib/project-root.sh
# shellcheck disable=SC1091
source "${SHARED_LIB_DIR}/project-root.sh"
# shellcheck source=../../web-deploy-env/scripts/lib/env.sh
# shellcheck disable=SC1091
source "${SHARED_LIB_DIR}/env.sh"
# shellcheck source=../../web-deploy-env/scripts/lib/deployment-name.sh
# shellcheck disable=SC1091
source "${SHARED_LIB_DIR}/deployment-name.sh"
# shellcheck source=../../web-deploy-env/scripts/lib/health.sh
# shellcheck disable=SC1091
source "${SHARED_LIB_DIR}/health.sh"

PROJECT_DIR="$(project_root "${BASH_SOURCE[0]}")"
if [[ "$PROJECT_DIR" == "$SUBMODULE_DIR" || "$PROJECT_DIR" == "$SUBMODULE_DIR"/* ]]; then
    PROJECT_DIR="$(dirname -- "$SUBMODULE_DIR")"
fi
[[ -d "$PROJECT_DIR" ]] || fail "Cannot resolve the parent project from '$SUBMODULE_DIR'."

AGENT_REMOTE_DEV_DIR="$PROJECT_DIR/agent-dev-env/remote-dev"
COMPOSE_FILE="$AGENT_REMOTE_DEV_DIR/docker-compose.yml"
ENV_EXAMPLE="$AGENT_REMOTE_DEV_DIR/.env.remote-dev.example"

ENV_FILE="${REMOTE_DEV_ENV_FILE:-$PROJECT_DIR/.env.remote-dev}"
if [[ "$ENV_FILE" != /* ]]; then
    ENV_FILE="$PWD/$ENV_FILE"
fi

########################################
# Path helpers
########################################

# Canonicalize a path that may not exist yet. GNU realpath -m is preferred;
# the fallback walks up to the nearest existing parent and then resolves it.
resolve_path() {
    local path="$1" suffix=""
    if realpath -m -- "$path" 2>/dev/null; then
        return 0
    fi
    while [[ ! -e "$path" && "$path" != "/" ]]; do
        suffix="/$(basename -- "$path")${suffix}"
        path="$(dirname -- "$path")"
    done
    if [[ -d "$path" ]]; then
        ( cd -- "$path" && printf '%s%s\n' "$(pwd -P)" "$suffix" )
        return 0
    fi
    printf '%s\n' "$1"
}

file_owner() {
    stat -c '%u' "$1" 2>/dev/null || stat -f '%u' "$1" 2>/dev/null || true
}

########################################
# Environment
########################################

# Pin every part of the Compose identity. The array is also passed to the
# shared health wait so it inspects the same project, file, and env file.
set_project_name() {
    REMOTE_DEV_PROJECT_NAME="$1"
    COMPOSE_PROJECT_NAME="$REMOTE_DEV_PROJECT_NAME"
    export REMOTE_DEV_PROJECT_NAME COMPOSE_PROJECT_NAME
    compose_cmd=(
        docker compose
        -p "$REMOTE_DEV_PROJECT_NAME"
        -f "$COMPOSE_FILE"
        --project-directory "$PROJECT_DIR"
        --env-file "$ENV_FILE"
    )
}

# `up` derives the name every run, like deploy.sh. The directory name and
# REMOTE_DEV_DOMAIN are fixed identity inputs: change either only after
# `./remote-dev.sh down`, or the new name will not tear down the old project.
derive_project_name() {
    local derived
    [[ -n "${REMOTE_DEV_DOMAIN:-}" ]] ||
        fail "REMOTE_DEV_DOMAIN is required to derive the Compose project name."
    if ! derived="$(deployment_name "$(basename -- "$PROJECT_DIR")-remote-dev" "$REMOTE_DEV_DOMAIN")"; then
        fail "Unable to derive REMOTE_DEV_PROJECT_NAME (sha256sum is required)."
    fi
    set_project_name "$derived"
}

load_stack_env() {
    if [[ -f "$ENV_FILE" ]]; then
        load_env "$ENV_FILE"
    fi

    # Never let an env-file value move the workspace mount; it is always the
    # parent project root that launched this script.
    REMOTE_DEV_WORKSPACE_DIR="$PROJECT_DIR"

    REMOTE_DEV_IMAGE_REGISTRY="${REMOTE_DEV_IMAGE_REGISTRY:-local}"
    REMOTE_DEV_BASE_IMAGE="${REMOTE_DEV_BASE_IMAGE:-${REMOTE_DEV_IMAGE_REGISTRY}/agent-dev-env:latest}"
    REMOTE_DEV_AUTH_PORT="${REMOTE_DEV_AUTH_PORT:-8082}"
    REMOTE_DEV_APP_PORT="${REMOTE_DEV_APP_PORT:-8080}"
    REMOTE_DEV_TMUX_SESSION="${REMOTE_DEV_TMUX_SESSION:-remote-dev}"
    REMOTE_DEV_IDLE_TIMEOUT_MINUTES="${REMOTE_DEV_IDLE_TIMEOUT_MINUTES:-30}"
    # QUIC is usually faster, but its long-lived connection can wedge on lossy
    # or mobile/NAT paths. HTTP/2 keeps the terminal reachable.
    REMOTE_DEV_TUNNEL_PROTOCOL="${REMOTE_DEV_TUNNEL_PROTOCOL:-http2}"

    # Match the local VS Code devcontainer path (`/workspaces/<basename>`) so
    # OpenCode sessions can be resumed from either container. Fall back to the
    # neutral name when the directory basename is not a safe path segment.
    local default_workspace_name
    default_workspace_name="$(basename -- "$PROJECT_DIR")"
    if [[ ! "$default_workspace_name" =~ ^[A-Za-z0-9._-]+$ ]]; then
        warn "Project directory name '$default_workspace_name' is not a safe container path segment; using /workspaces/project."
        warn "Set REMOTE_DEV_WORKSPACE_NAME in $ENV_FILE to choose a different path."
        default_workspace_name="project"
    fi
    REMOTE_DEV_WORKSPACE_NAME="${REMOTE_DEV_WORKSPACE_NAME:-$default_workspace_name}"
    REMOTE_DEV_LOG_LEVEL="${REMOTE_DEV_LOG_LEVEL:-info}"
    REMOTE_DEV_AUTH_DATA_DIR="${REMOTE_DEV_AUTH_DATA_DIR:-$HOME/.local/share/agent-dev-env/remote-dev/auth}"

    if [[ "$REMOTE_DEV_AUTH_DATA_DIR" != /* ]]; then
        REMOTE_DEV_AUTH_DATA_DIR="$PROJECT_DIR/$REMOTE_DEV_AUTH_DATA_DIR"
    fi
    REMOTE_DEV_AUTH_DATA_DIR="$(resolve_path "$REMOTE_DEV_AUTH_DATA_DIR")"

    # Commands other than `up` use the name written by the last `up` when it is
    # present, matching down.sh/direct Compose in web-deploy-env. `up` derives it
    # again unconditionally before writing the file.
    if [[ -z "${REMOTE_DEV_PROJECT_NAME:-}" ]]; then
        if [[ -n "${REMOTE_DEV_DOMAIN:-}" ]]; then
            derive_project_name
        else
            set_project_name "$(basename -- "$PROJECT_DIR")-remote-dev-unconfigured"
        fi
    else
        set_project_name "$REMOTE_DEV_PROJECT_NAME"
    fi

    export REMOTE_DEV_WORKSPACE_DIR REMOTE_DEV_IMAGE_REGISTRY REMOTE_DEV_BASE_IMAGE
    export REMOTE_DEV_AUTH_PORT REMOTE_DEV_APP_PORT REMOTE_DEV_TMUX_SESSION
    export REMOTE_DEV_IDLE_TIMEOUT_MINUTES REMOTE_DEV_WORKSPACE_NAME
    export REMOTE_DEV_LOG_LEVEL
    export REMOTE_DEV_TUNNEL_PROTOCOL
    export REMOTE_DEV_AUTH_DATA_DIR
    export REMOTE_DEV_ENV_FILE="$ENV_FILE"
}

########################################
# Validation
########################################

require_env_file() {
    [[ -f "$ENV_FILE" ]] || fail "No $ENV_FILE. Run ./remote-dev.sh init first."
}

require_no_args() {
    (($# == 0)) || fail "Unexpected argument: $1"
}

validate_workspace_name() {
    [[ "$REMOTE_DEV_WORKSPACE_NAME" =~ ^[A-Za-z0-9._-]+$ ]] ||
        fail "REMOTE_DEV_WORKSPACE_NAME may contain only letters, digits, dot, underscore, and hyphen."
}

# The shell owns only the checks it needs to build a safe Compose invocation and
# protect host paths. Domain shape, ports, idle minutes, and password rules are
# owned by the app/auth config and fail there, so they are not duplicated here.
validate_required() {
    local domain="${REMOTE_DEV_DOMAIN:-}"
    local token="${REMOTE_DEV_TUNNEL_TOKEN:-}"
    local username="${REMOTE_DEV_USERNAME:-}"
    local password="${REMOTE_DEV_PASSWORD:-}"
    local name="${REMOTE_DEV_WORKSPACE_NAME:-}"
    local protocol="${REMOTE_DEV_TUNNEL_PROTOCOL:-http2}"

    [[ -n "$domain" ]] || fail "REMOTE_DEV_DOMAIN is required in $ENV_FILE."
    [[ -n "$token" ]] || fail "REMOTE_DEV_TUNNEL_TOKEN is required."
    [[ -n "$username" ]] || fail "REMOTE_DEV_USERNAME is required."
    if [[ ! "$username" =~ ^[A-Za-z0-9._@+-]{3,254}$ ]]; then
        fail "REMOTE_DEV_USERNAME must be 3-254 characters of letters, digits, dot, underscore, at, plus, or hyphen."
    fi
    [[ -n "$password" ]] || fail "REMOTE_DEV_PASSWORD is required."
    # Older copies of the example file shipped this literal value. Reject it
    # explicitly so a forgotten edit cannot seed a known credential.
    [[ "$password" != "use-a-long-unique-password" ]] ||
        fail "REMOTE_DEV_PASSWORD is still the example placeholder; set a long, unique password in $ENV_FILE."

    [[ "$name" =~ ^[A-Za-z0-9._-]+$ ]] || fail "REMOTE_DEV_WORKSPACE_NAME may contain only letters, digits, dot, underscore, and hyphen."
    case "$protocol" in
        http2|quic|auto) ;;
        *) fail "REMOTE_DEV_TUNNEL_PROTOCOL must be http2, quic, or auto." ;;
    esac
}

validate_auth_data_dir() {
    local resolved project home
    resolved="$(resolve_path "$REMOTE_DEV_AUTH_DATA_DIR")"
    project="$(resolve_path "$PROJECT_DIR")"
    home="$(resolve_path "$HOME")"

    [[ "$resolved" != "/" ]] || fail "REMOTE_DEV_AUTH_DATA_DIR must not be the filesystem root."
    if [[ "$resolved" == "$project" || "$resolved" == "$project"/* ]]; then
        fail "REMOTE_DEV_AUTH_DATA_DIR must be outside the project root; the live-root shell must not read the remote auth database."
    fi
    if [[ "$resolved" == "$home" || "$home" == "$resolved"/* ]]; then
        fail "REMOTE_DEV_AUTH_DATA_DIR must be a dedicated directory, not HOME or one of its ancestors."
    fi
}

check_docker() {
    command -v docker >/dev/null 2>&1 || fail "docker is not installed or not on PATH."
    docker info >/dev/null 2>&1 || fail "The Docker daemon is not available. Start Docker and retry."
    docker compose version >/dev/null 2>&1 || fail "Docker Compose v2 is required (docker compose)."
}

ensure_base_image() {
    if ! docker image inspect "$REMOTE_DEV_BASE_IMAGE" >/dev/null 2>&1; then
        fail "Base image $REMOTE_DEV_BASE_IMAGE not found. Run ./setup.sh or agent-dev-env/scripts/bootstrap.sh first."
    fi
}

warn_uid_mismatch() {
    [[ "$(uname -s)" == "Linux" ]] || return 0
    local path owner
    # The container runs as UID 1000. Check every bind mount the stack writes:
    # the workspace, the auth database directory, and the shared OpenCode state.
    for path in "$PROJECT_DIR" "$REMOTE_DEV_AUTH_DATA_DIR" "$PROJECT_DIR/.opencode-state"; do
        [[ -e "$path" ]] || continue
        owner="$(file_owner "$path")"
        if [[ -n "$owner" && "$owner" != "1000" ]]; then
            warn "$path is owned by UID $owner, but the container runs as UID 1000 (developer)."
            warn "The remote shell or auth container may not be able to write it. Check ownership before relying on it."
        fi
    done
}

########################################
# Directories and secrets
########################################

ensure_dirs() {
    local created=0 owner current mode
    if [[ -e "$REMOTE_DEV_AUTH_DATA_DIR" && ! -d "$REMOTE_DEV_AUTH_DATA_DIR" ]]; then
        fail "REMOTE_DEV_AUTH_DATA_DIR exists but is not a directory."
    fi
    if [[ ! -d "$REMOTE_DEV_AUTH_DATA_DIR" ]]; then
        mkdir -p "$REMOTE_DEV_AUTH_DATA_DIR" || fail "Could not create REMOTE_DEV_AUTH_DATA_DIR."
        created=1
    fi
    owner="$(file_owner "$REMOTE_DEV_AUTH_DATA_DIR")"
    current="$(id -u)"
    if [[ -n "$owner" && "$owner" != "$current" ]]; then
        fail "REMOTE_DEV_AUTH_DATA_DIR is owned by UID $owner, not the current user ($current). Choose a dedicated directory you own."
    fi
    if ((created)); then
        chmod 700 "$REMOTE_DEV_AUTH_DATA_DIR" || fail "Could not set mode 700 on REMOTE_DEV_AUTH_DATA_DIR."
    else
        # Never re-mode a directory this run did not create. A reused path may
        # hold other data, and silently tightening /tmp or a shared directory is
        # exactly the failure this guard exists to prevent.
        mode="$(stat -c '%a' "$REMOTE_DEV_AUTH_DATA_DIR" 2>/dev/null || stat -f '%Lp' "$REMOTE_DEV_AUTH_DATA_DIR" 2>/dev/null || true)"
        if [[ -n "$mode" && "$mode" != "700" ]]; then
            fail "REMOTE_DEV_AUTH_DATA_DIR ($REMOTE_DEV_AUTH_DATA_DIR) already exists with mode $mode. Use a dedicated directory with mode 700 (chmod 700 it yourself if it is yours)."
        fi
    fi
    mkdir -p "$PROJECT_DIR/.opencode-state" "$PROJECT_DIR/.opencode-state/state"
}

generate_secret() {
    if command -v openssl >/dev/null 2>&1; then
        openssl rand -hex 32
    else
        od -An -N32 -tx1 /dev/urandom | tr -d ' \n'
    fi
}

# Persist a value in the owned env file. Durable configuration lives in the
# file, not in shell exports that do not survive to the next lifecycle command.
persist_env_value() {
    local key="$1" value="$2" escaped
    # Escape the sed replacement so a value containing \, &, or | cannot
    # corrupt the line or inject syntax. Current callers pass hex secrets and a
    # derived slug, but the helper should be safe for any value.
    escaped="$(printf '%s' "$value" | sed -e 's/[\\&|]/\\&/g')"
    if grep -qE "^[[:space:]]*(export )?${key}=" "$ENV_FILE"; then
        sed -i -E "s|^[[:space:]]*(export )?${key}=.*|\1${key}=${escaped}|" "$ENV_FILE"
    else
        printf '%s=%s\n' "$key" "$value" >> "$ENV_FILE"
    fi
    chmod 600 "$ENV_FILE"
}

ensure_secret() {
    local name="$1" value
    value="$(env_value "$ENV_FILE" "$name" || true)"
    if [[ -n "$value" ]]; then
        return 0
    fi
    # File-owned secret, like web-deploy-env bootstrap. A shell export is only a
    # per-invocation override; it is not copied into the file and later commands
    # must not depend on it.
    persist_env_value "$name" "$(generate_secret)"
    info "Generated $name."
}

# `up` re-derives and writes the Compose project name every run, matching
# deploy.sh. Run `./remote-dev.sh down` before changing the directory name or
# REMOTE_DEV_DOMAIN; the new name does not tear down the previous project.
persist_project_name() {
    persist_env_value REMOTE_DEV_PROJECT_NAME "$REMOTE_DEV_PROJECT_NAME"
    info "Wrote REMOTE_DEV_PROJECT_NAME=$REMOTE_DEV_PROJECT_NAME to $(basename -- "$ENV_FILE")."
}

ensure_gitignore() {
    local gitignore="$PROJECT_DIR/.gitignore" entry resolved_project resolved_env
    resolved_project="$(resolve_path "$PROJECT_DIR")"
    resolved_env="$(resolve_path "$ENV_FILE")"
    if [[ "$resolved_env" != "$resolved_project"/* ]]; then
        warn "$ENV_FILE is outside the project; add it to the appropriate .gitignore yourself."
        return
    fi
    # Ignore by project-relative path so a custom REMOTE_DEV_ENV_FILE name is
    # covered, not only names that start with .env.
    entry="${resolved_env#"$resolved_project"/}"
    touch "$gitignore"
    if grep -qxF "$entry" "$gitignore" || grep -qxF "/$entry" "$gitignore"; then
        return 0
    fi
    if [[ "$entry" == ".env.remote-dev" ]]; then
        printf '\n# Remote dev shell\n%s\n' "$entry" >> "$gitignore"
    else
        printf '%s\n' "$entry" >> "$gitignore"
    fi
    info "Added $entry to .gitignore."
}

########################################
# Compose
########################################

compose() {
    "${compose_cmd[@]}" "$@"
}

# Teardown and read-only commands must still run when a secret or identity
# value was cleared after the stack started. Compose interpolates the whole
# model even for `down`, `ps`, and `logs`; these placeholders satisfy the `:?`
# guards without changing the project identity, which `-p` pins. `up` and
# `seed` keep validating the real values first.
allow_incomplete_env() {
    export REMOTE_DEV_DOMAIN="${REMOTE_DEV_DOMAIN:-unconfigured.invalid}"
    export REMOTE_DEV_TUNNEL_TOKEN="${REMOTE_DEV_TUNNEL_TOKEN:-unconfigured}"
    export REMOTE_DEV_USERNAME="${REMOTE_DEV_USERNAME:-unconfigured}"
    export REMOTE_DEV_AUTH_API_TOKEN="${REMOTE_DEV_AUTH_API_TOKEN:-unconfigured}"
    export REMOTE_DEV_AUTH_SIGNING_SECRET="${REMOTE_DEV_AUTH_SIGNING_SECRET:-unconfigured}"
}

########################################
# Commands
########################################

cmd_init() {
    require_no_args "$@"
    [[ -f "$ENV_EXAMPLE" ]] || fail "Missing $ENV_EXAMPLE."
    if [[ ! -f "$ENV_FILE" ]]; then
        cp "$ENV_EXAMPLE" "$ENV_FILE"
        info "Created $ENV_FILE from the example."
    else
        info "Using existing $ENV_FILE."
    fi
    chmod 600 "$ENV_FILE"
    ensure_secret REMOTE_DEV_AUTH_SIGNING_SECRET
    ensure_secret REMOTE_DEV_AUTH_API_TOKEN
    validate_auth_data_dir
    ensure_dirs
    ensure_gitignore
    success "Remote dev environment initialized."
    info "Edit $ENV_FILE and set REMOTE_DEV_DOMAIN, REMOTE_DEV_TUNNEL_TOKEN, REMOTE_DEV_USERNAME, and REMOTE_DEV_PASSWORD."
    info "Then run: ./remote-dev.sh up"
}

cmd_up() {
    require_no_args "$@"
    require_env_file
    validate_required
    derive_project_name
    validate_auth_data_dir
    check_docker
    ensure_base_image
    ensure_dirs
    warn_uid_mismatch
    persist_project_name

    info "Building auth and remote-dev images..."
    compose build auth remote-dev

    info "Starting auth..."
    compose up -d auth
    wait_for_services 120 "${compose_cmd[@]}" ||
        fail "Auth did not become healthy. Inspect with ./remote-dev.sh status and ./remote-dev.sh logs auth."

    info "Seeding the single remote-dev account..."
    compose --profile seed run --rm seed

    info "Starting the stack..."
    compose up -d
    wait_for_services 180 "${compose_cmd[@]}" ||
        fail "The stack did not become healthy. Inspect with ./remote-dev.sh status and ./remote-dev.sh logs."

    success "Remote dev is running."
    printf '  %-14s %s\n' "URL:" "https://${REMOTE_DEV_DOMAIN}"
    printf '  %-14s %s\n' "Account:" "${REMOTE_DEV_USERNAME}"
    printf '  %-14s %s\n' "Project:" "${REMOTE_DEV_PROJECT_NAME}"
    info "Use ./remote-dev.sh down when you are finished."
}

cmd_down() {
    require_no_args "$@"
    require_env_file
    validate_workspace_name
    check_docker
    allow_incomplete_env
    compose down --remove-orphans
    success "Remote dev stopped. The workspace and auth data directory are untouched."
}

cmd_seed() {
    require_no_args "$@"
    require_env_file
    validate_required
    validate_auth_data_dir
    check_docker
    ensure_base_image
    ensure_dirs
    warn_uid_mismatch
    compose build auth remote-dev
    compose up -d auth
    wait_for_services 120 "${compose_cmd[@]}" ||
        fail "Auth did not become healthy. Inspect with ./remote-dev.sh status and ./remote-dev.sh logs auth."
    compose --profile seed run --rm seed
    # The app holds REMOTE_DEV_USERNAME in its environment and enforces it at
    # login and on every session revalidation. Recreate it so a username change
    # applies now instead of after the container is next replaced; a changed
    # password also drops live sessions immediately instead of waiting for the
    # five-minute revalidation tick.
    compose up -d --force-recreate remote-dev
    wait_for_services 60 "${compose_cmd[@]}" ||
        fail "remote-dev did not become healthy after seeding. Inspect with ./remote-dev.sh status and ./remote-dev.sh logs remote-dev."
    success "Seed complete. Credential changes apply now; a changed password signs out live sessions."
}

cmd_logs() {
    (($# <= 1)) || fail "logs accepts at most one service."
    require_env_file
    validate_workspace_name
    check_docker
    allow_incomplete_env
    compose logs --tail="${REMOTE_DEV_LOG_TAIL:-200}" -f "$@"
}

cmd_status() {
    require_no_args "$@"
    require_env_file
    validate_workspace_name
    check_docker
    local display_domain="${REMOTE_DEV_DOMAIN:-<unconfigured>}"
    allow_incomplete_env
    # Include stopped containers: a crashed service must stay visible, matching
    # the shared health wait's `ps --all` contract.
    compose ps --all
    printf '\nURL: https://%s\n' "$display_domain"
}

cmd_config() {
    require_no_args "$@"
    require_env_file
    check_docker
    # Validate the Compose model, not the operator's values: `up`, `seed`, and
    # `config` interpolate the seed-only password non-fatally so this command
    # works immediately after `init`, before the password is set.
    validate_workspace_name
    compose --profile seed config -q
    success "Compose configuration is valid."
}

cmd_shell() {
    require_no_args "$@"
    require_env_file
    validate_workspace_name
    check_docker
    # Start in the project workspace so project-scoped commands (for example
    # `opencode session list`) see the same project as the tmux shell.
    compose exec --workdir "/workspaces/${REMOTE_DEV_WORKSPACE_NAME}" remote-dev bash -l
}

cmd_help() {
    cat <<'EOF'
Usage: ./remote-dev.sh <command>

Opt-in, host-only lifecycle for the remote development shell.

Commands:
  init     Create .env.remote-dev, generated secrets, and state directories.
  up       Build, seed the single account, and start the stack.
  down     Stop this Compose project (keeps the workspace and auth data).
  seed     Rerun the one-shot account job (use after changing username or password).
  logs     Follow logs: ./remote-dev.sh logs [service]
  status   Show container status and the URL.
  config   Validate the Compose file without printing secrets.
  shell    Open a shell in the workspace inside the remote-dev container.
  help     Show this message.
EOF
}

########################################
# Guard and dispatch
########################################

if [[ -n "${REMOTE_CONTAINERS:-}" ]] || [[ -n "${CODESPACES:-}" ]]; then
    fail "This script is host-only; run it on the Docker host, not inside a devcontainer."
fi

load_stack_env

command="${1:-help}"
shift || true

case "$command" in
    init) cmd_init "$@" ;;
    up) cmd_up "$@" ;;
    down) cmd_down "$@" ;;
    seed) cmd_seed "$@" ;;
    logs) cmd_logs "$@" ;;
    status) cmd_status "$@" ;;
    config) cmd_config "$@" ;;
    shell) cmd_shell "$@" ;;
    help|--help|-h) cmd_help ;;
    *)
        cmd_help
        fail "Unknown command: $command"
        ;;
esac
