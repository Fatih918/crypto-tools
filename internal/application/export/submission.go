package export

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	exportdomain "github.com/Fatih918/crypto-tools/internal/backtest/export"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	XLSXExportJobType           = "backtest.export.xlsx"
	XLSXExportJobSchema         = "cip.backtest.export.xlsx.v1"
	XLSXExportIdempotencyPrefix = "backtest-export:"
	XLSXExportSchemaVersion     = 1
)

var ErrInvalidSubmission = errors.New("invalid backtest export submission")

type SubmissionRequest struct {
	RunID               string
	ExportSchemaVersion int
	CorrelationID       string
	Priority            int16
	MaxAttempts         int
	CreatedAt           time.Time
}

type Submission struct {
	Export  exportdomain.Metadata
	Job     jobs.Job
	Created bool
}

type exportCreator interface {
	CreateQueuedInTx(context.Context, pgx.Tx, exportdomain.Metadata) (exportdomain.Metadata, bool, error)
}

type jobEnqueuer interface {
	EnqueueInTx(context.Context, pgx.Tx, jobs.EnqueueRequest) (jobs.Job, error)
}

type SubmissionService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	exports exportCreator
	jobs    jobEnqueuer
}

func NewSubmissionService(pool *pgxpool.Pool, maxPendingJobs int64) (*SubmissionService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	exports, err := database.NewBacktestExportRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize export repository: %w", err)
	}
	queue, err := jobs.NewRepositoryWithConfig(pool, jobs.RepositoryConfig{MaxPendingJobs: maxPendingJobs})
	if err != nil {
		return nil, fmt.Errorf("initialize compute job repository: %w", err)
	}
	return NewSubmissionServiceWithRepositories(pool, exports, queue)
}

func NewSubmissionServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	exports exportCreator,
	queue jobEnqueuer,
) (*SubmissionService, error) {
	if beginner == nil || exports == nil || queue == nil {
		return nil, errors.New("transaction manager, export repository and job queue are required")
	}
	return &SubmissionService{beginner: beginner, exports: exports, jobs: queue}, nil
}

// Submit creates or reuses the versioned export identity and its reference-only
// durable queue job atomically. It never reads result rows or generates a file.
func (s *SubmissionService) Submit(ctx context.Context, request SubmissionRequest) (Submission, error) {
	if s == nil || s.beginner == nil || s.exports == nil || s.jobs == nil {
		return Submission{}, errors.New("export submission service is not initialized")
	}
	if strings.TrimSpace(request.RunID) == "" || strings.TrimSpace(request.RunID) != request.RunID ||
		strings.TrimSpace(request.CorrelationID) == "" || request.ExportSchemaVersion != XLSXExportSchemaVersion ||
		request.MaxAttempts < 0 || request.MaxAttempts > 100 {
		return Submission{}, fmt.Errorf("%w: canonical run ID, correlation ID, supported schema version and valid attempts are required", ErrInvalidSubmission)
	}
	if request.CreatedAt.IsZero() {
		request.CreatedAt = time.Now().UTC()
	}
	request.CreatedAt = request.CreatedAt.UTC().Truncate(time.Microsecond)
	exportID, err := newExportUUID()
	if err != nil {
		return Submission{}, fmt.Errorf("generate export ID: %w", err)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return Submission{}, fmt.Errorf("begin export submission: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	metadata, created, err := s.exports.CreateQueuedInTx(ctx, tx, exportdomain.Metadata{
		ExportID: exportID, RunID: request.RunID, ExportSchemaVersion: request.ExportSchemaVersion,
		Status: exportdomain.StatusQueued, CreatedAt: request.CreatedAt, UpdatedAt: request.CreatedAt,
	})
	if err != nil {
		return Submission{}, fmt.Errorf("create or reuse export metadata: %w", err)
	}
	job, err := s.jobs.EnqueueInTx(ctx, tx, jobs.EnqueueRequest{
		JobType: XLSXExportJobType, SchemaVersion: XLSXExportJobSchema,
		Payload:        map[string]any{"export_id": metadata.ExportID, "export_schema_version": metadata.ExportSchemaVersion},
		CorrelationID:  request.CorrelationID,
		IdempotencyKey: XLSXExportIdempotencyPrefix + request.RunID + ":" + fmt.Sprint(request.ExportSchemaVersion),
		Priority:       request.Priority, MaxAttempts: request.MaxAttempts,
	})
	if err != nil {
		return Submission{}, fmt.Errorf("enqueue XLSX export: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Submission{}, fmt.Errorf("commit export submission: %w", err)
	}
	return Submission{Export: metadata, Job: job, Created: created}, nil
}

func newExportUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	encoded := make([]byte, 36)
	hex.Encode(encoded[0:8], value[0:4])
	encoded[8] = '-'
	hex.Encode(encoded[9:13], value[4:6])
	encoded[13] = '-'
	hex.Encode(encoded[14:18], value[6:8])
	encoded[18] = '-'
	hex.Encode(encoded[19:23], value[8:10])
	encoded[23] = '-'
	hex.Encode(encoded[24:36], value[10:16])
	return string(encoded), nil
}
