# Remote dev shell image.
#
# Build stage compiles a static Go binary; the runtime stage derives from the
# agent-dev-env development image (built by agent-dev-env/scripts/bootstrap.sh)
# so the webapp and the shell share one container, one UID, and one workspace.
#
# The runtime user stays `developer`. Only the build copies run as root, and the
# installed binary/entrypoint are root-owned so the shell cannot replace them.

ARG GO_IMAGE=golang:1.27.4-bookworm
ARG REMOTE_DEV_BASE_IMAGE=local/agent-dev-env:latest

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/remote-dev ./cmd/remote-dev

FROM ${REMOTE_DEV_BASE_IMAGE} AS runtime

WORKDIR /workspaces

USER root
# COPY --chmod sets the mode without a second layer that duplicates the files.
COPY --chmod=0755 --from=build /out/remote-dev /usr/local/bin/remote-dev
COPY --chmod=0755 entrypoint.sh /usr/local/bin/remote-dev-entrypoint

USER developer

EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/remote-dev-entrypoint"]
CMD ["serve"]
