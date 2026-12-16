package experiment

import (
	"context"
	"errors"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
)

func TestTestPartitionDispatchPostgresQueueAdmissionAcceptance(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	experimentID := submissionUUID(t)
	executionID := "test_partition_" + experimentID
	fingerprint := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	now := time.Now().UTC().Truncate(time.Microsecond)
	artifact := testDispatchSelectionReader{artifact: domainSelectionArtifact(fingerprint, "trial-selected")}
	execution := testDispatchExecutionReader{execution: domainTestExecution(executionID, fingerprint, "trial-selected")}

	t.Run("idempotent reference-only admission", func(t *testing.T) {
		queue, err := jobs.NewRepositoryWithConfig(pool, jobs.RepositoryConfig{MaxPendingJobs: 10000})
		if err != nil {
			t.Fatal(err)
		}
		service, err := NewTestPartitionDispatchServiceWithRepositories(pool, &artifact, &execution, queue)
		if err != nil {
			t.Fatal(err)
		}
		request := TestPartitionDispatchRequest{
			ExperimentID: experimentID, ArtifactFingerprint: fingerprint,
			TestPartitionExecutionID: executionID, CreatedAt: now, MaxAttempts: 2,
		}
		first, err := service.Dispatch(ctx, request)
		if err != nil {
			t.Fatalf("first PostgreSQL dispatch: %v", err)
		}
		second, err := service.Dispatch(ctx, request)
		if err != nil {
			t.Fatalf("idempotent PostgreSQL dispatch: %v", err)
		}
		if first.Job.ID != second.Job.ID {
			t.Fatalf("idempotent dispatch changed job ID: first=%s second=%s", first.Job.ID, second.Job.ID)
		}
		if first.Job.JobType != TestPartitionExecuteJobType ||
			first.Job.SchemaVersion != TestPartitionExecuteJobSchema ||
			first.Job.IdempotencyKey != testPartitionJobIdempotencyNS+experimentID+":"+executionID {
			t.Fatalf("unexpected persisted test job: %+v", first.Job)
		}
		if len(first.Job.Payload) != 2 ||
			first.Job.Payload["experiment_id"] != experimentID ||
			first.Job.Payload["test_partition_execution_id"] != executionID {
			t.Fatalf("persisted payload is not reference-only: %#v", first.Job.Payload)
		}
		if _, exists := first.Job.Payload["candles"]; exists {
			t.Fatal("test candles were embedded in queue payload")
		}

		var count int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.compute_jobs
			WHERE job_type=$1 AND idempotency_key=$2`,
			TestPartitionExecuteJobType, testPartitionJobIdempotencyNS+experimentID+":"+executionID,
		).Scan(&count); err != nil {
			t.Fatalf("count persisted final-test jobs: %v", err)
		}
		if count != 1 {
			t.Fatalf("persisted final-test jobs = %d, want exactly one", count)
		}
	})

	t.Run("queue capacity failure leaves no test job", func(t *testing.T) {
		capacityExperimentID := submissionUUID(t)
		capacityExecutionID := "test_partition_" + capacityExperimentID
		var pendingBefore int64
		if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM cip.compute_jobs WHERE status IN ('queued','running')").Scan(&pendingBefore); err != nil {
			t.Fatalf("count existing pending jobs: %v", err)
		}
		queue, err := jobs.NewRepositoryWithConfig(pool, jobs.RepositoryConfig{MaxPendingJobs: pendingBefore + 1})
		if err != nil {
			t.Fatal(err)
		}
		sentinel, err := queue.Enqueue(ctx, jobs.EnqueueRequest{
			JobType: "acceptance.capacity.sentinel", SchemaVersion: "cip.acceptance.sentinel.v1",
			Payload: map[string]any{"sentinel": true}, CorrelationID: capacityExperimentID,
			IdempotencyKey: "acceptance-capacity:" + capacityExperimentID,
			MaxAttempts:    1, AvailableAt: now,
		})
		if err != nil {
			t.Fatalf("fill bounded queue: %v", err)
		}
		if sentinel.Status != "queued" {
			t.Fatalf("sentinel status = %q, want queued", sentinel.Status)
		}

		capacityArtifact := testDispatchSelectionReader{artifact: domainSelectionArtifact(fingerprint, "trial-selected")}
		capacityExecution := testDispatchExecutionReader{execution: domainTestExecution(capacityExecutionID, fingerprint, "trial-selected")}
		service, err := NewTestPartitionDispatchServiceWithRepositories(pool, &capacityArtifact, &capacityExecution, queue)
		if err != nil {
			t.Fatal(err)
		}
		_, err = service.Dispatch(ctx, TestPartitionDispatchRequest{
			ExperimentID: capacityExperimentID, ArtifactFingerprint: fingerprint,
			TestPartitionExecutionID: capacityExecutionID, CreatedAt: now, MaxAttempts: 1,
		})
		if !errors.Is(err, jobs.ErrQueueFull) {
			t.Fatalf("dispatch error = %v, want jobs.ErrQueueFull", err)
		}
		var count int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.compute_jobs
			WHERE job_type=$1 AND idempotency_key=$2`,
			TestPartitionExecuteJobType, testPartitionJobIdempotencyNS+capacityExperimentID+":"+capacityExecutionID,
		).Scan(&count); err != nil {
			t.Fatalf("count jobs after capacity rejection: %v", err)
		}
		if count != 0 {
			t.Fatalf("final-test jobs persisted after queue-full rejection = %d, want zero", count)
		}
	})
}

// These helpers intentionally create only the immutable reference values
// consumed by the dispatcher. The real PostgreSQL queue is exercised below;
// frozen-artifact repository integrity and execution identity persistence
// have their own PostgreSQL acceptance coverage.
func domainSelectionArtifact(fingerprint, selectedTrialID string) domain.SelectionArtifact {
	return domain.SelectionArtifact{
		Fingerprint: fingerprint,
		Selection:   domain.SelectionResult{SelectedTrialID: selectedTrialID},
	}
}

func domainTestExecution(id, fingerprint, selectedTrialID string) domain.TestPartitionExecution {
	return domain.TestPartitionExecution{
		ID: id, SelectionArtifactFingerprint: fingerprint, SelectedTrialID: selectedTrialID,
	}
}
