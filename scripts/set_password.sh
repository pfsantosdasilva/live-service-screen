#!/bin/sh
# Sets the password of an account in the running api container. The password
# goes only through a pipe: never in arguments, the environment or a file.
set -eu
cd "$(dirname "$0")/.."

case "${1:-}" in
  lider | reserva) ;;
  *) echo "usage: scripts/set_password.sh lider|reserva" >&2; exit 2 ;;
esac
[ -t 0 ] || { echo "run this in a terminal" >&2; exit 1; }

settings=$(stty -g)
trap 'stty "$settings"' EXIT
trap 'exit 1' HUP INT TERM
stty -echo
printf 'New password for %s: ' "$1" >&2
IFS= read -r first
printf '\nRepeat it: ' >&2
IFS= read -r second
printf '\n' >&2
stty "$settings"

[ "$first" = "$second" ] || { echo "the passwords are different; nothing changed" >&2; exit 1; }
printf '%s\n' "$first" | docker compose exec -T api /server -set-password "$1"
