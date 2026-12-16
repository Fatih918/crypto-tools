package experiment

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/jackc/pgx/v5"
)

type testDispatchTx struct {
	pgx.Tx
	committed  bool
	rolledBack bool
}

func (tx *testDispatchTx) Commit(context.Context) error {
	tx.committed = true
	return nil
}

func (tx *testDispatchTx) Rollback(context.Context) error {
	tx.rolledBack = true
	return nil
}

type testDispatchBeginner struct {
	tx    *testDispatchTx
	calls int
	order *[]string
}

func (b *testDispatchBeginner) Begin(context.Context) (pgx.Tx, error) {
	b.calls++
	if b.order != nil {
		*b.order = append(*b.order, "begin")
	}
	return b.tx, nil
}

type testDispatchSelectionReader struct {
	artifact domain.SelectionArtifact
	err      error
	calls    int
	order    *[]string
}

func (r *testDispatchSelectionReader) Get(context.Context, string, string) (domain.SelectionArtifact, error) {
	r.calls++
	if r.order != nil {
		*r.order = append(*r.order, "artifact-readback")
	}
	return r.artifact, r.err
}

type testDispatchExecutionReader struct {
	execution domain.TestPartitionExecution
	err       error
	calls     int
	order     *[]string
}

func (r *testDispatchExecutionReader) Get(context.Context, string, string) (domain.TestPartitionExecution, error) {
	r.calls++
	if r.order != nil {
		*r.order = append(*r.order, "execution-readback")
	}
	return r.execution, r.err
}

type testDispatchQueue struct {
	job     jobs.Job
	err     error
	calls   int
	order   *[]string
	request jobs.EnqueueRequest
}

func (q *testDispatchQueue) EnqueueInTx(_ context.Context, _ pgx.Tx, request jobs.EnqueueRequest) (jobs.Job, error) {
	q.calls++
	q.request = request
	if q.order != nil {
		*q.order = append(*q.order, "enqueue")
	}
	return q.job, q.err
}

func TestTestPartitionDispatchRequiresFrozenArtifactReadbackFirst(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	fingerprint := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	artifactErr := errors.New("artifact integrity verification failed")
	order := []string{}
	tx := &testDispatchTx{}
	beginner := &testDispatchBeginner{tx: tx, order: &order}
	selections := &testDispatchSelectionReader{err: artifactErr, order: &order}
	executions := &testDispatchExecutionReader{order: &order}
	queue := &testDispatchQueue{order: &order}
	service, err := NewTestPartitionDispatchServiceWithRepositories(beginner, selections, executions, queue)
	if err != nil {
		t.Fatal(err)
	}

	_, err = service.Dispatch(context.Background(), TestPartitionDispatchRequest{
		ExperimentID: "experiment-1", ArtifactFingerprint: fingerprint,
		TestPartitionExecutionID: "test_partition_1", CreatedAt: now,
	})
	if !errors.Is(err, artifactErr) {
		t.Fatalf("Dispatch() error = %v, want artifact integrity error", err)
	}
	if !reflect.DeepEqual(order, []string{"artifact-readback"}) {
		t.Fatalf("repository/action order = %v", order)
	}
	if executions.calls != 0 || beginner.calls != 0 || queue.calls != 0 {
		t.Fatal("execution, transaction, or queue accessed before frozen artifact read-back succeeded")
	}
}

func TestTestPartitionDispatchAdmitsOneReferenceOnlyJobAfterBothReadbacks(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	fingerprint := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	order := []string{}
	tx := &testDispatchTx{}
	beginner := &testDispatchBeginner{tx: tx, order: &order}
	selections := &testDispatchSelectionReader{
		artifact: domain.SelectionArtifact{
			Fingerprint: fingerprint,
			Selection:   domain.SelectionResult{SelectedTrialID: "trial-2"},
		},
		order: &order,
	}
	executions := &testDispatchExecutionReader{
		execution: domain.TestPartitionExecution{
			ID: "test_partition_1", SelectionArtifactFingerprint: fingerprint, SelectedTrialID: "trial-2",
		},
		order: &order,
	}
	queue := &testDispatchQueue{
		job: jobs.Job{
			ID: "job-1", JobType: TestPartitionExecuteJobType, SchemaVersion: TestPartitionExecuteJobSchema,
			CorrelationID: "experiment-1",
			Payload: map[string]any{
				"experiment_id":               "experiment-1",
				"test_partition_execution_id": "test_partition_1",
			},
		},
		order: &order,
	}
	service, err := NewTestPartitionDispatchServiceWithRepositories(beginner, selections, executions, queue)
	if err != nil {
		t.Fatal(err)
	}

	result, err := service.Dispatch(context.Background(), TestPartitionDispatchRequest{
		ExperimentID: "experiment-1", ArtifactFingerprint: fingerprint,
		TestPartitionExecutionID: "test_partition_1", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("Dispatch() error = %v", err)
	}
	if !reflect.DeepEqual(order, []string{"artifact-readback", "execution-readback", "begin", "enqueue"}) {
		t.Fatalf("repository/action order = %v", order)
	}
	if !tx.committed || queue.calls != 1 {
		t.Fatalf("transaction committed=%t, enqueue calls=%d", tx.committed, queue.calls)
	}
	if result.Job.ID != "job-1" || result.Execution.ID != "test_partition_1" {
		t.Fatalf("unexpected dispatch result: %+v", result)
	}
	if queue.request.JobType != TestPartitionExecuteJobType ||
		queue.request.SchemaVersion != TestPartitionExecuteJobSchema ||
		queue.request.IdempotencyKey != testPartitionJobIdempotencyNS+"experiment-1:test_partition_1" {
		t.Fatalf("unexpected queue request: %+v", queue.request)
	}
	if len(queue.request.Payload) != 2 {
		t.Fatalf("queue payload contains %d fields, want only two references", len(queue.request.Payload))
	}
	if _, exists := queue.request.Payload["candles"]; exists {
		t.Fatal("test candle payload must never be embedded in queue job")
	}
}

func TestTestPartitionDispatchRejectsExecutionFromDifferentFrozenArtifact(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	fingerprint := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tx := &testDispatchTx{}
	beginner := &testDispatchBeginner{tx: tx}
	selections := &testDispatchSelectionReader{artifact: domain.SelectionArtifact{
		Fingerprint: fingerprint, Selection: domain.SelectionResult{SelectedTrialID: "trial-2"},
	}}
	executions := &testDispatchExecutionReader{execution: domain.TestPartitionExecution{
		ID: "test_partition_1", SelectionArtifactFingerprint: "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
		SelectedTrialID: "trial-2",
	}}
	queue := &testDispatchQueue{}
	service, err := NewTestPartitionDispatchServiceWithRepositories(beginner, selections, executions, queue)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Dispatch(context.Background(), TestPartitionDispatchRequest{
		ExperimentID: "experiment-1", ArtifactFingerprint: fingerprint,
		TestPartitionExecutionID: "test_partition_1", CreatedAt: now,
	})
	if err == nil {
		t.Fatal("execution derived from a different frozen artifact was admitted")
	}
	if beginner.calls != 0 || queue.calls != 0 {
		t.Fatal("queue transaction started after frozen artifact/execution mismatch")
	}
}
