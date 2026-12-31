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
#   ./remote-dev.sh down     stop the stack (keeps PostgreSQL data, keys, and workspace)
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
FINGERPRINT_FILE="$PROJECT_DIR/agent-dev-env/data/.remote-dev-db-passwords"

# Derived literal checked by remote-dev_test.sh against the catalog owner
# web-deploy-env/deploy/service-catalog.json services.speech.startupBudgetSeconds
# (and the wait for auth/speech must cover the 10m cold model start budget).
REMOTE_DEV_WAIT_TIMEOUT=600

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

    # The public origin is derived from the validated bare hostname. Normalize
    # case before deriving the Compose identity; invalid values fail closed in
    # init/up/validate before Compose interpolation.
    if [[ -n "${REMOTE_DEV_DOMAIN:-}" ]]; then
        REMOTE_DEV_DOMAIN="$(printf '%s' "$REMOTE_DEV_DOMAIN" | tr '[:upper:]' '[:lower:]')"
        export REMOTE_DEV_DOMAIN
    fi

    # Never let an env-file value move the workspace mount; it is always the
    # parent project root that launched this script.
    REMOTE_DEV_WORKSPACE_DIR="$PROJECT_DIR"

    REMOTE_DEV_IMAGE_REGISTRY="${REMOTE_DEV_IMAGE_REGISTRY:-local}"
    REMOTE_DEV_BASE_IMAGE="${REMOTE_DEV_BASE_IMAGE:-${REMOTE_DEV_IMAGE_REGISTRY}/agent-dev-env:latest}"
    REMOTE_DEV_GO_TOOLCHAIN_IMAGE="${REMOTE_DEV_GO_TOOLCHAIN_IMAGE:-web-deploy-go-toolchain:latest}"
    REMOTE_DEV_POSTGRES_USER="${REMOTE_DEV_POSTGRES_USER:-postgres}"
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
    # root mount can still read them; the generated service secrets are the
    # real control.
    REMOTE_DEV_POSTGRES_DATA_DIR="${REMOTE_DEV_POSTGRES_DATA_DIR:-$PROJECT_DIR/agent-dev-env/data/postgres}"
    REMOTE_DEV_AUTH_KEY_DIR="${REMOTE_DEV_AUTH_KEY_DIR:-$PROJECT_DIR/agent-dev-env/data/auth-keys}"

    if [[ "$REMOTE_DEV_POSTGRES_DATA_DIR" != /* ]]; then
        REMOTE_DEV_POSTGRES_DATA_DIR="$PROJECT_DIR/$REMOTE_DEV_POSTGRES_DATA_DIR"
    fi
    REMOTE_DEV_POSTGRES_DATA_DIR="$(resolve_path "$REMOTE_DEV_POSTGRES_DATA_DIR")"
    if [[ "$REMOTE_DEV_AUTH_KEY_DIR" != /* ]]; then
        REMOTE_DEV_AUTH_KEY_DIR="$PROJECT_DIR/$REMOTE_DEV_AUTH_KEY_DIR"
    fi
    REMOTE_DEV_AUTH_KEY_DIR="$(resolve_path "$REMOTE_DEV_AUTH_KEY_DIR")"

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
    export REMOTE_DEV_GO_TOOLCHAIN_IMAGE
    export REMOTE_DEV_POSTGRES_USER REMOTE_DEV_POSTGRES_DATA_DIR REMOTE_DEV_AUTH_KEY_DIR
    export REMOTE_DEV_AUTH_PORT REMOTE_DEV_APP_PORT REMOTE_DEV_TMUX_SESSION
    export REMOTE_DEV_AUTH_CLIENT_ID
    export REMOTE_DEV_SPEECH_PORT REMOTE_DEV_SPEECH_URL REMOTE_DEV_SPEECH_INTERRUPT_PROFILE
    export REMOTE_DEV_IDLE_TIMEOUT_MINUTES REMOTE_DEV_WORKSPACE_NAME
    export REMOTE_DEV_LOG_LEVEL
    export REMOTE_DEV_TUNNEL_PROTOCOL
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

# The Compose project identity and the public origin both depend on
# REMOTE_DEV_DOMAIN, so init/up/validate reject an empty or malformed bare
# hostname before any Compose interpolation. This matches remote-dev's Go
# ValidateDomain and the deployment public-origin contract (A2a/A9a).
validate_domain() {
    local domain="${REMOTE_DEV_DOMAIN:-}" label
    local -a labels
    [[ -n "$domain" ]] || fail "REMOTE_DEV_DOMAIN is required."
    ((${#domain} <= 253)) || fail "REMOTE_DEV_DOMAIN is longer than 253 characters."
    if [[ "$domain" =~ [/@:[:space:]] ]]; then
        fail "REMOTE_DEV_DOMAIN must be a bare hostname (no scheme, port, or path)."
    fi
    if [[ "$domain" != *.* || "$domain" == .* || "$domain" == *. || "$domain" == *..* ]]; then
        fail "REMOTE_DEV_DOMAIN must be a fully-qualified hostname such as rdev.example.com."
    fi
    IFS=' ' read -r -a labels <<< "${domain//./ }"
    for label in "${labels[@]}"; do
        [[ "$label" =~ ^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$ ]] ||
            fail "REMOTE_DEV_DOMAIN contains an invalid label \"$label\"."
    done
}

# The shared web-deploy-env initdb owner consumes all five role passwords plus
# the superuser password only on first cluster initialization. Once the
# PostgreSQL data directory is initialized, a later password change would
# leave the stored roles on the old credentials and fail auth/speech at
# runtime, so the script fingerprints the password set and fails closed with
# explicit reset instructions instead of silently drifting.
db_password_fingerprint() {
    local fingerprint
    fingerprint="$({
        printf 'postgres_data_dir=%s\n' "$REMOTE_DEV_POSTGRES_DATA_DIR"
        printf 'REMOTE_DEV_POSTGRES_PASSWORD=%s\n' "${REMOTE_DEV_POSTGRES_PASSWORD:-}"
        printf 'REMOTE_DEV_AUTH_DB_PASSWORD=%s\n' "${REMOTE_DEV_AUTH_DB_PASSWORD:-}"
        printf 'REMOTE_DEV_MEDIA_DB_PASSWORD=%s\n' "${REMOTE_DEV_MEDIA_DB_PASSWORD:-}"
        printf 'REMOTE_DEV_MESSAGE_DB_PASSWORD=%s\n' "${REMOTE_DEV_MESSAGE_DB_PASSWORD:-}"
        printf 'REMOTE_DEV_SPEECH_DB_PASSWORD=%s\n' "${REMOTE_DEV_SPEECH_DB_PASSWORD:-}"
        printf 'REMOTE_DEV_APP_DB_PASSWORD=%s\n' "${REMOTE_DEV_APP_DB_PASSWORD:-}"
    } | sha256sum | awk '{print $1}')" || fail "Unable to fingerprint PostgreSQL passwords (sha256sum is required)."
    [[ "$fingerprint" =~ ^[0-9a-f]{64}$ ]] ||
        fail "Unable to fingerprint PostgreSQL passwords (sha256sum is required)."
    printf '%s' "$fingerprint"
}

write_password_fingerprint() {
    local initialized="$1" fingerprint="$2" tmp
    mkdir -p "$(dirname -- "$FINGERPRINT_FILE")" ||
        fail "Could not create $(dirname -- "$FINGERPRINT_FILE")."
    tmp="$(mktemp "${FINGERPRINT_FILE}.XXXXXX")" ||
        fail "Could not create a temporary fingerprint file."
    if ! printf 'version=1\npostgres_data_dir=%s\npassword_fingerprint=%s\ninitialized=%s\n' \
        "$REMOTE_DEV_POSTGRES_DATA_DIR" "$fingerprint" "$initialized" >"$tmp"; then
        rm -f "$tmp"
        fail "Could not write the PostgreSQL password fingerprint."
    fi
    chmod 600 "$tmp" || {
        rm -f "$tmp"
        fail "Could not set mode 600 on the PostgreSQL password fingerprint."
    }
    mv -f "$tmp" "$FINGERPRINT_FILE" || {
        rm -f "$tmp"
        fail "Could not replace the PostgreSQL password fingerprint."
    }
}

postgres_data_dir_initialized() {
    local dir="$REMOTE_DEV_POSTGRES_DATA_DIR"
    [[ -d "$dir" ]] || return 1
    [[ -f "$dir/PG_VERSION" ]] && return 0
    if [[ -r "$dir" && -x "$dir" ]]; then
        [[ -n "$(find "$dir" -mindepth 1 -maxdepth 1 -print -quit 2>/dev/null)" ]]
        return
    fi
    # An unreadable existing directory may be an initialized cluster owned by
    # the PostgreSQL container UID; treat it as initialized (fail closed).
    return 0
}

password_reset_help() {
    printf '%s\n' "Stop the stack with ./remote-dev.sh down, then either restore the previous PostgreSQL password values in .env.remote-dev or delete the dedicated data directory $REMOTE_DEV_POSTGRES_DATA_DIR (which destroys the remote-dev auth/speech data) and rerun ./remote-dev.sh init." >&2
}

sync_password_fingerprint() {
    local fingerprint stored_dir="" stored_fp="" stored_init="" initialized=false
    fingerprint="$(db_password_fingerprint)"
    if postgres_data_dir_initialized; then
        initialized=true
    fi

    if [[ -f "$FINGERPRINT_FILE" ]]; then
        stored_dir="$(sed -n 's/^postgres_data_dir=//p' "$FINGERPRINT_FILE" | head -n 1)"
        stored_fp="$(sed -n 's/^password_fingerprint=//p' "$FINGERPRINT_FILE" | head -n 1)"
        stored_init="$(sed -n 's/^initialized=//p' "$FINGERPRINT_FILE" | head -n 1)"
    fi

    if [[ "$initialized" == false ]]; then
        # An empty/uninitialized data directory has no stored role passwords
        # yet, so updating the fingerprint before the first `up` is safe.
        write_password_fingerprint no "$fingerprint"
        return 0
    fi

    if [[ ! -f "$FINGERPRINT_FILE" || "$stored_fp" != "$fingerprint" || "$stored_dir" != "$REMOTE_DEV_POSTGRES_DATA_DIR" ]]; then
        printf 'PostgreSQL data directory %s is initialized, but its role passwords or path are different from the recorded fingerprint.\n' "$REMOTE_DEV_POSTGRES_DATA_DIR" >&2
        if [[ ! -f "$FINGERPRINT_FILE" ]]; then
            printf 'The fingerprint file %s is missing.\n' "$FINGERPRINT_FILE" >&2
        fi
        password_reset_help
        exit 1
    fi
    if [[ "$stored_init" != "yes" ]]; then
        write_password_fingerprint yes "$fingerprint"
    fi
}

mark_password_fingerprint_initialized() {
    local fingerprint
    fingerprint="$(db_password_fingerprint)"
    write_password_fingerprint yes "$fingerprint"
}

# The shell owns only the checks it needs to build a safe Compose invocation and
# protect host paths. Domain and username shape, ports, idle minutes, log level,
# password rules, default values, tunnel protocol, and required
# service/tunnel values are owned by the app/auth/speech config or the external
# service and fail there, so they are not duplicated here.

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

validate_postgres_data_dir() {
    validate_data_dir REMOTE_DEV_POSTGRES_DATA_DIR "$REMOTE_DEV_POSTGRES_DATA_DIR"
}

validate_auth_key_dir() {
    validate_data_dir REMOTE_DEV_AUTH_KEY_DIR "$REMOTE_DEV_AUTH_KEY_DIR"
}

ensure_base_image() {
    require_image "$REMOTE_DEV_BASE_IMAGE" \
        "Run ./setup.sh or agent-dev-env/scripts/bootstrap.sh first."
}

warn_uid_mismatch() {
    [[ "$(uname -s)" == "Linux" ]] || return 0
    local path owner
    # The shell and auth containers run as UID 1000. Check every bind mount
    # they write: the workspace, the auth key directory, and the shared
    # OpenCode state. PostgreSQL's official image owns its data directory as
    # UID 999 and runs as root only long enough to adopt it.
    for path in "$PROJECT_DIR" "$REMOTE_DEV_AUTH_KEY_DIR" "$PROJECT_DIR/.opencode-state"; do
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
    local name="$1" dir="$2" allowed_owner="${3:-}" created=0 owner current mode
    if [[ -e "$dir" && ! -d "$dir" ]]; then
        fail "$name exists but is not a directory."
    fi
    if [[ ! -d "$dir" ]]; then
        mkdir -p "$dir" || fail "Could not create $name."
        created=1
    fi
    owner="$(file_owner "$dir")"
    current="$(id -u)"
    if [[ -n "$owner" && "$owner" != "$current" && "$owner" != "$allowed_owner" ]]; then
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
    # PostgreSQL's official image uses UID/GID 999 on Debian images; allow it
    # to adopt the dedicated data directory on first cluster initialization.
    ensure_data_dir REMOTE_DEV_POSTGRES_DATA_DIR "$REMOTE_DEV_POSTGRES_DATA_DIR" 999
    ensure_data_dir REMOTE_DEV_AUTH_KEY_DIR "$REMOTE_DEV_AUTH_KEY_DIR"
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

# Shared preflight for commands that read or tear down the stack. Consumer
# values are forwarded empty; the consuming process owns their validation.
require_stack_tools() {
    require_compose_file
    validate_workspace_name
    require_docker
    require_compose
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
    local key
    for key in REMOTE_DEV_POSTGRES_PASSWORD REMOTE_DEV_AUTH_DB_PASSWORD \
        REMOTE_DEV_MEDIA_DB_PASSWORD REMOTE_DEV_MESSAGE_DB_PASSWORD \
        REMOTE_DEV_SPEECH_DB_PASSWORD REMOTE_DEV_APP_DB_PASSWORD; do
        ensure_env_secret "$ENV_FILE" "$key"
    done
    # Load generated values and current file values for the fingerprint and
    # domain checks; shell exports still win and are never persisted.
    load_env "$ENV_FILE"
    validate_workspace_name
    validate_postgres_data_dir
    validate_auth_key_dir
    ensure_dirs
    ensure_gitignore
    sync_password_fingerprint
    validate_domain
    success "Remote dev environment initialized."
    info "Edit $ENV_FILE and set REMOTE_DEV_DOMAIN, REMOTE_DEV_TUNNEL_TOKEN, REMOTE_DEV_USERNAME, and REMOTE_DEV_PASSWORD."
    info "Then run: ./remote-dev.sh validate"
    info "And start the stack with: ./remote-dev.sh up"
}

# Management tokens are durable service secrets owned by $ENV_FILE: `init` is
# the only generator, matching bootstrap.sh for media/auth/speech. A shell
# export is a per-invocation override and is never written back to the file;
# consumers report missing required tokens.
cmd_up() {
    require_no_args "$@"
    require_env_file
    require_compose_file
    validate_domain
    validate_workspace_name
    validate_postgres_data_dir
    validate_auth_key_dir
    sync_password_fingerprint
    derive_project_name
    require_docker
    require_compose
    ensure_base_image
    ensure_dirs
    warn_uid_mismatch
    persist_project_name

    info "Building auth, speech, and remote-dev images..."
    compose build auth speech remote-dev

    info "Starting PostgreSQL and waiting for it to become healthy..."
    if ! compose up -d --wait --wait-timeout 300 postgres; then
        fail "PostgreSQL did not become healthy. Inspect with ./remote-dev.sh status and ./remote-dev.sh logs postgres."
    fi
    mark_password_fingerprint_initialized

    info "Provisioning initial auth signing keys..."
    if ! compose --profile auth-keys run --rm --no-deps auth-keys; then
        fail "Auth signing key provisioning failed; auth was not started. Inspect the output above, fix .env.remote-dev or the auth key directory, then rerun ./remote-dev.sh up."
    fi

    info "Starting auth and speech..."
    if ! compose up -d --wait --wait-timeout "$REMOTE_DEV_WAIT_TIMEOUT" auth speech; then
        fail "Auth or speech did not become healthy within ${REMOTE_DEV_WAIT_TIMEOUT}s. Inspect with ./remote-dev.sh status and ./remote-dev.sh logs postgres|auth|speech."
    fi

    info "Seeding the single remote-dev account..."
    if ! compose --profile seed run --rm seed; then
        fail "Account initialization failed; the new stack was not started. A previously running stack, if any, is still serving. Inspect the seed output above, fix .env.remote-dev or auth database state, then rerun ./remote-dev.sh up."
    fi

    info "Starting the stack..."
    compose up -d
    wait_for_services "$REMOTE_DEV_WAIT_TIMEOUT" "${compose_cmd[@]}" ||
        fail "The stack did not become healthy within ${REMOTE_DEV_WAIT_TIMEOUT}s. Inspect with ./remote-dev.sh status and ./remote-dev.sh logs."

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
    success "Remote dev stopped. The workspace, PostgreSQL data, and auth signing keys are untouched."
}

cmd_logs() {
    (($# <= 1)) || fail "logs accepts at most one service."
    require_stack_preflight
    compose logs --tail="${REMOTE_DEV_LOG_TAIL:-200}" -f "$@"
}

cmd_status() {
    require_no_args "$@"
    local display_domain="${REMOTE_DEV_DOMAIN:-<unconfigured>}"
    require_stack_preflight
    # Include stopped containers: a crashed service must stay visible, matching
    # the shared health wait's `ps --all` contract.
    compose ps --all
    printf '\nURL: https://%s\n' "$display_domain"
}

cmd_validate() {
    require_no_args "$@"
    # Validate the domain identity and data-dir password fingerprint before
    # Compose interpolation, then check only the Compose model. Other consumer
    # values forward empty and are validated by the consuming processes.
    require_env_file
    validate_domain
    validate_workspace_name
    validate_postgres_data_dir
    validate_auth_key_dir
    sync_password_fingerprint
    require_compose_file
    require_docker
    require_compose
    compose --profile seed config -q
    success "Compose configuration is valid."
}

cmd_shell() {
    require_no_args "$@"
    # `exec` interpolates the whole model, like down/status/logs. Consumer
    # values forward empty so a running stack remains reachable after cleanup.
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
  down     Stop this Compose project (keeps the workspace, PostgreSQL data, and auth keys).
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
