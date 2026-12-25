# Shared by backup.sh and restore.sh, which run from the repository directory.
# Source it; do not run it.
# shellcheck shell=bash disable=SC2034 # the variables are used by the scripts

# rclone/rclone 1.76.1, pinned by digest.
RCLONE_IMAGE="rclone/rclone@sha256:62dae32d3bf7a5d665b6bdb184ae8a154f94a4ef3481de0172d9f25768166134"

# The UTC time in the name of each backup.
TIMESTAMP='[0-9]{8}T[0-9]{6}Z'

die() {
  echo "error: $*" >&2
  exit 1
}

# setting NAME prints the value of NAME in the settings file. The file is read,
# not sourced: nothing in it runs, and the tunnel token is not exported.
setting() {
  sed -n "s/^$1=//p" "$ENV_FILE" | tail -n 1 | tr -d '\r' | sed -E "s/^\"(.*)\"$/\1/; s/^'(.*)'$/\1/"
}

load_config() {
  ENV_FILE="${BACKUP_ENV_FILE:-.env}"
  [ -f "$ENV_FILE" ] || die "$ENV_FILE not found: create it with scripts/init_env.sh"

  local name
  for name in BACKUP_S3_ENDPOINT BACKUP_S3_BUCKET BACKUP_S3_ACCESS_KEY_ID BACKUP_S3_SECRET_ACCESS_KEY; do
    [ -n "$(setting "$name")" ] || die "$name is missing or empty in $ENV_FILE (see docs/backup.md)"
  done

  local bucket prefix
  bucket="$(setting BACKUP_S3_BUCKET)"
  prefix="$(setting BACKUP_PREFIX)"
  prefix="${prefix:-live-service-screen}"
  [[ $prefix =~ ^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$ ]] || die "BACKUP_PREFIX must be a plain path, like live-service-screen"
  RETENTION_DAYS="$(setting BACKUP_RETENTION_DAYS)"
  RETENTION_DAYS="${RETENTION_DAYS:-30}"
  [[ $RETENTION_DAYS =~ ^[1-9][0-9]{0,4}$ ]] || die "BACKUP_RETENTION_DAYS must be a number of days, 1 or more"
  REMOTE="remote:$bucket/$prefix"

  # rclone takes its remote from the environment.
  export RCLONE_CONFIG_REMOTE_TYPE=s3
  export RCLONE_CONFIG_REMOTE_PROVIDER=Cloudflare
  # A token limited to one bucket may not create or check buckets.
  export RCLONE_CONFIG_REMOTE_NO_CHECK_BUCKET=true
  RCLONE_CONFIG_REMOTE_ENDPOINT="$(setting BACKUP_S3_ENDPOINT)"
  RCLONE_CONFIG_REMOTE_ACCESS_KEY_ID="$(setting BACKUP_S3_ACCESS_KEY_ID)"
  RCLONE_CONFIG_REMOTE_SECRET_ACCESS_KEY="$(setting BACKUP_S3_SECRET_ACCESS_KEY)"
  export RCLONE_CONFIG_REMOTE_ENDPOINT RCLONE_CONFIG_REMOTE_ACCESS_KEY_ID RCLONE_CONFIG_REMOTE_SECRET_ACCESS_KEY
}

# rc DIR ARGS... runs rclone with DIR mounted at /data. Secrets are passed by
# the name of the variable (-e NAME), so they are never on a command line.
# BACKUP_DOCKER_NETWORK is for the test, whose storage is on this machine.
rc() {
  local dir=$1
  shift
  local network=()
  [ -z "${BACKUP_DOCKER_NETWORK:-}" ] || network=(--network "$BACKUP_DOCKER_NETWORK")
  docker run --rm --user "$(id -u):$(id -g)" --read-only --tmpfs /tmp --cap-drop ALL \
    --security-opt no-new-privileges:true --memory 128m "${network[@]}" \
    -e HOME=/tmp -e RCLONE_CONFIG=/dev/null \
    -e RCLONE_CONFIG_REMOTE_TYPE -e RCLONE_CONFIG_REMOTE_PROVIDER -e RCLONE_CONFIG_REMOTE_NO_CHECK_BUCKET \
    -e RCLONE_CONFIG_REMOTE_ENDPOINT -e RCLONE_CONFIG_REMOTE_ACCESS_KEY_ID -e RCLONE_CONFIG_REMOTE_SECRET_ACCESS_KEY \
    -v "$dir:/data" "$RCLONE_IMAGE" "$@"
}
