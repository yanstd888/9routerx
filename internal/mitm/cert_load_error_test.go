// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package mitm

import (
	"os"
	"strings"
	"testing"
)

// TestEnsureRootCAKeepsUnreadableCA pins that a CA which exists but cannot be
// parsed is reported, not silently regenerated: overwriting it would break
// every client that already trusts it and invalidate the cached leaves.
func TestEnsureRootCAKeepsUnreadableCA(t *testing.T) {
	base := t.TempDir()
	if err := ensureMITMDir(base); err != nil {
		t.Fatal(err)
	}
	certPath, keyPath := rootCAPaths(base)
	const corruptCert = "-----BEGIN CERTIFICATE-----\nnot a certificate\n-----END CERTIFICATE-----\n"
	const corruptKey = "-----BEGIN PRIVATE KEY-----\nnot a key\n-----END PRIVATE KEY-----\n"
	if err := os.WriteFile(certPath, []byte(corruptCert), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, []byte(corruptKey), 0600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := EnsureRootCA(base); err == nil {
		t.Fatal("EnsureRootCA regenerated over an unreadable CA instead of failing")
	}

	gotCert, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	gotKey, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotCert) != corruptCert || string(gotKey) != corruptKey {
		t.Fatalf("CA files were rewritten: cert=%q key starts %q", gotCert, strings.SplitN(string(gotKey), "\n", 2)[0])
	}
}
