## Added
- Wiki pages `wiki/free-models.md`, `wiki/deploy-docker.md`,
  `wiki/deploy-render-vps.md`, `wiki/faq.md` (section `Under the Hood`).
- free-models: keyless vs free distinction, per-provider quotas pointer to
  docs/reference/FREE_TIERS.md, how the catalog is counted.
- deploy-docker: `docker run` quick run, compose, persistence (keep the
  9router-data volume), config env vars, upgrade.
- deploy-render-vps: VPS (go install + systemd + tunnel) and Render (Web
  Service, persistent disk, /health), loopback + tunnel guidance.
- faq: 14 Q&A (12 EN + 2 ID), each 40-60 words, answer-first.
## Verification
- `go run ./tools/sitegen -out /tmp/_site_gf2d` exit 0; all four pages render;
  sidebar stays at four section groups (Pages workflow asserts 4).
- All internal link targets resolve (client-setup, compliance, security,
  token-saver, advanced-features, combos).
## Anti-fabrication
Facts from code: `internal/reversiblerecall` DefaultTTL, `internal/resilience`
breaker states, Dockerfile EXPOSE/healthcheck, docker-compose volume name,
`internal/tunnel` (cloudflared named-token, Tailscale Funnel), provider
registry counts.
