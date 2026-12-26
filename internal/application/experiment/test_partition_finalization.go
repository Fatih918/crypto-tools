package experiment

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrInvalidTestPartitionFinalization = errors.New("invalid final-test partition finalization")

type TestPartitionSuccessFinalizationRequest struct {
	ExperimentID        string
	ExecutionID         string
	ArtifactFingerprint string
	SelectedTrialID     string
	InputFingerprint    string
	Attempt             int
	BacktestRunID       string
	JobID               string
	WorkerID            string
	FinishedAt          time.Time
	Simulation          domainBacktest.PortfolioSimulationResult
	Metrics             domainBacktest.PerformanceMetrics
}

type TestPartitionFailureFinalizationRequest struct {
	ExperimentID        string
	ExecutionID         string
	ArtifactFingerprint string
	SelectedTrialID     string
	InputFingerprint    string
	Attempt             int
	BacktestRunID       string
	JobID               string
	WorkerID            string
	OccurredAt          time.Time
	Failure             jobs.JobError
	RetryDelay          time.Duration
}

type testPartitionResultWriter interface {
	StoreInTx(context.Context, pgx.Tx, domainBacktest.PortfolioSimulationResult, domainBacktest.PerformanceMetrics) error
}

type testPartitionResultDigestReader interface {
	ResultFingerprintInTx(context.Context, pgx.Tx, string) (string, error)
}

type testPartitionEvidenceWriter interface {
	StoreInTx(context.Context, pgx.Tx, database.TestPartitionEvidenceArtifact) error
}

type testPartitionRunFinalizer interface {
	AssertInputFingerprintInTx(context.Context, pgx.Tx, string, string) error
	AppendStatusInTx(context.Context, pgx.Tx, string, domainBacktest.BacktestRunStatus, time.Time) error
}

type testPartitionLifecycleFinalizer interface {
	LockRunningInTx(context.Context, pgx.Tx, string, string, int, string, string, string, string) error
	AppendEventInTx(context.Context, pgx.Tx, string, string, domainExperiment.TestPartitionExecutionEvent) error
}

type testPartitionQueueFinalizer interface {
	AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
	CompleteInTx(context.Context, pgx.Tx, string, string, map[string]any) error
	FailInTx(context.Context, pgx.Tx, string, string, jobs.JobError, time.Duration) (string, error)
}

// TestPartitionFinalizationService atomically persists the final-test M13
// result, both lifecycle terminal states, and the queue terminal result.
// Retryable queue failures retain the exact running attempt and M13 run.
type TestPartitionFinalizationService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	results testPartitionResultWriter
	digests testPartitionResultDigestReader
	runs    testPartitionRunFinalizer
	tests   testPartitionLifecycleFinalizer
	evidence testPartitionEvidenceWriter
	queue   testPartitionQueueFinalizer
}

func NewTestPartitionFinalizationService(pool *pgxpool.Pool) (*TestPartitionFinalizationService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	results, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize M13 result repository: %w", err)
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize M13 run repository: %w", err)
	}
	tests, err := database.NewExperimentTestPartitionExecutionRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize final-test lifecycle repository: %w", err)
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize compute queue repository: %w", err)
	}
	evidence, err := database.NewExperimentTestPartitionEvidenceRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize final-test evidence repository: %w", err)
	}
	return NewTestPartitionFinalizationServiceWithRepositories(pool, results, results, runs, tests, evidence, queue)
}

func NewTestPartitionFinalizationServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	results testPartitionResultWriter,
	digests testPartitionResultDigestReader,
	runs testPartitionRunFinalizer,
	tests testPartitionLifecycleFinalizer,
	evidence testPartitionEvidenceWriter,
	queue testPartitionQueueFinalizer,
) (*TestPartitionFinalizationService, error) {
	if beginner == nil || results == nil || digests == nil || runs == nil || tests == nil || evidence == nil || queue == nil {
		return nil, errors.New("transaction manager and all final-test finalization repositories are required")
	}
	return &TestPartitionFinalizationService{
		beginner: beginner, results: results, digests: digests,
		runs: runs, tests: tests, evidence: evidence, queue: queue,
	}, nil
}

func (s *TestPartitionFinalizationService) FinalizeSuccess(
	ctx context.Context,
	request TestPartitionSuccessFinalizationRequest,
) error {
	if s == nil || s.beginner == nil || s.results == nil || s.digests == nil ||
		s.runs == nil || s.tests == nil || s.evidence == nil || s.queue == nil {
		return errors.New("final-test finalization service is not initialized")
	}
	if err := validateTestPartitionFinalizationIdentity(
		request.ExperimentID, request.ExecutionID, request.ArtifactFingerprint,
		request.SelectedTrialID, request.InputFingerprint, request.Attempt,
		request.BacktestRunID, request.JobID, request.WorkerID, request.FinishedAt,
	); err != nil {
		return err
	}
	if request.Simulation.RunID != request.BacktestRunID {
		return fmt.Errorf("%w: M13 simulation run ID does not match final-test binding", ErrInvalidTestPartitionFinalization)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin successful final-test finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// Global lock order: queue lease -> immutable test execution -> M13 run.
	if err := s.queue.AssertLeaseInTx(ctx, tx, request.JobID, request.WorkerID); err != nil {
		return fmt.Errorf("verify final-test queue lease: %w", err)
	}
	if err := s.tests.LockRunningInTx(ctx, tx,
		request.ExperimentID, request.ExecutionID, request.Attempt, request.BacktestRunID,
		request.ArtifactFingerprint, request.SelectedTrialID, request.InputFingerprint,
	); err != nil {
		return fmt.Errorf("lock exact running final-test identity: %w", err)
	}
	if err := s.runs.AssertInputFingerprintInTx(ctx, tx, request.BacktestRunID, request.InputFingerprint); err != nil {
		return fmt.Errorf("verify final-test M13 input binding: %w", err)
	}
	if err := s.results.StoreInTx(ctx, tx, request.Simulation, request.Metrics); err != nil {
		return fmt.Errorf("persist final-test M13 result: %w", err)
	}
	fingerprint, err := s.digests.ResultFingerprintInTx(ctx, tx, request.BacktestRunID)
	if err != nil {
		return fmt.Errorf("read persisted final-test result fingerprint: %w", err)
	}
	evidencePayload, err := json.Marshal(struct {
		SchemaVersion       int                                `json:"schema_version"`
		ExperimentID        string                             `json:"experiment_id"`
		ExecutionID         string                             `json:"test_partition_execution_id"`
		ArtifactFingerprint string                             `json:"artifact_fingerprint"`
		SelectedTrialID     string                             `json:"selected_trial_id"`
		InputFingerprint    string                             `json:"input_fingerprint"`
		BacktestRunID       string                             `json:"backtest_run_id"`
		Attempt             int                                `json:"attempt"`
		FinishedAt          time.Time                          `json:"finished_at"`
		ResultFingerprint   string                             `json:"result_fingerprint"`
		DatasetFingerprint  string                             `json:"dataset_fingerprint"`
		TradeCount          int                                `json:"trade_count"`
		EquityPointCount    int                                `json:"equity_point_count"`
		CarryRecordCount    int                                `json:"carry_record_count"`
		RejectionCount      int                                `json:"rejection_count"`
		Metrics             domainBacktest.PerformanceMetrics `json:"metrics"`
	}{
		SchemaVersion: 1, ExperimentID: request.ExperimentID, ExecutionID: request.ExecutionID,
		ArtifactFingerprint: request.ArtifactFingerprint, SelectedTrialID: request.SelectedTrialID,
		InputFingerprint: request.InputFingerprint, BacktestRunID: request.BacktestRunID,
		Attempt: request.Attempt, FinishedAt: request.FinishedAt,
		ResultFingerprint: fingerprint, DatasetFingerprint: request.Simulation.DatasetFingerprint,
		TradeCount: len(request.Simulation.Trades), EquityPointCount: len(request.Simulation.Equity),
		CarryRecordCount: len(request.Simulation.CarryRecords), RejectionCount: len(request.Simulation.Rejections),
		Metrics: request.Metrics,
	})
	if err != nil {
		return fmt.Errorf("encode final-test evidence artifact: %w", err)
	}
	canonicalEvidencePayload, err := canonicalFinalTestEvidenceJSON(evidencePayload)
	if err != nil {
		return fmt.Errorf("canonicalize final-test evidence artifact: %w", err)
	}
	evidenceDigest := sha256.Sum256(canonicalEvidencePayload)
	if err := s.evidence.StoreInTx(ctx, tx, database.TestPartitionEvidenceArtifact{
		ExecutionID: request.ExecutionID, ExperimentID: request.ExperimentID,
		BacktestRunID: request.BacktestRunID, ArtifactFingerprint: request.ArtifactFingerprint,
		InputFingerprint: request.InputFingerprint, ResultFingerprint: fingerprint,
		SchemaVersion: 1, Payload: evidencePayload, SHA256: hex.EncodeToString(evidenceDigest[:]),
		CreatedAt: request.FinishedAt,
	}); err != nil {
		return fmt.Errorf("persist immutable final-test evidence artifact: %w", err)
	}
	if err := s.runs.AppendStatusInTx(ctx, tx, request.BacktestRunID,
		domainBacktest.BacktestRunSucceeded, request.FinishedAt); err != nil {
		return fmt.Errorf("succeed final-test M13 run: %w", err)
	}
	if err := s.tests.AppendEventInTx(ctx, tx, request.ExperimentID, request.ExecutionID,
		domainExperiment.TestPartitionExecutionEvent{
			AttemptNumber: request.Attempt, Type: "succeeded", OccurredAt: request.FinishedAt,
			BacktestRunID: request.BacktestRunID, ResultFingerprint: fingerprint,
		},
	); err != nil {
		return fmt.Errorf("append successful final-test lifecycle event: %w", err)
	}
	if err := s.queue.CompleteInTx(ctx, tx, request.JobID, request.WorkerID, map[string]any{
		"experiment_id":               request.ExperimentID,
		"test_partition_execution_id": request.ExecutionID,
		"artifact_fingerprint":        request.ArtifactFingerprint,
		"selected_trial_id":           request.SelectedTrialID,
		"run_id":                      request.BacktestRunID,
		"status":                      "succeeded",
		"result_fingerprint":          fingerprint,
	}); err != nil {
		return fmt.Errorf("complete final-test queue job: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit successful final-test finalization: %w", err)
	}
	return nil
}

// FinalizeFailure keeps the running lifecycle and M13 run unchanged when the
// queue schedules a retry. Exhausted/permanent failures and cancellations
// append matching terminal events to both ledgers atomically.
func (s *TestPartitionFinalizationService) FinalizeFailure(
	ctx context.Context,
	request TestPartitionFailureFinalizationRequest,
) (string, error) {
	if s == nil || s.beginner == nil || s.runs == nil || s.tests == nil || s.queue == nil {
		return "", errors.New("final-test finalization service is not initialized")
	}
	if err := validateTestPartitionFinalizationIdentity(
		request.ExperimentID, request.ExecutionID, request.ArtifactFingerprint,
		request.SelectedTrialID, request.InputFingerprint, request.Attempt,
		request.BacktestRunID, request.JobID, request.WorkerID, request.OccurredAt,
	); err != nil {
		return "", err
	}
	if strings.TrimSpace(request.Failure.Code) == "" ||
		strings.TrimSpace(request.Failure.Message) == "" || request.RetryDelay < 0 {
		return "", fmt.Errorf("%w: structured failure and non-negative retry delay are required", ErrInvalidTestPartitionFinalization)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin failed final-test finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// FailInTx locks the queue row first; execution and M13 locks follow.
	nextStatus, err := s.queue.FailInTx(ctx, tx, request.JobID, request.WorkerID,
		request.Failure, request.RetryDelay)
	if err != nil {
		return "", fmt.Errorf("transition final-test queue after failure: %w", err)
	}
	if err := s.tests.LockRunningInTx(ctx, tx,
		request.ExperimentID, request.ExecutionID, request.Attempt, request.BacktestRunID,
		request.ArtifactFingerprint, request.SelectedTrialID, request.InputFingerprint,
	); err != nil {
		return "", fmt.Errorf("lock expected running final-test attempt: %w", err)
	}
	if err := s.runs.AssertInputFingerprintInTx(ctx, tx, request.BacktestRunID, request.InputFingerprint); err != nil {
		return "", fmt.Errorf("verify failed final-test M13 input binding: %w", err)
	}

	switch nextStatus {
	case "queued":
		// The next queue lease resumes this exact running attempt and M13 run.
	case "failed", "cancelled":
		runStatus := domainBacktest.BacktestRunFailed
		eventType := "failed"
		errorCode := request.Failure.Code
		if nextStatus == "cancelled" {
			runStatus = domainBacktest.BacktestRunCancelled
			eventType = "cancelled"
			errorCode = ""
		}
		if err := s.runs.AppendStatusInTx(ctx, tx, request.BacktestRunID, runStatus, request.OccurredAt); err != nil {
			return "", fmt.Errorf("append terminal final-test M13 status: %w", err)
		}
		if err := s.tests.AppendEventInTx(ctx, tx, request.ExperimentID, request.ExecutionID,
			domainExperiment.TestPartitionExecutionEvent{
				AttemptNumber: request.Attempt, Type: eventType, OccurredAt: request.OccurredAt,
				BacktestRunID: request.BacktestRunID, ErrorCode: errorCode,
			},
		); err != nil {
			return "", fmt.Errorf("append terminal final-test lifecycle event: %w", err)
		}
	default:
		return "", fmt.Errorf("%w: unexpected queue status %q", ErrInvalidTestPartitionFinalization, nextStatus)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit failed final-test finalization: %w", err)
	}
	return nextStatus, nil
}

func validateTestPartitionFinalizationIdentity(
	experimentID, executionID, artifactFingerprint, selectedTrialID, inputFingerprint string,
	attempt int,
	runID, jobID, workerID string,
	occurredAt time.Time,
) error {
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		strings.TrimSpace(executionID) != executionID || executionID == "" ||
		!validFinalTestDigest(artifactFingerprint) ||
		strings.TrimSpace(selectedTrialID) != selectedTrialID || selectedTrialID == "" ||
		!validFinalTestDigest(inputFingerprint) ||
		attempt <= 0 || strings.TrimSpace(runID) != runID || runID == "" ||
		strings.TrimSpace(jobID) == "" || strings.TrimSpace(workerID) == "" ||
		occurredAt.IsZero() || !isZeroOffsetUTC(occurredAt) {
		return fmt.Errorf("%w: canonical execution/artifact/trial/input/run IDs, positive attempt and zero-offset UTC timestamp are required", ErrInvalidTestPartitionFinalization)
	}
	return nil
}

func validFinalTestDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		if !(r >= '0' && r <= '9') && !(r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

func canonicalFinalTestEvidenceJSON(payload []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
