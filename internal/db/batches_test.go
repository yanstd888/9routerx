// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"context"
	"testing"
)

// TestListBatchesClampsThePageSize pins the upper bound on a page: the limit
// comes from a query parameter, and one request must not materialise the whole
// batches table in memory.
func TestListBatchesClampsThePageSize(t *testing.T) {
	repo := retentionTestRepo(t)
	ctx := context.Background()
	for i := range 150 {
		if _, err := repo.CreateBatch(ctx, "file", "/v1/chat/completions", "24h", nil, "key-a"); err != nil {
			t.Fatalf("CreateBatch %d: %v", i, err)
		}
	}

	batches, err := repo.ListBatches(ctx, BatchFilter{Limit: 1 << 30, APIKeyID: "key-a"})
	if err != nil {
		t.Fatalf("ListBatches: %v", err)
	}
	if len(batches) > 100 {
		t.Fatalf("ListBatches returned %d rows for an unbounded limit; the page size must be clamped", len(batches))
	}
	if len(batches) == 0 {
		t.Fatal("ListBatches returned no rows")
	}
}
