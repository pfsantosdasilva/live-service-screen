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
3. Restrict the hostname with a Cloudflare Access application until the service is ready for the public.
4. Give the tunnel a public hostname with the service URL `http://api:8086`.
5. Start everything with `make public`.

## Update

```sh
git pull && make public
```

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
