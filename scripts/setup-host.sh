#!/usr/bin/env bash
#
# scripts/setup-host.sh
#
# Sets up a host environment to support the project's devcontainers.
#
set -euo pipefail

# Load .env file if it exists
set -a
# Guarded source; following scripting standards.
# shellcheck disable=SC1091
[[ -f .env ]] && . .env
set +a

########################################
# State
########################################

changed=false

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
warn() { echo -e "${YELLOW}*${NC} $*"; }
fail() { echo -e "${RED}*${NC} $*"; exit 1; }

########################################
# Parse Arguments
########################################

FORCE_OVERWRITE=false
INSTALL_OLLAMA=false
PULL_MODELS=false
for arg in "${@:-}"; do
    case "$arg" in
        --force) FORCE_OVERWRITE=true; info "Forcing overwrites..." ;;
        --install-ollama) INSTALL_OLLAMA=true ;;
        --pull-models) PULL_MODELS=true ;;
        -h|--help)
            cat <<EOF
Usage: setup-host.sh [options]

Options:
  --force           Re-apply config and re-pull selected models
  --install-ollama  Install Ollama if missing (uses official install script)
  --pull-models     Pull default local models after Ollama is ready
  -h, --help        Show this help

Notes:
  - Run on the host (not inside a devcontainer).
  - Ollama install uses https://ollama.com/install.sh when --install-ollama is set.
EOF
            exit 0
            ;;
        "") ;;
        *) fail "Unknown argument: $arg" ;;
    esac
done

########################################
# Devcontainer guard
########################################

if [[ -n "${REMOTE_CONTAINERS:-}" ]] || [[ -n "${CODESPACES:-}" ]]; then
    fail "Devcontainer environment detected. Host setup must run on host."
fi

########################################
# Detect OS
########################################

if [[ ! -f /etc/os-release ]]; then fail "Unsupported Linux distribution."; fi
# Guarded source; following scripting standards.
# shellcheck disable=SC1091
source /etc/os-release
[[ "$ID" =~ ^(debian|ubuntu)$ ]] || fail "This script currently supports Debian and Ubuntu."

########################################
# Install apt packages if missing
########################################

install_if_missing() {
    local pkg="$1"

    if [ "$FORCE_OVERWRITE" = false ] && dpkg -s "$pkg" >/dev/null 2>&1; then
        success "$pkg already installed."
    else
        info "Installing $pkg..."
        # Refresh the index first: a stale one makes install fail on missing versions.
        sudo apt-get update
        sudo apt-get install -y "$pkg"
        changed=true
    fi
}

install_if_missing curl
install_if_missing zstd

########################################
# Docker & VS Code Checks
########################################

command -v docker >/dev/null || warn "Docker is not installed."
command -v code >/dev/null || warn "VS Code not found. Devcontainers designed for VS Code."

########################################
# Ollama Setup
########################################

if command -v ollama >/dev/null; then
    success "Ollama already installed."
elif [[ "$INSTALL_OLLAMA" == true ]]; then
    info "Installing Ollama via official install script..."
    curl -fsSL https://ollama.com/install.sh | sh
    changed=true
else
    warn "Ollama not installed. Re-run with --install-ollama to install it."
fi

# Configure Ollama service (systemd-based hosts only)
if command -v ollama >/dev/null && command -v systemctl >/dev/null 2>&1; then
    OVERRIDE="/etc/systemd/system/ollama.service.d/override.conf"
    if [ "$FORCE_OVERWRITE" = false ] && [[ -f "$OVERRIDE" ]] && grep -q 'OLLAMA_HOST=0.0.0.0' "$OVERRIDE"; then
        success "Ollama configuration already correct."
    else
        info "Configuring Ollama for network access..."
        sudo mkdir -p /etc/systemd/system/ollama.service.d
        # Never silently discard operator-added settings: back up first.
        if [[ -f "$OVERRIDE" ]]; then
            backup="${OVERRIDE}.bak.$(date +%Y%m%d%H%M%S)"
            sudo cp -a "$OVERRIDE" "$backup"
            warn "Backed up existing Ollama override to $backup."
        fi
        cat <<EOF | sudo tee "$OVERRIDE" >/dev/null
[Service]
Environment="OLLAMA_HOST=0.0.0.0"
EOF
        sudo systemctl daemon-reload
        changed=true
    fi

    if ! systemctl is-active --quiet ollama || [ "$changed" = true ]; then
        info "Restarting Ollama service..."
        sudo systemctl enable --now ollama
        sudo systemctl restart ollama
    fi
elif command -v ollama >/dev/null; then
    warn "systemctl not available; skipping Ollama service configuration. Ensure Ollama listens on 0.0.0.0 if needed."
fi

# Wait for Ollama to be ready before pulling models
if command -v ollama >/dev/null && [[ "$PULL_MODELS" == true ]]; then
    info "Waiting for Ollama to be ready..."
    for i in $(seq 1 30); do
        if ollama list > /dev/null 2>&1; then
            success "Ollama is ready."
            break
        fi
        if [ "$i" -eq 30 ]; then
            fail "Ollama did not become ready within 30 seconds."
        fi
        sleep 1
    done

    pull_model() {
        local model="$1"
        if [ "$FORCE_OVERWRITE" = false ] && grep -qxF "$model" < <(ollama list | awk '{print $1}'); then
            success "$model already present."
        else
            info "Pulling $model..."
            ollama pull "$model"
        fi
    }

    pull_model qwen2.5-coder:7b
    pull_model qwen2.5-coder:3b
fi

########################################
# Final Summary
########################################

echo -e "\n----------------------------------------"
if [ "$changed" = true ] || [ "$FORCE_OVERWRITE" = true ]; then
    success "Host setup completed."
else
    success "Host already configured."
fi
