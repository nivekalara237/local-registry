#!/bin/sh
# Downloads the web interface (localreui) and extracts it into internal/webapp/build, where a
# build with -tags webapp embeds it (the local-registry-ui binary).
#
#   scripts/fetch-webapp.sh                 the latest release of localreui (one per commit on master)
#   WEBAPP_DIST_URL=https://github.com/nivekalara237/localreui/releases/download/localreui-<sha7>/dist.gz \
#     scripts/fetch-webapp.sh               a pinned build: its tag never moves
#
# The archive is checked against its .sha256 file, published next to it, then must hold
# index.html and assets/ at its root. Its sha256 is printed and written to
# internal/webapp/build/.source (never served), so that a release says which interface it embeds.
set -eu

url=${WEBAPP_DIST_URL:-https://github.com/nivekalara237/localreui/releases/latest/download/dist.gz}
root=$(cd "$(dirname "$0")/.." && pwd)
dest="$root/internal/webapp/build"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  else
    shasum -a 256 "$1" | cut -d' ' -f1
  fi
}

# resolved: the release URL that latest points to, such as .../download/localreui-a1b2c3d/dist.gz.
# Only the first redirect: the next ones lead to a signed storage URL with a query string, to
# which ".sha256" cannot be appended. Both files then come from the same release, even if a new
# one is published meanwhile.
resolved=$(curl -fsS --retry 3 -o /dev/null -w '%{redirect_url}' "$url")
case $resolved in
*/releases/download/*) ;;
*) resolved=$url ;; # a pinned URL, or a host that does not redirect
esac

echo "downloading $resolved"
curl -fsSL --retry 3 -o "$tmp/dist.gz" "$resolved"
curl -fsSL --retry 3 -o "$tmp/dist.gz.sha256" "$resolved.sha256"

expected=$(LC_ALL=C cut -d' ' -f1 "$tmp/dist.gz.sha256" | tr 'A-F' 'a-f')
if ! printf '%s' "$expected" | grep -Eq '^[0-9a-f]{64}$'; then
  echo "dist.gz.sha256: no sha256 found in $resolved.sha256" >&2
  exit 1
fi
actual=$(sha256 "$tmp/dist.gz")
if [ "$expected" != "$actual" ]; then
  echo "dist.gz: sha256 is $actual but dist.gz.sha256 says $expected" >&2
  exit 1
fi

mkdir "$tmp/build"
tar -xzf "$tmp/dist.gz" -C "$tmp/build"
if [ ! -f "$tmp/build/index.html" ] || [ ! -d "$tmp/build/assets" ]; then
  echo "dist.gz: index.html or assets/ is missing at its root" >&2
  exit 1
fi

# Replace the previous interface, keep .gitkeep: an empty build/ must stay in git for go:embed.
find "$dest" -mindepth 1 -not -name .gitkeep -exec rm -rf {} +
cp -R "$tmp/build/." "$dest/"
printf '%s  %s\n' "$actual" "$resolved" >"$dest/.source"
echo "web interface extracted into internal/webapp/build (sha256 $actual, from $resolved)"
