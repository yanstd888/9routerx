// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/yanstd888/9routerx/internal/config"
	"github.com/yanstd888/9routerx/internal/constants"
)

// cliAuthSalt mirrors upstream's CLI_TOKEN_SALT ("9r-cli-auth") in
// src/shared/utils/machineId.js. Upstream truncates the derived token to
// 16 hex chars (64-bit); 9RouterX uses 32 hex chars (128-bit). The only
// in-repo producer is the daemon, which derives through CLIToken, so the
// longer form is self-consistent. An external upstream CLI still deriving
// the 16-char form is accepted only with 9ROUTERX_CLI_TOKEN_LEGACY=1.
const cliAuthSalt = "9r-cli-auth"

// CLIToken returns the local CLI token, deriving it exactly like upstream
// Next (machine-id + cli-secret files under DATA_DIR) so the Go server
// accepts the same x-9r-cli-token the CLI and the Next dashboard use.
// On a persistence failure it returns an empty token: a generated secret
// that was never written would not match on the next call or restart.
func CLIToken() string {
	token, err := CLITokenE()
	if err != nil {
		log.Printf("[auth] CLI token unavailable: %v", err)
		return ""
	}
	return token
}

// CLITokenE is CLIToken with the persistence error exposed to callers that
// can report or otherwise handle it.
func CLITokenE() (string, error) {
	dir := config.ResolveDataDir()
	raw, err := readOrCreateHexFile(filepath.Join(dir, "machine-id"), 16)
	if err != nil {
		return "", err
	}
	secret, err := readOrCreateHexFile(filepath.Join(dir, "auth", "cli-secret"), 32)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(raw + cliAuthSalt + secret))
	return hex.EncodeToString(sum[:])[:32], nil
}

// ValidCLIToken reports whether the presented CLI token matches this
// machine's derived token. Upstream compares against the derived value;
// presence alone must never authenticate, otherwise any remote caller could
// set an arbitrary header value and bypass the login gate.
func ValidCLIToken(provided string) bool {
	if provided == "" {
		return false
	}
	expected, err := CLITokenE()
	if err != nil || expected == "" {
		return false
	}
	if len(provided) == len(expected) {
		return subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) == 1
	}
	// Legacy upstream 16-hex form, only when the operator opts in: while
	// accepted, the effective strength stays 64-bit.
	if os.Getenv("9ROUTERX_CLI_TOKEN_LEGACY") == "1" && len(provided) == 16 {
		return subtle.ConstantTimeCompare([]byte(expected[:16]), []byte(provided)) == 1
	}
	return false
}

// readOrCreateHexFile loads a hex secret file, generating and persisting
// (0600) n random bytes on first use, mirroring upstream's loadRawMachineId
// / loadCliSecret persistence. A generated value is only returned after it
// has been published, and an existing file is never replaced.
func readOrCreateHexFile(path string, n int) (string, error) {
	// At most one retry: after losing the publish race, re-read the winner
	// exactly once. A dangling symlink reports ErrNotExist on read while the
	// link reports ErrExist, so retrying without a bound would loop forever.
	retried := false
	for {
		data, err := os.ReadFile(path)
		switch {
		case err == nil:
			if v := strings.TrimSpace(string(data)); v != "" {
				return v, nil
			}
			return "", fmt.Errorf("read %s: empty secret file; remove it to regenerate", path)
		case !errors.Is(err, fs.ErrNotExist):
			return "", fmt.Errorf("read %s: %w", path, err)
		}
		if retried {
			return "", fmt.Errorf("read %s: published secret is missing or unreadable", path)
		}
		buf := make([]byte, n)
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("generate %s: %w", path, err)
		}
		v := hex.EncodeToString(buf)
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, constants.FilePermDir); err != nil {
			return "", fmt.Errorf("create %s: %w", dir, err)
		}
		// Publish a complete file without replacing an existing one: the caller
		// that loses the link race reads the winner instead of overwriting it.
		tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
		if err != nil {
			return "", fmt.Errorf("stage %s: %w", path, err)
		}
		tmpName := tmp.Name()
		defer func() { _ = os.Remove(tmpName) }()
		if err := tmp.Chmod(constants.FilePermKey); err != nil {
			_ = tmp.Close()
			return "", fmt.Errorf("chmod %s: %w", tmpName, err)
		}
		if _, err := tmp.WriteString(v); err != nil {
			_ = tmp.Close()
			return "", fmt.Errorf("stage %s: %w", path, err)
		}
		if err := tmp.Close(); err != nil {
			return "", fmt.Errorf("stage %s: %w", path, err)
		}
		if err := os.Link(tmpName, path); err != nil {
			if errors.Is(err, fs.ErrExist) {
				retried = true
				continue
			}
			return "", fmt.Errorf("publish %s: %w", path, err)
		}
		return v, nil
	}
}
