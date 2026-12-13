// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"context"
	"errors"
	"testing"
)

// TestFilesAreScopedToTheirOwner pins the per-key scope on the files table: a
// row is only listed, read or deleted by the key that uploaded it.
func TestFilesAreScopedToTheirOwner(t *testing.T) {
	repo := retentionTestRepo(t)
	ctx := context.Background()

	f := &File{
		ID:        "file-owned-by-a",
		Filename:  "input.jsonl",
		Bytes:     6,
		Purpose:   "batch",
		CreatedAt: 1,
		Content:   []byte("secret"),
		APIKeyID:  "key-a",
	}
	if err := repo.SaveFile(ctx, f); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}

	if _, err := repo.GetFile(ctx, f.ID, "key-a"); err != nil {
		t.Fatalf("owner GetFile: %v", err)
	}
	if got, err := repo.GetFileContent(ctx, f.ID, "key-a"); err != nil || string(got) != "secret" {
		t.Fatalf("owner GetFileContent = %q, %v", got, err)
	}
	if files, err := repo.ListFiles(ctx, "", "key-a"); err != nil || len(files) != 1 {
		t.Fatalf("owner ListFiles = %d files, %v", len(files), err)
	}

	// Another key sees nothing of it and cannot delete it.
	if _, err := repo.GetFile(ctx, f.ID, "key-b"); !errors.Is(err, ErrFileNotFound) {
		t.Errorf("other key GetFile err = %v, want ErrFileNotFound", err)
	}
	if _, err := repo.GetFileContent(ctx, f.ID, "key-b"); !errors.Is(err, ErrFileNotFound) {
		t.Errorf("other key GetFileContent err = %v, want ErrFileNotFound", err)
	}
	if files, err := repo.ListFiles(ctx, "", "key-b"); err != nil || len(files) != 0 {
		t.Errorf("other key ListFiles = %d files, %v; want 0", len(files), err)
	}
	if err := repo.DeleteFile(ctx, f.ID, "key-b"); !errors.Is(err, ErrFileNotFound) {
		t.Errorf("other key DeleteFile err = %v, want ErrFileNotFound", err)
	}
	if err := repo.DeleteFile(ctx, f.ID, "key-a"); err != nil {
		t.Errorf("owner DeleteFile: %v", err)
	}
}
