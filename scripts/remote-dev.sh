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
#   ./remote-dev.sh down     stop the stack (keeps auth/speech data and workspace)
#   ./remote-dev.sh logs     follow logs
#   ./remote-dev.sh status   show container status
#   ./remote-dev.sh validate check the Compose model only, no secrets printed
#   ./remote-dev.sh shell    open a shell in the remote-dev container
#
set -euo pipefail

########################################
# Pathing and shared libraries
########################################

SCRIPT_DIR="$(cd -- "$(dirname -- "$(readlink -f "${BASH_SOURCE[0]}")")" && pwd)"
SUBMODULE_DIR="$(cd -- "${SCRIPT_DIR}/.." && pwd)"
# shellcheck source=lib/paths.sh
# shellcheck disable=SC1091
source "${SUBMODULE_DIR}/scripts/lib/paths.sh"
SHARED_LIB_DIR="$(resolve_shared_lib_dir "$SUBMODULE_DIR" project-root env logging docker host-guard env-init deployment-name health)" || exit 1

# shellcheck source=../../web-deploy-env/scripts/lib/logging.sh
# shellcheck disable=SC1091
source "${SHARED_LIB_DIR}/logging.sh"
# shellcheck source=../../web-deploy-env/scripts/lib/docker.sh
# shellcheck disable=SC1091
source "${SHARED_LIB_DIR}/docker.sh"
# shellcheck source=../../web-deploy-env/scripts/lib/host-guard.sh
# shellcheck disable=SC1091
source "${SHARED_LIB_DIR}/host-guard.sh"
# shellcheck source=../../web-deploy-env/scripts/lib/project-root.sh
# shellcheck disable=SC1091
source "${SHARED_LIB_DIR}/project-root.sh"
# shellcheck source=../../web-deploy-env/scripts/lib/env.sh
# shellcheck disable=SC1091
source "${SHARED_LIB_DIR}/env.sh"
# shellcheck source=../../web-deploy-env/scripts/lib/env-init.sh
# shellcheck disable=SC1091
source "${SHARED_LIB_DIR}/env-init.sh"
# shellcheck source=../../web-deploy-env/scripts/lib/deployment-name.sh
# shellcheck disable=SC1091
source "${SHARED_LIB_DIR}/deployment-name.sh"
# shellcheck source=../../web-deploy-env/scripts/lib/health.sh
# shellcheck disable=SC1091
source "${SHARED_LIB_DIR}/health.sh"

PROJECT_DIR="$(resolve_parent_project "${BASH_SOURCE[0]}" "$SUBMODULE_DIR")" \
    || fail "Cannot resolve the parent project from '$SUBMODULE_DIR'."

AGENT_REMOTE_DEV_DIR="$PROJECT_DIR/agent-dev-env/remote-dev"
COMPOSE_FILE="$AGENT_REMOTE_DEV_DIR/docker-compose.yml"
ENV_EXAMPLE="$AGENT_REMOTE_DEV_DIR/.env.remote-dev.example"

# The env file path is fixed at the parent root. A shell-only override would
# let init, up, and status target different files while the running stack keeps
# the values from the one it was started with.
ENV_FILE="$PROJECT_DIR/.env.remote-dev"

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
    export REMOTE_DEV_PROJECT_NAME
    compose_cmd=(
        docker compose
        -p "$REMOTE_DEV_PROJECT_NAME"
        -f "$COMPOSE_FILE"
        --project-directory "$PROJECT_DIR"
    )
    # Teardown must still work when the env file was lost but the project name
    # is exported. The name, file, and directory remain pinned; only the env
    # file is conditional, matching down.sh.
    if [[ -f "$ENV_FILE" ]]; then
        compose_cmd+=(--env-file "$ENV_FILE")
    fi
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
    REMOTE_DEV_AUTH_CLIENT_ID="${REMOTE_DEV_AUTH_CLIENT_ID:-remote-dev}"
    REMOTE_DEV_SPEECH_PORT="${REMOTE_DEV_SPEECH_PORT:-8083}"
    REMOTE_DEV_SPEECH_URL="${REMOTE_DEV_SPEECH_URL:-http://speech:${REMOTE_DEV_SPEECH_PORT}}"
    REMOTE_DEV_SPEECH_INTERRUPT_PROFILE="${REMOTE_DEV_SPEECH_INTERRUPT_PROFILE:-interrupt}"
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
    # Project-local and deconflicted from the primary app's ./data. The live
    # root mount can still read it; the management token is the real control.
    REMOTE_DEV_AUTH_DATA_DIR="${REMOTE_DEV_AUTH_DATA_DIR:-$PROJECT_DIR/agent-dev-env/data/auth}"
    REMOTE_DEV_SPEECH_DATA_DIR="${REMOTE_DEV_SPEECH_DATA_DIR:-$PROJECT_DIR/agent-dev-env/data/speech}"

    if [[ "$REMOTE_DEV_AUTH_DATA_DIR" != /* ]]; then
        REMOTE_DEV_AUTH_DATA_DIR="$PROJECT_DIR/$REMOTE_DEV_AUTH_DATA_DIR"
    fi
    REMOTE_DEV_AUTH_DATA_DIR="$(resolve_path "$REMOTE_DEV_AUTH_DATA_DIR")"
    if [[ "$REMOTE_DEV_SPEECH_DATA_DIR" != /* ]]; then
        REMOTE_DEV_SPEECH_DATA_DIR="$PROJECT_DIR/$REMOTE_DEV_SPEECH_DATA_DIR"
    fi
    REMOTE_DEV_SPEECH_DATA_DIR="$(resolve_path "$REMOTE_DEV_SPEECH_DATA_DIR")"

    # Commands other than `up` use the name written by the last `up` when it is
    # present, matching down.sh/direct Compose in web-deploy-env. `up` derives it
    # again unconditionally before writing the file.
    REMOTE_DEV_IDENTITY_FALLBACK=false
    if [[ -z "${REMOTE_DEV_PROJECT_NAME:-}" ]]; then
        if [[ -n "${REMOTE_DEV_DOMAIN:-}" ]]; then
            derive_project_name
        else
            set_project_name "$(basename -- "$PROJECT_DIR")-remote-dev-unconfigured"
            REMOTE_DEV_IDENTITY_FALLBACK=true
        fi
    else
        set_project_name "$REMOTE_DEV_PROJECT_NAME"
    fi

    export REMOTE_DEV_WORKSPACE_DIR REMOTE_DEV_IMAGE_REGISTRY REMOTE_DEV_BASE_IMAGE
    export REMOTE_DEV_AUTH_PORT REMOTE_DEV_APP_PORT REMOTE_DEV_TMUX_SESSION
    export REMOTE_DEV_AUTH_CLIENT_ID
    export REMOTE_DEV_SPEECH_PORT REMOTE_DEV_SPEECH_URL REMOTE_DEV_SPEECH_INTERRUPT_PROFILE
    export REMOTE_DEV_IDLE_TIMEOUT_MINUTES REMOTE_DEV_WORKSPACE_NAME
    export REMOTE_DEV_LOG_LEVEL
    export REMOTE_DEV_TUNNEL_PROTOCOL
    export REMOTE_DEV_AUTH_DATA_DIR REMOTE_DEV_SPEECH_DATA_DIR
}

########################################
# Validation
########################################

require_env_file() {
    [[ -f "$ENV_FILE" ]] ||
        fail "No $ENV_FILE. Restore it, or run ./remote-dev.sh init only when creating a new stack."
}

require_compose_file() {
    [[ -f "$COMPOSE_FILE" ]] ||
        fail "Missing ${COMPOSE_FILE}. Re-check out agent-dev-env and rerun setup."
}

require_no_args() {
    (($# == 0)) || fail "Unexpected argument: $1"
}

validate_workspace_name() {
    [[ "$REMOTE_DEV_WORKSPACE_NAME" =~ ^[A-Za-z0-9._-]+$ ]] ||
        fail "REMOTE_DEV_WORKSPACE_NAME may contain only letters, digits, dot, underscore, and hyphen."
}

# The shell owns only the checks it needs to build a safe Compose invocation and
# protect host paths. Domain and username shape, ports, idle minutes, log level,
# password rules, and placeholder/default values are owned by the app/auth
# config or the external service and fail there, so they are not duplicated
# here.
validate_required() {
    local domain="${REMOTE_DEV_DOMAIN:-}"
    local token="${REMOTE_DEV_TUNNEL_TOKEN:-}"
    local username="${REMOTE_DEV_USERNAME:-}"
    local password="${REMOTE_DEV_PASSWORD:-}"
    local protocol="${REMOTE_DEV_TUNNEL_PROTOCOL:-http2}"

    [[ -n "$domain" ]] || fail "REMOTE_DEV_DOMAIN is required in $ENV_FILE."
    [[ -n "$token" ]] || fail "REMOTE_DEV_TUNNEL_TOKEN is required."
    [[ -n "$username" ]] || fail "REMOTE_DEV_USERNAME is required."
    [[ -n "$password" ]] || fail "REMOTE_DEV_PASSWORD is required."

    validate_workspace_name
    case "$protocol" in
        http2|quic|auto) ;;
        *) fail "REMOTE_DEV_TUNNEL_PROTOCOL must be http2, quic, or auto." ;;
    esac
}

validate_data_dir() {
    local name="$1" value="$2" resolved project home allowed_root
    resolved="$(resolve_path "$value")"
    project="$(resolve_path "$PROJECT_DIR")"
    home="$(resolve_path "$HOME")"
    allowed_root="$project/agent-dev-env/data"

    [[ "$resolved" != "/" ]] || fail "$name must not be the filesystem root."
    if [[ "$resolved" == "$project" || "$project" == "$resolved"/* ]]; then
        fail "$name must not be the project root or one of its ancestors."
    fi
    [[ "$resolved" != "$allowed_root" ]] ||
        fail "$name must be a subdirectory of agent-dev-env/data, not agent-dev-env/data itself."
    if [[ "$resolved" == "$project"/* && "$resolved" != "$allowed_root"/* ]]; then
        fail "A project-local $name must be under $allowed_root/<subdir>; ./data is reserved for the primary app."
    fi
    if [[ "$resolved" == "$home" || "$home" == "$resolved"/* ]]; then
        fail "$name must be a dedicated directory, not HOME or one of its ancestors."
    fi
}

validate_auth_data_dir() {
    validate_data_dir REMOTE_DEV_AUTH_DATA_DIR "$REMOTE_DEV_AUTH_DATA_DIR"
}

validate_speech_data_dir() {
    validate_data_dir REMOTE_DEV_SPEECH_DATA_DIR "$REMOTE_DEV_SPEECH_DATA_DIR"
}

ensure_base_image() {
    require_image "$REMOTE_DEV_BASE_IMAGE" \
        "Run ./setup.sh or agent-dev-env/scripts/bootstrap.sh first."
}

warn_uid_mismatch() {
    [[ "$(uname -s)" == "Linux" ]] || return 0
    local path owner
    # The container runs as UID 1000. Check every bind mount the stack writes:
    # the workspace, the auth and speech data directories, and the shared
    # OpenCode state.
    for path in "$PROJECT_DIR" "$REMOTE_DEV_AUTH_DATA_DIR" "$REMOTE_DEV_SPEECH_DATA_DIR" "$PROJECT_DIR/.opencode-state"; do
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

ensure_data_dir() {
    local name="$1" dir="$2" created=0 owner current mode
    if [[ -e "$dir" && ! -d "$dir" ]]; then
        fail "$name exists but is not a directory."
    fi
    if [[ ! -d "$dir" ]]; then
        mkdir -p "$dir" || fail "Could not create $name."
        created=1
    fi
    owner="$(file_owner "$dir")"
    current="$(id -u)"
    if [[ -n "$owner" && "$owner" != "$current" ]]; then
        fail "$name is owned by UID $owner, not the current user ($current). Choose a dedicated directory you own."
    fi
    if ((created)); then
        chmod 700 "$dir" || fail "Could not set mode 700 on $name."
    else
        # Never re-mode a directory this run did not create. A reused path may
        # hold other data, and silently tightening /tmp or a shared directory is
        # exactly the failure this guard exists to prevent.
        mode="$(stat -c '%a' "$dir" 2>/dev/null || stat -f '%Lp' "$dir" 2>/dev/null || true)"
        if [[ -n "$mode" && "$mode" != "700" ]]; then
            fail "$name ($dir) already exists with mode $mode. Use a dedicated directory with mode 700 (chmod 700 it yourself if it is yours)."
        fi
    fi
}

ensure_dirs() {
    ensure_data_dir REMOTE_DEV_AUTH_DATA_DIR "$REMOTE_DEV_AUTH_DATA_DIR"
    ensure_data_dir REMOTE_DEV_SPEECH_DATA_DIR "$REMOTE_DEV_SPEECH_DATA_DIR"
    mkdir -p "$PROJECT_DIR/.opencode-state" "$PROJECT_DIR/.opencode-state/state"
}

# `up` re-derives and writes the Compose project name every run, matching
# deploy.sh. Run `./remote-dev.sh down` before changing the directory name or
# REMOTE_DEV_DOMAIN; the new name does not tear down the previous project.
persist_project_name() {
    persist_env_value "$ENV_FILE" REMOTE_DEV_PROJECT_NAME "$REMOTE_DEV_PROJECT_NAME"
    info "Wrote REMOTE_DEV_PROJECT_NAME=$REMOTE_DEV_PROJECT_NAME to $(basename -- "$ENV_FILE")."
}

ensure_gitignore() {
    local gitignore="$PROJECT_DIR/.gitignore" entry=".env.remote-dev" ignore_source
    # A broad pattern such as `.env.*` may already cover the file. Trust only a
    # project .gitignore rule: a global exclude or .git/info/exclude protects
    # this checkout but does not travel with the repository.
    if ignore_source="$(git -C "$PROJECT_DIR" check-ignore -v -- "$entry" 2>/dev/null)"; then
        ignore_source="${ignore_source%%:*}"
        case "$ignore_source" in
            /*) ;; # absolute exclude path: not a repository .gitignore
            .gitignore|*/\.gitignore) return 0 ;;
        esac
    fi
    touch "$gitignore"
    if grep -qxF "$entry" "$gitignore" || grep -qxF "/$entry" "$gitignore"; then
        return 0
    fi
    printf '\n# Remote dev shell\n%s\n' "$entry" >> "$gitignore"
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
# guards without changing the project identity, which `-p` pins. `up` keeps
# validating the real values first.
allow_incomplete_env() {
    export REMOTE_DEV_DOMAIN="${REMOTE_DEV_DOMAIN:-unconfigured.invalid}"
    export REMOTE_DEV_TUNNEL_TOKEN="${REMOTE_DEV_TUNNEL_TOKEN:-unconfigured}"
    export REMOTE_DEV_USERNAME="${REMOTE_DEV_USERNAME:-unconfigured}"
    export REMOTE_DEV_AUTH_API_TOKEN="${REMOTE_DEV_AUTH_API_TOKEN:-unconfigured}"
    export REMOTE_DEV_SPEECH_API_TOKEN="${REMOTE_DEV_SPEECH_API_TOKEN:-unconfigured}"
    export REMOTE_DEV_AUTH_CLIENT_ID="${REMOTE_DEV_AUTH_CLIENT_ID:-remote-dev}"
}

# Shared preflight for commands that read or tear down the stack. `up` keeps
# its stricter required-value, image, and directory checks and never uses the
# inert placeholders.
require_stack_tools() {
    require_compose_file
    validate_workspace_name
    require_docker
    require_compose
    allow_incomplete_env
}

require_stack_preflight() {
    require_env_file
    require_stack_tools
}

########################################
# Commands
########################################

cmd_init() {
    require_no_args "$@"
    init_env_file_from_example "$ENV_EXAMPLE" "$ENV_FILE"
    ensure_env_secret "$ENV_FILE" REMOTE_DEV_AUTH_API_TOKEN
    ensure_env_secret "$ENV_FILE" REMOTE_DEV_SPEECH_API_TOKEN
    validate_auth_data_dir
    validate_speech_data_dir
    ensure_dirs
    ensure_gitignore
    success "Remote dev environment initialized."
    info "Edit $ENV_FILE and set REMOTE_DEV_DOMAIN, REMOTE_DEV_TUNNEL_TOKEN, REMOTE_DEV_USERNAME, and REMOTE_DEV_PASSWORD."
    info "Then run: ./remote-dev.sh up"
}

# Management tokens are durable service secrets: the running stack must keep
# the value stored in $ENV_FILE. `init` is the only generator, matching
# bootstrap.sh for media/auth/speech. A shell export is not persisted and must
# not silently start a stack that later commands cannot reproduce.
require_file_secret() {
    local key="$1" file_value shell_value
    file_value="$(env_value "$ENV_FILE" "$key" || true)"
    [[ -n "$file_value" ]] ||
        fail "$key is missing from $ENV_FILE. Run ./remote-dev.sh init to generate missing secrets."
    shell_value="${!key:-}"
    if [[ -n "$shell_value" && "$shell_value" != "$file_value" ]]; then
        fail "$key is exported and differs from $ENV_FILE. Unset it or edit the file; the running stack must match the file."
    fi
    export "$key=$file_value"
}

cmd_up() {
    require_no_args "$@"
    require_env_file
    require_compose_file
    validate_required
    derive_project_name
    validate_auth_data_dir
    validate_speech_data_dir
    require_docker
    require_compose
    require_file_secret REMOTE_DEV_AUTH_API_TOKEN
    require_file_secret REMOTE_DEV_SPEECH_API_TOKEN
    ensure_base_image
    ensure_dirs
    warn_uid_mismatch
    persist_project_name

    info "Building auth, speech, and remote-dev images..."
    compose build auth speech remote-dev

    info "Starting auth and speech..."
    if ! compose up -d --wait --wait-timeout 180 auth speech; then
        fail "Auth or speech did not become healthy. Inspect with ./remote-dev.sh status and ./remote-dev.sh logs auth|speech."
    fi

    info "Seeding the single remote-dev account..."
    if ! compose --profile seed run --rm seed; then
        fail "Account initialization failed; the new stack was not started. A previously running stack, if any, is still serving. Inspect the seed output above, fix .env.remote-dev or auth state, then rerun ./remote-dev.sh up."
    fi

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
    # A lost env file can still be stopped only when the shell already pins the
    # project; otherwise require the file rather than targeting the fallback name.
    if [[ ! -f "$ENV_FILE" ]]; then
        [[ "$REMOTE_DEV_IDENTITY_FALLBACK" == false ]] ||
            fail "No $ENV_FILE. Restore it before stopping the stack."
    fi
    require_stack_tools
    compose down --remove-orphans
    success "Remote dev stopped. The workspace, auth data, and speech configuration are untouched."
}

cmd_logs() {
    (($# <= 1)) || fail "logs accepts at most one service."
    require_stack_preflight
    compose logs --tail="${REMOTE_DEV_LOG_TAIL:-200}" -f "$@"
}

cmd_status() {
    require_no_args "$@"
    # Capture the display value before the preflight supplies placeholders.
    local display_domain="${REMOTE_DEV_DOMAIN:-<unconfigured>}"
    require_stack_preflight
    # Include stopped containers: a crashed service must stay visible, matching
    # the shared health wait's `ps --all` contract.
    compose ps --all
    printf '\nURL: https://%s\n' "$display_domain"
}

cmd_validate() {
    require_no_args "$@"
    # Validate the Compose model, not the operator's values: the preflight
    # supplies inert placeholders, and both `up` and `validate` interpolate the
    # seed-only password non-fatally, so this works immediately after `init`.
    require_stack_preflight
    compose --profile seed config -q
    success "Compose configuration is valid."
}

cmd_shell() {
    require_no_args "$@"
    # `exec` interpolates the whole model, like down/status/logs. The preflight
    # tolerates cleared secrets so a running stack remains reachable after cleanup.
    require_stack_preflight
    # Start in the project workspace so project-scoped commands (for example
    # `opencode session list`) see the same project as the tmux shell.
    compose exec --workdir "/workspaces/${REMOTE_DEV_WORKSPACE_NAME}" remote-dev bash -l
}

cmd_help() {
    require_no_args "$@"
    cat <<'EOF'
Usage: ./remote-dev.sh <command>

Opt-in, host-only lifecycle for the remote development shell.

Commands:
  init     Create .env.remote-dev, generated secrets, and state directories.
  up       Build, seed the single account, and start the stack.
  down     Stop this Compose project (keeps the workspace, auth data, and speech configuration).
  logs     Follow logs: ./remote-dev.sh logs [service]
  status   Show container status and the URL.
  validate Check the Compose model only, without printing secrets.
  shell    Open a shell in the workspace inside the remote-dev container.
  help     Show this message.
EOF
}

########################################
# Guard and dispatch
########################################

require_host "Remote dev"

load_stack_env

subcommand="${1:-help}"
shift || true

case "$subcommand" in
    init) cmd_init "$@" ;;
    up) cmd_up "$@" ;;
    down) cmd_down "$@" ;;
    logs) cmd_logs "$@" ;;
    status) cmd_status "$@" ;;
    validate) cmd_validate "$@" ;;
    shell) cmd_shell "$@" ;;
    help|--help|-h) cmd_help "$@" ;;
    *)
        cmd_help
        fail "Unknown command: $subcommand"
        ;;
esac
