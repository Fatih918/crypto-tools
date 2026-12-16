package experiment

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultEvidenceAssemblyBatchSize   = 4
	defaultEvidenceAssemblyMaxAttempts = 8
	defaultEvidenceAssemblyLease       = 10 * time.Minute
	maxEvidenceAssemblyBackoff         = 15 * time.Minute
)

type partitionEvidenceStore interface {
	Store(context.Context, string, string, time.Time) (domainExperiment.PartitionSampleEvidence, bool, error)
}

type evidenceAssemblyTask struct {
	experimentID string
	executionID  string
	attempt      int
	token        string
	createdAt    time.Time
}

// PartitionEvidenceAssemblyProcessor claims durable outbox tasks, reconstructs
// evidence from authoritative M13 records, and completes/retries with a fenced
// claim token. It never changes the completed partition or M13 lifecycle.
type PartitionEvidenceAssemblyProcessor struct {
	pool         *pgxpool.Pool
	store        partitionEvidenceStore
	logger       *slog.Logger
	workerID     string
	batchSize    int
	maxAttempts  int
	lease        time.Duration
	pollInterval time.Duration
	experimentID string
}

type PartitionEvidenceAssemblyConfig struct {
	WorkerID     string
	BatchSize    int
	MaxAttempts  int
	Lease        time.Duration
	PollInterval time.Duration
	ExperimentID string // Optional scope; empty processes the global outbox.
	Logger       *slog.Logger
}

func NewPartitionEvidenceAssemblyProcessor(
	pool *pgxpool.Pool,
	store partitionEvidenceStore,
	cfg PartitionEvidenceAssemblyConfig,
) (*PartitionEvidenceAssemblyProcessor, error) {
	if pool == nil || store == nil {
		return nil, errors.New("PostgreSQL pool and evidence repository are required")
	}
	cfg.WorkerID = strings.TrimSpace(cfg.WorkerID)
	if cfg.WorkerID == "" {
		return nil, errors.New("evidence assembly worker ID is required")
	}
	if cfg.BatchSize == 0 {
		cfg.BatchSize = defaultEvidenceAssemblyBatchSize
	}
	if cfg.MaxAttempts == 0 {
		cfg.MaxAttempts = defaultEvidenceAssemblyMaxAttempts
	}
	if cfg.Lease == 0 {
		cfg.Lease = defaultEvidenceAssemblyLease
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = time.Second
	}
	if cfg.BatchSize < 1 || cfg.BatchSize > 32 ||
		cfg.MaxAttempts < 1 || cfg.MaxAttempts > 32 ||
		cfg.Lease < time.Minute || cfg.PollInterval < 100*time.Millisecond {
		return nil, errors.New("invalid evidence assembly processor bounds")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &PartitionEvidenceAssemblyProcessor{
		pool:         pool,
		store:        store,
		logger:       cfg.Logger,
		workerID:     cfg.WorkerID,
		batchSize:    cfg.BatchSize,
		maxAttempts:  cfg.MaxAttempts,
		lease:        cfg.Lease,
		pollInterval: cfg.PollInterval,
		experimentID: strings.TrimSpace(cfg.ExperimentID),
	}, nil
}

// Run polls until cancellation. Database claim failures are logged and retried;
// individual task failures are durably retried without stopping other tasks.
func (p *PartitionEvidenceAssemblyProcessor) Run(ctx context.Context) error {
	if p == nil || p.pool == nil {
		return errors.New("evidence assembly processor is not initialized")
	}
	ticker := time.NewTicker(p.pollInterval)
	defer ticker.Stop()
	for {
		if _, err := p.RunOnce(ctx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			p.logger.Error("evidence assembly batch claim failed", "worker_id", p.workerID, "error", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// RunOnce claims at most the configured batch size and processes it serially,
// keeping memory and concurrent database pressure bounded.
func (p *PartitionEvidenceAssemblyProcessor) RunOnce(ctx context.Context) (int, error) {
	if p == nil || p.pool == nil || p.store == nil {
		return 0, errors.New("evidence assembly processor is not initialized")
	}
	tasks, err := p.claim(ctx)
	if err != nil {
		return 0, err
	}
	for _, task := range tasks {
		if err := ctx.Err(); err != nil {
			return len(tasks), err
		}
		artifact, created, storeErr := p.store.Store(
			ctx,
			task.experimentID,
			task.executionID,
			task.createdAt.UTC(),
		)
		if storeErr != nil {
			// Do not mutate the durable claim after shutdown begins. Leaving the
			// processing lease fenced allows another worker to recover it after
			// expiry, without requiring a database write on a cancelled context.
			if ctx.Err() != nil {
				return len(tasks), ctx.Err()
			}
			if err := p.retry(ctx, task, storeErr); err != nil {
				p.logger.Error(
					"evidence assembly retry state could not be persisted",
					"experiment_id", task.experimentID,
					"partition_execution_id", task.executionID,
					"error", err,
				)
			} else {
				p.logger.Warn(
					"partition evidence assembly deferred",
					"experiment_id", task.experimentID,
					"partition_execution_id", task.executionID,
					"attempt", task.attempt,
					"error", storeErr,
				)
			}
			continue
		}
		if err := p.complete(ctx, task); err != nil {
			p.logger.Error(
				"partition evidence assembled but outbox completion failed; lease recovery will retry idempotently",
				"experiment_id", task.experimentID,
				"partition_execution_id", task.executionID,
				"evidence_fingerprint", artifact.Fingerprint,
				"error", err,
			)
			continue
		}
		p.logger.Info(
			"partition evidence assembled",
			"experiment_id", task.experimentID,
			"partition_execution_id", task.executionID,
			"attempt", task.attempt,
			"created", created,
			"sample_count", len(artifact.Windows),
			"evidence_fingerprint", artifact.Fingerprint,
		)
	}
	return len(tasks), nil
}

func (p *PartitionEvidenceAssemblyProcessor) claim(ctx context.Context) ([]evidenceAssemblyTask, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin evidence outbox claim: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// A worker that crashes on its final allowed attempt must not strand the
	// row forever in processing. Expired exhausted leases become terminal.
	_, err = tx.Exec(ctx, `UPDATE cip.experiment_partition_evidence_assembly_outbox
		SET status='failed', locked_at=NULL, claim_token=NULL,
		    last_error=COALESCE(last_error, 'claim lease expired after maximum attempts')
		WHERE ($3::text = '' OR experiment_id::text = $3)
		  AND status='processing'
		  AND locked_at < NOW() - ($1::bigint * INTERVAL '1 microsecond')
		  AND attempts >= $2`,
		p.lease.Microseconds(),
		p.maxAttempts,
		p.experimentID,
	)
	if err != nil {
		return nil, fmt.Errorf("expire exhausted evidence claims: %w", err)
	}

	rows, err := tx.Query(ctx, `WITH candidates AS (
		SELECT experiment_id, partition_execution_id
		FROM cip.experiment_partition_evidence_assembly_outbox
		WHERE ($4::text = '' OR experiment_id::text = $4)
		  AND attempts < $2 AND (
			(status IN ('pending','failed') AND available_at <= NOW())
			OR (status='processing' AND locked_at < NOW() - ($1::bigint * INTERVAL '1 microsecond'))
		)
		ORDER BY available_at, created_at, experiment_id, partition_execution_id
		LIMIT $3
		FOR UPDATE SKIP LOCKED
	)
	UPDATE cip.experiment_partition_evidence_assembly_outbox AS outbox
	SET status='processing', attempts=outbox.attempts+1, locked_at=NOW(),
	    claim_token=gen_random_uuid()::text, last_error=NULL
	FROM candidates
	WHERE outbox.experiment_id=candidates.experiment_id
	  AND outbox.partition_execution_id=candidates.partition_execution_id
	RETURNING outbox.experiment_id::text, outbox.partition_execution_id,
	          outbox.attempts, outbox.claim_token, outbox.created_at`,
		p.lease.Microseconds(),
		p.maxAttempts,
		p.batchSize,
		p.experimentID,
	)
	if err != nil {
		return nil, fmt.Errorf("claim evidence outbox tasks: %w", err)
	}
	defer rows.Close()

	var tasks []evidenceAssemblyTask
	for rows.Next() {
		var task evidenceAssemblyTask
		if err := rows.Scan(
			&task.experimentID,
			&task.executionID,
			&task.attempt,
			&task.token,
			&task.createdAt,
		); err != nil {
			return nil, fmt.Errorf("scan evidence outbox claim: %w", err)
		}
		task.createdAt = task.createdAt.UTC()
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate evidence outbox claims: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit evidence outbox claims: %w", err)
	}
	return tasks, nil
}

func (p *PartitionEvidenceAssemblyProcessor) complete(ctx context.Context, task evidenceAssemblyTask) error {
	tag, err := p.pool.Exec(ctx, `UPDATE cip.experiment_partition_evidence_assembly_outbox
		SET status='completed', completed_at=NOW(), locked_at=NULL, claim_token=NULL, last_error=NULL
		WHERE experiment_id=$1 AND partition_execution_id=$2
		  AND status='processing' AND claim_token=$3`,
		task.experimentID,
		task.executionID,
		task.token,
	)
	if err != nil {
		return fmt.Errorf("complete evidence outbox task: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("evidence outbox claim was lost before completion")
	}
	return nil
}

func (p *PartitionEvidenceAssemblyProcessor) retry(ctx context.Context, task evidenceAssemblyTask, cause error) error {
	message := strings.TrimSpace(cause.Error())
	if len(message) > 2000 {
		message = message[:2000]
	}
	nextStatus := "pending"
	delay := evidenceAssemblyBackoff(task.attempt)
	if task.attempt >= p.maxAttempts {
		nextStatus = "failed"
		delay = 0
	}
	tag, err := p.pool.Exec(ctx, `UPDATE cip.experiment_partition_evidence_assembly_outbox
		SET status=$4, available_at=NOW()+($5::bigint * INTERVAL '1 microsecond'), locked_at=NULL,
		    claim_token=NULL, last_error=$6
		WHERE experiment_id=$1 AND partition_execution_id=$2
		  AND status='processing' AND claim_token=$3`,
		task.experimentID,
		task.executionID,
		task.token,
		nextStatus,
		delay.Microseconds(),
		message,
	)
	if err != nil {
		return fmt.Errorf("persist evidence assembly retry: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("evidence outbox claim was lost before retry transition")
	}
	if nextStatus == "failed" {
		p.logger.Error(
			"partition evidence assembly exhausted retries",
			"experiment_id", task.experimentID,
			"partition_execution_id", task.executionID,
			"attempt", task.attempt,
			"error", message,
		)
	}
	return nil
}

func evidenceAssemblyBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := time.Second * time.Duration(1<<min(attempt-1, 10))
	if delay > maxEvidenceAssemblyBackoff {
		return maxEvidenceAssemblyBackoff
	}
	return delay
}
