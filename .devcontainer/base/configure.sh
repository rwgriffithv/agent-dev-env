#!/usr/bin/env bash
#
# .devcontainer/base/configure.sh
#
# Configures the devcontainer environment after creation.
#
set -euo pipefail

# Load .env file if it exists
set -a
# Guarded source; following scripting standards.
# shellcheck disable=SC1091
[[ -f .env ]] && . .env
set +a

########################################
# Logging
#
# Orchestrator/container-bootstrap exception to the shared logger:
# configure.sh runs from the devcontainer base and may run before the toolkit
# checkout is available (scripting-standards.md §8.1).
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
# Pathing
########################################

CONFIG_DIR="$HOME/.config/opencode"
CONFIG_FILE="$CONFIG_DIR/opencode.json"
SOURCE_CONFIG="./agent-dev-env/.devcontainer/base/opencode.json"

########################################
# Verify persistent OpenCode state
########################################

# The devcontainer bind-mounts the workspace `.opencode-state` onto both XDG
# directories. If the mount is missing (for example, a failed initializeCommand),
# OpenCode writes to the container layer and the next rebuild silently discards
# every session. Compare device/inode with the workspace source so that failure
# is explicit instead of silent.
check_state_mount() {
    local target="$1" source="$2"
    [[ -d "$source" ]] ||
        fail "Missing ${source#./} in the workspace. Run agent-dev-env/scripts/bootstrap.sh on the host, then rebuild the container."
    if [[ "$(stat -c '%d:%i' "$target" 2>/dev/null || true)" != "$(stat -c '%d:%i' "$source" 2>/dev/null || true)" ]]; then
        fail "OpenCode state is not mounted from ${source#./}: ${target} resolves to the container layer. Rebuild the devcontainer with the current .devcontainer configuration; otherwise sessions are lost on the next rebuild."
    fi
}

usage() {
    cat <<'EOF'
Usage: configure.sh [options]

Options:
  --check-state    Verify the persistent OpenCode state mounts and exit
  --check-runtime  Verify the Node runtime and exit
  --force          Overwrite an existing OpenCode configuration
  -h, --help       Show this help
EOF
}

FORCE_OVERWRITE=false
CHECK_STATE=false
CHECK_RUNTIME=false
while [[ $# -gt 0 ]]; do
    case "$1" in
        --check-state)
            CHECK_STATE=true
            ;;
        --check-runtime)
            CHECK_RUNTIME=true
            ;;
        --force)
            FORCE_OVERWRITE=true
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            fail "Unknown option: $1"
            ;;
    esac
    shift
done

# The remote-dev entrypoint runs one preflight at a time and must fail closed:
# continuing with either a missing state mount or the wrong Node runtime would
# diverge silently from the workspace contract.
if [[ "$CHECK_STATE" == "true" && "$CHECK_RUNTIME" == "true" ]]; then
    fail "--check-state and --check-runtime cannot be combined."
fi
CHECK_MODE=""
if [[ "$CHECK_STATE" == "true" ]]; then
    CHECK_MODE="state"
elif [[ "$CHECK_RUNTIME" == "true" ]]; then
    CHECK_MODE="runtime"
fi

STATE_SOURCE="./.opencode-state"
if [[ "$CHECK_MODE" != "runtime" ]]; then
    # The remote-dev container intentionally keeps ~/.local/state/opencode in
    # its own writable layer. Sharing service.json between containers makes each
    # TUI conclude its server was replaced and restart in a loop, so only the
    # local devcontainer mounts the runtime state directory.
    check_state_mount "$HOME/.local/share/opencode" "$STATE_SOURCE"
    if [[ -z "${REMOTE_DEV_WORKDIR:-}" ]]; then
        check_state_mount "$HOME/.local/state/opencode" "$STATE_SOURCE/state"
    fi
fi

########################################
# Verify Node runtime
########################################

# The shared web-deploy-env base owns the Node pin. A stale container that
# still runs the previous runtime fails closed instead of diverging from the
# image and CI.
NODE_PIN_FILE="./web-deploy-env/Dockerfile.ts-base"
NODE_STATUS=""
check_node_runtime() {
    local expected actual
    expected="$(sed -nE 's/^ARG NODE_VERSION=([^[:space:]]+).*$/\1/p' "$NODE_PIN_FILE" 2>/dev/null | head -n 1)"
    actual="$(node --version 2>/dev/null || true)"
    if [[ -z "$expected" ]]; then
        warn "Cannot read the expected Node version from ${NODE_PIN_FILE#./}; reporting the running runtime."
        NODE_STATUS="${actual:-missing} (pin unavailable)"
        return 0
    fi
    if [[ "$actual" != "v${expected}" ]]; then
        fail "Node runtime mismatch: expected v${expected} from ${NODE_PIN_FILE#./}, found ${actual:-missing}. Rebuild the devcontainer image."
    fi
    NODE_STATUS="${actual} (matches ${NODE_PIN_FILE#./})"
}
check_node_runtime

if [[ -n "$CHECK_MODE" ]]; then
    exit 0
fi

########################################
# Verify OpenCode
########################################

if ! command -v opencode >/dev/null; then
    fail "OpenCode CLI is not installed."
fi

########################################
# Verify Go tooling
########################################

# Login shells restore the Go paths from /etc/profile.d/go.sh. Source the same
# snippet here so an invocation from a non-login shell (for example, an agent
# tool process) reports the installed toolset instead of a false negative.
if ! command -v go >/dev/null && [[ -r /etc/profile.d/go.sh ]]; then
    # shellcheck source=/dev/null
    . /etc/profile.d/go.sh
fi

GO_STATUS="⚠ Missing (rebuild the dev base)"
if command -v go >/dev/null && command -v gofmt >/dev/null; then
    GO_VERSION="$(go version | awk '{print $3}')"
    MISSING_GO_TOOLS=""
    for tool in gopls staticcheck golangci-lint govulncheck dlv air; do
        command -v "$tool" >/dev/null || MISSING_GO_TOOLS="${MISSING_GO_TOOLS} ${tool}"
    done
    if [[ -n "$MISSING_GO_TOOLS" ]]; then
        GO_STATUS="${GO_VERSION} (missing:${MISSING_GO_TOOLS})"
        warn "Go tools missing:${MISSING_GO_TOOLS}. Rebuild the devcontainer image."
    else
        GO_STATUS="${GO_VERSION} (full toolset)"
    fi
else
    warn "Go toolchain or gofmt is not on PATH. Login shells source /etc/profile.d/go.sh; rebuild the dev base if it is missing."
fi

########################################
# Install Configuration
########################################

mkdir -p "$CONFIG_DIR"

if [[ -f "$CONFIG_FILE" && "$FORCE_OVERWRITE" != "true" ]]; then
    warn "OpenCode config already exists at $CONFIG_FILE (use --force to overwrite)."
else
    cp "$SOURCE_CONFIG" "$CONFIG_FILE"
    chmod 644 "$CONFIG_FILE"
    success "Installed OpenCode configuration."
fi

########################################
# Detect Ollama
########################################

if curl -fs http://host.docker.internal:11434/api/tags >/dev/null 2>&1; then
    OLLAMA_STATUS="✓ Connected"
else
    info "Ollama not reachable (optional; local models are user-configured)."
    OLLAMA_STATUS="– Not configured"
fi

########################################
# Detect Skills
########################################

if [[ -d ./.opencode/skills ]]; then
    SKILL_COUNT=$(find -L ./.opencode/skills -mindepth 1 -maxdepth 1 -type d | wc -l)
else
    warn "No opencode skills configured."
    info "Make sure to run ./agent-dev-env/scripts/bootstrap.sh."
    SKILL_COUNT=0
fi

########################################
# Detect Rules
########################################

# Project rules
if [[ -d ./rules ]]; then
    PROJECT_RULE_COUNT=$(find ./rules -name "*.md" | wc -l)
else
    PROJECT_RULE_COUNT=0
fi

# Base environment rules
if [[ -d ./agent-dev-env/rules ]]; then
    ENV_RULE_COUNT=$(find ./agent-dev-env/rules -name "*.md" | wc -l)
else
    warn "No base environment agent rules found."
    ENV_RULE_COUNT=0
fi

########################################
# Sync Playwright browsers
########################################

PLAYWRIGHT_STATUS="⚠ Not installed"
if [[ "${REMOTE_DEV_NO_PLAYWRIGHT:-}" == "1" ]]; then
    PLAYWRIGHT_STATUS="– Skipped (REMOTE_DEV_NO_PLAYWRIGHT=1)"
elif [[ -x ./node_modules/.bin/playwright ]]; then
    if ./node_modules/.bin/playwright install chromium >/dev/null 2>&1; then
        PLAYWRIGHT_STATUS="✓ In sync"
    else
        warn "Failed to install Playwright browsers (check network access)."
        PLAYWRIGHT_STATUS="⚠ Install failed"
    fi
elif command -v playwright >/dev/null; then
    PLAYWRIGHT_STATUS="⚠ Global only (project has no local install)"
else
    info "No local Playwright install; run 'npx playwright install chromium' after 'npm install'."
fi

########################################
# Summary
########################################

echo -e "\n----------------------------------------"
success "Configuration complete."
printf "  %-18s %s\n" "OpenCode:" "✓ Installed"
printf "  %-18s %s\n" "Configuration:" "✓ Installed"
printf "  %-18s %s\n" "Go:" "$GO_STATUS"
printf "  %-18s %s\n" "Node:" "$NODE_STATUS"
printf "  %-18s %s\n" "Ollama:" "$OLLAMA_STATUS"
printf "  %-18s %s\n" "Project Rules:" "$PROJECT_RULE_COUNT loaded"
printf "  %-18s %s\n" "Base Env Rules:" "$ENV_RULE_COUNT loaded"
printf "  %-18s %s\n" "Skills:" "$SKILL_COUNT discovered"
printf "  %-18s %s\n" "Playwright:" "$PLAYWRIGHT_STATUS"
