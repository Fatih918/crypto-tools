package experiment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	appBacktest "github.com/Fatih918/crypto-tools/internal/application/backtest"
	"reflect"
	"strings"
	"sync"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/strategy"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	SensitivityCandidateExecuteJobType   = "experiment.sensitivity_candidate.execute"
	SensitivityCandidateExecuteJobSchema = "cip.experiment.sensitivity_candidate.execute.v1"
)

var (
	ErrInvalidSensitivityDispatch  = errors.New("invalid sensitivity candidate dispatch")
	ErrInvalidSensitivityExecution = errors.New("invalid sensitivity candidate execution")
)

type sensitivityDefinitionResolver interface {
	Resolve(domainBacktest.StrategyIdentity) (strategy.Definition, error)
}
type SensitivityCandidateDispatchRequest struct {
	ExperimentID           string
	SensitivityFingerprint string
	CandidateID            string
	CreatedAt              time.Time
	Priority               int16
	MaxAttempts            int
}
type SensitivityCandidateDispatch struct {
	Manifest domain.SensitivityCandidateExecutionManifest
	Attempt  int
	Job      jobs.Job
	Created  bool
}
type SensitivityCandidateDispatchService struct {
	pool          *pgxpool.Pool
	plans         *database.ExperimentRepository
	sensitivities *database.ExperimentParameterSensitivityRepository
	executions    *database.ExperimentParameterSensitivityExecutionRepository
	definitions   sensitivityDefinitionResolver
	queue         interface {
		EnqueueInTx(context.Context, pgx.Tx, jobs.EnqueueRequest) (jobs.Job, error)
		Get(context.Context, string) (jobs.Job, error)
	}
}

func NewPostgresSensitivityCandidateDispatchService(pool *pgxpool.Pool, maxPending int64, definitions sensitivityDefinitionResolver) (*SensitivityCandidateDispatchService, error) {
	if pool == nil || definitions == nil {
		return nil, errors.New("PostgreSQL pool and strategy definition resolver are required")
	}
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		return nil, err
	}
	sens, err := database.NewExperimentParameterSensitivityRepository(pool)
	if err != nil {
		return nil, err
	}
	execs, err := database.NewExperimentParameterSensitivityExecutionRepository(pool)
	if err != nil {
		return nil, err
	}
	queue, err := jobs.NewRepositoryWithConfig(pool, jobs.RepositoryConfig{MaxPendingJobs: maxPending})
	if err != nil {
		return nil, err
	}
	return &SensitivityCandidateDispatchService{pool: pool, plans: plans, sensitivities: sens, executions: execs, definitions: definitions, queue: queue}, nil
}
func (s *SensitivityCandidateDispatchService) Submit(ctx context.Context, req SensitivityCandidateDispatchRequest) (SensitivityCandidateDispatch, error) {
	if s == nil || s.pool == nil || s.plans == nil || s.sensitivities == nil || s.executions == nil || s.definitions == nil || s.queue == nil {
		return SensitivityCandidateDispatch{}, errors.New("sensitivity dispatch service is not initialized")
	}
	if strings.TrimSpace(req.ExperimentID) != req.ExperimentID || req.ExperimentID == "" || len(req.SensitivityFingerprint) != 64 || strings.TrimSpace(req.CandidateID) != req.CandidateID || req.CandidateID == "" || req.CreatedAt.IsZero() || req.CreatedAt.Location() != time.UTC || req.MaxAttempts < 0 || req.MaxAttempts > 100 {
		return SensitivityCandidateDispatch{}, ErrInvalidSensitivityDispatch
	}
	parent, err := s.plans.Get(ctx, req.ExperimentID)
	if err != nil {
		return SensitivityCandidateDispatch{}, err
	}
	definition, err := s.definitions.Resolve(parent.Strategy)
	if err != nil {
		return SensitivityCandidateDispatch{}, err
	}
	sensitivity, err := s.sensitivities.Get(ctx, req.ExperimentID, req.SensitivityFingerprint, definition)
	if err != nil {
		return SensitivityCandidateDispatch{}, err
	}
	ordinal := -1
	for i, c := range sensitivity.Candidates {
		if c.ID == req.CandidateID {
			ordinal = i
			break
		}
	}
	if ordinal < 0 {
		return SensitivityCandidateDispatch{}, database.ErrSensitivityPlanNotFound
	}
	manifest, err := domain.BuildSensitivityCandidateExecutionManifest(sensitivity, parent, ordinal)
	if err != nil {
		return SensitivityCandidateDispatch{}, err
	}
	if _, err := s.executions.StoreManifest(ctx, req.ExperimentID, sensitivity, parent, manifest, req.CreatedAt); err != nil {
		return SensitivityCandidateDispatch{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SensitivityCandidateDispatch{}, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var locked string
	if err := tx.QueryRow(ctx, `SELECT candidate_id FROM cip.experiment_parameter_sensitivity_execution_manifests WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3 FOR UPDATE`, req.ExperimentID, req.SensitivityFingerprint, req.CandidateID).Scan(&locked); err != nil {
		return SensitivityCandidateDispatch{}, err
	}
	rows, err := tx.Query(ctx, `SELECT attempt_number,outcome,COALESCE(job_id::text,''),attempt_payload::text,attempt_sha256 FROM cip.experiment_parameter_sensitivity_execution_attempts WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3 ORDER BY attempt_number`, req.ExperimentID, req.SensitivityFingerprint, req.CandidateID)
	if err != nil {
		return SensitivityCandidateDispatch{}, err
	}
	type prior struct {
		n                             int
		outcome, job, payload, digest string
	}
	history := []prior{}
	for rows.Next() {
		var p prior
		if err := rows.Scan(&p.n, &p.outcome, &p.job, &p.payload, &p.digest); err != nil {
			rows.Close()
			return SensitivityCandidateDispatch{}, err
		}
		if p.n != len(history)+1 {
			return SensitivityCandidateDispatch{}, fmt.Errorf("%w: dispatch attempt history is not contiguous", database.ErrInvalidSensitivityRecord)
		}
		sum := sha256.Sum256([]byte(p.payload))
		if hex.EncodeToString(sum[:]) != p.digest {
			return SensitivityCandidateDispatch{}, fmt.Errorf("%w: dispatch attempt digest mismatch", database.ErrInvalidSensitivityRecord)
		}
		var decoded map[string]any
		if err := json.Unmarshal([]byte(p.payload), &decoded); err != nil {
			return SensitivityCandidateDispatch{}, database.ErrInvalidSensitivityRecord
		}
		number, ok := decoded["attempt_number"].(float64)
		if !ok || int(number) != p.n || decoded["outcome"] != p.outcome || decoded["job_id"] != p.job {
			return SensitivityCandidateDispatch{}, fmt.Errorf("%w: dispatch attempt columns differ from payload", database.ErrInvalidSensitivityRecord)
		}
		if (p.outcome == "accepted" && p.job == "") || (p.outcome == "failed" && p.job != "") ||
			(p.outcome != "accepted" && p.outcome != "failed") {
			return SensitivityCandidateDispatch{}, fmt.Errorf("%w: dispatch attempt outcome/job binding is invalid", database.ErrInvalidSensitivityRecord)
		}
		history = append(history, p)
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return SensitivityCandidateDispatch{}, rowsErr
	}
	if len(history) > 0 && history[len(history)-1].outcome == "accepted" {
		p := history[len(history)-1]
		job, err := s.queue.Get(ctx, p.job)
		if err != nil {
			return SensitivityCandidateDispatch{}, err
		}
		if !validSensitivityCandidateQueueBinding(job, req.ExperimentID, req.SensitivityFingerprint, req.CandidateID, p.n) {
			return SensitivityCandidateDispatch{}, database.ErrInvalidSensitivityRecord
		}
		_ = tx.Rollback(ctx)
		return SensitivityCandidateDispatch{Manifest: manifest, Attempt: p.n, Job: job}, nil
	}
	attempt := len(history) + 1
	if req.MaxAttempts == 0 {
		req.MaxAttempts = 3
	}
	if _, err := tx.Exec(ctx, "SAVEPOINT sensitivity_queue_admission"); err != nil {
		return SensitivityCandidateDispatch{}, err
	}
	idem := "sensitivity:candidate:" + req.ExperimentID + ":" + req.SensitivityFingerprint + ":" + req.CandidateID + fmt.Sprintf(":%d", attempt)
	job, enqueueErr := s.queue.EnqueueInTx(ctx, tx, jobs.EnqueueRequest{JobType: SensitivityCandidateExecuteJobType, SchemaVersion: SensitivityCandidateExecuteJobSchema, Payload: map[string]any{"experiment_id": req.ExperimentID, "sensitivity_fingerprint": req.SensitivityFingerprint, "candidate_id": req.CandidateID, "manifest_schema_version": domain.SensitivityCandidateExecutionManifestSchemaVersion}, CorrelationID: req.ExperimentID, IdempotencyKey: idem, Priority: req.Priority, MaxAttempts: req.MaxAttempts, AvailableAt: req.CreatedAt})
	outcome, jobID, code := "accepted", job.ID, ""
	if enqueueErr != nil {
		if _, e := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT sensitivity_queue_admission"); e != nil {
			return SensitivityCandidateDispatch{}, errors.Join(enqueueErr, e)
		}
		outcome, jobID, code = "failed", "", "queue_admission_failed"
		if errors.Is(enqueueErr, jobs.ErrQueueFull) {
			code = "queue_full"
		} else if errors.Is(enqueueErr, jobs.ErrPayloadTooLarge) {
			code = "queue_payload_too_large"
		}
	}
	payload, _ := json.Marshal(map[string]any{"attempt_number": attempt, "outcome": outcome, "job_id": jobID, "error_code": code, "occurred_at": req.CreatedAt})
	var canonical string
	if err := tx.QueryRow(ctx, "SELECT $1::jsonb::text", string(payload)).Scan(&canonical); err != nil {
		return SensitivityCandidateDispatch{}, err
	}
	sum := sha256.Sum256([]byte(canonical))
	if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_parameter_sensitivity_execution_attempts(experiment_id,sensitivity_fingerprint,candidate_id,attempt_number,outcome,job_id,error_code,occurred_at,attempt_payload,attempt_sha256) VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,NULLIF($7,''),$8,$9::jsonb,$10)`, req.ExperimentID, req.SensitivityFingerprint, req.CandidateID, attempt, outcome, jobID, code, req.CreatedAt, canonical, hex.EncodeToString(sum[:])); err != nil {
		return SensitivityCandidateDispatch{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SensitivityCandidateDispatch{}, err
	}
	if enqueueErr != nil {
		return SensitivityCandidateDispatch{Manifest: manifest, Attempt: attempt}, fmt.Errorf("enqueue sensitivity candidate: %w", enqueueErr)
	}
	if !validSensitivityCandidateQueueBinding(job, req.ExperimentID, req.SensitivityFingerprint, req.CandidateID, attempt) {
		return SensitivityCandidateDispatch{}, ErrInvalidSensitivityDispatch
	}
	return SensitivityCandidateDispatch{Manifest: manifest, Attempt: attempt, Job: job, Created: true}, nil
}
func validSensitivityCandidateQueueBinding(job jobs.Job, exp, fp, candidate string, attempt int) bool {
	expectedKey := "sensitivity:candidate:" + exp + ":" + fp + ":" + candidate + fmt.Sprintf(":%d", attempt)
	return job.ID != "" && job.JobType == SensitivityCandidateExecuteJobType && job.SchemaVersion == SensitivityCandidateExecuteJobSchema && job.CorrelationID == exp && job.IdempotencyKey == expectedKey && reflect.DeepEqual(job.Payload, map[string]any{"experiment_id": exp, "sensitivity_fingerprint": fp, "candidate_id": candidate, "manifest_schema_version": float64(domain.SensitivityCandidateExecutionManifestSchemaVersion)})
}

type sensitivityCandidateJobReference struct{ experimentID, sensitivityFingerprint, candidateID string }

func parseSensitivityCandidateJob(job jobs.Job) (sensitivityCandidateJobReference, error) {
	if job.JobType != SensitivityCandidateExecuteJobType || job.SchemaVersion != SensitivityCandidateExecuteJobSchema || job.ID == "" || len(job.Payload) != 4 {
		return sensitivityCandidateJobReference{}, errors.New("invalid sensitivity candidate job envelope")
	}
	exp, eok := job.Payload["experiment_id"].(string)
	fp, fok := job.Payload["sensitivity_fingerprint"].(string)
	candidate, cok := job.Payload["candidate_id"].(string)
	version, vok := validationIntegerPayload(job.Payload["manifest_schema_version"])
	if !eok || !fok || !cok || !vok || version != domain.SensitivityCandidateExecutionManifestSchemaVersion || strings.TrimSpace(exp) != exp || exp == "" || len(fp) != 64 || strings.TrimSpace(candidate) != candidate || candidate == "" || job.CorrelationID != exp {
		return sensitivityCandidateJobReference{}, errors.New("malformed or inconsistent sensitivity candidate references")
	}
	return sensitivityCandidateJobReference{exp, fp, candidate}, nil
}

type SensitivityCandidateStartRequest struct {
	ExperimentID, SensitivityFingerprint, CandidateID, JobID, WorkerID string
	QueueAttempt                                                       int
	StartedAt                                                          time.Time
}
type SensitivityCandidateStart struct {
	ExperimentID, SensitivityFingerprint, CandidateID, ExecutionID, JobID, BacktestRunID, InputFingerprint string
	QueueAttempt                                                                                           int
	ReusedExistingRun                                                                                      bool
}
type SensitivityCandidateStartService struct {
	pool          *pgxpool.Pool
	plans         *database.ExperimentRepository
	sensitivities *database.ExperimentParameterSensitivityRepository
	executions    *database.ExperimentParameterSensitivityExecutionRepository
	definitions   sensitivityDefinitionResolver
	runs          interface {
		CreateInTx(context.Context, pgx.Tx, domainBacktest.BacktestRunManifest) error
		EnsureRunningInTx(context.Context, pgx.Tx, string, time.Time) error
		AssertInputFingerprintInTx(context.Context, pgx.Tx, string, string) error
	}
	queue interface {
		AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
	}
}

func NewPostgresSensitivityCandidateStartService(pool *pgxpool.Pool, definitions sensitivityDefinitionResolver) (*SensitivityCandidateStartService, error) {
	if pool == nil || definitions == nil {
		return nil, errors.New("PostgreSQL pool and strategy resolver are required")
	}
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		return nil, err
	}
	sens, err := database.NewExperimentParameterSensitivityRepository(pool)
	if err != nil {
		return nil, err
	}
	execs, err := database.NewExperimentParameterSensitivityExecutionRepository(pool)
	if err != nil {
		return nil, err
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, err
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, err
	}
	return &SensitivityCandidateStartService{pool: pool, plans: plans, sensitivities: sens, executions: execs, definitions: definitions, runs: runs, queue: queue}, nil
}
func (s *SensitivityCandidateStartService) Start(ctx context.Context, req SensitivityCandidateStartRequest) (SensitivityCandidateStart, error) {
	if s == nil || s.pool == nil || s.plans == nil || s.sensitivities == nil || s.executions == nil || s.definitions == nil || s.runs == nil || s.queue == nil {
		return SensitivityCandidateStart{}, errors.New("sensitivity candidate start service is not initialized")
	}
	if req.ExperimentID == "" || len(req.SensitivityFingerprint) != 64 || req.CandidateID == "" || req.JobID == "" || req.WorkerID == "" || req.QueueAttempt < 1 || req.QueueAttempt > 100 || req.StartedAt.IsZero() || req.StartedAt.Location() != time.UTC {
		return SensitivityCandidateStart{}, ErrInvalidSensitivityExecution
	}
	parent, err := s.plans.Get(ctx, req.ExperimentID)
	if err != nil {
		return SensitivityCandidateStart{}, err
	}
	definition, err := s.definitions.Resolve(parent.Strategy)
	if err != nil {
		return SensitivityCandidateStart{}, err
	}
	sensitivity, err := s.sensitivities.Get(ctx, req.ExperimentID, req.SensitivityFingerprint, definition)
	if err != nil {
		return SensitivityCandidateStart{}, err
	}
	manifest, err := s.executions.GetManifest(ctx, req.ExperimentID, req.SensitivityFingerprint, req.CandidateID, sensitivity, parent)
	if err != nil {
		return SensitivityCandidateStart{}, err
	}
	if err := manifest.Input.Validate(); err != nil {
		return SensitivityCandidateStart{}, fmt.Errorf("%w: derived M13 input: %v", ErrInvalidSensitivityExecution, err)
	}
	if err := domainBacktest.ValidateBacktestEngineVersion(manifest.Input.EngineVersion); err != nil {
		return SensitivityCandidateStart{}, err
	}
	if err := domainBacktest.ValidateCarryMarketSupport(manifest.Input.Scopes, manifest.Input.Portfolio); err != nil {
		return SensitivityCandidateStart{}, fmt.Errorf("%w: M13 carry-market support: %v", ErrInvalidSensitivityExecution, err)
	}
	inputFP, err := domainBacktest.FingerprintBacktestInput(manifest.Input)
	if err != nil || inputFP != manifest.InputFingerprint {
		return SensitivityCandidateStart{}, ErrInvalidSensitivityExecution
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SensitivityCandidateStart{}, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := s.queue.AssertLeaseInTx(ctx, tx, req.JobID, req.WorkerID); err != nil {
		return SensitivityCandidateStart{}, err
	}
	proposed, err := newTrialRunID()
	if err != nil {
		return SensitivityCandidateStart{}, err
	}
	var runID string
	err = tx.QueryRow(ctx, `INSERT INTO cip.experiment_parameter_sensitivity_execution_runs(experiment_id,sensitivity_fingerprint,candidate_id,execution_id,job_id,run_id,input_fingerprint,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(experiment_id,sensitivity_fingerprint,candidate_id) DO NOTHING RETURNING run_id::text`,
		req.ExperimentID, req.SensitivityFingerprint, req.CandidateID, manifest.ExecutionID, req.JobID, proposed, inputFP, req.StartedAt).Scan(&runID)
	created := err == nil
	if errors.Is(err, pgx.ErrNoRows) {
		var oldJob, oldExecution, oldInput string
		if err := tx.QueryRow(ctx, `SELECT job_id::text,execution_id,input_fingerprint,run_id::text FROM cip.experiment_parameter_sensitivity_execution_runs WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3 FOR UPDATE`, req.ExperimentID, req.SensitivityFingerprint, req.CandidateID).Scan(&oldJob, &oldExecution, &oldInput, &runID); err != nil {
			return SensitivityCandidateStart{}, err
		}
		if oldJob != req.JobID || oldExecution != manifest.ExecutionID || oldInput != inputFP {
			return SensitivityCandidateStart{}, fmt.Errorf("%w: candidate is bound to another job or input", ErrInvalidSensitivityExecution)
		}
	} else if err != nil {
		return SensitivityCandidateStart{}, err
	}
	if created {
		run := domainBacktest.BacktestRunManifest{SchemaVersion: domainBacktest.BacktestRunManifestSchemaVersion, RunID: runID, Input: manifest.Input, InputFingerprint: inputFP, Status: domainBacktest.BacktestRunQueued, CreatedAt: req.StartedAt.UTC().Truncate(time.Microsecond), Warnings: []string{}, MissingData: []domainBacktest.BacktestMissingData{}}
		if err := s.runs.CreateInTx(ctx, tx, run); err != nil {
			return SensitivityCandidateStart{}, err
		}
	}
	if err := s.runs.AssertInputFingerprintInTx(ctx, tx, runID, inputFP); err != nil {
		return SensitivityCandidateStart{}, err
	}
	if err := s.runs.EnsureRunningInTx(ctx, tx, runID, req.StartedAt); err != nil {
		return SensitivityCandidateStart{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_parameter_sensitivity_execution_events(experiment_id,sensitivity_fingerprint,candidate_id,execution_id,job_id,run_id,queue_attempt,event_type,occurred_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,'started',$8) ON CONFLICT DO NOTHING`, req.ExperimentID, req.SensitivityFingerprint, req.CandidateID, manifest.ExecutionID, req.JobID, runID, req.QueueAttempt, req.StartedAt); err != nil {
		return SensitivityCandidateStart{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SensitivityCandidateStart{}, err
	}
	return SensitivityCandidateStart{ExperimentID: req.ExperimentID, SensitivityFingerprint: req.SensitivityFingerprint, CandidateID: req.CandidateID, ExecutionID: manifest.ExecutionID, JobID: req.JobID, BacktestRunID: runID, InputFingerprint: inputFP, QueueAttempt: req.QueueAttempt, ReusedExistingRun: !created}, nil
}

type SensitivityCandidateSuccessRequest struct {
	ExperimentID, SensitivityFingerprint, CandidateID, ExecutionID, JobID, BacktestRunID, WorkerID string
	QueueAttempt                                                                                   int
	FinishedAt                                                                                     time.Time
	Simulation                                                                                     domainBacktest.PortfolioSimulationResult
	Metrics                                                                                        domainBacktest.PerformanceMetrics
}
type SensitivityCandidateFailureRequest struct {
	ExperimentID, SensitivityFingerprint, CandidateID, ExecutionID, JobID, BacktestRunID, WorkerID string
	QueueAttempt                                                                                   int
	OccurredAt                                                                                     time.Time
	Failure                                                                                        jobs.JobError
	RetryDelay                                                                                     time.Duration
}
type SensitivityCandidateFinalizationService struct {
	pool    *pgxpool.Pool
	results interface {
		StoreInTx(context.Context, pgx.Tx, domainBacktest.PortfolioSimulationResult, domainBacktest.PerformanceMetrics) error
		ResultFingerprintInTx(context.Context, pgx.Tx, string) (string, error)
	}
	runs interface {
		AppendStatusInTx(context.Context, pgx.Tx, string, domainBacktest.BacktestRunStatus, time.Time) error
	}
	queue interface {
		AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
		CompleteInTx(context.Context, pgx.Tx, string, string, map[string]any) error
		FailInTx(context.Context, pgx.Tx, string, string, jobs.JobError, time.Duration) (string, error)
	}
}

func NewSensitivityCandidateFinalizationService(pool *pgxpool.Pool) (*SensitivityCandidateFinalizationService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	results, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		return nil, err
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, err
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, err
	}
	return &SensitivityCandidateFinalizationService{pool: pool, results: results, runs: runs, queue: queue}, nil
}
func (s *SensitivityCandidateFinalizationService) FinalizeSuccess(ctx context.Context, req SensitivityCandidateSuccessRequest) error {
	if s == nil || s.pool == nil || s.results == nil || s.runs == nil || s.queue == nil {
		return errors.New("sensitivity candidate finalizer is not initialized")
	}
	if !validSensitivityFinalizationRequest(req.ExperimentID, req.SensitivityFingerprint, req.CandidateID, req.ExecutionID, req.JobID, req.BacktestRunID, req.WorkerID, req.QueueAttempt, req.FinishedAt) || req.Simulation.RunID != req.BacktestRunID {
		return ErrInvalidSensitivityExecution
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := s.queue.AssertLeaseInTx(ctx, tx, req.JobID, req.WorkerID); err != nil {
		return err
	}
	if err := lockSensitivityCandidateRun(ctx, tx, req.ExperimentID, req.SensitivityFingerprint, req.CandidateID, req.ExecutionID, req.JobID, req.BacktestRunID); err != nil {
		return err
	}
	if err := s.results.StoreInTx(ctx, tx, req.Simulation, req.Metrics); err != nil {
		return err
	}
	resultFP, err := s.results.ResultFingerprintInTx(ctx, tx, req.BacktestRunID)
	if err != nil {
		return err
	}
	if err := s.runs.AppendStatusInTx(ctx, tx, req.BacktestRunID, domainBacktest.BacktestRunSucceeded, req.FinishedAt); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_parameter_sensitivity_execution_events(experiment_id,sensitivity_fingerprint,candidate_id,execution_id,job_id,run_id,queue_attempt,event_type,occurred_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,'succeeded',$8)`, req.ExperimentID, req.SensitivityFingerprint, req.CandidateID, req.ExecutionID, req.JobID, req.BacktestRunID, req.QueueAttempt, req.FinishedAt); err != nil {
		return err
	}
	if err := s.queue.CompleteInTx(ctx, tx, req.JobID, req.WorkerID, map[string]any{"experiment_id": req.ExperimentID, "sensitivity_fingerprint": req.SensitivityFingerprint, "candidate_id": req.CandidateID, "run_id": req.BacktestRunID, "result_fingerprint": resultFP, "status": "succeeded"}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *SensitivityCandidateFinalizationService) FinalizeFailure(ctx context.Context, req SensitivityCandidateFailureRequest) (string, error) {
	if s == nil || s.pool == nil || s.runs == nil || s.queue == nil {
		return "", errors.New("sensitivity candidate finalizer is not initialized")
	}
	if !validSensitivityFinalizationRequest(req.ExperimentID, req.SensitivityFingerprint, req.CandidateID, req.ExecutionID, req.JobID, req.BacktestRunID, req.WorkerID, req.QueueAttempt, req.OccurredAt) || req.Failure.Code == "" || req.Failure.Message == "" || req.RetryDelay < 0 {
		return "", ErrInvalidSensitivityExecution
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	next, err := s.queue.FailInTx(ctx, tx, req.JobID, req.WorkerID, req.Failure, req.RetryDelay)
	if err != nil {
		return "", err
	}
	if err := lockSensitivityCandidateRun(ctx, tx, req.ExperimentID, req.SensitivityFingerprint, req.CandidateID, req.ExecutionID, req.JobID, req.BacktestRunID); err != nil {
		return "", err
	}
	event, code := "retry_scheduled", req.Failure.Code
	if next == "failed" || next == "cancelled" {
		status := domainBacktest.BacktestRunFailed
		event = "failed"
		if next == "cancelled" {
			status = domainBacktest.BacktestRunCancelled
			event = "cancelled"
			code = ""
		}
		if err := s.runs.AppendStatusInTx(ctx, tx, req.BacktestRunID, status, req.OccurredAt); err != nil {
			return "", err
		}
	} else if next != "queued" {
		return "", fmt.Errorf("%w: unexpected queue transition %q", ErrInvalidSensitivityExecution, next)
	}
	if event == "failed" || event == "retry_scheduled" {
		_, err = tx.Exec(ctx, `INSERT INTO cip.experiment_parameter_sensitivity_execution_events(experiment_id,sensitivity_fingerprint,candidate_id,execution_id,job_id,run_id,queue_attempt,event_type,error_code,occurred_at)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, req.ExperimentID, req.SensitivityFingerprint, req.CandidateID, req.ExecutionID, req.JobID, req.BacktestRunID, req.QueueAttempt, event, code, req.OccurredAt)
	} else {
		_, err = tx.Exec(ctx, `INSERT INTO cip.experiment_parameter_sensitivity_execution_events(experiment_id,sensitivity_fingerprint,candidate_id,execution_id,job_id,run_id,queue_attempt,event_type,occurred_at)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, req.ExperimentID, req.SensitivityFingerprint, req.CandidateID, req.ExecutionID, req.JobID, req.BacktestRunID, req.QueueAttempt, event, req.OccurredAt)
	}
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return next, nil
}
func lockSensitivityCandidateRun(ctx context.Context, tx pgx.Tx, experimentID, sensitivityFingerprint, candidateID, executionID, jobID, runID string) error {
	var persistedExecution, persistedJob, persistedRun string
	err := tx.QueryRow(ctx, `SELECT execution_id,job_id::text,run_id::text FROM cip.experiment_parameter_sensitivity_execution_runs WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3 FOR UPDATE`, experimentID, sensitivityFingerprint, candidateID).Scan(&persistedExecution, &persistedJob, &persistedRun)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: candidate has no run binding", ErrInvalidSensitivityExecution)
	}
	if err != nil {
		return err
	}
	if persistedExecution != executionID || persistedJob != jobID || persistedRun != runID {
		return fmt.Errorf("%w: immutable candidate run binding mismatch", ErrInvalidSensitivityExecution)
	}
	return nil
}
func validSensitivityFinalizationRequest(exp, fp, candidate, execution, job, run, worker string, attempt int, at time.Time) bool {
	return exp != "" && len(fp) == 64 && candidate != "" && execution != "" && job != "" && run != "" && worker != "" && attempt >= 1 && attempt <= 100 && !at.IsZero() && at.Location() == time.UTC
}

type sensitivityExecutionPipeline interface {
	Execute(context.Context, string) (appBacktest.ExecutionOutput, error)
}
type ManagedSensitivityCandidateHandler struct {
	pipeline sensitivityExecutionPipeline
	start    *SensitivityCandidateStartService
	finalize *SensitivityCandidateFinalizationService
	now      func() time.Time
	mu       sync.Mutex
	started  map[string]SensitivityCandidateStart
}

func NewManagedSensitivityCandidateHandler(pipeline sensitivityExecutionPipeline, start *SensitivityCandidateStartService, finalize *SensitivityCandidateFinalizationService) (*ManagedSensitivityCandidateHandler, error) {
	if pipeline == nil || start == nil || finalize == nil {
		return nil, errors.New("M13 pipeline and candidate lifecycle services are required")
	}
	return &ManagedSensitivityCandidateHandler{pipeline: pipeline, start: start, finalize: finalize, now: func() time.Time { return time.Now().UTC() }, started: map[string]SensitivityCandidateStart{}}, nil
}
func NewPostgresManagedSensitivityCandidateHandler(pool *pgxpool.Pool, pipeline sensitivityExecutionPipeline, definitions sensitivityDefinitionResolver) (*ManagedSensitivityCandidateHandler, error) {
	start, err := NewPostgresSensitivityCandidateStartService(pool, definitions)
	if err != nil {
		return nil, err
	}
	finalize, err := NewSensitivityCandidateFinalizationService(pool)
	if err != nil {
		return nil, err
	}
	return NewManagedSensitivityCandidateHandler(pipeline, start, finalize)
}
func (h *ManagedSensitivityCandidateHandler) Start(ctx context.Context, job jobs.Job, workerID string) error {
	ref, err := parseSensitivityCandidateJob(job)
	if err != nil {
		return permanentTrialJobError("INVALID_SENSITIVITY_CANDIDATE_JOB", err)
	}
	if strings.TrimSpace(workerID) == "" {
		return permanentTrialJobError("INVALID_WORKER_ID", errors.New("worker ID is required"))
	}
	started, err := h.start.Start(ctx, SensitivityCandidateStartRequest{ExperimentID: ref.experimentID, SensitivityFingerprint: ref.sensitivityFingerprint, CandidateID: ref.candidateID, JobID: job.ID, WorkerID: workerID, QueueAttempt: job.Attempts, StartedAt: h.timestamp()})
	if err != nil {
		return fmt.Errorf("start candidate execution under active queue lease: %w", err)
	}
	if started.BacktestRunID == "" || started.JobID != job.ID || started.QueueAttempt != job.Attempts {
		return permanentTrialJobError("INVALID_SENSITIVITY_START_RESULT", errors.New("candidate start returned incomplete or mismatched binding"))
	}
	h.mu.Lock()
	h.started[job.ID] = started
	h.mu.Unlock()
	return nil
}
func (h *ManagedSensitivityCandidateHandler) Execute(ctx context.Context, job jobs.Job) (any, error) {
	ref, err := parseSensitivityCandidateJob(job)
	if err != nil {
		return nil, permanentTrialJobError("INVALID_SENSITIVITY_CANDIDATE_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok {
		return nil, permanentTrialJobError("SENSITIVITY_CANDIDATE_NOT_STARTED", errors.New("candidate must start under current lease"))
	}
	if started.ExperimentID != ref.experimentID || started.SensitivityFingerprint != ref.sensitivityFingerprint || started.CandidateID != ref.candidateID {
		return nil, permanentTrialJobError("SENSITIVITY_START_BINDING_MISMATCH", errors.New("started candidate differs from queue references"))
	}
	output, err := h.pipeline.Execute(ctx, started.BacktestRunID)
	if err != nil {
		return nil, classifyTrialExecutionError(err)
	}
	return output, nil
}
func (h *ManagedSensitivityCandidateHandler) FinalizeSuccess(ctx context.Context, job jobs.Job, workerID string, value any) error {
	ref, err := parseSensitivityCandidateJob(job)
	if err != nil {
		return permanentTrialJobError("INVALID_SENSITIVITY_CANDIDATE_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok {
		return errors.New("candidate start binding is missing")
	}
	output, ok := value.(appBacktest.ExecutionOutput)
	if !ok {
		return permanentTrialJobError("INVALID_SENSITIVITY_OUTPUT", fmt.Errorf("expected ExecutionOutput, received %T", value))
	}
	if output.Simulation.RunID != started.BacktestRunID {
		return permanentTrialJobError("SENSITIVITY_OUTPUT_RUN_MISMATCH", errors.New("M13 result run differs from immutable binding"))
	}
	err = h.finalize.FinalizeSuccess(ctx, SensitivityCandidateSuccessRequest{ExperimentID: ref.experimentID, SensitivityFingerprint: ref.sensitivityFingerprint, CandidateID: ref.candidateID, ExecutionID: started.ExecutionID, JobID: job.ID, BacktestRunID: started.BacktestRunID, WorkerID: workerID, QueueAttempt: job.Attempts, FinishedAt: h.timestamp(), Simulation: output.Simulation, Metrics: output.Metrics})
	if err == nil {
		h.deleteStarted(job.ID)
	}
	return err
}
func (h *ManagedSensitivityCandidateHandler) FinalizeFailure(ctx context.Context, job jobs.Job, workerID string, failure jobs.JobError, retryDelay time.Duration) (string, error) {
	ref, err := parseSensitivityCandidateJob(job)
	if err != nil {
		return "", permanentTrialJobError("INVALID_SENSITIVITY_CANDIDATE_JOB", err)
	}
	started, ok := h.getStarted(job.ID)
	if !ok {
		return "", errors.New("candidate start binding is missing")
	}
	status, err := h.finalize.FinalizeFailure(ctx, SensitivityCandidateFailureRequest{ExperimentID: ref.experimentID, SensitivityFingerprint: ref.sensitivityFingerprint, CandidateID: ref.candidateID, ExecutionID: started.ExecutionID, JobID: job.ID, BacktestRunID: started.BacktestRunID, WorkerID: workerID, QueueAttempt: job.Attempts, OccurredAt: h.timestamp(), Failure: failure, RetryDelay: retryDelay})
	if err == nil {
		h.deleteStarted(job.ID)
	}
	return status, err
}
func (h *ManagedSensitivityCandidateHandler) FinalizeCancellation(ctx context.Context, job jobs.Job, workerID string) error {
	status, err := h.FinalizeFailure(ctx, job, workerID, jobs.JobError{Code: "SENSITIVITY_CANDIDATE_CANCELLED", Message: "candidate execution cancellation requested", Retryable: false}, 0)
	if err != nil {
		return err
	}
	if status != "cancelled" {
		return fmt.Errorf("candidate cancellation returned status %q, want cancelled", status)
	}
	return nil
}
func (h *ManagedSensitivityCandidateHandler) getStarted(jobID string) (SensitivityCandidateStart, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v, ok := h.started[jobID]
	return v, ok
}
func (h *ManagedSensitivityCandidateHandler) deleteStarted(jobID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.started, jobID)
}
func (h *ManagedSensitivityCandidateHandler) timestamp() time.Time {
	if h != nil && h.now != nil {
		return h.now().UTC()
	}
	return time.Now().UTC()
}
