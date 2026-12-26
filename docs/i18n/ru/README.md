# 9RouterX — самостоятельный LLM-шлюз и экономитель токенов в одном бинарнике Go

**9RouterX — это самостоятельный LLM-шлюз и экономитель токенов в одном бинарнике Go, который маршрутизирует Claude Code, Cursor и Codex между сотнями провайдеров с автоматическим переключением при сбое.**

> Это краткое изложение на русском языке [основного README](../../../README.md). Основная документация ведётся на английском; при расхождениях ориентируйтесь на английский README.

## Что такое 9RouterX?

9RouterX — это LLM-шлюз с открытым исходным кодом (MIT), который вы разворачиваете сами, написанный на Go. Один процесс обслуживает совместимые с OpenAI Chat Completions, Anthropic Messages, Responses API, эмбеддинги, каталог моделей и совместимый с Ollama чат на порту `20128`, а также MCP-сервер и опциональные маршруты A2A. В реестре **<!-- GEN:PROVIDERCOUNT total -->416<!-- /GEN --> встроенных AI-провайдеров**, а бесплатный каталог содержит **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> бесплатных моделей** (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> из них без ключа). Панель Svelte 5 и база данных SQLite встроены в тот же бинарник.

9RouterX продолжает Go-порт [9Router](https://github.com/decolua/9router) и остаётся совместимым с его каталогом данных SQLite. Это независимый проект, **не связанный с 9Router, OpenRouter, LiteLLM или OmniRoute**. Вы отвечаете за соблюдение условий обслуживания каждого провайдера.

## Почему 9RouterX

- **Лимиты скорости останавливают агента на полпути:** combo автоматически переключается с подписочных аккаунтов на дешёвые API-ключи, а затем на бесплатные модели или модели без ключа, а circuit breaker придерживает трафик к сбойному upstream до восстановления.
- **Вывод инструментов сжигает входные токены:** Token Saver сжимает вывод инструментов (`git diff`, логи тестов, `docker logs`) до того, как его прочитает модель, до 40% на нагрузках с интенсивным использованием инструментов.
- **Ключи агентов тратят без ограничений:** каждому локальному ключу `sk-...` можно назначить дневной лимит в USD, ограничение скорости, allowlist CIDR и права на эндпоинты.
- **Без стека рантаймов:** без Node.js, Python, PostgreSQL или Redis. Один бинарник для Linux, macOS и Windows.

## Быстрый старт

**1. Установите** одной из команд:

```bash
npm install -g 9routerx    # npm приносит нативный бинарник для вашей платформы
curl -fsSL https://raw.githubusercontent.com/yanstd888/9routerx/main/install.sh | bash    # Linux / macOS
irm https://raw.githubusercontent.com/yanstd888/9routerx/main/install.ps1 | iex           # Windows PowerShell
```

**2. Запустите** шлюз командой `9routerx` и откройте `http://127.0.0.1:20128`. Первый **локальный** вход использует `123456`, если вы не задали `INITIAL_PASSWORD`; смените его в **Settings → Profile**. Удалённый вход с паролем по умолчанию отклоняется, пока пароль не сменён.

**3. Создайте клиентский ключ** в **Settings → API Keys → Create Key**. Без единого ключа каждый API-запрос получает `401`.

**4. Отправьте запрос.** `oc/big-pickle` из OpenCode Free не требует upstream-входа:

```bash
# замените YOUR_API_KEY на ключ, созданный в шаге 3
curl http://127.0.0.1:20128/v1/chat/completions \
  -H "Authorization: Bearer YOUR_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"oc/big-pickle","messages":[{"role":"user","content":"Проверьте шлюз 9RouterX одним предложением."}]}'
```

Готовые бинарники для <!-- GEN:PROVIDERCOUNT buildTargets -->5<!-- /GEN --> целей сборки доступны в [GitHub Releases](https://github.com/yanstd888/9routerx/releases); проверяйте по `SHA256SUMS.txt`.

## Подключение клиентов

```bash
# Claude Code (Anthropic Messages)
export ANTHROPIC_BASE_URL="http://127.0.0.1:20128"
export ANTHROPIC_API_KEY="sk-YOUR-KEY"

# Codex, OpenCode, OpenClaw и другие клиенты, совместимые с OpenAI
export OPENAI_BASE_URL="http://127.0.0.1:20128/v1"
export OPENAI_API_KEY="sk-YOUR-KEY"
```

Если клиент не подключается через `localhost` (некоторые клиенты сначала пробуют IPv6 `::1`), используйте `http://127.0.0.1:20128`. Настройка для каждого клиента: [client setup](https://9routerx.yanstd.dev/client-setup.html).

## Провайдеры и Combo (каскадный failover)

Откройте **Providers** в панели и добавьте подключение: API-ключ, OAuth/подписку или модель без ключа. **Combo** — это цепочка моделей, которые пробуются по порядку; типичная цепочка: **Подписка → Дешёвая → Бесплатная**. Ответ `429` помечает подключение как недоступное на время окна лимита, а circuit breaker для каждого upstream придерживает трафик, пока проверка не увенчается успехом. Failover не добавляет ёмкости: если все кандидаты ограничены, запрос падает или ждёт ближайшего сброса. Подробнее: [Failover & Rate Limits](https://9routerx.yanstd.dev/failover-rate-limits.html).

## Каталог бесплатных AI-провайдеров и моделей без ключа

Встроенный каталог содержит **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> бесплатных моделей** (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> из них без ключа). OpenCode и эндпоинт Blackbox не требуют входа; Antigravity требует однократного входа через Google OAuth (бесплатно). Полная таблица по провайдерам есть в разделе [Free AI Providers and Keyless Models Catalog](../../../README.md#free-ai-providers-and-keyless-models-catalog) английского README.

Каталог бесплатных AI-сервисов вне LLM (чат, программирование, изображения, видео, аудио, GPU, кредиты и прочее) находится в [awesome-free-ai](https://github.com/yanstd888/awesome-free-ai).

## Развёртывание через Docker

```bash
docker run -d --name 9routerx --restart unless-stopped \
  -p 20128:20128 -v ~/.9router:/data \
  -e DATA_DIR=/data -e HOST=0.0.0.0 \
  -e INITIAL_PASSWORD=your-secure-password \
  ghcr.io/yanstd888/9routerx:latest
```

`HOST=0.0.0.0` обязателен: если `HOST` не задан, шлюз слушает только `127.0.0.1` как нативно, так и внутри контейнера (образ не задаёт `HOST`), поэтому опубликованный порт будет недоступен. Переходите с 9Router? Тот же файл SQLite переносится автоматически; выполните `9routerx service take-over` и не запускайте оба приложения на одном файле SQLite. Необязательные переменные окружения: [Operations](https://9routerx.yanstd.dev/operations.html#optional-runtime-environment).

## Безопасность

По умолчанию 9RouterX слушает loopback `127.0.0.1:20128`. Запросы клиентов аутентифицируются локальными ключами `sk-...`. Задайте `ROUTER_MASTER_KEY` (32 случайных байта, Base64), чтобы зашифровать учётные данные провайдеров и браузерные сессии; храните резервную копию, потому что потеря ключа означает повторный ввод учётных данных. Путь через веб-cookie (например, `claude-web`) по умолчанию выключен, неофициальный и рискован с точки зрения условий обслуживания провайдера. См. [Credential encryption](../../../README.md#credential-encryption) и [Security](https://9routerx.yanstd.dev/security.html).

## Дополнительная документация

- Полная вики: [9routerx.yanstd.dev](https://9routerx.yanstd.dev/) — [установка](https://9routerx.yanstd.dev/installation.html), [Token Saver](https://9routerx.yanstd.dev/token-saver.html), [Combos](https://9routerx.yanstd.dev/combos.html), [FAQ](https://9routerx.yanstd.dev/faq.html)
- Краткое руководство: [quickstart.md](quickstart.md)
- Основной README (английский): [README.md](../../../README.md)
- Участие в разработке: [CONTRIBUTING.md](../../../CONTRIBUTING.md)

---

**9RouterX — все порты и изменения исходного кода выполнены [yanstd888](https://github.com/yanstd888/).**
