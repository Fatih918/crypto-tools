package database

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
)

func TestExperimentRepositoryPostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 3, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	rawID := make([]byte, 16)
	if _, err := rand.Read(rawID); err != nil {
		t.Fatalf("generate experiment ID: %v", err)
	}
	id := hex.EncodeToString(rawID)
	experimentID := id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	plan := experiment.Plan{
		SchemaVersion:      experiment.ExperimentSchemaVersion,
		Fingerprint:        "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Strategy:           backtest.StrategyIdentity{ID: "integration-strategy", Version: 1},
		ImplementationID:   "integration-strategy.v1",
		DatasetFingerprint: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		DatasetCandleCount: 100,
		TrialCount:         2,
		Limits:             experiment.DefaultResourceLimits(),
		Trials: []experiment.Trial{
			{Ordinal: 0, ID: "trial-integration-a", Parameters: []byte(`{"window":10}`), ParameterFingerprint: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc", BacktestInputFingerprint: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"},
			{Ordinal: 1, ID: "trial-integration-b", Parameters: []byte(`{"window":20}`), ParameterFingerprint: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", BacktestInputFingerprint: "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"},
		},
	}
	repository, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatalf("create repository: %v", err)
	}
	if err := repository.Create(ctx, experimentID, plan, now); err != nil {
		t.Fatalf("create experiment: %v", err)
	}
	if err := repository.Create(ctx, experimentID, plan, now); !errors.Is(err, ErrExperimentConflict) {
		t.Fatalf("duplicate create error = %v, want ErrExperimentConflict", err)
	}
	loaded, err := repository.Get(ctx, experimentID)
	if err != nil {
		t.Fatalf("get experiment: %v", err)
	}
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
	if err := repository.AppendEvent(ctx, plan.Trials[0].ID, "succeeded", 2, now.Add(4*time.Minute), "", "", "1111111111111111111111111111111111111111111111111111111111111111"); err != nil {
		t.Fatalf("append succeeded: %v", err)
	}
	if err := repository.AppendEvent(ctx, plan.Trials[0].ID, "failed", 2, now.Add(5*time.Minute), "late_failure", "", ""); !errors.Is(err, ErrInvalidExperimentRecord) {
		t.Fatalf("terminal transition error = %v, want ErrInvalidExperimentRecord", err)
	}
	if err := repository.AppendEvent(ctx, "missing-trial", "running", 1, now.Add(time.Minute), "", "", ""); !errors.Is(err, ErrExperimentTrialNotFound) {
		t.Fatalf("missing trial error = %v, want ErrExperimentTrialNotFound", err)
	}
}

func TestExperimentRepositoryIdempotentSubmissionPostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 3, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	repository, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatalf("create repository: %v", err)
	}
	plan := experiment.Plan{
		SchemaVersion:      experiment.ExperimentSchemaVersion,
		Fingerprint:        strings.Repeat("9", 64),
		Strategy:           backtest.StrategyIdentity{ID: "idempotency-integration", Version: 1},
		ImplementationID:   "idempotency-integration.v1",
		DatasetFingerprint: strings.Repeat("a", 64),
		DatasetCandleCount: 100,
		TrialCount:         1,
		Limits:             experiment.DefaultResourceLimits(),
		Trials: []experiment.Trial{{
			Ordinal: 0, ID: "trial-idempotency-integration",
			Parameters:               []byte(`{"window":10}`),
			ParameterFingerprint:     strings.Repeat("b", 64),
			BacktestInputFingerprint: strings.Repeat("c", 64),
		}},
	}
	now := time.Date(2026, 12, 13, 11, 0, 0, 0, time.UTC)
	firstID := integrationExperimentUUID(t)
	createdID, created, err := repository.CreateIdempotent(ctx, firstID, "integration-idempotency-key", plan, now)
	if err != nil {
		t.Fatalf("create idempotent experiment: %v", err)
	}
	if !created || createdID != firstID {
		t.Fatalf("first submission = (%q, %v), want (%q, true)", createdID, created, firstID)
	}
	retryID := integrationExperimentUUID(t)
	reusedID, created, err := repository.CreateIdempotent(ctx, retryID, "integration-idempotency-key", plan, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("repeat idempotent experiment: %v", err)
	}
	if created || reusedID != firstID {
		t.Fatalf("repeat submission = (%q, %v), want (%q, false)", reusedID, created, firstID)
	}
	changed := plan
	changed.Fingerprint = strings.Repeat("d", 64)
	if _, _, err := repository.CreateIdempotent(ctx, integrationExperimentUUID(t), "integration-idempotency-key", changed, now.Add(2*time.Minute)); !errors.Is(err, ErrExperimentIdempotencyConflict) {
		t.Fatalf("reused key with changed fingerprint error = %v, want ErrExperimentIdempotencyConflict", err)
	}
}

func integrationExperimentUUID(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		t.Fatalf("generate experiment ID: %v", err)
	}
	id := hex.EncodeToString(raw)
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}
