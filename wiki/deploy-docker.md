---
title: Deploy with Docker
order: 30
section: Under the Hood
---
# Deploy with Docker
Run 9RouterX from a container. The image listens on port `20128` and keeps all
state in a single data volume, so an upgrade is a pull and restart.
**Short answer:** `docker run -p 20128:20128 -v 9router-data:/data ghcr.io/yanstd888/9routerx:latest`,
then open `http://127.0.0.1:20128`.
## Quick run
```bash
docker run -d --name 9routerx \
  -p 20128:20128 \
  -v 9router-data:/data \
  -e PORT=20128 -e DATA_DIR=/data \
  --restart unless-stopped \
  ghcr.io/yanstd888/9routerx:latest
```
The image exposes `20128`, runs as `9routerx`, and has a healthcheck that
calls `/health`.
## docker compose
The repository ships a `docker-compose.yml`:
```bash
docker compose up -d
```
It maps `20128:20128`, mounts the `9router-data` volume at `/data`, and sets
`restart: unless-stopped`.
## Persistence
Everything the gateway stores (SQLite database, settings, sealed credentials
when `ROUTER_MASTER_KEY` is set) lives under `/data`. **Keep the volume** across
upgrades or you lose your providers, keys and history. The volume keeps the
historical name `9router-data` on purpose: renaming it would silently detach an
existing deployment's database.
## Configuration
Pass settings as environment variables (`-e` or `environment:`). Common ones:
`PORT`, `DATA_DIR`, `DB_PATH`, `ROUTER_MASTER_KEY`, `ENABLE_WEB_EXECUTORS`.
See [Optional runtime environment](https://github.com/yanstd888/9routerx#optional-runtime-environment)
and [Advanced Features](advanced-features.html).
## Upgrading
```bash
docker pull ghcr.io/yanstd888/9routerx:latest
docker compose up -d        # or: docker restart 9routerx
```
The data volume survives; no migration step is needed (the schema is
additive-migrated on startup).
## Related
- [Render / VPS deploy](deploy-render-vps.html) if you are not on Docker.
- [Security](security.html) for the `ROUTER_MASTER_KEY` and bind settings.
