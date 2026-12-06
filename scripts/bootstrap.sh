#!/usr/bin/env bash
#
# scripts/bootstrap.sh
#
# Bootstraps a parent repository using the shared agent-dev-env submodule.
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
# Pathing
########################################

SUBMODULE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PROJECT_DIR="$(pwd)"
SUBMODULE_REL="${SUBMODULE_DIR#"${PROJECT_DIR}/"}"

[[ "$PROJECT_DIR" == "$SUBMODULE_DIR" ]] && fail "Bootstrap must be run from the parent repository."

########################################
# Parse Arguments
########################################

MODE="symlink"
FORCE_OVERWRITE=false

while [[ $# -gt 0 ]]; do
    case "$1" in
        --copy)
            MODE="copy"
            shift
            ;;
        --symlink)
            MODE="symlink"
            shift
            ;;
        --force)
            FORCE_OVERWRITE=true
            info "Forcing overwrites..."
            shift
            ;;
        --help|-h)
            cat <<EOF
Usage: bootstrap.sh [options]

Options:
  --copy              Copy devcontainer instead of symlinking
  --symlink           Symlink devcontainer (default)
  --force             Force overwrite existing configurations / rebuild image
EOF
            exit 0
            ;;
        *)
            fail "Unknown option: $1"
            ;;
    esac
done

########################################
# Environment Variables
########################################

REQUIRED_VARS=("BRAVE_API_KEY")

for var in "${REQUIRED_VARS[@]}"; do
    if [[ -z "${!var:-}" ]]; then
        warn "Required environment variable '$var' is not set.
Please ensure it is defined in your .env file or set manually."
    fi
done

########################################
# Devcontainer guard
########################################

if [[ -n "${REMOTE_CONTAINERS:-}" ]] || [[ -n "${CODESPACES:-}" ]]; then
    fail "Devcontainer environment detected. Bootstrap must run on host."
fi

########################################
# Build agent-dev-env Image
########################################

command -v docker >/dev/null 2>&1 || fail "Docker not found. Please install Docker."
docker info >/dev/null 2>&1 || fail "Docker daemon is not reachable."

IMAGE_REGISTRY="${IMAGE_REGISTRY:-local}"
AGENT_IMAGE="${IMAGE_REGISTRY}/agent-dev-env:latest"
PROD_BASE_IMAGE="${PROD_BASE_IMAGE:-${IMAGE_REGISTRY}/web-deploy-base:latest}"

if [[ -z "$(docker images -q "${PROD_BASE_IMAGE}" 2>/dev/null)" ]]; then
    warn "Base image ${PROD_BASE_IMAGE} not found. Build web-deploy-env base first (e.g. run web-deploy-env/scripts/bootstrap.sh) or set PROD_BASE_IMAGE."
fi

if [[ "$FORCE_OVERWRITE" == true ]] || [[ -z "$(docker images -q "${AGENT_IMAGE}" 2>/dev/null)" ]]; then
    info "Building agent-dev-env image: ${AGENT_IMAGE}..."
    docker build -t "${AGENT_IMAGE}" \
      --build-arg IMAGE_REGISTRY="${IMAGE_REGISTRY}" \
      --build-arg PROD_BASE_IMAGE="${PROD_BASE_IMAGE}" \
      -f "${SUBMODULE_DIR}/.devcontainer/base/Dockerfile" \
      "${SUBMODULE_DIR}"
    success "Built agent-dev-env image."
else
    success "Agent image ${AGENT_IMAGE} already exists."
fi

########################################
# Install Devcontainers
########################################

SOURCE_TEMPLATES_DIR="$SUBMODULE_DIR/.devcontainer"
TARGET_DEVCONTAINER_DIR="$PROJECT_DIR/.devcontainer"

mkdir -p "$TARGET_DEVCONTAINER_DIR"
info "Installing all templates ($MODE)..."

for template_path in "$SOURCE_TEMPLATES_DIR"/*/; do
    template_name=$(basename "$template_path")
    target_path="$TARGET_DEVCONTAINER_DIR/$template_name"

    if [[ "$MODE" == "symlink" ]]; then
        # A real directory (e.g. from a previous --copy run) must be replaced
        # explicitly: `ln -sfn src dir` would create dir/src instead.
        if [[ -d "$target_path" && ! -L "$target_path" ]]; then
            if [[ "$FORCE_OVERWRITE" == "false" ]]; then
                warn "Skipping $template_name (directory exists, use --force to replace it with a symlink)."
                continue
            fi
            info "Replacing directory $target_path with a symlink..."
            rm -rf "$target_path"
        elif [[ -e "$target_path" && "$FORCE_OVERWRITE" == "false" ]]; then
            warn "Skipping $template_name (already exists, use --force to overwrite)."
            continue
        fi
        rel_target="../${SUBMODULE_REL}/.devcontainer/${template_name}"
        ln -sfn "$rel_target" "$target_path"
        success "Linked template: $template_name"
    else
        if [[ -d "$target_path" && "$FORCE_OVERWRITE" == "false" ]]; then
            warn "Skipping $template_name (already exists, use --force to overwrite)."
        else
            if [[ -e "$target_path" || -L "$target_path" ]]; then
                info "Replacing existing $target_path..."
                rm -rf "$target_path"
            fi
            cp -R "$template_path" "$target_path"
            success "Copied template: $template_name"
        fi
    fi
done

########################################
# Shared Agent Configuration
########################################

mkdir -p .opencode
if [[ -L .opencode/skills ]] && [[ "$(readlink .opencode/skills)" == "../${SUBMODULE_REL}/skills" ]]; then
    success "Skills symlink already correct."
elif [[ -e .opencode/skills ]]; then
    warn "Skipping .opencode/skills — not a symlink (custom skills detected)."
else
    ln -sfn "../${SUBMODULE_REL}/skills" .opencode/skills
    success "Linked shared skills."
fi

mkdir -p rules
if [[ ! -f AGENTS.md ]]; then
    cat > AGENTS.md <<'EOF'
# Project Agent Instructions
Describe the project architecture, conventions, workflows, and any
project-specific guidance for the coding agent.
EOF
    success "Created AGENTS.md."
fi

########################################
# .gitignore
########################################

touch .gitignore
# Only symlinked templates are ignored; --copy output is project-owned content.
if [[ "$MODE" == "symlink" ]]; then
    grep -qxF ".devcontainer/base" .gitignore || echo ".devcontainer/base" >> .gitignore
fi
grep -qxF ".opencode/skills" .gitignore || echo ".opencode/skills" >> .gitignore
success "Updated .gitignore."

########################################
# Final Summary
########################################

echo -e "\n----------------------------------------"
success "Bootstrap complete."
printf "  %-14s %s\n" "Devcontainer:" "$MODE (all templates)"
printf "  %-14s %s\n" "Skills:" "Shared (agent-dev-env)"
printf "  %-14s %s\n" "Rules:" "Project-owned (rules/)"
printf "  %-14s %s\n" "AGENTS.md:" "Project-owned"
