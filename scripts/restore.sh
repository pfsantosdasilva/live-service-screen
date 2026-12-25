#!/usr/bin/env bash
# Replaces the live database with a backup made by backup.sh.
#   scripts/restore.sh <timestamp|latest> --yes-overwrite-live
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
# shellcheck source-path=SCRIPTDIR source=backup_lib.sh
. scripts/backup_lib.sh

usage() {
  echo "usage: scripts/restore.sh <timestamp|latest> --yes-overwrite-live" >&2
  exit 2
}

which=""
confirmed=false
for arg in "$@"; do
  case $arg in
    --yes-overwrite-live) confirmed=true ;;
    -*) usage ;;
    *)
      [ -z "$which" ] || usage
      which=$arg
      ;;
  esac
done
[ -n "$which" ] || usage
[[ $which =~ ^(latest|$TIMESTAMP)$ ]] || die "the backup must be 'latest' or a timestamp like 20261231T031500Z"
$confirmed || die "nothing was changed. A restore replaces the live database: everything written after
the backup is lost from it, and the server is stopped meanwhile. To go on, add --yes-overwrite-live"
load_config

tmp="$(mktemp -d)"
stopped=false
finish() {
  local status=$?
  # Also after a failed restore: the database is then as it was.
  if $stopped && ! docker compose up -d --no-deps --no-recreate --wait api; then
    echo "error: the api service did not start: check docker compose logs api" >&2
    status=1
  fi
  rm -rf "$tmp"
  exit "$status"
}
trap finish EXIT

if [ "$which" = latest ]; then
  objects="$(rc "$tmp" lsf --files-only "$REMOTE/")" || die "listing the backups failed"
  which="$(printf '%s\n' "$objects" | sed -nE "s/^($TIMESTAMP)\.db\.gz$/\1/p" | sort | tail -n 1)"
  [ -n "$which" ] || die "there is no backup in the bucket"
fi

# Downloaded and checked before the server is stopped.
rc "$tmp" copyto "$REMOTE/$which.db.gz" "/data/$which.db.gz" || die "downloading $which.db.gz failed"
[ -s "$tmp/$which.db.gz" ] || die "there is no backup $which.db.gz in the bucket"
gzip -t "$tmp/$which.db.gz" || die "$which.db.gz is corrupt: nothing was changed"
gunzip "$tmp/$which.db.gz" || die "decompressing $which.db.gz failed"

echo "stopping api and restoring $which"
stopped=true
docker compose stop api
docker compose run --rm -T --no-deps api -restore <"$tmp/$which.db" || die "the restore failed"
echo "restored $which"
