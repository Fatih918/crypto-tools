package experiment

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValidateTestPartitionEventTransition(t *testing.T) {
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	queued := TestPartitionExecutionEvent{AttemptNumber: 0, Type: "queued", OccurredAt: at}
	running := TestPartitionExecutionEvent{AttemptNumber: 1, Type: "running", OccurredAt: at.Add(time.Second), BacktestRunID: "test-run-1"}
	failed := TestPartitionExecutionEvent{AttemptNumber: 1, Type: "failed", OccurredAt: at.Add(2 * time.Second), BacktestRunID: "test-run-1", ErrorCode: "WORKER_FAILED"}
	retry := TestPartitionExecutionEvent{AttemptNumber: 2, Type: "running", OccurredAt: at.Add(3 * time.Second), BacktestRunID: "test-run-2"}
	succeeded := TestPartitionExecutionEvent{AttemptNumber: 2, Type: "succeeded", OccurredAt: at.Add(4 * time.Second), BacktestRunID: "test-run-2", ResultFingerprint: strings.Repeat("a", 64)}

	for _, pair := range []struct {
		previous *TestPartitionExecutionEvent
		next     TestPartitionExecutionEvent
	}{{nil, queued}, {&queued, running}, {&running, failed}, {&failed, retry}, {&retry, succeeded}} {
		if err := ValidateTestPartitionEventTransition(pair.previous, pair.next); err != nil {
			t.Fatalf("valid transition %v -> %s rejected: %v", pair.previous, pair.next.Type, err)
		}
	}
}

func TestValidateTestPartitionEventTransitionRejectsInvalidHistory(t *testing.T) {
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	queued := TestPartitionExecutionEvent{AttemptNumber: 0, Type: "queued", OccurredAt: at}
	running := TestPartitionExecutionEvent{AttemptNumber: 1, Type: "running", OccurredAt: at.Add(time.Second), BacktestRunID: "test-run-1"}
	tests := []struct {
		name     string
		previous *TestPartitionExecutionEvent
		next     TestPartitionExecutionEvent
	}{
		{"first event cannot run", nil, running},
		{"queued cannot repeat", &queued, queued},
		{"attempt cannot skip", &queued, TestPartitionExecutionEvent{AttemptNumber: 2, Type: "running", OccurredAt: at.Add(time.Second), BacktestRunID: "test-run-2"}},
		{"terminal run must match", &running, TestPartitionExecutionEvent{AttemptNumber: 1, Type: "failed", OccurredAt: at.Add(2 * time.Second), BacktestRunID: "other", ErrorCode: "FAILED"}},
		{"failed needs code", &running, TestPartitionExecutionEvent{AttemptNumber: 1, Type: "failed", OccurredAt: at.Add(2 * time.Second), BacktestRunID: "test-run-1"}},
		{"success needs digest", &running, TestPartitionExecutionEvent{AttemptNumber: 1, Type: "succeeded", OccurredAt: at.Add(2 * time.Second), BacktestRunID: "test-run-1"}},
		{"terminal cannot retry", &TestPartitionExecutionEvent{AttemptNumber: 1, Type: "succeeded", OccurredAt: at.Add(2 * time.Second), BacktestRunID: "test-run-1", ResultFingerprint: strings.Repeat("b", 64)}, TestPartitionExecutionEvent{AttemptNumber: 2, Type: "running", OccurredAt: at.Add(3 * time.Second), BacktestRunID: "test-run-2"}},
		{"unknown state", &queued, TestPartitionExecutionEvent{AttemptNumber: 1, Type: "paused", OccurredAt: at.Add(time.Second)}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := ValidateTestPartitionEventTransition(test.previous, test.next); !errors.Is(err, ErrInvalidTestPartitionEvent) {
				t.Fatalf("error = %v, want ErrInvalidTestPartitionEvent", err)
			}
		})
	}
}
