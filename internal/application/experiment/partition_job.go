package experiment

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/jobs"
)

const (
	PartitionExecuteJobType   = "experiment.partition.execute"
	PartitionExecuteJobSchema = "cip.experiment.partition.execute.v1"
)

var ErrInvalidPartitionJob = errors.New("invalid experiment partition job")

// PartitionJobReference is the bounded queue payload for one immutable
// train/validation partition execution. It intentionally carries no candles,
// strategy parameters, split snapshot, or M13 input payload.
type PartitionJobReference struct {
	ExperimentID         string
	PartitionExecutionID string
}

// ParsePartitionJob validates the future partition worker's reference-only
// queue contract. Dispatch remains disabled until its managed handler is
// registered in the production worker.
func ParsePartitionJob(job jobs.Job) (PartitionJobReference, error) {
	if job.JobType != PartitionExecuteJobType {
		return PartitionJobReference{}, fmt.Errorf("%w: unexpected job type %q", ErrInvalidPartitionJob, job.JobType)
	}
	if job.SchemaVersion != PartitionExecuteJobSchema {
		return PartitionJobReference{}, fmt.Errorf("%w: unsupported schema %q", ErrInvalidPartitionJob, job.SchemaVersion)
	}
	if strings.TrimSpace(job.ID) == "" || len(job.Payload) != 2 {
		return PartitionJobReference{}, fmt.Errorf("%w: job ID and exactly two reference fields are required", ErrInvalidPartitionJob)
	}
	experimentID, ok := job.Payload["experiment_id"].(string)
	if !ok || experimentID == "" || strings.TrimSpace(experimentID) != experimentID {
		return PartitionJobReference{}, fmt.Errorf("%w: experiment_id must be a canonical non-empty string", ErrInvalidPartitionJob)
	}
	executionID, ok := job.Payload["partition_execution_id"].(string)
	if !ok || executionID == "" || strings.TrimSpace(executionID) != executionID {
		return PartitionJobReference{}, fmt.Errorf("%w: partition_execution_id must be a canonical non-empty string", ErrInvalidPartitionJob)
	}
	return PartitionJobReference{ExperimentID: experimentID, PartitionExecutionID: executionID}, nil
}
