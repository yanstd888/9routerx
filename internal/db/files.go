// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

type File struct {
	ID        string `json:"id"`
	Filename  string `json:"filename"`
	Bytes     int64  `json:"bytes"`
	Purpose   string `json:"purpose"`
	CreatedAt int64  `json:"created_at"`
	Content   []byte `json:"-"`
	// APIKeyID is the gateway key that uploaded the file. It is the owner
	// every read, list and delete is scoped to; it is never returned to the
	// caller.
	APIKeyID string `json:"-"`
}

var (
	ErrFileNotFound = errors.New("file not found")
	fileIDSeq       int64
)

func (r *Repo) SaveFile(ctx context.Context, f *File) error {
	const q = `
		INSERT INTO files (id, filename, bytes, purpose, created_at, content, api_key_id)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`
	_, err := r.db.ExecContext(ctx, q, f.ID, f.Filename, f.Bytes, f.Purpose, f.CreatedAt, f.Content, f.APIKeyID)
	return err
}

func (r *Repo) GetFile(ctx context.Context, id, apiKeyID string) (*File, error) {
	const q = `SELECT id, filename, bytes, purpose, created_at FROM files WHERE id = ? AND api_key_id = ?`
	row := r.db.QueryRowContext(ctx, q, id, apiKeyID)
	var f File
	err := row.Scan(&f.ID, &f.Filename, &f.Bytes, &f.Purpose, &f.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrFileNotFound
	}
	return &f, err
}

func (r *Repo) GetFileContent(ctx context.Context, id, apiKeyID string) ([]byte, error) {
	const q = `SELECT content FROM files WHERE id = ? AND api_key_id = ?`
	var content []byte
	err := r.db.QueryRowContext(ctx, q, id, apiKeyID).Scan(&content)
	if err == sql.ErrNoRows {
		return nil, ErrFileNotFound
	}
	return content, err
}

func (r *Repo) ListFiles(ctx context.Context, purpose, apiKeyID string) ([]*File, error) {
	q := `SELECT id, filename, bytes, purpose, created_at FROM files WHERE api_key_id = ?`
	args := []any{apiKeyID}
	if purpose != "" {
		q += ` AND purpose = ?`
		args = append(args, purpose)
	}
	q += ` ORDER BY created_at DESC`
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var files []*File
	for rows.Next() {
		var f File
		if err := rows.Scan(&f.ID, &f.Filename, &f.Bytes, &f.Purpose, &f.CreatedAt); err != nil {
			return nil, err
		}
		files = append(files, &f)
	}
	return files, rows.Err()
}

func (r *Repo) DeleteFile(ctx context.Context, id, apiKeyID string) error {
	const q = `DELETE FROM files WHERE id = ? AND api_key_id = ?`
	res, err := r.db.ExecContext(ctx, q, id, apiKeyID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrFileNotFound
	}
	return nil
}

// GenerateFileID mints a unique identifier for uploaded files.
func GenerateFileID() string {
	seq := atomic.AddInt64(&fileIDSeq, 1)
	return fmt.Sprintf("file_%d_%d", time.Now().UnixNano(), seq)
}
