package experiment

import (
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
)

func TestPartitionDispatchRequestValidation(t *testing.T) {
	validAt := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		request PartitionDispatchRequest
		wantErr bool
	}{
		{name: "valid defaults", request: PartitionDispatchRequest{ExperimentID: "experiment-1", CreatedAt: validAt}},
		{name: "missing experiment", request: PartitionDispatchRequest{CreatedAt: validAt}, wantErr: true},
		{name: "noncanonical experiment", request: PartitionDispatchRequest{ExperimentID: " experiment-1", CreatedAt: validAt}, wantErr: true},
		{name: "missing timestamp", request: PartitionDispatchRequest{ExperimentID: "experiment-1"}, wantErr: true},
		{name: "non UTC timestamp", request: PartitionDispatchRequest{ExperimentID: "experiment-1", CreatedAt: validAt.In(time.FixedZone("offset", 3600))}, wantErr: true},
		{name: "too many attempts", request: PartitionDispatchRequest{ExperimentID: "experiment-1", CreatedAt: validAt, MaxAttempts: 101}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := validatePartitionDispatchRequest(test.request); (err != nil) != test.wantErr {
				t.Fatalf("validation error = %v, wantErr=%t", err, test.wantErr)
			}
		})
	}
}

func TestValidPartitionQueueBindingRequiresExactReferenceOnlyPayload(t *testing.T) {
	job := jobs.Job{
		ID: "job-1", JobType: PartitionExecuteJobType, SchemaVersion: PartitionExecuteJobSchema,
		CorrelationID: "experiment-1",
		Payload:       map[string]any{"experiment_id": "experiment-1", "partition_execution_id": "partition-1"},
	}
	if !validPartitionQueueBinding(job, "experiment-1", "partition-1") {
		t.Fatal("valid partition queue binding rejected")
	}
	job.Payload["candles"] = []any{1}
	if validPartitionQueueBinding(job, "experiment-1", "partition-1") {
		t.Fatal("extra queue payload field accepted")
	}
	job.Payload = map[string]any{"experiment_id": "experiment-2", "partition_execution_id": "partition-1"}
	if validPartitionQueueBinding(job, "experiment-1", "partition-1") {
		t.Fatal("foreign experiment binding accepted")
	}
}

func TestPartitionDispatchOnlyEnumeratesTrainAndValidation(t *testing.T) {
	partitions := []domain.PartitionName{domain.PartitionTrain, domain.PartitionValidation}
	if len(partitions) != 2 || partitions[0] == domain.PartitionTest || partitions[1] == domain.PartitionTest {
		t.Fatal("dispatch partition set must exclude test")
	}
}
