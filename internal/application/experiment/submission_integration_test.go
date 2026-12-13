package experiment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestExperimentSubmissionPostgresIntegration(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	service, err := NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatalf("create submission service: %v", err)
	}
	plan := submissionPlan(t, 2)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	firstID := submissionUUID(t)
	request := SubmissionRequest{
		ExperimentID: firstID, IdempotencyKey: "submission-integration-" + firstID,
		Plan: plan, CreatedAt: now,
	}
	first, err := service.Submit(context.Background(), request)
	if err != nil {
		t.Fatalf("submit experiment: %v", err)
	}
	if !first.Created || first.ExperimentID != firstID || len(first.TrialJobs) != 2 {
		t.Fatalf("first submission = %+v", first)
	}
	for i, job := range first.TrialJobs {
		if job.JobType != TrialExecuteJobType || job.SchemaVersion != TrialExecuteJobSchema ||
			job.CorrelationID != firstID || job.Payload["experiment_id"] != firstID ||
			job.Payload["trial_id"] != plan.Trials[i].ID {
			t.Fatalf("trial job %d has unexpected reference envelope: %+v", i, job)
		}
	}
	retryRequest := request
	retryRequest.ExperimentID = submissionUUID(t)
	retryRequest.CreatedAt = now.Add(time.Minute)
	retryRequest.Plan.Trials = append([]domain.Trial(nil), plan.Trials...)
	retryRequest.Plan.Trials[0].ID = "caller-tampered-trial-id"
	repeated, err := service.Submit(context.Background(), retryRequest)
	if err != nil {
		t.Fatalf("repeat submission: %v", err)
	}
	if repeated.Created || repeated.ExperimentID != firstID || len(repeated.TrialJobs) != len(first.TrialJobs) {
		t.Fatalf("repeated submission = %+v", repeated)
	}
	for i := range first.TrialJobs {
		if repeated.TrialJobs[i].ID != first.TrialJobs[i].ID {
			t.Fatalf("trial job %d duplicated: first=%s repeat=%s", i, first.TrialJobs[i].ID, repeated.TrialJobs[i].ID)
		}
	}
	var jobCount int
	if err := pool.QueryRow(context.Background(),
		"SELECT COUNT(*) FROM cip.compute_jobs WHERE job_type=$1 AND correlation_id=$2",
		TrialExecuteJobType, firstID,
	).Scan(&jobCount); err != nil {
		t.Fatalf("count dispatched trial jobs: %v", err)
	}
	if jobCount != 2 {
		t.Fatalf("persisted trial job count = %d, want 2", jobCount)
	}
	changed := plan
	changed.Fingerprint = strings.Repeat("f", 64)
	conflictRequest := request
	conflictRequest.ExperimentID = submissionUUID(t)
	conflictRequest.Plan = changed
	if _, err := service.Submit(context.Background(), conflictRequest); !errors.Is(err, database.ErrExperimentIdempotencyConflict) {
		t.Fatalf("changed plan with reused key error = %v, want idempotency conflict", err)
	}
}

func TestExperimentSubmissionQueueCapacityRollsBackAtomically(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	// A one-job capacity guarantees rejection for a two-trial submission,
	// regardless of concurrent integration tests changing global queue depth.
	service, err := NewSubmissionService(pool, 1)
	if err != nil {
		t.Fatalf("create submission service: %v", err)
	}
	plan := submissionPlan(t, 2)
	experimentID := submissionUUID(t)
	key := "queue-capacity-integration-" + experimentID
	_, err = service.Submit(context.Background(), SubmissionRequest{
		ExperimentID: experimentID, IdempotencyKey: key, Plan: plan,
		CreatedAt: time.Date(2026, 12, 13, 13, 0, 0, 0, time.UTC),
	})
	if !errors.Is(err, jobs.ErrQueueFull) {
		t.Fatalf("submission error = %v, want ErrQueueFull", err)
	}
	var experiments, idempotencyKeys, trialJobs int
	if err := pool.QueryRow(context.Background(),
		"SELECT COUNT(*) FROM cip.experiments WHERE experiment_id=$1", experimentID,
	).Scan(&experiments); err != nil {
		t.Fatalf("count experiments: %v", err)
	}
	if err := pool.QueryRow(context.Background(),
		"SELECT COUNT(*) FROM cip.experiment_submission_keys WHERE idempotency_key=$1", key,
	).Scan(&idempotencyKeys); err != nil {
		t.Fatalf("count idempotency keys: %v", err)
	}
	if err := pool.QueryRow(context.Background(),
		"SELECT COUNT(*) FROM cip.compute_jobs WHERE correlation_id=$1", experimentID,
	).Scan(&trialJobs); err != nil {
		t.Fatalf("count trial jobs: %v", err)
	}
	if experiments != 0 || idempotencyKeys != 0 || trialJobs != 0 {
		t.Fatalf("partial admission persisted: experiments=%d idempotency_keys=%d trial_jobs=%d", experiments, idempotencyKeys, trialJobs)
	}
}

func openExperimentSubmissionDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	databaseURL := strings.TrimSpace(os.Getenv("CIP_TEST_DATABASE_URL"))
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, database.PoolConfig{
		URL: databaseURL, MaxConns: 4, MinConns: 0, HealthTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	t.Cleanup(pool.Close)

	// Serialize database-backed experiment tests with internal/jobs integration
	// tests, which truncate cip.compute_jobs while holding this same session lock.
	const integrationLockID int64 = 0x43495054455354
	lockConn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire experiment integration lock connection: %v", err)
	}
	if _, err := lockConn.Exec(ctx, "SELECT pg_advisory_lock($1)", integrationLockID); err != nil {
		lockConn.Release()
		t.Fatalf("acquire experiment integration lock: %v", err)
	}
	t.Cleanup(func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer unlockCancel()
		_, _ = lockConn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", integrationLockID)
		lockConn.Release()
	})

	if err := database.ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	return pool
}

func submissionPlan(t *testing.T, trialCount int) domain.Plan {
	t.Helper()
	trials := make([]domain.Trial, trialCount)
	for i := range trials {
		trials[i] = domain.Trial{
			Ordinal: i, ID: "trial-" + submissionUUID(t),
			Parameters:               []byte(fmt.Sprintf(`{"window":%d}`, 10+i)),
			ParameterFingerprint:     submissionHash(t),
			BacktestInputFingerprint: submissionHash(t),
		}
	}
	return domain.Plan{
		SchemaVersion:      domain.ExperimentSchemaVersion,
		Fingerprint:        submissionHash(t),
		Strategy:           structStrategyIdentity(),
		ImplementationID:   "integration-strategy.v1",
		DatasetFingerprint: submissionHash(t),
		DatasetCandleCount: 100,
		TrialCount:         trialCount,
		Limits:             domain.DefaultResourceLimits(),
		Trials:             trials,
	}
}

func structStrategyIdentity() backtest.StrategyIdentity {
	return backtest.StrategyIdentity{ID: "integration-strategy", Version: 1}
}

func submissionUUID(t *testing.T) string {
	t.Helper()
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		t.Fatalf("generate UUID: %v", err)
	}
	encoded := hex.EncodeToString(value)
	return encoded[:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:]
}

func submissionHash(t *testing.T) string {
	t.Helper()
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		t.Fatalf("generate fingerprint: %v", err)
	}
	return hex.EncodeToString(value)
}
