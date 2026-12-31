#!/bin/sh
# Tests init_env.sh and the checks of `make public` in a temporary copy.
# Docker is replaced by a stub, so nothing is started.
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/scripts" "$tmp/bin"
cp "$root/Makefile" "$root/.env.example" "$tmp/"
cp "$root/scripts/init_env.sh" "$tmp/scripts/"
# shellcheck disable=SC2016 # the stub expands $* when it runs
printf '#!/bin/sh\necho "$*" >> "%s/docker.log"\n' "$tmp" > "$tmp/bin/docker"
chmod +x "$tmp/bin/docker"
PATH="$tmp/bin:$PATH"
cd "$tmp"

fail() { echo "FAIL: $1" >&2; exit 1; }

if make public >out 2>&1; then fail "make public ran without .env"; fi
grep -q "no .env" out || fail "missing .env is not explained"

scripts/init_env.sh >/dev/null
[ "$(stat -c %a .env)" = 600 ] || fail ".env mode is not 600"
grep -Eq '^SYNC_TOKEN=[0-9a-f]{64}$' .env || fail ".env has no random SYNC_TOKEN"
sed 's/^SYNC_TOKEN=.*/SYNC_TOKEN=/' .env | cmp -s - .env.example || fail ".env differs from .env.example"
cp .env first.env
rm .env
scripts/init_env.sh >/dev/null
if cmp -s .env first.env; then fail "two runs made the same SYNC_TOKEN"; fi

if make public >out 2>&1; then fail "make public ran without a token"; fi
grep -q "CLOUDFLARE_TUNNEL_TOKEN is empty" out || fail "missing token is not explained"
[ ! -e docker.log ] || fail "docker ran before the checks passed"

sed -i 's/^CLOUDFLARE_TUNNEL_TOKEN=.*/CLOUDFLARE_TUNNEL_TOKEN=placeholder/' .env
if scripts/init_env.sh >/dev/null 2>&1; then fail "init replaced an existing .env"; fi
grep -q '^CLOUDFLARE_TUNNEL_TOKEN=placeholder$' .env || fail "existing .env was changed"

make public >/dev/null 2>&1 || fail "make public failed with a token"
grep -q -- '--profile public up' docker.log || fail "make public did not start the stack"
echo "ok"
