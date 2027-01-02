// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/models"
)

// TestGeminiWebRotateConnectionLeavesAFailedRotationDue pins that a rotation
// which renewed nothing does not move the next due time.
//
// The next due time is the full site interval plus the grace, so recording it
// before the outcome is known would delay the retry by minutes.
func TestGeminiWebRotateConnectionLeavesAFailedRotationDue(t *testing.T) {
	conn := geminiWebRotationTestConn("conn-rotation-failed")
	clearGeminiWebRotationDue(t, conn.ID)
	setGeminiWebRotate(t, geminiWebRotateResult{
		Status:       http.StatusTooManyRequests,
		Cookie:       geminiWebRotationTestOriginal,
		NextInterval: geminiWebRotateDefaultInterval,
	})

	geminiWebRotateConnection(context.Background(), nil, conn)

	if !geminiWebRotationIsDue(conn.ID) {
		t.Error("a rotation that renewed nothing left the connection not due")
	}
}

// TestGeminiWebRotateConnectionLeavesAFailedPersistDue pins that a rotation
// whose new credential could not be stored does not move the next due time.
func TestGeminiWebRotateConnectionLeavesAFailedPersistDue(t *testing.T) {
	conn := geminiWebRotationTestConn("conn-persist-failed")
	clearGeminiWebRotationDue(t, conn.ID)
	setGeminiWebRotate(t, geminiWebRotateResult{
		Status:       http.StatusOK,
		Rotated:      true,
		Cookie:       geminiWebRotationTestRenewed,
		NextInterval: geminiWebRotateDefaultInterval,
	})
	sqlDB, err := db.OpenDatabase(t.TempDir() + "/rotation.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.EnsureCoreSchema(sqlDB); err != nil {
		_ = sqlDB.Close()
		t.Fatal(err)
	}
	repo := db.NewRepo(sqlDB)
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}

	geminiWebRotateConnection(context.Background(), repo, conn)

	if !geminiWebRotationIsDue(conn.ID) {
		t.Error("a credential that could not be stored left the connection not due")
	}
}

// TestGeminiWebRotateConnectionSchedulesAfterTheCredentialIsStored pins that
// a successful renewal is recorded and scheduled.
func TestGeminiWebRotateConnectionSchedulesAfterTheCredentialIsStored(t *testing.T) {
	conn := geminiWebRotationTestConn("conn-rotation-stored")
	clearGeminiWebRotationDue(t, conn.ID)
	setGeminiWebRotate(t, geminiWebRotateResult{
		Status:       http.StatusOK,
		Rotated:      true,
		Cookie:       geminiWebRotationTestRenewed,
		NextInterval: geminiWebRotateDefaultInterval,
	})
	sqlDB, err := db.OpenDatabase(t.TempDir() + "/rotation.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.EnsureCoreSchema(sqlDB); err != nil {
		t.Fatal(err)
	}
	repo := db.NewRepo(sqlDB)
	if err := repo.CreateProviderConnectionFull(
		conn.ID,
		conn.Provider,
		"cookie",
		"rotation-test",
		nil,
		conn.Data,
	); err != nil {
		t.Fatal(err)
	}

	geminiWebRotateConnection(context.Background(), repo, conn)

	if geminiWebRotationIsDue(conn.ID) {
		t.Error("a stored rotation left the connection due")
	}
	stored, err := repo.GetProviderConnectionByID(conn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stored.Data, "new-timestamp") {
		t.Errorf("stored credential = %q, want the renewed timestamp", stored.Data)
	}
}

const (
	geminiWebRotationTestOriginal = "__Secure-1PSID=psid-value; __Secure-1PSIDTS=old-timestamp"
	geminiWebRotationTestRenewed  = "__Secure-1PSID=psid-value; __Secure-1PSIDTS=new-timestamp"
)

func geminiWebRotationTestConn(id string) *models.ProviderConnection {
	return &models.ProviderConnection{
		ID:       id,
		Provider: "gemini-web",
		Data:     `{"apiKey":"` + geminiWebRotationTestOriginal + `"}`,
	}
}

func setGeminiWebRotate(t *testing.T, result geminiWebRotateResult) {
	t.Helper()
	previous := geminiWebRotate
	geminiWebRotate = func(context.Context, *geminiWebSession, string) geminiWebRotateResult {
		return result
	}
	t.Cleanup(func() { geminiWebRotate = previous })
}

func clearGeminiWebRotationDue(t *testing.T, id string) {
	t.Helper()
	geminiWebRotationForget(id)
	t.Cleanup(func() { geminiWebRotationForget(id) })
}
