package experiment

import (
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func TestBiasRobustnessPolicyRejectsUnsafeBounds(t *testing.T) {
	policy := DefaultBiasRobustnessPolicy()
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}
	policy.MinimumAdverseScenarios = 1
	if err := policy.Validate(); err == nil {
		t.Fatal("expected fewer than two adverse scenarios to be rejected")
	}
}

func TestLookAheadDiagnosticFailsClosedOnMissingAndFutureProvenance(t *testing.T) {
	if got := checkLookAhead(0, 1, 1); got.Status != "incomplete" {
		t.Fatalf("missing provenance: %+v", got)
	}
	if got := checkLookAhead(1, 0, 1); got.Status != "fail" {
		t.Fatalf("future feature: %+v", got)
	}
	if got := checkLookAhead(0, 0, 1); got.Status != "pass" {
		t.Fatalf("valid provenance: %+v", got)
	}
}

func TestTradeOverlapCountsOnlySameInstrumentTimeframe(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	trades := []backtest.TradeRecord{
		{InstrumentID: "BTCUSDT", Timeframe: "1h", EntryAt: start, ExitAt: start.Add(3 * time.Hour)},
		{InstrumentID: "BTCUSDT", Timeframe: "1h", EntryAt: start.Add(time.Hour), ExitAt: start.Add(2 * time.Hour)},
		{InstrumentID: "ETHUSDT", Timeframe: "1h", EntryAt: start.Add(time.Hour), ExitAt: start.Add(2 * time.Hour)},
		{InstrumentID: "BTCUSDT", Timeframe: "1h", EntryAt: start.Add(2 * time.Hour), ExitAt: start.Add(4 * time.Hour)},
	}
	pairs, maximum := inspectTradeOverlap(trades)
	if pairs != 2 || maximum != 2 {
		t.Fatalf("got pairs=%d maximum=%d, want 2 and 2", pairs, maximum)
	}
	if got := checkOverlap(pairs, DefaultBiasRobustnessPolicy()); got.Status != "fail" {
		t.Fatalf("overlap gate: %+v", got)
	}
}

func TestSurvivorshipDiagnosticRequiresPointInTimeAndDelistedEvidence(t *testing.T) {
	manifest := backtest.BacktestRunManifest{Input: backtest.BacktestReproducibilityInput{
		UniversePolicy: "historical-point-in-time-v1",
		Dataset:        backtest.DatasetIdentity{Fingerprint: strings.Repeat("b", 64)},
		Range:          backtest.EvaluationRange{Start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)},
	}}
	evidence := UniverseSelectionEvidence{
		PolicyID: manifest.Input.UniversePolicy, DatasetFingerprint: strings.Repeat("b", 64), SnapshotFingerprint: strings.Repeat("a", 64),
		SnapshotAt: manifest.Input.Range.Start.Add(-time.Hour), EligibleInstrumentCount: 100,
		IncludedInstrumentCount: 100, DelistedInstrumentCount: 4, DelistedHistoryIncluded: true,
		DelistedCoverageVerified: true, PointInTimeMembership: true, ExclusionRulesPredeclared: true,
	}
	if got := checkUniverse(manifest, evidence, DefaultBiasRobustnessPolicy()); got.Status != "pass" {
		t.Fatalf("valid universe evidence: %+v", got)
	}
	evidence.DelistedHistoryIncluded = false
	if got := checkUniverse(manifest, evidence, DefaultBiasRobustnessPolicy()); got.Status != "incomplete" {
		t.Fatalf("missing delisted history: %+v", got)
	}
	evidence.DelistedHistoryIncluded = true
	evidence.SnapshotAt = manifest.Input.Range.Start.Add(time.Hour)
	if got := checkUniverse(manifest, evidence, DefaultBiasRobustnessPolicy()); got.Status != "fail" {
		t.Fatalf("future universe snapshot: %+v", got)
	}
}

func TestMultipleTestingDiagnosticRejectsWindowLeakageAndMissingTrials(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	window := func(a, b int) backtest.EvaluationRange {
		return backtest.EvaluationRange{Start: start.Add(time.Duration(a) * 24 * time.Hour), End: start.Add(time.Duration(b) * 24 * time.Hour)}
	}
	manifest := backtest.BacktestRunManifest{Input: backtest.BacktestReproducibilityInput{Range: window(0, 100)}}
	evidence := MultipleTestingEvidence{
		TrialsConsidered: 12, SuccessfulTrials: 10, FailedTrials: 2, SelectionMetric: "net_return", TrialLedgerFingerprint: strings.Repeat("a", 64),
		SelectionWindow: window(0, 40), EvaluationWindow: window(40, 70), FinalTestWindow: window(70, 100), FinalTestUntouched: true,
		SourceFamilies: []string{
			"base_experiment_trials", "base_trial_attempt_events",
			"parameter_interactions", "parameter_sensitivity_inventory", "walk_forward_inventory",
		},
		SourceFamilyFingerprints: map[string]string{
			"base_experiment_trials":          strings.Repeat("b", 64),
			"base_trial_attempt_events":       strings.Repeat("c", 64),
			"parameter_interactions":          strings.Repeat("d", 64),
			"parameter_sensitivity_inventory": strings.Repeat("e", 64),
			"walk_forward_inventory":          strings.Repeat("f", 64),
		},
	}
	if got := checkMultipleTesting(manifest, evidence, DefaultBiasRobustnessPolicy()); got.Status != "pass" {
		t.Fatalf("valid trial evidence: %+v", got)
	}
	evidence.TrialsConsidered = 13
	if got := checkMultipleTesting(manifest, evidence, DefaultBiasRobustnessPolicy()); got.Status != "incomplete" {
		t.Fatalf("incomplete trial accounting: %+v", got)
	}
	evidence.TrialsConsidered = 12
	evidence.SelectionWindow = window(0, 50)
	if got := checkMultipleTesting(manifest, evidence, DefaultBiasRobustnessPolicy()); got.Status != "fail" {
		t.Fatalf("overlapping selection/evaluation: %+v", got)
	}
}

func TestExecutionStressRequiresIndependentAdverseScenarios(t *testing.T) {
	if got := checkExecutionStress(backtest.BacktestRunManifest{}, nil, "10", DefaultBiasRobustnessPolicy()); got.Status != "incomplete" {
		t.Fatalf("missing stress scenarios: %+v", got)
	}
}

func TestExecutionStressRequiresComparableAdverseResults(t *testing.T) {
	manifest := backtest.BacktestRunManifest{Input: backtest.BacktestReproducibilityInput{}}
	nonCost, err := fingerprintNonCostInputs(manifest.Input)
	if err != nil {
		t.Fatal(err)
	}
	scenarios := []ExecutionStressScenario{
		{ID: "higher-fees", RunID: "stress-1", InputFingerprint: strings.Repeat("d", 64), ResultFingerprint: strings.Repeat("e", 64), NonCostInputFingerprint: nonCost, CostPolicyFingerprint: strings.Repeat("b", 64), NetPnL: "8", Adverse: true, AmbiguousOHLCRule: "stop_first"},
		{ID: "higher-slippage", RunID: "stress-2", InputFingerprint: strings.Repeat("f", 64), ResultFingerprint: strings.Repeat("1", 64), NonCostInputFingerprint: nonCost, CostPolicyFingerprint: strings.Repeat("c", 64), NetPnL: "7", Adverse: true, AmbiguousOHLCRule: "stop_first"},
	}
	if got := checkExecutionStress(manifest, scenarios, "10", DefaultBiasRobustnessPolicy()); got.Status != "pass" {
		t.Fatalf("valid adverse scenarios: %+v", got)
	}
	scenarios[1].NetPnL = "11"
	if got := checkExecutionStress(manifest, scenarios, "10", DefaultBiasRobustnessPolicy()); got.Status != "fail" {
		t.Fatalf("optimistic adverse result: %+v", got)
	}
}

func TestIncompleteOrFailedDiagnosticsNeverPassPromotionGate(t *testing.T) {
	if biasRobustnessChecksEligible(nil) {
		t.Fatal("empty diagnostics must not pass")
	}
	if biasRobustnessChecksEligible([]BiasRobustnessCheck{{Code: "look_ahead", Status: "incomplete"}}) {
		t.Fatal("incomplete evidence must block promotion")
	}
	if biasRobustnessChecksEligible([]BiasRobustnessCheck{{Code: "survivorship", Status: "fail"}}) {
		t.Fatal("failed evidence must block promotion")
	}
	if !biasRobustnessChecksEligible([]BiasRobustnessCheck{{Code: "look_ahead", Status: "pass"}, {Code: "survivorship", Status: "pass"}}) {
		t.Fatal("all passing checks should satisfy the gate")
	}
	if got := checkLookAhead(0, 0, 0); got.Status != "incomplete" {
		t.Fatalf("zero-trade evidence: %+v", got)
	}
}

func TestBiasRobustnessFingerprintBindsSourceEvidence(t *testing.T) {
	report := BiasRobustnessReport{
		RunID: "run-1", InputFingerprint: strings.Repeat("a", 64), ResultFingerprint: strings.Repeat("b", 64),
		UniverseEvidence:        UniverseSelectionEvidence{SnapshotFingerprint: strings.Repeat("c", 64)},
		MultipleTestingEvidence: MultipleTestingEvidence{TrialLedgerFingerprint: strings.Repeat("d", 64)},
		StressScenarios:         []ExecutionStressScenario{{ID: "fees", ResultFingerprint: strings.Repeat("e", 64), NetPnL: "8"}},
	}
	first, err := fingerprintBiasRobustnessReport(report)
	if err != nil {
		t.Fatal(err)
	}
	report.StressScenarios[0].NetPnL = "7"
	second, err := fingerprintBiasRobustnessReport(report)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("source stress evidence must contribute to the report fingerprint")
	}
}

func TestAmbiguousOHLCMustBeConservative(t *testing.T) {
	if got := checkAmbiguousOHLC("target_first"); got.Status != "fail" {
		t.Fatalf("optimistic collision policy: %+v", got)
	}
	if got := checkAmbiguousOHLC("stop_first"); got.Status != "pass" {
		t.Fatalf("conservative collision policy: %+v", got)
	}
}

func TestLegacyBiasRobustnessV2FingerprintRemainsStable(t *testing.T) {
	report := BiasRobustnessReport{
		SchemaVersion: 2, RunID: "run-legacy", InputFingerprint: strings.Repeat("a", 64),
		ResultFingerprint: strings.Repeat("b", 64), DatasetFingerprint: strings.Repeat("c", 64),
		Policy: DefaultBiasRobustnessPolicy(), Checks: []BiasRobustnessCheck{
			{Code: "data_snooping", Status: "incomplete", Reason: "legacy report had no verified trial lineage"},
		},
		StressScenarios: []ExecutionStressScenario{}, BaselineNetPnL: "0",
		MultipleTestingEvidence: MultipleTestingEvidence{},
	}
	currentFingerprint, err := fingerprintBiasRobustnessReport(report)
	if err != nil {
		t.Fatal(err)
	}
	legacyFingerprint, err := FingerprintLegacyBiasRobustnessReportV2(report)
	if err != nil {
		t.Fatal(err)
	}
	if currentFingerprint != legacyFingerprint {
		t.Fatalf("legacy v2 fingerprint changed: current=%s legacy=%s", currentFingerprint, legacyFingerprint)
	}
}
