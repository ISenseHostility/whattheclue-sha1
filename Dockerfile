# WhatTheClue: one image for production and staging. Behaviour is controlled
# entirely by environment variables at run time; nothing environment-specific
# and no secret is baked in.
#
# The base images can be replaced with mirrors, for example when Docker Hub
# rate-limits anonymous pulls:
#   --build-arg NODE_IMAGE=public.ecr.aws/docker/library/node:22-alpine
#   --build-arg GO_IMAGE=public.ecr.aws/docker/library/golang:1.26-alpine
ARG NODE_IMAGE=node:22-alpine
ARG GO_IMAGE=golang:1.26-alpine
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot

# --- 1. Web interface -------------------------------------------------------
FROM ${NODE_IMAGE} AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web/ ./
# The static build is written to ../internal/webui/dist (see vite.config.ts).
RUN mkdir -p /src/internal/webui/dist && npm run build

# --- 2. Server --------------------------------------------------------------
FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=web /src/internal/webui/dist/ ./internal/webui/dist/
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILT=unknown
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.built=${BUILT}" \
      -o /out/whattheclue ./cmd/whattheclue

# --- 3. Runtime -------------------------------------------------------------
# Distroless static: CA certificates and a non-root user, no shell, no package
# manager. The binary is statically linked and embeds the web interface, the
# database migrations and the time zone database.
FROM ${RUNTIME_IMAGE}
ARG VERSION=dev
ARG COMMIT=unknown
LABEL org.opencontainers.image.title="WhatTheClue" \
      org.opencontainers.image.description="One mystery. Every day. Every guess counts." \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.licenses="UNLICENSED"
COPY --from=build /out/whattheclue /whattheclue
USER nonroot:nonroot
ENV APP_PORT=8080
EXPOSE 8080
# Readiness (database reachable, migrations applied) checked by the binary
# itself, since the image has no shell or curl.
HEALTHCHECK --interval=15s --timeout=5s --start-period=40s --retries=3 \
  CMD ["/whattheclue", "healthcheck"]
# SIGTERM starts a graceful shutdown: in-flight requests finish, background
# jobs release their leases (SHUTDOWN_GRACE_PERIOD, default 25s).
STOPSIGNAL SIGTERM
ENTRYPOINT ["/whattheclue"]
CMD ["serve"]
