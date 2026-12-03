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
	executionCtx, cancelExecution := context.WithCancel(parent)
	defer cancelExecution()

	resultCh := make(chan executionResult, 1)
	go func() {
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
				outcome = "failed"
				err := s.repository.Fail(parent, job.ID, s.config.WorkerID, jobs.JobError{
					Code: "WORKER_PROCESS_FAILED", Message: "worker process failed", Retryable: true,
				}, s.config.RetryDelay)
				if err != nil {
					outcome = "error"
				}
				return err
			}
			switch completed.result.Status {
			case "succeeded":
				outcome = "succeeded"
			case "failed":
				outcome = "failed"
			case "cancelled":
				outcome = "cancelled"
			default:
				outcome = "error"
			}
			err := s.persistResult(parent, job.ID, completed.result)
			if err != nil {
				outcome = "error"
			}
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
				if err := s.repository.AcknowledgeCancellation(parent, job.ID, s.config.WorkerID); err != nil {
					outcome = "error"
					return err
				}
				return nil
			}
		}
	}
}

type executionResult struct {
	result workerprotocol.JobResult
	err    error
}

func (s *Supervisor) persistResult(ctx context.Context, jobID string, result workerprotocol.JobResult) (string, error) {
	switch result.Status {
	case "succeeded":
		err := s.repository.Complete(ctx, jobID, s.config.WorkerID, result.Output)
		if errors.Is(err, jobs.ErrResultTooLarge) {
			if failErr := s.repository.Fail(ctx, jobID, s.config.WorkerID, jobs.JobError{
				Code: "RESULT_TOO_LARGE", Message: "worker result exceeded the persistence size limit", Retryable: false,
			}, 0); failErr != nil {
				return "error", failErr
			}
			return "failed", nil
		}
		return "succeeded", err
	case "failed":
		if result.Error == nil {
			return "failed", s.repository.Fail(ctx, jobID, s.config.WorkerID, jobs.JobError{
				Code: "INVALID_WORKER_RESULT", Message: "worker returned a failed result without an error", Retryable: false,
			}, 0)
		}
		return "failed", s.repository.Fail(ctx, jobID, s.config.WorkerID, jobs.JobError{
			Code: result.Error.Code, Message: result.Error.Message, Retryable: result.Error.Retryable,
		}, s.config.RetryDelay)
	case "cancelled":
		// Cancellation is only authoritative when the queue has a persisted request.
		// Without one, classify it as an unexpected retryable worker termination.
		return "failed", s.repository.Fail(ctx, jobID, s.config.WorkerID, jobs.JobError{
			Code: "UNREQUESTED_WORKER_CANCELLATION", Message: "worker cancelled without a queue cancellation request", Retryable: true,
		}, s.config.RetryDelay)
	default:
		return "failed", s.repository.Fail(ctx, jobID, s.config.WorkerID, jobs.JobError{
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
