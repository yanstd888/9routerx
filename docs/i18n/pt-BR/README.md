# 9RouterX — Roteador de IA GRATUITO e Economizador de Tokens (Binário Único)

**Gateway de IA local de alto desempenho e roteador LLM compatível com OpenAI/Anthropic, compilado em um único binário Go.**

> Esta é a tradução para português do Brasil do [README principal](../../../README.md). O documento principal permanece em inglês; esta página é para conveniência dos leitores brasileiros. Em caso de divergência, o README em inglês é a referência.

## Resumo

9RouterX é a alternativa **auto-hospedada** ao 9Router e ao LiteLLM — um único binário Go nativo que pertence a você: governança financeira por chave, cache semântico e <!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> modelos gratuitos (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> sem chave) rodando localmente na porta `20128`.

- Reduza o consumo de tokens da saída de ferramentas em **20–40%**.
- Automatize o failover em camadas (**Assinatura → Barato → Gratuito**).
- Roteie para **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> provedores de IA** e **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> modelos gratuitos** sem overhead de runtime Node.js.

## Início Rápido

Instale o 9RouterX, crie sua chave de API do gateway local no painel na porta `20128` e envie sua primeira completion em 3 passos.

### 1. Instale o 9RouterX

> **Migrando do 9Router?** Seus dados SQLite existentes são preservados automaticamente. Execute `9routerx service take-over` para substituir o processo antigo do gateway e o serviço de inicialização automática do sistema em um único passo.

**Opção A — Via npm (recomendado para Linux, macOS e Windows; requer Node.js >= 18 apenas para instalar o wrapper):**

```bash
npm install -g 9routerx
```

**Opção B — Via script de instalação oficial (Linux / macOS / Windows):**

```bash
# Linux & macOS
curl -fsSL https://raw.githubusercontent.com/yanstd888/9routerx/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/yanstd888/9routerx/main/install.ps1 | iex
```

**Opção C — Binário independente pronto para uso:**

Baixe `9routerx-linux-amd64`, `9routerx-linux-arm64`, `9routerx-darwin-amd64`, `9routerx-darwin-arm64` ou `9routerx-windows-amd64.exe` em [GitHub Releases](https://github.com/yanstd888/9routerx/releases). São executáveis diretos, não arquivos compactados; verifique-os com `SHA256SUMS.txt`.

### 2. Inicie e Crie a Chave de API

```bash
9routerx
# Dashboard: http://localhost:20128 (Default password: 123456 — change in Settings → Profile)
# Next: Settings → API Keys → Create Key → copy your key (sk-...)
```

- **Login inicial:** O primeiro acesso usa a senha de compatibilidade `123456`. Altere-a imediatamente em **Settings → Profile**.
- **Nota sobre autenticação do gateway:** `RequireApiKey` valida as chaves de cliente contra seu banco SQLite local (`0 chaves configuradas = 401 Authentication required`). Sempre crie pelo menos uma chave de API do gateway (`sk-...`) em **Settings → API Keys** antes de enviar requisições.

### 3. Envie Sua Primeira Requisição (OpenCode Sem Chave, Zero Login no Upstream)

Depois de criar sua chave local do gateway (`sk-YOUR-KEY`), teste imediatamente com `oc/big-pickle` do OpenCode Free, sem qualquer login upstream.

```bash
curl http://127.0.0.1:20128/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-YOUR-KEY" \
  -d '{
    "model": "oc/big-pickle",
    "messages": [
      {"role": "user", "content": "Verify 9RouterX local gateway on port 20128 in one sentence."}
    ]
  }'
```

## Conexões de Provedores (Providers)

Abra o painel em `http://localhost:20128`, entre em **Providers** e adicione uma conexão para cada provedor que usar:

- **Chave de API (API key):** cole a chave do provedor (OpenAI, DeepSeek, Groq e outros).
- **OAuth / assinatura:** faça login pelo fluxo OAuth do provedor (Antigravity, Claude e outros) uma única vez.
- **Sem chave (keyless):** alguns modelos gratuitos podem ser usados sem nenhuma chave.

Cada conexão tem prioridade e status ativo. O 9RouterX usa essa ordem para escolher a conta quando um modelo é solicitado.

## Combo (Failover em Camadas)

Um **Combo** é uma cadeia de modelos testados em ordem quando o modelo principal falha ou esgota a cota. A estratégia de fallback padrão é **Assinatura → Barato → Gratuito**:

1. Tente primeiro seu modelo de assinatura.
2. Se a cota acabar, passe para um modelo barato.
3. Se ainda falhar, continue com um modelo gratuito.

Crie um combo no painel (**Combos → Create**), selecione os modelos e aponte seu cliente para esse nome de combo. Se um modelo falhar, o 9RouterX tenta automaticamente o próximo candidato sem que você precise alterar a configuração do cliente.

## Catálogo de Provedores de IA Gratuitos e Modelos Sem Chave

O 9RouterX suporta **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> provedores de IA** e **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> modelos gratuitos** (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> deles sem chave). Modelos gratuitos podem ser usados sem uma chave de API paga — útil para testar o gateway sem custo.

Abra **Free Providers** no painel para ver o catálogo completo ou consulte a seção [Free AI Providers and Keyless Models Catalog](../../../README.md#free-ai-providers-and-keyless-models-catalog) no README em inglês.

O catálogo completo de serviços de IA gratuitos em 13 categorias (não apenas LLM: chat, coding, imagem, vídeo, áudio, GPU, créditos e mais), verificado diariamente, está em [awesome-free-ai](https://github.com/yanstd888/awesome-free-ai).

## Variáveis de Ambiente Opcionais

Alguns comportamentos podem ser ajustados por variáveis de ambiente (env). Todas são **default-OFF** — sem defini-las, o comportamento anterior é mantido:

| Variável | Efeito |
| :--- | :--- |
| `9ROUTERX_MAX_REQUEST_BODY_BYTES` | Limite global em bytes do corpo JSON da requisição (`10MB` padrão). |
| `9ROUTERX_REQUEST_REDACTION` | Oculta valores sensíveis (tokens bearer, chaves de API) do log de detalhes da requisição. Não definido = detalhe completo armazenado (padrão). |
| `9ROUTERX_RESPONSE_COMPRESSION` | Compacta com gzip respostas não-streaming quando o cliente envia `Accept-Encoding: gzip`. Não definido = sem compressão (padrão). |
| `9ROUTERX_TOOL_CATALOG_SHRINK` | Compacta o array `tools` em requisições de chat para reduzir o prefixo de tokens. Não definido = catálogo enviado como está (padrão). |

Consulte a tabela completa no README em inglês.

## Documentação Adicional

- Guia de instalação e migração: [wiki — installation](https://9routerx.yanstd.dev/installation.html)
- README principal (inglês): [README.md](../../../README.md)
- Contribuição: [CONTRIBUTING.md](../../../CONTRIBUTING.md)

---

**9RouterX — todos os ports e modificações do código-fonte por [yanstd888](https://github.com/yanstd888/).**
