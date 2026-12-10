#!/usr/bin/env bash
#
# scripts/setup-host.sh
#
# Sets up a host environment to support the project's devcontainers.
#
set -euo pipefail

########################################
# State
########################################

changed=false

########################################
# Pathing and shared libraries
########################################

SUBMODULE_DIR="$(cd -- "$(dirname -- "$(readlink -f "${BASH_SOURCE[0]}")")/.." && pwd)"
# shellcheck source=lib/paths.sh
# shellcheck disable=SC1091
source "${SUBMODULE_DIR}/scripts/lib/paths.sh"
SHARED_LIB_DIR="$(resolve_shared_lib_dir "$SUBMODULE_DIR" project-root env logging docker host-guard)" || exit 1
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

PROJECT_DIR="$(resolve_parent_project "${BASH_SOURCE[0]}" "$SUBMODULE_DIR")" \
    || fail "Cannot resolve the parent project from '$SUBMODULE_DIR'."
pushd "$PROJECT_DIR" >/dev/null
trap 'popd >/dev/null 2>&1 || true' EXIT
load_env "${PROJECT_DIR}/.env"

########################################
# Parse Arguments
########################################

FORCE_OVERWRITE=false
INSTALL_OLLAMA=false
while [[ $# -gt 0 ]]; do
    case "$1" in
        --force)
            FORCE_OVERWRITE=true
            info "Forcing overwrites..."
            ;;
        --install-ollama)
            INSTALL_OLLAMA=true
            ;;
        -h|--help)
            cat <<EOF
Usage: setup-host.sh [options]

Options:
  --force           Re-apply configuration
  --install-ollama  Install/configure Ollama for devcontainer access (optional)
  -h, --help        Show this help

Notes:
  - Run on the host (not inside a devcontainer).
  - Ollama is optional. --install-ollama installs it with the official install
    script and, on systemd hosts, binds it to the Docker bridge gateway (for
    example 172.17.0.1:11434) so containers can reach it without exposing it on
    0.0.0.0 or the LAN.
  - No local models are downloaded. Pull the model you want yourself:
    ollama pull <model>
EOF
            exit 0
            ;;
        *)
            fail "Unknown argument: $1"
            ;;
    esac
    shift
done

########################################
# Host guard
########################################

require_host "Host setup"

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

    if [[ "$FORCE_OVERWRITE" == false ]] && dpkg -s "$pkg" >/dev/null 2>&1; then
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

require_docker
success "Docker installed and daemon reachable."

require_compose
success "Docker Compose v2 plugin available."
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
    info "Ollama not installed (optional). Re-run with --install-ollama for local models."
fi

# The Docker bridge gateway is the address containers use to reach the host.
# Binding Ollama there keeps it off 0.0.0.0 and off the LAN while remaining
# reachable from devcontainers (the local devcontainer maps
# host.docker.internal to this gateway). The address can change if Docker is
# recreated, so the script prints the resolved value.
ollama_bind_addr() {
    local addr=""
    addr="$(docker network inspect bridge --format '{{(index .IPAM.Config 0).Gateway}}' 2>/dev/null || true)"
    if [[ "$addr" == "<no value>" ]]; then
        addr=""
    fi
    if [[ -z "$addr" ]] && command -v ip >/dev/null 2>&1; then
        addr="$(ip -4 -o addr show docker0 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | head -n1)"
    fi
    printf '%s' "$addr"
}

# Configure Ollama service only when the operator opted in. Ollama has no
# authentication, so host-network exposure is never applied implicitly.
if command -v ollama >/dev/null; then
    if [[ "$INSTALL_OLLAMA" != true ]]; then
        info "Ollama detected; pass --install-ollama to configure host access for the devcontainer."
    elif ! command -v systemctl >/dev/null 2>&1; then
        warn "systemctl not available; skipping Ollama service configuration. Bind Ollama to the Docker bridge gateway yourself (never 0.0.0.0)."
    else
        OLLAMA_ADDR="$(ollama_bind_addr)"
        if [[ -z "$OLLAMA_ADDR" ]]; then
            warn "Could not determine the Docker bridge gateway; skipping Ollama service configuration."
        else
            OLLAMA_HOST_VALUE="${OLLAMA_ADDR}:11434"
            OVERRIDE="/etc/systemd/system/ollama.service.d/override.conf"
            if [[ "$FORCE_OVERWRITE" == false ]] && [[ -f "$OVERRIDE" ]] && grep -qF "OLLAMA_HOST=${OLLAMA_HOST_VALUE}" "$OVERRIDE"; then
                success "Ollama configuration already correct (${OLLAMA_HOST_VALUE})."
            else
                info "Configuring Ollama to listen on the Docker bridge (${OLLAMA_HOST_VALUE})..."
                sudo mkdir -p /etc/systemd/system/ollama.service.d
                # Ollama has no authentication. The bridge address is reachable
                # only from Docker networks, not the LAN. Never silently discard
                # operator-added settings: back up first.
                if [[ -f "$OVERRIDE" ]]; then
                    backup="${OVERRIDE}.bak.$(date +%Y%m%d%H%M%S)"
                    sudo cp -a "$OVERRIDE" "$backup"
                    warn "Backed up existing Ollama override to $backup."
                fi
                cat <<EOF | sudo tee "$OVERRIDE" >/dev/null
[Service]
Environment="OLLAMA_HOST=${OLLAMA_HOST_VALUE}"
EOF
                sudo systemctl daemon-reload
                changed=true
            fi

            if ! systemctl is-active --quiet ollama || [[ "$changed" == true ]]; then
                info "Restarting Ollama service..."
                sudo systemctl enable --now ollama
                sudo systemctl restart ollama
            fi
        fi
    fi
fi

########################################
# Final Summary
########################################

echo -e "\n----------------------------------------"
if [[ "$changed" == true ]] || [[ "$FORCE_OVERWRITE" == true ]]; then
    success "Host setup completed."
else
    success "Host already configured."
fi
