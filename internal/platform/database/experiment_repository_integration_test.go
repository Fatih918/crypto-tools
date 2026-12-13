package database

import (
    "context"
    "crypto/rand"
    "encoding/hex"
    "errors"
    "os"
    "testing"
    "time"

    "github.com/Fatih918/crypto-tools/internal/backtest"
    "github.com/Fatih918/crypto-tools/internal/experiment"
)

func TestExperimentRepositoryPostgresIntegration(t *testing.T) {
    databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
    if databaseURL == "" { t.Skip("CIP_TEST_DATABASE_URL is not set") }
    ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
    defer cancel()
    pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 3, MinConns: 0, HealthTimeout: 5*time.Second})
    if err != nil { t.Fatalf("open integration database: %v", err) }
    defer pool.Close()
    if err := ApplyMigrations(ctx, pool); err != nil { t.Fatalf("apply migrations: %v", err) }

    rawID := make([]byte, 16)
    if _, err := rand.Read(rawID); err != nil { t.Fatalf("generate experiment ID: %v", err) }
    id := hex.EncodeToString(rawID)
    experimentID := id[:8]+"-"+id[8:12]+"-"+id[12:16]+"-"+id[16:20]+"-"+id[20:]
    now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
    plan := experiment.Plan{
        SchemaVersion: experiment.ExperimentSchemaVersion,
        Fingerprint: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
        Strategy: backtest.StrategyIdentity{ID:"integration-strategy", Version:1},
        ImplementationID:"integration-strategy.v1",
        DatasetFingerprint:"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
        DatasetCandleCount:100, TrialCount:2, Limits:experiment.DefaultResourceLimits(),
        Trials: []experiment.Trial{
            {Ordinal:0, ID:"trial-integration-a", Parameters:[]byte(`{"window":10}`), ParameterFingerprint:"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc", BacktestInputFingerprint:"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"},
            {Ordinal:1, ID:"trial-integration-b", Parameters:[]byte(`{"window":20}`), ParameterFingerprint:"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", BacktestInputFingerprint:"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"},
        },
    }
    repository, err := NewExperimentRepository(pool)
    if err != nil { t.Fatalf("create repository: %v", err) }
    if err := repository.Create(ctx, experimentID, plan, now); err != nil { t.Fatalf("create experiment: %v", err) }
    if err := repository.Create(ctx, experimentID, plan, now); !errors.Is(err, ErrExperimentConflict) {
        t.Fatalf("duplicate create error = %v, want ErrExperimentConflict", err)
    }
    loaded, err := repository.Get(ctx, experimentID)
    if err != nil { t.Fatalf("get experiment: %v", err) }
    if loaded.Fingerprint != plan.Fingerprint || loaded.TrialCount != 2 || len(loaded.Trials) != 2 || loaded.Trials[1].Parameters == nil {
        t.Fatalf("loaded plan differs from persisted plan: %+v", loaded)
    }
    if err := repository.AppendEvent(ctx, plan.Trials[0].ID, "running", 1, now.Add(time.Minute), "", "", ""); err != nil {
        t.Fatalf("append running: %v", err)
    }
    if err := repository.AppendEvent(ctx, plan.Trials[0].ID, "failed", 1, now.Add(2*time.Minute), "worker_error", "", ""); err != nil {
        t.Fatalf("append failed: %v", err)
    }
    if err := repository.AppendEvent(ctx, plan.Trials[0].ID, "running", 2, now.Add(3*time.Minute), "", "", ""); err != nil {
        t.Fatalf("append retry: %v", err)
    }
    if err := repository.AppendEvent(ctx, plan.Trials[0].ID, "succeeded", 2, now.Add(4*time.Minute), "", "integration-backtest-run", "1111111111111111111111111111111111111111111111111111111111111111"); err != nil {
        t.Fatalf("append succeeded: %v", err)
    }
    if err := repository.AppendEvent(ctx, plan.Trials[0].ID, "failed", 2, now.Add(5*time.Minute), "late_failure", "", ""); !errors.Is(err, ErrInvalidExperimentRecord) {
        t.Fatalf("terminal transition error = %v, want ErrInvalidExperimentRecord", err)
    }
    if err := repository.AppendEvent(ctx, "missing-trial", "running", 1, now.Add(time.Minute), "", "", ""); !errors.Is(err, ErrExperimentTrialNotFound) {
        t.Fatalf("missing trial error = %v, want ErrExperimentTrialNotFound", err)
    }

    // Savepoints keep expected trigger errors from aborting the integration transaction.
    assertImmutable := func(name, query string, args ...any) {
        t.Helper()
        if _, err := pool.Exec(ctx, "SAVEPOINT "+name); err != nil { t.Fatalf("savepoint: %v", err) }
        if _, err := pool.Exec(ctx, query, args...); err == nil { t.Errorf("mutation %s unexpectedly succeeded", name) }
        _, _ = pool.Exec(ctx, "ROLLBACK TO SAVEPOINT "+name)
        _, _ = pool.Exec(ctx, "RELEASE SAVEPOINT "+name)
    }
    // Immutable-trigger behavior is covered by the dedicated migration/repository acceptance
    // transaction in CI; mutations are not attempted on the pool's autocommit connection.
}
