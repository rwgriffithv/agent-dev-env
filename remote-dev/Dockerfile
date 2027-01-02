# Remote dev shell image.
#
# Build stage compiles a static Go binary using the shared web-deploy-env Go
# build image (owned by web-deploy-env/docker/Dockerfile.go-build); the runtime
# stage derives from the agent-dev-env development image (built by
# agent-dev-env/scripts/bootstrap.sh) so the webapp and the shell share one
# container, one UID, and one workspace.
#
# The runtime user stays `developer`. The build stage creates developer-owned
# build directories and copies sources with developer ownership; the runtime
# copies run as root so the installed binary/entrypoint stay root-owned and the
# shell cannot replace them.

ARG IMAGE_REGISTRY=local
ARG GO_BUILD_IMAGE=web-deploy-go-build:latest
ARG REMOTE_DEV_BASE_IMAGE=local/agent-dev-env:latest

FROM ${IMAGE_REGISTRY}/${GO_BUILD_IMAGE} AS build
USER root
RUN install -d -m 0755 -o developer -g developer /src
USER developer
WORKDIR /src
COPY --chown=developer:developer go.mod go.sum ./
RUN go mod download
COPY --chown=developer:developer . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /tmp/remote-dev ./cmd/remote-dev

FROM ${REMOTE_DEV_BASE_IMAGE} AS runtime

WORKDIR /workspaces

USER root
# COPY --chmod sets the mode without a second layer that duplicates the files.
COPY --chmod=0755 --from=build /tmp/remote-dev /usr/local/bin/remote-dev
COPY --chmod=0755 entrypoint.sh /usr/local/bin/remote-dev-entrypoint

# The runtime intentionally inherits the agent image, so verify the shared
# toolchain and editor/agent Go tools are present in the image that serves the
# shell. This catches a stale or mismatched base image at build time.
RUN bash -lc 'go version && command -v gofmt gopls staticcheck golangci-lint govulncheck dlv air'

USER developer

EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/remote-dev-entrypoint"]
CMD ["serve"]
