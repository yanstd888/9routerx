// 9RouterX — regression tests.
package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/urfave/cli/v2"
)

// TestExportBundleRefusesPlaintext: without a usable ROUTER_MASTER_KEY the
// export must fail before writing any file — a warning is not a control.
func TestExportBundleRefusesPlaintext(t *testing.T) {
	t.Setenv("ROUTER_MASTER_KEY", "")
	out := filepath.Join(t.TempDir(), "bundle.json")
	app := &cli.App{Commands: syncBundleCommands()}
	err := app.Run([]string{"9routerx", "export-bundle", "--out", out})
	if err == nil {
		t.Fatal("export-bundle without master key: want error, got nil")
	}
	if _, statErr := os.Stat(out); !os.IsNotExist(statErr) {
		t.Fatalf("bundle file exists after refused export (stat err = %v)", statErr)
	}
}
