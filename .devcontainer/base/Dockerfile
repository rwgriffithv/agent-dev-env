# Define the registry, defaults to local
ARG IMAGE_REGISTRY=local

# Define the base image path, which defaults to the registry + image name
ARG PROD_BASE_IMAGE=${IMAGE_REGISTRY}/web-deploy-base:latest

# Use the chained variable
FROM ${PROD_BASE_IMAGE}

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
    shellcheck \
    openssh-client \
    sudo \
    libglib2.0-0 \
    libnss3 \
    libatk1.0-0 \
    libatk-bridge2.0-0 \
    libcups2 \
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
    libasound2 \
    && rm -rf /var/lib/apt/lists/*

# Create a dedicated development user if needed
RUN if ! getent group developer >/dev/null; then \
    groupadd -g 1000 developer; \
    fi \
    && if ! id -u developer >/dev/null 2>&1; then \
    useradd -m -u 1000 -g developer -s /bin/bash developer; \
    fi

RUN npm install -g "@opencode/cli@${OPENCODE_VERSION}"

RUN install -m 0755 -d /etc/apt/keyrings \
    && curl -fsSL https://dl.google.com/linux/linux_signing_key.pub -o /etc/apt/keyrings/google-chrome.asc \
    && chmod a+r /etc/apt/keyrings/google-chrome.asc \
    && echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/google-chrome.asc] https://dl.google.com/linux/chrome/deb/ stable main" > /etc/apt/sources.list.d/google-chrome.list \
    && apt-get update \
    && apt-get install -y --no-install-recommends google-chrome-stable \
    && rm -rf /var/lib/apt/lists/*

RUN mkdir -p \
    /workspaces \
    /home/developer/.config/opencode

RUN chown -R developer:developer \
    /workspaces \
    /home/developer

USER developer
