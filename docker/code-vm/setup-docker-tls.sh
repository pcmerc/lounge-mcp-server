#!/usr/bin/env bash
# Sets up Docker on a separate VM as the Lounge's code-sessions engine,
# reachable only over TLS with a client certificate (mutual TLS).
#
# Run it ON THE VM, as root, after installing Docker Engine:
#   sudo ./setup-docker-tls.sh --name codevm.lan --ip 192.168.1.50 --allow 192.168.1.20
#
#   --name NAME     a name the Lounge uses for the VM (repeatable)
#   --ip ADDR       an address the Lounge uses for the VM (repeatable); the
#                   engine listens on the first one (not on every address)
#   --allow ADDR    the Lounge host's address: with ufw, only it may connect
#                   to port 2376 (repeatable)
#   --port N        the TLS port (default 2376)
#   --days N        how long the server and client certificates last (825)
#   --certs-only    only make the certificates (into --out), change nothing else
#   --out DIR       where the Lounge's client bundle goes (./lounge-client-certs)
#
# It makes a certificate authority (its key stays on the VM, readable only by
# root, for renewing), a server certificate for the names and addresses
# given, and one client certificate for the Lounge. Docker then accepts only
# clients with a certificate from that CA. Copy the bundle (ca.pem, cert.pem,
# key.pem) to the Lounge host: see the README's "Code sessions on a separate VM".
set -euo pipefail
umask 077

names=() ips=() allow=() port=2376 days=825 certs_only=0 out="./lounge-client-certs"
while [ $# -gt 0 ]; do
  case "$1" in
    --name) names+=("$2"); shift 2 ;;
    --ip) ips+=("$2"); shift 2 ;;
    --allow) allow+=("$2"); shift 2 ;;
    --port) port="$2"; shift 2 ;;
    --days) days="$2"; shift 2 ;;
    --out) out="$2"; shift 2 ;;
    --certs-only) certs_only=1; shift ;;
    -h|--help) sed -n '2,/^[^#]/{/^#/p}' "$0"; exit 0 ;;   # the comment at the top
    *) echo "unknown option: $1 (see --help)" >&2; exit 2 ;;
  esac
done
[ ${#ips[@]} -gt 0 ] || { echo "give at least one --ip: the address the Lounge reaches this VM on" >&2; exit 2; }
[[ "$port" =~ ^[0-9]+$ ]] || { echo "--port must be a number" >&2; exit 2; }
[[ "$days" =~ ^[0-9]+$ ]] || { echo "--days must be a number" >&2; exit 2; }
command -v openssl >/dev/null || { echo "openssl is needed" >&2; exit 1; }

if [ "$certs_only" = 1 ]; then
  tls="$out/vm-side"
else
  [ "$(id -u)" = 0 ] || { echo "run as root (sudo), or use --certs-only" >&2; exit 1; }
  command -v dockerd >/dev/null || { echo "install Docker Engine first: https://docs.docker.com/engine/install/" >&2; exit 1; }
  tls=/etc/docker/tls
fi
mkdir -p "$tls" "$out"
chmod 700 "$tls"

# The certificate authority: made once, reused when renewing.
if [ ! -f "$tls/ca-key.pem" ]; then
  openssl genrsa -out "$tls/ca-key.pem" 4096 2>/dev/null
  openssl req -new -x509 -days 3650 -sha256 -key "$tls/ca-key.pem" -subj "/CN=Lounge code-sessions CA" -out "$tls/ca.pem"
fi
chmod 400 "$tls/ca-key.pem"; chmod 444 "$tls/ca.pem"

# The engine's certificate, for the names and addresses the Lounge uses.
san=""
for n in "${names[@]+"${names[@]}"}"; do san="${san:+$san,}DNS:$n"; done
for a in "${ips[@]}"; do san="${san:+$san,}IP:$a"; done
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
openssl genrsa -out "$tls/server-key.pem" 4096 2>/dev/null
openssl req -new -sha256 -key "$tls/server-key.pem" -subj "/CN=${names[0]:-${ips[0]}}" -out "$work/server.csr"
printf 'subjectAltName = %s\nextendedKeyUsage = serverAuth\n' "$san" > "$work/server.ext"
openssl x509 -req -days "$days" -sha256 -in "$work/server.csr" -CA "$tls/ca.pem" -CAkey "$tls/ca-key.pem" \
  -CAcreateserial -extfile "$work/server.ext" -out "$tls/server-cert.pem" 2>/dev/null
chmod 400 "$tls/server-key.pem"; chmod 444 "$tls/server-cert.pem"

# The Lounge's client certificate.
openssl genrsa -out "$out/key.pem" 4096 2>/dev/null
openssl req -new -sha256 -key "$out/key.pem" -subj "/CN=lounge" -out "$work/client.csr"
printf 'extendedKeyUsage = clientAuth\n' > "$work/client.ext"
openssl x509 -req -days "$days" -sha256 -in "$work/client.csr" -CA "$tls/ca.pem" -CAkey "$tls/ca-key.pem" \
  -CAcreateserial -extfile "$work/client.ext" -out "$out/cert.pem" 2>/dev/null
cp "$tls/ca.pem" "$out/ca.pem"
chmod 600 "$out/key.pem"; chmod 644 "$out/cert.pem" "$out/ca.pem"
openssl verify -CAfile "$tls/ca.pem" "$tls/server-cert.pem" "$out/cert.pem" >/dev/null

if [ "$certs_only" = 1 ]; then
  echo "Certificates made in $out (the engine's side in $tls). Nothing else changed."
  exit 0
fi

# Docker: listen on the local socket and on the first --ip with TLS, and
# accept only clients with a certificate from this CA. "icc": false: session
# containers on the bridge network can't reach each other's (someone else's
# dev server, say); the Lounge only uses the Docker API. An "icc" already in
# daemon.json is kept.
listen="tcp://${ips[0]}:$port"
conf=/etc/docker/daemon.json
want=$(cat <<JSON
{"hosts": ["unix:///var/run/docker.sock", "$listen"], "tls": true, "tlsverify": true,
 "tlscacert": "$tls/ca.pem", "tlscert": "$tls/server-cert.pem", "tlskey": "$tls/server-key.pem",
 "icc": false}
JSON
)
if [ -s "$conf" ] && grep -q "\"$tls/ca.pem\"" "$conf" && grep -q "\"$listen\"" "$conf"; then
  # Set up before (renewing): keep it as it is, adding "icc" if it's missing.
  if grep -q '"icc"' "$conf"; then
    cp "$conf" "$work/daemon.json"
  elif command -v jq >/dev/null; then
    cp "$conf" "$conf.bak.$(date +%s)"
    jq '. + {"icc": false}' "$conf" > "$work/daemon.json"
  else
    cp "$conf" "$work/daemon.json"
    echo "note: add \"icc\": false to $conf (or install jq and run this again), so sessions can't reach each other's containers." >&2
  fi
elif [ -s "$conf" ]; then
  command -v jq >/dev/null || { echo "$conf already has settings: install jq to merge, or add these yourself:" >&2; echo "$want" >&2; exit 1; }
  cp "$conf" "$conf.bak.$(date +%s)"
  jq -s '.[0] as $old | $old * .[1] * (if $old | has("icc") then {icc: $old.icc} else {} end)' "$conf" <(echo "$want") > "$work/daemon.json"
else
  echo "$want" > "$work/daemon.json"
fi
install -m 644 "$work/daemon.json" "$conf"

# systemd starts dockerd with -H fd://, which clashes with "hosts" above.
mkdir -p /etc/systemd/system/docker.service.d
cat > /etc/systemd/system/docker.service.d/lounge-tls.conf <<'UNIT'
[Service]
ExecStart=
ExecStart=/usr/bin/dockerd --containerd=/run/containerd/containerd.sock
UNIT
systemctl daemon-reload
systemctl restart docker

if [ ${#allow[@]} -gt 0 ]; then
  if command -v ufw >/dev/null; then
    for a in "${allow[@]}"; do ufw allow from "$a" to any port "$port" proto tcp comment "Lounge code sessions" >/dev/null; done
    ufw deny "$port/tcp" >/dev/null || true
    echo "ufw: port $port only from ${allow[*]}."
  else
    echo "note: no ufw here; allow port $port only from ${allow[*]} in your firewall." >&2
  fi
else
  echo "note: limit port $port to the Lounge host in your firewall (or rerun with --allow)." >&2
fi

echo
echo "Docker now listens on $listen with TLS, for clients with a certificate from this CA."
echo "Copy $out (ca.pem, cert.pem, key.pem) to the Lounge host, e.g.:"
echo "  scp -r $out lounge-host:/path/to/lounge-mcp-server/code-vm-certs"
echo "then delete it here: rm -rf $out"
