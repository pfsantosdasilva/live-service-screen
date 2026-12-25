#!/usr/bin/env bash
# Runs backup.sh and restore.sh against a local S3 stand-in. It uses its own
# Compose project, port and settings file, so it cannot touch another stack,
# volume or bucket. Needs Docker and python3.
set -euo pipefail
cd "$(dirname "$0")/.."
# shellcheck source-path=SCRIPTDIR source=backup_lib.sh
. scripts/backup_lib.sh

# cgr.dev/chainguard/minio, pinned by digest. Fake credentials, for this test only.
MINIO_IMAGE="cgr.dev/chainguard/minio@sha256:e70b2b1e74d79457f808710483bd726ff364529ca30736eaa15a6ab547d3a5a7"
export COMPOSE_PROJECT_NAME="live-backup-test-$$"
unset COMPOSE_FILE COMPOSE_PROFILES LOG_LEVEL VERSION
minio="$COMPOSE_PROJECT_NAME-minio"
work="$(mktemp -d)"

cleanup() {
  local status=$?
  set +e
  docker rm -f "$minio" >/dev/null 2>&1
  docker compose down --volumes --rmi local >/dev/null 2>&1
  rm -rf "$work"
  if [ "$status" -eq 0 ]; then echo "PASS"; else echo "FAIL (exit $status)"; fi
  exit "$status"
}
trap cleanup EXIT

fail() {
  echo "FAIL: $1" >&2
  exit 1
}

free_port() { python3 -I -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])'; }
minio_port="$(free_port)"
API_PORT="$(free_port)"
export API_PORT

cat >"$work/env" <<END
API_PORT=$API_PORT
BACKUP_S3_ENDPOINT=http://127.0.0.1:$minio_port
BACKUP_S3_BUCKET=backup-test
BACKUP_S3_ACCESS_KEY_ID=test-access-key
BACKUP_S3_SECRET_ACCESS_KEY=test-secret-key
BACKUP_PREFIX=test
BACKUP_RETENTION_DAYS=30
END
export BACKUP_ENV_FILE="$work/env" COMPOSE_ENV_FILES="$work/env"
export BACKUP_DOCKER_NETWORK=host # to reach the stand-in on the loopback address

echo "== start the stand-in and the server"
docker run -d --name "$minio" --network host --tmpfs /data:mode=1777 \
  -e MINIO_ROOT_USER=test-access-key -e MINIO_ROOT_PASSWORD=test-secret-key \
  "$MINIO_IMAGE" server /data --address "127.0.0.1:$minio_port" --console-address "127.0.0.1:$(free_port)" >/dev/null
for _ in $(seq 30); do
  curl -fs "http://127.0.0.1:$minio_port/minio/health/ready" >/dev/null 2>&1 && break
  sleep 1
done
load_config
RCLONE_CONFIG_REMOTE_NO_CHECK_BUCKET=false rc "$work" mkdir remote:backup-test
docker compose up -d --build --wait

start_api() { docker compose up -d --no-deps --no-recreate --wait api; }

# The server has no way to write test data, and its image has no shell. So the
# database is copied out, changed here and put back with -restore.
set_marker() {
  docker compose stop api
  docker compose cp api:/data/live.db "$work/seed.db"
  python3 -I - "$work/seed.db" "$1" <<'PY'
import sqlite3, sys
db = sqlite3.connect(sys.argv[1])
with db:
    db.execute("CREATE TABLE IF NOT EXISTS marker (v TEXT)")
    db.execute("DELETE FROM marker")
    db.execute("INSERT INTO marker VALUES (?)", (sys.argv[2],))
db.close()
PY
  docker compose run --rm -T --no-deps api -restore <"$work/seed.db"
  start_api
}

marker() {
  rm -rf "$work/read"
  mkdir "$work/read"
  docker compose cp api:/data/. "$work/read/" >&2
  python3 -I -c 'import sqlite3, sys; print(sqlite3.connect(sys.argv[1]).execute("SELECT v FROM marker").fetchone()[0])' \
    "$work/read/live.db"
}

expect_marker() {
  local got
  got="$(marker)"
  [ "$got" = "$1" ] || fail "$2: the data is '$got', not '$1'"
}

objects() { rc "$work" lsf --files-only "$REMOTE/"; }
upload() { rc "$work" copyto "/data/$1" "$REMOTE/$2"; }
# The time the api container last started: it changes if a script stops it.
started_at() { docker inspect -f '{{.State.StartedAt}}' "$(docker compose ps -q api)"; }
healthy() { curl -fsS "http://127.0.0.1:$API_PORT/readyz" >/dev/null; }

echo "== a missing setting is explained"
sed 's/^BACKUP_S3_BUCKET=.*/BACKUP_S3_BUCKET=/' "$work/env" >"$work/env.incomplete"
for script in "scripts/backup.sh" "scripts/restore.sh latest --yes-overwrite-live"; do
  # shellcheck disable=SC2086 # the script and its arguments are separate words
  if BACKUP_ENV_FILE="$work/env.incomplete" $script >"$work/out" 2>&1; then fail "$script ran without a bucket"; fi
  grep -q 'BACKUP_S3_BUCKET is missing or empty' "$work/out" || fail "$script does not name the missing setting"
done

echo "== back up, then change the data"
set_marker before-backup
echo old >"$work/old"
upload old 20200101T000000Z.db.gz
upload old notes.txt

echo "== a failed upload deletes nothing"
sed 's/^BACKUP_S3_SECRET_ACCESS_KEY=.*/BACKUP_S3_SECRET_ACCESS_KEY=wrong-secret-key/' "$work/env" >"$work/env.wrong"
if BACKUP_ENV_FILE="$work/env.wrong" scripts/backup.sh >"$work/out" 2>&1; then fail "backup succeeded with a wrong key"; fi
grep -q 'the upload failed' "$work/out" || fail "the failed upload is not explained"
[ "$(objects | grep -c .)" -eq 2 ] || fail "a failed backup changed the bucket"

echo "== retention"
scripts/backup.sh
kept="$(objects | grep -E "^$TIMESTAMP\.db\.gz$")"
[ "$(echo "$kept" | grep -c .)" -eq 1 ] || fail "expected only the new backup, found: $kept"
[ "$kept" != 20200101T000000Z.db.gz ] || fail "the old backup was kept and the new one deleted"
objects | grep -qx notes.txt || fail "retention deleted a file that is not a backup"
stamp="${kept%.db.gz}"

set_marker after-backup
expect_marker after-backup "change after the backup"
before="$(started_at)"

echo "== restore needs the confirmation flag"
if scripts/restore.sh latest >"$work/out" 2>&1; then fail "restore ran without --yes-overwrite-live"; fi
grep -q -- '--yes-overwrite-live' "$work/out" || fail "the flag is not explained"
[ "$(started_at)" = "$before" ] || fail "the server was restarted"
expect_marker after-backup "restore without the flag"

echo "== a corrupt object is refused"
echo "this is not gzip" >"$work/bad.gz"
upload bad.gz 20200102T000000Z.db.gz
if scripts/restore.sh 20200102T000000Z --yes-overwrite-live >"$work/out" 2>&1; then fail "a corrupt gzip was restored"; fi
grep -q 'is corrupt: nothing was changed' "$work/out" || fail "the corrupt gzip is not explained"
[ "$(started_at)" = "$before" ] || fail "the server was stopped for a corrupt gzip"
# A good gzip of a bad database gets as far as the server program.
echo "this is not a database" | gzip >"$work/junk.gz"
upload junk.gz 20200103T000000Z.db.gz
if scripts/restore.sh 20200103T000000Z --yes-overwrite-live >"$work/out" 2>&1; then fail "a file that is not a database was restored"; fi
grep -q 'snapshot refused' "$work/out" || fail "the refusal is not explained"
healthy || fail "the server is not running after a refused restore"
expect_marker after-backup "refused restore"

echo "== restore"
scripts/restore.sh "$stamp" --yes-overwrite-live
healthy || fail "the server is not ready after the restore"
expect_marker before-backup "restore by timestamp"
set_marker after-restore
scripts/restore.sh latest --yes-overwrite-live
expect_marker before-backup "restore of the latest backup"

echo "== a backup without a server fails"
docker compose stop api
if scripts/backup.sh >"$work/out" 2>&1; then fail "backup succeeded with the server stopped"; fi
grep -q 'the snapshot failed' "$work/out" || fail "the failed snapshot is not explained"
