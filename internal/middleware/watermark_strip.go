// 9RouterX — provider footer strip (TASK-9RX-WATERMARK-STRIP-r1).
//
// A gateway upstream sometimes appends its own footer to message.content. Left
// alone it stacks above the 9RouterX watermark; this file recognises a small
// allowlist of such footers and removes ONE of them from the very end of the
// content before the 9RouterX footer is injected.
//
// Design rules:
//   - allowlist only: literal patterns, never a free-form regex;
//   - suffix match only: a pattern in the middle of the content is never
//     touched, so the model's own text is never eaten;
//   - one footer per content, because one content carries one provider footer.
package middleware

import "strings"

// watermarkPlaceholder marks the variable middle of an attribution-style
// footer ("*Generated with ...*"). Everything around it is matched literally;
// there is no regex engine here.
const watermarkPlaceholder = "..."

// maxProviderFooterLineLen bounds a recognised footer line. A model paragraph
// is never mistaken for a footer just because it starts with "Generated with".
const maxProviderFooterLineLen = 200

// ProviderFooterPatterns is the exported allowlist of provider footer
// signatures recognised by stripProviderFooter. It is exported so tests (and a
// future settings UI) can enumerate what is recognised.
//
// Rules for adding an entry:
//   - the exact footer text must come from a captured provider response or a
//     provider URL, and the comment above the entry must name that source;
//   - an entry without a verified source does not belong here — a short
//     correct list beats a long guess that deletes the model's own text.
//
// The first entry is the template the owner reported: the attribution-style
// italic line "*Generated with ...*" (source: owner brief
// TASK-9RX-WATERMARK-STRIP-r1 — "footer gaya attribution").
var ProviderFooterPatterns = []string{
	// Template — attribution-style footer, e.g. "*Generated with <tool>*"
	// (source: owner brief TASK-9RX-WATERMARK-STRIP-r1).
	"*Generated with ...*",

	// TODO: add verified provider footers here as exact literal patterns, each
	// with its source in the comment, e.g.:
	//   "---\n<provider footer line>" — source: <URL or captured response>
}

// providerFooterSeparators are the rule-line separators a provider footer may
// sit behind — the generic `---\n<footer>` signature at the end of content.
// The separator is only accepted together with a recognised footer pattern; a
// bare `---` rule the model wrote itself never strips anything.
var providerFooterSeparators = []string{"\n---\n", "\n\n---\n"}

// splitFooterPattern splits a pattern around the "..." placeholder. Without a
// placeholder the pattern is an exact literal (prefix == pattern, suffix "").
func splitFooterPattern(pattern string) (prefix, suffix string, hasPlaceholder bool) {
	if i := strings.Index(pattern, watermarkPlaceholder); i >= 0 {
		return pattern[:i], pattern[i+len(watermarkPlaceholder):], true
	}
	return pattern, "", false
}

// isFooterSignatureLine reports whether line is one attribution-style footer
// line: literal prefix, a non-empty middle without line breaks, literal
// suffix, and a bounded length.
func isFooterSignatureLine(line, prefix, suffix string) bool {
	if len(line) == 0 || len(line) > maxProviderFooterLineLen {
		return false
	}
	if !strings.HasPrefix(line, prefix) || !strings.HasSuffix(line, suffix) {
		return false
	}
	if len(line) <= len(prefix)+len(suffix) {
		return false
	}
	middle := line[len(prefix) : len(line)-len(suffix)]
	if strings.ContainsAny(middle, "\n\r") {
		return false
	}
	return strings.TrimSpace(middle) != ""
}

// matchFooterSignature checks the end of s for a signature footer, optionally
// behind sep. It returns the content before the footer (and separator).
func matchFooterSignature(s, sep, prefix, suffix string) (string, bool) {
	if sep != "" {
		idx := strings.LastIndex(s, sep)
		if idx < 0 {
			return "", false
		}
		if !isFooterSignatureLine(s[idx+len(sep):], prefix, suffix) {
			return "", false
		}
		return s[:idx], true
	}
	// No separator: the footer must be its own last line (or the whole
	// content, e.g. a stream delta that carries only the footer).
	if idx := strings.LastIndex(s, "\n"); idx >= 0 {
		if !isFooterSignatureLine(s[idx+1:], prefix, suffix) {
			return "", false
		}
		return s[:idx], true
	}
	if !isFooterSignatureLine(s, prefix, suffix) {
		return "", false
	}
	return "", true
}

// providerFooterPatterns returns the built-in allowlist plus the operator's
// configured texts. Configured entries use the same literal / "..." syntax;
// blanks are ignored so an empty settings row cannot match everything.
func providerFooterPatterns(extra ...[]string) []string {
	total := len(ProviderFooterPatterns)
	for _, list := range extra {
		total += len(list)
	}
	out := make([]string, 0, total)
	out = append(out, ProviderFooterPatterns...)
	for _, list := range extra {
		for _, p := range list {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// stripTextsExcludingOwn drops configured strip texts that would match a line
// of our own footer. The allowlist is operator-supplied, and removing part of
// the 9RouterX footer before re-injecting it would duplicate the remaining
// lines, so the own footer is never strippable.
func stripTextsExcludingOwn(texts []string, footer string) []string {
	if len(texts) == 0 || strings.TrimSpace(footer) == "" {
		return texts
	}
	lines := strings.Split(footer, "\n")
	out := make([]string, 0, len(texts))
	for _, text := range texts {
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		prefix, suffix, hasPlaceholder := splitFooterPattern(text)
		clash := false
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if line == text || (hasPlaceholder && isFooterSignatureLine(line, prefix, suffix)) {
				clash = true
				break
			}
		}
		if !clash {
			out = append(out, text)
		}
	}
	return out
}

// stripProviderFooter removes ONE recognised provider footer from the end of
// content and reports whether it removed anything.
//
// Suffix match only; trailing whitespace after the footer is tolerated and
// goes with it. The separator form ("\n---\n<footer>" / "\n\n---\n<footer>")
// is tried first so the whole block goes; a bare footer line is removed even
// without a rule line. Content without a recognised suffix is returned
// byte-identical.
func stripProviderFooter(content string, extra ...[]string) (string, bool) {
	patterns := providerFooterPatterns(extra...)
	trimmed := strings.TrimRight(content, " 	\r\n")
	for _, sep := range providerFooterSeparators {
		for _, pattern := range patterns {
			prefix, suffix, hasPlaceholder := splitFooterPattern(pattern)
			if !hasPlaceholder {
				if strings.HasSuffix(trimmed, sep+pattern) {
					rest := strings.TrimSuffix(trimmed, sep+pattern)
					return strings.TrimRight(rest, " \t\r\n"), true
				}
				continue
			}
			if rest, ok := matchFooterSignature(trimmed, sep, prefix, suffix); ok {
				return strings.TrimRight(rest, " \t\r\n"), true
			}
		}
	}
	for _, pattern := range patterns {
		prefix, suffix, hasPlaceholder := splitFooterPattern(pattern)
		if !hasPlaceholder {
			if rest, ok := stripLiteralFooterLine(trimmed, pattern); ok {
				return strings.TrimRight(rest, " 	\r\n"), true
			}
			continue
		}
		if rest, ok := matchFooterSignature(trimmed, "", prefix, suffix); ok {
			return strings.TrimRight(rest, " 	\r\n"), true
		}
	}
	return content, false
}

// stripLiteralFooterLine removes a literal footer only when it occupies a
// complete trailing line. Without the line boundary a short configured string
// such as "AI" would trim the end of ordinary prose ("Use OpenAI").
func stripLiteralFooterLine(content, pattern string) (string, bool) {
	if !strings.HasSuffix(content, pattern) {
		return "", false
	}
	rest := content[:len(content)-len(pattern)]
	if rest != "" && !strings.HasSuffix(rest, "\n") {
		return "", false
	}
	return rest, true
}
