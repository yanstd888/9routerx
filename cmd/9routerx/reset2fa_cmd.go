// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package main

import (
	"fmt"
	"os"

	"github.com/yanstd888/9routerx/internal/auth"
	"github.com/yanstd888/9routerx/internal/config"
	"github.com/yanstd888/9routerx/internal/db"

	"github.com/urfave/cli/v2"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/term"
)

// readPassword reads the dashboard password without echoing it when stdin is a
// terminal; piped input (automation) keeps the plain scan.
func readPassword(in *os.File) (string, error) {
	if term.IsTerminal(int(in.Fd())) {
		secret, err := term.ReadPassword(int(in.Fd()))
		fmt.Println()
		return string(secret), err
	}
	var password string
	_, err := fmt.Fscanln(in, &password)
	return password, err
}

// totpEnrollmentCleared reports whether a stored "totp" value holds no
// enrollment. A non-object value is never cleared: it is the malformed shape
// that must be repaired, not read as "2FA off".
func totpEnrollmentCleared(v any) bool {
	if v == nil {
		return true
	}
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	if enabled, present := m["enabled"]; present {
		b, ok := enabled.(bool)
		if !ok || b {
			return false
		}
	}
	if secret, present := m["secret"]; present {
		s, ok := secret.(string)
		if !ok || s != "" {
			return false
		}
	}
	switch codes := m["backupCodes"].(type) {
	case nil:
	case []any:
		if len(codes) > 0 {
			return false
		}
	case []string:
		if len(codes) > 0 {
			return false
		}
	default:
		// Present but not a list: malformed, so reset-2fa must repair it.
		return false
	}
	if enrolled, present := m["enrolledAt"]; present {
		s, ok := enrolled.(string)
		if !ok || (s != "" && s != "0001-01-01T00:00:00Z") {
			return false
		}
	}
	return true
}

// newReset2FACommand builds the `9routerx reset-2fa` recovery command: it
// clears the TOTP enrollment after a dashboard-password confirmation, so a
// lost phone is never a permanent lock-out. The command reads the same
// database the gateway runs, and the confirmation is the dashboard password
// itself — an attacker with shell access to the DATA_DIR has the database
// either way.
func newReset2FACommand() *cli.Command {
	return &cli.Command{
		Name:  "reset-2fa",
		Usage: "Clear the dashboard TOTP enrollment (recovery for a lost authenticator)",
		Action: func(cCtx *cli.Context) error {
			cfg := config.LoadConfig()
			database, err := db.OpenDatabase(cfg.DatabasePath)
			if err != nil {
				return fmt.Errorf("open database at %s: %w", cfg.DatabasePath, err)
			}
			defer func() { _ = database.Close() }()
			repo := db.NewRepo(database)

			raw, err := repo.GetSettingsRaw()
			if err != nil {
				return fmt.Errorf("read settings: %w", err)
			}
			hash := ""
			if blob, ok := raw["dashboardPasswordHash"].(string); ok {
				hash = blob
			}
			fmt.Print("Dashboard password: ")
			password, err := readPassword(os.Stdin)
			if err != nil {
				return fmt.Errorf("read password: %w", err)
			}
			if hash == "" {
				// No stored hash: the dashboard is running with the default
				// password, which reset cannot confirm — refuse rather than
				// clear the enrollment for free.
				return fmt.Errorf("no dashboard password hash stored; set INITIAL_PASSWORD or the dashboard password first")
			}
			if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
				return fmt.Errorf("wrong dashboard password — 2FA enrollment left untouched")
			}

			if !totpEnrollmentCleared(raw["totp"]) {
				if err := repo.UpdateSettingsRaw(map[string]any{"totp": auth.TOTPConfig{}}); err != nil {
					return fmt.Errorf("clear enrollment: %w", err)
				}
				stored, err := repo.GetSettingsRaw()
				if err != nil {
					return fmt.Errorf("verify cleared enrollment: %w", err)
				}
				if !totpEnrollmentCleared(stored["totp"]) {
					return fmt.Errorf("clear enrollment: stored TOTP value is still present after write")
				}
				auth.SetTOTPConfig(auth.TOTPConfig{})
				fmt.Println("[OK] TOTP enrollment cleared — log in with the dashboard password and re-enroll.")
				return nil
			}
			fmt.Println("TOTP is not enrolled — nothing to reset.")
			return nil
		},
	}
}

var _ = os.Getenv
