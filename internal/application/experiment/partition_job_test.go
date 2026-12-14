package experiment

import (
	"errors"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/jobs"
)

func validPartitionJob() jobs.Job {
	return jobs.Job{
		ID:            "job-1",
		JobType:       PartitionExecuteJobType,
		SchemaVersion: PartitionExecuteJobSchema,
		Payload: map[string]any{
			"experiment_id":          "experiment-1",
			"partition_execution_id": "partition_abc",
		},
	}
}

func TestParsePartitionJobAcceptsReferenceOnlyPayload(t *testing.T) {
	got, err := ParsePartitionJob(validPartitionJob())
	if err != nil {
		t.Fatal(err)
	}
	if got.ExperimentID != "experiment-1" || got.PartitionExecutionID != "partition_abc" {
		t.Fatalf("unexpected partition reference: %+v", got)
	}
}

func TestParsePartitionJobRejectsInvalidEnvelope(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*jobs.Job)
	}{
		{name: "wrong type", mutate: func(job *jobs.Job) { job.JobType = TrialExecuteJobType }},
		{name: "wrong schema", mutate: func(job *jobs.Job) { job.SchemaVersion = "cip.experiment.partition.execute.v2" }},
		{name: "missing job ID", mutate: func(job *jobs.Job) { job.ID = "" }},
		{name: "extra payload field", mutate: func(job *jobs.Job) { job.Payload["candles"] = []any{} }},
		{name: "missing experiment ID", mutate: func(job *jobs.Job) { delete(job.Payload, "experiment_id") }},
		{name: "non-string experiment ID", mutate: func(job *jobs.Job) { job.Payload["experiment_id"] = 42 }},
		{name: "padded experiment ID", mutate: func(job *jobs.Job) { job.Payload["experiment_id"] = " experiment-1 " }},
		{name: "missing execution ID", mutate: func(job *jobs.Job) { delete(job.Payload, "partition_execution_id") }},
		{name: "non-string execution ID", mutate: func(job *jobs.Job) { job.Payload["partition_execution_id"] = 42 }},
		{name: "padded execution ID", mutate: func(job *jobs.Job) { job.Payload["partition_execution_id"] = " partition_abc " }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			job := validPartitionJob()
			test.mutate(&job)
			_, err := ParsePartitionJob(job)
			if !errors.Is(err, ErrInvalidPartitionJob) {
				t.Fatalf("expected ErrInvalidPartitionJob, got %v", err)
			}
		})
	}
}
