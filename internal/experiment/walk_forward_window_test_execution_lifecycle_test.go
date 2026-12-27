package experiment

import (
	"strings"
	"testing"
	"time"
)

func TestWalkForwardWindowTestExecutionLifecycleTransitions(t *testing.T) {
	start := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	queued := WalkForwardWindowTestExecutionEvent{AttemptNumber: 0, Type: "queued", OccurredAt: start}
	if err := ValidateWalkForwardWindowTestExecutionEventTransition(nil, queued); err != nil {
		t.Fatalf("initial queued event: %v", err)
	}
	running := WalkForwardWindowTestExecutionEvent{AttemptNumber: 1, Type: "running", OccurredAt: start.Add(time.Second), BacktestRunID: "run-1"}
	if err := ValidateWalkForwardWindowTestExecutionEventTransition(&queued, running); err != nil {
		t.Fatalf("queued -> running: %v", err)
	}
	succeeded := WalkForwardWindowTestExecutionEvent{AttemptNumber: 1, Type: "succeeded", OccurredAt: start.Add(2 * time.Second), BacktestRunID: "run-1", ResultFingerprint: strings.Repeat("a", 64)}
	if err := ValidateWalkForwardWindowTestExecutionEventTransition(&running, succeeded); err != nil {
		t.Fatalf("running -> succeeded: %v", err)
	}
}

func TestWalkForwardWindowTestExecutionLifecycleRetryRequiresNewAttemptAndRun(t *testing.T) {
	start := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	failed := WalkForwardWindowTestExecutionEvent{AttemptNumber: 1, Type: "failed", OccurredAt: start, BacktestRunID: "run-1", ErrorCode: "M13_FAILED"}
	next := WalkForwardWindowTestExecutionEvent{AttemptNumber: 2, Type: "running", OccurredAt: start.Add(time.Second), BacktestRunID: "run-2"}
	if err := ValidateWalkForwardWindowTestExecutionEventTransition(&failed, next); err != nil {
		t.Fatalf("failed -> next attempt: %v", err)
	}
	next.BacktestRunID = "run-1"
	if err := ValidateWalkForwardWindowTestExecutionEventTransition(&failed, next); err == nil {
		t.Fatal("retry reused a terminal M13 run")
	}
	next.BacktestRunID = "run-2"
	next.AttemptNumber = 3
	if err := ValidateWalkForwardWindowTestExecutionEventTransition(&failed, next); err == nil {
		t.Fatal("attempt gap accepted")
	}
}

func TestWalkForwardWindowTestExecutionLifecycleRejectsInvalidTerminalAndTimestamp(t *testing.T) {
	start := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	running := WalkForwardWindowTestExecutionEvent{AttemptNumber: 1, Type: "running", OccurredAt: start, BacktestRunID: "run-1"}
	for _, event := range []WalkForwardWindowTestExecutionEvent{
		{AttemptNumber: 1, Type: "succeeded", OccurredAt: start.Add(time.Second), BacktestRunID: "run-1"},
		{AttemptNumber: 1, Type: "failed", OccurredAt: start.Add(time.Second), BacktestRunID: "run-1"},
		{AttemptNumber: 1, Type: "cancelled", OccurredAt: start.Add(time.Second)},
		{AttemptNumber: 1, Type: "cancelled", OccurredAt: start.Add(-time.Second), BacktestRunID: "run-1"},
	} {
		if err := ValidateWalkForwardWindowTestExecutionEventTransition(&running, event); err == nil {
			t.Fatalf("invalid terminal event accepted: %+v", event)
		}
	}
}
