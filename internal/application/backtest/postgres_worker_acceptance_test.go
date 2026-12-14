package backtest

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	exportapp "github.com/Fatih918/crypto-tools/internal/application/export"
	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	exportdomain "github.com/Fatih918/crypto-tools/internal/backtest/export"
	"github.com/Fatih918/crypto-tools/internal/backtest/export/storage"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/workerprotocol"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
	"github.com/jackc/pgx/v5/pgxpool"
)

type acceptanceUnusedExecutor struct{}

func (acceptanceUnusedExecutor) Execute(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
	return workerprotocol.JobResult{}, errors.New("generic executor must not receive managed backtest jobs")
}

type acceptanceRetryOnceStrategy struct {
	identity domain.StrategyIdentity
	mu       sync.Mutex
	calls    int
}

func (s *acceptanceRetryOnceStrategy) Identity() domain.StrategyIdentity { return s.identity }

func (s *acceptanceRetryOnceStrategy) Execute(ctx context.Context, _ StrategyExecutionInput) ([]domain.PortfolioSignal, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.calls == 1 {
		return nil, errors.New("deterministic first-attempt failure")
	}
	return []domain.PortfolioSignal{}, nil
}

func TestPostgresBacktestWorkerEndToEndAcceptance(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, database.PoolConfig{
		URL: databaseURL, MaxConns: 10, MinConns: 0, HealthTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()

	lockConn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire integration lock connection: %v", err)
	}
	if _, err := lockConn.Exec(ctx, "SELECT pg_advisory_lock($1)", submissionIntegrationLockID); err != nil {
		lockConn.Release()
		t.Fatalf("acquire integration test lock: %v", err)
	}
	defer func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer unlockCancel()
		_, _ = lockConn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", submissionIntegrationLockID)
		lockConn.Release()
	}()
	if err := database.ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE TABLE cip.compute_jobs"); err != nil {
		t.Fatalf("reset dedicated integration queue: %v", err)
	}

	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatalf("create run repository: %v", err)
	}
	jobRepository, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatalf("create job repository: %v", err)
	}
	resultRepository, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		t.Fatalf("create result repository: %v", err)
	}
	submitter, err := NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatalf("create submission service: %v", err)
	}
	startFinalizer, err := NewStartFinalizationService(pool)
	if err != nil {
		t.Fatalf("create start finalizer: %v", err)
	}
	successFinalizer, err := NewSuccessFinalizationService(pool)
	if err != nil {
		t.Fatalf("create success finalizer: %v", err)
	}
	failureFinalizer, err := NewFailureFinalizationService(pool)
	if err != nil {
		t.Fatalf("create failure finalizer: %v", err)
	}

	providerID, scope, start, end, observations := insertAcceptanceMarketFixture(t, ctx, pool)
	expectedSnapshot, err := BuildDatasetSnapshot(providerID, []domain.InstrumentScope{scope},
		domain.EvaluationRange{Start: start, End: end}, observations)
	if err != nil {
		t.Fatalf("build expected fixture snapshot: %v", err)
	}
	baseManifest := datasetResolverManifest(t, providerID, expectedSnapshot.Fingerprint, scope, start, end)
	baseManifest.RunID = acceptanceRunID()
	baseManifest.CreatedAt = time.Now().UTC().Truncate(time.Microsecond)
	baseManifest.InputFingerprint, err = domain.FingerprintBacktestInput(baseManifest.Input)
	if err != nil {
		t.Fatalf("fingerprint base manifest: %v", err)
	}

	manifestFor := func(strategyID string) domain.BacktestRunManifest {
		t.Helper()
		manifest := baseManifest
		manifest.RunID = acceptanceRunID()
		manifest.Input.Strategy.Identity = domain.StrategyIdentity{ID: strategyID, Version: 1}
		fingerprint, fingerprintErr := domain.FingerprintBacktestInput(manifest.Input)
		if fingerprintErr != nil {
			t.Fatalf("fingerprint %s manifest: %v", strategyID, fingerprintErr)
		}
		manifest.InputFingerprint = fingerprint
		return manifest
	}

	successManifest := manifestFor("acceptance-success")
	retryManifest := manifestFor("acceptance-retry-once")
	failureManifest := manifestFor("acceptance-unknown-strategy")

	submit := func(manifest domain.BacktestRunManifest, maxAttempts int) Submission {
		t.Helper()
		submission, submitErr := submitter.Submit(ctx, SubmissionRequest{
			Manifest: manifest, CorrelationID: manifest.RunID, MaxAttempts: maxAttempts,
		})
		if submitErr != nil {
			t.Fatalf("submit %s: %v", manifest.RunID, submitErr)
		}
		if submission.Status != domain.BacktestRunQueued || submission.JobState != "queued" {
			t.Fatalf("unexpected submission state: %+v", submission)
		}
		return submission
	}
	successSubmission := submit(successManifest, 1)
	retrySubmission := submit(retryManifest, 2)
	failureSubmission := submit(failureManifest, 1)

	// Duplicate run submission must not create a second queue job.
	if _, err := submitter.Submit(ctx, SubmissionRequest{
		Manifest: successManifest, CorrelationID: successManifest.RunID,
	}); err == nil {
		t.Fatal("duplicate run ID submission unexpectedly succeeded")
	}
	var duplicateJobs int
	if err := pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM cip.compute_jobs WHERE job_type=$1 AND idempotency_key=$2",
		BacktestExecuteJobType, BacktestExecuteIdempotencyNS+successManifest.RunID,
	).Scan(&duplicateJobs); err != nil {
		t.Fatalf("count idempotent queue entries: %v", err)
	}
	if duplicateJobs != 1 {
		t.Fatalf("duplicate submission created %d queue jobs, want 1", duplicateJobs)
	}

	resolver, err := NewPostgresDatasetResolverWithConfig(pool, PostgresDatasetResolverConfig{MaxCandles: 50_000})
	if err != nil {
		t.Fatalf("create PostgreSQL dataset resolver: %v", err)
	}
	registry := NewStrategyExecutorRegistry()
	if err := registry.Register(executionStrategyStub{identity: successManifest.Input.Strategy.Identity, signals: []domain.PortfolioSignal{}}); err != nil {
		t.Fatalf("register deterministic success strategy: %v", err)
	}
	retryStrategy := &acceptanceRetryOnceStrategy{identity: retryManifest.Input.Strategy.Identity}
	if err := registry.Register(retryStrategy); err != nil {
		t.Fatalf("register retry-once strategy: %v", err)
	}
	pipeline, err := NewExecutionPipeline(runRepository, resolver, registry)
	if err != nil {
		t.Fatalf("create real execution pipeline: %v", err)
	}
	handler, err := NewManagedHandler(pipeline, startFinalizer, successFinalizer, failureFinalizer)
	if err != nil {
		t.Fatalf("create managed backtest handler: %v", err)
	}
	supervisor, err := workersupervisor.New(jobRepository, acceptanceUnusedExecutor{}, workersupervisor.Config{
		WorkerID: "m13-7-5-acceptance-worker", LeaseDuration: 5 * time.Second,
		HeartbeatInterval: 500 * time.Millisecond, PollInterval: 10 * time.Millisecond,
		RetryDelay: 20 * time.Millisecond,
		ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{
			BacktestExecuteJobType: handler,
		},
	})
	if err != nil {
		t.Fatalf("create real worker supervisor: %v", err)
	}

	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan error, 1)
	go func() { workerDone <- supervisor.Run(workerCtx) }()

	waitForTerminal := func(jobID string) jobs.Job {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			job, getErr := jobRepository.Get(ctx, jobID)
			if getErr == nil && (job.Status == "succeeded" || job.Status == "failed" || job.Status == "cancelled") {
				return job
			}
			select {
			case workerErr := <-workerDone:
				stopWorker()
				t.Fatalf("worker supervisor stopped before job %s finalized: %v", jobID, workerErr)
			case <-time.After(20 * time.Millisecond):
			}
		}
		stopWorker()
		t.Fatalf("timed out waiting for job %s to become terminal", jobID)
		return jobs.Job{}
	}

	successJob := waitForTerminal(successSubmission.JobID)
	retryJob := waitForTerminal(retrySubmission.JobID)
	failureJob := waitForTerminal(failureSubmission.JobID)
	stopWorker()
	select {
	case workerErr := <-workerDone:
		if workerErr != nil {
			t.Fatalf("worker supervisor shutdown: %v", workerErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("worker supervisor did not stop after context cancellation")
	}

	if successJob.Status != "succeeded" || successJob.Attempts != 1 {
		t.Fatalf("success queue state = %+v", successJob)
	}
	if retryJob.Status != "succeeded" || retryJob.Attempts != 2 || retryStrategy.calls != 2 {
		t.Fatalf("retry queue state = %+v, strategy calls = %d", retryJob, retryStrategy.calls)
	}
	if failureJob.Status != "failed" || failureJob.Attempts != 1 {
		t.Fatalf("unknown strategy queue state = %+v", failureJob)
	}

	for _, expected := range []struct {
		runID string
		state domain.BacktestRunStatus
	}{
		{successManifest.RunID, domain.BacktestRunSucceeded},
		{retryManifest.RunID, domain.BacktestRunSucceeded},
		{failureManifest.RunID, domain.BacktestRunFailed},
	} {
		run, getErr := runRepository.Get(ctx, expected.runID)
		if getErr != nil {
			t.Fatalf("read run %s: %v", expected.runID, getErr)
		}
		if run.Status != expected.state {
			t.Fatalf("run %s status = %q, want %q", expected.runID, run.Status, expected.state)
		}
		if run.InputFingerprint == "" || run.Input.Dataset.Fingerprint != expectedSnapshot.Fingerprint {
			t.Fatalf("run %s lost reproducibility fingerprints: %+v", expected.runID, run)
		}
		var lifecycleEvents int
		if err := pool.QueryRow(ctx,
			"SELECT COUNT(*) FROM cip.backtest_run_events WHERE run_id=$1", expected.runID,
		).Scan(&lifecycleEvents); err != nil {
			t.Fatalf("count run %s lifecycle events: %v", expected.runID, err)
		}
		wantEvents := 3
		if expected.state == domain.BacktestRunFailed {
			wantEvents = 3
		}
		if lifecycleEvents != wantEvents {
			t.Fatalf("run %s has %d lifecycle events, want %d", expected.runID, lifecycleEvents, wantEvents)
		}
	}

	summary, err := resultRepository.ReadSummary(ctx, successManifest.RunID)
	if err != nil {
		t.Fatalf("read persisted result summary: %v", err)
	}
	if summary.ResultFingerprint == "" || summary.EquityPointCount == 0 {
		t.Fatalf("persisted result summary is incomplete: %+v", summary)
	}
	persistedSimulation, _, err := resultRepository.Get(ctx, successManifest.RunID)
	if err != nil {
		t.Fatalf("reconstruct and verify persisted result digest: %v", err)
	}
	if persistedSimulation.DatasetFingerprint != successManifest.Input.Dataset.Fingerprint {
		t.Fatalf("reconstructed result dataset fingerprint = %q, want %q",
			persistedSimulation.DatasetFingerprint, successManifest.Input.Dataset.Fingerprint)
	}
	if _, err := resultRepository.ReadSummary(ctx, retryManifest.RunID); err != nil {
		t.Fatalf("read result from successful retry: %v", err)
	}
	if _, err := resultRepository.ReadSummary(ctx, failureManifest.RunID); !errors.Is(err, database.ErrBacktestResultNotFound) {
		t.Fatalf("failed run result lookup = %v, want ErrBacktestResultNotFound", err)
	}

	// Exercise the real XLSX export submission, PostgreSQL queue, managed worker,
	// Python streaming process, durable artifact store, and atomic publication.
	exportSubmitter, err := exportapp.NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatalf("create XLSX export submission service: %v", err)
	}
	exportSubmission, err := exportSubmitter.Submit(ctx, exportapp.SubmissionRequest{
		RunID: successManifest.RunID, ExportSchemaVersion: exportapp.XLSXExportSchemaVersion,
		CorrelationID: successManifest.RunID, MaxAttempts: 1,
	})
	if err != nil {
		t.Fatalf("submit XLSX export: %v", err)
	}
	pythonWorkingDir, err := filepath.Abs("../../../workers/python")
	if err != nil {
		t.Fatalf("resolve Python worker directory: %v", err)
	}
	pythonExecutable := os.Getenv("CIP_PYTHON_EXECUTABLE")
	if pythonExecutable == "" {
		pythonExecutable = "python3"
	}
	stagingDir := filepath.Join(t.TempDir(), "staging")
	storageDir := filepath.Join(t.TempDir(), "artifacts")
	exportHandler, err := exportapp.NewManagedHandler(pool, exportapp.ManagedHandlerConfig{
		PythonExecutable: pythonExecutable,
		WorkingDir:       pythonWorkingDir,
		PythonSourceDir:  filepath.Join(pythonWorkingDir, "src"),
		StagingDir:       stagingDir,
		StorageRoot:      storageDir,
		MaxArtifactBytes: 16 * 1024 * 1024,
	})
	if err != nil {
		t.Fatalf("create XLSX export managed handler: %v", err)
	}
	exportSupervisor, err := workersupervisor.New(jobRepository, acceptanceUnusedExecutor{}, workersupervisor.Config{
		WorkerID: "m13-8-6-7-export-acceptance-worker", LeaseDuration: 10 * time.Second,
		HeartbeatInterval: time.Second, PollInterval: 10 * time.Millisecond,
		RetryDelay: 20 * time.Millisecond,
		ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{
			exportapp.XLSXExportJobType: exportHandler,
		},
	})
	if err != nil {
		t.Fatalf("create XLSX export worker supervisor: %v", err)
	}
	exportWorkerCtx, stopExportWorker := context.WithCancel(ctx)
	exportWorkerDone := make(chan error, 1)
	go func() { exportWorkerDone <- exportSupervisor.Run(exportWorkerCtx) }()
	exportDeadline := time.Now().Add(25 * time.Second)
	var exportJob jobs.Job
	for time.Now().Before(exportDeadline) {
		exportJob, err = jobRepository.Get(ctx, exportSubmission.Job.ID)
		if err == nil && (exportJob.Status == "succeeded" || exportJob.Status == "failed" || exportJob.Status == "cancelled") {
			break
		}
		select {
		case workerErr := <-exportWorkerDone:
			stopExportWorker()
			t.Fatalf("XLSX export supervisor stopped before finalization: %v", workerErr)
		case <-time.After(20 * time.Millisecond):
		}
	}
	stopExportWorker()
	select {
	case workerErr := <-exportWorkerDone:
		if workerErr != nil {
			t.Fatalf("XLSX export supervisor shutdown: %v", workerErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("XLSX export supervisor did not stop")
	}
	if exportJob.Status != "succeeded" || exportJob.Attempts != 1 {
		t.Fatalf("XLSX export queue job = %+v", exportJob)
	}
	exportRepository, err := database.NewBacktestExportRepository(pool)
	if err != nil {
		t.Fatalf("create XLSX export repository: %v", err)
	}
	publishedExport, err := exportRepository.Get(ctx, exportSubmission.Export.ExportID)
	if err != nil {
		t.Fatalf("read published XLSX export: %v", err)
	}
	if publishedExport.Status != exportdomain.StatusAvailable ||
		publishedExport.ArtifactBytes < 1 || len(publishedExport.ArtifactSHA256) != 64 ||
		publishedExport.StorageKey == "" || publishedExport.AvailableAt == nil {
		t.Fatalf("XLSX export metadata was not atomically published: %+v", publishedExport)
	}
	artifactStore, err := storage.NewLocalFS(storageDir)
	if err != nil {
		t.Fatalf("open XLSX artifact store: %v", err)
	}
	artifactReader, err := artifactStore.OpenVerified(ctx, publishedExport.StorageKey,
		publishedExport.ArtifactSHA256, publishedExport.ArtifactBytes)
	if err != nil {
		t.Fatalf("verify published XLSX artifact: %v", err)
	}
	artifactBytes, err := io.ReadAll(artifactReader)
	closeErr := artifactReader.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("read verified XLSX artifact: read=%v close=%v", err, closeErr)
	}
	workbook, err := zip.NewReader(bytes.NewReader(artifactBytes), int64(len(artifactBytes)))
	if err != nil {
		t.Fatalf("open generated OOXML workbook: %v", err)
	}
	worksheets := 0
	for _, file := range workbook.File {
		if strings.HasPrefix(file.Name, "xl/worksheets/sheet") && strings.HasSuffix(file.Name, ".xml") {
			worksheets++
		}
	}
	if worksheets != 7 {
		t.Fatalf("generated workbook has %d worksheets, want 7", worksheets)
	}
	stagingEntries, err := os.ReadDir(stagingDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("inspect export staging directory: %v", err)
	}
	if len(stagingEntries) != 0 {
		t.Fatalf("successful export left staging files behind: %v", stagingEntries)
	}
}

func insertAcceptanceMarketFixture(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
) (string, domain.InstrumentScope, time.Time, time.Time, []marketdata.Candle) {
	t.Helper()
	// This fixture uses unique canonical IDs and persists only in the dedicated
	// CI integration database. It does not mutate production or developer data.
	suffix := time.Now().UTC().UnixNano() % 1_000_000_000_000
	newID := func(offset int64) string {
		return fmt.Sprintf("7a000000-0000-4000-8000-%012d", (suffix+offset)%1_000_000_000_000)
	}
	providerID := fmt.Sprintf("m1375-acceptance-%d", suffix)
	venueID, baseAssetID, quoteAssetID, instrumentID := newID(1), newID(2), newID(3), newID(4)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin acceptance market fixture: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	fixtures := []struct {
		query string
		args  []any
	}{
		{"INSERT INTO cip.assets (id, asset_kind, name, symbol) VALUES ($1, 'other', $2, $3)", []any{baseAssetID, "Acceptance Base", "ABASE" + fmt.Sprint(suffix)}},
		{"INSERT INTO cip.assets (id, asset_kind, name, symbol) VALUES ($1, 'other', $2, $3)", []any{quoteAssetID, "Acceptance Quote", "AQUOTE" + fmt.Sprint(suffix)}},
		{"INSERT INTO cip.venues (id, venue_code, name) VALUES ($1, $2, $3)", []any{venueID, providerID, "Acceptance Venue"}},
		{"INSERT INTO cip.instruments (id, venue_id, base_asset_id, quote_asset_id, market_type, venue_symbol, status) VALUES ($1, $2, $3, $4, 'spot', $5, 'active')", []any{instrumentID, venueID, baseAssetID, quoteAssetID, "ABASE-AQUOTE"}},
	}
	for _, fixture := range fixtures {
		if _, err := tx.Exec(ctx, fixture.query, fixture.args...); err != nil {
			t.Fatalf("insert acceptance market fixture: %v", err)
		}
	}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Hour)
	observations := []marketdata.Candle{
		{
			ID: newID(5), InstrumentID: instrumentID, ProviderID: providerID,
			Timeframe: "1h", IntervalSeconds: 3600, OpenTime: start,
			CloseTime: start.Add(time.Hour - time.Millisecond),
			Open:      "10", High: "12", Low: "9", Close: "11", Volume: "100",
			QuoteVolume: stringPointer("1100"), TradeCount: int64Pointer(10),
			IsFinal: true, QualityStatus: "valid",
		},
		{
			ID: newID(6), InstrumentID: instrumentID, ProviderID: providerID,
			Timeframe: "1h", IntervalSeconds: 3600, OpenTime: start.Add(time.Hour),
			CloseTime: end.Add(-time.Millisecond),
			Open:      "11", High: "13", Low: "10", Close: "12", Volume: "120",
			IsFinal: true, QualityStatus: "valid",
		},
	}
	for _, candle := range observations {
		if _, err := tx.Exec(ctx, `
			INSERT INTO cip.market_candles (
				id, instrument_id, provider_id, timeframe, interval_seconds,
				open_time, close_time, open, high, low, close, volume,
				quote_volume, trade_count, is_final, quality_status, source_payload_hash
			) VALUES (
				$1, $2, $3, $4, $5, $6, $7,
				$8::numeric, $9::numeric, $10::numeric, $11::numeric, $12::numeric,
				$13::numeric, $14, $15, $16, $17
			)
		`, candle.ID, candle.InstrumentID, candle.ProviderID, candle.Timeframe,
			candle.IntervalSeconds, candle.OpenTime, candle.CloseTime, candle.Open,
			candle.High, candle.Low, candle.Close, candle.Volume, candle.QuoteVolume,
			candle.TradeCount, candle.IsFinal, candle.QualityStatus, candle.SourcePayloadHash); err != nil {
			t.Fatalf("insert acceptance candle: %v", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit acceptance market fixture: %v", err)
	}
	scope := domain.InstrumentScope{InstrumentID: instrumentID, VenueID: venueID, MarketType: "spot", Timeframe: "1h"}
	return providerID, scope, start, end, observations
}

func acceptanceRunID() string {
	return fmt.Sprintf("7b000000-0000-4000-8000-%012d", time.Now().UTC().UnixNano()%1_000_000_000_000)
}
