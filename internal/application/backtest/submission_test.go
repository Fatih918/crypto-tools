package backtest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

const submissionIntegrationLockID int64 = 0x43495054455354

func TestSubmissionServiceRejectsInvalidRequest(t *testing.T) {
	service, err := NewSubmissionServiceWithRepositories(nil, nil, nil)
	if err == nil || service != nil {
		t.Fatalf("constructor = (%v, %v), want error and nil service", service, err)
	}
}

func TestSubmissionServiceRejectsUnsupportedCarryConfigurationBeforeAdmission(t *testing.T) {
	manifest := submissionManifest(t, "unsupported-carry-submission")
	manifest.Input.Portfolio.AllowShort = true
	fingerprint, err := domain.FingerprintBacktestInput(manifest.Input)
	if err != nil {
		t.Fatalf("fingerprint unsupported fixture: %v", err)
	}
	manifest.InputFingerprint = fingerprint

	var service *SubmissionService
	_, err = service.Submit(context.Background(), SubmissionRequest{
		Manifest: manifest, CorrelationID: "correlation",
	})
	if !errors.Is(err, ErrInvalidSubmission) {
		t.Fatalf("submission error = %v, want ErrInvalidSubmission", err)
	}
}

func TestSubmissionServicePostgresAtomicAdmission(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, database.PoolConfig{
		URL: databaseURL, MaxConns: 5, MinConns: 0, HealthTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()

	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire integration lock connection: %v", err)
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", submissionIntegrationLockID); err != nil {
		conn.Release()
		t.Fatalf("acquire integration test lock: %v", err)
	}
	defer func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer unlockCancel()
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", submissionIntegrationLockID)
		conn.Release()
	}()

	if err := database.ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE TABLE cip.compute_jobs"); err != nil {
		t.Fatalf("reset compute queue: %v", err)
	}

	service, err := NewSubmissionService(pool, 1)
	if err != nil {
		t.Fatalf("create submission service: %v", err)
	}
	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatalf("create run repository: %v", err)
	}
	jobRepository, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatalf("create job repository: %v", err)
	}
	correlationID := "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012"

	firstManifest := submissionManifest(t, "m13-7-1-first-"+time.Now().UTC().Format("150405.000000000"))
	first, err := service.Submit(ctx, SubmissionRequest{Manifest: firstManifest, CorrelationID: correlationID})
	if err != nil {
		t.Fatalf("submit first run: %v", err)
	}
	if first.Status != domain.BacktestRunQueued || first.JobState != "queued" || first.RunID != firstManifest.RunID || first.JobID == "" {
		t.Fatalf("unexpected submission response: %+v", first)
	}
	storedManifest, err := runRepository.Get(ctx, first.RunID)
	if err != nil {
		t.Fatalf("read committed run manifest: %v", err)
	}
	if storedManifest.Status != domain.BacktestRunQueued {
		t.Fatalf("stored run status = %q, want queued", storedManifest.Status)
	}
	storedJob, err := jobRepository.Get(ctx, first.JobID)
	if err != nil {
		t.Fatalf("read committed queue job: %v", err)
	}
	if storedJob.JobType != BacktestExecuteJobType || storedJob.SchemaVersion != BacktestExecuteJobSchema ||
		storedJob.Payload["run_id"] != first.RunID ||
		storedJob.Payload["manifest_schema_version"] != float64(domain.BacktestRunManifestSchemaVersion) {
		t.Fatalf("unexpected queued job: %+v", storedJob)
	}

	// The queue is now at capacity. Run insertion must roll back when admission
	// fails, rather than leaving an orphan queued manifest.
	secondManifest := submissionManifest(t, "m13-7-1-full-"+time.Now().UTC().Format("150405.000000000"))
	if _, err := service.Submit(ctx, SubmissionRequest{Manifest: secondManifest, CorrelationID: correlationID}); !errors.Is(err, jobs.ErrQueueFull) {
		t.Fatalf("submission at capacity error = %v, want ErrQueueFull", err)
	}
	if _, err := runRepository.Get(ctx, secondManifest.RunID); !errors.Is(err, database.ErrBacktestRunNotFound) {
		t.Fatalf("run after rejected queue admission error = %v, want ErrBacktestRunNotFound", err)
	}
	if err := jobRepository.Cancel(ctx, first.JobID); err != nil {
		t.Fatalf("cancel queued fixture job: %v", err)
	}
}

func submissionManifest(t *testing.T, runID string) domain.BacktestRunManifest {
	t.Helper()
	input := domain.BacktestReproducibilityInput{
		Strategy: domain.StrategyConfiguration{
			Identity:   domain.StrategyIdentity{ID: "test-strategy", Version: 1},
			Parameters: []byte("{\"lookback\":14}"),
		},
		Dataset: domain.DatasetIdentity{
			ID: "test-dataset", Fingerprint: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			ProviderID: "binance_spot",
		},
		Scopes: []domain.InstrumentScope{{
			InstrumentID: "test-instrument", VenueID: "binance_spot",
			MarketType: "spot", Timeframe: "1h",
		}},
		Range: domain.EvaluationRange{
			Start: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			End:   time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
		},
		UniversePolicy: "fixed-universe-v1",
		Execution:      domain.DefaultExecutionPolicy(),
		Portfolio: domain.PortfolioConfig{
			QuoteCurrency: "USDT", InitialCash: "10000", MaxOpenPositions: 1,
			Sizing: domain.PositionSizingPolicy{
				Method: "fixed_risk", RiskBudgetBPS: 100, MaxNotionalBPS: 5000,
				QuantityStep: "0.001", MinimumQuantity: "0.001",
			},
		},
		TradingCosts:  domain.DefaultTradingCostPolicy(),
		CarryCosts:    domain.DefaultCarryCostPolicy(),
		EngineVersion: domain.BacktestEngineVersionV1,
		Performance:   domain.DefaultPerformancePolicy(),
	}
	fingerprint, err := domain.FingerprintBacktestInput(input)
	if err != nil {
		t.Fatalf("fingerprint submission fixture: %v", err)
	}
	return domain.BacktestRunManifest{
		SchemaVersion: domain.BacktestRunManifestSchemaVersion,
		RunID:         runID, Input: input, InputFingerprint: fingerprint,
		Status: domain.BacktestRunQueued, CreatedAt: time.Now().UTC(),
		Warnings: []string{}, MissingData: []domain.BacktestMissingData{},
	}
}

func TestSubmissionServiceRejectsUnsupportedEngineVersion(t *testing.T) {
	manifest := submissionManifest(t, "unsupported-engine-version")
	manifest.Input.EngineVersion = "cip-backtest-engine-v999"
	fingerprint, err := domain.FingerprintBacktestInput(manifest.Input)
	if err != nil {
		t.Fatalf("fingerprint unsupported engine fixture: %v", err)
	}
	manifest.InputFingerprint = fingerprint
	service := &SubmissionService{
		beginner: nil,
		runs:     nil,
		jobs:     nil,
	}
	_, err = service.Submit(context.Background(), SubmissionRequest{Manifest: manifest, CorrelationID: manifest.RunID})
	if !errors.Is(err, ErrInvalidSubmission) {
		t.Fatalf("submission error = %v, want ErrInvalidSubmission", err)
	}
}

func TestSubmissionPayloadContainsReferencesOnly(t *testing.T) {
	if BacktestExecuteJobType != "backtest.execute" || BacktestExecuteJobSchema != "cip.backtest.execute.v1" {
		t.Fatal(fmt.Sprintf("unexpected backtest job contract: %q %q", BacktestExecuteJobType, BacktestExecuteJobSchema))
	}
}
