# Agent development environment. Inherits the shared development base from
# web-deploy-env (Node/TypeScript runtime plus the Go toolchain and native
# build dependencies) and adds agentic tooling only. Development-only: this
# image is never part of a deployment.

# Define the registry, defaults to local
ARG IMAGE_REGISTRY=local

# Development base image provided by web-deploy-env. The name is
# registry-relative: IMAGE_REGISTRY is the single prefix (matching
# web-deploy-env).
ARG AGENT_DEV_BASE_IMAGE=web-deploy-dev-base:latest

FROM ${IMAGE_REGISTRY}/${AGENT_DEV_BASE_IMAGE}

ARG OPENCODE_VERSION=2.4.5

ENV \
    NPM_CONFIG_UPDATE_NOTIFIER=false \
    NPM_CONFIG_FUND=false

USER root

RUN apt-get update && apt-get install -y --no-install-recommends \
    git \
    curl \
    ca-certificates \
    sqlite3 \
    tmux \
    shellcheck \
    openssh-client \
    sudo \
    libglib2.0-0t64 \
    libnss3 \
    libatk1.0-0t64 \
    libatk-bridge2.0-0t64 \
    libcups2t64 \
    libdrm2 \
    libxkbcommon0 \
    libxcomposite1 \
    libxdamage1 \
    libxext6 \
    libxfixes3 \
    libxrandr2 \
    libgbm1 \
    libpango-1.0-0 \
    libcairo2 \
    libasound2t64 \
    && rm -rf /var/lib/apt/lists/*

# Create a dedicated development user if needed
RUN if ! getent group developer >/dev/null; then \
    groupadd -g 1000 developer; \
    fi \
    && if ! id -u developer >/dev/null 2>&1; then \
    useradd -m -u 1000 -g developer -s /bin/bash developer; \
    fi

RUN npm install -g "@opencode/cli@${OPENCODE_VERSION}" \
    && npm cache clean --force \
    && rm -rf \
        /usr/local/lib/node_modules/@opencode/cli/node_modules/@opencode/cli-linux-x64-musl \
        /usr/local/lib/node_modules/@opencode/cli/node_modules/@opencode/cli-linux-x64-baseline-musl

# Editor/agent-facing Go tools. The Go toolchain itself comes from the
# web-deploy-env development base; only tooling that serves the agent or
# editor belongs here. Versions are pinned; bump intentionally and rebuild.
#
# One `go install` per tool: a combined invocation fails when two requested
# tools resolve the same module to different versions (gopls embeds
# honnef.co/go/tools, so `staticcheck@v0.8.2` conflicts with it).
RUN GOBIN=/usr/local/bin go install golang.org/x/tools/gopls@v0.24.0 \
    && GOBIN=/usr/local/bin go install honnef.co/go/tools/cmd/staticcheck@v0.8.2 \
    && GOBIN=/usr/local/bin go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 \
    && GOBIN=/usr/local/bin go install golang.org/x/vuln/cmd/govulncheck@v1.10.0 \
    && GOBIN=/usr/local/bin go install github.com/go-delve/delve/cmd/dlv@v1.27.2 \
    && GOBIN=/usr/local/bin go install github.com/air-verse/air@v1.67.4 \
    && go version \
    && rm -rf "$(go env GOCACHE)" "$(go env GOMODCACHE)" \
    && chown -R developer:developer "$(go env GOPATH)"

# Verify the login-shell PATH too: /etc/profile resets PATH before profile.d,
# so this catches a missing dev-base profile entry before publishing the image.
RUN bash -lc 'go version && command -v gofmt gopls staticcheck golangci-lint govulncheck dlv air'

RUN install -m 0755 -d /etc/apt/keyrings \
    && curl -fsSL https://dl.google.com/linux/linux_signing_key.pub -o /etc/apt/keyrings/google-chrome.asc \
    && chmod a+r /etc/apt/keyrings/google-chrome.asc \
    && echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/google-chrome.asc] https://dl.google.com/linux/chrome/deb/ stable main" > /etc/apt/sources.list.d/google-chrome.list \
    && apt-get update \
    && apt-get install -y --no-install-recommends google-chrome-stable \
    && rm -rf /var/lib/apt/lists/*

RUN mkdir -p \
    /workspaces \
    /home/developer/.config/opencode \
    /home/developer/.local/share/opencode \
    /home/developer/.local/state/opencode \
    && chown -R developer:developer \
    /workspaces \
    /home/developer/.config \
    /home/developer/.local \
    && install -d -m 0700 -o developer -g developer /tmp/opencode

USER developer
