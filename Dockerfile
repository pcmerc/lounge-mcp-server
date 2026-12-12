# Lounge (mcp-server) in a container. Built by docker-compose.yml; see the
# README's "Running with Docker Compose".
#   docker compose build
FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Static, no cgo: the MySQL driver and everything else are pure Go.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/mcp-server ./cmd/mcp-server

FROM alpine:3.21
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
COPY docker/entrypoint.sh /usr/local/bin/lounge-entrypoint
# Everything it keeps (keys, files, backups, certificates) lives in /data.
WORKDIR /data
VOLUME /data
USER lounge
ENTRYPOINT ["lounge-entrypoint"]
