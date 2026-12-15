package experiment

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValidatePartitionEventTransition(t *testing.T) {
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	queued := PartitionExecutionEvent{AttemptNumber: 0, Type: "queued", OccurredAt: at}
	running := PartitionExecutionEvent{AttemptNumber: 1, Type: "running", OccurredAt: at.Add(time.Second), BacktestRunID: "run-1"}
	succeeded := PartitionExecutionEvent{AttemptNumber: 1, Type: "succeeded", OccurredAt: at.Add(2 * time.Second), BacktestRunID: "run-1", ResultFingerprint: strings.Repeat("a", 64)}
	failed := PartitionExecutionEvent{AttemptNumber: 1, Type: "failed", OccurredAt: at.Add(2 * time.Second), BacktestRunID: "run-1", ErrorCode: "WORKER_FAILED"}
	retry := PartitionExecutionEvent{AttemptNumber: 2, Type: "running", OccurredAt: at.Add(3 * time.Second), BacktestRunID: "run-2"}

	if err := ValidatePartitionEventTransition(nil, queued); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePartitionEventTransition(&queued, running); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePartitionEventTransition(&running, succeeded); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePartitionEventTransition(&running, failed); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePartitionEventTransition(&failed, retry); err != nil {
		t.Fatal(err)
	}
}

func TestValidatePartitionEventTransitionRejectsInvalidHistory(t *testing.T) {
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	queued := PartitionExecutionEvent{AttemptNumber: 0, Type: "queued", OccurredAt: at}
	running := PartitionExecutionEvent{AttemptNumber: 1, Type: "running", OccurredAt: at.Add(time.Second), BacktestRunID: "run-1"}
	tests := []struct {
		name     string
		previous *PartitionExecutionEvent
		next     PartitionExecutionEvent
	}{
		{"first event cannot be running", nil, running},
		{"queued cannot repeat", &queued, queued},
		{"attempt cannot skip", &queued, PartitionExecutionEvent{AttemptNumber: 2, Type: "running", OccurredAt: at.Add(time.Second), BacktestRunID: "run-1"}},
		{"terminal event cannot change run", &running, PartitionExecutionEvent{AttemptNumber: 1, Type: "failed", OccurredAt: at.Add(2 * time.Second), BacktestRunID: "run-2", ErrorCode: "FAILED"}},
		{"terminal event cannot regress time", &running, PartitionExecutionEvent{AttemptNumber: 1, Type: "cancelled", OccurredAt: at, BacktestRunID: "run-1"}},
		{"success requires digest", &running, PartitionExecutionEvent{AttemptNumber: 1, Type: "succeeded", OccurredAt: at.Add(2 * time.Second), BacktestRunID: "run-1"}},
		{"failed requires code", &running, PartitionExecutionEvent{AttemptNumber: 1, Type: "failed", OccurredAt: at.Add(2 * time.Second), BacktestRunID: "run-1"}},
		{"retry after success forbidden", &PartitionExecutionEvent{AttemptNumber: 1, Type: "succeeded", OccurredAt: at.Add(2 * time.Second), BacktestRunID: "run-1", ResultFingerprint: strings.Repeat("b", 64)}, PartitionExecutionEvent{AttemptNumber: 2, Type: "running", OccurredAt: at.Add(3 * time.Second), BacktestRunID: "run-2"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidatePartitionEventTransition(test.previous, test.next)
			if !errors.Is(err, ErrInvalidPartitionEvent) {
				t.Fatalf("expected ErrInvalidPartitionEvent, got %v", err)
			}
		})
	}
}
