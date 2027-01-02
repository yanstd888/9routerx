# 9RouterX — 無料 AI ルーター & トークンセーバー（シングルバイナリ）

**高性能なローカル AI ゲートウェイと OpenAI/Anthropic 互換の LLM ルーターを、単一の Go バイナリにコンパイル。**

> このページは [英語のメイン README](../../../README.md) の日本語訳です。メインサイトは英語のままです。差異がある場合は英語の README が優先されます。

## 概要

9RouterX は **9Router** と LiteLLM のセルフホスト替代品です —— あなたが所有する単一のネイティブ Go バイナリ：キーごとの財務ガバナンス、セマンティックキャッシュ、`20128` ポートでローカルに動作する <!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> の無料モデル（うち <!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> はキー不要）。

- ツール出力のトークン消費を **20〜40%** 削減。
- マルチティアのフェイルオーバーを自動化（**サブスクリプション → 低価格 → 無料**）。
- **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> の AI プロバイダー** と **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> の無料モデル** にルーティング。Node.js ランタイムのオーバーヘッドなし。

## クイックスタート

9RouterX をインストールし、ポート `20128` のダッシュボードでローカルゲートウェイの API キーを作成し、3 ステップで最初のルーティング補完を実行します。

### 1. 9RouterX をインストール

> **9Router からのアップグレード？** 既存の SQLite データは自動的に引き継がれます。`9routerx service take-over` を実行すると、旧ゲートウェイプロセスとシステムの自動起動サービスを 1 ステップで置き換えます。

**オプション A — npm 経由（Linux / macOS / Windows で推奨。ラッパーインストールのみ Node.js >= 18 が必要）：**

```bash
npm install -g 9routerx
```

**オプション B — 公式インストーラースクリプト経由（Linux / macOS / Windows）：**

```bash
# Linux と macOS
curl -fsSL https://raw.githubusercontent.com/yanstd888/9routerx/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/yanstd888/9routerx/main/install.ps1 | iex
```

**オプション C — 事前ビルドされたスタンドアロンバイナリ：**

[GitHub Releases](https://github.com/yanstd888/9routerx/releases) から `9routerx-linux-amd64`、`9routerx-linux-arm64`、`9routerx-darwin-amd64`、`9routerx-darwin-arm64`、または `9routerx-windows-amd64.exe` をダウンロードしてください。これらは実行可能ファイルであり、アーカイブではありません。`SHA256SUMS.txt` で検証してください。

### 2. 起動して API キーを作成

```bash
9routerx
# ダッシュボード：http://localhost:20128（デフォルトパスワード：123456 — Settings → Profile で変更）
# 次へ：Settings → API Keys → Create Key → キーをコピー（sk-...）
```

- **デフォルトログイン：** 初回ログインはデフォルトの互換パスワード `123456` を使用します。**Settings → Profile** ですぐに変更してください。
- **ゲートウェイ認証メモ：** `RequireApiKey` はローカル SQLite データベースに対してクライアントキーを検証します（`キー未設定 = 401 認証が必要`）。リクエストを送信する前に、**Settings → API Keys** で少なくとも 1 つのゲートウェイ API キー（`sk-...`）を作成してください。

### 3. 最初のリクエストを送信（OpenCode キー不要、アップストリームログイン不要）

ローカルゲートウェイキー（`sk-YOUR-KEY`）を作成したら、アップストリームのログインなしで OpenCode Free の `oc/big-pickle` をすぐにテストできます。

```bash
curl http://127.0.0.1:20128/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-YOUR-KEY" \
  -d '{
    "model": "oc/big-pickle",
    "messages": [
      {"role": "user", "content": "ポート 20128 の 9RouterX ローカルゲートウェイを一文で検証してください。"}
    ]
  }'
```

## プロバイダー接続

`http://localhost:20128` のダッシュボードを開き、**Providers** に移動して、使用するプロバイダーの接続を追加します：

- **API キー：** プロバイダーのキーを貼り付けます（OpenAI、DeepSeek、Groq など）。
- **OAuth / サブスクリプション：** プロバイダーの OAuth フローで 1 回サインインします（Antigravity、Claude など）。
- **キー不要：** 一部の無料モデルはキーなしで使用できます。

## コンボ（多段フェイルオーバー）

**コンボ（Combo）** は、メインモデルが失敗したりクォータを使い切ったりした場合に順に試行されるモデルチェーンです。デフォルトのフェイルオーバー戦略は **サブスクリプション → 低価格 → 無料** です：

1. まずサブスクリプションモデルを試します。
2. クォータが尽きたら、低価格モデルに切り替えます。
3. それでも失敗したら、無料モデルへ進みます。

ダッシュボードでコンボを作成し（**Combos → Create**）、モデルを選択して、クライアントをそのコンボ名に向けます。

## 無料モデルカタログ

9RouterX は **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> の AI プロバイダー** と **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> の無料モデル**（うち <!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> はキー不要）をサポートします。無料モデルは有料の API キーなしで使用できます。

LLM 以外の無料サービスをお探しですか？13 カテゴリにわたる無料 AI サービスの完全なカタログ（チャット、コーディング、画像、動画、音声、GPU、クレジットなど）は毎日チェックされており、[awesome-free-ai](https://github.com/yanstd888/awesome-free-ai) にあります。

## オプションの環境変数

一部の動作は環境変数で設定できます。すべて**デフォルトでオフ**です —— 未設定の場合は従来の動作を維持します：

| 変数 | 効果 |
| :--- | :--- |
| `9ROUTERX_MAX_REQUEST_BODY_BYTES` | JSON API リクエストボディのグローバル上限（デフォルト `10MB`）。 |
| `9ROUTERX_REQUEST_REDACTION` | 保存されるリクエスト詳細ログの機密値（bearer トークン、API キー）をマスクします。未設定 = 完全な詳細を保存（デフォルト）。 |
| `9ROUTERX_RESPONSE_COMPRESSION` | クライアントが `Accept-Encoding: gzip` を送信した場合、非ストリーミング応答を gzip 圧縮します。未設定 = 圧縮なし（デフォルト）。 |
| `9ROUTERX_TOOL_CATALOG_SHRINK` | チャットリクエストの `tools` 配列を圧縮してトークンを削減します。未設定 = カタログはそのまま送信（デフォルト）。 |

## その他のドキュメント

- インストール＆移行ガイド：[wiki — installation](https://9routerx.yanstd.dev/installation.html)
- 英語のメイン README：[README.md](../../../README.md)
