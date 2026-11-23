# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:26-alpine AS web-builder
WORKDIR /src/web

COPY web/package.json web/package-lock.json ./
RUN npm ci

# The generated Angular API client reads the OpenAPI document during prebuild.
COPY docs /src/docs
COPY web ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS go-builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
COPY --from=web-builder /src/internal/webui/dist ./internal/webui/dist

ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -buildvcs=false -ldflags="-s -w" \
    -o /out/book-catalog ./cmd/book-catalog

FROM ghcr.io/linuxserver/baseimage-alpine:3.24 AS runtime

ENV BOOKCATALOG_HTTP_HOST=0.0.0.0 \
    BOOKCATALOG_HTTP_PORT=8080 \
    BOOKCATALOG_DATA_DIR=/data \
    BOOKCATALOG_CACHE_DIR=/cache \
    PUID=1000 \
    PGID=1000 \
    LSIO_FIRST_PARTY=false

# Keep generated container internals in the clean build rather than in Git.
RUN <<EOF
set -eu
apk add --no-cache ca-certificates tzdata
mkdir -p \
    /data \
    /cache \
    /library \
    /etc/s6-overlay/s6-rc.d/init-adduser \
    /etc/s6-overlay/s6-rc.d/init-book-catalog-config/dependencies.d \
    /etc/s6-overlay/s6-rc.d/init-config-end/dependencies.d \
    /etc/s6-overlay/s6-rc.d/svc-book-catalog/dependencies.d \
    /etc/s6-overlay/s6-rc.d/user/contents.d

cat > /etc/s6-overlay/s6-rc.d/init-book-catalog-config/run <<'SCRIPT'
#!/usr/bin/with-contenv bash
# shellcheck shell=bash
set -e

mkdir -p /data /cache
chown -R abc:abc /data /cache
SCRIPT

cat > /etc/s6-overlay/s6-rc.d/svc-book-catalog/run <<'SCRIPT'
#!/usr/bin/with-contenv bash
# shellcheck shell=bash

exec s6-setuidgid abc /usr/local/bin/book-catalog
SCRIPT

cat > /etc/s6-overlay/s6-rc.d/init-adduser/branding <<'BRANDING'
───────────────────────────────────────
Book Catalog
Self-hosted book and comic library
───────────────────────────────────────
BRANDING

printf '%s\n' 'oneshot' > /etc/s6-overlay/s6-rc.d/init-book-catalog-config/type
printf '%s\n' '/etc/s6-overlay/s6-rc.d/init-book-catalog-config/run' > /etc/s6-overlay/s6-rc.d/init-book-catalog-config/up
printf '%s\n' 'longrun' > /etc/s6-overlay/s6-rc.d/svc-book-catalog/type
touch \
    /etc/s6-overlay/s6-rc.d/init-book-catalog-config/dependencies.d/init-config \
    /etc/s6-overlay/s6-rc.d/init-config-end/dependencies.d/init-book-catalog-config \
    /etc/s6-overlay/s6-rc.d/svc-book-catalog/dependencies.d/init-services \
    /etc/s6-overlay/s6-rc.d/user/contents.d/init-book-catalog-config \
    /etc/s6-overlay/s6-rc.d/user/contents.d/svc-book-catalog
chmod 0755 \
    /etc/s6-overlay/s6-rc.d/init-book-catalog-config/run \
    /etc/s6-overlay/s6-rc.d/svc-book-catalog/run
EOF

COPY --from=go-builder --chmod=0755 /out/book-catalog /usr/local/bin/book-catalog

EXPOSE 8080
VOLUME ["/data", "/cache"]
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD ["/usr/local/bin/book-catalog", "healthcheck", "-timeout=4s"]

# The base image keeps /init as entrypoint. Its init-adduser stage applies
# PUID/PGID to abc; svc-book-catalog then runs the server as that user.
