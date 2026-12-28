package experiment

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type queuedValidationTestJob struct {
	id          string
	availableAt time.Time
}

func isolateValidationQueueClaims(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	rows, err := pool.Query(ctx, "SELECT id::text,available_at FROM cip.compute_jobs WHERE status='queued'")
	if err != nil {
		t.Fatalf("snapshot queued jobs before validation acceptance: %v", err)
	}
	var previous []queuedValidationTestJob
	for rows.Next() {
		var item queuedValidationTestJob
		if err := rows.Scan(&item.id, &item.availableAt); err != nil {
			rows.Close()
			t.Fatalf("scan queued job snapshot: %v", err)
		}
		previous = append(previous, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatalf("iterate queued job snapshot: %v", err)
	}
	rows.Close()
	if _, err := pool.Exec(ctx, "UPDATE cip.compute_jobs SET available_at=NOW()+INTERVAL '1 day' WHERE status='queued'"); err != nil {
		t.Fatalf("isolate validation queue acceptance: %v", err)
	}
	t.Cleanup(func() {
		restoreCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, item := range previous {
			_, _ = pool.Exec(restoreCtx, "UPDATE cip.compute_jobs SET available_at=$2 WHERE id=$1 AND status='queued'", item.id, item.availableAt)
		}
	})
}

func cleanupValidationQueueJobs(t *testing.T, pool *pgxpool.Pool, experimentID string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = pool.Exec(ctx, "UPDATE cip.compute_jobs SET status='failed',lease_owner=NULL,lease_expires_at=NULL,heartbeat_at=NULL,completed_at=NOW(),updated_at=NOW() WHERE correlation_id=$1 AND status IN ('queued','running')", experimentID)
	})
}
