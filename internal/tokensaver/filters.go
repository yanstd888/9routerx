// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package tokensaver

import (
	"embed"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
)

//go:embed filters/*.json
var filtersFS embed.FS

// RawFilterJSON represents the JSON schema of a filter in filters/*.json.
type RawFilterJSON struct {
	ID          string            `json:"id"`
	Label       string            `json:"label"`
	Description string            `json:"description"`
	Category    string            `json:"category"`
	Priority    int               `json:"priority"`
	Match       RawFilterMatch    `json:"match"`
	Rules       RawFilterRules    `json:"rules"`
	Preserve    RawFilterPreserve `json:"preserve"`
}

type RawFilterMatch struct {
	Commands    []string `json:"commands"`
	Patterns    []string `json:"patterns"`
	OutputTypes []string `json:"outputTypes"`
}

type RawFilterRules struct {
	StripAnsi        bool             `json:"stripAnsi"`
	MatchOutput      []RawMatchOutput `json:"matchOutput"`
	IncludePatterns  []string         `json:"includePatterns"`
	DropPatterns     []string         `json:"dropPatterns"`
	CollapsePatterns []string         `json:"collapsePatterns"`
	Deduplicate      bool             `json:"deduplicate"`
	MaxLines         int              `json:"maxLines"`
	HeadLines        int              `json:"headLines"`
	TailLines        int              `json:"tailLines"`
	OnEmpty          string           `json:"onEmpty"`
}

type RawMatchOutput struct {
	Pattern string `json:"pattern"`
	Message string `json:"message"`
	Unless  string `json:"unless,omitempty"`
}

type RawFilterPreserve struct {
	ErrorPatterns   []string `json:"errorPatterns"`
	SummaryPatterns []string `json:"summaryPatterns"`
}

// RTKFilter represents a loaded and compiled RTK filter.
type RTKFilter struct {
	ID               string
	Label            string
	Description      string
	RawCategory      string
	Category         string // Normalized category: git, build, test, package, docker, system
	Priority         int
	Commands         []*regexp.Regexp
	Patterns         []*regexp.Regexp
	IncludePatterns  []*regexp.Regexp
	DropPatterns     []*regexp.Regexp
	CollapsePatterns []*regexp.Regexp
	MatchOutputs     []CompiledMatchOutput
	ErrorPatterns    []*regexp.Regexp
	SummaryPatterns  []*regexp.Regexp
	StripAnsi        bool
	Deduplicate      bool
	MaxLines         int
	HeadLines        int
	TailLines        int
	OnEmpty          string
}

type CompiledMatchOutput struct {
	Pattern *regexp.Regexp
	Message string
	Unless  *regexp.Regexp
}

// FilterInfo represents filter metadata returned by the API.
type FilterInfo struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Priority    int    `json:"priority"`
	Enabled     bool   `json:"enabled"`
}

var (
	loadedFilters     []*RTKFilter
	loadFiltersOnce   sync.Once
	reAnsi            = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)
	severityWordsList = []string{
		"error", "failed", "failure", "exception", "traceback", "fail",
		"ts\\d{4}", "✖", "fatal", "panic", "critical", "warn", "warning",
	}
	reSeverity = regexp.MustCompile(`(?i)` + strings.Join(severityWordsList, "|"))
)

// NormalizeFilterCategory maps raw category to standard categories.
func NormalizeFilterCategory(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "git":
		return "git"
	case "build":
		return "build"
	case "test":
		return "test"
	case "package":
		return "package"
	case "docker", "cloud", "infra":
		return "docker"
	case "system", "shell", "generic":
		return "system"
	default:
		return "system"
	}
}

func compileRegexSafe(pat string) *regexp.Regexp {
	if pat == "" {
		return nil
	}
	// Case-insensitive compilation matching upstream TypeScript behavior.
	//
	// The multiline flag mirrors upstream's /m on every autodetect regex
	// (open-sse/rtk/autodetect.js:18-26). Without it Go's ^ only matches at the
	// start of the whole string, so a single banner line ahead of the real
	// output — "Here is the diff:", a shell prompt, a leading blank — defeated
	// every anchored detection pattern and the body fell through to the
	// generic filter. Upstream anchors with /m precisely so it does not.
	re, err := regexp.Compile("(?im)" + pat)
	if err != nil {
		// Fallback without prefix
		re, err = regexp.Compile(pat)
		if err != nil {
			return nil
		}
	}
	return re
}

func compileRegexList(patterns []string) []*regexp.Regexp {
	res := make([]*regexp.Regexp, 0, len(patterns))
	for _, p := range patterns {
		if re := compileRegexSafe(p); re != nil {
			res = append(res, re)
		}
	}
	return res
}

// LoadFilters dynamically loads and parses the 55 embedded filter JSON files.
func LoadFilters() []*RTKFilter {
	loadFiltersOnce.Do(func() {
		entries, err := filtersFS.ReadDir("filters")
		if err != nil {
			return
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			data, err := filtersFS.ReadFile("filters/" + entry.Name())
			if err != nil {
				continue
			}
			var raw RawFilterJSON
			if err := json.Unmarshal(data, &raw); err != nil {
				continue
			}

			normCat := NormalizeFilterCategory(raw.Category)

			matchOutputs := make([]CompiledMatchOutput, 0, len(raw.Rules.MatchOutput))
			for _, mo := range raw.Rules.MatchOutput {
				pat := compileRegexSafe(mo.Pattern)
				if pat == nil {
					continue
				}
				var un *regexp.Regexp
				if mo.Unless != "" {
					un = compileRegexSafe(mo.Unless)
				}
				matchOutputs = append(matchOutputs, CompiledMatchOutput{
					Pattern: pat,
					Message: mo.Message,
					Unless:  un,
				})
			}

			f := &RTKFilter{
				ID:               raw.ID,
				Label:            raw.Label,
				Description:      raw.Description,
				RawCategory:      raw.Category,
				Category:         normCat,
				Priority:         raw.Priority,
				Commands:         compileRegexList(raw.Match.Commands),
				Patterns:         compileRegexList(raw.Match.Patterns),
				IncludePatterns:  compileRegexList(raw.Rules.IncludePatterns),
				DropPatterns:     compileRegexList(raw.Rules.DropPatterns),
				CollapsePatterns: compileRegexList(raw.Rules.CollapsePatterns),
				MatchOutputs:     matchOutputs,
				ErrorPatterns:    compileRegexList(raw.Preserve.ErrorPatterns),
				SummaryPatterns:  compileRegexList(raw.Preserve.SummaryPatterns),
				StripAnsi:        raw.Rules.StripAnsi,
				Deduplicate:      raw.Rules.Deduplicate,
				MaxLines:         raw.Rules.MaxLines,
				HeadLines:        raw.Rules.HeadLines,
				TailLines:        raw.Rules.TailLines,
				OnEmpty:          raw.Rules.OnEmpty,
			}
			loadedFilters = append(loadedFilters, f)
		}

		// Sort by Priority descending, then ID ascending
		sort.Slice(loadedFilters, func(i, j int) bool {
			if loadedFilters[i].Priority != loadedFilters[j].Priority {
				return loadedFilters[i].Priority > loadedFilters[j].Priority
			}
			return loadedFilters[i].ID < loadedFilters[j].ID
		})
	})
	return loadedFilters
}

// GetFilterCatalog returns all filters mapped to FilterInfo with enabled status.
func GetFilterCatalog(cfg RTKConfig) []FilterInfo {
	filters := LoadFilters()
	res := make([]FilterInfo, len(filters))
	for i, f := range filters {
		res[i] = FilterInfo{
			ID:          f.ID,
			Label:       f.Label,
			Category:    f.Category,
			Description: f.Description,
			Priority:    f.Priority,
			Enabled:     IsFilterEnabled(f, cfg),
		}
	}
	return res
}

// IsFilterEnabled checks if a filter is enabled according to category settings and filter ID overrides.
func IsFilterEnabled(f *RTKFilter, cfg RTKConfig) bool {
	// 1. Check explicit per-filter override if present
	if cfg.Filters != nil {
		if enabled, exists := cfg.Filters[f.ID]; exists {
			return enabled
		}
	}
	// 2. Fall back to category enabled status
	return isCatEnabled(cfg, f.Category)
}

// A JSON document must never be rewritten by a prose filter. Every filter
// reduces its input line by line, so applying one to structured output silently
// deletes the data lines and leaves unparseable JSON behind. The per-filter
// command patterns cannot cover it: they name the command that produced the
// body, not the shape of the body, and a command's output is not always
// prose — `cat package.json` is a JSON document, and json-output's
// includePatterns keep the structural lines and a few named keys, so applying
// it deletes every other data line and the result no longer parses.
//
// Go's RE2 has no negative lookahead, so the two filters that document this
// exclusion upstream (gh, kubectl) cannot express it as a single pattern.
// Detection is therefore done on the payload itself: anything that parses as
// JSON is passed through untouched.

// reStructuredJSON matches a complete JSON document spanning the whole input.
var reStructuredJSON = regexp.MustCompile(`\A\s*[[{][\s\S]*[\]}]\s*\z`)

// isStructuredOutput reports whether text is a single JSON document, i.e. the
// kind of payload a line-based filter would corrupt.
//
// The check stays deliberately permissive. This gate exists so a body v2 would
// reject still reaches the model intact rather than being filtered line by line,
// so duplicate names and invalid UTF-8 must not fail it; IsValid rejects both
// by default. AllowDuplicateNames and AllowInvalidUTF8 restore what a lenient
// reader accepts, leaving only genuine syntax errors to reject the payload.
func isStructuredOutput(text string) bool {
	trimmed := strings.TrimSpace(text)
	if !reStructuredJSON.MatchString(trimmed) {
		return false
	}
	return jsontext.Value(trimmed).IsValid(jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
}

// MatchFilter finds the highest priority matching enabled filter for the given text or command.
//
// A filter is chosen by the command that produced the output whenever the
// command is known: a filter that names commands was written for that
// command's output, and matching it on content alone fires its rules on a
// file that merely mentions what the filter keys on — a result replaced by
// "git: already on branch", which the model has no way to account for.
//
// A complete JSON document is never filtered. Every filter reduces its input
// line by line, so applying one to structured output deletes the lines no
// includePattern matches and leaves unparseable JSON behind. The guard
// therefore runs before every selection path: a command that names a filter
// does not make the body prose.
// normalizeCommand folds the global options git accepts before its subcommand
// out of the command line, so "git -C /repo diff" names the same output as
// "git diff". Filter command patterns are written against the bare form, and
// the global flags say where to run and how to page — not what the output is.
// Upstream never needed this: open-sse/rtk/autodetect.js selects on content
// alone, so a wrapped invocation still met the git-diff patterns.
func normalizeCommand(cmd string) string {
	if !strings.HasPrefix(cmd, "git ") {
		return cmd
	}
	fields := strings.Fields(cmd)
	i := 1
	for i < len(fields) {
		f := fields[i]
		if !strings.HasPrefix(f, "-") {
			break
		}
		// These carry their value as the next token rather than after "=".
		switch f {
		case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--exec-path", "--super-prefix":
			i += 2
			continue
		}
		i++
	}
	if i >= len(fields) {
		return cmd
	}
	return "git " + strings.Join(fields[i:], " ")
}

// readLikeCommands print a document the agent asked to see. Their output is
// the substance itself, not noise around it, so it is never rewritten —
// truncating `cat file.go` to fit a line budget deletes the code the agent
// requested, and a marker does not give it back.
var readLikeCommands = map[string]bool{
	"cat": true, "head": true, "tail": true, "less": true, "more": true,
	"bat": true, "sed": true, "awk": true, "nl": true, "tac": true,
	"xxd": true, "hexdump": true, "strings": true, "jq": true,
}

var (
	reCdPrefix   = regexp.MustCompile(`^cd\s+(?:"[^"]*"|'[^']*'|\S+)\s*(?:&&|;)\s*`)
	reEnvAssign  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=\S+\s+`)
	reSudoPrefix = regexp.MustCompile(`^(?:sudo|command)\s+`)
	reTimeout    = regexp.MustCompile(`^timeout\s+(?:-\S+\s+)*\d+(?:\.\d+)?[smhd]?\s+`)
)

// resolveCommand reduces a shell command line to the single command whose
// output the body is, or reports that it cannot.
//
// Wrappers that do not change what the output is — a leading `cd … &&`,
// environment assignments, sudo/timeout, git's global options — are folded
// away. What remains must be one command: a compound (`df -h; du -sh`,
// `a && b`) produces two outputs in one body, and a filter written for the
// first silently deletes the second, so a compound resolves to nothing and
// the body passes through untouched. The same holds for an unresolved
// (empty) command and for output already compressed by the RTK CLI
// (`rtk …`): compressing a second time, or guessing from content, is how
// documents lost 90-99% of their lines in the 1 Jan 2027 A/B shadow.
func resolveCommand(command string) (string, bool) {
	cmd := strings.TrimSpace(command)
	for {
		switch {
		case reCdPrefix.MatchString(cmd):
			cmd = reCdPrefix.ReplaceAllString(cmd, "")
		case reEnvAssign.MatchString(cmd):
			cmd = reEnvAssign.ReplaceAllString(cmd, "")
		case reSudoPrefix.MatchString(cmd):
			cmd = reSudoPrefix.ReplaceAllString(cmd, "")
		case reTimeout.MatchString(cmd):
			cmd = reTimeout.ReplaceAllString(cmd, "")
		default:
			goto folded
		}
		cmd = strings.TrimSpace(cmd)
	}
folded:
	if cmd == "" || strings.Contains(cmd, "&&") || strings.Contains(cmd, "||") ||
		strings.Contains(cmd, ";") || strings.Contains(cmd, "\n") {
		return "", false
	}
	first := strings.Fields(cmd)[0]
	if first == "rtk" || readLikeCommands[first] {
		return "", false
	}
	return normalizeCommand(cmd), true
}

func MatchFilter(text string, command string, cfg RTKConfig) *RTKFilter {
	// The guard runs before every selection path, so a command that names a
	// filter does not make the body prose. json-output is the case that
	// matters: it is the one filter whose command list names commands that
	// produce JSON, and its includePatterns keep the structural lines and a
	// few named keys, so applying it deletes every other data line and the
	// result no longer parses.
	if isStructuredOutput(text) {
		return nil
	}

	// The command is the only thing that may choose a filter. Content
	// matching was removed after the A/B shadow measured it deleting
	// documents whose command could not be resolved: a markdown report
	// matched docker-logs on the words ERROR/WARN and lost 93.5% of its
	// lines, source code matched test-pytest and lost 90%. A body whose
	// command no filter claims is not any filter's output.
	resolved, ok := resolveCommand(command)
	if !ok {
		return nil
	}
	for _, f := range LoadFilters() {
		if !IsFilterEnabled(f, cfg) {
			continue
		}
		for _, cmdRe := range f.Commands {
			if cmdRe.MatchString(resolved) {
				return f
			}
		}
	}
	return nil
}

// ApplyRTKFilter applies the filter rules to text.
func ApplyRTKFilter(f *RTKFilter, text string, maxLinesLimit int) (string, []string) {
	techniques := make([]string, 0, 4)
	techniques = append(techniques, f.ID)

	curr := text
	if f.StripAnsi {
		curr = reAnsi.ReplaceAllString(curr, "")
	}

	// matchOutput replaces the whole body with a one-line summary, so it may
	// only fire when the body carries nothing beyond the matched line, blank
	// lines, and lines the filter would drop anyway. Unguarded, a Vite build
	// lost every bundle size to "vite: build ok" and `git checkout` lost the
	// "behind by 17 commits" line to "git: switched branch".
	if len(f.MatchOutputs) > 0 {
		for _, mo := range f.MatchOutputs {
			if !mo.Pattern.MatchString(curr) {
				continue
			}
			if mo.Unless != nil && mo.Unless.MatchString(curr) {
				continue
			}
			substance := false
			for _, line := range strings.Split(curr, "\n") {
				if strings.TrimSpace(line) == "" || mo.Pattern.MatchString(line) {
					continue
				}
				droppable := false
				for _, dp := range f.DropPatterns {
					if dp.MatchString(line) {
						droppable = true
						break
					}
				}
				if !droppable {
					substance = true
					break
				}
			}
			if substance {
				continue
			}
			techniques = append(techniques, f.ID+":match-output")
			return mo.Message, techniques
		}
	}

	rawLines := strings.Split(curr, "\n")
	origLineCount := len(rawLines)
	lines := rawLines
	// Non-blank lines the drop/include stages delete. The deletion is
	// reported with a marker below: an include filter that silently keeps
	// only severity lines makes a `git log` look like every commit was
	// about a failure, and the model has no way to know lines are missing.
	omitted := 0

	// 1. Drop patterns
	if len(f.DropPatterns) > 0 {
		filtered := make([]string, 0, len(lines))
		for _, line := range lines {
			drop := false
			for _, dp := range f.DropPatterns {
				if dp.MatchString(line) {
					drop = true
					break
				}
			}
			if drop {
				if strings.TrimSpace(line) != "" {
					omitted++
				}
				continue
			}
			filtered = append(filtered, line)
		}
		lines = filtered
	}

	// 2. Include patterns (severity lines bypass drop if includePatterns specified)
	if len(f.IncludePatterns) > 0 {
		kept := make([]string, 0, len(lines))
		includeOmitted := 0
		for _, line := range lines {
			keep := false
			for _, ip := range f.IncludePatterns {
				if ip.MatchString(line) {
					keep = true
					break
				}
			}
			if !keep && reSeverity.MatchString(line) {
				keep = true
			}
			if keep {
				kept = append(kept, line)
			} else if strings.TrimSpace(line) != "" {
				includeOmitted++
			}
		}
		if len(kept) > 0 {
			lines = kept
			omitted += includeOmitted
			techniques = append(techniques, f.ID+":include")
		}
	}
	if omitted > 0 {
		lines = append(lines, fmt.Sprintf("... (%d lines omitted by %s filter)", omitted, f.ID))
		techniques = append(techniques, f.ID+":omission-marker")
	}

	// 3. Collapse patterns (collapse duplicates matching collapse patterns)
	if len(f.CollapsePatterns) > 0 {
		seen := make(map[string]bool)
		collapsed := make([]string, 0, len(lines))
		for _, line := range lines {
			matchesCollapse := false
			for _, cp := range f.CollapsePatterns {
				if cp.MatchString(line) {
					matchesCollapse = true
					break
				}
			}
			if matchesCollapse {
				key := strings.TrimSpace(line)
				if seen[key] {
					continue
				}
				seen[key] = true
			}
			collapsed = append(collapsed, line)
		}
		lines = collapsed
	}

	// 4. Per-filter deduplicate
	if f.Deduplicate {
		joined := strings.Join(lines, "\n")
		if deduped, did := DeduplicateLines(joined); did {
			lines = strings.Split(deduped, "\n")
			techniques = append(techniques, f.ID+":deduplicate")
		}
	}

	// 5. Line truncation (smart truncation using filter's maxLines or config maxLines)
	effMaxLines := f.MaxLines
	if effMaxLines <= 0 || (maxLinesLimit > 0 && maxLinesLimit < effMaxLines) {
		effMaxLines = maxLinesLimit
	}
	if effMaxLines > 0 && len(lines) > effMaxLines {
		headCount := f.HeadLines
		tailCount := f.TailLines
		if headCount <= 0 {
			headCount = effMaxLines / 2
		}
		if tailCount <= 0 {
			tailCount = effMaxLines / 2
		}
		if headCount+tailCount >= len(lines) {
			headCount = len(lines) / 2
			tailCount = len(lines) - headCount
		}
		// The head and the tail are kept, and the middle is dropped — but the
		// middle is where a single failure line usually sits, and that line is
		// the one the agent needs. Diagnostic lines are recovered instead of
		// dropped, so the marker reports the lines that were really lost.
		head, preserved, tail, dropped := splitForTruncation(lines, headCount, tailCount, f)
		truncMsg := fmt.Sprintf("... (%d lines truncated by %s)", dropped, f.ID)
		result := make([]string, 0, len(head)+len(preserved)+len(tail)+1)
		result = append(result, head...)
		result = append(result, truncMsg)
		result = append(result, preserved...)
		result = append(result, tail...)
		lines = result
		techniques = append(techniques, f.ID+":truncate")
	}

	out := strings.Join(lines, "\n")
	if strings.TrimSpace(out) == "" && f.OnEmpty != "" {
		out = f.OnEmpty
	}

	if len(lines) < origLineCount {
		techniques = append(techniques, f.ID+":filter")
	}

	return out, techniques
}
