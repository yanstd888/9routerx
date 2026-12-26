// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package providers

import (
	"regexp"
	"slices"
	"sort"
	"strings"
)

// UnknownModelRank is the rank of a model absent from the intelligence table.
// Lower is smarter, so an unknown model always sorts behind a known one.
const UnknownModelRank = 10_000

// rankedModels is the full "All AI models ranked" table (1 = smartest).
// It is a permanent local copy: the upstream TypeScript service is not a
// build-time dependency of this gateway.
var rankedModels = [...]struct {
	id   string
	rank int
}{
	{"claude-fable-5.2", 1},
	{"gpt-6.3-astra", 2},
	{"gemini-4-neon", 3},
	{"claude-opus-5.5", 4},
	{"gemini-4-carbon", 5},
	{"gemini-helium", 6},
	{"gpt-6.2-sol", 7},
	{"claude-sonnet-5.5", 8},
	{"gemini-4-argon", 9},
	{"gemini-4-hydrogen", 10},
	{"claude-fable-5.1", 11},
	{"claude-fable-5", 12},
	{"gpt-6.1-terra", 13},
	{"gpt-6.1-sol", 14},
	{"gpt-6.2-astra", 15},
	{"gpt-6-astra", 16},
	{"muse-wonder-full", 17},
	{"claude-opus-4.8", 18},
	{"claude-opus-4.7", 19},
	{"claude-opus-4.6", 20},
	{"kimi-k3.1-pro", 21},
	{"minimax-m4", 22},
	{"muse-wonder", 23},
	{"muse-wonder-1.0", 23},
	{"qwen4-max", 24},
	{"deepseek-v4.1-flash-1214", 25},
	{"glm-5.4", 26},
	{"mistral-5-flash", 27},
	{"muse-ember-1.1", 28},
	{"step-5", 29},
	{"amazon-ergo", 30},
	{"claude-haiku-5.5", 31},
	{"grok-4.7", 32},
	{"muse-spark-1.3", 33},
	{"muse-spark-1.2", 33},
	{"muse-spark-1.1", 33},
	{"muse-spark", 33},
	{"gemini-3.8-flash", 34},
	{"mimo-v2.6-pro", 35},
	{"tencent-hy4", 36},
	{"muse-glimmer-1.5", 37},
	{"qwen3.8-max", 38},
	{"deepseek-v4.1-flash-1017", 39},
	{"mai-code-2.1", 40},
	{"ernie-5.5-flash-preview", 41},
	{"doubao-seed-2.2-turbo", 42},
	{"glm-5.3", 43},
	{"deepseek-v4-pro", 44},
	{"kimi-k3", 45},
	{"muse-ember-1.0", 46},
	{"muse-ember", 46},
	{"inkling-2-small", 47},
	{"mimo-v2.6-flash", 48},
	{"glm-5.3-flash", 49},
	{"glm-5.2", 50},
	{"gpt-6-luna", 51},
	{"gpt-6-sol", 52},
	{"gpt-6-instant", 53},
	{"gpt-6-cyber", 54},
	{"qwen4-35b-a3b", 55},
	{"solar-pro-4", 56},
	{"solar-mini-4.5", 57},
	{"mistral-large-4", 58},
	{"mistral-large-2512", 58},
	{"mistral-5-nano", 59},
	{"grok-4.6", 60},
	{"claude-opus-5", 61},
	{"claude-sonnet-5", 62},
	{"gemini-3.6-flash", 63},
	{"gemini-3.5-pro", 64},
	{"gemini-3.5-flash", 65},
	{"gemini-3.5-flash-lite", 66},
	{"gpt-5.6-sol-pro", 67},
	{"gpt-5.6-sol", 68},
	{"gpt-5.6-terra", 69},
	{"gpt-5.6-luna", 70},
	{"gpt-5.5", 71},
	{"gpt-5.4", 72},
	{"minimax-m3.1-flash", 73},
	{"minimax-m3", 74},
	{"tencent-hy4-flash", 75},
	{"tencent-hy4-preview", 76},
	{"deepseek-v4.1-flash", 77},
	{"deepseek-v4-flash", 78},
	{"qwen3.8-2.4t-a95b", 79},
	{"qwen3.8-flash-next", 80},
	{"qwen3.8-flash", 81},
	{"qwen3.8-27b", 82},
	{"qwen3.7-plus", 83},
	{"qwen3.7-max", 83},
	{"qwen3.7-flash", 84},
	{"qwen3.6-35b-a3b", 85},
	{"qwen3.6-27b", 86},
	{"glm-5.1", 87},
	{"glm-5", 88},
	{"quasar-1.2-358b", 89},
	{"seed-2.1", 90},
	{"seed-2.0", 91},
	{"ernie-5.1", 92},
	{"ernie-5.0", 93},
	{"mai-code-2", 94},
	{"command-a-plus", 95},
	{"north-mini-code-1.0", 96},
	{"inkling-2-mini", 97},
	{"inkling", 98},
	{"beam-1.0", 99},
	{"nemotron-3.5-super-vl", 100},
	{"gemma-4-31b", 101},
	{"gemma-4-12b", 102},
	{"nemotron-3.5-bolt-74b-a9b", 103},
	{"nemotron-3.5-lightning-30b", 104},
	{"nemotron-3.5-bolt-e4b", 105},
	{"nemotron-3-ultra", 106},
	{"nemotron-3-super", 107},
	{"nemotron-3-nano-30b-a3b", 108},
	{"mistral-small-4", 109},
	{"nova-2.0-omni", 110},
	{"nova-2.0-pro", 111},
	{"nova-2.0-lite", 112},
	{"qwen3.5-397b-a17b", 113},
	{"qwen3.5-122b-a10b", 114},
	{"qwen3.5-35b-a3b", 115},
	{"qwen3.5-27b", 116},
	{"qwen3.5-9b", 117},
	{"kimi-k2.7-code", 118},
	{"kimi-k2.6", 119},
	{"kimi-k2.5", 120},
	{"deepseek-v3.2", 121},
	{"deepseek-v3.1", 122},
	{"deepseek-r1-0528", 123},
	{"deepseek-r1", 124},
	{"deepseek-v3", 125},
	{"step-3.7-flash", 126},
	{"step-3.5-flash", 127},
	{"mimo-v2.5-pro", 128},
	{"mimo-v2.5", 129},
	{"mimo-v2-pro", 130},
	{"tencent-hy3", 131},
	{"solar-mini-4", 132},
	{"solar-open-2", 133},
	{"solar-pro-3", 134},
	{"exaone-4.5-33b", 135},
	{"hyperclova-x-seed-think-32b", 136},
	{"k2-horizon-375b-a23b", 137},
	{"gpt-oss-120b", 146},
	{"gpt-4o", 162},
	{"gpt-4o-mini", 162},
	{"o4-mini", 148},
	{"o3-pro", 149},
	{"o3", 149},
	{"o3-mini", 149},
	{"gemini-3.1-pro", 150},
	{"gemini-3.0-pro", 150},
	{"gemini-3-flash", 150},
	{"claude-sonnet-4.6", 151},
	{"claude-haiku-4.5", 151},
	{"llama-4-behemoth", 152},
	{"llama-4-maverick", 152},
	{"llama-4-scout", 152},
	{"grok-4.5", 153},
	{"grok-4.1", 153},
	{"command-a", 155},
	{"phi-4", 159},
}

var (
	dotUnderscoreRe    = regexp.MustCompile(`[._]`)
	whitespaceRe       = regexp.MustCompile(`\s+`)
	freeSuffixRe       = regexp.MustCompile(`:free(?::.*)?$`)
	suffixDecorationRe = regexp.MustCompile(`-(?:max|xhigh|high|medium|low|minimal|fast|ultrafast|thinking|preview|free|latest|legal|reasoning|instruct|chat|it)$`)
	shortDateSuffixRe  = regexp.MustCompile(`-\d{4}(?:\d{4})?$`)
	fullDateSuffixRe   = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}$`)
)

// rankByKey is keyed by normalized id; the smallest rank wins when two spellings
// normalize to the same key (e.g. "muse-wonder" and "muse-wonder-1.0").
var rankByKey = func() map[string]int {
	m := make(map[string]int, len(rankedModels))
	for _, entry := range rankedModels {
		key := normalizeModelKey(entry.id)
		if key == "" {
			continue
		}
		if existing, ok := m[key]; !ok || entry.rank < existing {
			m[key] = entry.rank
		}
	}
	return m
}()

// normalizeModelKey strips provider prefixes, dots, underscores, whitespace,
// ":free" and effort/tier decorations so a wire id and a catalog id compare
// equal. It mirrors the upstream normalizer exactly, including the repeated
// suffix stripping (e.g. "-thinking-max" needs two passes).
func normalizeModelKey(input string) string {
	s := strings.ToLower(strings.TrimSpace(input))
	if s == "" {
		return ""
	}
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		s = s[i+1:]
	}
	s = strings.TrimPrefix(s, "models/")
	s = dotUnderscoreRe.ReplaceAllString(s, "-")
	s = whitespaceRe.ReplaceAllString(s, "-")
	s = freeSuffixRe.ReplaceAllString(s, "")
	// RE2 has no lookahead: "-flashx" only normalizes when followed by a dash
	// or the end of the string.
	s = strings.ReplaceAll(s, "-flashx-", "-flash-")
	if strings.HasSuffix(s, "-flashx") {
		s = strings.TrimSuffix(s, "-flashx") + "-flash"
	}
	for {
		next := suffixDecorationRe.ReplaceAllString(s, "")
		if next == s {
			return s
		}
		s = next
	}
}

// GetIntelligenceRank ranks a model by intelligence (lower = smarter). Unknown
// models return UnknownModelRank. Snapshot/date suffixes are stripped after the
// exact lookup, for at most two passes, as upstream does.
func GetIntelligenceRank(model string) int {
	if strings.TrimSpace(model) == "" {
		return UnknownModelRank
	}
	base := normalizeModelKey(model)
	if rank, ok := rankByKey[base]; ok {
		return rank
	}
	stripped := base
	for i := 0; i < 2; i++ {
		next := shortDateSuffixRe.ReplaceAllString(stripped, "")
		next = fullDateSuffixRe.ReplaceAllString(next, "")
		if next == stripped {
			break
		}
		stripped = next
		if rank, ok := rankByKey[stripped]; ok {
			return rank
		}
	}
	return UnknownModelRank
}

// SortByIntelligence stably orders model ids strongest-first and leaves the
// input untouched. Credentialed-first / keyless-last partitioning belongs to
// the caller; this function only compares intelligence rank.
func SortByIntelligence(models []string) []string {
	if len(models) <= 1 {
		return slices.Clone(models)
	}
	ranks := make([]int, len(models))
	order := make([]int, len(models))
	for i, model := range models {
		ranks[i] = GetIntelligenceRank(model)
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return ranks[order[i]] < ranks[order[j]] })
	out := make([]string, len(models))
	for i, idx := range order {
		out[i] = models[idx]
	}
	return out
}

// RankedModelIDs returns every model id in the ranked table, in rank order
// (strongest first). Callers that need the full "All AI models ranked" ladder
// use this instead of re-deriving the table.
func RankedModelIDs() []string {
	ids := make([]string, 0, len(rankedModels))
	for _, entry := range rankedModels {
		ids = append(ids, entry.id)
	}
	return ids
}
