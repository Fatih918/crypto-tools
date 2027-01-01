package experiment

import (
	"strings"
	"testing"
	"time"
)

func walkForwardLineageSHA(value string) string {
	return strings.Repeat(value, 64)
}

func TestBuildWalkForwardTrialLineageRetainsUnattemptedWindows(t *testing.T) {
	lineage, err := BuildWalkForwardTrialLineage("experiment-1", walkForwardLineageSHA("a"), []WalkForwardTrialCandidate{
		{
			CandidateID: "schedule-a:window-a", ScheduleFingerprint: walkForwardLineageSHA("b"),
			WindowID: walkForwardLineageSHA("c"),
		},
	})
	if err != nil {
		t.Fatalf("build walk-forward lineage: %v", err)
	}
	if lineage.ExpectedCount != 1 || lineage.ObservedCount != 1 || lineage.UnresolvedCount != 1 || lineage.Complete {
		t.Fatalf("unattempted window was not retained as unresolved: %+v", lineage)
	}
	if err := ValidateWalkForwardTrialLineage(lineage); err != nil {
		t.Fatalf("validate rebuilt walk-forward lineage: %v", err)
	}
	tampered := lineage
	tampered.ObservedCount = 0
	if err := ValidateWalkForwardTrialLineage(tampered); err == nil {
		t.Fatal("tampered observed candidate count was accepted")
	}
}

func TestBuildWalkForwardTrialLineageAccountsForRetriesAndTerminalOutcomes(t *testing.T) {
	at := time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)
	runInput := walkForwardLineageSHA("d")
	result := walkForwardLineageSHA("e")
	lineage, err := BuildWalkForwardTrialLineage("experiment-1", walkForwardLineageSHA("a"), []WalkForwardTrialCandidate{
		{
			CandidateID: "schedule-a:window-a", ScheduleFingerprint: walkForwardLineageSHA("b"),
			WindowID: walkForwardLineageSHA("c"), SelectionFingerprint: walkForwardLineageSHA("f"),
			ExecutionFingerprint: walkForwardLineageSHA("1"), InputFingerprint: runInput,
			Attempts: []ResearchTrialAttempt{
				{Sequence: 1, AttemptNumber: 1, Outcome: ResearchTrialStarted, BacktestRunID: "run-1", InputFingerprint: runInput, OccurredAt: at},
				{Sequence: 2, AttemptNumber: 1, Outcome: ResearchTrialFailed, BacktestRunID: "run-1", InputFingerprint: runInput, OccurredAt: at.Add(time.Minute), ErrorCode: "TEMPORARY"},
				{Sequence: 3, AttemptNumber: 2, Outcome: ResearchTrialStarted, BacktestRunID: "run-2", InputFingerprint: runInput, OccurredAt: at.Add(2 * time.Minute)},
				{Sequence: 4, AttemptNumber: 2, Outcome: ResearchTrialSucceeded, BacktestRunID: "run-2", InputFingerprint: runInput, ResultFingerprint: result, OccurredAt: at.Add(3 * time.Minute)},
			},
		},
		{
			CandidateID: "schedule-a:window-b", ScheduleFingerprint: walkForwardLineageSHA("b"),
			WindowID: walkForwardLineageSHA("2"), SelectionFingerprint: walkForwardLineageSHA("3"),
			ExecutionFingerprint: walkForwardLineageSHA("4"), InputFingerprint: runInput,
			Attempts: []ResearchTrialAttempt{
				{Sequence: 1, AttemptNumber: 1, Outcome: ResearchTrialFailed, BacktestRunID: "run-3", InputFingerprint: runInput, OccurredAt: at, ErrorCode: "PERMANENT"},
			},
		},
		{
			CandidateID: "schedule-a:window-c", ScheduleFingerprint: walkForwardLineageSHA("b"),
			WindowID: walkForwardLineageSHA("5"), SelectionFingerprint: walkForwardLineageSHA("6"),
			ExecutionFingerprint: walkForwardLineageSHA("7"), InputFingerprint: runInput,
			Attempts: []ResearchTrialAttempt{
				{Sequence: 1, AttemptNumber: 1, Outcome: ResearchTrialCancelled, BacktestRunID: "run-4", InputFingerprint: runInput, OccurredAt: at},
			},
		},
	})
	if err != nil {
		t.Fatalf("build walk-forward lineage: %v", err)
	}
	if lineage.ExpectedCount != 3 || lineage.SuccessfulCount != 1 || lineage.FailedCount != 1 ||
		lineage.UnresolvedCount != 1 || lineage.Complete {
		t.Fatalf("walk-forward outcome accounting mismatch: %+v", lineage)
	}
	if err := ValidateWalkForwardTrialLineage(lineage); err != nil {
		t.Fatalf("validate walk-forward lineage: %v", err)
	}
}

func TestBuildWalkForwardTrialLineageRejectsInvalidAttemptFingerprint(t *testing.T) {
	_, err := BuildWalkForwardTrialLineage("experiment-1", walkForwardLineageSHA("a"), []WalkForwardTrialCandidate{
		{
			CandidateID: "schedule-a:window-a", ScheduleFingerprint: walkForwardLineageSHA("b"),
			WindowID: walkForwardLineageSHA("c"),
			Attempts: []ResearchTrialAttempt{
				{Sequence: 1, AttemptNumber: 1, Outcome: ResearchTrialSucceeded, BacktestRunID: "run-1",
					InputFingerprint: "invalid", ResultFingerprint: walkForwardLineageSHA("d"),
					OccurredAt: time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)},
			},
		},
	})
	if err == nil {
		t.Fatal("invalid successful attempt fingerprint was accepted")
	}
}
