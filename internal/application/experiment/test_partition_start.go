package experiment

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrInvalidTestPartitionStart = errors.New("invalid test partition start")

type testPartitionPlanReader interface {
	GetInTx(context.Context, pgx.Tx, string) (domainExperiment.Plan, error)
}

type testPartitionSelectionReaderForStart interface {
	Get(context.Context, string, string) (domainExperiment.SelectionArtifact, error)
}

type testPartitionExecutionReaderForStart interface {
	Get(context.Context, string, string) (domainExperiment.TestPartitionExecution, error)
}

type testPartitionLifecycleForStart interface {
	LatestEventInTx(context.Context, pgx.Tx, string, string) (domainExperiment.TestPartitionExecutionEvent, error)
	AppendEventInTx(context.Context, pgx.Tx, string, string, domainExperiment.TestPartitionExecutionEvent) error
}

type testPartitionRunWriter interface {
	CreateInTx(context.Context, pgx.Tx, domainBacktest.BacktestRunManifest) error
	EnsureRunningInTx(context.Context, pgx.Tx, string, time.Time) error
	AssertInputFingerprintInTx(context.Context, pgx.Tx, string, string) error
}

type testPartitionLeaseVerifier interface {
	AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
}

type TestPartitionStartRequest struct {
	ExperimentID             string
	ArtifactFingerprint      string
	TestPartitionExecutionID string
	JobID                    string
	WorkerID                 string
	StartedAt                time.Time
}

type TestPartitionStart struct {
	ExperimentID         string
	ExecutionID          string
	ArtifactFingerprint  string
	SelectedTrialID      string
	Attempt               int
	BacktestRunID         string
	InputFingerprint      string
	ReusedExistingRun     bool
}

type TestPartitionStartService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	plans      testPartitionPlanReader
	selections testPartitionSelectionReaderForStart
	executions testPartitionExecutionReaderForStart
	lifecycle  testPartitionLifecycleForStart
	runs       testPartitionRunWriter
	queue      testPartitionLeaseVerifier
}

func NewTestPartitionStartService(pool *pgxpool.Pool) (*TestPartitionStartService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize experiment repository: %w", err)
	}
	selections, err := database.NewExperimentSelectionRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize frozen selection repository: %w", err)
	}
	executions, err := database.NewExperimentTestPartitionExecutionRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize test execution repository: %w", err)
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize M13 run repository: %w", err)
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize compute queue repository: %w", err)
	}
	return NewTestPartitionStartServiceWithRepositories(pool, plans, selections, executions, executions, runs, queue)
}

func NewTestPartitionStartServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	plans testPartitionPlanReader,
	selections testPartitionSelectionReaderForStart,
	executions testPartitionExecutionReaderForStart,
	lifecycle testPartitionLifecycleForStart,
	runs testPartitionRunWriter,
	queue testPartitionLeaseVerifier,
) (*TestPartitionStartService, error) {
	if beginner == nil || plans == nil || selections == nil || executions == nil ||
		lifecycle == nil || runs == nil || queue == nil {
		return nil, errors.New("transaction manager and all test-partition start repositories are required")
	}
	return &TestPartitionStartService{
		beginner: beginner, plans: plans, selections: selections, executions: executions,
		lifecycle: lifecycle, runs: runs, queue: queue,
	}, nil
}

// Start integrity-reads the frozen selection before the test execution identity,
// then atomically binds the exact leakage-safe test input to one M13 run.
// It does not resolve market data or execute the backtest.
func (s *TestPartitionStartService) Start(ctx context.Context, request TestPartitionStartRequest) (TestPartitionStart, error) {
	if s == nil || s.beginner == nil || s.plans == nil || s.selections == nil ||
		s.executions == nil || s.lifecycle == nil || s.runs == nil || s.queue == nil {
		return TestPartitionStart{}, errors.New("test partition start service is not initialized")
	}
	if strings.TrimSpace(request.ExperimentID) != request.ExperimentID || request.ExperimentID == "" ||
		strings.TrimSpace(request.ArtifactFingerprint) != request.ArtifactFingerprint || len(request.ArtifactFingerprint) != 64 ||
		strings.TrimSpace(request.TestPartitionExecutionID) != request.TestPartitionExecutionID || request.TestPartitionExecutionID == "" ||
		strings.TrimSpace(request.JobID) == "" || strings.TrimSpace(request.WorkerID) == "" ||
		request.StartedAt.IsZero() || !isZeroOffsetUTC(request.StartedAt) {
		return TestPartitionStart{}, fmt.Errorf("%w: canonical references and zero-offset UTC start time are required", ErrInvalidTestPartitionStart)
	}
	request.StartedAt = request.StartedAt.UTC().Truncate(time.Microsecond)

	// This read must precede the test execution read and every transaction that
	// could lead to market-data access. Get verifies train/validation evidence.
	artifact, err := s.selections.Get(ctx, request.ExperimentID, request.ArtifactFingerprint)
	if err != nil {
		return TestPartitionStart{}, fmt.Errorf("integrity-read frozen selection artifact: %w", err)
	}
	if artifact.Fingerprint != request.ArtifactFingerprint || artifact.Selection.SelectedTrialID == "" {
		return TestPartitionStart{}, fmt.Errorf("%w: frozen selection is not executable", ErrInvalidTestPartitionStart)
	}
	execution, err := s.executions.Get(ctx, request.ExperimentID, request.TestPartitionExecutionID)
	if err != nil {
		return TestPartitionStart{}, fmt.Errorf("integrity-read persisted test execution identity: %w", err)
	}
	if execution.SelectionArtifactFingerprint != artifact.Fingerprint ||
		execution.SelectedTrialID != artifact.Selection.SelectedTrialID {
		return TestPartitionStart{}, fmt.Errorf("%w: test execution does not match frozen selection", ErrInvalidTestPartitionStart)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return TestPartitionStart{}, fmt.Errorf("begin atomic test partition start: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// Lock order is queue lease -> test execution lifecycle -> M13 run.
	if err := s.queue.AssertLeaseInTx(ctx, tx, request.JobID, request.WorkerID); err != nil {
		return TestPartitionStart{}, fmt.Errorf("verify final-test queue lease: %w", err)
	}
	plan, err := s.plans.GetInTx(ctx, tx, request.ExperimentID)
	if err != nil {
		return TestPartitionStart{}, fmt.Errorf("load immutable experiment plan: %w", err)
	}
	expected, input, err := domainExperiment.BuildTestPartitionExecution(plan, artifact)
	if err != nil {
		return TestPartitionStart{}, fmt.Errorf("reconstruct frozen test-partition M13 input: %w", err)
	}
	if !reflect.DeepEqual(expected, execution) || execution.ID != request.TestPartitionExecutionID ||
		execution.InputFingerprint == "" {
		return TestPartitionStart{}, fmt.Errorf("%w: persisted test identity differs from frozen artifact reconstruction", ErrInvalidTestPartitionStart)
	}
	if err := domainBacktest.ValidateBacktestEngineVersion(input.EngineVersion); err != nil {
		return TestPartitionStart{}, fmt.Errorf("validate M13 engine version: %w", err)
	}
	if err := domainBacktest.ValidateCarryMarketSupport(input.Scopes, input.Portfolio); err != nil {
		return TestPartitionStart{}, fmt.Errorf("validate M13 carry support: %w", err)
	}
	inputFingerprint, err := domainBacktest.FingerprintBacktestInput(input)
	if err != nil {
		return TestPartitionStart{}, fmt.Errorf("fingerprint final-test M13 input: %w", err)
	}
	if inputFingerprint != execution.InputFingerprint {
		return TestPartitionStart{}, fmt.Errorf("%w: reconstructed M13 input fingerprint differs from persisted test identity", ErrInvalidTestPartitionStart)
	}

	latest, err := s.lifecycle.LatestEventInTx(ctx, tx, request.ExperimentID, request.TestPartitionExecutionID)
	if err != nil {
		return TestPartitionStart{}, fmt.Errorf("read test execution lifecycle: %w", err)
	}
	proposedRunID, err := newTrialRunID()
	if err != nil {
		return TestPartitionStart{}, fmt.Errorf("generate final-test M13 run ID: %w", err)
	}
	decision, err := resolveTestPartitionStart(latest, proposedRunID)
	if err != nil {
		return TestPartitionStart{}, err
	}
	if decision.Created {
		manifest := domainBacktest.BacktestRunManifest{
			SchemaVersion: domainBacktest.BacktestRunManifestSchemaVersion,
			RunID:         decision.BacktestRunID, Input: input, InputFingerprint: inputFingerprint,
			Status: domainBacktest.BacktestRunQueued, CreatedAt: request.StartedAt,
			Warnings: []string{}, MissingData: []domainBacktest.BacktestMissingData{},
		}
		if err := s.runs.CreateInTx(ctx, tx, manifest); err != nil {
			return TestPartitionStart{}, fmt.Errorf("persist final-test M13 run manifest: %w", err)
		}
		if err := s.lifecycle.AppendEventInTx(ctx, tx, request.ExperimentID, request.TestPartitionExecutionID,
			domainExperiment.TestPartitionExecutionEvent{
				AttemptNumber: decision.AttemptNumber, Type: "running",
				OccurredAt: request.StartedAt, BacktestRunID: decision.BacktestRunID,
			}); err != nil {
			return TestPartitionStart{}, fmt.Errorf("append running test execution event: %w", err)
		}
	}
	if err := s.runs.AssertInputFingerprintInTx(ctx, tx, decision.BacktestRunID, inputFingerprint); err != nil {
		return TestPartitionStart{}, fmt.Errorf("verify bound final-test M13 input: %w", err)
	}
	if err := s.runs.EnsureRunningInTx(ctx, tx, decision.BacktestRunID, request.StartedAt); err != nil {
		return TestPartitionStart{}, fmt.Errorf("start final-test M13 run: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return TestPartitionStart{}, fmt.Errorf("commit atomic final-test start: %w", err)
	}
	return TestPartitionStart{
		ExperimentID: request.ExperimentID, ExecutionID: execution.ID,
		ArtifactFingerprint: artifact.Fingerprint, SelectedTrialID: execution.SelectedTrialID,
		Attempt: decision.AttemptNumber, BacktestRunID: decision.BacktestRunID,
		InputFingerprint: inputFingerprint, ReusedExistingRun: !decision.Created,
	}, nil
}

type testPartitionStartDecision struct {
	BacktestRunID string
	AttemptNumber int
	Created       bool
}

func resolveTestPartitionStart(latest domainExperiment.TestPartitionExecutionEvent, proposedRunID string) (testPartitionStartDecision, error) {
	if strings.TrimSpace(proposedRunID) != proposedRunID || proposedRunID == "" {
		return testPartitionStartDecision{}, fmt.Errorf("%w: proposed M13 run ID is required", ErrInvalidTestPartitionStart)
	}
	switch latest.Type {
	case "queued":
		if latest.AttemptNumber != 0 || latest.BacktestRunID != "" {
			return testPartitionStartDecision{}, fmt.Errorf("%w: initial queued event has invalid attempt history", ErrInvalidTestPartitionStart)
		}
		return testPartitionStartDecision{BacktestRunID: proposedRunID, AttemptNumber: 1, Created: true}, nil
	case "failed":
		if latest.AttemptNumber <= 0 ||
			strings.TrimSpace(latest.BacktestRunID) == "" ||
			strings.TrimSpace(latest.ErrorCode) == "" ||
			latest.BacktestRunID == proposedRunID ||
			latest.AttemptNumber == int(^uint(0)>>1) {
			return testPartitionStartDecision{}, fmt.Errorf("%w: failed event has invalid retry history", ErrInvalidTestPartitionStart)
		}
		return testPartitionStartDecision{BacktestRunID: proposedRunID, AttemptNumber: latest.AttemptNumber + 1, Created: true}, nil
	case "running":
		if latest.AttemptNumber <= 0 || strings.TrimSpace(latest.BacktestRunID) == "" ||
			latest.ErrorCode != "" || latest.ResultFingerprint != "" {
			return testPartitionStartDecision{}, fmt.Errorf("%w: running test execution has an invalid M13 run binding", ErrInvalidTestPartitionStart)
		}
		return testPartitionStartDecision{
			BacktestRunID: latest.BacktestRunID, AttemptNumber: latest.AttemptNumber,
		}, nil
	default:
		return testPartitionStartDecision{}, fmt.Errorf("%w: test execution in state %q cannot start", ErrInvalidTestPartitionStart, latest.Type)
	}
}
