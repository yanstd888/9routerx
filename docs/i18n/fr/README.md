# 9RouterX — Routeur IA gratuit et économe en tokens (un seul binaire)

**Passerelle IA locale haute performance et routeur LLM compatible OpenAI/Anthropic, compilée en un seul binaire Go.**

> Ceci est la traduction française du [README principal](../../../README.md). Le document principal reste en anglais ; cette page est destinée aux lecteurs francophones. En cas de divergence, le README en anglais fait référence.

## Aperçu

9RouterX est une alternative **auto-hébergée** à 9Router et LiteLLM — un seul binaire Go natif qui vous appartient : gouvernance financière par clé, cache sémantique et <!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> modèles gratuits (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> sans clé), exécuté localement sur le port `20128`.

- Réduit la consommation de tokens en sortie des outils de **20 à 40 %**.
- Automatise le basculement par niveaux (**Abonnement → Économique → Gratuit**).
- Route vers **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> fournisseurs d'IA** et **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> modèles gratuits**, sans la surcharge d'un runtime Node.js.

## Démarrage rapide

Installez 9RouterX, créez la clé API de votre passerelle locale dans le tableau de bord sur le port `20128`, puis envoyez votre première complétion en 3 étapes.

### 1. Installer 9RouterX

> **Vous migrez depuis 9Router ?** Vos données SQLite existantes sont conservées automatiquement. Exécutez `9routerx service take-over` pour remplacer l'ancien processus de passerelle et son service de démarrage automatique du système en une seule étape.

**Option A — Via npm (recommandé pour Linux, macOS et Windows ; Node.js >= 18 n'est requis que pour installer le wrapper) :**

```bash
npm install -g 9routerx
```

**Option B — Via le script d'installation officiel (Linux / macOS / Windows) :**

```bash
# Linux & macOS
curl -fsSL https://raw.githubusercontent.com/yanstd888/9routerx/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/yanstd888/9routerx/main/install.ps1 | iex
```

**Option C — Binaire autonome prêt à l'emploi :**

Téléchargez `9routerx-linux-amd64`, `9routerx-linux-arm64`, `9routerx-darwin-amd64`, `9routerx-darwin-arm64` ou `9routerx-windows-amd64.exe` depuis [GitHub Releases](https://github.com/yanstd888/9routerx/releases). Ce sont des exécutables directs, pas des archives compressées ; vérifiez-les avec `SHA256SUMS.txt`.

### 2. Lancer et créer une clé API

```bash
9routerx
# Dashboard : http://localhost:20128 (Mot de passe initial : 123456 — changez-le dans Settings → Profile)
# Ensuite : Settings → API Keys → Create Key → copiez votre clé (sk-...)
```

- **Première connexion :** le premier accès utilise le mot de passe de compatibilité `123456`. Changez-le immédiatement dans **Settings → Profile**.
- **Remarque sur l'authentification de la passerelle :** `RequireApiKey` valide les clés client par rapport à votre base de données SQLite locale (`0 clés configurées = 401 Authentication required`). Créez toujours au moins une clé API de passerelle (`sk-...`) dans **Settings → API Keys** avant d'envoyer une requête.

### 3. Envoyer votre première requête (OpenCode sans clé, sans connexion en amont)

Une fois votre clé locale de passerelle créée (`sk-VOTRE-CLE`), testez-la directement avec `oc/big-pickle` d'OpenCode Free, sans aucune connexion en amont.

```bash
curl http://127.0.0.1:20128/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-VOTRE-CLE" \
  -d '{
    "model": "oc/big-pickle",
    "messages": [
      {"role": "user", "content": "Vérifie la passerelle locale 9RouterX sur le port 20128 en une phrase."}
    ]
  }'
```

## Connexions aux fournisseurs (Providers)

Ouvrez le tableau de bord sur `http://localhost:20128`, allez dans **Providers** et ajoutez une connexion pour chaque fournisseur que vous utilisez :

- **Clé API (API key) :** collez la clé de votre fournisseur (OpenAI, DeepSeek, Groq et autres).
- **OAuth / abonnement :** connectez-vous une seule fois via le flux OAuth du fournisseur (Antigravity, Claude et autres).
- **Sans clé (keyless) :** certains modèles gratuits s'utilisent sans aucune clé.

Chaque connexion a une priorité et un état actif. 9RouterX utilise cet ordre pour choisir le compte lorsqu'un modèle est demandé.

## Combo (basculement par niveaux)

Un **Combo** est une chaîne de modèles essayés dans l'ordre lorsque le modèle principal échoue ou épuise son quota. La stratégie de repli par défaut est **Abonnement → Économique → Gratuit** :

1. Essaie d'abord votre modèle d'abonnement.
2. Si le quota est épuisé, passe à un modèle économique.
3. En cas d'échec persistant, continue avec un modèle gratuit.

Créez un combo dans le tableau de bord (**Combos → Create**), sélectionnez les modèles et pointez votre client vers ce nom de combo. Si un modèle échoue, 9RouterX essaie automatiquement le candidat suivant, sans que vous ayez à modifier la configuration du client.

## Catalogue des fournisseurs d'IA gratuits et des modèles sans clé

9RouterX prend en charge **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> fournisseurs d'IA** et **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> modèles gratuits** (dont <!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> sans clé). Les modèles gratuits s'utilisent sans clé API payante — pratique pour tester la passerelle sans frais.

Ouvrez **Free Providers** dans le tableau de bord pour voir le catalogue complet, ou consultez la section [Free AI Providers and Keyless Models Catalog](../../../README.md#free-ai-providers-and-keyless-models-catalog) du README en anglais.

Le catalogue complet des services d'IA gratuits en 13 catégories (pas seulement les LLM : chat, code, image, vidéo, audio, GPU, crédits et plus), mis à jour quotidiennement, se trouve dans [awesome-free-ai](https://github.com/yanstd888/awesome-free-ai).

## Variables d'environnement optionnelles

Certains comportements se règlent via des variables d'environnement (env). Elles sont toutes **désactivées par défaut (default-OFF)** — sans les définir, le comportement précédent est conservé :

| Variable | Effet |
| :--- | :--- |
| `9ROUTERX_MAX_REQUEST_BODY_BYTES` | Limite globale, en octets, du corps JSON de la requête (`10MB` par défaut). |
| `9ROUTERX_REQUEST_REDACTION` | Masque les valeurs sensibles (tokens bearer, clés API) dans les journaux de détail des requêtes. Non définie = le détail complet est conservé (par défaut). |
| `9ROUTERX_RESPONSE_COMPRESSION` | Compresse en gzip les réponses non transmises en streaming. Non définie = pas de compression (par défaut). |
| `9ROUTERX_TOOL_CATALOG_SHRINK` | Compresse le tableau `tools` des requêtes de chat pour économiser des tokens. Non définie = le catalogue est envoyé tel quel (par défaut). |

Consultez le tableau complet dans le README en anglais.

## Documentation avancée

- Guide d'installation et de migration : [wiki — installation](https://9routerx.yanstd.dev/installation.html)
- README principal (anglais) : [README.md](../../../README.md)
- Contribution : [CONTRIBUTING.md](../../../CONTRIBUTING.md)

---

**9RouterX — tous les ports et modifications du code source par [yanstd888](https://github.com/yanstd888/).**
