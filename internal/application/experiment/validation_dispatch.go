package experiment

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	ValidationEvaluationExecuteJobType   = "experiment.validation.evaluate"
	ValidationEvaluationExecuteJobSchema = "cip.experiment.validation.evaluate.v1"
	validationEvaluationJobNamespace     = "validation:evaluation:"
)

var (
	ErrInvalidValidationDispatch       = errors.New("invalid validation evaluation dispatch")
	ErrValidationEvaluationAlreadyDone = errors.New("validation evaluation already has an accepted or cancelled submission")
)

type validationDispatchManifestReader interface {
	GetManifest(context.Context, string, string) (domain.ValidationEvaluationManifest, error)
}

type validationDispatchAttemptReader interface {
	ListAttempts(context.Context, string, string) ([]domain.ValidationEvaluationAttempt, error)
}

type validationDispatchAttemptWriter interface {
	NextAttemptNumberInTx(context.Context, pgx.Tx, string, string) (int, error)
	RecordAttemptInTx(context.Context, pgx.Tx, string, string, domain.ValidationEvaluationAttempt) (bool, error)
}

type validationDispatchJobQueue interface {
	EnqueueInTx(context.Context, pgx.Tx, jobs.EnqueueRequest) (jobs.Job, error)
}

type validationDispatchJobReader interface {
	Get(context.Context, string) (jobs.Job, error)
}

type ValidationEvaluationDispatchRequest struct {
	ExperimentID string
	EvaluationID string
	CreatedAt    time.Time
	Priority     int16
	MaxAttempts  int
}

type ValidationEvaluationDispatch struct {
	ExperimentID string
	Manifest     domain.ValidationEvaluationManifest
	Attempt      domain.ValidationEvaluationAttempt
	Job          jobs.Job
	Created      bool
}

type ValidationEvaluationDispatchService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	manifests validationDispatchManifestReader
	attempts  validationDispatchAttemptReader
	writer    validationDispatchAttemptWriter
	queue     validationDispatchJobQueue
	jobs      validationDispatchJobReader
}

func NewPostgresValidationEvaluationDispatchService(pool *pgxpool.Pool, maxPendingJobs int64) (*ValidationEvaluationDispatchService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	validationRepository, err := database.NewExperimentValidationRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize validation persistence repository: %w", err)
	}
	queue, err := jobs.NewRepositoryWithConfig(pool, jobs.RepositoryConfig{MaxPendingJobs: maxPendingJobs})
	if err != nil {
		return nil, fmt.Errorf("initialize compute queue repository: %w", err)
	}
	return NewValidationEvaluationDispatchServiceWithRepositories(pool, validationRepository, validationRepository, validationRepository, queue, queue)
}

func NewValidationEvaluationDispatchServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	manifests validationDispatchManifestReader,
	attempts validationDispatchAttemptReader,
	writer validationDispatchAttemptWriter,
	queue validationDispatchJobQueue,
	jobReader validationDispatchJobReader,
) (*ValidationEvaluationDispatchService, error) {
	if beginner == nil || manifests == nil || attempts == nil || writer == nil || queue == nil || jobReader == nil {
		return nil, errors.New("transaction manager, manifest/attempt repositories, queue and job reader are required")
	}
	return &ValidationEvaluationDispatchService{
		beginner: beginner, manifests: manifests, attempts: attempts,
		writer: writer, queue: queue, jobs: jobReader,
	}, nil
}

// Submit resolves the integrity-verified persisted manifest, then atomically
// admits one reference-only queue job and appends its accepted attempt record.
// Queue-admission failures are also recorded in the same transaction.
func (s *ValidationEvaluationDispatchService) Submit(ctx context.Context, request ValidationEvaluationDispatchRequest) (ValidationEvaluationDispatch, error) {
	if s == nil || s.beginner == nil || s.manifests == nil || s.attempts == nil ||
		s.writer == nil || s.queue == nil || s.jobs == nil {
		return ValidationEvaluationDispatch{}, errors.New("validation evaluation dispatch service is not initialized")
	}
	if err := validateValidationEvaluationDispatchRequest(request); err != nil {
		return ValidationEvaluationDispatch{}, err
	}
	// PostgreSQL timestamptz stores microsecond precision. Canonicalize before
	// constructing the immutable JSONB attempt payload so its timestamp exactly
	// matches the normalized occurred_at column on integrity-verified reads.
	request.CreatedAt = request.CreatedAt.UTC().Truncate(time.Microsecond)
	manifest, err := s.manifests.GetManifest(ctx, request.ExperimentID, request.EvaluationID)
	if err != nil {
		return ValidationEvaluationDispatch{}, fmt.Errorf("resolve persisted validation evaluation manifest: %w", err)
	}
	if err := validateM13ValidationInput(manifest); err != nil {
		return ValidationEvaluationDispatch{}, err
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return ValidationEvaluationDispatch{}, fmt.Errorf("begin validation evaluation dispatch: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	attemptNumber, err := s.writer.NextAttemptNumberInTx(ctx, tx, request.ExperimentID, request.EvaluationID)
	if err != nil {
		return ValidationEvaluationDispatch{}, fmt.Errorf("reserve validation attempt number: %w", err)
	}
	// The manifest row is locked above. This history read therefore observes
	// every previously committed attempt and serializes concurrent submissions.
	history, err := s.attempts.ListAttempts(ctx, request.ExperimentID, request.EvaluationID)
	if err != nil {
		return ValidationEvaluationDispatch{}, fmt.Errorf("read validation submission history: %w", err)
	}
	if len(history) > 0 {
		last := history[len(history)-1]
		switch last.Outcome {
		case domain.ValidationAttemptAccepted:
			if last.JobID == "" {
				return ValidationEvaluationDispatch{}, fmt.Errorf("%w: legacy accepted attempt has no durable job reference", ErrValidationEvaluationAlreadyDone)
			}
			job, err := s.jobs.Get(ctx, last.JobID)
			if err != nil {
				return ValidationEvaluationDispatch{}, fmt.Errorf("read previously accepted validation job: %w", err)
			}
			if !validValidationEvaluationQueueBinding(job, request.ExperimentID, request.EvaluationID, last.AttemptNumber) {
				return ValidationEvaluationDispatch{}, fmt.Errorf("%w: persisted attempt is bound to a conflicting queue job", database.ErrInvalidValidationRecord)
			}
			_ = tx.Rollback(ctx)
			return ValidationEvaluationDispatch{
				ExperimentID: request.ExperimentID, Manifest: manifest,
				Attempt: last, Job: job, Created: false,
			}, nil
		case domain.ValidationAttemptCancelled:
			return ValidationEvaluationDispatch{}, ErrValidationEvaluationAlreadyDone
		case domain.ValidationAttemptFailed:
			// A failed admission has no queue job; a new explicit submission may
			// proceed as the next immutable logical attempt.
		default:
			return ValidationEvaluationDispatch{}, fmt.Errorf("%w: unsupported persisted attempt outcome %q", database.ErrInvalidValidationRecord, last.Outcome)
		}
	}
	if attemptNumber != len(history)+1 {
		return ValidationEvaluationDispatch{}, fmt.Errorf("%w: history changed while reserving next attempt", database.ErrInvalidValidationRecord)
	}
	if request.MaxAttempts == 0 {
		request.MaxAttempts = 3
	}

	if _, err := tx.Exec(ctx, "SAVEPOINT validation_queue_admission"); err != nil {
		return ValidationEvaluationDispatch{}, fmt.Errorf("create queue admission savepoint: %w", err)
	}
	idempotencyKey := validationEvaluationJobNamespace + request.ExperimentID + ":" + request.EvaluationID + fmt.Sprintf(":%d", attemptNumber)
	job, enqueueErr := s.queue.EnqueueInTx(ctx, tx, jobs.EnqueueRequest{
		JobType: ValidationEvaluationExecuteJobType, SchemaVersion: ValidationEvaluationExecuteJobSchema,
		Payload: map[string]any{
			"experiment_id":           request.ExperimentID,
			"evaluation_id":           request.EvaluationID,
			"manifest_schema_version": manifest.SchemaVersion,
		},
		CorrelationID: request.ExperimentID, IdempotencyKey: idempotencyKey,
		Priority: request.Priority, MaxAttempts: request.MaxAttempts, AvailableAt: request.CreatedAt,
	})
	if enqueueErr != nil {
		if _, rollbackErr := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT validation_queue_admission"); rollbackErr != nil {
			return ValidationEvaluationDispatch{}, errors.Join(
				fmt.Errorf("enqueue validation evaluation: %w", enqueueErr),
				fmt.Errorf("rollback failed queue admission savepoint: %w", rollbackErr),
			)
		}
		attempt, buildErr := domain.BuildValidationEvaluationAttempt(
			request.EvaluationID, attemptNumber, domain.ValidationAttemptFailed,
			request.CreatedAt, validationQueueAdmissionErrorCode(enqueueErr),
		)
		if buildErr != nil {
			return ValidationEvaluationDispatch{}, errors.Join(enqueueErr, buildErr)
		}
		if _, recordErr := s.writer.RecordAttemptInTx(ctx, tx, request.ExperimentID, request.EvaluationID, attempt); recordErr != nil {
			return ValidationEvaluationDispatch{}, errors.Join(
				fmt.Errorf("enqueue validation evaluation: %w", enqueueErr),
				fmt.Errorf("record failed validation submission attempt: %w", recordErr),
			)
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return ValidationEvaluationDispatch{}, errors.Join(
				fmt.Errorf("enqueue validation evaluation: %w", enqueueErr),
				fmt.Errorf("commit failed validation submission attempt: %w", commitErr),
			)
		}
		return ValidationEvaluationDispatch{ExperimentID: request.ExperimentID, Manifest: manifest, Attempt: attempt},
			fmt.Errorf("enqueue validation evaluation: %w", enqueueErr)
	}
	if !validValidationEvaluationQueueBinding(job, request.ExperimentID, request.EvaluationID, attemptNumber) ||
		job.IdempotencyKey != idempotencyKey {
		return ValidationEvaluationDispatch{}, fmt.Errorf("%w: idempotent queue job conflicts with immutable evaluation reference", ErrInvalidValidationDispatch)
	}
	attempt, err := domain.BuildValidationEvaluationAttemptWithJobID(
		request.EvaluationID, attemptNumber, domain.ValidationAttemptAccepted, request.CreatedAt, "", job.ID,
	)
	if err != nil {
		return ValidationEvaluationDispatch{}, fmt.Errorf("build accepted validation attempt: %w", err)
	}
	if _, err := s.writer.RecordAttemptInTx(ctx, tx, request.ExperimentID, request.EvaluationID, attempt); err != nil {
		return ValidationEvaluationDispatch{}, fmt.Errorf("record accepted validation submission attempt: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ValidationEvaluationDispatch{}, fmt.Errorf("commit atomic validation evaluation dispatch: %w", err)
	}
	return ValidationEvaluationDispatch{
		ExperimentID: request.ExperimentID, Manifest: manifest,
		Attempt: attempt, Job: job, Created: true,
	}, nil
}

func validateValidationEvaluationDispatchRequest(request ValidationEvaluationDispatchRequest) error {
	if !canonicalValidationExperimentID(request.ExperimentID) ||
		strings.TrimSpace(request.EvaluationID) != request.EvaluationID || !strings.HasPrefix(request.EvaluationID, "evaluation_") ||
		request.CreatedAt.IsZero() || request.CreatedAt.Location() != time.UTC {
		return fmt.Errorf("%w: canonical experiment/evaluation IDs and explicit UTC creation time are required", ErrInvalidValidationDispatch)
	}
	if request.MaxAttempts < 0 || request.MaxAttempts > 100 {
		return fmt.Errorf("%w: max attempts must be between zero (default) and 100", ErrInvalidValidationDispatch)
	}
	return nil
}

func canonicalValidationExperimentID(value string) bool {
	if len(value) != 36 || strings.ToLower(value) != value {
		return false
	}
	for i, r := range value {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if r != '-' {
				return false
			}
			continue
		}
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}

func validateM13ValidationInput(manifest domain.ValidationEvaluationManifest) error {
	if err := manifest.Input.Validate(); err != nil {
		return fmt.Errorf("%w: derived M13 input: %v", ErrInvalidValidationDispatch, err)
	}
	if err := backtest.ValidateBacktestEngineVersion(manifest.Input.EngineVersion); err != nil {
		return fmt.Errorf("%w: M13 engine version: %v", ErrInvalidValidationDispatch, err)
	}
	if err := backtest.ValidateCarryMarketSupport(manifest.Input.Scopes, manifest.Input.Portfolio); err != nil {
		return fmt.Errorf("%w: M13 carry-market support: %v", ErrInvalidValidationDispatch, err)
	}
	return nil
}

func validValidationEvaluationQueueBinding(job jobs.Job, experimentID, evaluationID string, attemptNumber int) bool {
	return job.ID != "" && job.JobType == ValidationEvaluationExecuteJobType &&
		job.SchemaVersion == ValidationEvaluationExecuteJobSchema && job.CorrelationID == experimentID &&
		reflect.DeepEqual(job.Payload, map[string]any{
			"experiment_id":           experimentID,
			"evaluation_id":           evaluationID,
			"manifest_schema_version": float64(domain.ValidationEvaluationSchemaVersion),
		}) &&
		job.IdempotencyKey == validationEvaluationJobNamespace+experimentID+":"+evaluationID+fmt.Sprintf(":%d", attemptNumber)
}

func validationQueueAdmissionErrorCode(err error) string {
	switch {
	case errors.Is(err, jobs.ErrQueueFull):
		return "queue_full"
	case errors.Is(err, jobs.ErrPayloadTooLarge):
		return "queue_payload_too_large"
	case errors.Is(err, jobs.ErrInvalidRequest):
		return "queue_request_invalid"
	default:
		return "queue_admission_failed"
	}
}
