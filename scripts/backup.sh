#!/usr/bin/env bash
# Uploads a snapshot of the live database to the bucket, then deletes the
# backups older than the retention. Settings come from .env: see docs/backup.md.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
# shellcheck source-path=SCRIPTDIR source=backup_lib.sh
. scripts/backup_lib.sh
load_config

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
ts="$(date -u +%Y%m%dT%H%M%SZ)"

docker compose exec -T api /server -backup </dev/null >"$tmp/$ts.db" ||
  die "the snapshot failed: is the api service running? (docker compose ps)"
[ -s "$tmp/$ts.db" ] || die "the snapshot is empty"
gzip "$tmp/$ts.db" || die "compressing the snapshot failed"

rc "$tmp" copyto "/data/$ts.db.gz" "$REMOTE/$ts.db.gz" || die "the upload failed"
echo "uploaded $ts.db.gz ($(wc -c <"$tmp/$ts.db.gz") bytes)"

# Only after a successful upload. The age is read from the name, and objects
# with other names are left alone.
cutoff="$(date -u -d "$RETENTION_DAYS days ago" +%Y%m%dT%H%M%SZ)"
objects="$(rc "$tmp" lsf --files-only "$REMOTE/")" || die "uploaded, but listing the old backups failed"
for object in $objects; do
  [[ $object =~ ^$TIMESTAMP\.db\.gz$ ]] || continue
  [[ $object < $cutoff && $object != "$ts.db.gz" ]] || continue
  rc "$tmp" deletefile "$REMOTE/$object" || die "uploaded, but deleting the old backup $object failed"
  echo "deleted $object (older than $RETENTION_DAYS days)"
done
echo "backup $ts done"
