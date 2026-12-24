#!/bin/sh
# Creates .env from .env.example, readable by the owner only.
# It never replaces an existing .env, which may hold the only copy of a secret.
set -eu
cd "$(dirname "$0")/.."

if [ -e .env ]; then
  echo ".env already exists; nothing changed" >&2
  exit 1
fi
umask 077
# noclobber: fail instead of overwriting if .env appears in the meantime.
set -C
cat .env.example > .env
echo "created .env (mode 600)"
