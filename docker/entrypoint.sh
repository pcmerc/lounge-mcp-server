#!/bin/sh
# Starts the Lounge in the container, in one of three ways (LOUNGE_HTTPS):
#   auto   HTTPS on 8443 with its own local certificate authority (-tls-auto),
#          previews of bots' websites on 8444, and 8080 redirecting to HTTPS
#   proxy  plain HTTP on 8080, only for the Caddy container in front, which
#          does HTTPS for LOUNGE_DOMAIN
#   local  plain HTTP on 8080, for trying it on this machine only (compose
#          publishes it on 127.0.0.1)
# Everything it keeps goes in /data. Extra flags: LOUNGE_ARGS.
set -eu
umask 077
mkdir -p /data/keys /data/media /data/backups /data/tls /data/lounge-data

set -- -mode http -ui \
  -data-dir /data/lounge-data -media-dir /data/media -backup-dir /data/backups -tls-dir /data/tls \
  -secret-key-file /data/keys/lounge-secret-key -session-key-file /data/keys/lounge-session-key \
  -api-key-file /data/keys/mcp-api-key

case "${LOUNGE_HTTPS:-auto}" in
  auto)
    set -- "$@" -addr :8443 -tls-auto -http-redirect :8080 -preview-addr :8444
    [ -n "${LOUNGE_HOSTS:-}" ] && set -- "$@" -tls-hosts "$LOUNGE_HOSTS" -allowed-hosts "$LOUNGE_HOSTS"
    ;;
  proxy)
    : "${LOUNGE_DOMAIN:?set LOUNGE_DOMAIN (the name Caddy serves) in .env}"
    : "${LOUNGE_PROXY_IP:?set LOUNGE_PROXY_IP (the Caddy container's address)}"
    set -- "$@" -addr :8080 -trusted-proxy "$LOUNGE_PROXY_IP" -secure-cookies \
      -allowed-hosts "$LOUNGE_DOMAIN" -passkey-origin "https://$LOUNGE_DOMAIN"
    ;;
  local)
    set -- "$@" -addr :8080 -insecure-http
    ;;
  *)
    echo "LOUNGE_HTTPS must be auto, proxy or local (got \"$LOUNGE_HTTPS\")" >&2
    exit 2
    ;;
esac

# Media and backups may be on a network share the host mounts
# (docker-compose.storage.yml): say so early if the Lounge can't write there.
for d in /data/media /data/backups; do
  if ! ( : > "$d/.lounge-write-check" ) 2>/dev/null; then
    echo "note: the Lounge (uid $(id -u)) can't write to $d. If it's a network share, mount it owned by uid 10001 (see docker-compose.storage.yml)." >&2
  else
    rm -f "$d/.lounge-write-check"
  fi
done

# Code sessions (profile "code"): the Docker-in-Docker engine's client
# certificate must be readable by this user.
if [ -f /docker-certs/key.pem ] && [ ! -r /docker-certs/key.pem ]; then
  echo "note: /docker-certs/key.pem isn't readable by the Lounge (uid $(id -u)); code sessions can't reach the engine." >&2
  echo "      The \"code\" profile's engine: docker compose exec docker chmod 0644 /certs/client/key.pem" >&2
  echo "      An engine on a VM (CODE_ENGINE_CERTS): sudo chown -R $(id -u) <that folder> on this host" >&2
fi

# shellcheck disable=SC2086 # LOUNGE_ARGS is a list of flags
exec mcp-server "$@" ${LOUNGE_ARGS:-}
