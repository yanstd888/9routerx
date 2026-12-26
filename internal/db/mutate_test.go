// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// setupMutateRepo opens a full-schema database, because the transactional
// writers below touch the real kv, settings and providerNodes tables.
func setupMutateRepo(t *testing.T) (*Repo, func()) {
	t.Helper()
	conn, cleanup := setupTestDB(t)
	if err := EnsureCoreSchema(conn); err != nil {
		cleanup()
		t.Fatalf("EnsureCoreSchema: %v", err)
	}
	return NewRepo(conn), cleanup
}

// Two writers merging into the same key must not lose each other's entries:
// that is exactly what a plain read-then-SetKV does once they interleave.
func TestMutateKVMergesEveryConcurrentWriter(t *testing.T) {
	repo, cleanup := setupMutateRepo(t)
	defer cleanup()

	const writers, perWriter = 2, 5
	var wg sync.WaitGroup
	errs := make(chan error, writers*perWriter)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				id := fmt.Sprintf("w%d-%d", w, i)
				err := repo.MutateKV("mutate-test", "ids", func(old string) (string, error) {
					if old == "" {
						return id, nil
					}
					return old + "," + id, nil
				})
				if err != nil {
					errs <- err
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("MutateKV: %v", err)
	}

	kv, err := repo.GetKVScope("mutate-test")
	if err != nil {
		t.Fatalf("GetKVScope: %v", err)
	}
	if got := len(strings.Split(kv["ids"], ",")); got != writers*perWriter {
		t.Fatalf("stored ids = %d, want %d (a lost update means the read-modify-write was not atomic): %q",
			got, writers*perWriter, kv["ids"])
	}
}

// ErrNoChange is how a merge says "nothing new": the row must stay byte-for-byte
// as it was, and the callback must have seen the stored value.
func TestMutateKVErrNoChangeLeavesTheRowAlone(t *testing.T) {
	repo, cleanup := setupMutateRepo(t)
	defer cleanup()

	if err := repo.SetKV("mutate-test", "k", "original"); err != nil {
		t.Fatalf("SetKV: %v", err)
	}
	err := repo.MutateKV("mutate-test", "k", func(old string) (string, error) {
		if old != "original" {
			return "", fmt.Errorf("callback saw %q, want the stored value", old)
		}
		return "", ErrNoChange
	})
	if err != nil {
		t.Fatalf("MutateKV: %v", err)
	}
	kv, err := repo.GetKVScope("mutate-test")
	if err != nil {
		t.Fatalf("GetKVScope: %v", err)
	}
	if kv["k"] != "original" {
		t.Fatalf("stored value = %q, want it untouched after ErrNoChange", kv["k"])
	}
}

// Two operators editing different fields of one node must both survive: a
// read-modify-write outside a transaction lets the later writer put back the
// earlier one's stale copy.
func TestMutateProviderLimitsKeepsBothConcurrentEdits(t *testing.T) {
	repo, cleanup := setupMutateRepo(t)
	defer cleanup()

	ctx := context.Background()
	if _, err := repo.CreateProviderNode("node-mut", "openai-compatible", "Mut", `{}`); err != nil {
		t.Fatalf("CreateProviderNode: %v", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 5; i++ {
			if err := repo.MutateProviderLimits(ctx, "node-mut", func(l *ProviderLimits) error {
				l.RPM = 60
				return nil
			}); err != nil {
				errs <- err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 5; i++ {
			if err := repo.MutateProviderLimits(ctx, "node-mut", func(l *ProviderLimits) error {
				l.TPM = 9000
				return nil
			}); err != nil {
				errs <- err
				return
			}
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("MutateProviderLimits: %v", err)
	}

	limits, err := repo.GetProviderLimits(ctx, "node-mut")
	if err != nil {
		t.Fatalf("GetProviderLimits: %v", err)
	}
	if limits.RPM != 60 || limits.TPM != 9000 {
		t.Fatalf("limits = %+v, want both concurrent edits (rpm 60, tpm 9000) kept", limits)
	}
}

func TestMutateProviderLimitsUnknownNode(t *testing.T) {
	repo, cleanup := setupMutateRepo(t)
	defer cleanup()

	err := repo.MutateProviderLimits(context.Background(), "node-missing", func(*ProviderLimits) error {
		return nil
	})
	if !errors.Is(err, ErrNoSuchProviderNode) {
		t.Fatalf("MutateProviderLimits on a missing node = %v, want ErrNoSuchProviderNode", err)
	}
}

// The merge callback runs on the live settings row under the write lock, so a
// concurrent settings save cannot be written back from a stale copy.
func TestMutateSettingsRawKeepsKeysFromEveryWriter(t *testing.T) {
	repo, cleanup := setupMutateRepo(t)
	defer cleanup()

	if err := repo.UpdateSettingsRaw(map[string]any{"seed": "kept"}); err != nil {
		t.Fatalf("UpdateSettingsRaw: %v", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := repo.MutateSettingsRaw(func(existing map[string]any) error {
			existing["from-a"] = float64(1)
			return nil
		}); err != nil {
			errs <- err
		}
	}()
	go func() {
		defer wg.Done()
		if err := repo.MutateSettingsRaw(func(existing map[string]any) error {
			existing["from-b"] = float64(2)
			return nil
		}); err != nil {
			errs <- err
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("MutateSettingsRaw: %v", err)
	}

	raw, err := repo.GetSettingsRaw()
	if err != nil {
		t.Fatalf("GetSettingsRaw: %v", err)
	}
	if raw["seed"] != "kept" || raw["from-a"] == nil || raw["from-b"] == nil {
		t.Fatalf("settings = %v, want the seed and both concurrent keys", raw)
	}
}
