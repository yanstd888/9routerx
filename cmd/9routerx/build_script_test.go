// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package main

import (
	"os"
	"strings"
	"testing"
)

// build.sh may only run a bun it can trust: PATH, an explicit BUN override, or
// the user's own ~/.bun install. A shared temp directory is writable by any
// local user, so executing a binary from there runs their code as the builder.
func TestBuildScriptDoesNotRunBunFromSharedTemp(t *testing.T) {
	script, err := os.ReadFile("../../build.sh")
	if err != nil {
		t.Fatalf("read build.sh: %v", err)
	}
	for _, line := range strings.Split(string(script), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.Contains(trimmed, "/tmp/") {
			t.Errorf("build.sh must not execute from a shared temp path: %s", trimmed)
		}
	}
}
