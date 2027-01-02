// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package tokensaver

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// Substance-safety contract (gateway team RTK A/B, 1 Jan 2027): a filter may
// only rewrite output whose command identifies it, deletions are marked,
// and documents (JSON, file reads) are never rewritten. The A/B shadow
// measured the old content-matching path deleting 90-99% of documents whose
// command could not be resolved.

func TestRTK_UnresolvedCommandLeavesDocumentUntouched(t *testing.T) {
	cfg := DefaultRTKConfig()
	doc := "# Report\n\n" + strings.Repeat("ERROR handling and WARN levels are discussed here in prose.\n", 40)
	log := strings.Repeat("2027-01-01T00:00:00Z INFO service healthy heartbeat ok\n", 300)
	code := "package x\n\n" + strings.Repeat("// --- PASS: mentioned in a comment about tests\n", 100)
	for name, text := range map[string]string{"doc": doc, "log": log, "code": code} {
		got := CompressTextDetailedWithCommand(text, "", cfg).Text
		if got != text {
			t.Errorf("%s: unresolved command rewrote the body (%d -> %d bytes)", name, len(text), len(got))
		}
	}
}

func TestRTK_ReadLikeCommandsLeaveDocumentUntouched(t *testing.T) {
	cfg := DefaultRTKConfig()
	code := "package x\n\n" + strings.Repeat("func handler() { /* error path */ }\n", 400)
	for _, cmd := range []string{"cat internal/x.go", "sed -n 1,400p notes.txt", "head -n 400 x.go", "tail -n 400 x.log"} {
		got := CompressTextDetailedWithCommand(code, cmd, cfg).Text
		if got != code {
			t.Errorf("%s: document read was rewritten (%d -> %d bytes)", cmd, len(code), len(got))
		}
	}
}

func TestRTK_ValidJSONDocumentSurvivesTruncation(t *testing.T) {
	cfg := DefaultRTKConfig()
	var b strings.Builder
	b.WriteString("[\n")
	for i := range 300 {
		sep := ","
		if i == 299 {
			sep = ""
		}
		fmt.Fprintf(&b, "  {\"id\": %d, \"needle\": \"value-%d\"}%s\n", i, i, sep)
	}
	b.WriteString("]\n")
	text := b.String()
	for _, cmd := range []string{"curl -s localhost:20128/api/usage | jq .", "cat data.json", ""} {
		got := CompressTextDetailedWithCommand(text, cmd, cfg).Text
		if got != text {
			t.Fatalf("cmd %q: JSON document rewritten (%d -> %d bytes)", cmd, len(text), len(got))
		}
		if !json.Valid([]byte(got)) || !strings.Contains(got, "value-150") {
			t.Fatalf("cmd %q: JSON needle lost or invalid", cmd)
		}
	}
}

func TestRTK_GitStatusKeepsUntrackedFiles(t *testing.T) {
	cfg := DefaultRTKConfig()
	var b strings.Builder
	b.WriteString("On branch main\nChanges not staged for commit:\n  (use \"git add <file>...\" to update what will be committed)\n\tmodified:   tracked.go\n\nUntracked files:\n  (use \"git add <file>...\" to include in what will be committed)\n")
	for i := range 20 {
		fmt.Fprintf(&b, "\tneedle_untracked_%02d.go\n", i)
	}
	b.WriteString("\nnothing added to commit but untracked files present (use \"git add\" to track)\n")
	got := CompressTextDetailedWithCommand(b.String(), "git status", cfg).Text
	for i := range 20 {
		if !strings.Contains(got, fmt.Sprintf("needle_untracked_%02d.go", i)) {
			t.Errorf("untracked file %d dropped:\n%s", i, got)
		}
	}
	if strings.Contains(got, "\n  (use \"git add") {
		t.Errorf("git advice lines not stripped:\n%s", got)
	}
}

func TestRTK_GitLogOnelineKeepsEveryCommit(t *testing.T) {
	cfg := DefaultRTKConfig()
	var b strings.Builder
	for i := range 20 {
		fmt.Fprintf(&b, "%07x subject number %d about feature work\n", 0x1000000+i, i)
	}
	got := CompressTextDetailedWithCommand(b.String(), "git log --oneline -20", cfg).Text
	for i := range 20 {
		if !strings.Contains(got, fmt.Sprintf("subject number %d", i)) {
			t.Errorf("oneline commit %d dropped:\n%s", i, got)
		}
	}
}

func TestRTK_IncludeDeletionIsMarked(t *testing.T) {
	cfg := DefaultRTKConfig()
	var b strings.Builder
	for i := range 100 {
		fmt.Fprintf(&b, "=== RUN   TestPass%03d\n--- PASS: TestPass%03d (0.00s)\n", i, i)
	}
	b.WriteString("--- FAIL: TestNeedle (0.01s)\n    x_test.go:42: needle failure detail\nFAIL\tpkg\t1.0s\n")
	got := CompressTextDetailedWithCommand(b.String(), "go test ./... -v", cfg).Text
	if !strings.Contains(got, "--- FAIL: TestNeedle") {
		t.Errorf("FAIL needle dropped:\n%s", got)
	}
	if !strings.Contains(got, "lines omitted") {
		t.Errorf("include-pattern deletion is silent, no omission marker:\n%s", truncateForMessage(got))
	}
}

func TestRTK_SkipLinesKeepTheirReason(t *testing.T) {
	cfg := DefaultRTKConfig()
	goOut := strings.Repeat("=== RUN   TestA\n--- PASS: TestA (0.00s)\n", 60) +
		"--- SKIP: TestNeedleSkip (0.00s)\n    x_test.go:9: needle-skip reason\nPASS\nok  \tpkg\t0.5s\n"
	got := CompressTextDetailedWithCommand(goOut, "go test ./... -v", cfg).Text
	if !strings.Contains(got, "--- SKIP: TestNeedleSkip") || !strings.Contains(got, "needle-skip reason") {
		t.Errorf("go SKIP needle lost:\n%s", truncateForMessage(got))
	}

	pyOut := strings.Repeat("test_a.py::test_x PASSED [ 50%]\n", 60) +
		"test_x.py::test_needle_skip SKIPPED (needle-epsilon fixture) [100%]\n" +
		"================ 59 passed, 1 skipped in 1.00s ================\n"
	got = CompressTextDetailedWithCommand(pyOut, "pytest -v", cfg).Text
	if !strings.Contains(got, "SKIPPED (needle-epsilon fixture)") {
		t.Errorf("pytest SKIP needle lost:\n%s", truncateForMessage(got))
	}
}

func TestRTK_MatchOutputDoesNotReplaceSubstance(t *testing.T) {
	cfg := DefaultRTKConfig()
	var vite strings.Builder
	vite.WriteString("vite v6.0.0 building for production...\n")
	for i := range 40 {
		fmt.Fprintf(&vite, "dist/assets/chunk-%02d.js  %d.0 kB | gzip: 3.0 kB\n", i, 10+i)
	}
	vite.WriteString("dist/assets/needle-main.js  902.10 kB | gzip: 300.5 kB\n✓ built in 4.21s\n")
	got := CompressTextDetailedWithCommand(vite.String(), "npm run build", cfg).Text
	if !strings.Contains(got, "902.10 kB") {
		t.Errorf("vite bundle-size needle replaced by matchOutput summary:\n%s", got)
	}

	checkout := "Switched to branch 'feature-x'\nYour branch is behind 'origin/feature-x' by 17 commits, and can be fast-forwarded.\n  (use \"git pull\" to update your local branch)\n" +
		strings.Repeat("hint: additional guidance line that is long enough to pass the minimum size gate for compression\n", 6)
	got = CompressTextDetailedWithCommand(checkout, "git checkout feature-x", cfg).Text
	if !strings.Contains(got, "behind 'origin/feature-x' by 17 commits") {
		t.Errorf("git checkout behind-info needle replaced by matchOutput summary:\n%s", got)
	}
}

func TestRTK_CompoundAndPrecompressedCommandsAreUntouched(t *testing.T) {
	cfg := DefaultRTKConfig()
	body := strings.Repeat("Filesystem      Size  Used Avail Use% Mounted on\n/dev/sda1       100G   50G   50G  50% /\n", 30)
	for _, cmd := range []string{"df -h; du -sh internal/*", "df -h && du -sh internal/*", "rtk git status", "rtk go test ./... -v"} {
		got := CompressTextDetailedWithCommand(body, cmd, cfg).Text
		if got != body {
			t.Errorf("%s: compound/pre-compressed output rewritten (%d -> %d bytes)", cmd, len(body), len(got))
		}
	}
}

func TestRTK_CdPrefixStillResolvesCommand(t *testing.T) {
	cfg := DefaultRTKConfig()
	status := "On branch main\nUntracked files:\n  (use \"git add <file>...\" to include in what will be committed)\n\tneedle_new_file.go\n" +
		strings.Repeat("\tother_untracked_file_with_a_long_name.go\n", 20)
	got := CompressTextDetailedWithCommand(status, "cd ~/workspace/repo && git status", cfg).Text
	if !strings.Contains(got, "needle_new_file.go") {
		t.Errorf("untracked needle lost after cd prefix:\n%s", got)
	}
	if strings.Contains(got, "\n  (use \"git add") {
		t.Errorf("cd-prefixed git status was not filtered at all:\n%s", got)
	}
}

func TestRTK_UnclaimedKnownCommandTruncatesWithMarkerAndKeepsError(t *testing.T) {
	cfg := DefaultRTKConfig()
	var b strings.Builder
	for i := range 600 {
		if i == 300 {
			b.WriteString("2027-01-01 ERROR needle-mid-log database unreachable\n")
			continue
		}
		fmt.Fprintf(&b, "2027-01-01 INFO heartbeat %d ok\n", i)
	}
	got := CompressTextDetailedWithCommand(b.String(), "journalctl -u gateway -n 600", cfg).Text
	if !strings.Contains(got, "needle-mid-log") {
		t.Errorf("mid-log ERROR needle truncated away")
	}
	if !strings.Contains(got, "lines truncated") {
		t.Errorf("unclaimed-command truncation has no marker")
	}
	if len(got) >= len(b.String()) {
		t.Errorf("unclaimed-command output did not shrink")
	}
}

func TestRTK_ReadFileToolIsProtected(t *testing.T) {
	for _, name := range []string{"read_file", "Read_File", "view_file", "search_files", "write_file", "edit_file"} {
		if !isProtectedTool(name) {
			t.Errorf("tool %q is not protected; its document output can be rewritten", name)
		}
	}
}
