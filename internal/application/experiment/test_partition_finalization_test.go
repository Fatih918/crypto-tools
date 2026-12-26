package experiment

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValidateTestPartitionFinalizationIdentity(t *testing.T) {
	validAt := time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)
	validDigest := strings.Repeat("a", 64)
	if err := validateTestPartitionFinalizationIdentity(
		"experiment-1", "execution-1", validDigest, "trial-1", strings.Repeat("b", 64),
		1, "run-1", "job-1", "worker-1", validAt,
	); err != nil {
		t.Fatalf("valid final-test identity rejected: %v", err)
	}

	tests := []struct {
		name, experimentID, executionID, artifactFingerprint, selectedTrialID, inputFingerprint string
		attempt                                                                                 int
		runID, jobID, workerID                                                                  string
		at                                                                                      time.Time
	}{
		{name: "missing experiment", executionID: "execution-1", artifactFingerprint: validDigest, selectedTrialID: "trial-1", inputFingerprint: validDigest, attempt: 1, runID: "run-1", jobID: "job-1", workerID: "worker-1", at: validAt},
		{name: "noncanonical execution", experimentID: "experiment-1", executionID: " execution-1", artifactFingerprint: validDigest, selectedTrialID: "trial-1", inputFingerprint: validDigest, attempt: 1, runID: "run-1", jobID: "job-1", workerID: "worker-1", at: validAt},
		{name: "invalid artifact fingerprint", experimentID: "experiment-1", executionID: "execution-1", artifactFingerprint: "ABC", selectedTrialID: "trial-1", inputFingerprint: validDigest, attempt: 1, runID: "run-1", jobID: "job-1", workerID: "worker-1", at: validAt},
		{name: "missing selected trial", experimentID: "experiment-1", executionID: "execution-1", artifactFingerprint: validDigest, inputFingerprint: validDigest, attempt: 1, runID: "run-1", jobID: "job-1", workerID: "worker-1", at: validAt},
		{name: "invalid input fingerprint", experimentID: "experiment-1", executionID: "execution-1", artifactFingerprint: validDigest, selectedTrialID: "trial-1", inputFingerprint: strings.Repeat("g", 64), attempt: 1, runID: "run-1", jobID: "job-1", workerID: "worker-1", at: validAt},
		{name: "zero attempt", experimentID: "experiment-1", executionID: "execution-1", artifactFingerprint: validDigest, selectedTrialID: "trial-1", inputFingerprint: validDigest, runID: "run-1", jobID: "job-1", workerID: "worker-1", at: validAt},
		{name: "missing run", experimentID: "experiment-1", executionID: "execution-1", artifactFingerprint: validDigest, selectedTrialID: "trial-1", inputFingerprint: validDigest, attempt: 1, jobID: "job-1", workerID: "worker-1", at: validAt},
		{name: "missing job", experimentID: "experiment-1", executionID: "execution-1", artifactFingerprint: validDigest, selectedTrialID: "trial-1", inputFingerprint: validDigest, attempt: 1, runID: "run-1", workerID: "worker-1", at: validAt},
		{name: "missing worker", experimentID: "experiment-1", executionID: "execution-1", artifactFingerprint: validDigest, selectedTrialID: "trial-1", inputFingerprint: validDigest, attempt: 1, runID: "run-1", jobID: "job-1", at: validAt},
		{name: "zero timestamp", experimentID: "experiment-1", executionID: "execution-1", artifactFingerprint: validDigest, selectedTrialID: "trial-1", inputFingerprint: validDigest, attempt: 1, runID: "run-1", jobID: "job-1", workerID: "worker-1"},
		{name: "non UTC timestamp", experimentID: "experiment-1", executionID: "execution-1", artifactFingerprint: validDigest, selectedTrialID: "trial-1", inputFingerprint: validDigest, attempt: 1, runID: "run-1", jobID: "job-1", workerID: "worker-1", at: validAt.In(time.FixedZone("offset", 3600))},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateTestPartitionFinalizationIdentity(
				test.experimentID, test.executionID, test.artifactFingerprint,
				test.selectedTrialID, test.inputFingerprint, test.attempt,
				test.runID, test.jobID, test.workerID, test.at,
			)
			if !errors.Is(err, ErrInvalidTestPartitionFinalization) {
				t.Fatalf("error = %v, want ErrInvalidTestPartitionFinalization", err)
			}
		})
	}
}

func TestTestPartitionFinalizationServiceRequiresAllDependencies(t *testing.T) {
	_, err := NewTestPartitionFinalizationServiceWithRepositories(nil, nil, nil, nil, nil, nil, nil)
	if err == nil {
		t.Fatal("expected missing dependency error")
	}
}

func TestValidFinalTestDigest(t *testing.T) {
	for _, value := range []string{
		strings.Repeat("0", 64),
		strings.Repeat("f", 64),
		strings.Repeat("a", 63),
		strings.Repeat("A", 64),
		strings.Repeat("g", 64),
	} {
		got := validFinalTestDigest(value)
		want := len(value) == 64 && strings.Trim(value, "0123456789abcdef") == ""
		if got != want {
			t.Fatalf("validFinalTestDigest(%q) = %t, want %t", value, got, want)
		}
	}
}
