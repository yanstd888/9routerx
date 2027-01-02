# 9RouterX — 免费 AI 路由器与令牌节省器（单二进制文件）

**高性能本地 AI 网关和兼容 OpenAI/Anthropic 的 LLM 路由器，编译为单个 Go 二进制文件。**

> 本页为 [英文主 README](../../../README.md) 的中文翻译。主站点保持英文；本页仅供中文读者参考。如有差异，以英文 README 为准。

## 概述

9RouterX 是 **9Router** 和 LiteLLM 的自托管替代方案 —— 一个你完全拥有的原生 Go 二进制文件：提供按密钥的财务治理、语义缓存，以及在 `20128` 端口本地运行的 <!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> 个免费模型（其中 <!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> 个无需密钥）。

- 将工具输出的令牌消耗降低 **20–40%**。
- 自动化多级故障转移（**订阅 → 便宜 → 免费**）。
- 跨 **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> 个 AI 提供商** 和 **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> 个免费模型** 进行路由，无需 Node.js 运行时开销。

## 快速开始

安装 9RouterX，在端口 `20128` 的仪表板中创建本地网关 API 密钥，然后按 3 个步骤执行你的第一个路由补全。

### 1. 安装 9RouterX

> **从 9Router 升级？** 你现有的 SQLite 数据会自动保留。运行 `9routerx service take-over` 一步替换旧网关进程及其系统自启动服务。

**选项 A — 通过 npm（推荐用于 Linux、macOS 和 Windows；仅包装器安装需要 Node.js >= 18）：**

```bash
npm install -g 9routerx
```

**选项 B — 通过官方安装脚本（Linux / macOS / Windows）：**

```bash
# Linux 和 macOS
curl -fsSL https://raw.githubusercontent.com/yanstd888/9routerx/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/yanstd888/9routerx/main/install.ps1 | iex
```

**选项 C — 预构建的独立二进制文件：**

从 [GitHub Releases](https://github.com/yanstd888/9routerx/releases) 下载 `9routerx-linux-amd64`、`9routerx-linux-arm64`、`9routerx-darwin-amd64`、`9routerx-darwin-arm64` 或 `9routerx-windows-amd64.exe`。这些是可执行文件，不是压缩包；请使用 `SHA256SUMS.txt` 进行校验。

### 2. 启动并创建 API 密钥

```bash
9routerx
# 仪表板：http://localhost:20128（默认密码：123456 — 请在 Settings → Profile 中更改）
# 下一步：Settings → API Keys → Create Key → 复制你的密钥（sk-...）
```

- **默认登录：** 首次登录使用默认兼容密码 `123456`。请立即在 **Settings → Profile** 中更改。
- **网关认证说明：** `RequireApiKey` 会根据你的本地 SQLite 数据库验证客户端密钥（`0 个已配置密钥 = 401 需要认证`）。在发送请求之前，请务必在 **Settings → API Keys** 中创建至少一个网关 API 密钥（`sk-...`）。

### 3. 发送你的第一个请求（OpenCode 免密钥，无需上游登录）

创建本地网关密钥（`sk-YOUR-KEY`）后，无需任何上游登录，即可立即使用 OpenCode Free 的 `oc/big-pickle` 进行测试。

```bash
curl http://127.0.0.1:20128/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-YOUR-KEY" \
  -d '{
    "model": "oc/big-pickle",
    "messages": [
      {"role": "user", "content": "用一句话验证 20128 端口上的 9RouterX 本地网关。"}
    ]
  }'
```

## 提供商连接

打开 `http://localhost:20128` 的仪表板，进入 **Providers**，然后添加你所用提供商的连接：

- **API 密钥：** 粘贴提供商的密钥（OpenAI、DeepSeek、Groq 等）。
- **OAuth / 订阅：** 通过提供商的 OAuth 流程登录一次（Antigravity、Claude 等）。
- **免密钥：** 部分免费模型无需任何密钥即可使用。

## 组合（多级故障转移）

**组合（Combo）** 是当主模型失败或配额耗尽时依次尝试的模型链。默认故障转移策略为 **订阅 → 便宜 → 免费**：

1. 先尝试你的订阅模型。
2. 配额耗尽时，降级到便宜模型。
3. 仍然失败时，继续到免费模型。

在仪表板中创建组合（**Combos → Create**），选择模型，然后将客户端指向该组合名称。

## 免费模型目录

9RouterX 支持 **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> 个 AI 提供商** 和 **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> 个免费模型**（其中 <!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> 个无需密钥）。免费模型无需付费 API 密钥即可使用。

想找 LLM 以外的免费服务？涵盖 13 个类别的完整免费 AI 服务目录（聊天、编程、图像、视频、音频、GPU、额度等）每日检查，见 [awesome-free-ai](https://github.com/yanstd888/awesome-free-ai)。

## 可选环境变量

某些行为可以通过环境变量配置。所有变量**默认关闭** —— 未设置时保持原有行为：

| 变量 | 效果 |
| :--- | :--- |
| `9ROUTERX_MAX_REQUEST_BODY_BYTES` | JSON API 请求体的全局上限（默认 `10MB`）。 |
| `9ROUTERX_REQUEST_REDACTION` | 对存储的请求详情日志中的敏感值（bearer 令牌、API 密钥）进行脱敏。未设置 = 存储完整详情（默认）。 |
| `9ROUTERX_RESPONSE_COMPRESSION` | 当客户端发送 `Accept-Encoding: gzip` 时对非流式响应进行 gzip 压缩。未设置 = 不压缩（默认）。 |
| `9ROUTERX_TOOL_CATALOG_SHRINK` | 压缩聊天请求的 `tools` 数组以减少令牌。未设置 = 按原样发送目录（默认）。 |

## 更多文档

- 安装与迁移指南：[wiki — installation](https://9routerx.yanstd.dev/installation.html)
- 英文主 README：[README.md](../../../README.md)
