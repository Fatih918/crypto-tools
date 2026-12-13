// Package workersupervisor connects the durable Go job queue to isolated workers.
package workersupervisor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/workerprotocol"
)

type JobRepository interface {
	Claim(context.Context, jobs.ClaimOptions) (jobs.Job, error)
	Heartbeat(context.Context, string, string, time.Duration) (bool, error)
	Complete(context.Context, string, string, map[string]any) error
	Fail(context.Context, string, string, jobs.JobError, time.Duration) error
	AcknowledgeCancellation(context.Context, string, string) error
}

type JobExecutor interface {
	Execute(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error)
}

// ClassifiedManagedJobError lets a handler mark permanent validation errors.
type ClassifiedManagedJobError interface {
	JobFailure() jobs.JobError
}

// ManagedJobHandler owns domain execution and transactional lifecycle
// finalization for a specific queue job type. The supervisor still owns lease
// heartbeats and shutdown, but never independently completes/fails a managed
// job or acknowledges its cancellation.
type ManagedJobHandler interface {
	Start(context.Context, jobs.Job, string) error
	Execute(context.Context, jobs.Job) (any, error)
	FinalizeSuccess(context.Context, jobs.Job, string, any) error
	FinalizeFailure(context.Context, jobs.Job, string, jobs.JobError, time.Duration) (string, error)
	FinalizeCancellation(context.Context, jobs.Job, string) error
}

type Observer interface {
	ObservePoll(result string)
	ObserveClaimed()
	ObserveHeartbeat(result string)
	ObserveJobFinished(outcome string, elapsed time.Duration)
	AddActiveJobs(delta int64)
}

type Config struct {
	WorkerID          string
	LeaseDuration     time.Duration
	HeartbeatInterval time.Duration
	PollInterval      time.Duration
	RetryDelay        time.Duration
	Observer          Observer
	ManagedHandlers   map[string]ManagedJobHandler
}

type Supervisor struct {
	repository JobRepository
	executor   JobExecutor
	config     Config
}

func New(repository JobRepository, executor JobExecutor, config Config) (*Supervisor, error) {
	if repository == nil || executor == nil {
		return nil, errors.New("job repository and executor are required")
	}
	if strings.TrimSpace(config.WorkerID) == "" {
		return nil, errors.New("worker ID is required")
	}
	if config.LeaseDuration < 3*time.Second || config.LeaseDuration > 24*time.Hour {
		return nil, errors.New("lease duration must be between 3 seconds and 24 hours")
	}
	if config.HeartbeatInterval <= 0 || config.HeartbeatInterval*2 >= config.LeaseDuration {
		return nil, errors.New("heartbeat interval must be positive and less than half the lease duration")
	}
	if config.PollInterval <= 0 {
		return nil, errors.New("poll interval must be positive")
	}
	if config.RetryDelay < 0 {
		return nil, errors.New("retry delay must not be negative")
	}
	managedHandlers := make(map[string]ManagedJobHandler, len(config.ManagedHandlers))
	for jobType, handler := range config.ManagedHandlers {
		if strings.TrimSpace(jobType) == "" || strings.TrimSpace(jobType) != jobType || handler == nil {
			return nil, errors.New("managed job handlers require canonical job types and non-nil handlers")
		}
		managedHandlers[jobType] = handler
	}
	config.ManagedHandlers = managedHandlers
	return &Supervisor{repository: repository, executor: executor, config: config}, nil
}

// Run polls and executes one job at a time until ctx is cancelled.
// A shutdown interrupts the subprocess and leaves its lease to expire so another
// worker can safely reclaim the job; it does not incorrectly mark it failed.
func (s *Supervisor) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		job, err := s.repository.Claim(ctx, jobs.ClaimOptions{
			WorkerID: s.config.WorkerID, LeaseDuration: s.config.LeaseDuration,
		})
		if errors.Is(err, jobs.ErrNotFound) {
			if s.config.Observer != nil {
				s.config.Observer.ObservePoll("empty")
			}
			if !wait(ctx, s.config.PollInterval) {
				return nil
			}
			continue
		}
		if err != nil {
			if s.config.Observer != nil {
				s.config.Observer.ObservePoll("error")
			}
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("claim compute job: %w", err)
		}
		if s.config.Observer != nil {
			s.config.Observer.ObservePoll("claimed")
			s.config.Observer.ObserveClaimed()
		}
		if err := s.executeJob(ctx, job); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("execute compute job %s: %w", job.ID, err)
		}
	}
}

func (s *Supervisor) executeJob(parent context.Context, job jobs.Job) (returnErr error) {
	started := time.Now()
	outcome := "error"
	if s.config.Observer != nil {
		s.config.Observer.AddActiveJobs(1)
		defer func() {
			s.config.Observer.AddActiveJobs(-1)
			s.config.Observer.ObserveJobFinished(outcome, time.Since(started))
		}()
	}
	envelope := workerprotocol.JobEnvelope{
		SchemaVersion: workerprotocol.JobSchemaVersion,
		JobID:         job.ID,
		JobType:       job.JobType,
		CreatedAt:     job.CreatedAt,
		CorrelationID: job.CorrelationID,
		Payload:       job.Payload,
	}
	managedHandler := s.config.ManagedHandlers[job.JobType]
	if managedHandler == nil && (strings.HasPrefix(job.JobType, "backtest.") || strings.HasPrefix(job.JobType, "experiment.")) {
		// Domain-managed jobs must never fall through to the generic Python worker.
		// A missing handler is a permanent deployment/configuration error; fail
		// closed without pretending the domain execution took place.
		code := "UNSUPPORTED_MANAGED_JOB_TYPE"
		message := "no managed handler is registered for this domain job type"
		if strings.HasPrefix(job.JobType, "backtest.") {
			code = "UNSUPPORTED_BACKTEST_JOB_TYPE"
			message = "no managed handler is registered for this backtest job type"
		} else {
			code = "UNSUPPORTED_EXPERIMENT_JOB_TYPE"
			message = "no managed handler is registered for this experiment job type"
		}
		outcome = "failed"
		if err := s.repository.Fail(parent, job.ID, s.config.WorkerID, jobs.JobError{
			Code: code, Message: message, Retryable: false,
		}, 0); err != nil {
			outcome = "error"
			return fmt.Errorf("fail unsupported managed job type: %w", err)
		}
		return nil
	}
	if managedHandler != nil {
		if err := managedHandler.Start(parent, job, s.config.WorkerID); err != nil {
			return fmt.Errorf("start managed job lifecycle: %w", err)
		}
	}

	executionCtx, cancelExecution := context.WithCancel(parent)
	defer cancelExecution()

	resultCh := make(chan executionResult, 1)
	go func() {
		if managedHandler != nil {
			value, err := managedHandler.Execute(executionCtx, job)
			resultCh <- executionResult{managedValue: value, err: err}
			return
		}
		result, err := s.executor.Execute(executionCtx, envelope)
		resultCh <- executionResult{result: result, err: err}
	}()

	heartbeat := time.NewTicker(s.config.HeartbeatInterval)
	defer heartbeat.Stop()

	for {
		select {
		case <-parent.Done():
			outcome = "shutdown"
			cancelExecution()
			// The lease intentionally remains active until expiry. This is safer
			// than persisting a failure during an unclean shutdown.
			return nil

		case completed := <-resultCh:
			if parent.Err() != nil {
				outcome = "shutdown"
				return nil
			}
			if completed.err != nil {
				failure := jobs.JobError{
					Code: "WORKER_PROCESS_FAILED", Message: "worker process failed", Retryable: true,
				}
				if managedHandler != nil {
					failure.Code = "WORKER_EXECUTION_FAILED"
					failure.Message = "managed job execution failed"
				}
				var classified ClassifiedManagedJobError
				if errors.As(completed.err, &classified) {
					if candidate := classified.JobFailure(); strings.TrimSpace(candidate.Code) != "" && strings.TrimSpace(candidate.Message) != "" {
						failure = candidate
					}
				}
				var finalizeErr error
				if managedHandler != nil {
					outcome, finalizeErr = s.finalizeManagedFailure(parent, managedHandler, job, failure)
				} else {
					outcome = "failed"
					finalizeErr = s.repository.Fail(parent, job.ID, s.config.WorkerID, failure, s.config.RetryDelay)
					if finalizeErr != nil {
						outcome = "error"
					}
				}
				return finalizeErr
			}
			if managedHandler != nil {
				if err := managedHandler.FinalizeSuccess(parent, job, s.config.WorkerID, completed.managedValue); err != nil {
					if errors.Is(err, jobs.ErrCancellationRequested) {
						outcome = "cancelled"
						if cancelErr := managedHandler.FinalizeCancellation(parent, job, s.config.WorkerID); cancelErr != nil {
							outcome = "error"
							return fmt.Errorf("finalize managed cancellation after success race: %w", cancelErr)
						}
						return nil
					}
					outcome = "error"
					return fmt.Errorf("finalize managed job success: %w", err)
				}
				outcome = "succeeded"
				return nil
			}
			jobOutcome, err := s.persistResult(parent, job.ID, completed.result)
			outcome = jobOutcome
			return err

		case <-heartbeat.C:
			cancelRequested, err := s.repository.Heartbeat(parent, job.ID, s.config.WorkerID, s.config.LeaseDuration)
			if err != nil {
				if s.config.Observer != nil {
					if errors.Is(err, jobs.ErrLeaseLost) {
						s.config.Observer.ObserveHeartbeat("lease_lost")
					} else {
						s.config.Observer.ObserveHeartbeat("error")
					}
				}
				cancelExecution()
				if errors.Is(err, jobs.ErrLeaseLost) {
					outcome = "lease_lost"
					return nil
				}
				return fmt.Errorf("renew job lease: %w", err)
			}
			if s.config.Observer != nil {
				if cancelRequested {
					s.config.Observer.ObserveHeartbeat("cancellation_requested")
				} else {
					s.config.Observer.ObserveHeartbeat("renewed")
				}
			}
			if cancelRequested {
				outcome = "cancelled"
				cancelExecution()
				<-resultCh
				if managedHandler != nil {
					if err := managedHandler.FinalizeCancellation(parent, job, s.config.WorkerID); err != nil {
						outcome = "error"
						return fmt.Errorf("finalize managed job cancellation: %w", err)
					}
				} else if err := s.repository.AcknowledgeCancellation(parent, job.ID, s.config.WorkerID); err != nil {
					outcome = "error"
					return err
				}
				return nil
			}
		}
	}
}

type executionResult struct {
	result       workerprotocol.JobResult
	managedValue any
	err          error
}

func (s *Supervisor) finalizeManagedFailure(ctx context.Context, handler ManagedJobHandler, job jobs.Job, failure jobs.JobError) (string, error) {
	status, err := handler.FinalizeFailure(ctx, job, s.config.WorkerID, failure, s.config.RetryDelay)
	if err != nil {
		return "error", fmt.Errorf("finalize managed job failure: %w", err)
	}
	switch status {
	case "queued":
		return "retrying", nil
	case "failed":
		return "failed", nil
	case "cancelled":
		return "cancelled", nil
	default:
		return "error", fmt.Errorf("managed job finalizer returned unsupported queue status %q", status)
	}
}

func (s *Supervisor) persistResult(ctx context.Context, jobID string, result workerprotocol.JobResult) (string, error) {
	persistFailure := func(failure jobs.JobError, retryDelay time.Duration) (string, error) {
		if err := s.repository.Fail(ctx, jobID, s.config.WorkerID, failure, retryDelay); err != nil {
			return "error", err
		}
		return "failed", nil
	}

	switch result.Status {
	case "succeeded":
		err := s.repository.Complete(ctx, jobID, s.config.WorkerID, result.Output)
		if errors.Is(err, jobs.ErrResultTooLarge) {
			return persistFailure(jobs.JobError{
				Code: "RESULT_TOO_LARGE", Message: "worker result exceeded the persistence size limit", Retryable: false,
			}, 0)
		}
		if err != nil {
			return "error", err
		}
		return "succeeded", nil
	case "failed":
		if result.Error == nil {
			return persistFailure(jobs.JobError{
				Code: "INVALID_WORKER_RESULT", Message: "worker returned a failed result without an error", Retryable: false,
			}, 0)
		}
		return persistFailure(jobs.JobError{
			Code: result.Error.Code, Message: result.Error.Message, Retryable: result.Error.Retryable,
		}, s.config.RetryDelay)
	case "cancelled":
		// Cancellation is only authoritative when the queue has a persisted request.
		// Without one, classify it as an unexpected retryable worker termination.
		return persistFailure(jobs.JobError{
			Code: "UNREQUESTED_WORKER_CANCELLATION", Message: "worker cancelled without a queue cancellation request", Retryable: true,
		}, s.config.RetryDelay)
	default:
		return persistFailure(jobs.JobError{
			Code: "INVALID_WORKER_RESULT", Message: "worker returned an unsupported result status", Retryable: false,
		}, 0)
	}
}

func wait(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
