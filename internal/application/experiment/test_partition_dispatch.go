package experiment

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const testPartitionJobIdempotencyNS = "experiment:test-partition:"

var ErrInvalidTestPartitionDispatch = errors.New("invalid experiment test partition dispatch")

type testPartitionSelectionReader interface {
	Get(context.Context, string, string) (domain.SelectionArtifact, error)
}

type testPartitionExecutionReader interface {
	Get(context.Context, string, string) (domain.TestPartitionExecution, error)
}

type testPartitionJobEnqueuer interface {
	EnqueueInTx(context.Context, pgx.Tx, jobs.EnqueueRequest) (jobs.Job, error)
}

type TestPartitionDispatchRequest struct {
	ExperimentID             string
	ArtifactFingerprint      string
	TestPartitionExecutionID string
	CreatedAt                time.Time
	Priority                 int16
	MaxAttempts              int
}

type TestPartitionDispatch struct {
	ExperimentID string
	Execution    domain.TestPartitionExecution
	Job          jobs.Job
}

type TestPartitionDispatchService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	selections testPartitionSelectionReader
	executions testPartitionExecutionReader
	queue      testPartitionJobEnqueuer
}

func NewTestPartitionDispatchService(pool *pgxpool.Pool, maxPendingJobs int64) (*TestPartitionDispatchService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	selections, err := database.NewExperimentSelectionRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize frozen selection repository: %w", err)
	}
	executions, err := database.NewExperimentTestPartitionExecutionRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize test execution repository: %w", err)
	}
	queue, err := jobs.NewRepositoryWithConfig(pool, jobs.RepositoryConfig{MaxPendingJobs: maxPendingJobs})
	if err != nil {
		return nil, fmt.Errorf("initialize compute queue repository: %w", err)
	}
	return NewTestPartitionDispatchServiceWithRepositories(pool, selections, executions, queue)
}

func NewTestPartitionDispatchServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	selections testPartitionSelectionReader,
	executions testPartitionExecutionReader,
	queue testPartitionJobEnqueuer,
) (*TestPartitionDispatchService, error) {
	if beginner == nil || selections == nil || executions == nil || queue == nil {
		return nil, errors.New("transaction manager, frozen selection reader, test execution reader and queue are required")
	}
	return &TestPartitionDispatchService{beginner: beginner, selections: selections, executions: executions, queue: queue}, nil
}

// Dispatch admits one final-test job only after the exact frozen selection
// artifact and its persisted test execution identity have both passed
// integrity-verifying read-back. It never resolves or reads market data.
func (s *TestPartitionDispatchService) Dispatch(
	ctx context.Context,
	request TestPartitionDispatchRequest,
) (TestPartitionDispatch, error) {
	if s == nil || s.beginner == nil || s.selections == nil || s.executions == nil || s.queue == nil {
		return TestPartitionDispatch{}, errors.New("test partition dispatch service is not initialized")
	}
	if err := validateTestPartitionDispatchRequest(request); err != nil {
		return TestPartitionDispatch{}, err
	}
	if request.MaxAttempts == 0 {
		request.MaxAttempts = 3
	}
	request.CreatedAt = request.CreatedAt.UTC()

	// This must remain the first repository access: its Get implementation
	// verifies the persisted artifact and every train/validation M13 reference.
	artifact, err := s.selections.Get(ctx, request.ExperimentID, request.ArtifactFingerprint)
	if err != nil {
		return TestPartitionDispatch{}, fmt.Errorf("read back integrity-verified frozen selection artifact: %w", err)
	}
	if artifact.Fingerprint != request.ArtifactFingerprint || artifact.Selection.SelectedTrialID == "" {
		return TestPartitionDispatch{}, fmt.Errorf("%w: artifact fingerprint or selected candidate is invalid", ErrInvalidTestPartitionDispatch)
	}

	execution, err := s.executions.Get(ctx, request.ExperimentID, request.TestPartitionExecutionID)
	if err != nil {
		return TestPartitionDispatch{}, fmt.Errorf("read back persisted final-test execution identity: %w", err)
	}
	if execution.SelectionArtifactFingerprint != artifact.Fingerprint ||
		execution.SelectedTrialID != artifact.Selection.SelectedTrialID {
		return TestPartitionDispatch{}, fmt.Errorf("%w: persisted test execution does not match the frozen selection", ErrInvalidTestPartitionDispatch)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return TestPartitionDispatch{}, fmt.Errorf("begin final-test queue admission: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	job, err := s.queue.EnqueueInTx(ctx, tx, jobs.EnqueueRequest{
		JobType: TestPartitionExecuteJobType, SchemaVersion: TestPartitionExecuteJobSchema,
		Payload: map[string]any{
			"experiment_id":               request.ExperimentID,
			"test_partition_execution_id": execution.ID,
		},
		CorrelationID:  request.ExperimentID,
		IdempotencyKey: testPartitionJobIdempotencyNS + request.ExperimentID + ":" + execution.ID,
		Priority:       request.Priority,
		MaxAttempts:    request.MaxAttempts,
		AvailableAt:    request.CreatedAt,
	})
	if err != nil {
		return TestPartitionDispatch{}, fmt.Errorf("enqueue final-test execution: %w", err)
	}
	if !validTestPartitionQueueBinding(job, request.ExperimentID, execution.ID) {
		return TestPartitionDispatch{}, fmt.Errorf("%w: idempotent queue job conflicts with immutable test execution reference", ErrInvalidTestPartitionDispatch)
	}
	if err := tx.Commit(ctx); err != nil {
		return TestPartitionDispatch{}, fmt.Errorf("commit final-test queue admission: %w", err)
	}
	return TestPartitionDispatch{ExperimentID: request.ExperimentID, Execution: execution, Job: job}, nil
}

func validTestPartitionQueueBinding(job jobs.Job, experimentID, executionID string) bool {
	ref, err := ParseTestPartitionJob(job)
	if err != nil {
		return false
	}
	return ref.ExperimentID == experimentID && ref.TestPartitionExecutionID == executionID &&
		job.CorrelationID == experimentID && reflect.DeepEqual(job.Payload, map[string]any{
		"experiment_id":               experimentID,
		"test_partition_execution_id": executionID,
	})
}

func validateTestPartitionDispatchRequest(request TestPartitionDispatchRequest) error {
	if strings.TrimSpace(request.ExperimentID) != request.ExperimentID || request.ExperimentID == "" ||
		strings.TrimSpace(request.TestPartitionExecutionID) != request.TestPartitionExecutionID ||
		request.TestPartitionExecutionID == "" ||
		strings.TrimSpace(request.ArtifactFingerprint) != request.ArtifactFingerprint || len(request.ArtifactFingerprint) != 64 ||
		request.CreatedAt.IsZero() || !isZeroOffsetUTC(request.CreatedAt) {
		return fmt.Errorf("%w: canonical experiment ID, execution ID, artifact fingerprint and explicit UTC creation time are required", ErrInvalidTestPartitionDispatch)
	}
	for _, r := range request.ArtifactFingerprint {
		if !(r >= '0' && r <= '9') && !(r >= 'a' && r <= 'f') {
			return fmt.Errorf("%w: artifact fingerprint must be lowercase SHA-256", ErrInvalidTestPartitionDispatch)
		}
	}
	if request.MaxAttempts < 0 || request.MaxAttempts > 100 {
		return fmt.Errorf("%w: max attempts must be between zero (default) and 100", ErrInvalidTestPartitionDispatch)
	}
	return nil
}

// isZeroOffsetUTC accepts equivalent UTC locations returned by database and
// time-zone libraries; pointer identity with time.UTC is not a timezone check.
func isZeroOffsetUTC(value time.Time) bool {
	_, offset := value.Zone()
	return offset == 0
}
