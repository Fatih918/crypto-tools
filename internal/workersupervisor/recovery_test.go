package workersupervisor

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/workerprotocol"
)

type unavailableClaimRepository struct {
	*fakeRepository
	err error
}

func (r unavailableClaimRepository) Claim(context.Context, jobs.ClaimOptions) (jobs.Job, error) {
	return jobs.Job{}, r.err
}

func TestRunStopsWhenDatabaseUnavailableDuringClaim(t *testing.T) {
	databaseErr := errors.New("database unavailable")
	repository := unavailableClaimRepository{
		fakeRepository: &fakeRepository{},
		err:            databaseErr,
	}
	supervisor := testSupervisor(t, repository.fakeRepository, fakeExecutor{
		execute: func(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
			t.Fatal("executor must not run when claiming fails")
			return workerprotocol.JobResult{}, nil
		},
	})
	supervisor.repository = repository

	err := supervisor.Run(context.Background())
	if !errors.Is(err, databaseErr) {
		t.Fatalf("Run() error = %v, want wrapped database error", err)
	}
}

func TestHeartbeatDatabaseInterruptionStopsExecutorWithoutPersistingJobState(t *testing.T) {
	databaseErr := errors.New("database connection interrupted")
	repository := &fakeRepository{heartbeatErr: databaseErr}
	started := make(chan struct{})
	executor := fakeExecutor{execute: func(ctx context.Context, _ workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
		close(started)
		<-ctx.Done()
		return workerprotocol.JobResult{}, ctx.Err()
	}}
	observer := &recordingObserver{}
	supervisor, err := New(repository, executor, Config{
		WorkerID:          "worker-test",
		LeaseDuration:     3 * time.Second,
		HeartbeatInterval: 10 * time.Millisecond,
		PollInterval:      10 * time.Millisecond,
		Observer:          observer,
	})
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		done <- supervisor.executeJob(context.Background(), testJob())
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("executor did not start")
	}

	select {
	case err := <-done:
		if !errors.Is(err, databaseErr) {
			t.Fatalf("executeJob() error = %v, want wrapped database error", err)
		}
	case <-time.After(time.Second):
		t.Fatal("supervisor did not stop after heartbeat database interruption")
	}

	if repository.completed != nil {
		t.Fatalf("database interruption must not persist a result: %#v", repository.completed)
	}
	if repository.failure.Code != "" {
		t.Fatalf("database interruption must not persist a failure: %+v", repository.failure)
	}
	if observer.active != 0 {
		t.Fatalf("active job gauge = %d, want 0", observer.active)
	}
	if len(observer.heartbeats) != 1 || observer.heartbeats[0] != "error" {
		t.Fatalf("heartbeat telemetry = %#v, want [error]", observer.heartbeats)
	}
	if len(observer.outcomes) != 1 || observer.outcomes[0] != "error" {
		t.Fatalf("job outcome telemetry = %#v, want [error]", observer.outcomes)
	}
}
