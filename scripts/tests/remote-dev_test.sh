#!/usr/bin/env bash
#
# Regression tests for the remote-dev scoped security/ownership contract:
# image lineage, checked derived Caddy policy copy, catalog-derived external
# refs and service budgets, no host ports/privileges/docker.sock, secrets out
# of the long-running app env, domain and DB-password fingerprint preflight,
# Compose `:?` only for script-owned invariants, and offline lifecycle checks.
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
assert_grep '^validate_domain\(\)' "$script" 'scripts/remote-dev.sh domain guard'
assert_grep '^derive_project_name\(\)' "$script" 'scripts/remote-dev.sh project-name derivation'
assert_grep '^sync_password_fingerprint\(\)' "$script" 'scripts/remote-dev.sh password fingerprint guard'
assert_grep 'REMOTE_DEV_WAIT_TIMEOUT=600' "$script" 'scripts/remote-dev.sh speech warm-up wait budget'
assert_grep 'validate_domain' "$script" 'scripts/remote-dev.sh domain preflight'

# Image lineage: remote-dev consumes the toolkit Go toolchain and agent image;
# no independent Go/Node/base literals.
dockerfile="${ROOT}/remote-dev/Dockerfile"
for forbidden in GO_VERSION GO_IMAGE golang: NODE_VERSION; do
    if grep -Fq -- "$forbidden" "$dockerfile"; then
        fail_test "remote-dev/Dockerfile must not declare ${forbidden} (inherits toolkit owners)"
    fi
done
assert_grep '^ARG IMAGE_REGISTRY=local$' "$dockerfile" 'remote-dev Dockerfile registry'
assert_grep '^ARG GO_BUILD_IMAGE=web-deploy-go-build:latest$' "$dockerfile" 'remote-dev Dockerfile build-image owner'
assert_grep '^FROM \$\{IMAGE_REGISTRY\}/\$\{GO_BUILD_IMAGE\} AS build$' "$dockerfile" 'remote-dev Dockerfile build stage'
assert_grep '^FROM \$\{REMOTE_DEV_BASE_IMAGE\} AS runtime$' "$dockerfile" 'remote-dev Dockerfile runtime stage'

# Shared Caddy edge policy: byte-equal local derived copy and import only.
owner_caddy="${ROOT}/../web-deploy-env/deploy/compose/caddy/snippets/edge-policy.caddy"
derived_caddy="${ROOT}/remote-dev/caddy/edge-policy.caddy"
caddyfile="${ROOT}/remote-dev/Caddyfile"
[[ -f "$owner_caddy" ]] || fail_test 'sibling web-deploy-env edge-policy owner is required'
cmp -s "$owner_caddy" "$derived_caddy" ||
    fail_test 'remote-dev/caddy/edge-policy.caddy must be byte-equal to the web-deploy-env owner'
assert_grep '^import /etc/caddy/edge-policy\.caddy$' "$caddyfile" 'remote-dev Caddyfile shared policy import'
assert_grep '^\s*import edge_security_headers$' "$caddyfile" 'remote-dev Caddyfile shared security headers import'
assert_no_grep '^\s*header_up\b' "$caddyfile" 'remote-dev Caddyfile direct header_up outside shared snippet'
assert_grep 'Referrer-Policy "same-origin"' "$caddyfile" 'remote-dev local Referrer-Policy difference'
assert_grep 'Content-Security-Policy ' "$caddyfile" 'remote-dev local CSP difference'
assert_grep 'agent-dev-env/remote-dev/caddy/edge-policy\.caddy:/etc/caddy/edge-policy\.caddy:ro' "$compose" 'remote-dev Compose local derived copy mount'
assert_no_grep 'agent-dev-env/remote-dev/Caddyfile.*edge-policy|web-deploy-env/.*edge-policy' "$compose" 'remote-dev Compose no runtime sibling edge-policy mount'
if [[ -x "${ROOT}/../web-deploy-env/scripts/validators/caddy-policy.sh" ]]; then
    bash "${ROOT}/../web-deploy-env/scripts/validators/caddy-policy.sh" \
        --root "${ROOT}/../web-deploy-env" \
        --copy "$derived_caddy" --derived-caddyfile "$caddyfile" >/dev/null ||
        fail_test 'web-deploy-env validators/caddy-policy.sh rejected remote-dev policy'
fi
if [[ -x "${ROOT}/../web-deploy-env/scripts/validators/image-lineage.sh" ]]; then
    bash "${ROOT}/../web-deploy-env/scripts/validators/image-lineage.sh" \
        --root "${ROOT}/../web-deploy-env" --agent-root "$ROOT" >/dev/null ||
        fail_test 'web-deploy-env validators/image-lineage.sh rejected remote-dev lineage'
fi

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
grep -Fq -- "- SPEECH_INTERRUPT_SEED_PROFILE_ID=\${REMOTE_DEV_SPEECH_INTERRUPT_PROFILE:-interrupt}" "$compose" ||
    fail_test 'remote-dev speech must explicitly seed its default interrupt profile id'
grep -Fq -- '- SPEECH_INTERRUPT_SEED_PHRASES=stop,cancel' "$compose" ||
    fail_test 'remote-dev speech must explicitly seed its default stop/cancel phrases'
assert_grep '\./web-deploy-env/docker/initdb:/docker-entrypoint-initdb\.d:ro' "$compose" 'shared initdb mount'
assert_grep 'postgres:17\.6-trixie' "$compose" 'PostgreSQL image pin'
assert_grep 'cloudflare/cloudflared:2026\.12\.2' "$compose" 'cloudflared image pin'
assert_grep 'caddy:2\.11\.9-alpine' "$compose" 'Caddy image pin'
assert_grep 'GO_BUILD_IMAGE=\$\{REMOTE_DEV_GO_BUILD_IMAGE:-web-deploy-go-build:latest\}' "$compose" 'remote-dev Compose Go build-image default'
for forbidden in 'ports:' 'privileged: true' 'network_mode: host' 'pid: host' '/var/run/docker.sock' 'docker.sock'; do
    assert_no_grep "$forbidden" "$compose" 'remote-dev Compose exposure/hardening'
done
remote_block="$(awk '/^  remote-dev:/{flag=1} flag{print} flag && /^  # One-shot account reconciliation/{exit}' "$compose")"
for secret in PASSWORD API_TOKEN SIGNING TUNNEL_TOKEN; do
    if grep -Eq -- "$secret" <<<"$remote_block"; then
        fail_test "remote-dev long-running env must not receive ${secret}"
    fi
done
grep -Fq -- "- REMOTE_DEV_DOMAIN=\${REMOTE_DEV_DOMAIN:-}" <<<"$remote_block" ||
    fail_test 'remote-dev long-running env must receive REMOTE_DEV_DOMAIN'
assert_grep 'DATABASE_URL=postgres://auth_app:' "$compose" 'auth DATABASE_URL'
assert_grep 'DATABASE_URL=postgres://speech_app:' "$compose" 'speech DATABASE_URL'
assert_grep ':/app/data/auth/keys:ro' "$compose" 'read-only auth key mount'
assert_grep 'keys provision --operation-id remote-dev-provision' "$compose" 'auth-keys provision command'
assert_grep 'keys finalize --operation-id remote-dev-provision' "$compose" 'auth-keys finalize command'

# Catalog-coherent external refs and service budgets (compare against the single
# owner web-deploy-env/deploy/service-catalog.json; no parallel constants).
catalog="${ROOT}/../web-deploy-env/deploy/service-catalog.json"
[[ -f "$catalog" ]] || fail_test 'sibling web-deploy-env service-catalog.json is required'
python3 - "$catalog" "$compose" "$script" <<'PYCHECK' || fail_test 'remote-dev refs/budgets drifted from service-catalog.json'
import json
import re
import sys
from pathlib import Path

catalog = json.loads(Path(sys.argv[1]).read_text())
compose = Path(sys.argv[2]).read_text()
script = Path(sys.argv[3]).read_text()
failures = []


def service_block(text, name):
    match = re.search(rf"(?ms)^  {re.escape(name)}:\n(.*?)(?=^  [A-Za-z0-9_-]+:\n|\Z)", text)
    return match.group(1) if match else ""


def duration_seconds(value):
    match = re.fullmatch(r"(\d+)([smh])", value.strip())
    if not match:
        return None
    factor = {"s": 1, "m": 60, "h": 3600}[match.group(2)]
    return int(match.group(1)) * factor


external = catalog["externalImages"]
expected_images = {
    "postgres": external["postgres"]["ref"],
    "tunnel": external["cloudflared"]["ref"],
    "caddy": external["caddy"]["ref"],
}
for service_name, expected in expected_images.items():
    block = service_block(compose, service_name)
    match = re.search(r"^\s+image:\s*(\S+)\s*$", block, re.M)
    if not match or match.group(1) != expected:
        failures.append(f"Compose {service_name} image {match.group(1) if match else None!r} != catalog {expected!r}")

services = catalog["services"]
for service_name in ("postgres", "auth", "speech", "caddy", "tunnel"):
    block = service_block(compose, service_name)
    expected_stop = services[service_name]["stopGraceSeconds"]
    match = re.search(r"^\s+stop_grace_period:\s*(\S+)\s*$", block, re.M)
    if not match or duration_seconds(match.group(1)) != expected_stop:
        failures.append(f"Compose {service_name} stop_grace_period {match.group(1) if match else None!r} != catalog {expected_stop}s")
    health = services[service_name].get("composeHealth")
    if health:
        expected_start = duration_seconds(health["startPeriod"])
        match = re.search(r"^\s+start_period:\s*(\S+)\s*$", block, re.M)
        if not match or duration_seconds(match.group(1)) != expected_start:
            failures.append(f"Compose {service_name} health start_period {match.group(1) if match else None!r} != catalog {health['startPeriod']!r}")

speech_budget = services["speech"]["startupBudgetSeconds"]
match = re.search(r"^REMOTE_DEV_WAIT_TIMEOUT=(\d+)$", script, re.M)
if not match or int(match.group(1)) < speech_budget:
    failures.append(f"remote-dev wait timeout {match.group(1) if match else None!r} must cover catalog speech startupBudgetSeconds={speech_budget}")

for failure in failures:
    print(f"FAIL: {failure}", file=sys.stderr)
sys.exit(1 if failures else 0)
PYCHECK

# Behavioral fixture: init creates the env/secrets/state and refuses an empty
# domain; configured domain, password-fingerprint rotation refusal, and Compose
# validation then work against a Docker stub.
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

# First init creates the file/secrets/state but refuses an empty domain.
if "${clean_env[@]}" "${fixture}/remote-dev.sh" init >"${tmp}/init.log" 2>&1; then
    fail_test 'init must refuse an empty REMOTE_DEV_DOMAIN'
fi
grep -Fq 'REMOTE_DEV_DOMAIN is required' "${tmp}/init.log" ||
    fail_test 'init with empty domain must fail on the domain guard'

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
fingerprint_file="${fixture}/agent-dev-env/data/.remote-dev-db-passwords"
[[ -f "$fingerprint_file" ]] || fail_test 'init must record the initial DB password fingerprint'
[[ "$(stat -c '%a' "$fingerprint_file")" == 600 ]] ||
    fail_test 'DB password fingerprint must be mode 600'
grep -Fxq 'initialized=no' "$fingerprint_file" ||
    fail_test 'fresh init fingerprint must be uninitialized'
grep -Fxq '.env.remote-dev' "${fixture}/.gitignore" ||
    fail_test 'init must ignore .env.remote-dev'

# A valid shell domain override satisfies the preflight without being persisted.
if "${clean_env[@]}" REMOTE_DEV_DOMAIN="bad domain" \
    "${fixture}/remote-dev.sh" init >"${tmp}/init-invalid.log" 2>&1; then
    fail_test 'init must refuse an invalid REMOTE_DEV_DOMAIN'
fi
grep -Fq 'must be a bare hostname' "${tmp}/init-invalid.log" ||
    fail_test 'invalid domain guard must explain the bare-hostname rule'
"${clean_env[@]}" REMOTE_DEV_DOMAIN=rdev.example.test \
    "${fixture}/remote-dev.sh" init >"${tmp}/init-valid.log" 2>&1 ||
    fail_test "init with a valid domain failed: $(cat "${tmp}/init-valid.log")"
grep -Fxq 'REMOTE_DEV_DOMAIN=' "$env_file" ||
    fail_test 'shell domain override must not be persisted by init'

if "${clean_env[@]}" REMOTE_DEV_POSTGRES_DATA_DIR=./data/postgres \
    REMOTE_DEV_DOMAIN=rdev.example.test \
    "${fixture}/remote-dev.sh" init >"${tmp}/guard.log" 2>&1; then
    fail_test 'init must refuse a project-local PostgreSQL data path outside agent-dev-env/data'
fi
grep -Fq 'must be under' "${tmp}/guard.log" ||
    fail_test 'project-local data path guard must explain the allowed root'

if "${clean_env[@]}" "${fixture}/remote-dev.sh" up >"${tmp}/up.log" 2>&1; then
    fail_test 'up must fail when REMOTE_DEV_DOMAIN is empty'
fi
grep -Fq 'REMOTE_DEV_DOMAIN is required' "${tmp}/up.log" ||
    fail_test 'up with empty domain must fail at the domain guard'

# Fingerprint guard: changing role passwords after initialization is refused
# with reset instructions; the same password set remains valid.
mkdir -p "${tmp}/bin"
cp "$env_file" "${tmp}/env.original"
: >"${fixture}/agent-dev-env/data/postgres/PG_VERSION"
sed -i -E 's/^REMOTE_DEV_AUTH_DB_PASSWORD=.*/REMOTE_DEV_AUTH_DB_PASSWORD=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef/' "$env_file"
if "${clean_env[@]}" REMOTE_DEV_DOMAIN=rdev.example.test \
    "${fixture}/remote-dev.sh" validate >"${tmp}/fingerprint.log" 2>&1; then
    fail_test 'validate must refuse changed role passwords on an initialized data dir'
fi
grep -Fq 'different' "${tmp}/fingerprint.log" ||
    fail_test 'password fingerprint refusal must explain the mismatch'
grep -Fq 'delete the dedicated data directory' "${tmp}/fingerprint.log" ||
    fail_test 'password fingerprint refusal must include explicit reset instructions'
cp "${tmp}/env.original" "$env_file"
chmod 600 "$env_file"
rm -f "${fixture}/agent-dev-env/data/postgres/PG_VERSION"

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
if "${clean_env[@]}" PATH="${tmp}/bin:${PATH}" \
    REMOTE_DEV_DOMAIN="https://rdev.example.test" \
    DOCKER_CAPTURE_ENV="$capture_env" DOCKER_CAPTURE_ARGS="$capture_args" \
    "${fixture}/remote-dev.sh" validate >"${tmp}/bad-domain.log" 2>&1; then
    fail_test 'validate must refuse an invalid scheme domain before interpolation'
fi
[[ ! -e "$capture_args" ]] || fail_test 'invalid domain must fail before Compose interpolation'

"${clean_env[@]}" PATH="${tmp}/bin:${PATH}" \
    REMOTE_DEV_DOMAIN="rdev.example.test" \
    DOCKER_CAPTURE_ENV="$capture_env" DOCKER_CAPTURE_ARGS="$capture_args" \
    "${fixture}/remote-dev.sh" validate >"${tmp}/validate.log" 2>&1 ||
    fail_test "validate failed with valid domain and empty consumer values: $(cat "${tmp}/validate.log")"

grep -Fq -- '--profile seed config -q' "$capture_args" ||
    fail_test 'validate must invoke docker compose config for the seed profile'
for var in REMOTE_DEV_TUNNEL_TOKEN REMOTE_DEV_USERNAME REMOTE_DEV_PASSWORD; do
    grep -Fxq "${var}=" "$capture_env" ||
        fail_test "validate must forward ${var} empty, not inject placeholders"
done
grep -Fxq 'REMOTE_DEV_DOMAIN=rdev.example.test' "$capture_env" ||
    fail_test 'validate must forward the normalized domain'
file_token="$(sed -nE 's/^REMOTE_DEV_AUTH_API_TOKEN=([0-9a-f]{64})$/\1/p' "$env_file")"
grep -Fxq "REMOTE_DEV_AUTH_API_TOKEN=${file_token}" "$capture_env" ||
    fail_test 'validate must use the generated auth token from the env file'
file_db_password="$(sed -nE 's/^REMOTE_DEV_AUTH_DB_PASSWORD=([0-9a-f]{64})$/\1/p' "$env_file")"
grep -Fxq "REMOTE_DEV_AUTH_DB_PASSWORD=${file_db_password}" "$capture_env" ||
    fail_test 'validate must use the generated PostgreSQL password from the env file'

"${clean_env[@]}" PATH="${tmp}/bin:${PATH}" \
    REMOTE_DEV_DOMAIN="RDEV.EXAMPLE.TEST" \
    REMOTE_DEV_AUTH_API_TOKEN=override-token-for-test \
    DOCKER_CAPTURE_ENV="$capture_env" DOCKER_CAPTURE_ARGS="$capture_args" \
    "${fixture}/remote-dev.sh" validate >"${tmp}/override.log" 2>&1 ||
    fail_test "validate rejected a shell override: $(cat "${tmp}/override.log")"
grep -Fxq 'REMOTE_DEV_AUTH_API_TOKEN=override-token-for-test' "$capture_env" ||
    fail_test 'shell export must override the env-file token for that invocation'
grep -Fxq "REMOTE_DEV_AUTH_API_TOKEN=${file_token}" "$env_file" ||
    fail_test 'shell override must not be persisted to .env.remote-dev'
grep -Fxq 'REMOTE_DEV_DOMAIN=rdev.example.test' "$capture_env" ||
    fail_test 'validate must normalize REMOTE_DEV_DOMAIN to lowercase'

# Documentation truth: intentional differences live in one list and the
# .opencode-state ownership failure mode is documented.
arch_doc="${ROOT}/remote-dev/docs/architecture.md"
assert_grep '^## Intentional differences from the deployed contract$' "$arch_doc" 'remote-dev architecture differences list'
assert_grep '\.opencode-state.*UID 1000|UID 1000.*\.opencode-state' "$arch_doc" 'remote-dev architecture state ownership'
assert_grep '\.opencode-state.*UID 1000|UID 1000.*\.opencode-state' "${ROOT}/remote-dev/README.md" 'remote-dev README state ownership'
assert_grep 'shared initdb.*superset|initdb role superset|unused roles' "$arch_doc" 'remote-dev architecture initdb superset'
assert_no_grep 'GO_VERSION.*GO_IMAGE|GO_IMAGE.*GO_VERSION' "${ROOT}/README.md" 'agent README remote-dev pin claims'

printf 'remote-dev validation tests passed\n'
