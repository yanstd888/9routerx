# 9RouterX — Router de IA Gratis y Ahorrador de Tokens (Un Solo Binario)

**Gateway de IA local de alto rendimiento y router LLM compatible con OpenAI/Anthropic, compilado en un único binario Go.**

> Esta es la traducción al español del [README principal](../../../README.md). El documento principal sigue en inglés; esta página es para comodidad de los lectores hispanohablantes. Si hay diferencias, el README en inglés es la referencia.

## Resumen

9RouterX es una alternativa **autoalojada** a 9Router y LiteLLM — un único binario Go nativo que te pertenece: gobernanza financiera por clave, caché semántica y <!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> modelos gratuitos (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> sin clave) que se ejecuta localmente en el puerto `20128`.

- Reduce el consumo de tokens de salida de herramientas en un **20–40%**.
- Automatiza el failover en niveles (**Suscripción → Económico → Gratis**).
- Enruta hacia **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> proveedores de IA** y **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> modelos gratuitos** sin sobrecarga de un runtime de Node.js.

## Inicio Rápido

Instala 9RouterX, crea la clave API de tu gateway local en el panel del puerto `20128` y envía tu primera completion en 3 pasos.

### 1. Instalar 9RouterX

> **¿Migrando desde 9Router?** Tus datos SQLite existentes se conservan automáticamente. Ejecuta `9routerx service take-over` para reemplazar el proceso de gateway anterior y su servicio de inicio automático del sistema en un solo paso.

**Opción A — Vía npm (recomendado para Linux, macOS y Windows; requiere Node.js >= 18 solo para instalar el wrapper):**

```bash
npm install -g 9routerx
```

**Opción B — Vía el script de instalación oficial (Linux / macOS / Windows):**

```bash
# Linux & macOS
curl -fsSL https://raw.githubusercontent.com/yanstd888/9routerx/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/yanstd888/9routerx/main/install.ps1 | iex
```

**Opción C — Binario independiente listo para usar:**

Descarga `9routerx-linux-amd64`, `9routerx-linux-arm64`, `9routerx-darwin-amd64`, `9routerx-darwin-arm64` o `9routerx-windows-amd64.exe` desde [GitHub Releases](https://github.com/yanstd888/9routerx/releases). Son ejecutables directos, no archivos comprimidos; verifícalos con `SHA256SUMS.txt`.

### 2. Ejecutar y crear una clave API

```bash
9routerx
# Dashboard: http://localhost:20128 (Contraseña inicial: 123456 — cámbiala en Settings → Profile)
# Continuar: Settings → API Keys → Create Key → copia tu clave (sk-...)
```

- **Inicio de sesión inicial:** El primer acceso usa la contraseña de compatibilidad `123456`. Cámbiala de inmediato en **Settings → Profile**.
- **Nota sobre la autenticación del gateway:** `RequireApiKey` valida las claves de cliente contra tu base de datos SQLite local (`0 claves configuradas = 401 Authentication required`). Crea siempre al menos una clave API del gateway (`sk-...`) en **Settings → API Keys** antes de enviar una solicitud.

### 3. Enviar tu primera solicitud (OpenCode sin clave, sin inicio de sesión upstream)

Una vez creada tu clave local del gateway (`sk-TU-CLAVE`), pruébalo directamente con `oc/big-pickle` de OpenCode Free sin ningún inicio de sesión upstream.

```bash
curl http://127.0.0.1:20128/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-TU-CLAVE" \
  -d '{
    "model": "oc/big-pickle",
    "messages": [
      {"role": "user", "content": "Verifica el gateway local de 9RouterX en el puerto 20128 en una frase."}
    ]
  }'
```

## Conexiones de Proveedores (Providers)

Abre el panel en `http://localhost:20128`, entra en **Providers** y añade una conexión para cada proveedor que uses:

- **Clave API (API key):** pega la clave de tu proveedor (OpenAI, DeepSeek, Groq y otros).
- **OAuth / suscripción:** inicia sesión mediante el flujo OAuth del proveedor (Antigravity, Claude y otros) una sola vez.
- **Sin clave (keyless):** algunos modelos gratuitos se pueden usar sin ninguna clave.

Cada conexión tiene una prioridad y un estado activo. 9RouterX usa ese orden para elegir la cuenta cuando se solicita un modelo.

## Combo (Failover en Niveles)

Un **Combo** es una cadena de modelos que se prueban en orden cuando el modelo principal falla o agota su cuota. La estrategia de fallback predeterminada es **Suscripción → Económico → Gratis**:

1. Prueba primero tu modelo de suscripción.
2. Si se agota la cuota, pasa a un modelo económico.
3. Si sigue fallando, continúa con un modelo gratuito.

Crea un combo en el panel (**Combos → Create**), selecciona los modelos y apunta tu cliente a ese nombre de combo. Si un modelo falla, 9RouterX prueba automáticamente el siguiente candidato sin que tengas que cambiar la configuración del cliente.

## Catálogo de Proveedores de IA Gratuitos y Modelos Sin Clave

9RouterX soporta **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> proveedores de IA** y **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> modelos gratuitos** (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> de ellos sin clave). Los modelos gratuitos se pueden usar sin una clave API de pago — útiles para probar el gateway sin costo.

Abre **Free Providers** en el panel para ver el catálogo completo, o consulta la sección [Free AI Providers and Keyless Models Catalog](../../../README.md#free-ai-providers-and-keyless-models-catalog) en el README en inglés.

El catálogo completo de servicios de IA gratuitos en 13 categorías (no solo LLM: chat, coding, imagen, video, audio, GPU, créditos y más), actualizado a diario, está en [awesome-free-ai](https://github.com/yanstd888/awesome-free-ai).

## Variables de Entorno Opcionales

Algunos comportamientos se regulan mediante variables de entorno (env). Todas tienen **default-OFF** — sin definirlas se mantiene el comportamiento anterior:

| Variable | Efecto |
| :--- | :--- |
| `9ROUTERX_MAX_REQUEST_BODY_BYTES` | Límite global en bytes del cuerpo JSON de la solicitud (`10MB` por defecto). |
| `9ROUTERX_REQUEST_REDACTION` | Ofusca valores sensibles (tokens bearer, claves API) en los logs de detalle de la solicitud. Sin definir = se guarda el detalle completo (por defecto). |
| `9ROUTERX_RESPONSE_COMPRESSION` | Comprime con gzip las respuestas no transmitidas por streaming. Sin definir = sin compresión (por defecto). |
| `9ROUTERX_TOOL_CATALOG_SHRINK` | Comprime el arreglo `tools` de las solicitudes de chat para recortar tokens. Sin definir = el catálogo se envía tal cual (por defecto). |

Consulta la tabla completa en el README en inglés.

## Documentación Avanzada

- Guía de instalación y migración: [wiki — installation](https://9routerx.yanstd.dev/installation.html)
- README principal (inglés): [README.md](../../../README.md)
- Contribución: [CONTRIBUTING.md](../../../CONTRIBUTING.md)

---

**9RouterX — todos los ports y modificaciones del código fuente por [yanstd888](https://github.com/yanstd888/).**
