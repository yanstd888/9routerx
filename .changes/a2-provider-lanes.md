---
bump: patch
---
fix(proxy): align provider lane identity and transport init

- opencode: x-opencode-project now carries a per-installation project id
  derived the way the OpenCode CLI's Project.resolve derives a session's
  (cached git id, origin remote, or directory hash of the data directory)
  instead of the shared literal "global". The free-tier gate accounts quota
  per project, so the global bucket is the first to answer 429
  FreeUsageLimitError.
- The direct fallback transport is built lazily on first use; constructing a
  safe transport at package init fired http.ProxyFromEnvironment's once-cache
  before viper loaded .env, freezing an empty proxy view for the process.
- web catalog: gptme now lists its served models (GPT-6 Luna, GPT-6.1 Terra)
  in the provider detail view.
- gzip: a request that pinned Accept-Encoding: identity now has a forced
  Content-Encoding: gzip response transparently decoded on the shared
  DoRequest path. The previous helper was unexported, took a request body it
  could not read headers from, and had no production caller.
