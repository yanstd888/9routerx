package providers

import "strings"

// The Moonshot API catalog is independent of the api.kimi.com coding transport.
// Source: OmniRoute 632d84f5 registry/moonshot/index.ts.
//
// The context window is not an output ceiling. Moonshot accepts
// max_completion_tokens up to the window and lowers it to fit the prompt, but
// clients size their input budget as context - max output, so advertising the
// whole window as output leaves them zero room to send anything.
// K3: max_completion_tokens defaults to 131072 (platform.kimi.ai openapi).
// K2: no published ceiling; 65536 is the value third-party catalogs agree on.
const (
	moonshotK3MaxOutput = 131072
	moonshotK2MaxOutput = 65536
)

var moonshotCapabilities = map[string]Capabilities{
	"kimi-k3.1-pro":            moonshotCaps(1048576, moonshotK3MaxOutput, true, false),
	"kimi-k3.1-pro-highspeed":  moonshotCaps(1048576, moonshotK3MaxOutput, true, false),
	"kimi-k3":                  moonshotCaps(1048576, moonshotK3MaxOutput, false, false),
	"k3":                       moonshotCaps(1048576, moonshotK3MaxOutput, false, false),
	"k3-256k":                  moonshotCaps(1048576, moonshotK3MaxOutput, false, false),
	"kimi-k2.7-code":           moonshotCaps(262144, moonshotK2MaxOutput, false, false),
	"kimi-k2.7-code-highspeed": moonshotCaps(262144, moonshotK2MaxOutput, false, false),
	"kimi-k2.6":                moonshotCaps(262144, moonshotK2MaxOutput, false, true),
}

func moonshotCaps(limit, maxOutput int, video, canDisable bool) Capabilities {
	return Capabilities{
		Vision: true, VideoInput: video, Reasoning: true, Tools: true,
		ThinkingFormat: "kimi", ThinkingCanDisable: &canDisable,
		ContextWindow: limit, MaxOutput: maxOutput,
	}
}

var moonshotModelFormats = map[string]ModelFormats{
	"kimi-k3.1-pro":            moonshotChatFormat(),
	"kimi-k3.1-pro-highspeed":  moonshotChatFormat(),
	"kimi-k3":                  moonshotChatFormat(),
	"k3":                       moonshotChatFormat(),
	"k3-256k":                  moonshotChatFormat(),
	"kimi-k2.7-code":           moonshotChatFormat(),
	"kimi-k2.7-code-highspeed": moonshotChatFormat(),
	"kimi-k2.6":                moonshotChatFormat(),
}

func moonshotChatFormat() ModelFormats {
	return ModelFormats{TargetFormat: FormatOpenAI, SupportedFormats: []string{FormatOpenAI}}
}

func moonshotThinkingLevels(model string) []string {
	model = strings.TrimPrefix(strings.ToLower(model), "moonshot/")
	model, _ = splitThinkingSuffix(model)
	switch model {
	case "kimi-k3.1-pro", "kimi-k3.1-pro-highspeed":
		return []string{"low", "high", "max"}
	case "kimi-k3", "k3", "k3-256k":
		return []string{"max"}
	case "kimi-k2.7-code", "kimi-k2.7-code-highspeed":
		return []string{"thinking"}
	case "kimi-k2.6":
		return []string{"none", "thinking"}
	default:
		return nil
	}
}
