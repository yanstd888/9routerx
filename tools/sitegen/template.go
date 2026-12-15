// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ogImageURL is the absolute URL of the social preview card, shared by both
// templates' og:image meta. The string is baked into the page markup (the wiki
// template cannot be handed extra data — generateWiki in wiki.go executes it
// with wikiData only), so it lives as one constant here and both templates
// splice it in with a Go constant expression; TestPageTemplateChrome and
// TestWikiTemplateChrome fail if either template ever drifts from it.
//
// Absolute, not relative: og:image is read by crawlers that fetch the image
// out of context — a relative URL would resolve against the crawler's own
// origin, not the /9routerx/ subpath this site is published under.
//
// It points at the 1280x640 landscape preview (docs/social/preview-1280x640.png,
// copied into the site by main.go), not the square logo: card renderers crop a
// square to a strip, and the old 1.97 MB logo made every crawler fetch a heavy
// image for a thumbnail. The logo stays the favicon.
const ogImageURL = "https://yanstd888.github.io/9routerx/preview-1280x640.png"

// heroStats carries the numbers the homepage hero is allowed to claim. Every
// computed field is gathered from the repository at build time; a field the
// build could not compute is a zero, and the template omits that stat outright —
// the hero never renders a number the build could not back with a file.
//
// The catalog facts (free models, keyless, token savings) are the task's
// absolute numbers — the same figures README.md prints — carried as constants
// below and rendered through the same guarded dl, so the markup itself never
// bakes a number in.
type heroStats struct {
	// Version is the VERSION file at the repository root — the same value the
	// release build embeds into the binary.
	Version string
	// Providers counts the connectable entries in the provider catalog
	// (internal/providers/provider_registry.go, the map the dashboard reads
	// through GET /api/providers/catalog), excluding the entries the catalog
	// itself marks hidden.
	Providers int
	// WikiPages counts the pages generateWiki will publish: every wiki/*.md
	// except index.md, whose slug belongs to this homepage.
	WikiPages int
	// Catalog facts (see freeCatalogCounts below).
	FreeModels    int
	FreeProviders int
	Keyless       int
	TokenSavings  string
}

// catalog facts: no longer frozen constants. They are derived from
// internal/providers/freemodels.go so the site copy cannot drift from the real
// catalog. The token-saving range stays a static claim (it is a measured range,
// not a countable fact).
const catalogTokenSavings = "20–40%"

// freeCatalogRowRE matches one freemodels.go catalog row: {"provider", "model",
// regimeXxx}. Mirrors the pattern in tools/sitegen/freecounts_test.go so the
// generator and the guard test read the source the same way.
var freeCatalogRowRE = regexp.MustCompile(`\{"([^"]+)",\s*"[^"]+",\s*(regime[A-Za-z]+)`)

// freeCatalogCounts derives (freeModels, freeProviders, keyless) from the
// freemodels.go source using the same row shape tools/sitegen/freecounts_test.go
// treats as the official parser: rows look like
// {"provider", "model", regimeXxx}. A missing file degrades to zeros, never an
// error, so a temp-dir fixture render still produces the page (just without the
// free-tier numbers rather than inventing them).
func freeCatalogCounts() (models, providersCount, keyless int) {
	// Production runs from the repo root; the package tests run from
	// tools/sitegen. Try both so the derive works either way.
	var data []byte
	var err error
	for _, rel := range []string{
		filepath.Join("internal", "providers", "freemodels.go"),
		filepath.Join("..", "..", "internal", "providers", "freemodels.go"),
	} {
		data, err = os.ReadFile(rel)
		if err == nil {
			break
		}
	}
	if err != nil {
		return 0, 0, 0
	}
	models, providersCount, keyless = parseFreeCatalogCounts(data)
	return
}

// parseFreeCatalogCounts is the pure form freeCatalogCounts runs, split out so
// the scan is unit-tested against a fixture instead of the live catalog.
func parseFreeCatalogCounts(data []byte) (models, providersCount, keyless int) {
	rows := freeCatalogRowRE.FindAllSubmatch(data, -1)
	seen := map[string]bool{}
	for _, row := range rows {
		provider, regime := string(row[1]), string(row[2])
		seen[provider] = true
		if regime == "regimeKeyless" {
			keyless++
		}
	}
	return len(rows), len(seen), keyless
}

// collectHeroStats gathers all the numbers. Paths are relative to the
// repository root because both the Pages workflow and a local render run the
// generator from there. A missing source (test fixtures render from a temp
// dir) degrades to a zero, never an error: the hero renders without that stat
// rather than inventing one.
func collectHeroStats(wikiDir string) heroStats {
	freeModels, freeProviders, keyless := freeCatalogCounts()
	return heroStats{
		Version:       readVersion(),
		Providers:     countProviders(),
		WikiPages:     countWikiPages(wikiDir),
		FreeModels:    freeModels,
		FreeProviders: freeProviders,
		Keyless:       keyless,
		TokenSavings:  catalogTokenSavings,
	}
}

// readVersion reads the repository's VERSION file — the value `make build`
// embeds and the releases tag.
func readVersion() string {
	data, err := os.ReadFile("VERSION")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// countProviders counts the connectable entries in the generated provider
// registry. The registry is a single Go map literal (provider_registry.go is
// machine-generated from the upstream registry — "DO NOT EDIT"), so a line
// scan is exact: top-level keys are the only lines indented one tab and shaped
// `"id": {`, and an entry is hidden when its own ProviderMeta sets
// `Hidden: true`. Hidden entries are excluded because the dashboard's catalog
// never offers them — counting them would overstate what a visitor can
// actually connect.
func countProviders() int {
	// Production runs from the repo root; the package tests run from
	// tools/sitegen. Try both so the derive works either way.
	for _, rel := range []string{
		filepath.Join("internal", "providers", "provider_registry.go"),
		filepath.Join("..", "..", "internal", "providers", "provider_registry.go"),
	} {
		data, err := os.ReadFile(rel)
		if err != nil {
			continue
		}
		return countProvidersIn(data)
	}
	return 0
}

// countProvidersIn is the pure line-scan countProviders runs, split out so the
// scan itself is unit-tested against a fixture rather than against the live
// registry (whose size legitimately changes as providers are added).
func countProvidersIn(data []byte) int {
	total, hidden := 0, 0
	seen := false
	curHidden := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(line, "\t\"") && strings.HasSuffix(trimmed, ": {") {
			if seen && curHidden {
				hidden++
			}
			seen = true
			curHidden = false
			total++
			continue
		}
		// Match the field name exactly, so HiddenKinds never counts as Hidden.
		if name, value, ok := cutYAMLishField(trimmed); ok && name == "Hidden" {
			curHidden = value == "true"
		}
	}
	if seen && curHidden {
		hidden++
	}
	return total - hidden
}

// cutYAMLishField splits a struct-field line like `Hidden:       true,` into
// its name and value.
func cutYAMLishField(line string) (name, value string, ok bool) {
	idx := strings.Index(line, ":")
	if idx <= 0 {
		return "", "", false
	}
	value = strings.TrimSpace(line[idx+1:])
	value = strings.TrimSuffix(value, ",")
	return strings.TrimSpace(line[:idx]), value, true
}

// countWikiPages mirrors generateWiki's published set: every wiki/*.md except
// index.md (see the ordering comment in main.go).
func countWikiPages(wikiDir string) int {
	entries, err := filepath.Glob(filepath.Join(wikiDir, "*.md"))
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		if strings.EqualFold(filepath.Base(entry), "index.md") {
			continue
		}
		count++
	}
	return count
}

// pageTemplate is the whole homepage: a masthead with the real brand mark, the
// landing sections the homepage exists for, and the shared footer. It is pure
// design — the README no longer embeds here — so every section carries its own
// content and the full README renders at readme.html instead.
//
// The landing copy is this repository's own — feature names, commands and FAQ
// answers come from README.md and the wiki, never invented here.
//
// Paths are relative because the site is served from the /9routerx/ project
// subpath, where a root-absolute /style.css would 404. The favicon paths are
// no exception: the icon files are copied into the site root by copyIcons, so
// a bare favicon.ico resolves on every page the same way style.css does.
const pageTemplate = `<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>9RouterX — Local AI gateway &amp; token saver</title>
    <meta
      name="description"
      content="9RouterX is a single-binary local AI gateway in Go. One endpoint for Claude Code, Codex, Cursor and any OpenAI-compatible CLI: {{ if .Stats.Providers }}{{ .Stats.Providers }} providers, {{ end }}{{ if .Stats.FreeModels }}{{ .Stats.FreeModels }} free models, {{ end }}automatic fallback and 20-40% token savings."
    />
    <meta
      name="keywords"
      content="ai router, llm gateway, local ai gateway, token saver, claude code proxy, codex proxy, cursor proxy, opencode, openai-compatible, free ai api, keyless llm, automatic fallback, golang, single binary, mcp server, a2a, semantic cache"
    />
    <link rel="canonical" href="https://yanstd888.github.io/9routerx/readme.html" />
    <meta name="robots" content="index, follow, max-image-preview:large, max-snippet:-1" />
    <meta property="og:title" content="9RouterX — Local AI Gateway and Token Saver" />
    <meta
      property="og:description"
      content="9RouterX is a single-binary local AI gateway in Go. One endpoint for Claude Code, Codex, Cursor and any OpenAI-compatible CLI: {{ if .Stats.Providers }}{{ .Stats.Providers }} providers, {{ end }}{{ if .Stats.FreeModels }}{{ .Stats.FreeModels }} free models, {{ end }}automatic fallback and 20-40% token savings."
    />
    <meta property="og:url" content="https://yanstd888.github.io/9routerx/readme.html" />
    <meta property="og:type" content="website" />
    <meta name="twitter:card" content="summary_large_image" />
    <meta name="twitter:title" content="9RouterX — Local AI Gateway and Token Saver" />
    <meta
      name="twitter:description"
      content="9RouterX is a single-binary local AI gateway in Go. One endpoint for Claude Code, Codex, Cursor and any OpenAI-compatible CLI: {{ if .Stats.Providers }}{{ .Stats.Providers }} providers, {{ end }}{{ if .Stats.FreeModels }}{{ .Stats.FreeModels }} free models, {{ end }}automatic fallback and 20-40% token savings."
    />
    <link rel="alternate" type="text/plain" title="LLM documentation map" href="llms.txt" />
    <link rel="alternate" type="text/plain" title="Full LLM documentation" href="llms-full.txt" />
    <!-- The dashboard's glyph pairing (web/src/index.css): Manrope for display
         and body, Geist Mono for code and technical labels. Both are self-hosted
         (latin subset) in site/fonts/ at the same variable-font weight ranges
         the dashboard vendors (Manrope 200-800, Geist Mono 100-900); the CSS
         stacks fall back to Inter and system faces if the fonts never arrive. -->
    <link rel="preload" href="fonts/manrope-latin.woff2" as="font" type="font/woff2" crossorigin />
    <link rel="stylesheet" href="style.css" />` + `
    <!-- Icon sizing for the svg.ico markers injected by icons.go. -->
    <style>
      .prose svg.ico {
        fill: none;
        stroke: currentColor;
        stroke-width: 2;
        stroke-linecap: round;
        stroke-linejoin: round;
        width: 1em;
        height: 1em;
        vertical-align: -0.15em;
      }
      .prose h2 svg.ico,
      .prose h3 svg.ico {
        width: 1.15em;
        height: 1.15em;
        vertical-align: -0.18em;
        margin-right: 0.45em;
      }
      .prose a svg.ico {
        vertical-align: -0.12em;
        margin-right: 0.3em;
      }
      .prose li svg.ico {
        margin-right: 0.4em;
      }
      .prose ul.md-pros,
      .prose ul.md-cons {
        list-style: none;
        padding-left: 1.5rem;
      }
      .prose ul.md-pros svg.ico {
        color: var(--ok);
      }
      .prose ul.md-cons svg.ico {
        color: var(--err);
      }
    </style>` + `
    <!-- The real icon files copied from web/public (see copyIcons), in the order
         Google's favicon guidelines ask for. The previous inline SVG data URI
         was never picked up by crawlers — an .ico at the site root is. -->
    <link rel="icon" href="favicon.ico" sizes="32x32" />
    <link rel="icon" type="image/png" href="favicon-32x32.png" />
    <link rel="apple-touch-icon" href="apple-touch-icon.png" />
    <meta property="og:image" content="` + ogImageURL + `" />
    <script type="application/ld+json">{{ .Software }}</script>
    {{ if .FAQ }}<script type="application/ld+json">{{ .FAQ }}</script>{{ end }}
  </head>
  <body>
    <a class="skip-link" href="#main">Skip to content</a>

    <header class="masthead">
      <div class="masthead-inner">
        <a class="wordmark" href="index.html">
          <!-- The real logo (site/logo-9routerx-128.png, a 128px resize of
               web/public/logo-9routerx.png) inside a solid dark tile. The
               asset's background is transparent, and a floating transparent
               flame on the pale light theme would have no edge — the dashboard
               presents the same mark on a dark panel, so the masthead does
               too. The tile stays dark in BOTH themes. -->
          <span class="wordmark-mark" aria-hidden="true"
            ><img src="logo-9routerx-128.png" alt="9RouterX — Local AI Gateway and Token Saver Logo" width="128" height="128" loading="lazy" decoding="async"
          /></span>
          <span>9RouterX</span>
        </a>
        <button
          class="menu-toggle"
          id="menu-toggle"
          type="button"
          aria-expanded="false"
          aria-controls="site-menu"
          aria-label="Open menu"
        >
          <svg viewBox="0 0 24 24" width="22" height="22" aria-hidden="true" focusable="false">
            <path class="menu-line menu-line-1" d="M3 6h18" />
            <path class="menu-line menu-line-2" d="M3 12h18" />
            <path class="menu-line menu-line-3" d="M3 18h18" />
          </svg>
        </button>
        <nav class="site-nav" id="site-menu" aria-label="Project">
          <!-- The section anchors are ids this page really renders (grep the
               built index.html); Wiki and README are the two other pages. -->
          <a href="#features-title">Features</a>
          <a href="#catalog">Providers</a>
          <a href="#flow">Token Saver</a>
          <a href="#quickstart-title">Quickstart</a>
          <a href="#faq-title">FAQ</a>
          <a href="installation.html">Wiki</a>
          <a href="readme.html">README</a>
          <span class="site-nav-actions">
            <a class="btn btn-ghost nav-github" href="https://github.com/{{ .Repo }}">
              <svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true" focusable="false"><path fill="currentColor" d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27s1.36.09 2 .27c1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.01 8.01 0 0 0 16 8c0-4.42-3.58-8-8-8Z"/></svg>
              Star
            </a>
            <a class="btn btn-primary nav-install" href="#quickstart-title">Install</a>
          </span>
        </nav>
      </div>
    </header>

    <main id="main">
      <!-- The hero: sharp one-line tagline, subheadline, install block, chip
           strip, live numbers, and the real dashboard screenshot. The
           background reuses the dashboard's routing-map underlay (gridline +
           slow accent auras, CSS only); the headline decodes with the same
           text-scramble the dashboard's login headline runs
           (web/src/lib/scramble.ts). Everything respects
           prefers-reduced-motion. -->
      <section class="hero" aria-label="9RouterX at a glance">
        <!-- Decorative glyph layer: three oversized mono glyphs drifting behind
             the content, the login screen's ambient motion in homepage form.
             Pure CSS, aria-hidden, pointer-events none, below .hero-inner. -->
        <div class="hero-glyphs" aria-hidden="true">
          <span>{ }</span>
          <span>&rarr;</span>
          <span>:20128</span>
        </div>
        <div class="hero-inner">
          <p class="hero-eyebrow">Local AI gateway &middot; single binary &middot; Go + Svelte</p>
          <h1 id="hero-title">9RouterX — One Endpoint. Every AI Model. Tokens Saved Automatically.</h1>
          <p class="hero-sub">
            9RouterX is a local LLM gateway and AI router in <strong>one Go binary</strong>. Point
            Claude Code, Codex, Cursor, or any OpenAI-compatible CLI at one endpoint and
            get automatic fallback across subscription, cheap and free tiers &mdash; with a
            token-saver suite that cuts tool-output tokens by 20&ndash;40% and the management
            dashboard embedded.
          </p>

          <!-- The primary element: the README's own install line, typed once on
               load and wired to a copy button. The full command is in the
               markup, so no-JS readers and search engines see it either way.
               npm is the primary path everywhere (README, wiki, this landing):
               the launcher fetches the right platform binary by itself; the
               script installers and Docker stay as alternatives in the
               quickstart below. -->
          <div class="hero-install">
            <div class="install-head">
              <span class="install-label">Install &mdash; npm (any OS)</span>
              <button class="install-copy" id="copy-install" type="button">Copy</button>
            </div>
            <pre><code id="install-cmd" data-cmd="npm install -g 9routerx">npm install -g 9routerx</code><span class="install-caret" aria-hidden="true"></span></pre>
          </div>

          <!-- The two facts an installer wants before clicking: the license and
               the shape of the thing they are installing. -->
          <p class="hero-badges">
            <span class="hero-badge">MIT license</span>
            <span class="hero-badge">Single binary &middot; 5 platforms</span>
          </p>

          <p class="hero-actions">
            <a class="btn btn-primary" href="https://github.com/{{ .Repo }}/releases/latest"
              >GitHub Release</a
            >
            <a class="btn btn-ghost" href="installation.html">Documentation</a>
          </p>

          <!-- Feature chips, from the README's own feature names. -->
          <ul class="hero-chips">
            <li>Token Saver</li>
            <li>Semantic Cache</li>
            <li>GCF Compression</li>
            <li>Guardrails</li>
            <li>Multi-provider Routing</li>
            <li>MCP / A2A</li>
          </ul>

          <!-- Live numbers, only when the build computed them. The catalog
               facts ride the same guards via collectHeroStats. -->
          <dl class="hero-stats">
            {{ if .Stats.Providers }}
            <div class="hero-stat">
              <dd>{{ .Stats.Providers }}</dd>
              <dt>Providers</dt>
            </div>
            {{ end }} {{ if .Stats.FreeModels }}
            <div class="hero-stat">
              <dd>{{ .Stats.FreeModels }}</dd>
              <dt>Free models</dt>
            </div>
            {{ end }} {{ if .Stats.Keyless }}
            <div class="hero-stat">
              <dd>{{ .Stats.Keyless }}</dd>
              <dt>Keyless</dt>
            </div>
            {{ end }} {{ if .Stats.TokenSavings }}
            <div class="hero-stat">
              <dd>{{ .Stats.TokenSavings }}</dd>
              <dt>Token savings</dt>
            </div>
            {{ end }} {{ if .Stats.WikiPages }}
            <div class="hero-stat">
              <dd>{{ .Stats.WikiPages }}</dd>
              <dt>Docs pages</dt>
            </div>
            {{ end }} {{ if .Stats.Version }}
            <div class="hero-stat">
              <dd>v{{ .Stats.Version }}</dd>
              <dt>version</dt>
            </div>
            {{ end }}
          </dl>

          <!-- The real Providers screenshot from docs/screenshots (the same
               capture the README gallery ships), in a framed panel. Lazy and
               sized, like every image on this site. -->
          <figure class="hero-shot">
            <img
              src="docs/screenshots/providers.png"
              alt="Providers page of the 9RouterX dashboard in dark theme — the provider catalog and connection list"
              width="1280"
              height="800"
              loading="lazy"
              decoding="async"
            />
            <figcaption>
              The Providers page &mdash; the dashboard embedded in the same binary you just installed.
            </figcaption>
          </figure>
        </div>
      </section>

      <!-- Landing sections. Every claim, command and answer below is
           README/wiki text, condensed but not invented. -->
      <div class="landing">
        <!-- The catalog: what "400 providers" is made of, with the connectable
             count the build computed (the same number the hero strip shows —
             never a hardcoded figure) and the per-auth breakdown. -->
        <section id="catalog" aria-labelledby="catalog-title">
          <p class="landing-kicker">The catalog</p>
          <h2 id="catalog-title">All behind one endpoint.</h2>
          <p class="landing-lede">
            Chat, media, search, local runtimes, cloud agents &mdash; one catalog, one endpoint,
            one dashboard for every credential.
          </p>
          <p class="catalog-count">
            <span class="catalog-count-num">{{ .Stats.Providers }}</span>
            <span class="catalog-count-label">providers</span>
          </p>
          <!-- A sample, not the catalog: every name below is a real entry in
               internal/providers/provider_registry.go. -->
          <ul class="catalog-chips" aria-label="A sample of the provider catalog">
            <li>OpenAI</li>
            <li>Anthropic</li>
            <li>Gemini</li>
            <li>DeepSeek</li>
            <li>xAI (Grok)</li>
            <li>Mistral</li>
            <li>Groq</li>
            <li>Cerebras</li>
            <li>NVIDIA NIM</li>
            <li>OpenRouter</li>
            <li>Together AI</li>
            <li>Fireworks AI</li>
            <li>HuggingFace</li>
            <li>SiliconFlow</li>
            <li>Azure OpenAI</li>
            <li>AWS Bedrock</li>
            <li>Vertex AI</li>
            <li>Kimi</li>
            <li>ZCode (Z.ai)</li>
            <li>MiniMax Code</li>
            <li>trae</li>
            <li>windsurf</li>
            <li>Zed</li>
            <li>Cursor IDE</li>
            <li>Cline</li>
            <li>OpenAI Codex</li>
            <li>OpenCode Free</li>
            <li>Antigravity</li>
            <li>Gemini Web</li>
            <li>DeepSeek Web</li>
            <li>GitHub Copilot</li>
            <li>Ollama Local</li>
            <li>Local Device</li>
            <li>ComfyUI</li>
          </ul>
          <div class="catalog-breakdown">
            <article class="catalog-card">
              <span class="catalog-num">91</span>
              <span class="catalog-label">API key</span>
              <p>OpenAI &middot; Anthropic &middot; Groq</p>
            </article>
            <article class="catalog-card">
              <span class="catalog-num">28</span>
              <span class="catalog-label">One-click OAuth</span>
              <p>trae &middot; windsurf &middot; Zed</p>
            </article>
            <article class="catalog-card">
              <span class="catalog-num">{{ if .Stats.FreeProviders }}{{ .Stats.FreeProviders }}{{ end }}</span>
              <span class="catalog-label">Free-tier</span>
              <p>OpenCode Free &middot; BluesMinds &middot; Chutes AI &mdash; a free AI API path for side projects and CI</p>
            </article>
            <article class="catalog-card">
              <span class="catalog-num">4</span>
              <span class="catalog-label">Web cookie</span>
              <p>Gemini Web &middot; DeepSeek Web &middot; Perplexity Web (Pro/Max)</p>
            </article>
            <article class="catalog-card catalog-card-keyless">
              <span class="catalog-num">24</span>
              <span class="catalog-label">Keyless models</span>
              <p>Keyless LLM requests: opencode &amp; gemini-web zero-login; antigravity needs a one-time Google login.</p>
            </article>
          </div>
          <div class="codeblock catalog-endpoint">
            <div class="install-head">
              <span class="install-label">The one endpoint every client points at</span>
            </div>
            <pre><code>http://localhost:20128/v1</code></pre>
          </div>
        </section>

        <!-- The six systems, numbered the way the README's own key-features
             list reads. Every card maps to a real README group — fallback,
             token saver, governance, free tier, protocols, ops — so the
             homepage alone covers the core product. -->
        <section id="flow" aria-labelledby="flow-title">
          <p class="landing-kicker">How it works</p>
          <h2 id="flow-title">Keep requests moving.</h2>
          <p class="landing-lede">
            Six systems sit between your CLI and the bill &mdash; the same six the README
            documents in full.
          </p>
          <div class="flow-grid">
            <article class="flow-card">
              <span class="flow-num" aria-hidden="true">01</span>
              <h3>Automatic fallback</h3>
              <p>
                Auto 3-Tier Fallback walks <strong>subscription &rarr; cheap &rarr; free</strong> on
                429s, quota exhaustion and 5xx &mdash; with combo strategies (fallback, round-robin,
                sticky, capacity, fusion), a circuit breaker and model-health probes keeping the
                session alive.
              </p>
              <div class="flow-mock mock-chain" aria-hidden="true">
                <span>subscription</span><span class="mock-arrow">&rarr;</span><span>cheap</span><span class="mock-arrow">&rarr;</span><span>free</span>
              </div>
            </article>
            <article class="flow-card">
              <span class="flow-num" aria-hidden="true">02</span>
              <h3>Token Saver</h3>
              <p>
                RTK compression cuts tool-output tokens by <strong>20&ndash;40%</strong>, with
                50+ per-tool CLI filters, GCF/Tabular Headroom, Context Squeezer and Tool-Call
                Repair riding along.
              </p>
              <div class="flow-mock mock-savings" aria-hidden="true">
                <code>context 18,400 &rarr; 11,040</code>
                <span class="mock-saved">saved ~40%</span>
              </div>
            </article>
            <article class="flow-card">
              <span class="flow-num" aria-hidden="true">03</span>
              <h3>Governance per key</h3>
              <p>
                Daily cost ceilings with hard cutoff checked at request start, rate limits, IP
                whitelists, per-key system prompts, plan templates &mdash; plus guardrails with PII
                masking and an audit log.
              </p>
              <div class="flow-mock" aria-hidden="true">
                <code>$0.00 this month &middot; 50 req/min</code>
              </div>
            </article>
            <article class="flow-card">
              <span class="flow-num" aria-hidden="true">04</span>
              <h3>Free tier &amp; keyless</h3>
              <p>
                <strong>{{ if .Stats.FreeProviders }}{{ .Stats.FreeProviders }}{{ end }}</strong> free-tier providers and <strong>{{ if .Stats.FreeModels }}{{ .Stats.FreeModels }}{{ end }}</strong> free models,
                <strong>{{ if .Stats.Keyless }}{{ .Stats.Keyless }}{{ end }}</strong> of them keyless &mdash; zero-login via opencode and gemini-web;
                antigravity needs a one-time Google login.
              </p>
              <div class="flow-mock mock-keyless" aria-hidden="true">
                <code>$0.00</code>
                <span class="mock-chip">oc/</span>
                <span class="mock-chip">antigravity (login once)</span>
              </div>
            </article>
            <article class="flow-card">
              <span class="flow-num" aria-hidden="true">05</span>
              <h3>One endpoint, multi-protocol</h3>
              <p>
                OpenAI Chat Completions, Claude Messages, Gemini and the Responses API on
                <code>/v1</code> &mdash; the Claude Code proxy, the Codex proxy and the Cursor proxy
                are that one endpoint, with Cline and Copilot along for the ride.
              </p>
              <div class="flow-mock" aria-hidden="true">
                <code>POST /v1/chat/completions</code>
                <span class="mock-ok">200 OK</span>
              </div>
            </article>
            <article class="flow-card">
              <span class="flow-num" aria-hidden="true">06</span>
              <h3>Ops &amp; performance</h3>
              <p>
                Semantic cache and prompt cache, logging with a payload inspector, tracing, uptime,
                security log, webhooks and a Telegram bot &mdash; A2A + MCP server, one
                Golang binary with tray, tunnel and Docker.
              </p>
              <div class="flow-mock mock-ops" aria-hidden="true">
                <span class="mock-chip">cache hit</span>
                <span class="mock-chip">trace</span>
                <span class="mock-chip">mcp</span>
              </div>
            </article>
          </div>
        </section>

        <section aria-labelledby="features-title">
          <p class="landing-kicker">What you get</p>
          <h2 id="features-title">Four systems between your CLI and the bill</h2>
          <p class="landing-lede">
            The condensed version of the feature list &mdash; the full inventory lives in the
            <a href="readme.html">README</a>, and the wiki documents every knob.
          </p>
          <div class="feature-grid">
            <article class="feature-card">
              <span class="feature-num">01</span>
              <h3>RTK Token Saver</h3>
              <p>
                Auto-compresses <code>tool_result</code> content &mdash; git diffs, grep output,
                file listings &mdash; before it reaches the model: 20&ndash;40% fewer tokens on
                agentic workloads. Anti-slop injector, context squeezer, per-tool output filters
                and JSON guard ride along.
              </p>
            </article>
            <article class="feature-card">
              <span class="feature-num">02</span>
              <h3>Semantic cache + prompt cache</h3>
              <p>
                Repeated identical requests are served from cache instead of the provider, cutting
                cost and latency for multi-agent loops and CLI re-runs. Semantic hits are
                attributed in usage analytics; the prompt cache is a bounded LRU on the exact
                prompt.
              </p>
            </article>
            <article class="feature-card">
              <span class="feature-num">03</span>
              <h3>Guardrails &amp; per-key governance</h3>
              <p>
                Daily cost ceilings with hard cutoff, request limits, IP whitelists, per-key system
                prompts and endpoint permissions &mdash; enforced per API key, with a security
                event log, SSRF guard and audit log v2 behind them.
              </p>
            </article>
            <article class="feature-card">
              <span class="feature-num">04</span>
              <h3>Multi-provider routing</h3>
              <p>
                A 3-tier circuit breaker across the subscription &rarr; cheap &rarr; free chain,
                with per-combo strategies: fallback, round-robin, sticky, capacity, fusion,
                cache-optimized, auto, quota-weighted and reset-aware.
              </p>
            </article>
          </div>
        </section>

        <section aria-labelledby="quickstart-title">
          <p class="landing-kicker">Quickstart</p>
          <h2 id="quickstart-title">Install, run, point your CLI</h2>
          <p class="landing-lede">
            Defaults are enough for most people &mdash; port <code>20128</code>, data in
            <code>~/.9router</code>, no flags needed.
          </p>
          <ol class="steps">
            <li class="step">
              <h3>Install</h3>
              <p>
                One line, any OS &mdash; npm installs the right binary for your platform
                automatically (Windows, macOS Intel/Apple Silicon, Linux x64/ARM64). Requires
                Node.js 18+; the gateway binary itself has no runtime dependencies.
              </p>
              <div class="codeblock">
                <div class="install-head">
                  <span class="install-label">npm &mdash; any OS</span>
                </div>
                <pre><code>npm install -g 9routerx</code></pre>
              </div>
              <div class="codeblock">
                <div class="install-head">
                  <span class="install-label">alternative &mdash; script installer (same binaries)</span>
                </div>
                <pre><code>curl -fsSL https://raw.githubusercontent.com/yanstd888/9routerx/main/install.sh | bash</code></pre>
              </div>
              <div class="codeblock">
                <div class="install-head">
                  <span class="install-label">alternative &mdash; container</span>
                </div>
                <pre><code>docker run -d --name 9routerx --restart unless-stopped \
  -p 20128:20128 -v "$HOME/.9router:/data" \
  -e PORT=20128 -e DATA_DIR=/data \
  ghcr.io/yanstd888/9routerx:latest</code></pre>
              </div>
            </li>
            <li class="step">
              <h3>Run it</h3>
              <p>
                Then open the dashboard at <code>http://localhost:20128</code> &mdash; the default
                local password is <code>123456</code>; change it in Settings &rarr; Profile.
              </p>
              <div class="codeblock">
                <div class="install-head">
                  <span class="install-label">shell</span>
                </div>
                <pre><code>9routerx
# Dashboard: http://localhost:20128 (Default password: 123456)</code></pre>
              </div>
            </li>
            <li class="step">
              <h3>Point your CLI at it</h3>
              <p>
                Anything that speaks OpenAI Chat Completions, Claude Messages, Responses, or
                Ollama-compatible chat. The
                <a href="client-setup.html">wiki's client setup page</a> has per-tool snippets.
                Create a local key in Settings &rarr; API Keys &rarr; Create Key first:
                with 0 keys, requests return <code>401 Authentication required</code>. The default
                dashboard password is <code>123456</code> &mdash; change it in Settings &rarr;
                Profile.
              </p>
              <div class="codeblock">
                <div class="install-head">
                  <span class="install-label">curl &mdash; one request through the gateway</span>
                </div>
                <pre><code>curl http://localhost:20128/v1/chat/completions \
  -H "Authorization: Bearer $9ROUTERX_API_KEY" \
  -d '{"model":"auto","messages":[{"role":"user","content":"Hello"}]}'</code></pre>
              </div>
              <div class="codeblock">
                <div class="install-head">
                  <span class="install-label">client settings</span>
                </div>
                <pre><code>Endpoint: http://localhost:20128/v1
API Key:  [Settings &rarr; API Keys &rarr; Create Key]
Model:    antigravity/gemini-3.7-flash-medium
# Antigravity: sign in with Google once (free)
# Zero-login alternative: oc/big-pickle (OpenCode Free)</code></pre>
              </div>
            </li>
          </ol>
        </section>

        <!-- Community, honestly: one repo, one channel, one license. No
             invented stars, quotes or reviews — the cards link to the real
             places. -->
        <section id="community" aria-labelledby="community-title">
          <p class="landing-kicker">Community</p>
          <h2 id="community-title">Growing in the open.</h2>
          <p class="landing-lede">One repository, one channel, one license &mdash; everything happens in public.</p>
          <div class="community-grid">
            <article class="community-card">
              <h3>GitHub</h3>
              <p>
                Source, issues and releases live in the open at
                <code>{{ .Repo }}</code>. Star the repo to catch each release.
              </p>
              <a class="btn btn-ghost" href="https://github.com/{{ .Repo }}">Star on GitHub</a>
            </article>
            <article class="community-card">
              <h3>Telegram</h3>
              <p>
                Release notes, setup tips and support (Bahasa Indonesia) at the AI Club channel
                and group.
              </p>
              <a class="btn btn-ghost" href="https://t.me/aiclub_id">Join @aiclub_id</a>
            </article>
            <article class="community-card">
              <h3>Contribute</h3>
              <p>
                MIT-licensed: fork it, patch it, ship it. The contributing guide and the wiki
                document how the pieces fit.
              </p>
              <a class="btn btn-ghost" href="contributing.html">Read the guide</a>
            </article>
          </div>
        </section>

        <section aria-labelledby="faq-title">
          <p class="landing-kicker">FAQ</p>
          <h2 id="faq-title">Questions the docs answer most</h2>
          <p class="landing-lede">
            The README's own FAQ &mdash; every answer below is documented in full there and in the
            wiki.
          </p>
          <div class="faq-list">
            <details>
              <summary>Is 9RouterX really free?</summary>
              <p>
                Yes &mdash; MIT-licensed and free to run. The gateway itself costs nothing; you
                bring your own provider accounts, and its whole design pushes traffic toward the
                free and cheap tiers (the free-tier catalog, the circuit breaker, and per-key
                budget ceilings all serve that goal).
              </p>
            </details>
            <details>
              <summary>Does it work with Claude Code, Codex, Cursor, or Cline?</summary>
              <p>
                Yes &mdash; anything that speaks the OpenAI Chat Completions API, the Claude
                Messages API, the Responses API, or Ollama-compatible chat points at
                <code>http://localhost:20128/v1</code> with an API key minted in the dashboard. The
                wiki's <a href="client-setup.html">client setup page</a> has per-tool snippets.
              </p>
            </details>
            <details>
              <summary>How is this different from running Ollama?</summary>
              <p>
                Ollama serves local models. 9RouterX is a router in front of cloud and subscription
                providers &mdash; it fails over between your subscription quota, cheap paid models,
                and free tiers, and adds token compression, caching, and per-key governance on
                top. The two compose fine: an Ollama endpoint can be one of the providers.
              </p>
            </details>
            <details>
              <summary>Do I have to migrate my data from 9Router?</summary>
              <p>
                No. Point 9routerx at the same <code>DATA_DIR</code> and it opens the same SQLite
                database &mdash; providers, combos, keys, and history carry over as-is. There is
                no import step and no migration.
              </p>
            </details>
            <details>
              <summary>Can I limit what a shared API key can do?</summary>
              <p>
                Yes &mdash; that is the per-key governance suite: daily cost ceilings with hard
                cutoff, request limits, IP whitelists, per-key system prompts, and endpoint
                permissions, optionally templated via plans and stamped across many keys.
              </p>
            </details>
          </div>
        </section>
      </div>

      <!-- The closing CTA: the install command one last time, in the same
           copyable pill the hero carries, then the two honest lines. -->
      <section class="cta" aria-labelledby="cta-title">
        <h2 id="cta-title">Run your own AI router in one command.</h2>
        <div class="hero-install cta-install">
          <div class="install-head">
            <span class="install-label">npm &mdash; any OS</span>
            <button class="install-copy" id="copy-cta" type="button">Copy</button>
          </div>
          <pre><code id="cta-cmd" data-cmd="npm install -g 9routerx">npm install -g 9routerx</code></pre>
        </div>
        <p class="cta-note">MIT licensed. Free to run, forever. <a href="readme.html">Prefer the full README? Open it here</a>.</p>
      </section>
    </main>

` + colophon + `

    <script>
      // Hero behaviour: headline decode, install-command typing, copy button.
      // Small, inline, dependency-free — and every effect stands down under
      // prefers-reduced-motion.
      (function () {
        var reduced = window.matchMedia("(prefers-reduced-motion: reduce)").matches;

        // 0) Mobile menu. The toggle only exists because the panel is closed
        //    by default under JS; without JS the panel renders open (the
        //    html.js gate in the stylesheet keeps a no-JS reader one scroll
        //    away from every link). Escape closes, a link click closes, and
        //    resizing past the breakpoint closes.
        var root = document.documentElement;
        root.classList.add("js");

        // 0b) Reveal-on-scroll: sections ease up from a slight offset as they
        //     enter the viewport. Transform+opacity only (never layout), driven
        //     by IntersectionObserver, and skipped entirely when the visitor
        //     prefers reduced motion — under that the sections simply render.
        if (!reduced && "IntersectionObserver" in window) {
          var targets = document.querySelectorAll("section:not(.hero)");
          Array.prototype.forEach.call(targets, function (el) {
            el.classList.add("reveal");
          });
          var io = new IntersectionObserver(
            function (entries) {
              entries.forEach(function (entry) {
                if (entry.isIntersecting) {
                  entry.target.classList.add("reveal-in");
                  io.unobserve(entry.target);
                }
              });
            },
            { rootMargin: "0px 0px -10% 0px" }
          );
          Array.prototype.forEach.call(targets, function (el) {
            io.observe(el);
          });
        }
        var toggle = document.getElementById("menu-toggle");
        var menu = document.getElementById("site-menu");
        var setMenu = function (open) {
          if (!toggle || !menu) return;
          root.classList.toggle("menu-open", open);
          menu.classList.toggle("open", open);
          toggle.setAttribute("aria-expanded", open ? "true" : "false");
          toggle.setAttribute("aria-label", open ? "Close menu" : "Open menu");
        };
        if (toggle && menu) {
          toggle.addEventListener("click", function () {
            setMenu(!menu.classList.contains("open"));
          });
          menu.addEventListener("click", function (e) {
            if (e.target instanceof Element && e.target.closest("a")) setMenu(false);
          });
          document.addEventListener("keydown", function (e) {
            if (e.key === "Escape") setMenu(false);
          });
          window.addEventListener("resize", function () {
            if (window.innerWidth > 768) setMenu(false);
          });
        }

        // 1) Headline text-scramble / decode. Same glyph set, same <=500ms
        //    window and same timer-based settle net as the dashboard's
        //    web/src/lib/scramble.ts: letters cycle random mono glyphs and
        //    settle left to right, one shot, never looping. The settle timer
        //    guarantees the authored text even if rAF pauses (hidden tab).
        var GLYPHS = "x%@o8s#>";
        var title = document.getElementById("hero-title");
        if (title && !reduced) {
          var original = title.textContent;
          var duration = 280 + Math.random() * 200;
          var start = performance.now();
          var raf = 0;
          var settle = function () {
            if (raf) cancelAnimationFrame(raf);
            raf = 0;
            title.textContent = original;
          };
          var settleTimer = setTimeout(settle, duration + 120);
          var step = function (now) {
            var progress = Math.min(1, (now - start) / duration);
            var out = "";
            for (var i = 0; i < original.length; i++) {
              var ch = original[i];
              if (ch === " " || Math.random() < progress * progress) {
                out += ch;
              } else {
                out += GLYPHS[(Math.random() * GLYPHS.length) | 0];
              }
            }
            title.textContent = out;
            if (progress < 1) {
              raf = requestAnimationFrame(step);
            } else {
              clearTimeout(settleTimer);
              settle();
            }
          };
          raf = requestAnimationFrame(step);
        }

        // 2) Install command: typed once, fast (~500ms). The markup already
        //    holds the full command, so the effect only ever ADDS motion —
        //    no-JS readers, search engines and reduced-motion readers all see
        //    the command without running a line of script.
        var cmd = document.getElementById("install-cmd");
        if (cmd && !reduced) {
          var full = cmd.getAttribute("data-cmd") || cmd.textContent;
          var typed = 0;
          cmd.textContent = "";
          var typeTimer = setInterval(function () {
            typed += 2;
            if (typed >= full.length) {
              cmd.textContent = full;
              clearInterval(typeTimer);
            } else {
              cmd.textContent = full.slice(0, typed);
            }
          }, 24);
        }

        // 3) Copy buttons. Every .install-copy copies the command its own
        //    install block carries in a [data-cmd] code element — the hero's
        //    and the closing CTA's, which reuse the same pattern, so one
        //    handler serves both.
        var done = function (btn, ok) {
          btn.textContent = ok ? "Copied" : "Copy failed";
          setTimeout(function () {
            btn.textContent = "Copy";
          }, 1600);
        };
        var copyText = function (btn, text) {
          if (navigator.clipboard && navigator.clipboard.writeText) {
            navigator.clipboard.writeText(text).then(
              function () {
                done(btn, true);
              },
              function () {
                done(btn, false);
              }
            );
          } else {
            var ta = document.createElement("textarea");
            ta.value = text;
            document.body.appendChild(ta);
            ta.select();
            var ok = false;
            try {
              ok = document.execCommand("copy");
            } catch (e) {
              ok = false;
            }
            document.body.removeChild(ta);
            done(btn, ok);
          }
        };
        var blocks = document.querySelectorAll(".install-copy");
        for (var b = 0; b < blocks.length; b++) {
          (function (btn) {
            var block = btn.closest(".hero-install");
            var source = block ? block.querySelector("code[data-cmd]") : null;
            if (!source) return;
            btn.addEventListener("click", function () {
              copyText(btn, source.getAttribute("data-cmd") || source.textContent);
            });
          })(blocks[b]);
        }
      })();
    </script>
  </body>
</html>
`

// colophon is the footer both published pages share — the homepage and
// readme.html — kept in exactly one place so the two cannot drift. It is
// spliced into both templates as a Go constant expression, and both execute it
// with .Repo, .Year and the blob helper in scope: a brand row, three link
// columns, the legal line, and the oversized wordmark finale with the glow
// rising behind it.
const colophon = `    <footer class="colophon">
      <div class="colophon-inner">
        <div class="colophon-brand">
          <a class="wordmark" href="index.html">
            <span class="wordmark-mark" aria-hidden="true"
              ><img src="logo-9routerx-128.png" alt="9RouterX — Local AI Gateway and Token Saver Logo" width="128" height="128" loading="lazy" decoding="async"
            /></span>
            <span>9RouterX</span>
          </a>
          <p>Local AI gateway and token saver. One endpoint, 400 providers.</p>
        </div>
        <nav class="colophon-columns" aria-label="Footer">
          <div class="colophon-col">
            <h3>Product</h3>
            <ul>
              <li><a href="providers.html">Providers</a></li>
              <li><a href="token-saver.html">Token Saver</a></li>
              <li><a href="dashboard.html">Dashboard</a></li>
              <li><a href="cli.html">CLI</a></li>
              <li><a href="installation.html">Installation</a></li>
            </ul>
          </div>
          <div class="colophon-col">
            <h3>Resources</h3>
            <ul>
              <li><a href="security.html">Security</a></li>
              <li><a href="https://github.com/{{ .Repo }}/releases">Releases</a></li>
              <li><a href="https://www.npmjs.com/package/9routerx">npm package</a></li>
              <li><a href="readme.html">Full README</a></li>
            </ul>
          </div>
          <div class="colophon-col">
            <h3>Community</h3>
            <ul>
              <li><a href="https://t.me/aiclub_id"><svg class="ico" viewBox="0 0 24 24" width="16" height="16" aria-hidden="true"><path d="M21.8 3.2 18.1 20.3c-.3 1.1-1 1.4-2 .9l-5.4-4-2.6 2.5c-.3.3-.6.5-1.2.5l.4-5.7 9.8-8.9c.4-.4-.1-.6-.6-.3L6.6 12.6 1.5 11c-1.1-.3-1.1-1.1.2-1.6l18.6-7.2c.9-.3 1.6.2 1.5 1Z"/></svg> Telegram group</a></li>
              <li><a href="https://github.com/{{ .Repo }}">GitHub repo</a></li>
              <li><a href="https://github.com/{{ .Repo }}/issues">GitHub Issues</a></li>
            </ul>
          </div>
        </nav>
        <p class="colophon-legal">
          &copy; {{ .Year }} 9RouterX. MIT licensed. A Go + Svelte source port continuing
          <a href="https://github.com/decolua/9router">9Router</a> and
          <a href="https://github.com/luqman-v1/9router-go">9router-go</a>; the ownership
          inventory lives in <a href="{{ blob "ATTRIBUTION.md" }}">ATTRIBUTION.md</a>.
        </p>
      </div>
      <!-- The finale: an oversized wordmark cropped by the page edge, with the
           dashboard's accent glow rising behind it. Decorative only — a screen
           reader already met the brand in the brand row above. The wordmark is
           drawn by the ::after pseudo-element alone: real text content here
           would render a second, small copy of the brand between the legal
           line and the glow. -->
      <div class="colophon-finale" aria-hidden="true"></div>
    </footer>`

// readmeTemplate is the chrome for readme.html — the full README on its own
// page now that the homepage is pure design. Same masthead, footer and
// stylesheet as the homepage so the two read as one site; the article gets the
// same .prose treatment the wiki pages have, without the sidebar: the README is
// one document, not a section of docs. The README's own H1 stays an H1 here —
// the page belongs to it — and the theme boot script matches the wiki's so a
// choice made anywhere holds everywhere.
var readmeTemplate = `<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>README — 9RouterX</title>
    <meta name="description" content="The full 9RouterX README: features, quickstart, provider catalog and FAQ for the single-binary local AI gateway." />
    <link rel="canonical" href="https://yanstd888.github.io/9routerx/readme.html" />
    <meta name="robots" content="index, follow, max-image-preview:large, max-snippet:-1" />
    <link rel="alternate" type="text/plain" title="LLM documentation map" href="llms.txt" />
    <link rel="alternate" type="text/plain" title="Full LLM documentation" href="llms-full.txt" />
    <link rel="preload" href="fonts/manrope-latin.woff2" as="font" type="font/woff2" crossorigin />
    <link rel="stylesheet" href="style.css" />` + `
    <link rel="icon" href="favicon.ico" sizes="32x32" />
    <link rel="icon" type="image/png" href="favicon-32x32.png" />
    <link rel="apple-touch-icon" href="apple-touch-icon.png" />
    <meta property="og:image" content="` + ogImageURL + `" />
    <style>
      /* Article width for the standalone README. The .prose typography and the
         table scroll wrappers come from style.css; this only frames them. */
      .readme-article {
        max-width: 860px;
        margin: 0 auto;
        padding: 2.5rem 1.25rem 4rem;
      }
      @media (min-width: 768px) {
        .readme-article {
          padding: 3.5rem 2rem 5rem;
        }
      }
      /* The nav above the README: this page's plain <nav> gets no rule from
         style.css (the homepage's links moved to .site-nav), so without this
         it renders as cramped, underlined, blue links — one sentence, not a
         bar. Same look as the homepage navbar: muted, spaced, accent hover. */
      .masthead nav {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: 1.25rem;
        font-size: 0.9375rem;
      }
      .masthead nav a {
        display: inline-block;
        padding: 0.6rem 0;
        color: var(--text-muted);
        text-decoration: none;
        transition: color var(--ease) 0.2s;
      }
      .masthead nav a:hover {
        color: var(--link);
        text-decoration: underline;
        text-decoration-thickness: 2px;
        text-underline-offset: 3px;
      }
      /* Icon sizing for the svg.ico markers injected by icons.go. This page
         embeds the README body, so it needs the same block the homepage
         carried before the landing split — without it the icons render at
         the browser's 300x150 SVG default with a solid black fill (the
         "giant black circle" bug). */
      .prose svg.ico {
        fill: none;
        stroke: currentColor;
        stroke-width: 2;
        stroke-linecap: round;
        stroke-linejoin: round;
        width: 1em;
        height: 1em;
        vertical-align: -0.15em;
      }
      .prose h2 svg.ico,
      .prose h3 svg.ico {
        width: 1.15em;
        height: 1.15em;
        vertical-align: -0.18em;
        margin-right: 0.45em;
      }
      .prose a svg.ico {
        vertical-align: -0.12em;
        margin-right: 0.3em;
      }
      .prose li svg.ico {
        margin-right: 0.4em;
      }
      .prose ul.md-pros,
      .prose ul.md-cons {
        list-style: none;
        padding-left: 1.5rem;
      }
      .prose ul.md-pros svg.ico {
        color: var(--ok);
      }
      .prose ul.md-cons svg.ico {
        color: var(--err);
      }
    </style>
    <script>
      // Apply the stored theme before the first paint — the same snippet the
      // wiki pages run, reading the same key the dashboard writes.
      (function () {
        try {
          var stored = localStorage.getItem("9router-theme");
          if (stored !== "light" && stored !== "dark") return;
          var root = document.documentElement;
          root.classList.toggle("dark", stored === "dark");
          root.classList.toggle("light", stored === "light");
        } catch (e) {
          // Storage unavailable: the media query stands as the theme.
        }
      })();
    </script>
  </head>
  <body>
    <a class="skip-link" href="#main">Skip to content</a>

    <header class="masthead">
      <div class="masthead-inner">
        <a class="wordmark" href="index.html">
          <span class="wordmark-mark" aria-hidden="true"
            ><img src="logo-9routerx-128.png" alt="9RouterX — Local AI Gateway and Token Saver Logo" width="128" height="128" loading="lazy" decoding="async"
          /></span>
          <span>9RouterX</span>
        </a>
        <nav aria-label="Project">
          <a href="index.html">Home</a>
          <a href="installation.html">Wiki</a>
          <a href="https://github.com/{{ .Repo }}">Repository</a>
          <a href="https://github.com/{{ .Repo }}/releases">Releases</a>
          <a href="https://t.me/aiclub_id"><svg class="ico" viewBox="0 0 24 24" width="16" height="16" aria-hidden="true"><path d="M21.8 3.2 18.1 20.3c-.3 1.1-1 1.4-2 .9l-5.4-4-2.6 2.5c-.3.3-.6.5-1.2.5l.4-5.7 9.8-8.9c.4-.4-.1-.6-.6-.3L6.6 12.6 1.5 11c-1.1-.3-1.1-1.1.2-1.6l18.6-7.2c.9-.3 1.6.2 1.5 1Z"/></svg> Telegram group</a>
        </nav>
      </div>
    </header>

    <main id="main">
      <!-- The full README, rendered from README.md by tools/sitegen on every
           push to main. The HTML passes through unescaped because it is this
           repository's own README: the same file GitHub renders for everyone
           reading the repo. -->
      <article class="prose readme-article">{{ .Body }}</article>
    </main>

` + colophon + `
  </body>
</html>
`
