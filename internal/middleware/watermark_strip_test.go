package middleware

import (
	"strings"
	"testing"
)

// footerExample renders a pattern entry into a concrete footer line by
// replacing the "..." placeholder with sample provider attribution text.
func footerExample(t *testing.T, pattern string) string {
	t.Helper()
	out := ""
	for i := 0; i < len(pattern); i++ {
		if i+2 < len(pattern) && pattern[i:i+3] == "..." {
			out += "ExampleTool"
			i += 2
			continue
		}
		out += string(pattern[i])
	}
	if out == "" {
		t.Fatalf("pattern %q produced an empty footer", pattern)
	}
	return out
}

// Every allowlisted pattern is stripped when it ends the content, both bare
// and behind the generic `---` separator line. The list must never be empty:
// the template attribution footer is always present.
func TestStripProviderFooter_KnownSuffix(t *testing.T) {
	if len(ProviderFooterPatterns) == 0 {
		t.Fatal("ProviderFooterPatterns is empty; the template attribution footer must stay listed")
	}
	for _, pat := range ProviderFooterPatterns {
		footer := footerExample(t, pat)
		cases := map[string]string{
			"bare":                "The answer.\n" + footer,
			"single-rule":         "The answer.\n---\n" + footer,
			"blank-line-rule":     "The answer.\n\n---\n" + footer,
			"trailing-whitespace": "The answer.\n" + footer + "  \n\t\n",
		}
		for name, content := range cases {
			got, ok := stripProviderFooter(content)
			if !ok {
				t.Errorf("%s/%q: stripProviderFooter(%q) = (%q, false), want stripped", name, pat, content, got)
				continue
			}
			if got != "The answer." {
				t.Errorf("%s/%q: stripped content = %q, want %q", name, pat, got, "The answer.")
			}
			if strings.Contains(got, "Generated with") {
				t.Errorf("%s/%q: provider footer text survived in %q", name, pat, got)
			}
		}
	}
}

// A footer-like text in the middle of the answer must stay untouched: the
// matcher is suffix-only.
func TestStripProviderFooter_PatternInMiddle_NotStripped(t *testing.T) {
	for _, pat := range ProviderFooterPatterns {
		footer := footerExample(t, pat)
		content := "Intro.\n" + footer + "\nThen the real answer continues to the end."
		got, ok := stripProviderFooter(content)
		if ok || got != content {
			t.Errorf("%q in the middle was stripped: got (%q, %v), want original %q", pat, got, ok, content)
		}
	}
}

// Content without a recognised footer comes back byte-identical.
func TestStripProviderFooter_NoMatch_ReturnsOriginal(t *testing.T) {
	for _, content := range []string{
		"",
		"Plain answer with no footer.",
		"An answer that mentions Generated with a tool in the middle but ends plainly.",
		"Line one\n\n---\nA horizontal rule the model wrote itself",
	} {
		got, ok := stripProviderFooter(content)
		if ok || got != content {
			t.Errorf("stripProviderFooter(%q) = (%q, %v), want unchanged", content, got, ok)
		}
	}
}

// Configured texts extend the allowlist; unlisted footers still stay.
func TestStripProviderFooter_ConfiguredTexts(t *testing.T) {
	extra := []string{"  Powered by ...  ", ""}
	if got, ok := stripProviderFooter("Answer.\n---\nPowered by ExampleTool", extra); !ok || got != "Answer." {
		t.Errorf("configured pattern: got (%q, %v), want (%q, true)", got, ok, "Answer.")
	}
	unlisted := "Answer.\nMade with ExampleTool"
	if got, ok := stripProviderFooter(unlisted, extra); ok || got != unlisted {
		t.Errorf("unlisted footer stripped: got (%q, %v), want unchanged", got, ok)
	}
}

// A literal configured text must occupy a complete trailing line; matching a
// suffix of ordinary prose would trim real answer text.
func TestStripProviderFooter_LiteralRequiresWholeLine(t *testing.T) {
	extra := []string{"AI"}
	midLine := "Answer.\nUse OpenAI"
	if got, ok := stripProviderFooter(midLine, extra); ok || got != midLine {
		t.Errorf("mid-line literal stripped: got (%q, %v), want unchanged", got, ok)
	}
	footerLine := "Answer.\nAI"
	if got, ok := stripProviderFooter(footerLine, extra); !ok || got != "Answer." {
		t.Errorf("whole-line literal: got (%q, %v), want (%q, true)", got, ok, "Answer.")
	}
}

// A configured text that matches our own footer line is ignored so the
// 9RouterX footer is never partially removed.
func TestStripTextsExcludingOwn(t *testing.T) {
	own := "\n\n---\nSupport & Join our community :\n9RouterX - https://yanstd888.github.io/9routerx/\nTelegram - https://t.me/aiclub_id"
	got := stripTextsExcludingOwn([]string{"Telegram - https://t.me/aiclub_id", "Powered by ..."}, own)
	if len(got) != 1 || got[0] != "Powered by ..." {
		t.Errorf("got %q, want only %q", got, "Powered by ...")
	}
}
