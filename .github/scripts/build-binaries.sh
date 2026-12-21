#!/usr/bin/env bash
# Builds the programs attached to a release: one archive per system, each
# with the program, the README, its LICENSE (GNU GPLv3 or later) and the
# licenses of the code compiled into it, plus SHA256SUMS. Run by the
# release workflow; also works locally:
#
#   .github/scripts/build-binaries.sh 0.70.0            # into ./dist
#   SRC=../checkout-of-v0.69.4 .github/scripts/build-binaries.sh 0.69.4 /tmp/out
#
# SRC is the source tree to build (default: this checkout), so the workflow
# can build an old tag with today's script. TARGETS limits the systems.
set -euo pipefail

version=${1:?usage: build-binaries.sh VERSION [OUTDIR]}
version=${version#v}
out=$(mkdir -p "${2:-dist}" && cd "${2:-dist}" && pwd)
src=$(cd "${SRC:-.}" && pwd)
# The Lounge's license: the tree's own, or, for a tag from before LICENSE
# was added (the same license covers those), this script's checkout's.
license=$src/LICENSE
[ -f "$license" ] || license=$(cd "$(dirname "$0")/../.." && pwd)/LICENSE
[ -f "$license" ] || { echo "no LICENSE in $src or next to this script" >&2; exit 1; }
targets=${TARGETS:-"linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64"}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$src"
rm -f "$out"/lounge-* "$out"/SHA256SUMS

# The licenses of everything compiled in: Go's standard library, the
# modules the program uses, and the copied code in internal/third_party.
lic="$work/licenses"
mkdir -p "$lic"
goroot=$(go env GOROOT)
cp "$goroot/LICENSE" "$lic/go.LICENSE"
[ -f "$goroot/PATENTS" ] && cp "$goroot/PATENTS" "$lic/go.PATENTS"
while read -r path dir; do
  f=$(find "$dir" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'COPYING*' \) | sort | head -n1)
  [ -n "$f" ] || { echo "no license file for $path" >&2; exit 1; }
  cp "$f" "$lic/$(echo "$path" | tr '/' '_').LICENSE"
done < <(go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' ./cmd/mcp-server | sort -u)
for d in internal/third_party/*/; do
  n=$(basename "$d")
  for f in LICENSE PATENTS; do
    [ -f "$d$f" ] && cp "$d$f" "$lic/third_party_$n.$f"
  done
done
# The web app's fonts, emoji data and artifact libraries, built in too.
# (An old tag being rebuilt may not have them all.)
for f in internal/web/static/fonts/OFL-*.txt internal/web/static/emoji-LICENSE.txt internal/web/artifactlib/THIRD-PARTY-LICENSES.txt; do
  [ -f "$f" ] && cp "$f" "$lic/web_$(basename "$f")"
done
cat > "$lic/README.txt" <<TXT
mcp-server $version is under the GNU GPL, version 3 or later: see ../LICENSE.
Licenses of the code from others compiled into it:
  go.*                 the Go standard library
  <module>.LICENSE     Go modules it uses (from go.mod)
  third_party_*.*      code copied into internal/third_party (see its README)
  web_*                the web app's fonts, emoji data and artifact libraries
TXT

# Same bytes for the same commit: archive times are the commit's.
stamp=$(git -C "$src" log -1 --format=%ct 2>/dev/null || date +%s)

for t in $targets; do
  goos=${t%/*} goarch=${t#*/}
  os=$goos
  [ "$goos" = darwin ] && os=macos
  name="lounge-$version-$os-$goarch"
  stage="$work/$name"
  mkdir -p "$stage"
  exe=mcp-server
  [ "$goos" = windows ] && exe=mcp-server.exe
  echo "building $name"
  CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch go build -trimpath -buildvcs=false \
    -ldflags="-s -w -X main.versionOverride=$version" -o "$stage/$exe" ./cmd/mcp-server
  cp README.md "$stage/"
  cp "$license" "$stage/LICENSE"
  cp -R "$lic" "$stage/licenses"
  chmod -R u=rwX,go=rX "$stage" # module-cache copies are read-only
  find "$stage" -exec touch -h -d "@$stamp" {} +
  if [ "$goos" = windows ]; then
    (cd "$work" && find "$name" | LC_ALL=C sort | zip -qX "$out/$name.zip" -@)
  else
    tar -C "$work" --sort=name --owner=0 --group=0 --numeric-owner --mtime="@$stamp" -czf "$out/$name.tar.gz" "$name"
  fi
done

# The program for this machine, if built, says the right version.
host="$(go env GOOS)/$(go env GOARCH)"
case " $targets " in *" $host "*)
  os=$(go env GOOS); [ "$os" = darwin ] && os=macos
  got=$("$work/lounge-$version-$os-$(go env GOARCH)/mcp-server" -version)
  [ "$got" = "$version" ] || { echo "the program says $got, not $version" >&2; exit 1; }
esac

(cd "$out" && sha256sum lounge-* > SHA256SUMS)
ls -l "$out"
