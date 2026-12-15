package experiment

import (
	"errors"
	"testing"
	"time"
)

func TestValidatePartitionFinalizationIdentity(t *testing.T) {
	validAt := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	if err := validatePartitionFinalizationIdentity(
		"experiment-1", "execution-1", 1, "run-1", "job-1", "worker-1", validAt,
	); err != nil {
		t.Fatalf("valid identity rejected: %v", err)
	}

	tests := []struct {
		name, experimentID, executionID string
		attempt                         int
		runID, jobID, workerID          string
		at                              time.Time
	}{
		{name: "missing experiment", executionID: "execution-1", attempt: 1, runID: "run-1", jobID: "job-1", workerID: "worker-1", at: validAt},
		{name: "noncanonical execution", experimentID: "experiment-1", executionID: " execution-1", attempt: 1, runID: "run-1", jobID: "job-1", workerID: "worker-1", at: validAt},
		{name: "zero attempt", experimentID: "experiment-1", executionID: "execution-1", runID: "run-1", jobID: "job-1", workerID: "worker-1", at: validAt},
		{name: "missing run", experimentID: "experiment-1", executionID: "execution-1", attempt: 1, jobID: "job-1", workerID: "worker-1", at: validAt},
		{name: "missing job", experimentID: "experiment-1", executionID: "execution-1", attempt: 1, runID: "run-1", workerID: "worker-1", at: validAt},
		{name: "missing worker", experimentID: "experiment-1", executionID: "execution-1", attempt: 1, runID: "run-1", jobID: "job-1", at: validAt},
		{name: "zero timestamp", experimentID: "experiment-1", executionID: "execution-1", attempt: 1, runID: "run-1", jobID: "job-1", workerID: "worker-1"},
		{name: "non UTC timestamp", experimentID: "experiment-1", executionID: "execution-1", attempt: 1, runID: "run-1", jobID: "job-1", workerID: "worker-1", at: validAt.In(time.FixedZone("offset", 3600))},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validatePartitionFinalizationIdentity(
				test.experimentID, test.executionID, test.attempt, test.runID,
				test.jobID, test.workerID, test.at,
			)
			if !errors.Is(err, ErrInvalidPartitionFinalization) {
				t.Fatalf("error = %v, want ErrInvalidPartitionFinalization", err)
			}
		})
	}
}

func TestPartitionFinalizationServiceRequiresAllDependencies(t *testing.T) {
	_, err := NewPartitionFinalizationServiceWithRepositories(nil, nil, nil, nil, nil, nil)
	if err == nil {
		t.Fatal("expected missing dependency error")
	}
}
