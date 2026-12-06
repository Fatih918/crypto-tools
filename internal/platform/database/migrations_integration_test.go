package database

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"
)

func TestApplyMigrationsPostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool, err := Open(ctx, PoolConfig{
		URL: databaseURL, MaxConns: 5, MinConns: 0, HealthTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()

	// The CI service database is disposable and dedicated to this test.
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire integration test lock connection: %v", err)
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", int64(0x43495054455354)); err != nil {
		conn.Release()
		t.Fatalf("acquire integration test lock: %v", err)
	}
	defer func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer unlockCancel()
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", int64(0x43495054455354))
		conn.Release()
	}()

	if _, err := pool.Exec(ctx, "DROP SCHEMA IF EXISTS cip CASCADE"); err != nil {
		t.Fatalf("reset integration schema: %v", err)
	}

	// Concurrent runners must serialize through the advisory lock.
	const runners = 2
	var wg sync.WaitGroup
	errs := make(chan error, runners)
	for i := 0; i < runners; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- ApplyMigrations(ctx, pool)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ApplyMigrations() error: %v", err)
		}
	}

	migrations, err := loadMigrations()
	if err != nil {
		t.Fatalf("load migrations for ledger assertion: %v", err)
	}
	wantLedgerCount := len(migrations)

	var ledgerCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM cip.schema_migrations").Scan(&ledgerCount); err != nil {
		t.Fatalf("count migration ledger: %v", err)
	}
	if ledgerCount != wantLedgerCount {
		t.Fatalf("migration ledger contains %d rows, want exactly %d", ledgerCount, wantLedgerCount)
	}

	var schemaExists bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name = 'cip')").Scan(&schemaExists); err != nil {
		t.Fatalf("check cip schema: %v", err)
	}
	if !schemaExists {
		t.Fatal("cip schema was not created")
	}

	// A subsequent run must be a no-op and preserve the complete migration ledger.
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("idempotent ApplyMigrations() error: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM cip.schema_migrations").Scan(&ledgerCount); err != nil {
		t.Fatalf("count migration ledger after rerun: %v", err)
	}
	if ledgerCount != wantLedgerCount {
		t.Fatalf("migration ledger contains %d rows after rerun, want exactly %d", ledgerCount, wantLedgerCount)
	}
}
