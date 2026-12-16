package experiment

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/jobs"
)

const (
	TestPartitionExecuteJobType   = "experiment.test_partition.execute"
	TestPartitionExecuteJobSchema = "cip.experiment.test_partition.execute.v1"
)

var ErrInvalidTestPartitionJob = errors.New("invalid experiment test partition job")

// TestPartitionJobReference contains only immutable execution references.
// It deliberately excludes market data, parameters, selection payloads and M13 inputs.
type TestPartitionJobReference struct {
	ExperimentID             string
	TestPartitionExecutionID string
}

func ParseTestPartitionJob(job jobs.Job) (TestPartitionJobReference, error) {
	if job.JobType != TestPartitionExecuteJobType {
		return TestPartitionJobReference{}, fmt.Errorf("%w: unexpected job type %q", ErrInvalidTestPartitionJob, job.JobType)
	}
	if job.SchemaVersion != TestPartitionExecuteJobSchema {
		return TestPartitionJobReference{}, fmt.Errorf("%w: unsupported schema %q", ErrInvalidTestPartitionJob, job.SchemaVersion)
	}
	if strings.TrimSpace(job.ID) == "" || len(job.Payload) != 2 {
		return TestPartitionJobReference{}, fmt.Errorf("%w: job ID and exactly two reference fields are required", ErrInvalidTestPartitionJob)
	}
	experimentID, ok := job.Payload["experiment_id"].(string)
	if !ok || experimentID == "" || strings.TrimSpace(experimentID) != experimentID {
		return TestPartitionJobReference{}, fmt.Errorf("%w: experiment_id must be a canonical non-empty string", ErrInvalidTestPartitionJob)
	}
	executionID, ok := job.Payload["test_partition_execution_id"].(string)
	if !ok || executionID == "" || strings.TrimSpace(executionID) != executionID {
		return TestPartitionJobReference{}, fmt.Errorf("%w: test_partition_execution_id must be a canonical non-empty string", ErrInvalidTestPartitionJob)
	}
	return TestPartitionJobReference{ExperimentID: experimentID, TestPartitionExecutionID: executionID}, nil
}
