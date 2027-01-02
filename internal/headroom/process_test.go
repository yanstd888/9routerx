// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package headroom

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Finding 217: a fresh machine has no headroom binary, so requiring it made
// the install that would bootstrap it impossible.
func TestInstallHeadroomExtrasWithoutBinary(t *testing.T) {
	if FindPython310(context.Background()) == "" {
		t.Skip("no python >= 3.10 on this machine")
	}
	if FindHeadroomBinary(context.Background()) != "" {
		t.Skip("headroom binary installed on this machine")
	}
	orig := runPipFn
	t.Cleanup(func() { runPipFn = orig })
	var gotArgs []string
	runPipFn = func(_, _ string, args []string) (int, error) {
		gotArgs = args
		return 0, nil
	}
	if _, err := InstallHeadroomExtras(t.TempDir(), []string{"code"}); err != nil {
		if errors.Is(err, ErrNotInstalled) {
			t.Fatalf("install refused without headroom binary: %v", err)
		}
		t.Fatalf("InstallHeadroomExtras: %v", err)
	}
	want := "-m pip install --upgrade headroom-ai[proxy,code]"
	if got := strings.Join(gotArgs, " "); got != want {
		t.Fatalf("pip args = %q, want %q", got, want)
	}
}
