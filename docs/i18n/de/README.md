# 9RouterX — Kostenloser KI-Router und Token-Sparer (eine einzige Binary)

**Leistungsstarkes lokales KI-Gateway und OpenAI-/Anthropic-kompatibler LLM-Router, kompiliert in eine einzige Go-Binary.**

> Dies ist die deutsche Übersetzung der [Haupt-README](../../../README.md). Das Hauptdokument bleibt auf Englisch; diese Seite ist für deutschsprachige Leserinnen und Leser gedacht. Bei Abweichungen ist die englische README die Referenz.

## Überblick

9RouterX ist eine **selbst gehostete** Alternative zu 9Router und LiteLLM — eine einzige native Go-Binary, die dir gehört: Finanz-Governance pro Schlüssel, semantisches Caching und <!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> kostenlose Modelle (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> ohne Schlüssel), lokal auf Port `20128`.

- Reduziert den Token-Verbrauch von Tool-Ausgaben um **20–40 %**.
- Automatisiert gestuftes Failover (**Abo → Günstig → Kostenlos**).
- Routet an **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> KI-Anbieter** und **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> kostenlose Modelle** — ohne Node.js-Runtime-Overhead.

## Schnellstart

Installiere 9RouterX, erstelle den API-Schlüssel deines lokalen Gateways im Dashboard auf Port `20128` und sende deine erste Completion in 3 Schritten.

### 1. 9RouterX installieren

> **Umstieg von 9Router?** Deine vorhandenen SQLite-Daten bleiben automatisch erhalten. Führe `9routerx service take-over` aus, um den bisherigen Gateway-Prozess und seinen Autostart-Dienst in einem Schritt zu ersetzen.

**Option A — Per npm (empfohlen für Linux, macOS und Windows; Node.js >= 18 wird nur zum Installieren des Wrappers benötigt):**

```bash
npm install -g 9routerx
```

**Option B — Per offiziellem Installationsskript (Linux / macOS / Windows):**

```bash
# Linux & macOS
curl -fsSL https://raw.githubusercontent.com/yanstd888/9routerx/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/yanstd888/9routerx/main/install.ps1 | iex
```

**Option C — Fertige Standalone-Binary:**

Lade `9routerx-linux-amd64`, `9routerx-linux-arm64`, `9routerx-darwin-amd64`, `9routerx-darwin-arm64` oder `9routerx-windows-amd64.exe` aus den [GitHub Releases](https://github.com/yanstd888/9routerx/releases) herunter. Es sind direkte ausführbare Dateien, keine Archive; verifiziere sie mit `SHA256SUMS.txt`.

### 2. Starten und einen API-Schlüssel erstellen

```bash
9routerx
# Dashboard: http://localhost:20128 (Erstpasswort: 123456 — unter Settings → Profile ändern)
# Weiter: Settings → API Keys → Create Key → Schlüssel kopieren (sk-...)
```

- **Erst-Login:** Der erste Zugang nutzt das Kompatibilitätspasswort `123456`. Ändere es sofort unter **Settings → Profile**.
- **Hinweis zur Gateway-Authentifizierung:** `RequireApiKey` prüft Client-Schlüssel gegen deine lokale SQLite-Datenbank (`0 konfigurierte Schlüssel = 401 Authentication required`). Erstelle immer mindestens einen Gateway-API-Schlüssel (`sk-...`) unter **Settings → API Keys**, bevor du eine Anfrage sendest.

### 3. Erste Anfrage senden (OpenCode ohne Schlüssel, ohne Upstream-Login)

Sobald dein lokaler Gateway-Schlüssel (`sk-DEIN-SCHLUESSEL`) erstellt ist, teste ihn direkt mit `oc/big-pickle` von OpenCode Free — ganz ohne Upstream-Login.

```bash
curl http://127.0.0.1:20128/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-DEIN-SCHLUESSEL" \
  -d '{
    "model": "oc/big-pickle",
    "messages": [
      {"role": "user", "content": "Prüfe das lokale 9RouterX-Gateway auf Port 20128 in einem Satz."}
    ]
  }'
```

## Anbieter-Verbindungen (Providers)

Öffne das Dashboard unter `http://localhost:20128`, gehe zu **Providers** und füge für jeden Anbieter, den du nutzt, eine Verbindung hinzu:

- **API-Schlüssel (API key):** Füge den Schlüssel deines Anbieters ein (OpenAI, DeepSeek, Groq und andere).
- **OAuth / Abo:** Melde dich einmalig über den OAuth-Flow des Anbieters an (Antigravity, Claude und andere).
- **Ohne Schlüssel (keyless):** Einige kostenlose Modelle lassen sich ganz ohne Schlüssel nutzen.

Jede Verbindung hat eine Priorität und einen Aktiv-Status. 9RouterX nutzt diese Reihenfolge, um das Konto auszuwählen, wenn ein Modell angefragt wird.

## Combo (gestuftes Failover)

Ein **Combo** ist eine Kette von Modellen, die der Reihe nach versucht werden, wenn das Hauptmodell fehlschlägt oder sein Kontingent erschöpft ist. Die Standard-Fallback-Strategie lautet **Abo → Günstig → Kostenlos**:

1. Zuerst wird dein Abo-Modell versucht.
2. Ist das Kontingent erschöpft, geht es mit einem günstigen Modell weiter.
3. Schlägt auch das fehl, folgt ein kostenloses Modell.

Erstelle ein Combo im Dashboard (**Combos → Create**), wähle die Modelle aus und richte deinen Client auf diesen Combo-Namen. Fällt ein Modell aus, versucht 9RouterX automatisch den nächsten Kandidaten — ohne dass du die Client-Konfiguration ändern musst.

## Katalog kostenloser KI-Anbieter und Modelle ohne Schlüssel

9RouterX unterstützt **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> KI-Anbieter** und **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> kostenlose Modelle** (davon <!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> ohne Schlüssel). Die kostenlosen Modelle lassen sich ohne kostenpflichtigen API-Schlüssel nutzen — praktisch, um das Gateway ohne Kosten zu testen.

Öffne **Free Providers** im Dashboard für den vollständigen Katalog oder lies den Abschnitt [Free AI Providers and Keyless Models Catalog](../../../README.md#free-ai-providers-and-keyless-models-catalog) in der englischen README.

Der vollständige, täglich aktualisierte Katalog kostenloser KI-Dienste in 13 Kategorien (nicht nur LLMs: Chat, Coding, Bild, Video, Audio, GPU, Credits und mehr) steht in [awesome-free-ai](https://github.com/yanstd888/awesome-free-ai).

## Optionale Umgebungsvariablen

Einige Verhaltensweisen werden über Umgebungsvariablen (env) gesteuert. Alle sind **standardmäßig AUS** — ohne sie zu setzen, bleibt das bisherige Verhalten erhalten:

| Variable | Wirkung |
| :--- | :--- |
| `9ROUTERX_MAX_REQUEST_BODY_BYTES` | Globales Limit in Bytes für den JSON-Body der Anfrage (standardmäßig `10MB`). |
| `9ROUTERX_REQUEST_REDACTION` | Maskiert sensible Werte (Bearer-Tokens, API-Schlüssel) in den Request-Detail-Logs. Nicht gesetzt = vollständiges Detail wird gespeichert (Standard). |
| `9ROUTERX_RESPONSE_COMPRESSION` | Komprimiert nicht gestreamte Antworten per gzip. Nicht gesetzt = keine Komprimierung (Standard). |
| `9ROUTERX_TOOL_CATALOG_SHRINK` | Komprimiert das `tools`-Array von Chat-Anfragen, um Tokens zu sparen. Nicht gesetzt = Katalog wird unverändert gesendet (Standard). |

Die vollständige Tabelle steht in der englischen README.

## Weiterführende Dokumentation

- Installations- und Migrationsanleitung: [Wiki — installation](https://9routerx.yanstd.dev/installation.html)
- Haupt-README (Englisch): [README.md](../../../README.md)
- Mitwirken: [CONTRIBUTING.md](../../../CONTRIBUTING.md)

---

**9RouterX — alle Ports und Quellcode-Änderungen von [yanstd888](https://github.com/yanstd888/).**
