// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package providers

import (
	"slices"
	"strings"
	"sync"
)

// CodexAutoPingModel is the model used to auto-ping the Codex 5h reset window.
const CodexAutoPingModel = "gpt-5.6-terra"

// CodexImagesMainModel is the main model answering Codex tool-call image
// requests. It only drives the image_generation tool call: gpt-5.6-sol is
// rejected for ChatGPT Go accounts ("model is not supported when using Codex
// with a ChatGPT account"); gpt-5.6-terra is accepted (upstream b08f12d5).
const CodexImagesMainModel = "gpt-5.6-terra"

// FreeMilk publishes display names before sign-in. These are discovery IDs
// only. A chat request still needs an exact match in the account catalog.
var freeMilkSeeds = []string{
	"claude-opus-5.5-promo", "kimi-k3.1-pro-promo", "glm-5.3-flash",
	"deepseek-v4.1-flash-1017", "deepseek-v4.1-flash-1214", "gpt-6-luna",
}

// ProviderModels maps provider aliases/IDs to their supported models in 9router.
// Ported verbatim from open-sse/providers/registry (registry/{id}.js models arrays,
// keyed by uiAlias/alias and by provider id so both lookups resolve).
var ProviderModels = map[string][]string{
	"freemilk": freeMilkSeeds,
	"fm":       freeMilkSeeds,

	"moonshot":               {"kimi-k3.1-pro", "kimi-k3.1-pro-highspeed", "kimi-k3", "kimi-k2.7-code", "kimi-k2.7-code-highspeed", "kimi-k2.6"},
	"replicate":              {"meta/meta-llama-3-70b-instruct", "mistralai/mistral-7b-instruct-v0.2"},
	"ghe-copilot":            gheCopilotModels,
	"devin-desktop":          {"claude-fable-5-1-max", "claude-fable-5-1-xhigh", "claude-fable-5-1-high", "claude-fable-5-1-medium", "claude-fable-5-1-low", "claude-opus-5-max-fast", "claude-opus-5-max", "claude-opus-5-xhigh-fast", "claude-opus-5-xhigh", "claude-opus-5-high-fast", "claude-opus-5-high", "claude-opus-5-medium-fast", "claude-opus-5-medium", "claude-opus-5-low-fast", "claude-opus-5-low", "claude-opus-4-8-max-fast", "claude-opus-4-8-max", "claude-opus-4-8-xhigh-fast", "claude-opus-4-8-xhigh", "claude-opus-4-8-high-fast", "claude-opus-4-8-high", "claude-opus-4-8-medium-fast", "claude-opus-4-8-medium", "claude-opus-4-8-low-fast", "claude-opus-4-8-low", "claude-sonnet-5-max", "claude-sonnet-5-xhigh", "claude-sonnet-5-high", "claude-sonnet-5-medium", "claude-sonnet-5-low", "claude-sonnet-4-6-thinking-1m", "claude-sonnet-4-6-1m", "claude-sonnet-4-6-thinking", "claude-sonnet-4-6", "MODEL_PRIVATE_11", "gpt-5-6-sol-max-priority", "gpt-5-6-sol-max", "gpt-5-6-sol-xhigh-priority", "gpt-5-6-sol-xhigh", "gpt-5-6-sol-high-priority", "gpt-5-6-sol-high", "gpt-5-6-sol-medium-priority", "gpt-5-6-sol-medium", "gpt-5-6-sol-low-priority", "gpt-5-6-sol-low", "gpt-5-6-sol-none-priority", "gpt-5-6-sol-none", "gpt-5-6-terra-max-priority", "gpt-5-6-terra-max", "gpt-5-6-terra-xhigh-priority", "gpt-5-6-terra-xhigh", "gpt-5-6-terra-high-priority", "gpt-5-6-terra-high", "gpt-5-6-terra-medium-priority", "gpt-5-6-terra-medium", "gpt-5-6-terra-low-priority", "gpt-5-6-terra-low", "gpt-5-6-terra-none-priority", "gpt-5-6-terra-none", "gpt-5-6-luna-max-priority", "gpt-5-6-luna-max", "gpt-5-6-luna-xhigh-priority", "gpt-5-6-luna-xhigh", "gpt-5-6-luna-high-priority", "gpt-5-6-luna-high", "gpt-5-6-luna-medium-priority", "gpt-5-6-luna-medium", "gpt-5-6-luna-low-priority", "gpt-5-6-luna-low", "gpt-5-6-luna-none-priority", "gpt-5-6-luna-none", "kimi-k3-max", "kimi-k3-high", "kimi-k3-low", "kimi-k2-7", "glm-5-3-max", "glm-5-3-high", "glm-5-3-low", "glm-5-3-flash-max", "glm-5-3-flash-high", "glm-5-3-flash-low", "swe-1-7", "swe-1-7-medium", "swe-1-7-lightning", "swe-1-7-lightning-medium", "adaptive", "grok-4-6-xhigh", "grok-4-6-high", "grok-4-6-medium", "grok-4-6-low", "inkling-max", "inkling-xhigh", "inkling-high", "inkling-medium", "inkling-low", "inkling-none", "deepseek-v4-flash-max", "deepseek-v4-flash-high", "deepseek-v4-flash-low", "nemotron-3-ultra-high", "nemotron-3-ultra-medium", "nemotron-3-ultra-none", "gemini-3-7-flash-high", "gemini-3-7-flash-medium", "gemini-3-7-flash-low", "gemini-3-1-pro-high", "gemini-3-1-pro-low", "deepseek-v4-pro-max", "deepseek-v4-pro-high", "deepseek-v4-pro-low"},
	"volcengine-agent-plan":  {"doubao-seed-evolving", "doubao-seed-2-1-turbo-260628", "doubao-seed-2-0-lite-260215", "doubao-seed-2-0-mini-260215", "deepseek-v4-flash-ga-260731", "kimi-k3", "glm-5-2-260617", "kimi-k2.7-code", "minimax-m3", "deepseek-v4-pro-260425", "minimax-m2.7", "kimi-k2.6"},
	"volcengine-coding-plan": {"doubao-seed-2-1-turbo", "doubao-seed-2.0-lite", "deepseek-v4-flash", "glm-5.2", "kimi-k2.7-code", "minimax-m3", "deepseek-v4-pro", "minimax-m2.7", "kimi-k2.6"},
	"agnes-cn":               {"agnes-2.0-flash", "agnes-2.5-flash", "agnes-3.0-flash"},
	"alibaba-cn":             {"qwen3.8-max", "qwen3.7-max", "qwen3.7-plus", "qwen3.6-plus", "qwen3.6-27b", "qwen3.6-35b-a3b", "qwen3.5-plus", "qwen3.5-122b-a10b", "qwen3.5-397b-a17b", "glm-5.2", "glm-5.2-fast-preview", "deepseek-v4-pro", "deepseek-v4-flash", "kimi-k2.7-code"},
	"river":                  {"deepseek-ai/DeepSeek-V4.1-Flash", "zai-org/GLM-5.3-Flash", "deepseek-ai/DeepSeek-V4-Flash-0731", "nvidia/GLM-5.2-NVFP4", "nvidia/GLM-5.2-NVFP4-262K", "nvidia/Kimi-K2.6-NVFP4", "nvidia/Kimi-K2.6-NVFP4-262K", "nvidia/NVIDIA-Nemotron-3.5-Lightning-30B-A3B-NVFP4", "Qwen/Qwen3.5-9B", "Qwen/Qwen3.5-122B-A10B-FP8", "Qwen/Qwen3.5-397B-A17B-FP8", "Qwen/Qwen3.6-35B-A3B-FP8", "Qwen/Qwen3.8-27B-FP8", "XiaomiMiMo/MiMo-V2.6-Flash-RL", "XiaomiMiMo/MiMo-V2.6-Pro-RL"},
	"nace":                   {"drex-max", "drex-v2.0"},
	"aai":                    {"universal-3-pro", "universal-2", "best", "nano"},
	"agnes":                  {"agnes-2.5-flash", "agnes-2.5-pro", "agnes-2.5-pro-beta", "agnes-3.0-flash", "agnes-3.0-pro"},
	"af":                     {"gpt-oss-120b", "gpt-oss-20b", "kimi-k2.7-code"},
	"ag":                     {"gemini-4-argon-high", "gemini-4-argon-medium", "gemini-4-argon-low", "gemini-4-argon", "gemini-3.8-flash-high", "gemini-3.8-flash-medium", "gemini-3.8-flash-low", "gemini-3.8-flash", "gemini-3.7-flash-high", "gemini-3.7-flash-medium", "gemini-3.7-flash-low", "gemini-3.6-flash-high", "gemini-3.6-flash-medium", "gemini-3.6-flash-low", "gemini-3.1-pro-high", "gemini-pro-agent", "gemini-3.1-pro-low", "claude-sonnet-5-5-high", "claude-sonnet-5-5-medium", "claude-sonnet-5-5-low", "claude-sonnet-5-5", "claude-opus-5-5-high", "claude-opus-5-5-medium", "claude-opus-5-5-low", "claude-opus-5-5", "claude-sonnet-4-6", "claude-opus-4-6-thinking", "gpt-oss-120b-medium", "gemini-3.1-flash-image"},
	"alicode":                {"qwen3.5-plus", "kimi-k2.5", "glm-5", "MiniMax-M2.5", "qwen3-max-2026-01-23", "qwen3-coder-next", "qwen3-coder-plus", "glm-4.7"},
	"alicode-intl":           {"qwen3.5-plus", "kimi-k2.5", "glm-5", "MiniMax-M2.5", "qwen3-coder-next", "qwen3-coder-plus", "glm-4.7"},
	"alims-intl":             {"qwen3.5-plus", "kimi-k2.5", "glm-5", "MiniMax-M2.5", "qwen3-coder-next", "qwen3-coder-plus", "glm-4.7"},
	"alitp-intl":             {"qwen3.8-max-preview", "qwen3.7-max", "qwen3.7-plus", "qwen3.6-flash", "glm-5.2", "deepseek-v4-pro"},
	"anthropic":              {"claude-sonnet-4-20250514", "claude-opus-4-20250514", "claude-3-5-sonnet-20241022"},
	"antigravity":            {"gemini-4-hydrogen-xhigh", "gemini-4-hydrogen-high", "gemini-4-hydrogen-medium", "gemini-4-hydrogen-low", "gemini-4-hydrogen", "gemini-4-carbon-high", "gemini-4-carbon-medium", "gemini-4-carbon-low", "gemini-4-carbon", "gemini-4-neon-xhigh", "gemini-4-neon-high", "gemini-4-neon-medium", "gemini-4-neon-low", "gemini-4-neon", "gemini-helium-xhigh", "gemini-helium-high", "gemini-helium-medium", "gemini-helium-low", "gemini-helium", "gemini-4-argon-high", "gemini-4-argon-medium", "gemini-4-argon-low", "gemini-4-argon", "gemini-3.8-flash-high", "gemini-3.8-flash-medium", "gemini-3.8-flash-low", "gemini-3.8-flash", "gemini-3.7-flash-high", "gemini-3.7-flash-medium", "gemini-3.7-flash-low", "gemini-3.6-flash-high", "gemini-3.6-flash-medium", "gemini-3.6-flash-low", "gemini-3.1-pro-high", "gemini-pro-agent", "gemini-3.1-pro-low", "claude-sonnet-5-5-high", "claude-sonnet-5-5-medium", "claude-sonnet-5-5-low", "claude-sonnet-5-5", "claude-opus-5-5-high", "claude-opus-5-5-medium", "claude-opus-5-5-low", "claude-opus-5-5", "claude-sonnet-4-6", "claude-opus-4-6-thinking", "gpt-oss-120b-medium", "gemini-3.1-flash-image"},
	"api-airforce":           {"gpt-oss-120b", "gpt-oss-20b", "kimi-k2.7-code"},
	"ark":                    {"Doubao-Seed-2.0-Code", "Doubao-Seed-2.0-pro", "Doubao-Seed-2.0-lite", "Doubao-Seed-Code", "DeepSeek-V4-Flash", "DeepSeek-V4-Pro", "GLM-5.1", "MiniMax-M2.7", "Kimi-K2.6"},
	"assemblyai":             {"universal-3-pro", "universal-2", "best", "nano"},
	"baidu":                  {"deepseek-v4-pro", "deepseek-v4-flash", "glm-5.2", "glm-5.1", "kimi-k2.6", "qwen3.5-397b-a17b", "qwen3.5-27b"},
	"bazaarlink":             {"auto:free", "claude-opus-4.7", "claude-sonnet-4.6", "claude-haiku-4.5", "gpt-5.5", "gpt-5.4", "gpt-5.4-mini", "gpt-5.4-nano", "grok-4.3", "grok-4.20", "gemini-3.1-pro-preview", "gemini-3-flash-preview", "gemini-3.1-flash-lite-preview", "kimi-k2.6", "kimi-k2.5", "glm-5.1", "glm-5", "mimo-v2.5-pro", "mimo-v2.5", "minimax-m3", "minimax-m2.7", "minimax-m2.5", "qwen3.6-plus", "nemotron-3-super-120b-a12b"},
	"bedrock":                {"us.anthropic.claude-opus-5", "us.anthropic.claude-sonnet-5", "us.anthropic.claude-fable-5", "us.anthropic.claude-opus-4-8", "us.anthropic.claude-opus-4-7", "us.anthropic.claude-sonnet-4-6", "us.anthropic.claude-opus-4-5-20251101-v1:0", "us.anthropic.claude-sonnet-4-5-20250929-v1:0", "us.anthropic.claude-opus-4-1-20250805-v1:0", "us.anthropic.claude-sonnet-4-20250514-v1:0", "us.anthropic.claude-3-haiku-20240307-v1:0"},
	"bedrock-xai":            {"us.xai.grok-4.6", "global.xai.grok-4.6"},
	"br":                     {"us.anthropic.claude-opus-5", "us.anthropic.claude-sonnet-5", "us.anthropic.claude-fable-5", "us.anthropic.claude-opus-4-8", "us.anthropic.claude-opus-4-7", "us.anthropic.claude-sonnet-4-6", "us.anthropic.claude-opus-4-5-20251101-v1:0", "us.anthropic.claude-sonnet-4-5-20250929-v1:0", "us.anthropic.claude-opus-4-1-20250805-v1:0", "us.anthropic.claude-sonnet-4-20250514-v1:0", "us.anthropic.claude-3-haiku-20240307-v1:0"},
	"brx":                    {"us.xai.grok-4.6", "global.xai.grok-4.6"},
	"bb":                     {"claude-fable-5", "claude-opus-4.8", "claude-sonnet-4.6", "gpt-5.5", "gpt-5.4-pro", "gpt-5.4", "gpt-5.3-codex", "gpt-5.4-nano", "deepseek-v4-flash", "grok-4.3"},
	"bfl":                    {"flux-pro-1.1", "flux-pro-1.1-ultra", "flux-pro", "flux-dev", "flux-kontext-pro", "flux-kontext-max"},
	"black-forest-labs":      {"flux-pro-1.1", "flux-pro-1.1-ultra", "flux-pro", "flux-dev", "flux-kontext-pro", "flux-kontext-max"},
	"blackbox":               {"claude-fable-5", "claude-opus-4.8", "claude-sonnet-4.6", "gpt-5.5", "gpt-5.4-pro", "gpt-5.4", "gpt-5.3-codex", "gpt-5.4-nano", "deepseek-v4-flash", "grok-4.3"},
	"bluesminds":             {"gpt-4.1", "gpt-4.1-mini", "gpt-4.1-nano", "claude-sonnet-4-5", "claude-haiku-4-5", "gemini-2.0-flash", "gemini-2.0-flash-exp", "qwen-turbo", "kimi-k2", "kimi-k2-thinking", "glm-4.7", "minimax-m2.5", "claude-opus-4-5", "gemini-2.5-pro"},
	"bm":                     {"gpt-4.1", "gpt-4.1-mini", "gpt-4.1-nano", "claude-sonnet-4-5", "claude-haiku-4-5", "gemini-2.0-flash", "gemini-2.0-flash-exp", "qwen-turbo", "kimi-k2", "kimi-k2-thinking", "glm-4.7", "minimax-m2.5", "claude-opus-4-5", "gemini-2.5-pro"},
	"bpm":                    {"seed-2-0-pro-260328", "seed-2-0-code-preview-260328", "seed-2-0-mini-260215", "seed-2-0-lite-260228", "kimi-k2-thinking-251104", "glm-4-7-251222", "gpt-oss-120b-250805"},
	"byteplus":               {"seed-2-0-pro-260328", "seed-2-0-code-preview-260328", "seed-2-0-mini-260215", "seed-2-0-lite-260228", "kimi-k2-thinking-251104", "glm-4-7-251222", "gpt-oss-120b-250805"},
	"bzl":                    {"auto:free", "claude-opus-4.7", "claude-sonnet-4.6", "claude-haiku-4.5", "gpt-5.5", "gpt-5.4", "gpt-5.4-mini", "gpt-5.4-nano", "grok-4.3", "grok-4.20", "gemini-3.1-pro-preview", "gemini-3-flash-preview", "gemini-3.1-flash-lite-preview", "kimi-k2.6", "kimi-k2.5", "glm-5.1", "glm-5", "mimo-v2.5-pro", "mimo-v2.5", "minimax-m3", "minimax-m2.7", "minimax-m2.5", "qwen3.6-plus", "nemotron-3-super-120b-a12b"},
	"cbai":                   {"glm-5.2", "glm-5.1", "glm-5.0", "glm-5.0-turbo", "glm-5v-turbo", "glm-4.7", "minimax-m3", "minimax-m2.7", "kimi-k2.7", "kimi-k2.6", "kimi-k2.5", "hy3-preview", "deepseek-v4-pro", "deepseek-v4.1-flash", "deepseek-v3-2-volc"},
	"cbcn":                   {"glm-5.2", "glm-5.1", "glm-5v-turbo", "minimax-m3", "kimi-k2.7", "kimi-k2.6", "hy3", "hy4-preview", "glm-5.3", "glm-5.3-flash", "kimi-k3-1", "deepseek-v4-pro", "deepseek-v4.1-flash"},
	"cc":                     {"claude-opus-5-5", "claude-opus-5", "claude-fable-5-1", "claude-fable-5", "claude-sonnet-5", "claude-haiku-4-5-20251001"},
	"cerebras":               {"gpt-oss-120b", "zai-glm-4.7", "llama-3.3-70b", "llama-4-scout-17b-16e-instruct", "qwen-3-235b-a22b-instruct-2507", "qwen-3-32b"},
	"cf":                     {"@cf/cloudflare/clef-flash", "@cf/cloudflare/clairic", "@cf/cloudflare/clef", "@cf/cloudflare/clef-omni", "@cf/deepseek-ai/deepseek-v4.1-flash-1017", "@cf/google/gemma-4-26b-a4b-it", "@cf/meta/llama-4-scout-17b-16e-instruct", "@cf/openai/gpt-oss-120b", "@cf/openai/gpt-oss-20b", "@cf/qwen/qwen3.8-27b", "@cf/zai-org/glm-5.3", "@cf/meta/llama-3.2-1b-instruct", "@cf/meta/llama-3.2-3b-instruct", "@cf/meta/llama-3.1-8b-instruct-fp8-fast", "@cf/meta/llama-3.1-8b-instruct-awq", "@cf/mistralai/mistral-small-3.1-24b-instruct", "@cf/meta/llama-3.1-70b-instruct-fp8-fast", "@cf/meta/llama-3.3-70b-instruct-fp8-fast", "@cf/deepseek-ai/deepseek-r1-distill-qwen-32b", "@cf/moonshotai/kimi-k2.5", "@cf/moonshotai/kimi-k2.6", "@cf/zai-org/glm-4.7-flash", "@cf/qwen/qwq-32b", "@cf/qwen/qwen2.5-coder-32b-instruct", "@cf/black-forest-labs/flux-2-klein-9b", "@cf/black-forest-labs/flux-2-klein-4b", "@cf/black-forest-labs/flux-2-dev", "@cf/leonardo/lucid-origin", "@cf/leonardo/phoenix-1.0", "@cf/black-forest-labs/flux-1-schnell", "@cf/bytedance/stable-diffusion-xl-lightning", "@cf/lykon/dreamshaper-8-lcm", "@cf/runwayml/stable-diffusion-v1-5-img2img", "@cf/runwayml/stable-diffusion-v1-5-inpainting", "@cf/stabilityai/stable-diffusion-xl-base-1.0"},
	"cl":                     {"anthropic/claude-opus-4.7", "anthropic/claude-sonnet-4.6", "anthropic/claude-opus-4.6", "openai/gpt-5.3-codex", "openai/gpt-5.4", "google/gemini-3.1-pro-preview", "google/gemini-3.1-flash-lite-preview", "kwaipilot/kat-coder-pro"},
	"claude":                 {"claude-opus-5-5", "claude-opus-5", "claude-fable-5-1", "claude-fable-5", "claude-sonnet-5", "claude-haiku-4-5-20251001"},
	"cline":                  {"anthropic/claude-opus-4.7", "anthropic/claude-sonnet-4.6", "anthropic/claude-opus-4.6", "openai/gpt-5.3-codex", "openai/gpt-5.4", "google/gemini-3.1-pro-preview", "google/gemini-3.1-flash-lite-preview", "kwaipilot/kat-coder-pro"},
	"clinepass":              {"cline-pass/glm-5.2", "cline-pass/kimi-k2.7-code", "cline-pass/kimi-k2.6", "cline-pass/deepseek-v4-pro", "cline-pass/deepseek-v4-flash", "cline-pass/mimo-v2.5", "cline-pass/mimo-v2.5-pro", "cline-pass/minimax-m3", "cline-pass/qwen3.7-max", "cline-pass/qwen3.7-plus"},
	"cloudflare-ai":          {"@cf/cloudflare/clef-flash", "@cf/cloudflare/clairic", "@cf/cloudflare/clef", "@cf/cloudflare/clef-omni", "@cf/deepseek-ai/deepseek-v4.1-flash-1017", "@cf/google/gemma-4-26b-a4b-it", "@cf/meta/llama-4-scout-17b-16e-instruct", "@cf/openai/gpt-oss-120b", "@cf/openai/gpt-oss-20b", "@cf/qwen/qwen3.8-27b", "@cf/zai-org/glm-5.3", "@cf/meta/llama-3.2-1b-instruct", "@cf/meta/llama-3.2-3b-instruct", "@cf/meta/llama-3.1-8b-instruct-fp8-fast", "@cf/meta/llama-3.1-8b-instruct-awq", "@cf/mistralai/mistral-small-3.1-24b-instruct", "@cf/meta/llama-3.1-70b-instruct-fp8-fast", "@cf/meta/llama-3.3-70b-instruct-fp8-fast", "@cf/deepseek-ai/deepseek-r1-distill-qwen-32b", "@cf/moonshotai/kimi-k2.5", "@cf/moonshotai/kimi-k2.6", "@cf/zai-org/glm-4.7-flash", "@cf/qwen/qwq-32b", "@cf/qwen/qwen2.5-coder-32b-instruct", "@cf/black-forest-labs/flux-2-klein-9b", "@cf/black-forest-labs/flux-2-klein-4b", "@cf/black-forest-labs/flux-2-dev", "@cf/leonardo/lucid-origin", "@cf/leonardo/phoenix-1.0", "@cf/black-forest-labs/flux-1-schnell", "@cf/bytedance/stable-diffusion-xl-lightning", "@cf/lykon/dreamshaper-8-lcm", "@cf/runwayml/stable-diffusion-v1-5-img2img", "@cf/runwayml/stable-diffusion-v1-5-inpainting", "@cf/stabilityai/stable-diffusion-xl-base-1.0"},
	"cmd":                    {"claude-opus-4-7", "claude-fable-5", "claude-opus-4-6", "claude-sonnet-5-5", "claude-sonnet-4-6", "claude-haiku-4-5-20251001", "gpt-5.5", "gpt-5.4", "gpt-5.3-codex", "gpt-5.4-mini", "deepseek/deepseek-v4-pro", "deepseek/deepseek-v4-flash", "deepseek/deepseek-v4-flash-vision-exp", "moonshotai/Kimi-K3.1-Pro", "moonshotai/Kimi-K2.6", "moonshotai/Kimi-K2.5", "zai-org/GLM-5.1", "zai-org/GLM-5", "MiniMaxAI/MiniMax-M2.7", "MiniMaxAI/MiniMax-M2.5", "Qwen/Qwen3.6-Max-Preview", "Qwen/Qwen3.6-Plus"},
	"command-code":           {"claude-opus-4-7", "claude-fable-5", "claude-opus-4-6", "claude-sonnet-5-5", "claude-sonnet-4-6", "claude-haiku-4-5-20251001", "gpt-5.5", "gpt-5.4", "gpt-5.3-codex", "gpt-5.4-mini", "deepseek/deepseek-v4-pro", "deepseek/deepseek-v4-flash", "deepseek/deepseek-v4-flash-vision-exp", "moonshotai/Kimi-K3.1-Pro", "moonshotai/Kimi-K2.6", "moonshotai/Kimi-K2.5", "zai-org/GLM-5.1", "zai-org/GLM-5", "MiniMaxAI/MiniMax-M2.7", "MiniMaxAI/MiniMax-M2.5", "Qwen/Qwen3.6-Max-Preview", "Qwen/Qwen3.6-Plus"},
	"cmc-goat":               {"MiniMaxAI/MiniMax-M2.5", "MiniMaxAI/MiniMax-M2.7", "MiniMaxAI/MiniMax-M3", "Qwen/Qwen3.6-Max-Preview", "Qwen/Qwen3.6-Plus", "Qwen/Qwen3.7-Flash", "Qwen/Qwen3.7-Max", "Qwen/Qwen3.7-Plus", "Qwen/Qwen3.8-27B", "Qwen/Qwen3.8-Flash", "Qwen/Qwen3.8-Max", "Qwen/Qwen3.8-Max-0902", "Qwen/Qwen3.8-Max-Prime", "Qwen/Qwen3.8-Omni-Flash", "claude-fable-5", "claude-fable-5-1", "claude-fable-5-2", "claude-haiku-4-5-20251001", "claude-haiku-5-5", "claude-opus-4-7", "claude-opus-4-8", "claude-opus-5", "claude-opus-5-5", "claude-sonnet-4-6", "claude-sonnet-5", "claude-sonnet-5-5", "deepseek/deepseek-v4-flash", "deepseek/deepseek-v4-flash-fast", "deepseek/deepseek-v4-flash-vision-exp", "deepseek/deepseek-v4-pro", "deepseek/deepseek-v4.1-flash", "deepseek/deepseek-v4.1-flash-fast", "deepseek/deepseek-v4.1-flash-ultrafast", "google/gemini-3.1-flash-lite", "google/gemini-3.5-flash", "google/gemini-3.5-flash-lite", "google/gemini-3.6-flash", "google/gemini-3.7-flash", "google/gemini-3.8-flash", "google/gemini-4-argon", "google/gemini-4-carbon", "gpt-5.3-codex", "gpt-5.4", "gpt-5.4-mini", "gpt-5.5", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-6-astra", "gpt-6-luna", "gpt-6-sol", "gpt-6.1-sol", "gpt-6.1-terra", "inclusionai/ling-3.1-flash", "inclusionai/ling-3.1-flash-1019", "meituan/LongCat-2.0", "meta/muse-ember", "meta/muse-spark-1.1", "meta/muse-spark-1.2", "meta/muse-spark-1.2-contributor", "meta/muse-spark-1.3", "meta/muse-spark-1.3-contributor", "meta/muse-spark-open", "meta/muse-wonder-1.0", "minimax/minimax-m3.1-flash", "mistral/mistral-large-4", "moonshotai/Kimi-K2.5", "moonshotai/Kimi-K2.6", "moonshotai/Kimi-K2.7-Code", "moonshotai/Kimi-K2.7-Code-Highspeed", "moonshotai/Kimi-K3", "moonshotai/Kimi-K3.1-Pro", "nvidia/nemotron-3-ultra-550b-a55b", "nvidia/nemotron-3.5-super-vl", "ornith/ornith-1.5-122b", "sakana/fugu-ultra", "stealth/glyph-cluster:free", "stepfun/Step-3.5-Flash", "stepfun/Step-3.7-Flash", "stepfun/Step-5-Preview", "tencent/hy3-paid", "tencent/hy4-preview", "thinkingmachines/inkling", "thinkingmachines/inkling-small", "xai/grok-4.5", "xai/grok-4.6", "xai/grok-4.7", "xiaomi/mimo-v2.6-flash", "xiaomi/mimo-v2.6-pro", "xiaomi/mimo-v2.6-pro-ultraspeed", "z-ai/glm-5.3-flash", "z-ai/glm-5.3-flashx", "zai-org/GLM-5", "zai-org/GLM-5.1", "zai-org/GLM-5.2", "zai-org/GLM-5.2-Fast", "zai-org/GLM-5.3"},
	"commandcode-goat":       {"MiniMaxAI/MiniMax-M2.5", "MiniMaxAI/MiniMax-M2.7", "MiniMaxAI/MiniMax-M3", "Qwen/Qwen3.6-Max-Preview", "Qwen/Qwen3.6-Plus", "Qwen/Qwen3.7-Flash", "Qwen/Qwen3.7-Max", "Qwen/Qwen3.7-Plus", "Qwen/Qwen3.8-27B", "Qwen/Qwen3.8-Flash", "Qwen/Qwen3.8-Max", "Qwen/Qwen3.8-Max-0902", "Qwen/Qwen3.8-Max-Prime", "Qwen/Qwen3.8-Omni-Flash", "claude-fable-5", "claude-fable-5-1", "claude-fable-5-2", "claude-haiku-4-5-20251001", "claude-haiku-5-5", "claude-opus-4-7", "claude-opus-4-8", "claude-opus-5", "claude-opus-5-5", "claude-sonnet-4-6", "claude-sonnet-5", "claude-sonnet-5-5", "deepseek/deepseek-v4-flash", "deepseek/deepseek-v4-flash-fast", "deepseek/deepseek-v4-flash-vision-exp", "deepseek/deepseek-v4-pro", "deepseek/deepseek-v4.1-flash", "deepseek/deepseek-v4.1-flash-fast", "deepseek/deepseek-v4.1-flash-ultrafast", "google/gemini-3.1-flash-lite", "google/gemini-3.5-flash", "google/gemini-3.5-flash-lite", "google/gemini-3.6-flash", "google/gemini-3.7-flash", "google/gemini-3.8-flash", "google/gemini-4-argon", "google/gemini-4-carbon", "gpt-5.3-codex", "gpt-5.4", "gpt-5.4-mini", "gpt-5.5", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-6-astra", "gpt-6-luna", "gpt-6-sol", "gpt-6.1-sol", "gpt-6.1-terra", "inclusionai/ling-3.1-flash", "inclusionai/ling-3.1-flash-1019", "meituan/LongCat-2.0", "meta/muse-ember", "meta/muse-spark-1.1", "meta/muse-spark-1.2", "meta/muse-spark-1.2-contributor", "meta/muse-spark-1.3", "meta/muse-spark-1.3-contributor", "meta/muse-spark-open", "meta/muse-wonder-1.0", "minimax/minimax-m3.1-flash", "mistral/mistral-large-4", "moonshotai/Kimi-K2.5", "moonshotai/Kimi-K2.6", "moonshotai/Kimi-K2.7-Code", "moonshotai/Kimi-K2.7-Code-Highspeed", "moonshotai/Kimi-K3", "moonshotai/Kimi-K3.1-Pro", "nvidia/nemotron-3-ultra-550b-a55b", "nvidia/nemotron-3.5-super-vl", "ornith/ornith-1.5-122b", "sakana/fugu-ultra", "stealth/glyph-cluster:free", "stepfun/Step-3.5-Flash", "stepfun/Step-3.7-Flash", "stepfun/Step-5-Preview", "tencent/hy3-paid", "tencent/hy4-preview", "thinkingmachines/inkling", "thinkingmachines/inkling-small", "xai/grok-4.5", "xai/grok-4.6", "xai/grok-4.7", "xiaomi/mimo-v2.6-flash", "xiaomi/mimo-v2.6-pro", "xiaomi/mimo-v2.6-pro-ultraspeed", "z-ai/glm-5.3-flash", "z-ai/glm-5.3-flashx", "zai-org/GLM-5", "zai-org/GLM-5.1", "zai-org/GLM-5.2", "zai-org/GLM-5.2-Fast", "zai-org/GLM-5.3"},
	"cmc":                    {"deepseek/deepseek-v4-pro", "deepseek/deepseek-v4-flash", "moonshotai/Kimi-K3.1-Pro", "moonshotai/Kimi-K2.7-Code", "moonshotai/Kimi-K2.7-Code-Highspeed", "moonshotai/Kimi-K2.6", "moonshotai/Kimi-K2.5", "zai-org/GLM-5.2", "zai-org/GLM-5.2-Fast", "zai-org/GLM-5.1", "zai-org/GLM-5", "MiniMaxAI/MiniMax-M3", "MiniMaxAI/MiniMax-M2.7", "MiniMaxAI/MiniMax-M2.5", "xiaomi/mimo-v2.5-pro", "xiaomi/mimo-v2.5", "Qwen/Qwen3.6-Max-Preview", "Qwen/Qwen3.6-Plus", "Qwen/Qwen3.7-Max", "Qwen/Qwen3.7-Plus", "stepfun/Step-3.7-Flash", "stepfun/Step-3.5-Flash", "nvidia/nemotron-3-ultra-550b-a55b"},
	// glm-5v-turbo / kimi-k2.7 / kimi-k2.6 are absent from the 2026-09-30
	// server snapshot (upstream #4614 drops them) but stay seeded here: an
	// unmerged PR is no reason to make a shipped model unroutable, and the
	// thinking-level parity fixture is captured from a tag where they exist.
	"codebuddy-cn":   {"glm-5.2", "glm-5.1", "glm-5v-turbo", "minimax-m3", "kimi-k2.7", "kimi-k2.6", "hy3", "hy4-preview", "glm-5.3", "glm-5.3-flash", "kimi-k3-1", "kimi-k2.8-preview", "deepseek-v4-pro", "deepseek-v4.1-flash"},
	"codebuddy-intl": {"glm-5.2", "glm-5.1", "glm-5.0", "glm-5.0-turbo", "glm-5v-turbo", "glm-4.7", "minimax-m3", "minimax-m2.7", "kimi-k2.7", "kimi-k2.6", "kimi-k2.5", "hy3-preview", "deepseek-v4-pro", "deepseek-v4.1-flash", "deepseek-v3-2-volc"},
	// gpt-5.5 / gpt-5.5-review / gpt-5.4 / gpt-5.4-mini / gpt-5.3-codex-spark and image variants removed:
	// absent from backend-api/codex/models for ChatGPT accounts, so they answer HTTP 400 (#4202, #4848).
	// gpt-daybreak-blue-latest and gpt-reserve replaced them, confirmed live on the same endpoint. The [1m] ids
	// are the extended-context variants; they map to their base id upstream via `upstreamModelId`.
	"codex":       {"gpt-6.1-sol", "gpt-6-astra", "gpt-6-astra[1m]", "gpt-6-sol", "gpt-6-sol[1m]", "gpt-6-luna", "gpt-6-luna[1m]", "gpt-5.6-sol", "gpt-5.6-sol[1m]", "gpt-5.6-sol-review", "gpt-5.6-terra", "gpt-5.6-terra[1m]", "gpt-5.6-terra-review", "gpt-5.6-luna", "gpt-5.6-luna[1m]", "gpt-5.6-luna-review", "gpt-daybreak-blue-latest", "gpt-reserve", "codex-auto-review", "gpt-image-2.5", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst", "gpt-image-2", "gpt-image-1.5", "gpt-5.6-sol-image", "gpt-5.6-terra-image", "gpt-5.6-luna-image", "transcribe"},
	"cohere":      {"command-r-plus-08-2024", "command-r-08-2024", "command-a-03-2025"},
	"comfyui":     {"flux-dev", "sdxl"},
	"tokenharbor": {"claude-opus-5.5", "claude-sonnet-5", "gpt-6-astra", "gpt-6-sol", "grok-4.7", "mimo-v2.6-flash:free", "mimo-v2.5:free", "qwen3.8-flash:free", "deepseek-v4.1-flash:free", "deepseek-v4-flash:free"},
	"dahl":        {"zai-org/GLM-5.3-Flash", "deepseek-ai/DeepSeek-V4-Flash-0731", "MiniMaxAI/MiniMax-M2.7"},
	"daoxe":       {"claude-sonnet-4-6", "claude-opus-4-8", "claude-haiku-4-5-20251001", "gpt-5.5", "gpt-5.4", "gemini-3.1-pro-preview", "grok-4.5", "grok-4.3", "kimi-k2.5"},
	"dx":          {"claude-sonnet-4-6", "claude-opus-4-8", "claude-haiku-4-5-20251001", "gpt-5.5", "gpt-5.4", "gemini-3.1-pro-preview", "grok-4.5", "grok-4.3", "kimi-k2.5"},
	"atria":       {"Atria-Dawn-Preview"},

	"commandcode-go": {"deepseek/deepseek-v4-pro", "deepseek/deepseek-v4-flash", "moonshotai/Kimi-K3.1-Pro", "moonshotai/Kimi-K2.7-Code", "moonshotai/Kimi-K2.7-Code-Highspeed", "moonshotai/Kimi-K2.6", "moonshotai/Kimi-K2.5", "zai-org/GLM-5.4", "zai-org/GLM-5.2", "zai-org/GLM-5.2-Fast", "zai-org/GLM-5.1", "zai-org/GLM-5", "MiniMaxAI/MiniMax-M3", "MiniMaxAI/MiniMax-M2.7", "MiniMaxAI/MiniMax-M2.5", "xiaomi/mimo-v2.5-pro", "xiaomi/mimo-v2.5", "Qwen/Qwen3.6-Max-Preview", "Qwen/Qwen3.6-Plus", "Qwen/Qwen3.7-Max", "Qwen/Qwen3.7-Plus", "stepfun/Step-3.7-Flash", "stepfun/Step-3.5-Flash", "nvidia/nemotron-3-ultra-550b-a55b"},

	"commandcode": {"deepseek/deepseek-v4-pro", "deepseek/deepseek-v4-flash", "moonshotai/Kimi-K3.1-Pro", "moonshotai/Kimi-K2.7-Code", "moonshotai/Kimi-K2.7-Code-Highspeed", "moonshotai/Kimi-K2.6", "moonshotai/Kimi-K2.5", "zai-org/GLM-5.2", "zai-org/GLM-5.2-Fast", "zai-org/GLM-5.1", "zai-org/GLM-5", "MiniMaxAI/MiniMax-M3", "MiniMaxAI/MiniMax-M2.7", "MiniMaxAI/MiniMax-M2.5", "xiaomi/mimo-v2.5-pro", "xiaomi/mimo-v2.5", "Qwen/Qwen3.6-Max-Preview", "Qwen/Qwen3.6-Plus", "Qwen/Qwen3.7-Max", "Qwen/Qwen3.7-Plus", "stepfun/Step-3.7-Flash", "stepfun/Step-3.5-Flash", "nvidia/nemotron-3-ultra-550b-a55b"},
	"cu":          {"default", "claude-4.5-opus-high-thinking", "claude-4.5-opus-high", "claude-4.5-sonnet-thinking", "claude-4.5-sonnet", "claude-4.5-haiku", "claude-4.5-opus", "gpt-5.2-codex", "claude-4.6-opus-max", "claude-4.6-sonnet-medium-thinking", "kimi-k2.5", "gemini-3-flash-preview", "gpt-5.2", "gpt-5.3-codex"},
	"cursor":      {"default", "claude-4.5-opus-high-thinking", "claude-4.5-opus-high", "claude-4.5-sonnet-thinking", "claude-4.5-sonnet", "claude-4.5-haiku", "claude-4.5-opus", "gpt-5.2-codex", "claude-4.6-opus-max", "claude-4.6-sonnet-medium-thinking", "kimi-k2.5", "gemini-3-flash-preview", "gpt-5.2", "gpt-5.3-codex"},
	"cx":          {"gpt-6.1-sol", "gpt-6-astra", "gpt-6-astra[1m]", "gpt-6-sol", "gpt-6-sol[1m]", "gpt-6-luna", "gpt-6-luna[1m]", "gpt-5.6-sol", "gpt-5.6-sol[1m]", "gpt-5.6-sol-review", "gpt-5.6-terra", "gpt-5.6-terra[1m]", "gpt-5.6-terra-review", "gpt-5.6-luna", "gpt-5.6-luna[1m]", "gpt-5.6-luna-review", "gpt-daybreak-blue-latest", "gpt-reserve", "codex-auto-review", "gpt-image-2.5", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst", "gpt-image-2", "gpt-image-1.5", "gpt-5.6-sol-image", "gpt-5.6-terra-image", "gpt-5.6-luna-image", "transcribe"},
	"deepgram":    {"nova-3", "nova-2", "whisper-large", "nova"},
	"deepseek":    {"deepseek-v4-pro", "deepseek-v4-pro-max", "deepseek-v4-pro-none", "deepseek-v4.1-flash", "deepseek-v4-flash", "deepseek-v4-flash-vision-exp", "deepseek-flash", "deepseek-chat", "deepseek-reasoner"},
	// deepseek-web mirrors OmniRoute
	// open-sse/config/providers/registry/deepseek/web/index.ts. These ids belong
	// to the web site's own catalogue and are deliberately not merged into the
	// API-key `deepseek` row above: a request naming one of them must reach the
	// browser-login provider, never the API-key one.
	"deepseek-web": {"deepseek-v4-pro", "deepseek-v4-pro-think", "deepseek-v4-pro-search", "deepseek-v4-pro-think-search", "deepseek-v4-flash", "deepseek-v4-flash-think", "deepseek-v4-flash-search", "deepseek-v4-flash-think-search", "deepseek-chat", "deepseek-reasoner", "DeepSeek-R1", "DeepSeek-R1-Search", "DeepSeek-V3.2", "DeepSeek-Search"},
	"chatgpt-web":  {"gpt-6", "gpt-6-thinking", "gpt-6-pro", "gpt-5-6", "gpt-5-6-thinking", "gpt-5-5-instant", "gpt-5-5-thinking", "gpt-5.5", "gpt-5.4", "gpt-5.4-mini", "gpt-5.1", "gpt-4o", "gpt-4o-mini", "gpt-4.1", "gpt-4.1-mini", "o4-mini", "o3", "chatgpt-4o-latest", "auto"},
	"hcnsec": {
		"auto",
		"DeepSeek-V4-Flash",
		"DeepSeek-V4-Pro",
		"DeepSeek-V4.1-Flash",
		"glm-5.3",
		"glm-5.3-flash",
		"MiMo-V2.6-Flash",
		"MiniCPM-V-4.7-35B-A3B",
		"MiniMax-M3.1-Flash",
		"Qwen3-Embedding-8B",
		"Qwen3.8-27B",
		"Qwen3.8-Flash-Next",
		"sensenova-6.8-flash-lite",
		"sensenova-u1.5-lite",
		"step-5-preview",
		"stepaudio-2.5-asr",
		"stepaudio-2.5-chat",
		"stepaudio-2.5-realtime",
		"stepaudio-2.5-tts",
	},
	"hc": {
		"auto",
		"DeepSeek-V4-Flash",
		"DeepSeek-V4-Pro",
		"DeepSeek-V4.1-Flash",
		"glm-5.3",
		"glm-5.3-flash",
		"MiMo-V2.6-Flash",
		"MiniCPM-V-4.7-35B-A3B",
		"MiniMax-M3.1-Flash",
		"Qwen3-Embedding-8B",
		"Qwen3.8-27B",
		"Qwen3.8-Flash-Next",
		"sensenova-6.8-flash-lite",
		"sensenova-u1.5-lite",
		"step-5-preview",
		"stepaudio-2.5-asr",
		"stepaudio-2.5-chat",
		"stepaudio-2.5-realtime",
		"stepaudio-2.5-tts",
	},
	"aimlapi":             {"openai/gpt-5.4-mini", "openai/gpt-5.4-nano", "openai/gpt-5.6-sol", "anthropic/claude-sonnet-4.6", "anthropic/claude-haiku-5.5", "google/gemini-3.8-flash", "google/gemini-3.1-pro-preview", "deepseek/deepseek-v4-flash", "deepseek/deepseek-v4-pro", "alibaba/qwen3.8-max", "alibaba/qwen3.8-flash"},
	"subq":                {"subq-savant-1.4", "subq-savant-latest"},
	"martllm":             {"google/gemini-3.8-flash", "google/gemini-3.1-flash-lite", "deepseek/deepseek-v4-flash", "deepseek/deepseek-v4-pro", "z-ai/glm-5.3", "moonshotai/kimi-k3", "qwen/qwen3.8-omni-flash", "minimax/minimax-m3-1-flash"},
	"aiapi-network":       {"deepseek-v4.1-flash", "glm-5.3-flash", "gpt-6.1-terra"},
	"freepi":              {"particle", "deepseek-v4.1-flash", "glm-5.3-flash", "deepseek-v4-flash", "deepseek-v4-pro", "deepseek-v4.1-flash-1017-ultrafast", "gemini-4-carbon", "gemini-4-hydrogen", "gemini-4-neon", "gpt-6.2-astra", "gpt-oss-20b", "hy4-flash", "kimi-k3.1-pro", "ling-3.0-flash", "ling-3.1-flash", "mimo-v2.6-flash", "qwen3.5-35b-darkbloom", "qwen3.6-plus-uncensored", "qwen3.7-flash", "solar-mini-4", "solar-pro-4", "abliterated-large-flash", "abliterated-large-v2", "gemma-4-uncensored", "glm-4.7-flash-heretic", "uncensored-1.2", "deepseek-v4.1-flash-abliterated", "inkling-2-mini", "ultra-ultra-fast-credits"},
	"cheapllm":            {"deepseek-v4.1-flash-1017"},
	"powertokens":         {"glm-4.7-flash"},
	"radeon":              {"Qwen3.8-Flash-Next", "DeepSeek-V4-Flash"},
	"pollinations-direct": {"openai/gpt-oss-120b", "deepseek-v4.1-flash"},
	"moondream":           {"moondream-2.5"},
	"blockrun":            {},
	"inferbase":           {},
	"kenari":              {"deepseek-v4.1-flash:free"},
	"kiosapi":             {"meta/llama-3.1-8b", "qwen/qwen3-30b", "zai/glm-4.7-flash", "google/gemma-4-26b", "aisingapore/sea-lion-27b"},
	"llmtr":               {},
	"lucidity":            {"synth-2.5-preview"},
	"meldport":            {"gpt-6-luna:free"},
	"novai":               {"glm-4.6v-flash", "glm-4.1v-thinking-flash", "glm-4.7-flash"},
	"silvr":               {},
	"waterfall":           {},
	"iteracompute":        {"qwen/qwen3.8-27b"},
	"dreamprompting":      {"auto", "openai/gpt-oss-20b", "codestral-latest"},
	"simplellm":           {"gemma-4-E4B", "Llama-3.1-8B-Instruct"},
	"zro":                 {},
	"clod":                {},
	"gizmo":               {},
	"nabh":                {},
	"nutrient":            {"nutrient-s", "nutrient-m"},
	"experiential":        {"claude-fable-5", "claude-opus-5", "claude-sonnet-5", "claude-opus-4.6", "claude-opus-4.7", "claude-opus-4.8", "claude-sonnet-4.6"},
	"septor":              {"auto"},
	"apinex":              {},
	"blaze":               {},
	"plugsky":             {},
	"serpsearch":          {},
	"outcrawl":            {},
	"varosity":            {},
	"apify":               {},
	"speechify":           {},
	"sail":                {"openai/gpt-oss-120b"},
	"jamai":               {},
	"jetbrains":           {"gpt-6-luna"},
	"deeprelay":           {"deepseek-v4.1-flash", "deepseek-v4-pro", "kimi-k3.1-pro", "glm-5.3", "qwen3.8-max", "minimax-m3.1-flash"},
	"opendesign-go":       {"deepseek-v4.1-flash", "deepseek-v4-pro", "glm-5.3-flashx", "claude-haiku-5.5"},
	"autoclaw":            {"zai_auto", "zai_auto-fast", "zai_glm-x-preview", "zaicoding_glm-5.3", "zai_glm-5.3-flash", "zai_glm-5.3-flashx-legal"},
	"qwencloud":           {"auto", "qwen4-max", "qwen3.8-flash", "glm-5.3", "deepseek-v4-pro"},
	"rime":                {}, "speechflow": {}, "typecast": {}, "freetts": {}, "roboflow": {},
	"x5lab": {}, "maxai": {}, "chat-oripe": {}, "meta-llama": {}, "inner-ai": {}, "twinmind": {}, "promptql": {},
	"deepai":      {"text2img"},
	"aclide":      {},
	"puter":       {},
	"sumopod":     {"MiniMax-M2.7-highspeed", "MiniMax-M3", "MiniMax-M3.1-Flash-Preview", "claude-fable-5-1", "claude-haiku-4-5", "claude-opus-4-8", "claude-opus-5", "claude-opus-5-5", "claude-sonnet-5", "deepseek-flash", "deepseek-v4-flash", "deepseek-v4-flash-0731:netra", "deepseek-v4-flash-vision-exp", "deepseek-v4-pro", "deepseek-v4.1-flash:netra", "gemini/gemini-3-flash-preview", "gemini/gemini-3.1-flash-lite", "gemini/gemini-3.1-pro-preview", "gemini/gemini-3.5-flash", "gemini/gemini-3.5-flash-lite", "gemini/gemini-3.7-flash", "gemini/gemini-3.8-flash", "glm-5", "glm-5-turbo", "glm-5.1", "glm-5.2", "glm-5.3-flash", "glm-5v-turbo", "gpt-4.1", "gpt-4.1-mini", "gpt-4.1-nano", "gpt-4o", "gpt-4o-mini", "gpt-5", "gpt-5-mini", "gpt-5-nano", "gpt-5.4", "gpt-5.4-mini", "gpt-5.4-nano", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-6-luna", "grok-4.7", "hy3", "kimi-k3", "mimo-v2.5", "mimo-v2.5-pro", "mimo-v2.6-flash", "mimo-v2.6-pro", "mimo-v2.6-pro-ultraspeed", "qwen3.6-flash", "qwen3.7-flash-2026-07-15", "qwen3.7-max", "qwen3.7-plus", "qwen3.8-flash", "qwen3.8-max", "seed-2-0-code", "seed-2-0-lite", "seed-2-0-mini", "seed-2-0-pro"},
	"dg":          {"nova-3", "nova-2", "whisper-large", "nova"},
	"ds":          {"deepseek-v4-pro", "deepseek-v4-pro-max", "deepseek-v4-pro-none", "deepseek-v4.1-flash", "deepseek-v4-flash", "deepseek-v4-flash-vision-exp", "deepseek-flash", "deepseek-chat", "deepseek-reasoner"},
	"fal":         {"fal-ai/flux/schnell", "fal-ai/flux/dev", "fal-ai/flux-pro/v1.1", "fal-ai/flux-pro/v1.1-ultra", "fal-ai/recraft-v3", "fal-ai/ideogram/v2", "fal-ai/stable-diffusion-v35-large"},
	"fal-ai":      {"fal-ai/flux/schnell", "fal-ai/flux/dev", "fal-ai/flux-pro/v1.1", "fal-ai/flux-pro/v1.1-ultra", "fal-ai/recraft-v3", "fal-ai/ideogram/v2", "fal-ai/stable-diffusion-v35-large"},
	"featherless": {"deepseek-ai/DeepSeek-V4-Pro", "deepseek-ai/DeepSeek-V4-Flash", "zai-org/GLM-5.2", "zai-org/GLM-5.1", "moonshotai/Kimi-K2.7-Code", "moonshotai/Kimi-K2.6", "moonshotai/Kimi-K2.5"},
	"fireworks":   {"accounts/fireworks/models/deepseek-v3p1", "accounts/fireworks/models/llama-v3p3-70b-instruct", "accounts/fireworks/models/qwen3-235b-a22b", "nomic-ai/nomic-embed-text-v1.5"},
	"fl":          {"deepseek-ai/DeepSeek-V4-Pro", "deepseek-ai/DeepSeek-V4-Flash", "zai-org/GLM-5.2", "zai-org/GLM-5.1", "moonshotai/Kimi-K2.7-Code", "moonshotai/Kimi-K2.6", "moonshotai/Kimi-K2.5"},
	// ElevenLabs declares one catalogue for both service kinds, so the STT ids
	// sit beside the TTS ones (open-sse/providers/registry/elevenlabs.js models[]).
	"elevenlabs": {"eleven_multilingual_v2", "eleven_turbo_v2_5", "scribe_v1", "scribe_v2"},
	"el":         {"eleven_multilingual_v2", "eleven_turbo_v2_5", "scribe_v1", "scribe_v2"},
	"gc":         {"gemini-4-argon", "gemini-3.1-pro-preview", "gemini-3-pro-preview", "gemini-3-flash-preview", "gemini-3.1-flash-lite-preview", "gemini-2.5-pro", "gemini-2.5-flash", "gemini-2.5-flash-lite"},
	"gcli":       {"grok-build", "grok-4.5", "grok-4.5-high", "grok-4.5-medium", "grok-4.5-low"},
	"gemini":     {"gemini-4-argon", "gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.6-flash", "gemini-3.5-flash-lite", "gemini-3.1-pro-preview", "gemini-3.1-flash-lite-preview", "gemini-3-flash-preview", "gemini-2.5-pro", "gemini-2.5-flash", "gemini-2.5-flash-lite", "gemma-4-31b-it", "gemini-embedding-2-preview", "gemini-embedding-001", "text-embedding-005", "text-embedding-004", "gemini-3.1-flash-image-preview", "gemini-3-pro-image-preview", "gemini-2.5-flash-image", "gemini-2.0-flash", "gemini-2.5-flash-native-audio-preview-09-17", "gemini-3.1-flash-tts-preview", "gemini-2.5-flash-preview-tts", "gemini-2.5-pro-preview-tts", "embedding-001"},
	"gemini-cli": {"gemini-4-argon", "gemini-3.1-pro-preview", "gemini-3-pro-preview", "gemini-3-flash-preview", "gemini-3.1-flash-lite-preview", "gemini-2.5-pro", "gemini-2.5-flash", "gemini-2.5-flash-lite"},
	// gemini-web lists both naming forms the site's own registry produces, so a
	// request written either way resolves. The registry names a model after its
	// category ("Pro", "Flash", "Argon") and its display label carries the
	// version ("3.1 Pro", "4 Argon"), so the same model is reachable as
	// gemini-argon and as gemini-4-argon. Both are catalogued rather than one
	// plus an alias table: the version moves with every release and would have
	// to be re-typed here each time, while the category does not.
	//
	// Which of these a session can actually be served is decided live, not here:
	// an anonymous session reaches the Flash-Lite entry only, and the executor
	// refuses a request for a model the session does not offer rather than
	// letting the site substitute another and file it under the requested name.
	"gemini-web": {
		"gemini-3.1-pro", "gemini-3.7-flash", "gemini-3.1-flash-lite",
		"gemini-pro", "gemini-flash", "gemini-flash-lite", "gemini-argon",
		"gemini-3-pro", "gemini-4-argon",
	},
	"gh":            {"gpt-5-mini", "gpt-5.3-codex", "gpt-5.4", "gpt-5.4-mini", "gpt-5.5", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-6-astra", "gpt-6-luna", "gpt-6-sol", "gpt-6.1-sol", "claude-fable-5", "claude-fable-5.1", "claude-haiku-4.5", "claude-haiku-5.5", "claude-opus-4.8", "claude-opus-4.8-fast", "claude-opus-5", "claude-opus-5.5", "claude-sonnet-4.6", "claude-sonnet-5", "claude-sonnet-5.5", "gemini-3.7-flash", "gemini-3.8-flash", "gemini-4-argon", "kimi-k3", "mai-code-1.1-flash", "text-embedding-3-small", "text-embedding-ada-002"},
	"github":        {"gpt-5-mini", "gpt-5.3-codex", "gpt-5.4", "gpt-5.4-mini", "gpt-5.5", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-6-astra", "gpt-6-luna", "gpt-6-sol", "gpt-6.1-sol", "claude-fable-5", "claude-fable-5.1", "claude-haiku-4.5", "claude-haiku-5.5", "claude-opus-4.8", "claude-opus-4.8-fast", "claude-opus-5", "claude-opus-5.5", "claude-sonnet-4.6", "claude-sonnet-5", "claude-sonnet-5.5", "gemini-3.7-flash", "gemini-3.8-flash", "gemini-4-argon", "kimi-k3", "mai-code-1.1-flash", "text-embedding-3-small", "text-embedding-ada-002"},
	"glm":           {"glm-5.3", "glm-5.3-flash", "glm-5.2", "glm-5.1", "glm-5-turbo", "glm-5", "glm-4.7", "glm-4.6v"},
	"glm-cn":        {"glm-5.3", "glm-5.3-flash", "glm-5.2", "glm-5.1", "glm-5-turbo", "glm-5", "glm-4.7", "glm-4.6v", "glm-4.6", "glm-4.5-air"},
	"grok-cli":      {"grok-build", "grok-4.7", "grok-4.5", "grok-4.5-high", "grok-4.5-medium", "grok-4.5-low"},
	"uc-web":        {"seedream-v4.5", "seedream-v5", "seedream-v5-flash", "nano-banana-pro-ultra", "nano-banana-pro", "nano-banana", "nano-banana-2", "gpt-image", "gpt-image-2", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst", "wan-2.6-image", "wan-2.7-text-to-image", "wan-2.7-text-to-image-pro", "prefect-pony-xl", "1.0", "1.1", "2.0", "flux-2-max", "SDXL", "realism", "realism-2", "z-image-turbo", "default", "turbo", "wan-2.2-uncensored-v2", "wan-2.2-uncensored", "wan-2.6", "wan-2.6-ultra", "wan-2.7", "wan-2.7-pro", "wan-2.7-uncensored", "wan-2.7-uncensored-v2", "wan-3.0", "wan-3.0-uncensored", "wan-3.0-uncensored-pro", "sora-2", "sora-2-pro", "grok-imagine-video", "bytedance-seedance-2.0", "seedance-2.0-fast", "seedance-2.0-uncensored", "seedance-2.0-fast-uncensored", "seedance-2.0-mini-uncensored", "seedance-2.0-mini-turbo", "seedance-v1.5-pro-uncensored", "seedance-2.5-uncensored", "seedance-2.5", "vidu-q3-uncensored", "av-gen-v2", "cosmos-predict", "minimax-h3", "happyhorse-1.0", "wan/v2.2-a14b"},
	"veoaifree-web": {"veo", "seedance", "nano-banana"},
	"grok-web":      {"grok-3", "grok-3-mini", "grok-3-thinking", "grok-4", "grok-4-mini", "grok-4-thinking", "grok-4-heavy", "grok-4.1-mini", "grok-4.1-fast", "grok-4.1-expert", "grok-4.1-thinking", "grok-4.2", "grok-4.20", "grok-4.20-beta", "grok-image", "grok-video"},
	// copilot-web: passthrough lane (xrouter registry, pinned 7fd5698) — the
	// web /c/api serves whatever the signed-in Copilot subscription allows.
	// ovh: OVH Kepler AI keyless endpoint (xrouter registry, pinned 7fd5698).
	"maritalk": {"sabia-4", "sabia-4-thinking", "sabiazinho-4"},
	"amazon-q": {"amazon-q"},
	"aq":       {"amazon-q"},
	// gitlab-duo models served by the GitLab Duo chat endpoint (OmniRoute
	// open-sse registry gitlab-duo, pinned 632d84f5).
	"gitlab":                 {"claude-sonnet-4-6", "claude-haiku-4-5"},
	"gld":                    {"claude-sonnet-4-6", "claude-haiku-4-5"},
	"ovh":                    {"Qwen3.6-27B", "Qwen3.8-27B", "Qwen3.5-397B-A17B", "gpt-oss-120b", "gpt-oss-20b", "Mistral-Small-3.2-24B-Instruct-2506", "Meta-Llama-3_3-70B-Instruct", "Qwen2.5-VL-72B-Instruct"},
	"ai21":                   {"jamba-large-1.7", "jamba-mini-2"},
	"codestral":              {"codestral-2508", "codestral-latest"},
	"writer":                 {"palmyra-x5", "palmyra-x4"},
	"upstage":                {"solar-pro3", "solar-mini"},
	"reka":                   {"reka-flash-3", "reka-flash", "reka-edge-2603"},
	"liquid":                 {"liquid-lfm-40b"},
	"inception":              {"mercury-2", "mercury-2.5"},
	"galadriel":              {"galadriel-latest"},
	"pioneer":                {"Qwen/Qwen3-32B", "Qwen/Qwen3.6-27B", "Qwen/Qwen3.5-9B", "Qwen/Qwen3-8B", "Qwen/Qwen3-4B-Base", "Qwen/Qwen3-1.7B-Base", "meta-llama/Llama-3.1-8B-Instruct", "meta-llama/Llama-3.2-1B-Instruct", "google/gemma-3-4b-pt", "HuggingFaceTB/SmolLM3-3B-Base"},
	"yi":                     {"yi-large"},
	"bigmodel":               {"glm-5.3", "glm-5.3-flash", "glm-5.2", "glm-5.1", "glm-5-turbo", "glm-5", "glm-4.7", "glm-4.7-flash", "glm-4.7-flashx", "glm-4.6", "glm-4.5-air", "glm-4.5-airx", "glm-4.5-flash", "glm-4-flash-250414", "glm-4-flashx-250414"},
	"stepfun":                {"step-5-preview", "step-3.7-flash", "step-3.5-flash", "step-3.5-flash-2603", "step-1o-turbo-vision", "step-1v"},
	"sparkdesk":              {"4.0Ultra", "generalv3", "pro-128k", "lite"},
	"internlm":               {"intern-s1-pro", "intern-s1", "intern-s1-mini", "internvl3.5-latest", "intern-latest"},
	"longcat":                {"LongCat-2.0"},
	"ant-ling":               {"Ling-2.6-1T", "Ring-2.6-1T", "Ling-2.6-flash"},
	"coze":                   {"claude-3-7-sonnet-20250514"},
	"plamo":                  {"plamo-3.0-prime"},
	"sarvam":                 {"sarvam-105b", "sarvam-30b"},
	"typhoon":                {"typhoon-v2.5-30b-a3b-instruct"},
	"qwen-cloud":             {"qwen3.8-max", "qwen3.7-max-2026-06-08", "qwen3.7-plus", "qwen3.6-plus", "qwen3.6-27b", "qwen3.6-35b-a3b", "qwen3.5-plus-2026-04-20", "qwen3.5-122b-a10b", "qwen3.5-397b-a17b", "glm-5.2", "glm-5.2-fast-preview", "deepseek-v4-pro", "deepseek-v4-flash", "kimi-k2.7-code"},
	"alibaba":                {"qwen3.8-max", "qwen3.7-max", "qwen3.7-plus", "qwen3.6-plus", "qwen3.6-27b", "qwen3.6-35b-a3b", "qwen3.5-plus", "qwen3.5-122b-a10b", "qwen3.5-397b-a17b", "glm-5.2", "glm-5.2-fast-preview", "deepseek-v4-pro", "deepseek-v4-flash", "kimi-k2.7-code"},
	"qwen-cloud-token-plan":  {"qwen3.8-max", "qwen3.7-max", "qwen3.7-plus", "qwen3.6-flash", "glm-5.2", "deepseek-v4-pro", "deepseek-v4-flash-0731"},
	"xiaomi-mimo-token-plan": {"xiaomi-mimo-token-plan"},
	"baichuan":               {"Baichuan4-Turbo", "Baichuan4-Air", "Baichuan4", "Baichuan3-Turbo", "Baichuan3-Turbo-128k"},
	"volcengine":             {"deepseek-v3-2-251201", "doubao-seed-2-0-pro-260215", "doubao-seed-2-0-code-preview-260215", "kimi-k2-5-260127", "glm-4-7-251222", "DeepSeek-V4-Flash", "DeepSeek-V4-Pro"},
	"doubao":                 {"doubao-seed-2-0-pro-260215", "doubao-seed-2-0-lite-260215", "doubao-seed-2-0-mini-260215", "doubao-seed-2-0-code-preview-260215", "doubao-seed-1-8-251228", "doubao-seed-1-6-251015", "doubao-seed-1-6-flash-250828", "doubao-1-5-pro-32k-250115", "doubao-pro-32k"},
	"zai":                    {"glm-5.3", "glm-5.3-flash", "glm-5.2", "glm-5.1", "glm-5", "glm-5-turbo", "glm-4.7-flash", "glm-4.7"},
	"sealion":                {"aisingapore/Llama-SEA-LION-v3.5-70B-R", "aisingapore/Llama-SEA-LION-v3-70B-IT", "aisingapore/Gemma-SEA-LION-v4-27B-IT", "aisingapore/Qwen-SEA-LION-v4.5-27B-IT", "aisingapore/Qwen-SEA-LION-v4-32B-IT"},
	"deepinfra":              {"anthropic/claude-4-opus", "anthropic/claude-4-sonnet", "openai/gpt-oss-120b", "openai/gpt-oss-20b", "google/gemma-4-31B-it", "google/gemma-4-26B-A4B-it", "nvidia/NVIDIA-Nemotron-3-Super-120B-A12B", "nvidia/Nemotron-3-Nano-Omni-30B-A3B-Reasoning", "meta-llama/Llama-4-Maverick-17B-128E-Instruct-FP8", "meta-llama/Llama-4-Scout-17B-16E-Instruct", "meta-llama/Llama-3.3-70B-Instruct-Turbo", "NousResearch/Hermes-3-Llama-3.1-405B", "deepseek-ai/DeepSeek-V4-Pro", "deepseek-ai/DeepSeek-V4-Flash", "zai-org/GLM-5.1", "moonshotai/Kimi-K2.6", "MiniMaxAI/MiniMax-M2.5", "Qwen/Qwen3.6-35B-A3B", "Qwen/Qwen3.5-397B-A17B", "Qwen/Qwen3.5-122B-A10B", "XiaomiMiMo/MiMo-V2.5-Pro", "XiaomiMiMo/MiMo-V2.5"},
	"baseten":                {"zai-org/GLM-5.3", "GLM 5.3", "zai-org/GLM-5.3-Fast", "GLM 5.3 Fast", "zai-org/GLM-5.3-Flash", "GLM 5.3 Flash", "zai-org/GLM-5.2", "GLM 5.2", "zai-org/GLM-5.2-Fast", "GLM 5.2 Fast", "zai-org/GLM-4.7", "GLM 4.7", "deepseek-ai/DeepSeek-V4-Pro", "DeepSeek V4 Pro", "deepseek-ai/DeepSeek-V4-Pro-0813", "DeepSeek V4 Pro 0813", "deepseek-ai/DeepSeek-V4-Flash-0731", "DeepSeek V4 Flash 0731", "moonshotai/Kimi-K3", "Kimi K3", "moonshotai/Kimi-K2.6", "Kimi K2.6", "moonshotai/Kimi-K2.7-Code", "Kimi K2.7 Code", "openai/gpt-oss-120b", "GPT OSS 120B", "nvidia/NVIDIA-Nemotron-3-Ultra-550B-A55B", "Nemotron 3 Ultra", "thinkingmachines/inkling", "Inkling", "thinkingmachines/inkling-small", "Inkling Small"},
	"heroku":                 {"claude-opus-4-7", "claude-4-6-sonnet", "claude-4-5-haiku", "glm-4-7", "kimi-k2-5", "minimax-m2-1", "deepseek-v3-2", "qwen3-coder-480b", "qwen3-235b", "gpt-oss-120b", "nova-pro", "nova-2-lite"},
	"novita":                 {"deepseek/deepseek-v4-pro", "deepseek/deepseek-v4-flash", "deepseek/deepseek-v3.2", "moonshotai/kimi-k3", "moonshotai/kimi-k2.7-code", "moonshotai/kimi-k2.6", "zai-org/glm-5.2", "zai-org/glm-5.1", "zai-org/glm-4.7", "minimax/minimax-m3", "minimax/minimax-m2.7", "qwen/qwen3.7-max", "qwen/qwen3.6-plus", "qwen/qwen3.5-397b-a17b", "qwen/qwen3-coder-480b-a35b-instruct", "xiaomimimo/mimo-v2.5-pro", "google/gemma-4-31b-it", "meta-llama/llama-3.1-8b-instruct"},
	"nscale":                 {"moonshotai/Kimi-K2.5", "Qwen/Qwen3-235B-A22B-Instruct-2507", "openai/gpt-oss-120b", "openai/gpt-oss-20b", "meta-llama/Llama-4-Scout-17B-16E-Instruct", "meta-llama/Llama-3.3-70B-Instruct"},
	"publicai":               {"swiss-ai/apertus-70b-instruct", "swiss-ai/Apertus-8B-Instruct-2509", "aisingapore/Qwen-SEA-LION-v4-32B-IT", "aisingapore/Gemma-SEA-LION-v4-27B-IT", "allenai/Olmo-3-32B-Think", "allenai/Olmo-3-7B-Instruct", "utter-project/EuroLLM-22B-Instruct-2512"},
	"wandb":                  {"openai/gpt-oss-120b", "Qwen/Qwen3-Coder-480B-A35B-Instruct", "deepseek-ai/DeepSeek-V3.1"},
	"ollama-cloud":           {"gpt-oss:20b", "gpt-oss:120b", "deepseek-v4-pro", "deepseek-v4-flash", "kimi-k2.6", "glm-5.1", "glm-5.2", "minimax-m3", "minimax-m2.7", "gemma4:31b", "nemotron-3-super", "qwen3.5:397b"},
	"lambda-ai":              {"lambda-ai"},
	"bytez":                  {"meta-llama/Llama-3.3-70B-Instruct", "mistralai/Mistral-7B-Instruct-v0.3", "Qwen/Qwen2.5-72B-Instruct"},
	"inference-net":          {"inference-net"},
	"hetzner":                {"hetzner"},
	"modal":                  {"google/gemini-2.0-flash"},
	"predibase":              {"llama-3.3-70b"},
	"grokified":              {"grokified"},
	"featherless-ai":         {"featherless-ai"},
	"ovhcloud":               {"Meta-Llama-3_3-70B-Instruct", "Qwen2.5-Coder-32B-Instruct", "Mistral-Small-3.2-24B-Instruct-2506"},
	"kie":                    {"claude-fable-5", "claude-opus-5", "claude-sonnet-5", "claude-haiku-4-5", "gpt-5-6-sol", "gpt-5-6-terra", "gpt-5-6-luna", "gemini-3-1-pro", "gemini-3-7-flash", "grok-4-6"},
	"openvecta":              {"glm-4.7-flash", "claude-sonnet-4.6", "deepseek-v4-flash", "gpt-oss-120b", "gemma-4-31b", "kimi-k2.6", "llama-3.3-70b-instruct", "llama-4-maverick", "nemotron-3-super-120b"},
	"scaleway":               {"qwen3-235b-a22b-instruct-2507", "llama-3.1-70b-instruct", "llama-3.1-8b-instruct", "mistral-small-3.2-24b-instruct-2506", "deepseek-v3-0324", "gpt-oss-120b"},
	"tabitoken":              {"claude-opus-5", "claude-opus-5-thinking", "claude-opus-4-8", "claude-opus-4-8-thinking"},
	"agentrouter":            {"claude-opus-4-8", "claude-opus-5", "gpt-5.6-sol"},
	"ainative":               {"qwen3-235b-cerebras", "qwen3-32b", "qwen3-14b", "qwen3-8b", "llama-4-maverick", "llama3.1-8b-cerebras", "deepseek-r1", "nous-coder", "gemini-flash"},
	"aion":                   {"aion-labs/aion-3.0", "aion-labs/aion-3.0-mini", "aion-labs/aion-2.5", "aion-labs/aion-2.0", "aion-labs/aion-rp-llama-3.1-8b"},
	"apmix":                  {"claude-haiku-4-5", "claude-sonnet-5", "claude-opus-5", "claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6", "claude-fable-5", "claude-sonnet-4-6", "gpt-5.6-terra", "gpt-5.6-sol", "gpt-5.6-luna", "gpt-5.5", "gpt-6-astra", "gpt-6-sol", "gpt-6-luna", "gpt-6-luna-free", "gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.6-flash", "gemini-3.1-pro", "grok-4.5", "grok-4.6", "grok-4.7", "deepseek-v4-pro", "deepseek-v4-flash", "deepseek-v4.1-flash", "deepseek-v4-flash-free", "qwen3.8-flash", "qwen3.8-max", "glm-5.3-flash", "glm-5.3", "glm-5.2", "glm-5-turbo", "kimi-k2.7-code", "kimi-k3", "mimo-v2.5-pro", "mimo-v2.5", "hy4-preview", "composer-2.5-fast", "minimax-m3", "MiniMax M3", "muse-spark-1.3"},
	"cloudcode-one":          {"glm-4.7-flash", "glm-4.6v-flash"},
	"crof":                   {"deepseek-v4-pro", "deepseek-v4-flash", "deepseek-v4-flash-0731", "deepseek-v3.2", "kimi-k2.6", "kimi-k2.7-code", "kimi-k3", "kimi-k3-eco", "glm-5.1", "glm-5.2", "mimo-v2.5-pro", "gemma-4-31b-it", "qwen3.6-27b", "qwen3.5-397b-a17b", "qwen3.5-9b"},
	"demonroute":             {"dphn/Dolphin3.0-Llama3.1-8B", "dphn/Dolphin-Mistral-24B-Venice-Edition", "TheDrummer/Artemis-31B-v1.2", "TheDrummer/Cydonia-24B-v4.3", "huihui-ai/Huihui-Qwen3.6-35B-A3B-abliterated", "huihui-ai/Huihui-gemma-4-31B-it-abliterated-v2", "dphn/dolphin-2.9.3-mistral-nemo-12b"},
	"dgrid":                  {"dgridai/free"},
	"dit":                    {"gpt-5.4", "claude-sonnet-4-6"},
	"empiriolabs":            {"qwen3-8-flash", "qwen3-7-max", "glm-5-3", "kimi-k2-7-code", "deepseek-v4-pro", "deepseek-v4-1-flash", "minimax-m3"},
	"factory":                {"auto"},
	"freeaiapikey":           {"openai/gpt-4o", "openai/gpt-5.4", "openai/gpt-5.5", "openai/gpt-5.6-sol", "anthropic/claude-opus-4.6", "anthropic/claude-opus-4.7", "anthropic/claude-opus-4.8", "anthropic/claude-opus-5", "anthropic/claude-sonnet-4.6", "anthropic/claude-sonnet-5"},
	"freemodel-dev":          {"gpt-5.5", "gpt-5.4", "gpt-5.4-mini", "gpt-5.3-codex"},
	"freetheai":              {"fta/zai/glm-5.3", "fta/kimi/k3"},
	"g4f-gemini":             {"models/gemini-2.5-flash", "models/gemini-2.5-pro"},
	"g4f-groq":               {"llama-3.3-70b-versatile", "llama-3.1-8b-instant"},
	"g4f-nvidia":             {"nvidia/nemotron-3-nano-30b-a3b", "z-ai/glm-5.2", "minimaxai/minimax-m2.7"},
	"g4f-ollama":             {"gemma3:4b"},
	"g4f-pollinations":       {"openai", "openai-fast"},
	"gisoo":                  {"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "gpt-5.6-sol", "gpt-5.5", "gemini-3.8-flash", "gemini-3.1-pro-preview", "deepseek-v4-pro", "deepseek-flash"},
	"gitlawb":                {"gitlawb"},
	"llm-kiwi":               {"auto", "hrLLM"},
	"mixlayer":               {"qwen/qwen3.5-4b-free"},
	"nanogpt":                {"chatgpt-4o-latest", "claude-3.5-sonnet", "gpt-4o-mini"},
	"nara":                   {"agnes-2.0-flash", "agnes-2.5-flash", "laguna-s-2.1", "minimax-m3-free", "mistral-large", "mistral-medium-3-5", "qwen3.8-27b", "stepfun-3.7-flash"},
	"navy":                   {"llama-3.3-70b-instruct", "gemma-4-31b-it", "deepseek-v4-flash", "deepseek-chat", "mistral-small-latest", "llama-4-scout"},
	"openference-api":        {"GLM-5.2", "Qwen3.8 27b", "Llama 3.2 3B"},
	"paraloncloud":           {"qwen3.8-27b", "qwen3-3b"},
	"routeway":               {"llama-3.3-70b-instruct:free", "nemotron-3-nano-30b-a3b:free", "nemotron-nano-9b-v2:free", "step-3.7-flash:free", "step-3.5-flash:free", "laguna-m.1:free", "laguna-xs.2:free", "llama-3.2-3b-instruct:free"},
	"wafer":                  {"DeepSeek-V4-Pro", "MiniMax-M2.7", "Qwen3.5-397B-A17B", "GLM-5.1"},
	"xkiro":                  {"qwen/qwen3-vl-plus:free", "sensenova/sensenova-6.8-flash-lite", "minimax/minimax-m2.7:free", "minimax/minimax-m2.7-highspeed:free", "minimax/minimax-m2.5:free", "minimax/minimax-m3:free", "minimax/minimax-m2.1-highspeed:free", "minimax/minimax-m2.5-highspeed:free", "minimax/minimax-m2.1:free", "minimax/minimax-m2:free", "qwen/qwen3.5-flash:free", "qwen/qwen3.6-plus:free", "qwen/qwen3.5-397b-a17b:free", "qwen/qwen3.5-omni-flash:free", "mistralai/mistral-large-2512", "mistralai/mistral-medium-3.5", "mistralai/mistral-small-2603", "mistralai/codestral-2508", "mistralai/devstral-medium", "mistralai/ministral-8b", "mistralai/ministral-3b", "deepseek/deepseek-v4-pro", "deepseek/deepseek-v3.2", "deepseek/deepseek-chat-v3.1", "qwen/qwen3.7-plus:free", "mistralai/ministral-14b", "qwen/qwen3.6-max-preview:free", "qwen/qwen3.5-plus:free", "qwen/qwen3.5-omni-plus:free", "deepseek/deepseek-v4-flash", "sensenova/sensenova-6.7-flash-lite", "qwen/qwen3.8-max:free", "qwen/qwen3.7-max:free", "qwen/qwen3.6-27b:free", "qwen/qwen3.6-35b-a3b:free", "qwen/qwen3-max:free", "qwen/qwen3-coder-plus:free", "qwen/qwen-plus-2025-07-28:free", "qwen/qwen3-omni-flash:free"},
	"yolo-auto":              {"qwen3.6-35b-a3b"},
	"zenmux":                 {"google/gemini-3.1-pro-preview", "google/gemini-3-flash-preview", "openai/gpt-5", "anthropic/claude-sonnet-4.5", "anthropic/claude-opus-4.5", "deepseek/deepseek-chat", "x-ai/grok-4.1-fast", "mistralai/mistral-large-2512", "z-ai/glm-4.6v-flash"},
	"orcarouter":             {"orcarouter/auto", "openai/gpt-5.5", "google/gemini-3.6-flash", "anthropic/claude-opus-4.8", "grok/grok-4.3", "deepseek/deepseek-v4-pro", "minimax/minimax-m2.7", "qwen/qwen3.7-max"},
	"uc-direct":              {"claude-opus-5", "claude-opus-5-fast", "claude-fable-5", "claude-opus-4.8", "claude-opus-4.5", "claude-sonnet-4.5", "claude-haiku-4.5", "claude-opus-4.7", "claude-opus-4.6", "claude-sonnet-4.6", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-4o", "gpt-4o-mini", "gpt-5.2", "gpt-5.2-codex", "gpt-5.3-codex", "gpt-5.4", "gpt-5.4-mini", "gpt-5.4-pro", "gpt-5.4-nano", "gpt-5.5", "gpt-5.5-pro", "gpt-5-mini", "gpt-5-nano", "openai-gpt-oss-120b", "gemini-3-6-flash", "gemini-3-flash-preview", "gemini-3.1-pro-preview", "gemini-3.1-flash-lite", "gemini-2.5-pro", "gemini-2.5-flash", "gemma-3-27b-it", "grok-4-6", "grok-4.5", "grok-4.20-beta", "grok-4.3", "deepseek-v4-flash-0731", "deepseek-v3.2", "deepseek-v4-pro", "deepseek-v4-flash", "deepseek-r1", "qwen-3-8-2-4t-a95b", "qwen-3-8-max", "qwen-3-6-35b-a3b", "qwen3-235b-a22b-2507", "qwen3-235b-a22b-thinking-2507", "qwen3.5-397b-a17b", "qwen3.6-27b", "qwen3-30b-a3b", "qwen3-5-35b-a3b", "qwen3-5-9b", "qwen3-coder", "qwen3-next-80b-a3b-instruct", "qwen3-vl-235b-a22b-thinking", "qwen3-vl-30b-a3b-thinking", "qwen3.5-flash", "qwen3.5-plus", "kimi-k3", "kimi-k2", "kimi-k2.5", "kimi-k2.6", "kimi-k2-thinking", "glm-5.2", "glm-4.7-flash", "glm-5", "glm-5.1", "glm-4.7", "glm-4.6", "minimax-m2.1", "minimax-m2.5", "minimax-m2.7", "mistral-large", "mistral-small-3.2-24b-instruct", "llama-3.2-3b-instruct", "llama-3.3-70b-instruct", "nvidia-nemotron-3-5-lightning-30b-a3b", "nvidia-nemotron-3-nano-30b-a3b", "hermes-3-llama-3.1-405b", "aion-labs.aion-2-0", "inkling"},
	"synthetic":              {"hf:openai/gpt-oss-120b", "hf:zai-org/GLM-5.2", "hf:moonshotai/Kimi-K2.7-Code", "hf:Qwen/Qwen3.6-27B", "hf:MiniMaxAI/MiniMax-M3", "hf:zai-org/GLM-4.7-Flash", "hf:nvidia/NVIDIA-Nemotron-3-Super-120B-A12B-NVFP4"},
	"copilot-web":            {"copilot-pro", "gpt-4o", "gpt-4-turbo"},
	"yuanbao-web":            {"deepseek-v3", "deepseek-r1", "hunyuan", "hunyuan-t1"},
	"zai-web":                {"glm-5.3-flash", "glm-5.3", "glm-5.2", "glm-4-plus"},
	"notion-web":             {"claude-3-5-sonnet", "gpt-4o"},
	"arena-ai":               {"gpt-5.5-instant", "gemini-3.1-pro-preview", "gemini-3.6-flash", "gemini-3-flash", "grok-4.20-beta-0309-reasoning", "glm-5", "qwen3.7-plus", "gpt-5.1-high", "minimax-m3", "kimi-k2-thinking-turbo", "o3-2025-04-16", "claude-haiku-4-5-20251001", "deepseek-v3", "deepseek-r1"},
	"arena":                  {"gpt-5.5-instant", "gemini-3.1-pro-preview", "gemini-3.6-flash", "gemini-3-flash", "grok-4.20-beta-0309-reasoning", "glm-5", "qwen3.7-plus", "gpt-5.1-high", "minimax-m3", "kimi-k2-thinking-turbo", "o3-2025-04-16", "claude-haiku-4-5-20251001", "deepseek-v3", "deepseek-r1"},
	"lmarena":                {"gpt-5.5-instant", "gemini-3.1-pro-preview", "gemini-3.6-flash", "gemini-3-flash", "grok-4.20-beta-0309-reasoning", "glm-5", "qwen3.7-plus", "gpt-5.1-high", "minimax-m3", "kimi-k2-thinking-turbo", "o3-2025-04-16", "claude-haiku-4-5-20251001", "deepseek-v3", "deepseek-r1"},
	// claude-web: one passthrough model id; the web lane picks its own model
	// server-side (TODO_OWNER in the executor) — no free-catalog headline row.
	"claude-web":           {"claude-web"},
	"gptme":                {"gpt-6-luna", "gpt-6-1-terra"},
	"groq":                 {"llama-3.3-70b-versatile", "meta-llama/llama-4-maverick-17b-128e-instruct", "qwen/qwen3-32b", "openai/gpt-oss-120b", "whisper-large-v3", "whisper-large-v3-turbo", "distil-whisper-large-v3-en"},
	"gw":                   {"grok-3", "grok-3-mini", "grok-3-thinking", "grok-4", "grok-4-mini", "grok-4-thinking", "grok-4-heavy", "grok-4.1-mini", "grok-4.1-fast", "grok-4.1-expert", "grok-4.1-thinking", "grok-4.2"},
	"hf":                   {"black-forest-labs/FLUX.1-schnell", "black-forest-labs/FLUX.1-dev", "black-forest-labs/FLUX.1-Krea-dev", "black-forest-labs/FLUX.1-Kontext-dev", "black-forest-labs/FLUX.2-dev", "black-forest-labs/FLUX.2-klein-9B", "black-forest-labs/FLUX.2-klein-4B", "black-forest-labs/FLUX.2-klein-base-9B", "black-forest-labs/FLUX.2-klein-base-4B", "stabilityai/stable-diffusion-xl-base-1.0", "stabilityai/stable-diffusion-3.5-large", "stabilityai/stable-diffusion-3.5-large-turbo", "Qwen/Qwen-Image", "Qwen/Qwen-Image-2512", "Qwen/Qwen-Image-Edit", "Qwen/Qwen-Image-Edit-2509", "Qwen/Qwen-Image-Edit-2511", "ideogram-ai/ideogram-4-fp8", "tencent/HunyuanImage-3.0", "Tongyi-MAI/Z-Image-Turbo", "krea/Krea-2-Turbo", "HiDream-ai/HiDream-I1-Fast", "playgroundai/playground-v2.5-1024px-aesthetic", "openai/whisper-large-v3", "openai/whisper-large-v3-turbo"},
	"huggingface":          {"black-forest-labs/FLUX.1-schnell", "black-forest-labs/FLUX.1-dev", "black-forest-labs/FLUX.1-Krea-dev", "black-forest-labs/FLUX.1-Kontext-dev", "black-forest-labs/FLUX.2-dev", "black-forest-labs/FLUX.2-klein-9B", "black-forest-labs/FLUX.2-klein-4B", "black-forest-labs/FLUX.2-klein-base-9B", "black-forest-labs/FLUX.2-klein-base-4B", "stabilityai/stable-diffusion-xl-base-1.0", "stabilityai/stable-diffusion-3.5-large", "stabilityai/stable-diffusion-3.5-large-turbo", "Qwen/Qwen-Image", "Qwen/Qwen-Image-2512", "Qwen/Qwen-Image-Edit", "Qwen/Qwen-Image-Edit-2509", "Qwen/Qwen-Image-Edit-2511", "ideogram-ai/ideogram-4-fp8", "tencent/HunyuanImage-3.0", "Tongyi-MAI/Z-Image-Turbo", "krea/Krea-2-Turbo", "HiDream-ai/HiDream-I1-Fast", "playgroundai/playground-v2.5-1024px-aesthetic", "openai/whisper-large-v3", "openai/whisper-large-v3-turbo"},
	"hunyuan":              {"hunyuan-turbos-latest", "hunyuan-t1-latest"},
	"hyp":                  {"Qwen/QwQ-32B", "deepseek-ai/DeepSeek-R1", "deepseek-ai/DeepSeek-V3", "meta-llama/Llama-3.3-70B-Instruct", "meta-llama/Llama-3.2-3B-Instruct", "Qwen/Qwen2.5-72B-Instruct", "Qwen/Qwen2.5-Coder-32B-Instruct", "NousResearch/Hermes-3-Llama-3.1-70B"},
	"hyperbolic":           {"Qwen/QwQ-32B", "deepseek-ai/DeepSeek-R1", "deepseek-ai/DeepSeek-V3", "meta-llama/Llama-3.3-70B-Instruct", "meta-llama/Llama-3.2-3B-Instruct", "Qwen/Qwen2.5-72B-Instruct", "Qwen/Qwen2.5-Coder-32B-Instruct", "NousResearch/Hermes-3-Llama-3.1-70B"},
	"ideogram":             {"V_3", "V_2A"},
	"leonardo":             {"phoenix", "sdxl"},
	"if":                   {"qwen3-coder-plus", "qwen3-max", "qwen3-vl-plus", "qwen3-max-preview", "qwen3-235b", "qwen3-235b-a22b-instruct", "qwen3-235b-a22b-thinking-2507", "qwen3-32b", "kimi-k2", "deepseek-v3.2", "deepseek-v3.1", "deepseek-v3", "deepseek-r1", "glm-4.7", "iflow-rome-30ba3b"},
	"iflow":                {"qwen3-coder-plus", "qwen3-max", "qwen3-vl-plus", "qwen3-max-preview", "qwen3-235b", "qwen3-235b-a22b-instruct", "qwen3-235b-a22b-thinking-2507", "qwen3-32b", "kimi-k2", "deepseek-v3.2", "deepseek-v3.1", "deepseek-v3", "deepseek-r1", "glm-4.7", "iflow-rome-30ba3b"},
	"kc":                   {"anthropic/claude-sonnet-4-20250514", "anthropic/claude-opus-4-20250514", "google/gemini-2.5-pro", "google/gemini-2.5-flash", "openai/gpt-4.1", "openai/o3", "deepseek/deepseek-chat", "deepseek/deepseek-reasoner"},
	"kgw":                  {"kilo-auto/free", "upstage/solar-mini-4-5-free", "recursive/flint-v1.1:free", "scaledown/toolcall:free", "nvidia/nemotron-3.5-super-vl:free", "nvidia/nemotron-3-ultra-550b-a55b:free", "kilo-auto/frontier", "kilo-auto/balanced"},
	"kilo-gateway":         {"kilo-auto/free", "upstage/solar-mini-4-5-free", "recursive/flint-v1.1:free", "scaledown/toolcall:free", "nvidia/nemotron-3.5-super-vl:free", "nvidia/nemotron-3-ultra-550b-a55b:free", "kilo-auto/frontier", "kilo-auto/balanced"},
	"kilocode":             {"anthropic/claude-sonnet-4-20250514", "anthropic/claude-opus-4-20250514", "google/gemini-2.5-pro", "google/gemini-2.5-flash", "openai/gpt-4.1", "openai/o3", "deepseek/deepseek-chat", "deepseek/deepseek-reasoner"},
	"kimchi":               {"minimax-m3", "kimi-k2.7", "kimi-k2.6", "kimi-k2.5", "nemotron-3-ultra-fp4", "minimax-m2.7", "claude-opus-4-6", "claude-sonnet-4-6"},
	"kimi":                 {"kimi-k3", "k3", "kimi-for-coding", "kimi-for-coding-highspeed", "kimi-k2.7-code", "kimi-k2.7-code-highspeed", "kimi-k2.6", "kimi-k2.5", "kimi-k2.5-thinking", "kimi-latest"},
	"gaip":                 {"gemini-4-hydrogen", "gemini-4-neon", "gemini-4-carbon", "gemini-3.5-flash-lite", "gemini-flash-lite-latest"},
	"google-ai-plan":       {"gemini-4-hydrogen", "gemini-4-neon", "gemini-4-carbon", "gemini-3.5-flash-lite", "gemini-flash-lite-latest"},
	"kiro":                 {"claude-opus-5", "claude-opus-5-thinking", "claude-opus-5-agentic", "claude-opus-5-thinking-agentic", "claude-opus-4.8", "claude-opus-4.8-thinking", "claude-opus-4.8-agentic", "claude-opus-4.8-thinking-agentic", "claude-opus-4.7", "claude-opus-4.7-thinking", "claude-opus-4.7-agentic", "claude-opus-4.7-thinking-agentic", "claude-opus-4.5", "claude-opus-4.5-thinking", "claude-opus-4.5-agentic", "claude-opus-4.5-thinking-agentic", "claude-sonnet-5", "claude-sonnet-4.5", "claude-haiku-4.5", "deepseek-3.2", "qwen3-coder-next", "glm-5", "MiniMax-M2.5", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "claude-sonnet-5-thinking", "claude-sonnet-4.5-thinking", "claude-haiku-4.5-thinking", "gpt-5.6-sol-thinking", "gpt-5.6-terra-thinking", "gpt-5.6-luna-thinking", "claude-sonnet-5-agentic", "claude-sonnet-4.5-agentic", "claude-haiku-4.5-agentic", "gpt-5.6-sol-agentic", "gpt-5.6-terra-agentic", "gpt-5.6-luna-agentic", "claude-sonnet-5-thinking-agentic", "claude-sonnet-4.5-thinking-agentic", "claude-haiku-4.5-thinking-agentic", "gpt-5.6-sol-thinking-agentic", "gpt-5.6-terra-thinking-agentic", "gpt-5.6-luna-thinking-agentic"},
	"kr":                   {"claude-opus-5", "claude-opus-5-thinking", "claude-opus-5-agentic", "claude-opus-5-thinking-agentic", "claude-opus-4.8", "claude-opus-4.8-thinking", "claude-opus-4.8-agentic", "claude-opus-4.8-thinking-agentic", "claude-opus-4.7", "claude-opus-4.7-thinking", "claude-opus-4.7-agentic", "claude-opus-4.7-thinking-agentic", "claude-opus-4.5", "claude-opus-4.5-thinking", "claude-opus-4.5-agentic", "claude-opus-4.5-thinking-agentic", "claude-sonnet-5", "claude-sonnet-4.5", "claude-haiku-4.5", "deepseek-3.2", "qwen3-coder-next", "glm-5", "MiniMax-M2.5", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "claude-sonnet-5-thinking", "claude-sonnet-4.5-thinking", "claude-haiku-4.5-thinking", "gpt-5.6-sol-thinking", "gpt-5.6-terra-thinking", "gpt-5.6-luna-thinking", "claude-sonnet-5-agentic", "claude-sonnet-4.5-agentic", "claude-haiku-4.5-agentic", "gpt-5.6-sol-agentic", "gpt-5.6-terra-agentic", "gpt-5.6-luna-agentic", "claude-sonnet-5-thinking-agentic", "claude-sonnet-4.5-thinking-agentic", "claude-haiku-4.5-thinking-agentic", "gpt-5.6-sol-thinking-agentic", "gpt-5.6-terra-thinking-agentic", "gpt-5.6-luna-thinking-agentic"},
	"llm7":                 {"gpt-5.5", "claude-opus-5", "deepseek-v4-flash", "grok-4.5", "kimi-k3"},
	"mimo":                 {"mimo-x-pro-preview", "mimo-x-flash-preview", "mimo-v2.5-pro", "mimo-v2.5", "mimo-v2-omni", "mimo-v2-flash", "mimo-v2.5-tts"},
	"mimo-free":            {"mimo-auto"},
	"minimax":              {"MiniMax-M3", "MiniMax-M2.7", "MiniMax-M2.5", "MiniMax-M2.1", "minimax-image-01", "speech-2.8-hd", "speech-2.8-turbo", "speech-2.6-hd", "speech-2.6-turbo", "speech-02-hd", "speech-02-turbo", "speech-01-hd", "speech-01-turbo"},
	"minimax-cn":           {"MiniMax-M3", "MiniMax-M2.7", "MiniMax-M2.5", "MiniMax-M2.1", "speech-2.8-hd", "speech-2.8-turbo", "speech-2.6-hd", "speech-2.6-turbo", "speech-02-hd", "speech-02-turbo", "speech-01-hd", "speech-01-turbo"},
	"minimax-code":         {"MiniMax-M3.1-Flash-Preview", "MiniMax-M3", "MiniMax-M2.7", "MiniMax-M2.7-highspeed"},
	"minimax-code-global":  {"MiniMax-M3.1-Flash-Preview", "MiniMax-M3", "MiniMax-M2.7", "MiniMax-M2.7-highspeed"},
	"mistral":              {"mistral-large-latest", "codestral-latest", "mistral-medium-latest", "mistral-embed"},
	"muse":                 {"muse-spark-1.3", "muse-spark-1.2", "muse-spark-1.1", "muse-spark-1.3-contributor", "muse-spark-1.2-contributor"},
	"yiyan-web":            {"ernie-4.0", "ernie-3.5", "muse-spark", "auto"},
	"musat-web":            {"muse-chat", "muse-image", "muse-video"},
	"meta-web":             {"muse-spark", "muse-spark-thinking", "muse-spark-contemplating"},
	"mmf":                  {"mimo-auto"},
	"morph":                {"morph-v3-large", "morph-v3-fast", "morph-qwen35-397b", "morph-minimax27-230b", "morph-qwen36-27b", "morph-dsv4flash"},
	"nan":                  {"deepseek-v4-flash", "mimo-v2.5", "mimo-v2.6-flash", "qwen3.8-flash", "qwen3.6", "glm5.3", "glm5.3-flash", "gemma4"},
	"nanobanana":           {"nanobanana-flash", "nanobanana-pro"},
	"nb":                   {"nanobanana-flash", "nanobanana-pro"},
	"nebius":               {"meta-llama/Llama-3.3-70B-Instruct", "Qwen/Qwen3-Embedding-8B"},
	"nous":                 {"upstage/solar-mini4:free", "stepfun/step-3.7-flash:free", "tencent/hy4-flash:free", "upstage/solar-mini-4-5"},
	"nvidia":               {"minimaxai/minimax-m2.7", "minimaxai/minimax-m3", "z-ai/glm-5.2", "deepseek-ai/deepseek-v4-pro", "deepseek-ai/deepseek-v4-flash", "moonshotai/kimi-k2.6", "nvidia/nemotron-3-ultra-550b-a55b", "nvidia/nv-embedqa-e5-v5", "nvidia/parakeet-ctc-1.1b-asr", "fastpitch", "tacotron2"},
	"oc":                   {"muse-spark-1.2-contributor-free", "muse-spark-1.3-contributor-free", "jev-1.13-free", "union-alpha"},
	"ocs":                  {"big-pickle", "space-bunny-free", "muse-spark-1.3-contributor-free", "nemotron-3-ultra-free", "mimo-v2.6-flash-free", "deepseek-v4.1-flash-free"},
	"ocg":                  {"deepseek-flash", "glm-5.3-flash", "glm-5.3", "glm-5.2", "glm-5.1", "glm-5", "kimi-k2.7-code", "kimi-k2.6", "kimi-k2.5", "kimi-k3", "kimi-k3.1-pro", "deepseek-v4-pro", "deepseek-v4-flash", "deepseek-v4-flash-vision-exp", "deepseek-v4.1-flash", "longcat-2.0", "mimo-v2.6-flash", "mimo-v2.6-pro", "mimo-v2.5", "mimo-v2.5-pro", "mimo-v2-pro", "mimo-v2-omni", "minimax-m3", "minimax-m2.7", "minimax-m2.5", "space-bunny-free", "qwen3.8-max", "qwen3.8-flash", "qwen3.7-max", "qwen3.7-plus", "qwen3.6-plus", "qwen3.5-plus", "hy4-preview", "hy3", "hy3-preview", "omen-alpha", "grok-4.7", "grok-4.6", "grok-4.5", "gpt-5.6-luna", "gpt-6-luna", "muse-spark-1.2-contributor", "muse-spark-1.3-contributor", "claude-haiku-5-5", "gemini-4-argon-contributor", "longcat-2.5-preview-free", "step-5-preview", "beam-free"},
	"ocz":                  {"claude-fable-5", "claude-fable-5-1", "claude-opus-5", "claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6", "claude-opus-4-5", "claude-sonnet-5", "claude-sonnet-4-6", "claude-sonnet-4-5", "claude-sonnet-4", "claude-haiku-4-5", "gemini-3.6-flash", "gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.5-flash-lite", "gemini-3.5-flash", "gemini-3.1-pro", "gemini-3-flash", "gpt-6-astra", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.5", "gpt-5.5-pro", "gpt-5.4", "gpt-5.4-pro", "gpt-5.4-mini", "gpt-5.4-nano", "gpt-5.3-codex-spark", "gpt-5.3-codex", "gpt-5.2", "gpt-5.2-codex", "gpt-5.1", "gpt-5.1-codex-max", "gpt-5.1-codex", "gpt-5.1-codex-mini", "gpt-5", "gpt-5-codex", "gpt-5-nano", "grok-build-0.1", "grok-4.6", "grok-4.5", "muse-spark-1.3", "muse-spark-1.2", "qwen3.6-plus", "qwen3.5-plus", "deepseek-v4-pro", "deepseek-v4-flash", "deepseek-v4-flash-vision-exp", "glm-5.3-flash", "glm-5.3", "glm-5.2", "glm-5.1", "glm-5", "minimax-m3", "minimax-m2.7", "minimax-m2.5", "kimi-k3", "kimi-k2.7-code", "kimi-k2.6", "kimi-k2.5", "big-pickle", "deepseek-v4-flash-free", "mimo-v2.6-flash-free", "mimo-v2.5-free", "ling-3.0-flash-fin-free", "nemotron-3-ultra-free", "nemotron-3.5-lightning-free", "muse-spark-1.3-contributor-free", "muse-spark-1.2-contributor-free", "jev-1.13", "jev-1.13-free"},
	"ollama":               {"gpt-oss:120b", "kimi-k2.5", "glm-5", "minimax-m2.5", "glm-4.7-flash", "qwen3.5", "minimax-m3", "deepseek-v4.1-flash:cloud", "clef", "clef-flash", "clef:cloud"},
	"openai":               {"gpt-5.5", "gpt-5.4", "gpt-5.4-mini", "gpt-5.4-nano", "gpt-5.2", "gpt-5.1", "gpt-5", "gpt-5-mini", "gpt-5-nano", "gpt-4o", "gpt-4o-mini", "gpt-4-turbo", "gpt-4.1", "gpt-4.1-mini", "gpt-4.1-nano", "o3", "o3-mini", "o3-pro", "o4-mini", "o1", "o1-mini", "text-embedding-3-large", "text-embedding-3-small", "text-embedding-ada-002", "tts-1", "tts-1-hd", "gpt-4o-mini-tts", "whisper-1", "gpt-4o-transcribe", "gpt-4o-mini-transcribe", "gpt-image-2.5", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst", "gpt-image-1", "dall-e-3", "dall-e-2"},
	"opencode":             {"muse-spark-1.2-contributor-free", "muse-spark-1.3-contributor-free", "muse-ember-1.1-free", "jev-1.13-free", "union-alpha"},
	"opencode-server":      {"big-pickle", "space-bunny-free", "muse-spark-1.3-contributor-free", "nemotron-3-ultra-free", "mimo-v2.6-flash-free", "deepseek-v4.1-flash-free"},
	"opencode-go":          {"deepseek-flash", "glm-5.3-flash", "glm-5.3", "glm-5.2", "glm-5.1", "glm-5", "kimi-k2.7-code", "kimi-k2.6", "kimi-k2.5", "kimi-k3", "kimi-k3.1-pro", "deepseek-v4-pro", "deepseek-v4-flash", "deepseek-v4-flash-vision-exp", "deepseek-v4.1-flash", "longcat-2.0", "mimo-v2.6-flash", "mimo-v2.6-pro", "mimo-v2.5", "mimo-v2.5-pro", "mimo-v2-pro", "mimo-v2-omni", "minimax-m3", "minimax-m2.7", "minimax-m2.5", "space-bunny-free", "qwen3.8-max", "qwen3.8-flash", "qwen3.7-max", "qwen3.7-plus", "qwen3.6-plus", "qwen3.5-plus", "hy4-preview", "hy3", "hy3-preview", "omen-alpha", "grok-4.7", "grok-4.6", "grok-4.5", "gpt-5.6-luna", "gpt-6-luna", "muse-spark-1.2-contributor", "muse-spark-1.3-contributor", "claude-haiku-5-5", "gemini-4-argon-contributor", "longcat-2.5-preview-free", "step-5-preview", "beam-free"},
	"opencode-zen":         {"claude-fable-5", "claude-fable-5-1", "claude-opus-5", "claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6", "claude-opus-4-5", "claude-sonnet-5", "claude-sonnet-4-6", "claude-sonnet-4-5", "claude-sonnet-4", "claude-haiku-4-5", "gemini-3.6-flash", "gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.5-flash-lite", "gemini-3.5-flash", "gemini-3.1-pro", "gemini-3-flash", "gpt-6-astra", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.5", "gpt-5.5-pro", "gpt-5.4", "gpt-5.4-pro", "gpt-5.4-mini", "gpt-5.4-nano", "gpt-5.3-codex-spark", "gpt-5.3-codex", "gpt-5.2", "gpt-5.2-codex", "gpt-5.1", "gpt-5.1-codex-max", "gpt-5.1-codex", "gpt-5.1-codex-mini", "gpt-5", "gpt-5-codex", "gpt-5-nano", "grok-build-0.1", "grok-4.6", "grok-4.5", "muse-spark-1.3", "muse-spark-1.2", "qwen3.6-plus", "qwen3.5-plus", "deepseek-v4-pro", "deepseek-v4-flash", "deepseek-v4-flash-vision-exp", "glm-5.3-flash", "glm-5.3", "glm-5.2", "glm-5.1", "glm-5", "minimax-m3", "minimax-m2.7", "minimax-m2.5", "kimi-k3", "kimi-k2.7-code", "kimi-k2.6", "kimi-k2.5", "big-pickle", "deepseek-v4-flash-free", "mimo-v2.6-flash-free", "mimo-v2.5-free", "ling-3.0-flash-fin-free", "nemotron-3-ultra-free", "nemotron-3.5-lightning-free", "muse-spark-1.3-contributor-free", "muse-spark-1.2-contributor-free", "jev-1.13", "jev-1.13-free"},
	"cnl":                  {"claude-opus-5", "claude-opus-4-8", "claude-fable-5", "claude-sonnet-5", "claude-sonnet-4-6", "claude-haiku-4-5", "gpt-5.5", "gpt-5.5-pro", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "deepseek/deepseek-v4-pro", "z-ai/glm-5.2", "tencent/hy3", "moonshotai/kimi-k3", "moonshotai/kimi-k2.7-code", "qwen/qwen3.7-plus", "qwen/qwen3.7-max", "minimax/minimax-m3", "stepfun/step-3.7-flash", "google/gemini-3.7-flash", "google/gemini-3.1-pro-preview", "google/gemini-3.1-flash-lite", "x-ai/grok-4.3", "deepseek/deepseek-v4-flash", "xiaomi/mimo-v2.5", "xiaomi/mimo-v2.5-pro"},
	"conol-web":            {"claude-opus-5", "claude-opus-4-8", "claude-fable-5", "claude-sonnet-5", "claude-sonnet-4-6", "claude-haiku-4-5", "gpt-5.5", "gpt-5.5-pro", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "deepseek/deepseek-v4-pro", "z-ai/glm-5.2", "tencent/hy3", "moonshotai/kimi-k3", "moonshotai/kimi-k2.7-code", "qwen/qwen3.7-plus", "qwen/qwen3.7-max", "minimax/minimax-m3", "stepfun/step-3.7-flash", "google/gemini-3.7-flash", "google/gemini-3.1-pro-preview", "google/gemini-3.1-flash-lite", "x-ai/grok-4.3", "deepseek/deepseek-v4-flash", "xiaomi/mimo-v2.5", "xiaomi/mimo-v2.5-pro"},
	"adp-web":              {"adapta-one", "adapta-gpt", "adapta-claude", "adapta-gemini", "adapta-grok", "adapta-deepseek", "adapta-llama"},
	"adapta-web":           {"adapta-one", "adapta-gpt", "adapta-claude", "adapta-gemini", "adapta-grok", "adapta-deepseek", "adapta-llama"},
	"stx":                  {"claude-fable-5-1", "claude-haiku-4-5-20251001", "claude-opus-5", "claude-fable-5", "claude-opus-4-6", "claude-opus-4-7", "gpt-5.4-mini", "gpt-5.5", "gpt-5.6-sol", "gpt-5.6-luna", "gpt-5.6-terra", "gpt-oss-120b", "gemini-3.7-flash", "gemini-3.8-flash", "kimi-k2.6", "kimi-k2.7-code", "deepseek-v4-pro", "deepseek-v4-flash", "mimo-v2.5-pro", "mimo-v2.5", "minimax-m3", "qwen3.8-max", "qwen3.7-plus", "qwen3.6-plus", "glm-5.2", "glm-5.3", "glm-5.3-flash", "grok-4.6", "grok-4.7", "perplexity-sonar-reasoning-pro", "perplexity-sonar-pro", "perplexity-sonar", "command-a"},
	"syntx":                {"claude-fable-5-1", "claude-haiku-4-5-20251001", "claude-opus-5", "claude-fable-5", "claude-opus-4-6", "claude-opus-4-7", "gpt-5.4-mini", "gpt-5.5", "gpt-5.6-sol", "gpt-5.6-luna", "gpt-5.6-terra", "gpt-oss-120b", "gemini-3.7-flash", "gemini-3.8-flash", "kimi-k2.6", "kimi-k2.7-code", "deepseek-v4-pro", "deepseek-v4-flash", "mimo-v2.5-pro", "mimo-v2.5", "minimax-m3", "qwen3.8-max", "qwen3.7-plus", "qwen3.6-plus", "glm-5.2", "glm-5.3", "glm-5.3-flash", "grok-4.6", "grok-4.7", "perplexity-sonar-reasoning-pro", "perplexity-sonar-pro", "perplexity-sonar", "command-a"},
	"cpl":                  {"gpt-6.1-sol", "gpt-6-luna", "gemini-3.8-flash-l", "gemini-3.8-flash", "gemini-3.1-pro", "claude-opus-5-5", "claude-haiku-5-5", "claude-sonnet-5-5", "claude-fable-5-1", "kimi-k2.6", "deepseek-v4-pro", "deepseek-v4-flash", "grok-4.6", "mistral-large-3", "kimi-k3", "deepseek-r1", "llama-4-maverick", "llama-4-scout", "command-a", "command-r-plus", "minimax-m3", "qwen3.8-max", "qwen3.7-plus", "qwen3.6-flash", "nova-2-lite-v1", "mimo-v2.6-pro", "hy3", "grok-4.7", "glm-5.3", "glm-5.3-flash", "perplexity-sonar-reasoning-pro", "perplexity-sonar-pro", "perplexity-sonar"},
	"chatplayground":       {"gpt-6.1-sol", "gpt-6-luna", "gemini-3.8-flash-l", "gemini-3.8-flash", "gemini-3.1-pro", "claude-opus-5-5", "claude-haiku-5-5", "claude-sonnet-5-5", "claude-fable-5-1", "kimi-k2.6", "deepseek-v4-pro", "deepseek-v4-flash", "grok-4.6", "mistral-large-3", "kimi-k3", "deepseek-r1", "llama-4-maverick", "llama-4-scout", "command-a", "command-r-plus", "minimax-m3", "qwen3.8-max", "qwen3.7-plus", "qwen3.6-flash", "nova-2-lite-v1", "mimo-v2.6-pro", "hy3", "grok-4.7", "glm-5.3", "glm-5.3-flash", "perplexity-sonar-reasoning-pro", "perplexity-sonar-pro", "perplexity-sonar"},
	"ntw":                  {"notrack-c"},
	"uncloseai":            {"turboderp/Qwen3.8-27B-exl3"},
	"unc":                  {"turboderp/Qwen3.8-27B-exl3"},
	"friendliai":           {"meta-llama-3.1-70b-instruct", "meta-llama-3.1-8b-instruct"},
	"friendli":             {"meta-llama-3.1-70b-instruct", "meta-llama-3.1-8b-instruct"},
	"databricks":           {"databricks-gpt-5", "databricks-meta-llama-3-3-70b-instruct", "databricks-claude-sonnet-4", "databricks-gemini-2-5-pro"},
	"snowflake":            {"llama3.1-70b", "llama3.3-70b", "deepseek-r1", "claude-3-5-sonnet"},
	"charm-hyper":          {"hyper/auto"},
	"token-kiosk":          {"claude-3-5-sonnet", "deepseek-v3", "deepseek-r1", "kimi-k1.5", "minimax-m6"},
	"tk":                   {"claude-3-5-sonnet", "deepseek-v3", "deepseek-r1", "kimi-k1.5", "minimax-m6"},
	"gitlawb-gmi":          {"XiaomiMiMo/MiMo-V2.5-Pro", "XiaomiMiMo/MiMo-V2.5", "openai/gpt-5.5", "openai/gpt-5.4-pro", "openai/gpt-5.4", "openai/gpt-5.4-mini", "openai/gpt-5.4-nano", "openai/gpt-5.3-codex", "openai/gpt-5.2-codex", "openai/gpt-5.2", "openai/gpt-5.1", "openai/gpt-5", "openai/gpt-4o", "openai/gpt-4o-mini", "anthropic/claude-opus-4.7", "anthropic/claude-opus-4.6", "anthropic/claude-opus-4.5", "anthropic/claude-opus-4.1", "anthropic/claude-sonnet-4.6", "anthropic/claude-sonnet-4.5", "anthropic/claude-sonnet-4", "anthropic/claude-haiku-4.5", "deepseek-ai/DeepSeek-V4-Pro", "deepseek-ai/DeepSeek-V4-Flash", "deepseek-ai/DeepSeek-R1-0528", "deepseek-ai/DeepSeek-V3.2", "google/gemini-3.1-pro-preview", "google/gemini-3.1-flash-lite-preview", "google/gemini-3-flash-preview", "zai-org/GLM-5.1-FP8", "zai-org/GLM-5-FP8", "moonshotai/Kimi-K2.6", "moonshotai/Kimi-K2.5", "MiniMaxAI/MiniMax-M2.7", "MiniMaxAI/MiniMax-M2.5", "Qwen/Qwen3.6-Max-Preview", "Qwen/Qwen3.6-Plus", "Qwen/Qwen3.5-397B-A17B", "Qwen/Qwen3-Coder-480B-A35B-Instruct-FP8", "nvidia/NVIDIA-Nemotron-3-Nano-Omni"},
	"glb-gmi":              {"XiaomiMiMo/MiMo-V2.5-Pro", "XiaomiMiMo/MiMo-V2.5", "openai/gpt-5.5", "openai/gpt-5.4-pro", "openai/gpt-5.4", "openai/gpt-5.4-mini", "openai/gpt-5.4-nano", "openai/gpt-5.3-codex", "openai/gpt-5.2-codex", "openai/gpt-5.2", "openai/gpt-5.1", "openai/gpt-5", "openai/gpt-4o", "openai/gpt-4o-mini", "anthropic/claude-opus-4.7", "anthropic/claude-opus-4.6", "anthropic/claude-opus-4.5", "anthropic/claude-opus-4.1", "anthropic/claude-sonnet-4.6", "anthropic/claude-sonnet-4.5", "anthropic/claude-sonnet-4", "anthropic/claude-haiku-4.5", "deepseek-ai/DeepSeek-V4-Pro", "deepseek-ai/DeepSeek-V4-Flash", "deepseek-ai/DeepSeek-R1-0528", "deepseek-ai/DeepSeek-V3.2", "google/gemini-3.1-pro-preview", "google/gemini-3.1-flash-lite-preview", "google/gemini-3-flash-preview", "zai-org/GLM-5.1-FP8", "zai-org/GLM-5-FP8", "moonshotai/Kimi-K2.6", "moonshotai/Kimi-K2.5", "MiniMaxAI/MiniMax-M2.7", "MiniMaxAI/MiniMax-M2.5", "Qwen/Qwen3.6-Max-Preview", "Qwen/Qwen3.6-Plus", "Qwen/Qwen3.5-397B-A17B", "Qwen/Qwen3-Coder-480B-A35B-Instruct-FP8", "nvidia/NVIDIA-Nemotron-3-Nano-Omni"},
	"cheaperinference":     {"aion-labs.aion-2-0", "claude-fable-5", "claude-haiku-4.5", "claude-opus-4-7-fast", "claude-opus-4-8-fast", "claude-opus-4.5", "claude-opus-4.6", "claude-opus-4.7", "claude-opus-4.8", "claude-opus-5", "claude-opus-5-fast", "claude-sonnet-4.5", "claude-sonnet-4.6", "claude-sonnet-5", "deepseek-v4-flash", "deepseek-v4-pro", "gemini-2.5-flash", "gemini-3.7-flash", "gemini-3-flash-preview", "gemini-3.1-flash-lite", "gemini-3.1-pro", "gemini-3.1-pro-preview", "glm-4.5", "glm-4.5-air", "glm-4.6", "glm-4.7", "glm-5", "glm-5.1", "glm-5.2", "google/gemini-3.5-flash-lite", "gpt-5.4", "gpt-5.4-mini", "gpt-5.5", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "grok-4.5", "kimi-k3", "minimax-m2.7"},
	"cinf":                 {"aion-labs.aion-2-0", "claude-fable-5", "claude-haiku-4.5", "claude-opus-4-7-fast", "claude-opus-4-8-fast", "claude-opus-4.5", "claude-opus-4.6", "claude-opus-4.7", "claude-opus-4.8", "claude-opus-5", "claude-opus-5-fast", "claude-sonnet-4.5", "claude-sonnet-4.6", "claude-sonnet-5", "deepseek-v4-flash", "deepseek-v4-pro", "gemini-2.5-flash", "gemini-3.7-flash", "gemini-3-flash-preview", "gemini-3.1-flash-lite", "gemini-3.1-pro", "gemini-3.1-pro-preview", "glm-4.5", "glm-4.5-air", "glm-4.6", "glm-4.7", "glm-5", "glm-5.1", "glm-5.2", "google/gemini-3.5-flash-lite", "gpt-5.4", "gpt-5.4-mini", "gpt-5.5", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "grok-4.5", "kimi-k3", "minimax-m2.7"},
	"notrack-web":          {"notrack-c"},
	"keenable":             {},
	"1min":                 {"gpt-4o-mini"},
	"oneminai":             {"gpt-4o-mini"},
	"tasw":                 {"hy3-g", "hunyuan-default", "hunyuan-3d"},
	"tencent-aistudio-web": {"hy3-g", "hunyuan-default", "hunyuan-3d"},
	"huggingchat":          {"baidu/ERNIE-4.5-VL-424B-A47B-Base-PT", "CohereLabs/c4ai-command-r7b-12-2024", "CohereLabs/command-a-reasoning-08-2025", "CohereLabs/command-a-vision-07-2025", "deepseek-ai/DeepSeek-V4-Pro", "deepseek-ai/DeepSeek-V4-Flash", "google/gemma-4-31B-it", "google/gemma-4-26B-A4B-it", "inclusionAI/Ling-2.6-1T", "meta-llama/Llama-4-Scout-17B-16E-Instruct", "meta-llama/Llama-4-Maverick-17B-128E-Instruct-FP8", "MiniMaxAI/MiniMax-M3", "moonshotai/Kimi-K2.7-Code", "moonshotai/Kimi-K2.6", "nvidia/NVIDIA-Nemotron-3-Ultra-550B-A55B-NVFP4", "openai/gpt-oss-120b", "openai/gpt-oss-20b", "Qwen/Qwen3.5-122B-A10B", "Qwen/Qwen3.5-397B-A17B", "Qwen/Qwen3.6-27B", "Qwen/Qwen3.6-35B-A3B", "stepfun-ai/Step-3.7-Flash", "XiaomiMiMo/MiMo-V2.5-Pro", "zai-org/GLM-5.2"},
	"hp":                   {"gen2", "gen2-image"},
	"haiper":               {"gen2", "gen2-image"},
	"udio":                 {"udio-default"},
	"gigachat":             {"GigaChat-2-Max", "GigaChat-2-Pro", "GigaChat-2-Lite"},
	"clova":                {"HCX-007", "HCX-005", "HCX-DASH-002"},
	"clova-studio":         {"HCX-007", "HCX-005", "HCX-DASH-002"},
	"cerebrium":            {"meta-llama/Meta-Llama-3.1-8B-Instruct"},
	"nlpc":                 {"chatdolphin", "dolphin", "finetuned-llama-3-70b", "llama-3-1-405b", "llama-3-8b-instruct"},
	"nlpcloud":             {"chatdolphin", "dolphin", "finetuned-llama-3-70b", "llama-3-1-405b", "llama-3-8b-instruct"},
	"poe":                  {"gpt-5.2", "claude-opus-4.8", "gemini-3.0-pro"},
	"openrouter":           {"openai/text-embedding-3-large", "openai/text-embedding-3-small", "openai/text-embedding-ada-002", "qwen/qwen3-embedding-8b", "perplexity/pplx-embed-v1-4b", "perplexity/pplx-embed-v1-0.6b", "nvidia/llama-nemotron-embed-vl-1b-v2:free", "openai/gpt-4o-mini-tts", "openai/tts-1-hd", "openai/tts-1", "openai/dall-e-3", "openai/gpt-image-1", "google/imagen-3.0-generate-002", "black-forest-labs/FLUX.1-schnell", "google/veo-3.1", "openai/sora-2-pro", "bytedance/seedance-2.0", "typesafe/jev-1.13"},
	"oad":                  {"glm-4.7", "deepseek/deepseek-chat", "qwen/qwen-2.5-72b-instruct", "meta-llama/llama-3.3-70b-instruct"},
	"openadapter":          {"glm-4.7", "deepseek/deepseek-chat", "qwen/qwen-2.5-72b-instruct", "meta-llama/llama-3.3-70b-instruct"},
	"pa":                   {"perplexity/sonar", "openai/gpt-5.5", "openai/gpt-5.4", "openai/gpt-5.4-mini", "anthropic/claude-sonnet-4-6", "anthropic/claude-opus-4-8", "google/gemini-3.1-pro-preview", "xai/grok-4.20-reasoning", "perplexity/glm-5.2", "perplexity/kimi-k2.7-code", "nvidia/nemotron-3-super-120b-a12b"},
	"perplexity":           {"sonar-pro", "sonar"},
	"perplexity-agent":     {"perplexity/sonar", "openai/gpt-5.5", "openai/gpt-5.4", "openai/gpt-5.4-mini", "anthropic/claude-sonnet-4-6", "anthropic/claude-opus-4-8", "google/gemini-3.1-pro-preview", "xai/grok-4.20-reasoning", "perplexity/glm-5.2", "perplexity/kimi-k2.7-code", "nvidia/nemotron-3-super-120b-a12b"},
	"perplexity-web":       {"pplx-auto", "pplx-sonar", "pplx-gpt", "pplx-gemini", "pplx-sonnet", "pplx-opus", "pplx-nemotron"},
	"poolside":             {"poolside/laguna-s-2.1", "poolside/laguna-xs-2.1"},
	"pplx":                 {"sonar-pro", "sonar"},
	"ps":                   {"poolside/laguna-s-2.1", "poolside/laguna-xs-2.1"},
	"pw":                   {"pplx-auto", "pplx-sonar", "pplx-gpt", "pplx-gemini", "pplx-sonnet", "pplx-opus", "pplx-nemotron"},
	"qd":                   {"ultimate", "auto", "performance", "efficient", "lite", "qmodel_38max", "qmodel_latest", "qmodel", "qfmodel", "kmodel_latest", "kmodel", "gmodel", "gfmodel", "dmodel", "dfmodel", "mmodel"},
	"qdcn":                 {"ultimate", "auto", "performance", "efficient", "lite", "qmodel_38max", "qmodel_latest", "qmodel", "qfmodel", "kmodel_latest", "kmodel", "gmodel", "gfmodel", "dmodel", "dfmodel", "mmodel"},
	"qianfan":              {"deepseek-v4-pro", "deepseek-v4-flash", "glm-5.2", "glm-5.1", "kimi-k2.6", "qwen3.5-397b-a17b", "qwen3.5-27b"},
	// smodel (Sonus) / cmodel (Cantus): the frontier reasoning pair is absent
	// from many per-account catalogs, so the executor falls back to a static
	// model_config; they stay listed so the picker still offers them.
	"qoder":                {"ultimate", "auto", "performance", "efficient", "lite", "qmodel_38max", "qmodel_latest", "qmodel", "qfmodel", "kmodel_latest", "kmodel", "gmodel", "gfmodel", "dmodel", "dfmodel", "mmodel", "smodel", "cmodel"},
	"qoder-cn":             {"ultimate", "auto", "performance", "efficient", "lite", "qmodel_38max", "qmodel_latest", "qmodel", "qfmodel", "kmodel_latest", "kmodel", "gmodel", "gfmodel", "dmodel", "dfmodel", "mmodel", "smodel", "cmodel"},
	"qoder-team":           {"ultimate", "auto", "performance", "efficient", "lite", "qmodel_38max", "qmodel_latest", "qmodel", "qfmodel", "kmodel_latest", "kmodel", "gmodel", "gfmodel", "dmodel", "dfmodel", "mmodel", "smodel", "cmodel"},
	"recraft":              {"recraftv3", "recraftv2"},
	"runway":               {"gen4_image", "gen4_image_turbo", "gen4_turbo", "gen3a_turbo"},
	"runwayml":             {"gen4_image", "gen4_image_turbo", "gen4_turbo", "gen3a_turbo"},
	"samba":                {"MiniMax-M2.7"},
	"sambanova":            {"MiniMax-M2.7"},
	"sdwebui":              {"stable-diffusion-v1-5", "sdxl-base-1.0"},
	"selfhosted-embedding": {"embedding"},
	"selfhosted-stt":       {"whisper-1"},
	"selfhosted-tts":       {"kokoro"},
	"sensenova":            {"sensenova-6.8-flash-lite", "sensenova-u1.5-lite", "sensenova-u1.5-fast", "deepseek-v4-flash", "deepseek-flash", "glm-5.2", "kimi-k3"},
	"siliconflow":          {"deepseek-ai/DeepSeek-V4-Pro", "deepseek-ai/DeepSeek-V4-Flash", "deepseek-ai/DeepSeek-V3.2", "deepseek-ai/DeepSeek-V3.2-Exp", "deepseek-ai/DeepSeek-V3.1", "deepseek-ai/DeepSeek-V3.1-Terminus", "deepseek-ai/DeepSeek-R1", "Qwen/Qwen3.5-397B-A17B", "Qwen/Qwen3.5-122B-A10B", "zai-org/GLM-5.1", "zai-org/GLM-5", "moonshotai/Kimi-K2.6", "moonshotai/Kimi-K2.5", "openai/gpt-oss-120b", "MiniMaxAI/MiniMax-M2.5", "inclusionAI/Ling-flash-2.0"},
	"stability":            {"stable-image-ultra", "stable-image-core", "sd3.5-large", "sd3.5-large-turbo", "sd3.5-medium"},
	"stability-ai":         {"stable-image-ultra", "stable-image-core", "sd3.5-large", "sd3.5-large-turbo", "sd3.5-medium"},
	"tencent":              {"hunyuan-turbos-latest", "hunyuan-t1-latest"},
	"together":             {"meta-llama/Llama-3.3-70B-Instruct-Turbo", "deepseek-ai/DeepSeek-R1", "Qwen/Qwen3-235B-A22B", "meta-llama/Llama-4-Maverick-17B-128E-Instruct-FP8", "BAAI/bge-large-en-v1.5", "togethercomputer/m2-bert-80M-8k-retrieval"},
	"tokenrouter":          {"anthropic/claude-haiku-4.5", "anthropic/claude-sonnet-4.6", "anthropic/claude-opus-4.8", "anthropic/claude-opus-4.8-fast", "openai/gpt-5.4", "openai/gpt-5.4-mini", "openai/gpt-5.4-pro", "openai/gpt-5.5", "openai/gpt-5.6-sol", "google/gemini-3.5-flash", "google/gemini-3.6-flash", "deepseek/deepseek-v4-flash", "deepseek/deepseek-v4-pro", "qwen/qwen3-coder-next", "qwen/qwen3.7-max", "qwen/qwen3.8-max", "moonshotai/kimi-k2.7-code", "moonshotai/kimi-k3-free", "z-ai/glm-5.3-free", "z-ai/glm-5.2", "z-ai/glm-5-turbo", "x-ai/grok-4.5"},
	"atlara":               {"DeepSeek-V4.1-Flash", "GLM-5.3"},
	"nodecode":             {"nodecode-cyber-v1"},
	"totu-ai":              {"openai/gpt-5", "anthropic/claude-opus-4.8", "google/gemini-3.6-flash"},
	"venice":               {"venice-uncensored-1-2", "zai-org-glm-5", "qwen3-235b-a22b-instruct-2507", "qwen3-coder-480b-a35b-instruct-turbo", "qwen3-vl-235b-a22b", "deepseek-v4-pro", "llama-3.3-70b", "hermes-3-llama-3.1-405b", "mistral-small-3-2-24b-instruct", "text-embedding-3-large", "text-embedding-bge-m3", "text-embedding-qwen3-8b", "venice-sd35", "flux-2-pro", "gpt-image-2"},
	"venice-free":          {"deepseek-v4-1-flash-uncensored", "olafangensan-glm-4.7-flash-heretic", "venice-uncensored-1-2", "qwen3-coder-480b-a35b-instruct-turbo", "nvidia-nemotron-3-nano-30b-a3b", "nvidia-nemotron-3-ultra-550b-a55b"},
	"volcengine-ark":       {"Doubao-Seed-2.0-Code", "Doubao-Seed-2.0-pro", "Doubao-Seed-2.0-lite", "Doubao-Seed-Code", "DeepSeek-V4-Flash", "DeepSeek-V4-Pro", "GLM-5.1", "MiniMax-M2.7", "Kimi-K2.6"},
	"v1m":                  {"rev-latest", "v1m-decision-engine"},
	"voyage":               {"voyage-3-large", "voyage-3.5", "voyage-3.5-lite", "voyage-code-3", "voyage-finance-2", "voyage-law-2", "voyage-multilingual-2"},
	"voyage-ai":            {"voyage-3-large", "voyage-3.5", "voyage-3.5-lite", "voyage-code-3", "voyage-finance-2", "voyage-law-2", "voyage-multilingual-2"},
	"xai":                  {"grok-4.7", "grok-4.6", "grok-4.5", "grok-4", "grok-4-fast-reasoning", "grok-code-fast-1", "grok-3", "grok-2-image-1212", "grok-imagine-video"},
	"xiaomi-mimo":          {"mimo-x-pro-preview", "mimo-x-flash-preview", "mimo-v2.5-pro", "mimo-v2.5", "mimo-v2-omni", "mimo-v2-flash", "mimo-v2.5-tts"},
	"xiaomi-tokenplan":     {"mimo-v2.5-pro", "mimo-v2.5-pro-claude", "mimo-v2.5", "mimo-v2-pro", "mimo-v2-omni", "mimo-v2-tts", "mimo-v2.5-tts", "mimo-v2.5-tts-voiceclone", "mimo-v2.5-tts-voicedesign"},
	"xmtp":                 {"mimo-v2.5-pro", "mimo-v2.5-pro-claude", "mimo-v2.5", "mimo-v2-pro", "mimo-v2-omni", "mimo-v2-tts", "mimo-v2.5-tts", "mimo-v2.5-tts-voiceclone", "mimo-v2.5-tts-voicedesign"},
	"zcode":                {"glm-5.3", "glm-5.3-flash"},
	"atmorouter":           {"cc/claude-sonnet-4-6", "cc/claude-opus-4-7", "cx/gpt-5.6-sol", "cb/gemini-3.1-pro", "cbcn/glm-5.3", "ali/kimi-k2.7-code", "ali/qwen3.8-max", "ali/deepseek-v4.1-flash"},
	"runcrate":             {"deepseek-ai/DeepSeek-V4.1-Flash", "deepseek-ai/DeepSeek-V4.1-Flash-1017", "zai-org/GLM-5.3", "zai-org/GLM-5.3-Flash", "Qwen/Qwen3.8-Flash", "openai/gpt-oss-120b"},

	"opendesign": {"claude-haiku-5.5", "deepseek-v4-flash", "deepseek-v4-flash-vision-exp", "deepseek-v4-pro", "deepseek-v4.1-flash", "deepseek-v4.1-flash-eco", "glm-5.3-flash", "glm-5.3-flashx", "gpt-6-luna", "kimi-k2.7-code", "mimo-v2.6-flash", "mimo-v2.6-pro"},
}

// ProviderModelKinds maps provider alias/ID → model id → service kind for the
// models that are not plain chat (image, tts, stt, embedding, video, systemone).
// Upstream carries the same `kind` field on those registry entries and /v1/models
// filters on it (modelKind() in src/app/api/v1/models/route.js); without it here
// media models would leak into the LLM list.
var ProviderModelKinds = map[string]map[string]string{
	"nace": {"drex-max": "systemone", "drex-v2.0": "systemone"},
	"grok-web": {
		"grok-image": "image",
		"grok-video": "video",
	},
	"musat-web": {
		"muse-chat":  "llm",
		"muse-image": "image",
		"muse-video": "video",
	},
	"aai": {
		"best":            "stt",
		"nano":            "stt",
		"universal-2":     "stt",
		"universal-3-pro": "stt",
	},
	"ideogram": {
		"V_3":  "image",
		"V_2A": "image",
	},
	"leonardo": {
		"phoenix": "image",
		"sdxl":    "image",
	},
	"ag": {
		"gemini-3.1-flash-image": "image",
	},
	"antigravity": {
		"gemini-3.1-flash-image": "image",
	},
	"assemblyai": {
		"best":            "stt",
		"nano":            "stt",
		"universal-2":     "stt",
		"universal-3-pro": "stt",
	},
	"bfl": {
		"flux-dev":           "image",
		"flux-kontext-max":   "image",
		"flux-kontext-pro":   "image",
		"flux-pro":           "image",
		"flux-pro-1.1":       "image",
		"flux-pro-1.1-ultra": "image",
	},
	"black-forest-labs": {
		"flux-dev":           "image",
		"flux-kontext-max":   "image",
		"flux-kontext-pro":   "image",
		"flux-pro":           "image",
		"flux-pro-1.1":       "image",
		"flux-pro-1.1-ultra": "image",
	},
	"cf": {
		"@cf/black-forest-labs/flux-1-schnell":          "image",
		"@cf/black-forest-labs/flux-2-dev":              "image",
		"@cf/black-forest-labs/flux-2-klein-4b":         "image",
		"@cf/black-forest-labs/flux-2-klein-9b":         "image",
		"@cf/bytedance/stable-diffusion-xl-lightning":   "image",
		"@cf/cloudflare/clef-flash":                     "systemone",
		"@cf/cloudflare/clef":                           "systemone",
		"@cf/cloudflare/clef-omni":                      "systemone",
		"@cf/cloudflare/clairic":                        "systemone",
		"@cf/leonardo/lucid-origin":                     "image",
		"@cf/leonardo/phoenix-1.0":                      "image",
		"@cf/lykon/dreamshaper-8-lcm":                   "image",
		"@cf/runwayml/stable-diffusion-v1-5-img2img":    "image",
		"@cf/runwayml/stable-diffusion-v1-5-inpainting": "image",
		"@cf/stabilityai/stable-diffusion-xl-base-1.0":  "image",
	},
	"cloudflare-ai": {
		"@cf/black-forest-labs/flux-1-schnell":          "image",
		"@cf/black-forest-labs/flux-2-dev":              "image",
		"@cf/black-forest-labs/flux-2-klein-4b":         "image",
		"@cf/black-forest-labs/flux-2-klein-9b":         "image",
		"@cf/bytedance/stable-diffusion-xl-lightning":   "image",
		"@cf/cloudflare/clef-flash":                     "systemone",
		"@cf/cloudflare/clef":                           "systemone",
		"@cf/cloudflare/clef-omni":                      "systemone",
		"@cf/cloudflare/clairic":                        "systemone",
		"@cf/leonardo/lucid-origin":                     "image",
		"@cf/leonardo/phoenix-1.0":                      "image",
		"@cf/lykon/dreamshaper-8-lcm":                   "image",
		"@cf/runwayml/stable-diffusion-v1-5-img2img":    "image",
		"@cf/runwayml/stable-diffusion-v1-5-inpainting": "image",
		"@cf/stabilityai/stable-diffusion-xl-base-1.0":  "image",
	},
	"codex": {
		"transcribe":             "stt",
		"gpt-5.6-luna-image":     "image",
		"gpt-5.6-sol-image":      "image",
		"gpt-5.6-terra-image":    "image",
		"gpt-image-1.5":          "image",
		"gpt-image-2":            "image",
		"gpt-image-2.5":          "image",
		"gpt-image-2.5-flare":    "image",
		"gpt-image-2.5-sunburst": "image",
	},
	"veoaifree-web": {
		"nano-banana": "image",
		"veo":         "video",
		"seedance":    "video",
	},
	"uc-web": {
		"seedream-v4.5": "image", "seedream-v5": "image",
		"seedream-v5-flash":            "image",
		"nano-banana-pro-ultra":        "image",
		"nano-banana-pro":              "image",
		"nano-banana":                  "image",
		"nano-banana-2":                "image",
		"gpt-image":                    "image",
		"gpt-image-2":                  "image",
		"gpt-image-2.5-flare":          "image",
		"gpt-image-2.5-sunburst":       "image",
		"wan-2.6-image":                "image",
		"wan-2.7-text-to-image":        "image",
		"wan-2.7-text-to-image-pro":    "image",
		"prefect-pony-xl":              "image",
		"1.0":                          "image",
		"1.1":                          "image",
		"2.0":                          "image",
		"flux-2-max":                   "image",
		"SDXL":                         "image",
		"realism":                      "image",
		"realism-2":                    "image",
		"z-image-turbo":                "image",
		"default":                      "video",
		"turbo":                        "video",
		"wan-2.2-uncensored-v2":        "video",
		"wan-2.2-uncensored":           "video",
		"wan-2.6":                      "video",
		"wan-2.6-ultra":                "video",
		"wan-2.7":                      "video",
		"wan-2.7-pro":                  "video",
		"wan-2.7-uncensored":           "video",
		"wan-2.7-uncensored-v2":        "video",
		"wan-3.0":                      "video",
		"wan-3.0-uncensored":           "video",
		"wan-3.0-uncensored-pro":       "video",
		"sora-2":                       "video",
		"sora-2-pro":                   "video",
		"grok-imagine-video":           "video",
		"bytedance-seedance-2.0":       "video",
		"seedance-2.0-fast":            "video",
		"seedance-2.0-uncensored":      "video",
		"seedance-2.0-fast-uncensored": "video",
		"seedance-2.0-mini-uncensored": "video",
		"seedance-2.0-mini-turbo":      "video",
		"seedance-v1.5-pro-uncensored": "video",
		"seedance-2.5-uncensored":      "video",
		"seedance-2.5":                 "video",
		"vidu-q3-uncensored":           "video",
		"av-gen-v2":                    "video",
		"cosmos-predict":               "video",
		"minimax-h3":                   "video",
		"happyhorse-1.0":               "video",
		"wan/v2.2-a14b":                "video",
	},

	"comfyui": {
		"flux-dev": "image",
		"sdxl":     "image",
	},
	"cx": {
		"transcribe":             "stt",
		"gpt-5.6-luna-image":     "image",
		"gpt-5.6-sol-image":      "image",
		"gpt-5.6-terra-image":    "image",
		"gpt-image-1.5":          "image",
		"gpt-image-2":            "image",
		"gpt-image-2.5":          "image",
		"gpt-image-2.5-flare":    "image",
		"gpt-image-2.5-sunburst": "image",
	},
	"deepgram": {
		"nova":          "stt",
		"nova-2":        "stt",
		"nova-3":        "stt",
		"whisper-large": "stt",
	},
	"dg": {
		"nova":          "stt",
		"nova-2":        "stt",
		"nova-3":        "stt",
		"whisper-large": "stt",
	},
	// Only the STT ids appear here: this map covers the non-chat kinds, and the
	// TTS ids are resolved through their own catalogue key upstream.
	"elevenlabs": {
		"scribe_v1": "stt",
		"scribe_v2": "stt",
	},
	"el": {
		"scribe_v1": "stt",
		"scribe_v2": "stt",
	},
	"fal": {
		"fal-ai/flux-pro/v1.1":              "image",
		"fal-ai/flux-pro/v1.1-ultra":        "image",
		"fal-ai/flux/dev":                   "image",
		"fal-ai/flux/schnell":               "image",
		"fal-ai/ideogram/v2":                "image",
		"fal-ai/recraft-v3":                 "image",
		"fal-ai/stable-diffusion-v35-large": "image",
	},
	"fal-ai": {
		"fal-ai/flux-pro/v1.1":              "image",
		"fal-ai/flux-pro/v1.1-ultra":        "image",
		"fal-ai/flux/dev":                   "image",
		"fal-ai/flux/schnell":               "image",
		"fal-ai/ideogram/v2":                "image",
		"fal-ai/recraft-v3":                 "image",
		"fal-ai/stable-diffusion-v35-large": "image",
	},
	"fireworks": {
		"nomic-ai/nomic-embed-text-v1.5": "embedding",
	},
	"gemini": {
		"embedding-001":    "embedding",
		"gemini-2.0-flash": "stt",

		"gemini-2.5-flash-native-audio-preview-09-17": "stt",

		"gemini-2.5-flash":               "stt",
		"gemini-2.5-flash-image":         "image",
		"gemini-2.5-flash-lite":          "stt",
		"gemini-2.5-flash-preview-tts":   "tts",
		"gemini-2.5-pro":                 "stt",
		"gemini-2.5-pro-preview-tts":     "tts",
		"gemini-3-pro-image-preview":     "image",
		"gemini-3.1-flash-image-preview": "image",
		"gemini-3.1-flash-tts-preview":   "tts",
		"gemini-embedding-001":           "embedding",
		"gemini-embedding-2-preview":     "embedding",
		"text-embedding-004":             "embedding",
		"text-embedding-005":             "embedding",
	},
	"gh": {
		"text-embedding-3-small": "embedding",
		"text-embedding-ada-002": "embedding",
	},
	"github": {
		"text-embedding-3-small": "embedding",
		"text-embedding-ada-002": "embedding",
	},
	"groq": {
		"distil-whisper-large-v3-en": "stt",
		"whisper-large-v3":           "stt",
		"whisper-large-v3-turbo":     "stt",
	},
	"hf": {
		"HiDream-ai/HiDream-I1-Fast":                    "image",
		"Qwen/Qwen-Image":                               "image",
		"Qwen/Qwen-Image-2512":                          "image",
		"Qwen/Qwen-Image-Edit":                          "image",
		"Qwen/Qwen-Image-Edit-2509":                     "image",
		"Qwen/Qwen-Image-Edit-2511":                     "image",
		"Tongyi-MAI/Z-Image-Turbo":                      "image",
		"black-forest-labs/FLUX.1-Kontext-dev":          "image",
		"black-forest-labs/FLUX.1-Krea-dev":             "image",
		"black-forest-labs/FLUX.1-dev":                  "image",
		"black-forest-labs/FLUX.1-schnell":              "image",
		"black-forest-labs/FLUX.2-dev":                  "image",
		"black-forest-labs/FLUX.2-klein-4B":             "image",
		"black-forest-labs/FLUX.2-klein-9B":             "image",
		"black-forest-labs/FLUX.2-klein-base-4B":        "image",
		"black-forest-labs/FLUX.2-klein-base-9B":        "image",
		"ideogram-ai/ideogram-4-fp8":                    "image",
		"krea/Krea-2-Turbo":                             "image",
		"openai/whisper-large-v3":                       "stt",
		"openai/whisper-large-v3-turbo":                 "stt",
		"playgroundai/playground-v2.5-1024px-aesthetic": "image",
		"stabilityai/stable-diffusion-3.5-large":        "image",
		"stabilityai/stable-diffusion-3.5-large-turbo":  "image",
		"stabilityai/stable-diffusion-xl-base-1.0":      "image",
		"tencent/HunyuanImage-3.0":                      "image",
	},
	"huggingface": {
		"HiDream-ai/HiDream-I1-Fast":                    "image",
		"Qwen/Qwen-Image":                               "image",
		"Qwen/Qwen-Image-2512":                          "image",
		"Qwen/Qwen-Image-Edit":                          "image",
		"Qwen/Qwen-Image-Edit-2509":                     "image",
		"Qwen/Qwen-Image-Edit-2511":                     "image",
		"Tongyi-MAI/Z-Image-Turbo":                      "image",
		"black-forest-labs/FLUX.1-Kontext-dev":          "image",
		"black-forest-labs/FLUX.1-Krea-dev":             "image",
		"black-forest-labs/FLUX.1-dev":                  "image",
		"black-forest-labs/FLUX.1-schnell":              "image",
		"black-forest-labs/FLUX.2-dev":                  "image",
		"black-forest-labs/FLUX.2-klein-4B":             "image",
		"black-forest-labs/FLUX.2-klein-9B":             "image",
		"black-forest-labs/FLUX.2-klein-base-4B":        "image",
		"black-forest-labs/FLUX.2-klein-base-9B":        "image",
		"ideogram-ai/ideogram-4-fp8":                    "image",
		"krea/Krea-2-Turbo":                             "image",
		"openai/whisper-large-v3":                       "stt",
		"openai/whisper-large-v3-turbo":                 "stt",
		"playgroundai/playground-v2.5-1024px-aesthetic": "image",
		"stabilityai/stable-diffusion-3.5-large":        "image",
		"stabilityai/stable-diffusion-3.5-large-turbo":  "image",
		"stabilityai/stable-diffusion-xl-base-1.0":      "image",
		"tencent/HunyuanImage-3.0":                      "image",
	},
	"mimo": {
		"mimo-v2.5-tts": "tts",
	},
	"minimax": {
		"minimax-image-01": "image",
		"speech-01-hd":     "tts",
		"speech-01-turbo":  "tts",
		"speech-02-hd":     "tts",
		"speech-02-turbo":  "tts",
		"speech-2.6-hd":    "tts",
		"speech-2.6-turbo": "tts",
		"speech-2.8-hd":    "tts",
		"speech-2.8-turbo": "tts",
	},
	"minimax-cn": {
		"speech-01-hd":     "tts",
		"speech-01-turbo":  "tts",
		"speech-02-hd":     "tts",
		"speech-02-turbo":  "tts",
		"speech-2.6-hd":    "tts",
		"speech-2.6-turbo": "tts",
		"speech-2.8-hd":    "tts",
		"speech-2.8-turbo": "tts",
	},
	"mistral": {
		"mistral-embed": "embedding",
	},
	"nanobanana": {
		"nanobanana-flash": "image",
		"nanobanana-pro":   "image",
	},
	"nb": {
		"nanobanana-flash": "image",
		"nanobanana-pro":   "image",
	},
	"nebius": {
		"Qwen/Qwen3-Embedding-8B": "embedding",
	},
	"nvidia": {
		"fastpitch":                    "tts",
		"nvidia/nv-embedqa-e5-v5":      "embedding",
		"nvidia/parakeet-ctc-1.1b-asr": "stt",
		"tacotron2":                    "tts",
	},
	"oc": {
		"jev-1.13-free": "systemone",
	},
	"ocz": {
		"jev-1.13":      "systemone",
		"jev-1.13-free": "systemone",
	},
	"openai": {
		"dall-e-2":               "image",
		"dall-e-3":               "image",
		"gpt-4o-mini-transcribe": "stt",
		"gpt-4o-mini-tts":        "tts",
		"gpt-4o-transcribe":      "stt",
		"gpt-image-1":            "image",
		"gpt-image-2.5":          "image",
		"gpt-image-2.5-flare":    "image",
		"gpt-image-2.5-sunburst": "image",
		"text-embedding-3-large": "embedding",
		"text-embedding-3-small": "embedding",
		"text-embedding-ada-002": "embedding",
		"tts-1":                  "tts",
		"tts-1-hd":               "tts",
		"whisper-1":              "stt",
	},
	"opencode": {
		"jev-1.13-free": "systemone",
	},
	"opencode-zen": {
		"jev-1.13":      "systemone",
		"jev-1.13-free": "systemone",
	},
	"openrouter": {
		"black-forest-labs/FLUX.1-schnell":          "image",
		"bytedance/seedance-2.0":                    "video",
		"google/imagen-3.0-generate-002":            "image",
		"google/veo-3.1":                            "video",
		"nvidia/llama-nemotron-embed-vl-1b-v2:free": "embedding",
		"openai/dall-e-3":                           "image",
		"openai/gpt-4o-mini-tts":                    "tts",
		"openai/gpt-image-1":                        "image",
		"openai/sora-2-pro":                         "video",
		"openai/text-embedding-3-large":             "embedding",
		"openai/text-embedding-3-small":             "embedding",
		"openai/text-embedding-ada-002":             "embedding",
		"openai/tts-1":                              "tts",
		"openai/tts-1-hd":                           "tts",
		"perplexity/pplx-embed-v1-0.6b":             "embedding",
		"perplexity/pplx-embed-v1-4b":               "embedding",
		"qwen/qwen3-embedding-8b":                   "embedding",
		"typesafe/jev-1.13":                         "systemone",
	},
	"recraft": {
		"recraftv2": "image",
		"recraftv3": "image",
	},
	"runway": {
		"gen3a_turbo":      "video",
		"gen4_image":       "image",
		"gen4_image_turbo": "image",
		"gen4_turbo":       "video",
	},
	"runwayml": {
		"gen3a_turbo":      "video",
		"gen4_image":       "image",
		"gen4_image_turbo": "image",
		"gen4_turbo":       "video",
	},
	"sdwebui": {
		"sdxl-base-1.0":         "image",
		"stable-diffusion-v1-5": "image",
	},
	"selfhosted-embedding": {
		"embedding": "embedding",
	},
	"selfhosted-stt": {
		"whisper-1": "stt",
	},
	"selfhosted-tts": {
		"kokoro": "tts",
	},
	"stability": {
		"sd3.5-large":        "image",
		"sd3.5-large-turbo":  "image",
		"sd3.5-medium":       "image",
		"stable-image-core":  "image",
		"stable-image-ultra": "image",
	},
	"stability-ai": {
		"sd3.5-large":        "image",
		"sd3.5-large-turbo":  "image",
		"sd3.5-medium":       "image",
		"stable-image-core":  "image",
		"stable-image-ultra": "image",
	},
	"together": {
		"BAAI/bge-large-en-v1.5":                    "embedding",
		"togethercomputer/m2-bert-80M-8k-retrieval": "embedding",
	},
	"venice": {
		"flux-2-pro":              "image",
		"gpt-image-2":             "image",
		"text-embedding-3-large":  "embedding",
		"text-embedding-bge-m3":   "embedding",
		"text-embedding-qwen3-8b": "embedding",
		"venice-sd35":             "image",
	},
	"v1m": {
		"rev-latest":          "systemone",
		"v1m-decision-engine": "systemone",
	},
	"voyage": {
		"voyage-3-large":        "embedding",
		"voyage-3.5":            "embedding",
		"voyage-3.5-lite":       "embedding",
		"voyage-code-3":         "embedding",
		"voyage-finance-2":      "embedding",
		"voyage-law-2":          "embedding",
		"voyage-multilingual-2": "embedding",
	},
	"voyage-ai": {
		"voyage-3-large":        "embedding",
		"voyage-3.5":            "embedding",
		"voyage-3.5-lite":       "embedding",
		"voyage-code-3":         "embedding",
		"voyage-finance-2":      "embedding",
		"voyage-law-2":          "embedding",
		"voyage-multilingual-2": "embedding",
	},
	"vx": {
		"veo-2.0-generate-001":          "video",
		"veo-3.0-generate-001":          "video",
		"veo-3.1-fast-generate-preview": "video",
		"veo-3.1-generate-preview":      "video",
	},
	"xai": {
		"grok-2-image-1212":  "image",
		"grok-imagine-video": "video",
	},
	"xiaomi-mimo": {
		"mimo-v2.5-tts": "tts",
	},
	"hcnsec": {
		"Qwen3-Embedding-8B": "embedding",
		"stepaudio-2.5-asr":  "stt",
		"stepaudio-2.5-tts":  "tts",
	},
	"hc": {
		"Qwen3-Embedding-8B": "embedding",
		"stepaudio-2.5-asr":  "stt",
		"stepaudio-2.5-tts":  "tts",
	},
}

// GetProviderModelKind returns the declared service kind for a model ("image",
// "tts", ...) or "" when the model is a plain LLM entry. Unknown providers or
// models return "" so callers can fall back to the id heuristic upstream also
// uses for dynamic catalogs.
func GetProviderModelKind(aliasOrID, modelID string) string {
	if byModel, ok := ProviderModelKinds[aliasOrID]; ok {
		if kind, ok := byModel[modelID]; ok {
			return kind
		}
	}
	if canon, ok := ProviderAliasMap[aliasOrID]; ok {
		if byModel, ok := ProviderModelKinds[canon]; ok {
			if kind, ok := byModel[modelID]; ok {
				return kind
			}
		}
	}
	return ""
}

// IsFreeTierModel reports whether a registry model id is a free-tier entry.
// Upstream marks free models with a trailing ":free", "/free" or "-free"
// (open-sse/providers/registry model arrays), e.g. "deepseek-v4.1-flash:free".
func IsFreeTierModel(modelID string) bool {
	return strings.HasSuffix(modelID, ":free") ||
		strings.HasSuffix(modelID, "/free") ||
		strings.HasSuffix(modelID, "-free")
}

// GetProviderModels returns the list of models for a provider or alias.
func GetProviderModels(aliasOrID string) []string {
	if isCommandCodeGoatProvider(aliasOrID) {
		return CommandcodeGoatModels()
	}
	if models, ok := ProviderModels[aliasOrID]; ok {
		return models
	}
	if canon, ok := ProviderAliasMap[aliasOrID]; ok {
		if models, ok := ProviderModels[canon]; ok {
			return models
		}
	}
	return nil
}

// providerModelSet caches a provider's model id set for O(1) membership
// checks. Static ProviderModels slices are assigned once at package init and
// never mutated afterwards, so their cached set stays valid for the process
// lifetime; the cache is lazily built on first use per provider. Providers
// whose catalogue can change at runtime (the CommandCode Goat feed) bypass
// the cache.
var providerModelSetCache sync.Map // aliasOrID -> map[string]struct{}

// ContainsProviderModel reports whether the provider (or alias) lists the
// model id. Hot fallback-chain paths scan the model list per candidate
// provider; the cached set turns the scan into one map lookup.
func ContainsProviderModel(aliasOrID, model string) bool {
	if model == "" {
		return false
	}
	if isCommandCodeGoatProvider(aliasOrID) {
		// The feed snapshot can be replaced at any time; a cached set would
		// keep serving the previous catalogue.
		return slices.Contains(GetProviderModels(aliasOrID), model)
	}
	if v, ok := providerModelSetCache.Load(aliasOrID); ok {
		set, _ := v.(map[string]struct{})
		_, found := set[model]
		return found
	}
	models := GetProviderModels(aliasOrID)
	set := make(map[string]struct{}, len(models))
	for _, m := range models {
		set[m] = struct{}{}
	}
	providerModelSetCache.Store(aliasOrID, set)
	_, found := set[model]
	return found
}
