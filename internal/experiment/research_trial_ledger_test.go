package experiment

import (
	"strings"
	"testing"
	"time"
)

func researchTrialDigest(char byte) string { return strings.Repeat(string(char), 64) }

func researchTrialFixture() ([]ResearchTrialCandidate, []ResearchTrialSourceCoverage) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	candidates := []ResearchTrialCandidate{
		{Family: ResearchTrialBase, CandidateID: "base-1", SourceFingerprint: researchTrialDigest('a'), ParameterFingerprint: researchTrialDigest('b'), InputFingerprint: researchTrialDigest('c'), Attempts: []ResearchTrialAttempt{
			{Sequence: 1, AttemptNumber: 1, Outcome: ResearchTrialSucceeded, BacktestRunID: "run-base", InputFingerprint: researchTrialDigest('c'), ResultFingerprint: researchTrialDigest('d'), OccurredAt: now},
		}},
		{Family: ResearchTrialSensitivity, CandidateID: "sensitivity-1", SourceFingerprint: researchTrialDigest('e'), ParameterFingerprint: researchTrialDigest('f'), InputFingerprint: researchTrialDigest('1'), Attempts: []ResearchTrialAttempt{
			{Sequence: 1, AttemptNumber: 1, Outcome: ResearchTrialFailed, ErrorCode: "worker_failed", OccurredAt: now},
			{Sequence: 2, AttemptNumber: 2, Outcome: ResearchTrialSucceeded, BacktestRunID: "run-sensitivity", InputFingerprint: researchTrialDigest('1'), ResultFingerprint: researchTrialDigest('2'), OccurredAt: now.Add(time.Minute)},
		}},
	}
	coverage := []ResearchTrialSourceCoverage{
		{Family: ResearchTrialBase, SourceVerified: true, ExpectedCandidateCount: 1, ObservedCandidateCount: 1},
		{Family: ResearchTrialSensitivity, SourceVerified: true, ExpectedCandidateCount: 1, ObservedCandidateCount: 1},
		{Family: ResearchTrialInteraction, SourceVerified: true},
		{Family: ResearchTrialWalkForward, SourceVerified: true},
	}
	return candidates, coverage
}

func TestBuildResearchTrialLedgerDeterministicAndCountsTerminalCandidates(t *testing.T) {
	candidates, coverage := researchTrialFixture()
	first, err := BuildResearchTrialLedger("experiment-1", researchTrialDigest('a'), candidates, coverage)
	if err != nil {
		t.Fatal(err)
	}
	reversed := append([]ResearchTrialCandidate(nil), candidates...)
	reversed[0], reversed[1] = reversed[1], reversed[0]
	second, err := BuildResearchTrialLedger("experiment-1", researchTrialDigest('a'), reversed, coverage)
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint != second.Fingerprint {
		t.Fatal("candidate input order changed ledger fingerprint")
	}
	if !first.Complete || first.TrialsConsidered != 2 || first.SuccessfulTrials != 2 || first.FailedTrials != 0 || first.UnresolvedTrials != 0 {
		t.Fatalf("unexpected ledger counts: %+v", first)
	}
	if err := ValidateResearchTrialLedger(first); err != nil {
		t.Fatal(err)
	}
}

func TestBuildResearchTrialLedgerRequiresEveryFamilyAndVerifiedCoverage(t *testing.T) {
	candidates, coverage := researchTrialFixture()
	coverage[2].SourceVerified = false
	ledger, err := BuildResearchTrialLedger("experiment-1", researchTrialDigest('a'), candidates, coverage)
	if err != nil {
		t.Fatal(err)
	}
	if ledger.Complete {
		t.Fatal("unverified interaction source was treated as complete")
	}
	if _, err := BuildResearchTrialLedger("experiment-1", researchTrialDigest('a'), candidates, coverage[:3]); err == nil {
		t.Fatal("missing walk-forward source coverage was accepted")
	}
}

func TestBuildResearchTrialLedgerKeepsUnattemptedAndCancelledCandidatesUnresolved(t *testing.T) {
	candidates, coverage := researchTrialFixture()
	candidates = append(candidates,
		ResearchTrialCandidate{Family: ResearchTrialInteraction, CandidateID: "interaction-1", SourceFingerprint: researchTrialDigest('3'), ParameterFingerprint: researchTrialDigest('4'), InputFingerprint: researchTrialDigest('5')},
		ResearchTrialCandidate{Family: ResearchTrialWalkForward, CandidateID: "wf-1", SourceFingerprint: researchTrialDigest('6'), ParameterFingerprint: researchTrialDigest('7'), InputFingerprint: researchTrialDigest('8'), Attempts: []ResearchTrialAttempt{
			{Sequence: 1, AttemptNumber: 1, Outcome: ResearchTrialCancelled, OccurredAt: time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC)},
		}},
	)
	coverage[2].ExpectedCandidateCount, coverage[2].ObservedCandidateCount = 1, 1
	coverage[3].ExpectedCandidateCount, coverage[3].ObservedCandidateCount = 1, 1
	ledger, err := BuildResearchTrialLedger("experiment-1", researchTrialDigest('a'), candidates, coverage)
	if err != nil {
		t.Fatal(err)
	}
	if ledger.Complete || ledger.UnresolvedTrials != 2 || ledger.TrialsConsidered != 4 {
		t.Fatalf("unresolved candidates were hidden: %+v", ledger)
	}
}

func TestBuildResearchTrialLedgerRejectsAttemptGapsAndSuccessfulAttemptWithoutEvidence(t *testing.T) {
	candidates, coverage := researchTrialFixture()
	candidates[0].Attempts[0].Sequence = 2
	if _, err := BuildResearchTrialLedger("experiment-1", researchTrialDigest('a'), candidates, coverage); err == nil {
		t.Fatal("attempt sequence gap was accepted")
	}
	candidates, coverage = researchTrialFixture()
	candidates[0].Attempts[0].ResultFingerprint = ""
	if _, err := BuildResearchTrialLedger("experiment-1", researchTrialDigest('a'), candidates, coverage); err == nil {
		t.Fatal("successful attempt without result fingerprint was accepted")
	}
}

func TestValidateResearchTrialLedgerRejectsTampering(t *testing.T) {
	candidates, coverage := researchTrialFixture()
	ledger, err := BuildResearchTrialLedger("experiment-1", researchTrialDigest('a'), candidates, coverage)
	if err != nil {
		t.Fatal(err)
	}
	ledger.Candidates[0].CandidateID = "tampered"
	if err := ValidateResearchTrialLedger(ledger); err == nil {
		t.Fatal("tampered candidate was accepted")
	}
}

func TestBuildResearchTrialLedgerPreservesMultipleEventsWithinOneAttempt(t *testing.T) {
	candidates, coverage := researchTrialFixture()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	candidates[0].Attempts = []ResearchTrialAttempt{
		{Sequence: 1, AttemptNumber: 1, Outcome: ResearchTrialAccepted, OccurredAt: now},
		{Sequence: 2, AttemptNumber: 1, Outcome: ResearchTrialStarted, BacktestRunID: "run-base", InputFingerprint: researchTrialDigest('c'), OccurredAt: now.Add(time.Second)},
		{Sequence: 3, AttemptNumber: 1, Outcome: ResearchTrialSucceeded, BacktestRunID: "run-base", InputFingerprint: researchTrialDigest('c'), ResultFingerprint: researchTrialDigest('d'), OccurredAt: now.Add(2 * time.Second)},
	}
	ledger, err := BuildResearchTrialLedger("experiment-1", researchTrialDigest('a'), candidates, coverage)
	if err != nil {
		t.Fatal(err)
	}
	if ledger.SuccessfulTrials != 2 || ledger.UnresolvedTrials != 0 || !ledger.Complete {
		t.Fatalf("same-attempt lifecycle events were not reconciled: %+v", ledger)
	}
}

func TestBuildResearchTrialLedgerRejectsNewAttemptAfterSuccess(t *testing.T) {
	candidates, coverage := researchTrialFixture()
	candidates[0].Attempts = append(candidates[0].Attempts, ResearchTrialAttempt{
		Sequence: 2, AttemptNumber: 2, Outcome: ResearchTrialStarted,
		BacktestRunID: "run-again", InputFingerprint: researchTrialDigest('c'),
		OccurredAt: time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC),
	})
	if _, err := BuildResearchTrialLedger("experiment-1", researchTrialDigest('a'), candidates, coverage); err == nil {
		t.Fatal("new attempt after success was accepted")
	}
}
