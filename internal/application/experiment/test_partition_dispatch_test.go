package experiment

import (
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/jobs"
)

func TestTestPartitionDispatchRequestValidation(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	fingerprint := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	valid := TestPartitionDispatchRequest{
		ExperimentID: "experiment-1", ArtifactFingerprint: fingerprint,
		TestPartitionExecutionID: "test_partition_1", CreatedAt: now,
	}
	tests := []struct {
		name    string
		request TestPartitionDispatchRequest
		wantErr bool
	}{
		{name: "valid defaults", request: valid},
		{name: "equivalent zero offset UTC", request: func() TestPartitionDispatchRequest {
			r := valid
			r.CreatedAt = now.In(time.FixedZone("Etc/UTC", 0))
			return r
		}()},
		{name: "missing experiment", request: TestPartitionDispatchRequest{ArtifactFingerprint: fingerprint, TestPartitionExecutionID: "test_partition_1", CreatedAt: now}, wantErr: true},
		{name: "missing artifact", request: TestPartitionDispatchRequest{ExperimentID: "experiment-1", TestPartitionExecutionID: "test_partition_1", CreatedAt: now}, wantErr: true},
		{name: "missing execution", request: TestPartitionDispatchRequest{ExperimentID: "experiment-1", ArtifactFingerprint: fingerprint, CreatedAt: now}, wantErr: true},
		{name: "uppercase digest", request: TestPartitionDispatchRequest{ExperimentID: "experiment-1", ArtifactFingerprint: "ABCDEF0123456789abcdef0123456789abcdef0123456789abcdef0123456789", TestPartitionExecutionID: "test_partition_1", CreatedAt: now}, wantErr: true},
		{name: "non UTC timestamp", request: TestPartitionDispatchRequest{ExperimentID: "experiment-1", ArtifactFingerprint: fingerprint, TestPartitionExecutionID: "test_partition_1", CreatedAt: now.In(time.FixedZone("offset", 3600))}, wantErr: true},
		{name: "too many attempts", request: TestPartitionDispatchRequest{ExperimentID: "experiment-1", ArtifactFingerprint: fingerprint, TestPartitionExecutionID: "test_partition_1", CreatedAt: now, MaxAttempts: 101}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := validateTestPartitionDispatchRequest(test.request); (err != nil) != test.wantErr {
				t.Fatalf("validation error = %v, wantErr=%t", err, test.wantErr)
			}
		})
	}
}

func TestParseTestPartitionJobRequiresExactReferenceOnlyEnvelope(t *testing.T) {
	valid := jobs.Job{
		ID: "job-1", JobType: TestPartitionExecuteJobType, SchemaVersion: TestPartitionExecuteJobSchema,
		CorrelationID: "experiment-1",
		Payload: map[string]any{
			"experiment_id":               "experiment-1",
			"test_partition_execution_id": "test_partition_1",
		},
	}
	ref, err := ParseTestPartitionJob(valid)
	if err != nil {
		t.Fatalf("ParseTestPartitionJob() error = %v", err)
	}
	if ref.ExperimentID != "experiment-1" || ref.TestPartitionExecutionID != "test_partition_1" {
		t.Fatalf("unexpected reference: %+v", ref)
	}

	tests := []struct {
		name string
		job  jobs.Job
	}{
		{name: "wrong type", job: func() jobs.Job { j := valid; j.JobType = PartitionExecuteJobType; return j }()},
		{name: "wrong schema", job: func() jobs.Job { j := valid; j.SchemaVersion = PartitionExecuteJobSchema; return j }()},
		{name: "missing job ID", job: func() jobs.Job { j := valid; j.ID = ""; return j }()},
		{name: "extra payload", job: func() jobs.Job {
			j := valid
			j.Payload = map[string]any{"experiment_id": "experiment-1", "test_partition_execution_id": "test_partition_1", "candles": []any{1}}
			return j
		}()},
		{name: "noncanonical experiment", job: func() jobs.Job {
			j := valid
			j.Payload = map[string]any{"experiment_id": " experiment-1", "test_partition_execution_id": "test_partition_1"}
			return j
		}()},
		{name: "missing execution reference", job: func() jobs.Job {
			j := valid
			j.Payload = map[string]any{"experiment_id": "experiment-1", "partition_execution_id": "test_partition_1"}
			return j
		}()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := ParseTestPartitionJob(test.job); err == nil {
				t.Fatal("invalid final-test job envelope accepted")
			}
		})
	}
}

func TestValidTestPartitionQueueBindingRequiresExactReference(t *testing.T) {
	job := jobs.Job{
		ID: "job-1", JobType: TestPartitionExecuteJobType, SchemaVersion: TestPartitionExecuteJobSchema,
		CorrelationID: "experiment-1",
		Payload: map[string]any{
			"experiment_id":               "experiment-1",
			"test_partition_execution_id": "test_partition_1",
		},
	}
	if !validTestPartitionQueueBinding(job, "experiment-1", "test_partition_1") {
		t.Fatal("valid final-test queue binding rejected")
	}
	job.Payload["candles"] = []any{1}
	if validTestPartitionQueueBinding(job, "experiment-1", "test_partition_1") {
		t.Fatal("extra queue payload field accepted")
	}
}
