// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/.
// Ported from github.com/decolua/9router open-sse (MIT), muse-web executor (1742745).
package executor

import "strings"

// musatPromptMessage is the slice of an OpenAI message the muse.ai prompt
// builder reads. Content stays `any` because the web client accepts both a
// plain string and an array of content parts.
type musatPromptMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// musatRoleLabels mirrors ROLE_LABELS in upstream prompt.js. Unknown roles
// fall back to their raw name.
var musatRoleLabels = map[string]string{
	"system":    "System",
	"developer": "System",
	"user":      "User",
	"assistant": "Assistant",
	"tool":      "Tool",
}

// musatContentToText flattens message content to text and collects image
// references (data URLs / http(s) URLs) in order. It is contentToText from
// prompt.js: null/undefined and non-array objects are empty, string content is
// returned verbatim, and array parts contribute text only for the three text
// part types while image_url/input_image parts contribute their reference.
func musatContentToText(content any, images *[]string) string {
	if content == nil {
		return ""
	}
	if text, ok := content.(string); ok {
		return text
	}
	parts, ok := content.([]any)
	if !ok {
		return ""
	}
	var texts []string
	for _, raw := range parts {
		part, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		typ, _ := part["type"].(string)
		switch typ {
		case "text", "input_text", "output_text":
			if text, ok := part["text"].(string); ok && text != "" {
				texts = append(texts, text)
			}
		case "image_url", "input_image":
			var ref string
			switch v := part["image_url"].(type) {
			case string:
				ref = v
			case map[string]any:
				ref, _ = v["url"].(string)
			}
			if ref != "" {
				*images = append(*images, ref)
			}
		}
	}
	return strings.Join(texts, "\n")
}

// messageTurns is the role/text pair list from prompt.js, using the same text
// extraction as flattenMessages. Empty turns are dropped.
func messageTurns(messages []musatPromptMessage) [][2]string {
	var turns [][2]string
	for _, message := range messages {
		text := strings.TrimSpace(musatContentToText(message.Content, &[]string{}))
		if text == "" {
			continue
		}
		role := message.Role
		if role == "" {
			role = "user"
		}
		turns = append(turns, [2]string{role, text})
	}
	return turns
}

// flattenMessages is flattenMessages from prompt.js: the full history becomes
// the single prompt typed into the muse.ai box. A lone user turn is sent
// verbatim; anything richer gets role headers plus an [Instruction] suffix
// telling the agent to answer as the Assistant.
func flattenMessages(messages []musatPromptMessage) (string, []string) {
	images := []string{}
	var turns [][2]string
	for _, message := range messages {
		role := message.Role
		if role == "" {
			role = "user"
		}
		text := strings.TrimSpace(musatContentToText(message.Content, &images))
		if text == "" {
			continue
		}
		turns = append(turns, [2]string{role, text})
	}

	if len(turns) == 0 {
		return "", images
	}
	if len(turns) == 1 && turns[0][0] == "user" {
		return turns[0][1], images
	}

	blocks := make([]string, 0, len(turns)+1)
	for _, turn := range turns {
		label, ok := musatRoleLabels[turn[0]]
		if !ok {
			label = turn[0]
		}
		blocks = append(blocks, "["+label+"]\n"+turn[1])
	}
	blocks = append(blocks,
		"[Instruction]\nContinue the conversation above and reply as the Assistant to the last "+
			"User message. Output only the reply.")
	return strings.Join(blocks, "\n\n"), images
}
