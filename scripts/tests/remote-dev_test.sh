#!/usr/bin/env bash
#
# Regression tests for remote-dev validation ownership: consumer-owned values
# pass through empty, script-owned identity/path guards stay in place, Compose
# reserves `:?` for script-owned invariants, and lifecycle commands still work
# after an init with empty required values without injecting synthetic
# placeholders.
#
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd -- "${SCRIPT_DIR}/../.." && pwd)"
script="${ROOT}/scripts/remote-dev.sh"
compose="${ROOT}/remote-dev/docker-compose.yml"

fail_test() {
    printf 'FAIL: %s\n' "$*" >&2
    exit 1
}

assert_grep() {
    local pattern="$1" file="$2" label="$3"
    grep -Eq -- "$pattern" "$file" || fail_test "${label}: missing pattern '${pattern}' in ${file}"
}

assert_no_grep() {
    local pattern="$1" file="$2" label="$3"
    if grep -Eq -- "$pattern" "$file"; then
        fail_test "${label}: forbidden pattern '${pattern}' in ${file}"
    fi
}

# Lifecycle script: consumer validation belongs to the app/seed/services.
for forbidden in validate_required require_file_secret allow_incomplete_env \
    unconfigured.invalid 'REMOTE_DEV_TUNNEL_TOKEN is required' \
    'REMOTE_DEV_USERNAME is required' 'REMOTE_DEV_PASSWORD is required' \
    'REMOTE_DEV_TUNNEL_PROTOCOL must be'; do
    if grep -Fq -- "$forbidden" "$script"; then
        fail_test "scripts/remote-dev.sh must not own consumer validation ('${forbidden}')"
    fi
done
assert_grep 'REMOTE_DEV_DOMAIN is required to derive the Compose project name\.' "$script" 'scripts/remote-dev.sh identity guard'
assert_grep '^validate_workspace_name\(\)' "$script" 'scripts/remote-dev.sh workspace guard'
assert_grep '^validate_data_dir\(\)' "$script" 'scripts/remote-dev.sh data-dir guard'
assert_grep '^derive_project_name\(\)' "$script" 'scripts/remote-dev.sh project-name derivation'

up_block="$(awk '/^cmd_up\(\) \{/{flag=1} flag{print} flag && /^\}$/{exit}' "$script")"
[[ -n "$up_block" ]] || fail_test 'cmd_up block not found'
for pattern in 'validate_workspace_name' 'derive_project_name' 'validate_postgres_data_dir' \
    'validate_auth_key_dir' 'ensure_dirs' 'compose --profile auth-keys run --rm --no-deps auth-keys'; do
    grep -Fq -- "$pattern" <<<"$up_block" ||
        fail_test "cmd_up must keep script-owned guard/setup '${pattern}'"
done
for forbidden in validate_required require_file_secret allow_incomplete_env; do
    if grep -Fq -- "$forbidden" <<<"$up_block"; then
        fail_test "cmd_up must not call removed helper '${forbidden}'"
    fi
done

# Compose: `:?` stays only on script-owned identity and path invariants.
guarded="$(
    { grep -Eo '\$\{[A-Za-z_][A-Za-z0-9_]*:\?' "$compose" || true; } \
        | sed -E 's/^\$\{([A-Za-z_][A-Za-z0-9_]*):\?$/\1/' \
        | sort -u
)"
expected_guarded="$(
    printf '%s\n' \
        REMOTE_DEV_AUTH_KEY_DIR \
        REMOTE_DEV_POSTGRES_DATA_DIR \
        REMOTE_DEV_PROJECT_NAME \
        REMOTE_DEV_WORKSPACE_DIR | sort
)"
[[ "$guarded" == "$expected_guarded" ]] ||
    fail_test "remote-dev Compose may guard only script-owned project/path values, found: ${guarded:-none}"
for var in REMOTE_DEV_DOMAIN REMOTE_DEV_TUNNEL_TOKEN REMOTE_DEV_USERNAME REMOTE_DEV_AUTH_API_TOKEN; do
    grep -Fq -- "\${${var}:-}" "$compose" ||
        fail_test "remote-dev Compose must forward ${var} empty with :-"
done
assert_no_grep 'validate_required|allow_incomplete_env|unconfigured\.invalid' "$compose" 'remote-dev Compose'
assert_grep 'LoadSeed' "$compose" 'remote-dev Compose consumer-validation comment'
for forbidden in 'AUTH_DB_PATH' 'SPEECH_DB_PATH' 'AUTH_DATA_DIR' 'SPEECH_DATA_DIR' \
    'dockerfile: templates/' 'dockerfile: speech-server/Dockerfile'; do
    assert_no_grep "$forbidden" "$compose" 'remote-dev Compose PostgreSQL/service layout'
done
assert_grep 'dockerfile: docker/Dockerfile\.go-service' "$compose" 'auth service Dockerfile path'
assert_grep 'SERVICE_DIR=services/auth-server' "$compose" 'auth service directory'
assert_grep 'dockerfile: services/speech-server/Dockerfile' "$compose" 'speech service Dockerfile path'
assert_grep '\./web-deploy-env/docker/initdb:/docker-entrypoint-initdb\.d:ro' "$compose" 'shared initdb mount'
assert_grep 'postgres:17\.6-trixie' "$compose" 'PostgreSQL image pin'
assert_grep 'DATABASE_URL=postgres://auth_app:' "$compose" 'auth DATABASE_URL'
assert_grep 'DATABASE_URL=postgres://speech_app:' "$compose" 'speech DATABASE_URL'
assert_grep ':/app/data/auth/keys:ro' "$compose" 'read-only auth key mount'
assert_grep 'keys provision --operation-id remote-dev-provision' "$compose" 'auth-keys provision command'
assert_grep 'keys finalize --operation-id remote-dev-provision' "$compose" 'auth-keys finalize command'

# Behavioral fixture: init with empty required values, then verify empty-domain
# up fails at identity derivation and validate works with a Docker stub.
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
fixture="${tmp}/project"
mkdir -p "${fixture}/agent-dev-env/data"
: >"${fixture}/docker-compose.yml"
ln -s "${ROOT}/remote-dev" "${fixture}/agent-dev-env/remote-dev"
ln -s "${script}" "${fixture}/remote-dev.sh"

clean_env=(env
    -u REMOTE_CONTAINERS -u CODESPACES
    -u REMOTE_DEV_DOMAIN -u REMOTE_DEV_TUNNEL_TOKEN -u REMOTE_DEV_USERNAME
    -u REMOTE_DEV_PASSWORD -u REMOTE_DEV_PROJECT_NAME
    -u REMOTE_DEV_AUTH_API_TOKEN -u REMOTE_DEV_SPEECH_API_TOKEN
    -u REMOTE_DEV_POSTGRES_USER -u REMOTE_DEV_POSTGRES_PASSWORD
    -u REMOTE_DEV_POSTGRES_MEM_LIMIT -u REMOTE_DEV_POSTGRES_CPUS
    -u REMOTE_DEV_POSTGRES_DATA_DIR -u REMOTE_DEV_AUTH_KEY_DIR
    -u REMOTE_DEV_AUTH_DB_PASSWORD -u REMOTE_DEV_MEDIA_DB_PASSWORD
    -u REMOTE_DEV_MESSAGE_DB_PASSWORD -u REMOTE_DEV_SPEECH_DB_PASSWORD
    -u REMOTE_DEV_APP_DB_PASSWORD
    -u REMOTE_DEV_AUTH_PORT -u REMOTE_DEV_AUTH_CLIENT_ID
    -u REMOTE_DEV_SPEECH_PORT -u REMOTE_DEV_SPEECH_URL
    -u REMOTE_DEV_SPEECH_INTERRUPT_PROFILE -u REMOTE_DEV_APP_PORT
    -u REMOTE_DEV_TMUX_SESSION -u REMOTE_DEV_IDLE_TIMEOUT_MINUTES
    -u REMOTE_DEV_TUNNEL_PROTOCOL -u REMOTE_DEV_WORKSPACE_NAME
    -u REMOTE_DEV_LOG_LEVEL -u REMOTE_DEV_BASE_IMAGE
    -u REMOTE_DEV_IMAGE_REGISTRY)

"${clean_env[@]}" "${fixture}/remote-dev.sh" init >"${tmp}/init.log" 2>&1 ||
    fail_test "init failed with empty required values: $(cat "${tmp}/init.log")"

env_file="${fixture}/.env.remote-dev"
[[ -f "$env_file" ]] || fail_test 'init did not create .env.remote-dev'
[[ "$(stat -c '%a' "$env_file")" == 600 ]] || fail_test '.env.remote-dev must be mode 600'
for key in REMOTE_DEV_DOMAIN REMOTE_DEV_TUNNEL_TOKEN REMOTE_DEV_USERNAME REMOTE_DEV_PASSWORD; do
    grep -Fxq "${key}=" "$env_file" ||
        fail_test "init must leave ${key} empty in .env.remote-dev"
done
for key in REMOTE_DEV_AUTH_API_TOKEN REMOTE_DEV_SPEECH_API_TOKEN \
    REMOTE_DEV_POSTGRES_PASSWORD REMOTE_DEV_AUTH_DB_PASSWORD \
    REMOTE_DEV_MEDIA_DB_PASSWORD REMOTE_DEV_MESSAGE_DB_PASSWORD \
    REMOTE_DEV_SPEECH_DB_PASSWORD REMOTE_DEV_APP_DB_PASSWORD; do
    grep -Eq "^${key}=[0-9a-f]{64}$" "$env_file" ||
        fail_test "init must generate ${key} in .env.remote-dev"
done
for dir in "${fixture}/agent-dev-env/data/postgres" "${fixture}/agent-dev-env/data/auth-keys"; do
    [[ -d "$dir" ]] || fail_test "init must create ${dir}"
    [[ "$(stat -c '%a' "$dir")" == 700 ]] || fail_test "${dir} must be mode 700"
done
grep -Fxq '.env.remote-dev' "${fixture}/.gitignore" ||
    fail_test 'init must ignore .env.remote-dev'
if "${clean_env[@]}" REMOTE_DEV_POSTGRES_DATA_DIR=./data/postgres \
    "${fixture}/remote-dev.sh" init >"${tmp}/guard.log" 2>&1; then
    fail_test 'init must refuse a project-local PostgreSQL data path outside agent-dev-env/data'
fi
grep -Fq 'must be under' "${tmp}/guard.log" ||
    fail_test 'project-local data path guard must explain the allowed root'

if "${clean_env[@]}" "${fixture}/remote-dev.sh" up >"${tmp}/up.log" 2>&1; then
    fail_test 'up must fail when REMOTE_DEV_DOMAIN is empty'
fi
grep -Fq 'REMOTE_DEV_DOMAIN is required to derive the Compose project name.' "${tmp}/up.log" ||
    fail_test 'up with empty domain must fail at the identity guard'

mkdir -p "${tmp}/bin"
cat >"${tmp}/bin/docker" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "info" ]]; then
    exit 0
fi
if [[ "${1:-}" == "compose" && "${2:-}" == "version" ]]; then
    exit 0
fi
if [[ "${1:-}" == "compose" ]]; then
    printf '%s\n' "$*" >"${DOCKER_CAPTURE_ARGS:?}"
    {
        printf 'REMOTE_DEV_DOMAIN=%s\n' "${REMOTE_DEV_DOMAIN-}"
        printf 'REMOTE_DEV_TUNNEL_TOKEN=%s\n' "${REMOTE_DEV_TUNNEL_TOKEN-}"
        printf 'REMOTE_DEV_USERNAME=%s\n' "${REMOTE_DEV_USERNAME-}"
        printf 'REMOTE_DEV_PASSWORD=%s\n' "${REMOTE_DEV_PASSWORD-}"
        printf 'REMOTE_DEV_AUTH_API_TOKEN=%s\n' "${REMOTE_DEV_AUTH_API_TOKEN-}"
        printf 'REMOTE_DEV_SPEECH_API_TOKEN=%s\n' "${REMOTE_DEV_SPEECH_API_TOKEN-}"
        printf 'REMOTE_DEV_POSTGRES_PASSWORD=%s\n' "${REMOTE_DEV_POSTGRES_PASSWORD-}"
        printf 'REMOTE_DEV_AUTH_DB_PASSWORD=%s\n' "${REMOTE_DEV_AUTH_DB_PASSWORD-}"
        printf 'REMOTE_DEV_SPEECH_DB_PASSWORD=%s\n' "${REMOTE_DEV_SPEECH_DB_PASSWORD-}"
    } >"${DOCKER_CAPTURE_ENV:?}"
    exit 0
fi
exit 1
STUB
chmod +x "${tmp}/bin/docker"

capture_env="${tmp}/capture.env"
capture_args="${tmp}/capture.args"
"${clean_env[@]}" PATH="${tmp}/bin:${PATH}" \
    DOCKER_CAPTURE_ENV="$capture_env" DOCKER_CAPTURE_ARGS="$capture_args" \
    "${fixture}/remote-dev.sh" validate >"${tmp}/validate.log" 2>&1 ||
    fail_test "validate failed with empty consumer values: $(cat "${tmp}/validate.log")"

grep -Fq -- '--profile seed config -q' "$capture_args" ||
    fail_test 'validate must invoke docker compose config for the seed profile'
for var in REMOTE_DEV_DOMAIN REMOTE_DEV_TUNNEL_TOKEN REMOTE_DEV_USERNAME REMOTE_DEV_PASSWORD; do
    grep -Fxq "${var}=" "$capture_env" ||
        fail_test "validate must forward ${var} empty, not inject placeholders"
done
file_token="$(sed -nE 's/^REMOTE_DEV_AUTH_API_TOKEN=([0-9a-f]{64})$/\1/p' "$env_file")"
grep -Fxq "REMOTE_DEV_AUTH_API_TOKEN=${file_token}" "$capture_env" ||
    fail_test 'validate must use the generated auth token from the env file'
file_db_password="$(sed -nE 's/^REMOTE_DEV_AUTH_DB_PASSWORD=([0-9a-f]{64})$/\1/p' "$env_file")"
grep -Fxq "REMOTE_DEV_AUTH_DB_PASSWORD=${file_db_password}" "$capture_env" ||
    fail_test 'validate must use the generated PostgreSQL password from the env file'

"${clean_env[@]}" PATH="${tmp}/bin:${PATH}" \
    REMOTE_DEV_AUTH_API_TOKEN=override-token-for-test \
    DOCKER_CAPTURE_ENV="$capture_env" DOCKER_CAPTURE_ARGS="$capture_args" \
    "${fixture}/remote-dev.sh" validate >"${tmp}/override.log" 2>&1 ||
    fail_test "validate rejected a shell override: $(cat "${tmp}/override.log")"
grep -Fxq 'REMOTE_DEV_AUTH_API_TOKEN=override-token-for-test' "$capture_env" ||
    fail_test 'shell export must override the env-file token for that invocation'
grep -Fxq "REMOTE_DEV_AUTH_API_TOKEN=${file_token}" "$env_file" ||
    fail_test 'shell override must not be persisted to .env.remote-dev'

printf 'remote-dev validation tests passed\n'
