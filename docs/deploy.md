# Deploying to a server

The server needs Git, Make and Docker with the Compose plugin. It needs no port open to the internet: a Cloudflare
Tunnel container connects out to Cloudflare, and visitors arrive through it.

## First deploy

1. Clone the repository and create the settings file:

   ```sh
   git clone https://github.com/pfsantosdasilva/live-service-screen.git
   cd live-service-screen
   scripts/init_env.sh
   ```

2. In Cloudflare Zero Trust, create a tunnel of type Cloudflared. Copy only its token into `CLOUDFLARE_TUNNEL_TOKEN`
   in `.env`.
3. Start everything with `make public`. The tunnel now shows as healthy in Cloudflare, but it has no hostname yet, so
   nothing is public.
4. Set the password of both accounts, each 12 to 128 bytes:

   ```sh
   make password ACCOUNT=lider
   make password ACCOUNT=reserva
   ```

   Run the same command to change one later. That ends the sessions of that account.
5. Create a Cloudflare Access application for the hostname, and keep it until the service is ready for the public.
6. Give the tunnel that public hostname, with the service URL `http://api:8086`. Doing this last means the service is
   never reachable without the login.

## Update

```sh
git pull && make public
```

A server whose `.env` was made before [local mode](local.md) has no `SYNC_TOKEN`: add one (`openssl rand -hex 32`) to
let the church laptop copy the library.

## Roll back

```sh
git checkout <tag or commit>
make public
```

Return to the current version with `git switch main && make public`.

An older version refuses to start on a database that a newer one has already migrated.

## Data

The data is in a SQLite database in the Docker volume `data`, mounted at `/data`. `make down` keeps it.

Set up the daily backup, and try a restore, before the service holds data that matters: see [backup.md](backup.md).

## Status and logs

```sh
docker compose --profile public ps
docker compose --profile public logs --tail=50
```

## Stop

```sh
make down
```
