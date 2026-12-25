# Backup and restore

`scripts/backup.sh` takes a consistent snapshot of the running database, compresses it, uploads it to a Cloudflare R2
bucket as `<prefix>/<UTC time>.db.gz`, then deletes the backups older than the retention (30 days by default).

**A backup contains everything in the database, including the password hashes of the accounts.** Keep the bucket
private: no public access, no public domain.

## Set up

1. In the Cloudflare dashboard, open **R2** and create a bucket. Leave public access off.
2. In **R2 → Manage API tokens**, create a token with the permission **Object Read & Write**, applied to that bucket
   only. Cloudflare shows the access key ID, the secret access key and the S3 endpoint once.
3. On the server, in the repository directory, run `nano .env` and fill in these lines. An `.env` made before backups
   existed does not have them: add them (see `.env.example`).

   ```sh
   BACKUP_S3_ENDPOINT=https://<account id>.r2.cloudflarestorage.com
   BACKUP_S3_BUCKET=<bucket name>
   BACKUP_S3_ACCESS_KEY_ID=<access key id>
   BACKUP_S3_SECRET_ACCESS_KEY=<secret access key>
   BACKUP_PREFIX=live-service-screen
   BACKUP_RETENTION_DAYS=30
   ```

4. Make sure the server runs a version with backup support (`git pull && make public`), then run `make backup`.

## Every day

Run `crontab -e` and add one line (change the path to where the repository is):

```
15 3 * * * cd "$HOME/live-service-screen" && flock -n "$HOME/backup.lock" scripts/backup.sh >> "$HOME/backup.log" 2>&1
```

`flock` skips a run while the previous one is still going.

## Check that the last backup is recent

```sh
grep -E 'done$|error' ~/backup.log | tail -n 3
```

The last line should be `backup <UTC time> done`, less than a day old. A failed run ends with a line that starts with
`error:`. Also look at the newest object in the bucket from the Cloudflare dashboard: a cron job that stopped running
writes nothing to the log.

## Restore

```sh
scripts/restore.sh latest --yes-overwrite-live
scripts/restore.sh 20261231T031500Z --yes-overwrite-live   # a given backup
```

The script downloads and checks the backup, stops `api`, replaces the database and starts `api` again. The server
program checks the snapshot (integrity, that it is a database of this service, and that its schema is not newer than
the program) before it changes anything. If a check fails, the database stays as it was.

Everything written after the backup is gone from the restored database. The replaced database is kept in the same
volume as `live.db.before-restore` (with `live.db.before-restore-wal` if the server had not closed it cleanly). Only
the last one is kept: the next restore overwrites it.

To undo a restore, take a snapshot of the kept database and feed it back through the same checks:

```sh
umask 077
docker compose run --rm -T --no-deps -e DB_PATH=/data/live.db.before-restore api -backup > previous.db
docker compose stop api
docker compose run --rm -T --no-deps api -restore < previous.db
docker compose up -d --no-deps api
rm previous.db
```

## Restore test

A backup counts only once it has been restored. Do this after the set up, and again from time to time:

1. `make backup`
2. Right away, so that almost nothing is lost: `scripts/restore.sh latest --yes-overwrite-live`
3. `docker compose ps` shows `api` as healthy, and `curl -fsS http://127.0.0.1:8086/readyz` succeeds.

The scripts themselves are tested against a local S3 stand-in with `make backup-test`, which touches neither the
server's data nor the bucket.
