#!/usr/bin/env bash
#
# scripts/lib/paths.sh (agent-dev-env)
#
# Function-only path helpers for agent-dev-env scripts. Source this file; it
# has no side effects.
#
# `resolve_parent_project` requires project-root.sh to be sourced first.

# Resolve the shared web-deploy-env library directory and verify the requested
# libraries exist. Prints the directory on success.
resolve_shared_lib_dir() {
    local submodule_dir="${1:?resolve_shared_lib_dir: submodule dir required}"
    shift
    local lib_dir="${submodule_dir}/../web-deploy-env/scripts/lib"
    local lib

    if [[ ! -d "$lib_dir" ]]; then
        printf 'web-deploy-env/scripts/lib not found next to agent-dev-env. Check out web-deploy-env as a sibling submodule.\n' >&2
        return 1
    fi
    for lib in "$@"; do
        if [[ ! -f "${lib_dir}/${lib}.sh" ]]; then
            printf 'Missing %s.sh in %s. Update the web-deploy-env submodule.\n' "$lib" "$lib_dir" >&2
            return 1
        fi
    done
    printf '%s' "$lib_dir"
}

# Resolve the parent project root from an invocation path. On a first run the
# compose file may not exist yet; project_root then falls back to the script
# directory, and the submodule's parent is the project root.
resolve_parent_project() {
    local script_path="${1:?resolve_parent_project: script path required}"
    local submodule_dir="${2:?resolve_parent_project: submodule dir required}"
    local project_dir

    project_dir="$(project_root "$script_path")"
    if [[ "$project_dir" == "$submodule_dir" || "$project_dir" == "$submodule_dir"/* ]]; then
        project_dir="$(dirname -- "$submodule_dir")"
    fi
    [[ -d "$project_dir" ]] || return 1
    printf '%s' "$project_dir"
}
