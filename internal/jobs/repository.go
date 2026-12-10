package jobs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound              = errors.New("job not found")
	ErrLeaseLost             = errors.New("job lease is no longer owned by worker")
	ErrCancellationRequested = errors.New("job cancellation was requested")
	ErrInvalidRequest        = errors.New("invalid job request")
	ErrResultConflict        = errors.New("job already completed with a different result")
	ErrQueueFull             = errors.New("compute job queue is at capacity")
	ErrPayloadTooLarge       = errors.New("compute job payload exceeds size limit")
	ErrResultTooLarge        = errors.New("compute job result exceeds size limit")
)

const (
	DefaultMaxPendingJobs = int64(10000)
	MaxJobPayloadBytes    = 1 << 20
	MaxJobResultBytes     = 1 << 20
	queueAdmissionLockID  = int64(0x4349505155455545)
)

type Repository struct {
	pool           *pgxpool.Pool
	maxPendingJobs int64
}

type RepositoryConfig struct {
	MaxPendingJobs int64
}

func NewRepository(pool *pgxpool.Pool) (*Repository, error) {
	return NewRepositoryWithConfig(pool, RepositoryConfig{MaxPendingJobs: DefaultMaxPendingJobs})
}

func NewRepositoryWithConfig(pool *pgxpool.Pool, config RepositoryConfig) (*Repository, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	if config.MaxPendingJobs <= 0 {
		return nil, fmt.Errorf("%w: max pending jobs must be positive", ErrInvalidRequest)
	}
	return &Repository{pool: pool, maxPendingJobs: config.MaxPendingJobs}, nil
}

type EnqueueRequest struct {
	JobType        string
	SchemaVersion  string
	Payload        map[string]any
	CorrelationID  string
	IdempotencyKey string
	Priority       int16
	MaxAttempts    int
	AvailableAt    time.Time
}

type Job struct {
	ID                string
	JobType           string
	SchemaVersion     string
	Payload           map[string]any
	Status            string
	Priority          int16
	Attempts          int
	MaxAttempts       int
	AvailableAt       time.Time
	LeaseOwner        string
	LeaseExpiresAt    *time.Time
	HeartbeatAt       *time.Time
	CorrelationID     string
	IdempotencyKey    string
	Result            map[string]any
	Error             map[string]any
	CancelRequestedAt *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
	StartedAt         *time.Time
	CompletedAt       *time.Time
}

type ClaimOptions struct {
	WorkerID      string
	LeaseDuration time.Duration
}

type JobError struct {
	Code      string
	Message   string
	Retryable bool
}

func (r *Repository) Enqueue(ctx context.Context, request EnqueueRequest) (Job, error) {
	if strings.TrimSpace(request.JobType) == "" ||
		strings.TrimSpace(request.SchemaVersion) == "" ||
		strings.TrimSpace(request.CorrelationID) == "" ||
		request.MaxAttempts < 0 {
		return Job{}, fmt.Errorf("%w: job type, schema version, correlation ID and valid max attempts are required", ErrInvalidRequest)
	}
	if request.MaxAttempts == 0 {
		request.MaxAttempts = 3
	}
	if request.MaxAttempts < 1 || request.MaxAttempts > 100 {
		return Job{}, fmt.Errorf("%w: max attempts must be between 1 and 100", ErrInvalidRequest)
	}
	if request.Payload == nil {
		request.Payload = map[string]any{}
	}

	payload, err := json.Marshal(request.Payload)
	if err != nil {
		return Job{}, fmt.Errorf("%w: encode payload: %v", ErrInvalidRequest, err)
	}
	if len(payload) > MaxJobPayloadBytes {
		return Job{}, fmt.Errorf("%w: maximum is %d bytes", ErrPayloadTooLarge, MaxJobPayloadBytes)
	}
	id, err := newUUID()
	if err != nil {
		return Job{}, fmt.Errorf("generate job ID: %w", err)
	}
	if request.AvailableAt.IsZero() {
		request.AvailableAt = time.Now().UTC()
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Job{}, fmt.Errorf("begin enqueue transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	// Serialize admission checks so concurrent producers cannot exceed the
	// configured pending-job limit.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", queueAdmissionLockID); err != nil {
		return Job{}, fmt.Errorf("lock queue admission: %w", err)
	}

	if request.IdempotencyKey != "" {
		existing, lookupErr := scanJob(tx.QueryRow(ctx,
			"SELECT "+jobColumns+" FROM cip.compute_jobs WHERE job_type=$1 AND idempotency_key=$2",
			request.JobType, request.IdempotencyKey))
		if lookupErr == nil {
			if err := tx.Commit(ctx); err != nil {
				return Job{}, fmt.Errorf("commit idempotent enqueue lookup: %w", err)
			}
			return existing, nil
		}
		if !errors.Is(lookupErr, pgx.ErrNoRows) {
			return Job{}, fmt.Errorf("lookup idempotent job: %w", lookupErr)
		}
	}

	var pending int64
	if err := tx.QueryRow(ctx,
		"SELECT COUNT(*) FROM cip.compute_jobs WHERE status IN ('queued','running')",
	).Scan(&pending); err != nil {
		return Job{}, fmt.Errorf("count pending compute jobs: %w", err)
	}
	if pending >= r.maxPendingJobs {
		return Job{}, fmt.Errorf("%w: limit is %d pending jobs", ErrQueueFull, r.maxPendingJobs)
	}

	row := tx.QueryRow(ctx, `
		INSERT INTO cip.compute_jobs
			(id, job_type, schema_version, payload, correlation_id, idempotency_key, priority, max_attempts, available_at)
		VALUES ($1, $2, $3, $4::jsonb, $5, NULLIF($6, ''), $7, $8, $9)
		ON CONFLICT (job_type, idempotency_key) WHERE idempotency_key IS NOT NULL DO NOTHING
		RETURNING `+jobColumns,
		id, request.JobType, request.SchemaVersion, payload, request.CorrelationID,
		request.IdempotencyKey, request.Priority, request.MaxAttempts, request.AvailableAt)
	job, err := scanJob(row)
	if errors.Is(err, pgx.ErrNoRows) && request.IdempotencyKey != "" {
		job, err = scanJob(tx.QueryRow(ctx,
			"SELECT "+jobColumns+" FROM cip.compute_jobs WHERE job_type=$1 AND idempotency_key=$2",
			request.JobType, request.IdempotencyKey))
	}
	if err != nil {
		return Job{}, fmt.Errorf("insert compute job: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Job{}, fmt.Errorf("commit compute job enqueue: %w", err)
	}
	return job, nil
}

func (r *Repository) Get(ctx context.Context, jobID string) (Job, error) {
	job, err := scanJob(r.pool.QueryRow(ctx,
		`SELECT `+jobColumns+` FROM cip.compute_jobs WHERE id=$1`, jobID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, fmt.Errorf("get job: %w", err)
	}
	return job, nil
}

func (r *Repository) Claim(ctx context.Context, options ClaimOptions) (Job, error) {
	if strings.TrimSpace(options.WorkerID) == "" ||
		options.LeaseDuration < time.Second ||
		options.LeaseDuration > 24*time.Hour {
		return Job{}, fmt.Errorf("%w: worker ID and lease duration between 1s and 24h are required", ErrInvalidRequest)
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Job{}, fmt.Errorf("begin claim transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	_, err = tx.Exec(ctx, `
		UPDATE cip.compute_jobs
		SET status=CASE WHEN cancel_requested_at IS NOT NULL THEN 'cancelled' ELSE 'failed' END,
			lease_owner=NULL, lease_expires_at=NULL,
			error=CASE WHEN cancel_requested_at IS NOT NULL THEN NULL ELSE
				jsonb_build_object('code','LEASE_EXPIRED','message','worker lease expired after maximum attempts','retryable',false)
			END,
			completed_at=NOW(), updated_at=NOW()
		WHERE status='running' AND lease_expires_at <= NOW()
			AND (attempts >= max_attempts OR cancel_requested_at IS NOT NULL)`)
	if err != nil {
		return Job{}, fmt.Errorf("expire exhausted jobs: %w", err)
	}

	row := tx.QueryRow(ctx, `
		WITH candidate AS (
			SELECT id FROM cip.compute_jobs
			WHERE ((status='queued' AND available_at <= NOW())
				OR (status='running' AND lease_expires_at <= NOW() AND attempts < max_attempts))
				AND cancel_requested_at IS NULL
			ORDER BY priority DESC, available_at, created_at
			LIMIT 1 FOR UPDATE SKIP LOCKED
		)
		UPDATE cip.compute_jobs AS job
		SET status='running', attempts=job.attempts+1, lease_owner=$1,
			lease_expires_at=NOW()+($2 * INTERVAL '1 second'), heartbeat_at=NOW(), error=NULL,
			started_at=COALESCE(job.started_at,NOW()), updated_at=NOW()
		FROM candidate WHERE job.id=candidate.id
		RETURNING `+jobColumnsQualified,
		options.WorkerID, options.LeaseDuration.Seconds())
	job, err := scanJob(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Commit stale-lease cleanup even when no runnable job is available.
			// Returning before commit would roll the cleanup back in the deferred
			// rollback below, leaving expired cancellations stuck as running.
			if commitErr := tx.Commit(ctx); commitErr != nil {
				return Job{}, fmt.Errorf("commit expired job cleanup: %w", commitErr)
			}
			return Job{}, ErrNotFound
		}
		return Job{}, fmt.Errorf("claim job: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Job{}, fmt.Errorf("commit job claim: %w", err)
	}
	return job, nil
}

func (r *Repository) Heartbeat(ctx context.Context, jobID, workerID string, leaseDuration time.Duration) (bool, error) {
	if leaseDuration < time.Second || leaseDuration > 24*time.Hour {
		return false, fmt.Errorf("%w: invalid lease duration", ErrInvalidRequest)
	}

	var cancelRequested bool
	err := r.pool.QueryRow(ctx, `
		UPDATE cip.compute_jobs
		SET heartbeat_at=NOW(), lease_expires_at=NOW()+($3 * INTERVAL '1 second'), updated_at=NOW()
		WHERE id=$1 AND status='running' AND lease_owner=$2 AND lease_expires_at > NOW()
		RETURNING cancel_requested_at IS NOT NULL`,
		jobID, workerID, leaseDuration.Seconds()).Scan(&cancelRequested)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrLeaseLost
	}
	if err != nil {
		return false, fmt.Errorf("heartbeat job: %w", err)
	}
	return cancelRequested, nil
}

func (r *Repository) Complete(ctx context.Context, jobID, workerID string, result map[string]any) error {
	if result == nil {
		result = map[string]any{}
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("%w: encode result: %v", ErrInvalidRequest, err)
	}
	if len(encoded) > MaxJobResultBytes {
		return fmt.Errorf("%w: maximum is %d bytes", ErrResultTooLarge, MaxJobResultBytes)
	}

	tag, err := r.pool.Exec(ctx, `
		UPDATE cip.compute_jobs SET status='succeeded', result=$3::jsonb,
			lease_owner=NULL, lease_expires_at=NULL, completed_at=NOW(), updated_at=NOW()
		WHERE id=$1 AND status='running' AND lease_owner=$2 AND lease_expires_at > NOW()
			AND cancel_requested_at IS NULL`, jobID, workerID, encoded)
	if err != nil {
		return fmt.Errorf("complete job: %w", err)
	}
	if tag.RowsAffected() == 0 {
		existing, getErr := r.Get(ctx, jobID)
		if getErr != nil {
			return ErrLeaseLost
		}
		if existing.Status == "succeeded" {
			previous, marshalErr := json.Marshal(existing.Result)
			if marshalErr == nil && bytes.Equal(previous, encoded) {
				return nil
			}
			return ErrResultConflict
		}
		return ErrLeaseLost
	}
	return nil
}

// CompleteInTx marks a job successful under the caller's transaction and
// verifies that the worker still owns an unexpired lease. The caller controls
// commit/rollback so queue completion can be atomic with domain finalization.
func (r *Repository) CompleteInTx(ctx context.Context, tx pgx.Tx, jobID, workerID string, result map[string]any) error {
	if r == nil || tx == nil || strings.TrimSpace(jobID) == "" || strings.TrimSpace(workerID) == "" {
		return fmt.Errorf("%w: repository, transaction, job ID and worker ID are required", ErrInvalidRequest)
	}
	if result == nil {
		result = map[string]any{}
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("%w: encode result: %v", ErrInvalidRequest, err)
	}
	if len(encoded) > MaxJobResultBytes {
		return fmt.Errorf("%w: maximum is %d bytes", ErrResultTooLarge, MaxJobResultBytes)
	}

	var status, leaseOwner string
	var leaseActive, cancelRequested bool
	err = tx.QueryRow(ctx, `
		SELECT status, COALESCE(lease_owner,''), lease_expires_at > NOW(),
			cancel_requested_at IS NOT NULL
		FROM cip.compute_jobs WHERE id=$1 FOR UPDATE
	`, jobID).Scan(&status, &leaseOwner, &leaseActive, &cancelRequested)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock job for transactional completion: %w", err)
	}
	if status != "running" || leaseOwner != workerID || !leaseActive {
		return ErrLeaseLost
	}
	if cancelRequested {
		return ErrCancellationRequested
	}

	tag, err := tx.Exec(ctx, `
		UPDATE cip.compute_jobs SET status='succeeded', result=$3::jsonb,
			lease_owner=NULL, lease_expires_at=NULL, completed_at=NOW(), updated_at=NOW()
		WHERE id=$1 AND status='running' AND lease_owner=$2
			AND lease_expires_at > NOW() AND cancel_requested_at IS NULL
	`, jobID, workerID, encoded)
	if err != nil {
		return fmt.Errorf("complete job in transaction: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (r *Repository) Fail(ctx context.Context, jobID, workerID string, failure JobError, retryDelay time.Duration) error {
	if strings.TrimSpace(failure.Code) == "" ||
		strings.TrimSpace(failure.Message) == "" ||
		retryDelay < 0 {
		return fmt.Errorf("%w: failure code, message and non-negative retry delay are required", ErrInvalidRequest)
	}
	encoded, err := json.Marshal(map[string]any{
		"code": failure.Code, "message": failure.Message, "retryable": failure.Retryable,
	})
	if err != nil {
		return fmt.Errorf("encode job error: %w", err)
	}

	tag, err := r.pool.Exec(ctx, `
		UPDATE cip.compute_jobs SET
			status=CASE WHEN cancel_requested_at IS NOT NULL THEN 'cancelled'
				WHEN $3 AND attempts < max_attempts THEN 'queued' ELSE 'failed' END,
			available_at=CASE WHEN $3 AND attempts < max_attempts AND cancel_requested_at IS NULL
				THEN NOW()+($4 * INTERVAL '1 second') ELSE available_at END,
			error=$5::jsonb, lease_owner=NULL, lease_expires_at=NULL,
			completed_at=CASE WHEN $3 AND attempts < max_attempts AND cancel_requested_at IS NULL
				THEN NULL ELSE NOW() END,
			updated_at=NOW()
		WHERE id=$1 AND status='running' AND lease_owner=$2 AND lease_expires_at > NOW()`,
		jobID, workerID, failure.Retryable, retryDelay.Seconds(), encoded)
	if err != nil {
		return fmt.Errorf("fail job: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (r *Repository) Cancel(ctx context.Context, jobID string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE cip.compute_jobs SET
			status=CASE WHEN status='queued' THEN 'cancelled' ELSE status END,
			cancel_requested_at=CASE WHEN status='running' THEN NOW() ELSE cancel_requested_at END,
			completed_at=CASE WHEN status='queued' THEN NOW() ELSE completed_at END,
			updated_at=NOW()
		WHERE id=$1 AND status IN ('queued','running')`, jobID)
	if err != nil {
		return fmt.Errorf("cancel job: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repository) AcknowledgeCancellation(ctx context.Context, jobID, workerID string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE cip.compute_jobs SET status='cancelled', lease_owner=NULL, lease_expires_at=NULL,
			completed_at=NOW(), updated_at=NOW()
		WHERE id=$1 AND status='running' AND lease_owner=$2 AND lease_expires_at > NOW()
			AND cancel_requested_at IS NOT NULL`, jobID, workerID)
	if err != nil {
		return fmt.Errorf("acknowledge job cancellation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

const jobColumns = `id::text, job_type, schema_version, payload, status, priority, attempts, max_attempts,
	available_at, COALESCE(lease_owner,''), lease_expires_at, heartbeat_at, correlation_id::text,
	COALESCE(idempotency_key,''), result, error, cancel_requested_at, created_at, updated_at, started_at, completed_at`

const jobColumnsQualified = `job.id::text, job.job_type, job.schema_version, job.payload, job.status, job.priority,
	job.attempts, job.max_attempts, job.available_at, COALESCE(job.lease_owner,''), job.lease_expires_at,
	job.heartbeat_at, job.correlation_id::text, COALESCE(job.idempotency_key,''), job.result, job.error,
	job.cancel_requested_at, job.created_at, job.updated_at, job.started_at, job.completed_at`

type scanner interface {
	Scan(...any) error
}

func scanJob(row scanner) (Job, error) {
	var job Job
	var payload, result, failure []byte
	err := row.Scan(
		&job.ID, &job.JobType, &job.SchemaVersion, &payload, &job.Status, &job.Priority,
		&job.Attempts, &job.MaxAttempts, &job.AvailableAt, &job.LeaseOwner, &job.LeaseExpiresAt,
		&job.HeartbeatAt, &job.CorrelationID, &job.IdempotencyKey, &result, &failure,
		&job.CancelRequestedAt, &job.CreatedAt, &job.UpdatedAt, &job.StartedAt, &job.CompletedAt,
	)
	if err != nil {
		return Job{}, err
	}
	if err := json.Unmarshal(payload, &job.Payload); err != nil {
		return Job{}, fmt.Errorf("decode job payload: %w", err)
	}
	if len(result) > 0 {
		if err := json.Unmarshal(result, &job.Result); err != nil {
			return Job{}, fmt.Errorf("decode job result: %w", err)
		}
	}
	if len(failure) > 0 {
		if err := json.Unmarshal(failure, &job.Error); err != nil {
			return Job{}, fmt.Errorf("decode job error: %w", err)
		}
	}
	return job, nil
}

func newUUID() (string, error) {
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

// EnqueueInTx admits a job using a caller-owned transaction. The caller owns
// commit/rollback so queue admission can be atomic with related domain writes.
func (r *Repository) EnqueueInTx(ctx context.Context, tx pgx.Tx, request EnqueueRequest) (Job, error) {
	if r == nil || tx == nil {
		return Job{}, fmt.Errorf("%w: repository and transaction are required", ErrInvalidRequest)
	}
	if strings.TrimSpace(request.JobType) == "" ||
		strings.TrimSpace(request.SchemaVersion) == "" ||
		strings.TrimSpace(request.CorrelationID) == "" ||
		request.MaxAttempts < 0 {
		return Job{}, fmt.Errorf("%w: job type, schema version, correlation ID and valid max attempts are required", ErrInvalidRequest)
	}
	if request.MaxAttempts == 0 {
		request.MaxAttempts = 3
	}
	if request.MaxAttempts < 1 || request.MaxAttempts > 100 {
		return Job{}, fmt.Errorf("%w: max attempts must be between 1 and 100", ErrInvalidRequest)
	}
	if request.Payload == nil {
		request.Payload = map[string]any{}
	}
	payload, err := json.Marshal(request.Payload)
	if err != nil {
		return Job{}, fmt.Errorf("%w: encode payload: %v", ErrInvalidRequest, err)
	}
	if len(payload) > MaxJobPayloadBytes {
		return Job{}, fmt.Errorf("%w: maximum is %d bytes", ErrPayloadTooLarge, MaxJobPayloadBytes)
	}
	id, err := newUUID()
	if err != nil {
		return Job{}, fmt.Errorf("generate job ID: %w", err)
	}
	if request.AvailableAt.IsZero() {
		request.AvailableAt = time.Now().UTC()
	}

	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", queueAdmissionLockID); err != nil {
		return Job{}, fmt.Errorf("lock queue admission: %w", err)
	}
	if request.IdempotencyKey != "" {
		existing, lookupErr := scanJob(tx.QueryRow(ctx,
			"SELECT "+jobColumns+" FROM cip.compute_jobs WHERE job_type=$1 AND idempotency_key=$2",
			request.JobType, request.IdempotencyKey))
		if lookupErr == nil {
			return existing, nil
		}
		if !errors.Is(lookupErr, pgx.ErrNoRows) {
			return Job{}, fmt.Errorf("lookup idempotent job: %w", lookupErr)
		}
	}
	var pending int64
	if err := tx.QueryRow(ctx,
		"SELECT COUNT(*) FROM cip.compute_jobs WHERE status IN ('queued','running')",
	).Scan(&pending); err != nil {
		return Job{}, fmt.Errorf("count pending compute jobs: %w", err)
	}
	if pending >= r.maxPendingJobs {
		return Job{}, fmt.Errorf("%w: limit is %d pending jobs", ErrQueueFull, r.maxPendingJobs)
	}
	row := tx.QueryRow(ctx, `
		INSERT INTO cip.compute_jobs
			(id, job_type, schema_version, payload, correlation_id, idempotency_key, priority, max_attempts, available_at)
		VALUES ($1, $2, $3, $4::jsonb, $5, NULLIF($6, ''), $7, $8, $9)
		ON CONFLICT (job_type, idempotency_key) WHERE idempotency_key IS NOT NULL DO NOTHING
		RETURNING `+jobColumns,
		id, request.JobType, request.SchemaVersion, payload, request.CorrelationID,
		request.IdempotencyKey, request.Priority, request.MaxAttempts, request.AvailableAt)
	job, err := scanJob(row)
	if errors.Is(err, pgx.ErrNoRows) && request.IdempotencyKey != "" {
		job, err = scanJob(tx.QueryRow(ctx,
			"SELECT "+jobColumns+" FROM cip.compute_jobs WHERE job_type=$1 AND idempotency_key=$2",
			request.JobType, request.IdempotencyKey))
	}
	if err != nil {
		return Job{}, fmt.Errorf("insert compute job: %w", err)
	}
	return job, nil
}

// FailInTx persists a worker failure under the caller-owned transaction.
// Retryable failures with attempts remaining return the job to queued; a
// requested cancellation takes precedence; otherwise the job becomes failed.
// The returned status lets the application append a matching terminal run
// event only when the queue transition is terminal.
func (r *Repository) FailInTx(ctx context.Context, tx pgx.Tx, jobID, workerID string, failure JobError, retryDelay time.Duration) (string, error) {
	if r == nil || tx == nil || strings.TrimSpace(jobID) == "" || strings.TrimSpace(workerID) == "" ||
		strings.TrimSpace(failure.Code) == "" || strings.TrimSpace(failure.Message) == "" || retryDelay < 0 {
		return "", fmt.Errorf("%w: repository, transaction, job, worker, failure and non-negative retry delay are required", ErrInvalidRequest)
	}
	encoded, err := json.Marshal(map[string]any{
		"code": failure.Code, "message": failure.Message, "retryable": failure.Retryable,
	})
	if err != nil {
		return "", fmt.Errorf("%w: encode job error: %v", ErrInvalidRequest, err)
	}
	var status, leaseOwner string
	var leaseActive, cancelRequested bool
	var attempts, maxAttempts int
	err = tx.QueryRow(ctx, `
		SELECT status, COALESCE(lease_owner,''), lease_expires_at > NOW(),
			cancel_requested_at IS NOT NULL, attempts, max_attempts
		FROM cip.compute_jobs WHERE id=$1 FOR UPDATE
	`, jobID).Scan(&status, &leaseOwner, &leaseActive, &cancelRequested, &attempts, &maxAttempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("lock job for transactional failure: %w", err)
	}
	if status != "running" || leaseOwner != workerID || !leaseActive {
		return "", ErrLeaseLost
	}
	nextStatus := "failed"
	if cancelRequested {
		nextStatus = "cancelled"
	} else if failure.Retryable && attempts < maxAttempts {
		nextStatus = "queued"
	}
	_, err = tx.Exec(ctx, `
		UPDATE cip.compute_jobs SET status=$3, error=$4::jsonb,
			available_at=CASE WHEN $3='queued' THEN NOW()+($5 * INTERVAL '1 second') ELSE available_at END,
			lease_owner=NULL, lease_expires_at=NULL,
			completed_at=CASE WHEN $3='queued' THEN NULL ELSE NOW() END,
			updated_at=NOW()
		WHERE id=$1 AND status='running' AND lease_owner=$2
	`, jobID, workerID, nextStatus, encoded, retryDelay.Seconds())
	if err != nil {
		return "", fmt.Errorf("persist transactional job failure: %w", err)
	}
	return nextStatus, nil
}


// AssertLeaseInTx verifies that the worker owns the active running lease.
// It locks the queue row until the caller commits or rolls back. A persisted
// cancellation request is intentionally not rejected here: the caller may
// need to append the run's running event before routing cancellation through
// FailureFinalizationService, which commits both lifecycle states atomically.
func (r *Repository) AssertLeaseInTx(ctx context.Context, tx pgx.Tx, jobID, workerID string) error {
	if r == nil || tx == nil || strings.TrimSpace(jobID) == "" || strings.TrimSpace(workerID) == "" {
		return fmt.Errorf("%w: repository, transaction, job ID and worker ID are required", ErrInvalidRequest)
	}
	var status, leaseOwner string
	var leaseActive bool
	err := tx.QueryRow(ctx, `
		SELECT status, COALESCE(lease_owner,''), lease_expires_at > NOW()
		FROM cip.compute_jobs WHERE id=$1 FOR UPDATE
	`, jobID).Scan(&status, &leaseOwner, &leaseActive)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("verify job lease: %w", err)
	}
	if status != "running" || leaseOwner != workerID || !leaseActive {
		return ErrLeaseLost
	}
	return nil
}
