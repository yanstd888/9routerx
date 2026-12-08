---
title: Deploy on a VPS or Render
order: 31
section: Under the Hood
---
# Deploy on a VPS or Render
9RouterX is a single static binary, so a plain VPS or an app host like Render
works without Docker. Both paths end with a gateway on `20128` that you expose
to your tools over a tunnel.
## VPS (any Linux)
1. **Install Go 1.27+ and build:**
   ```bash
   go install 9routerx/proxy/cmd/9routerx@latest
   ```
2. **Run it** bound to loopback by default:
   ```bash
   9routerx            # listens on 127.0.0.1:20128
   ```
3. **Keep it running** with a systemd unit that starts the binary and sets
   `PORT`, `DATA_DIR` and `ROUTER_MASTER_KEY` as needed.
**Bind to loopback by default.** Expose it only through a tunnel or a reverse
proxy, not by binding `0.0.0.0` on a public IP.
## Exposing it: tunnel
For a public URL without opening a port, use the built-in tunnels
(`internal/tunnel`):
- **Cloudflare Tunnel** (named-token mode: `cloudflared tunnel run --token`)
- **Tailscale Funnel**
Both are configured from the dashboard and forward to the local port. A tunnel
keeps the gateway off the public internet except through that one origin.
## Render
Render is a hosted option: point it at the repository and it builds and runs the
binary.
1. New **Web Service** from the GitHub repo.
2. Build: `go install 9routerx/proxy/cmd/9routerx@latest`.
3. Start: `9routerx`.
4. Set `PORT` (Render provides one) and a persistent disk for `DATA_DIR`.
   Mount a disk so the SQLite database survives redeploys.
5. Health-check path: `/health`.
Set `ROUTER_MASTER_KEY` so credentials and browser sessions are sealed at rest.
## Persistence
Whatever you run on, point `DATA_DIR` at a path that survives restarts. Losing
it means re-entering providers and keys.
## Related
- [Deploy with Docker](deploy-docker.html) — containerized path.
- [Security](security.html) — keys, budgets and bind settings.
- [Tunnels](advanced-features.html) — Cloudflare/Tailscale setup.
## Limits
- A public deployment is only as safe as its auth. Keep a gateway API key, set
  `ROUTER_MASTER_KEY`, and prefer a tunnel over an open port.
