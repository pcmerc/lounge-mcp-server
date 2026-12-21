# Lounge (mcp-server) in a container. Built by docker-compose.yml; see the
# README's "Running with Docker Compose".
#   docker compose build
# The Go stage runs on the machine building, and compiles for the platform
# asked for (docker buildx build --platform linux/arm64): no emulation needed.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
# git: the version comes from the checkout's tags (.git is in the build
# context for this, and stays in this stage).
RUN apk add --no-cache git
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Without a git checkout (a source download), give the version:
#   docker compose build --build-arg LOUNGE_VERSION=0.70.0
ARG LOUNGE_VERSION=
ARG TARGETOS TARGETARCH
# git describe rather than go build's own stamping, which would call the
# build "dirty" for the files .dockerignore leaves out. Static, no cgo: the
# MySQL driver and everything else are pure Go.
# A source download from GitHub has no .git: the version then comes from
# cmd/mcp-server/archive-version.txt, which GitHub fills in.
RUN v="${LOUNGE_VERSION:-$(git describe --tags --match 'v[0-9]*.[0-9]*.[0-9]*' 2>/dev/null || true)}" \
 && if [ -z "$v" ] && grep -q 'Format:' cmd/mcp-server/archive-version.txt; then \
      echo "warning: no version found (no git tags, and not a source download from GitHub); the server will report 'dev'. Set it with --build-arg LOUNGE_VERSION=x.y.z" >&2; fi \
 && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -buildvcs=false -trimpath -ldflags="-s -w -X main.versionOverride=$v" -o /out/mcp-server ./cmd/mcp-server

# The image that ships. Keep it on a supported Alpine release: it reads
# untrusted PDFs and photos with C programs (poppler, libheif).
FROM alpine:3.25 AS runtime
# Optional: iPhone (HEIC) photos, converted to JPEG when they arrive
# (docker compose build --build-arg LOUNGE_HEIC=1). Off by default: HEIC
# decoders are large C programs reading untrusted files. Admins also have to
# allow HEIC under Document types.
ARG LOUNGE_HEIC=0
# ca-certificates: model APIs, sign-in providers; tzdata: scheduled posts in
# local time (set TZ); wget: the health check; poppler-utils: pdftotext
# reads PDFs, pdftoppm shows scanned pages to a vision model.
RUN apk add --no-cache ca-certificates tzdata wget poppler-utils \
 && if [ "$LOUNGE_HEIC" = "1" ]; then apk add --no-cache libheif-tools libde265; fi \
 && adduser -D -H -u 10001 lounge \
 && mkdir -p /data && chown lounge:lounge /data
COPY --from=build /out/mcp-server /usr/local/bin/mcp-server
# GNU GPL, version 3 or later (the source: the image's
# org.opencontainers.image.source label, or the README).
COPY LICENSE /usr/share/licenses/lounge/LICENSE
LABEL org.opencontainers.image.licenses="GPL-3.0-or-later"
COPY docker/entrypoint.sh /usr/local/bin/lounge-entrypoint
# Everything it keeps (keys, files, backups, certificates) lives in /data.
WORKDIR /data
VOLUME /data
USER lounge
ENTRYPOINT ["lounge-entrypoint"]
