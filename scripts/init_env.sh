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
token=$(head -c 32 /dev/urandom | od -An -v -tx1 | tr -d ' \n')
[ "${#token}" -eq 64 ] || { echo "could not make a random token" >&2; exit 1; }
# noclobber: fail instead of overwriting if .env appears in the meantime.
set -C
# Line by line with built-ins, so the token is in no command's arguments.
while IFS= read -r line; do
  case $line in
    SYNC_TOKEN=) printf 'SYNC_TOKEN=%s\n' "$token" ;;
    *) printf '%s\n' "$line" ;;
  esac
done < .env.example > .env
echo "created .env (mode 600)"
