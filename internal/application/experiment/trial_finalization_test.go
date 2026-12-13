package experiment

import (
	"testing"
	"time"
)

func TestValidateTrialFinalizationIdentity(t *testing.T) {
	valid := []any{
		"experiment-1", "trial-1", 0, 1, "run-1", "job-1", "worker-1",
		time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC),
	}
	if err := validateTrialFinalizationIdentity(
		valid[0].(string), valid[1].(string), valid[2].(int), valid[3].(int),
		valid[4].(string), valid[5].(string), valid[6].(string), valid[7].(time.Time),
	); err != nil {
		t.Fatalf("valid identity rejected: %v", err)
	}

	tests := []struct {
		name    string
		exp     string
		trial   string
		ordinal int
		attempt int
		run     string
		job     string
		worker  string
		at      time.Time
	}{
		{name: "missing experiment", trial: "trial-1", ordinal: 0, attempt: 1, run: "run-1", job: "job-1", worker: "worker-1", at: valid[7].(time.Time)},
		{name: "noncanonical trial", exp: "experiment-1", trial: " trial-1", ordinal: 0, attempt: 1, run: "run-1", job: "job-1", worker: "worker-1", at: valid[7].(time.Time)},
		{name: "negative ordinal", exp: "experiment-1", trial: "trial-1", ordinal: -1, attempt: 1, run: "run-1", job: "job-1", worker: "worker-1", at: valid[7].(time.Time)},
		{name: "zero attempt", exp: "experiment-1", trial: "trial-1", ordinal: 0, attempt: 0, run: "run-1", job: "job-1", worker: "worker-1", at: valid[7].(time.Time)},
		{name: "missing run", exp: "experiment-1", trial: "trial-1", ordinal: 0, attempt: 1, job: "job-1", worker: "worker-1", at: valid[7].(time.Time)},
		{name: "missing job", exp: "experiment-1", trial: "trial-1", ordinal: 0, attempt: 1, run: "run-1", worker: "worker-1", at: valid[7].(time.Time)},
		{name: "missing worker", exp: "experiment-1", trial: "trial-1", ordinal: 0, attempt: 1, run: "run-1", job: "job-1", at: valid[7].(time.Time)},
		{name: "zero timestamp", exp: "experiment-1", trial: "trial-1", ordinal: 0, attempt: 1, run: "run-1", job: "job-1", worker: "worker-1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := validateTrialFinalizationIdentity(test.exp, test.trial, test.ordinal,
				test.attempt, test.run, test.job, test.worker, test.at); err == nil {
				t.Fatal("expected invalid finalization identity to be rejected")
			}
		})
	}
}
