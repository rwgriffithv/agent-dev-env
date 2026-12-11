#!/usr/bin/env bash
#
# scripts/bootstrap.sh
#
# Bootstraps a parent repository using the shared agent-dev-env submodule.
#
set -euo pipefail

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

# Resolve the project root even when invoked from a subdirectory. On a first
# run the compose file may not exist yet; the helper then falls back to the
# script directory, and the submodule's parent is the project root.
PROJECT_DIR="$(resolve_parent_project "${BASH_SOURCE[0]}" "$SUBMODULE_DIR")" \
    || fail "Cannot resolve the parent repository from '$SUBMODULE_DIR'."
SUBMODULE_REL="${SUBMODULE_DIR#"${PROJECT_DIR}/"}"

[[ "$PROJECT_DIR" != "$SUBMODULE_DIR" ]] || fail "Bootstrap must be run from the parent repository."
pushd "$PROJECT_DIR" >/dev/null
trap 'popd >/dev/null 2>&1 || true' EXIT

# Shell environment wins over .env (see env-standards.md). Remember whether the
# devcontainer build inputs came from the shell: ${localEnv:...} in
# devcontainer.json cannot see .env, only the host process environment.
shell_image_registry="${IMAGE_REGISTRY:-}"
shell_agent_dev_base_image="${AGENT_DEV_BASE_IMAGE:-}"
load_env "${PROJECT_DIR}/.env"
if [[ -z "$shell_image_registry" && -n "${IMAGE_REGISTRY:-}" ]]; then
    warn "IMAGE_REGISTRY=${IMAGE_REGISTRY} comes from .env, not this shell. The devcontainer build reads only the host shell environment; export it before reopening the container: export IMAGE_REGISTRY=${IMAGE_REGISTRY}"
fi
if [[ -z "$shell_agent_dev_base_image" && -n "${AGENT_DEV_BASE_IMAGE:-}" ]]; then
    warn "AGENT_DEV_BASE_IMAGE=${AGENT_DEV_BASE_IMAGE} comes from .env, not this shell. Export it before reopening the container: export AGENT_DEV_BASE_IMAGE=${AGENT_DEV_BASE_IMAGE}"
fi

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
                      (never overwrites env files)
EOF
            exit 0
            ;;
        *)
            fail "Unknown option: $1"
            ;;
    esac
done

########################################
# Host guard
########################################

require_host "Bootstrap"

require_docker

########################################
# Build agent-dev-env Image
########################################

IMAGE_REGISTRY="${IMAGE_REGISTRY:-local}"
AGENT_IMAGE="${IMAGE_REGISTRY}/agent-dev-env:latest"
AGENT_DEV_BASE_IMAGE="${AGENT_DEV_BASE_IMAGE:-web-deploy-dev-base:latest}"
AGENT_DEV_BASE_REF="${IMAGE_REGISTRY}/${AGENT_DEV_BASE_IMAGE}"

require_image "$AGENT_DEV_BASE_REF" "Run web-deploy-env/scripts/bootstrap.sh first, or set AGENT_DEV_BASE_IMAGE to an image you already built."

# Follow the shared Node runtime pin so a runtime bump invalidates the agent
# image instead of silently reusing an existing :latest build.
NODE_DOCKERFILE="${SUBMODULE_DIR}/../web-deploy-env/Dockerfile.ts-base"
if [[ ! -f "$NODE_DOCKERFILE" ]]; then
    fail "Cannot read the Node runtime pin: ${NODE_DOCKERFILE} not found. Check out web-deploy-env as a sibling submodule."
fi
NODE_VERSION="$(sed -nE 's/^ARG NODE_VERSION=([^[:space:]]+).*$/\1/p' "$NODE_DOCKERFILE" | head -n 1)"
if [[ -z "$NODE_VERSION" ]]; then
    fail "Cannot read NODE_VERSION from ${NODE_DOCKERFILE}."
fi
AGENT_VERSIONED_IMAGE="${IMAGE_REGISTRY}/agent-dev-env:node-${NODE_VERSION}"

if [[ "$FORCE_OVERWRITE" == true ]] || ! image_exists "$AGENT_VERSIONED_IMAGE"; then
    info "Building agent-dev-env image: ${AGENT_IMAGE} (node-${NODE_VERSION})..."
    docker build -t "${AGENT_VERSIONED_IMAGE}" \
      --build-arg IMAGE_REGISTRY="${IMAGE_REGISTRY}" \
      --build-arg AGENT_DEV_BASE_IMAGE="${AGENT_DEV_BASE_IMAGE}" \
      -f "${SUBMODULE_DIR}/.devcontainer/base/Dockerfile" \
      "${SUBMODULE_DIR}"
    docker tag "${AGENT_VERSIONED_IMAGE}" "${AGENT_IMAGE}"
    success "Built agent-dev-env image."
else
    docker tag "${AGENT_VERSIONED_IMAGE}" "${AGENT_IMAGE}"
    success "Agent image ${AGENT_IMAGE} is current (node-${NODE_VERSION})."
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
        rel_target="../${SUBMODULE_REL}/.devcontainer/${template_name}"
        # A symlink is toolkit-owned: converge it to the expected target without
        # --force. A real directory/file is project-owned and needs --force.
        if [[ -L "$target_path" ]]; then
            if [[ "$(readlink "$target_path")" == "$rel_target" ]]; then
                success "Template already linked: $template_name"
                continue
            fi
            rm -f "$target_path"
        elif [[ -d "$target_path" ]]; then
            if [[ "$FORCE_OVERWRITE" == "false" ]]; then
                warn "Skipping $template_name (directory exists, use --force to replace it with a symlink)."
                continue
            fi
            info "Replacing directory $target_path with a symlink..."
            rm -rf "$target_path"
        elif [[ -e "$target_path" ]]; then
            if [[ "$FORCE_OVERWRITE" == "false" ]]; then
                warn "Skipping $template_name (already exists, use --force to overwrite)."
                continue
            fi
            rm -rf "$target_path"
        fi
        ln -sfn "$rel_target" "$target_path"
        success "Linked template: $template_name"
    else
        # A symlink is toolkit-owned, so --copy replaces it without --force.
        # A real directory/file is project-owned and needs --force.
        if [[ -L "$target_path" ]]; then
            rm -f "$target_path"
        elif [[ -d "$target_path" && "$FORCE_OVERWRITE" == "false" ]]; then
            warn "Skipping $template_name (directory exists, use --force to overwrite)."
            continue
        elif [[ -e "$target_path" && "$FORCE_OVERWRITE" == "false" ]]; then
            warn "Skipping $template_name (already exists, use --force to overwrite)."
            continue
        elif [[ -e "$target_path" ]]; then
            info "Replacing existing $target_path..."
            rm -rf "$target_path"
        fi
        cp -R "$template_path" "$target_path"
        success "Copied template: $template_name"
    fi
done

########################################
# Remote Dev Script (optional)
########################################

REMOTE_DEV_SCRIPT="${SUBMODULE_DIR}/scripts/remote-dev.sh"
if [[ -f "$REMOTE_DEV_SCRIPT" ]]; then
    remote_dev_target="$PROJECT_DIR/remote-dev.sh"
    if [[ -L "$remote_dev_target" || ! -e "$remote_dev_target" ]]; then
        ln -sfn "${SUBMODULE_REL}/scripts/remote-dev.sh" "$remote_dev_target"
        chmod +x "$REMOTE_DEV_SCRIPT"
        success "Linked remote-dev.sh (optional remote shell)."
    else
        warn "Skipping remote-dev.sh (project-owned file exists)."
    fi
fi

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
grep -qxF ".opencode-state" .gitignore || echo ".opencode-state" >> .gitignore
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
