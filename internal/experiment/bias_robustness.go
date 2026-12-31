package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const BiasRobustnessSchemaVersion = 3

type BiasRobustnessPolicy struct {
	Version                    int  `json:"version"`
	MinimumUniverseInstruments int  `json:"minimum_universe_instruments"`
	RequireDelistedCoverage    bool `json:"require_delisted_coverage"`
	MinimumTrialsConsidered    int  `json:"minimum_trials_considered"`
	MaximumOverlapPairs        int  `json:"maximum_overlap_pairs"`
	MinimumAdverseScenarios    int  `json:"minimum_adverse_scenarios"`
}

func DefaultBiasRobustnessPolicy() BiasRobustnessPolicy {
	return BiasRobustnessPolicy{Version: 1, MinimumUniverseInstruments: 1, RequireDelistedCoverage: true, MinimumTrialsConsidered: 1, MaximumOverlapPairs: 0, MinimumAdverseScenarios: 2}
}

func (p BiasRobustnessPolicy) Validate() error {
	if p.Version != 1 || p.MinimumUniverseInstruments < 1 || p.MinimumTrialsConsidered < 1 ||
		p.MaximumOverlapPairs < 0 || p.MinimumAdverseScenarios < 2 || p.MinimumAdverseScenarios > 16 {
		return fmt.Errorf("%w: invalid bias/robustness policy bounds", ErrInvalidExperiment)
	}
	return nil
}

type UniverseSelectionEvidence struct {
	PolicyID                  string    `json:"policy_id"`
	DatasetFingerprint        string    `json:"dataset_fingerprint"`
	SnapshotFingerprint       string    `json:"snapshot_fingerprint"`
	SnapshotAt                time.Time `json:"snapshot_at"`
	EligibleInstrumentCount   int       `json:"eligible_instrument_count"`
	IncludedInstrumentCount   int       `json:"included_instrument_count"`
	DelistedInstrumentCount   int       `json:"delisted_instrument_count"`
	DelistedHistoryIncluded   bool      `json:"delisted_history_included"`
	DelistedCoverageVerified  bool      `json:"delisted_coverage_verified"`
	PointInTimeMembership     bool      `json:"point_in_time_membership"`
	ExclusionRulesPredeclared bool      `json:"exclusion_rules_predeclared"`
}

type MultipleTestingEvidence struct {
	TrialsConsidered         int                      `json:"trials_considered"`
	SuccessfulTrials         int                      `json:"successful_trials"`
	FailedTrials             int                      `json:"failed_trials"`
	SelectionMetric          string                   `json:"selection_metric"`
	TrialLedgerFingerprint   string                   `json:"trial_ledger_fingerprint"`
	SelectionWindow          backtest.EvaluationRange `json:"selection_window"`
	EvaluationWindow         backtest.EvaluationRange `json:"evaluation_window"`
	FinalTestWindow          backtest.EvaluationRange `json:"final_test_window"`
	FinalTestUntouched       bool                     `json:"final_test_untouched"`
	SourceFamilies           []string                 `json:"source_families,omitempty"`
	SourceFamilyFingerprints map[string]string        `json:"source_family_fingerprints,omitempty"`
	MissingSourceFamilies    []string                 `json:"missing_source_families,omitempty"`
}

type ExecutionStressScenario struct {
	ID                      string `json:"id"`
	RunID                   string `json:"run_id"`
	InputFingerprint        string `json:"input_fingerprint"`
	ResultFingerprint       string `json:"result_fingerprint"`
	NonCostInputFingerprint string `json:"non_cost_input_fingerprint"`
	CostPolicyFingerprint   string `json:"cost_policy_fingerprint"`
	NetPnL                  string `json:"net_pnl"`
	Adverse                 bool   `json:"adverse"`
	AmbiguousOHLCRule       string `json:"ambiguous_ohlc_rule"`
}

type BiasRobustnessRequest struct {
	Manifest                  backtest.BacktestRunManifest       `json:"manifest"`
	ResultFingerprint         string                             `json:"result_fingerprint"`
	Simulation                backtest.PortfolioSimulationResult `json:"simulation"`
	Universe                  UniverseSelectionEvidence          `json:"universe"`
	MultipleTesting           MultipleTestingEvidence            `json:"multiple_testing"`
	StressScenarios           []ExecutionStressScenario          `json:"stress_scenarios"`
	StressEvidenceFingerprint string                             `json:"stress_evidence_fingerprint,omitempty"`
	Policy                    BiasRobustnessPolicy               `json:"policy"`
}

type BiasRobustnessCheck struct {
	Code   string `json:"code"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type BiasRobustnessReport struct {
	SchemaVersion             int                       `json:"schema_version"`
	RunID                     string                    `json:"run_id"`
	InputFingerprint          string                    `json:"input_fingerprint"`
	ResultFingerprint         string                    `json:"result_fingerprint"`
	DatasetFingerprint        string                    `json:"dataset_fingerprint"`
	Policy                    BiasRobustnessPolicy      `json:"policy"`
	UniverseEvidence          UniverseSelectionEvidence `json:"universe_evidence"`
	MultipleTestingEvidence   MultipleTestingEvidence   `json:"multiple_testing_evidence"`
	StressScenarios           []ExecutionStressScenario `json:"stress_scenarios"`
	StressEvidenceFingerprint string                    `json:"stress_evidence_fingerprint,omitempty"`
	Checks                    []BiasRobustnessCheck     `json:"checks"`
	TradeCount                int                       `json:"trade_count"`
	MissingFeatureProvenance  int                       `json:"missing_feature_provenance"`
	LookAheadViolations       int                       `json:"look_ahead_violations"`
	OverlappingTradePairs     int                       `json:"overlapping_trade_pairs"`
	MaximumConcurrentTrades   int                       `json:"maximum_concurrent_trades"`
	TrialsConsidered          int                       `json:"trials_considered"`
	AdverseScenarioCount      int                       `json:"adverse_scenario_count"`
	BaselineNetPnL            string                    `json:"baseline_net_pnl"`
	PromotionEligible         bool                      `json:"promotion_eligible"`
	Fingerprint               string                    `json:"fingerprint"`
}

// BuildBiasRobustnessReport consumes the immutable run/result plus evidence
// resolved by the application layer from authoritative repositories. Evidence
// references must be integrity-verified before this pure-domain boundary.
func BuildBiasRobustnessReport(req BiasRobustnessRequest) (BiasRobustnessReport, error) {
	if err := req.Policy.Validate(); err != nil {
		return BiasRobustnessReport{}, err
	}
	if err := req.Manifest.Validate(); err != nil {
		return BiasRobustnessReport{}, fmt.Errorf("%w: run manifest: %v", ErrInvalidExperiment, err)
	}
	if len(req.StressScenarios) == 0 && req.StressEvidenceFingerprint != "" {
		return BiasRobustnessReport{}, fmt.Errorf("%w: stress source fingerprint supplied without scenarios", ErrInvalidExperiment)
	}
	if len(req.StressScenarios) > 0 && !validSensitivityDigest(req.StressEvidenceFingerprint) {
		return BiasRobustnessReport{}, fmt.Errorf("%w: persisted stress evidence fingerprint is required", ErrInvalidExperiment)
	}
	if !validSensitivityDigest(req.ResultFingerprint) {
		return BiasRobustnessReport{}, fmt.Errorf("%w: verified result fingerprint is required", ErrInvalidExperiment)
	}
	if req.Manifest.Status != backtest.BacktestRunSucceeded {
		return BiasRobustnessReport{}, fmt.Errorf("%w: only succeeded runs can be assessed", ErrInvalidExperiment)
	}
	if err := req.Simulation.Validate(); err != nil {
		return BiasRobustnessReport{}, fmt.Errorf("%w: simulation: %v", ErrInvalidExperiment, err)
	}
	if req.Simulation.RunID != req.Manifest.RunID || req.Simulation.DatasetFingerprint != req.Manifest.Input.Dataset.Fingerprint {
		return BiasRobustnessReport{}, fmt.Errorf("%w: simulation does not match immutable run identity", ErrInvalidExperiment)
	}
	report := BiasRobustnessReport{
		SchemaVersion: BiasRobustnessSchemaVersion, RunID: req.Manifest.RunID,
		InputFingerprint: req.Manifest.InputFingerprint, ResultFingerprint: req.ResultFingerprint,
		DatasetFingerprint: req.Manifest.Input.Dataset.Fingerprint, UniverseEvidence: req.Universe,
		MultipleTestingEvidence: req.MultipleTesting, StressScenarios: append([]ExecutionStressScenario(nil), req.StressScenarios...),
		StressEvidenceFingerprint: req.StressEvidenceFingerprint,
		Policy:                    req.Policy, TradeCount: len(req.Simulation.Trades),
		BaselineNetPnL: sumTradeNetPnL(req.Simulation.Trades),
	}
	report.LookAheadViolations, report.MissingFeatureProvenance = inspectTradeFeatureAvailability(req.Simulation.Trades)
	report.OverlappingTradePairs, report.MaximumConcurrentTrades = inspectTradeOverlap(req.Simulation.Trades)
	report.TrialsConsidered = req.MultipleTesting.TrialsConsidered
	sort.Slice(report.StressScenarios, func(i, j int) bool { return report.StressScenarios[i].ID < report.StressScenarios[j].ID })
	for _, scenario := range req.StressScenarios {
		if scenario.Adverse {
			report.AdverseScenarioCount++
		}
	}
	report.Checks = []BiasRobustnessCheck{
		checkLookAhead(report.LookAheadViolations, report.MissingFeatureProvenance, report.TradeCount),
		checkUniverse(req.Manifest, req.Universe, req.Policy),
		checkMultipleTesting(req.Manifest, req.MultipleTesting, req.Policy),
		checkOverlap(report.OverlappingTradePairs, req.Policy),
		checkExecutionStress(req.Manifest, req.StressScenarios, report.BaselineNetPnL, req.Policy),
		checkAmbiguousOHLC(req.Manifest.Input.Execution.IntrabarCollisionRule),
	}
	report.PromotionEligible = biasRobustnessChecksEligible(report.Checks)
	fingerprint, err := fingerprintBiasRobustnessReport(report)
	if err != nil {
		return BiasRobustnessReport{}, err
	}
	report.Fingerprint = fingerprint
	return report, nil
}

func inspectTradeFeatureAvailability(trades []backtest.TradeRecord) (violations, missing int) {
	for _, trade := range trades {
		if trade.FeatureRangeStart.IsZero() || trade.FeatureRangeEnd.IsZero() || trade.AvailableAt.IsZero() {
			missing++
			continue
		}
		if trade.FeatureRangeEnd.After(trade.EntryAt) || trade.AvailableAt.After(trade.EntryAt) ||
			!trade.FeatureRangeEnd.Equal(trade.AvailableAt) {
			violations++
		}
	}
	return violations, missing
}

func inspectTradeOverlap(trades []backtest.TradeRecord) (pairs, maximum int) {
	type interval struct {
		start, end time.Time
		key        string
	}
	items := make([]interval, 0, len(trades))
	for _, trade := range trades {
		items = append(items, interval{trade.EntryAt, trade.ExitAt, trade.InstrumentID + "\x00" + trade.Timeframe})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].start.Equal(items[j].start) {
			return items[i].end.Before(items[j].end)
		}
		return items[i].start.Before(items[j].start)
	})
	activeBySeries := make(map[string][]time.Time)
	for _, item := range items {
		active := activeBySeries[item.key]
		kept := active[:0]
		for _, end := range active {
			if end.After(item.start) {
				kept = append(kept, end)
			}
		}
		pairs += len(kept)
		kept = append(kept, item.end)
		activeBySeries[item.key] = kept
		if len(kept) > maximum {
			maximum = len(kept)
		}
	}
	return pairs, maximum
}

func checkLookAhead(violations, missing, tradeCount int) BiasRobustnessCheck {
	if violations > 0 {
		return BiasRobustnessCheck{"look_ahead", "fail", "feature availability occurs after trade entry or feature interval is inconsistent"}
	}
	if missing > 0 || tradeCount == 0 {
		return BiasRobustnessCheck{"look_ahead", "incomplete", "trade feature-availability provenance is missing or no trades are available to inspect"}
	}
	return BiasRobustnessCheck{"look_ahead", "pass", "all trades have feature intervals available before entry"}
}

func biasRobustnessChecksEligible(checks []BiasRobustnessCheck) bool {
	if len(checks) == 0 {
		return false
	}
	for _, check := range checks {
		if check.Status != "pass" {
			return false
		}
	}
	return true
}

func checkUniverse(manifest backtest.BacktestRunManifest, evidence UniverseSelectionEvidence, policy BiasRobustnessPolicy) BiasRobustnessCheck {
	if evidence.PolicyID == "" || evidence.PolicyID != manifest.Input.UniversePolicy ||
		!validSensitivityDigest(evidence.DatasetFingerprint) || evidence.DatasetFingerprint != manifest.Input.Dataset.Fingerprint ||
		!validSensitivityDigest(evidence.SnapshotFingerprint) || evidence.SnapshotAt.IsZero() ||
		evidence.EligibleInstrumentCount < policy.MinimumUniverseInstruments ||
		evidence.IncludedInstrumentCount < 1 || evidence.IncludedInstrumentCount > evidence.EligibleInstrumentCount ||
		evidence.DelistedInstrumentCount < 0 {
		return BiasRobustnessCheck{"survivorship", "incomplete", "universe snapshot evidence is missing or inconsistent with the run policy"}
	}
	if evidence.SnapshotAt.After(manifest.Input.Range.Start) || !evidence.PointInTimeMembership || !evidence.ExclusionRulesPredeclared {
		return BiasRobustnessCheck{"survivorship", "fail", "universe membership is not point-in-time or exclusions were not predeclared"}
	}
	if policy.RequireDelistedCoverage && (!evidence.DelistedCoverageVerified || (evidence.DelistedInstrumentCount > 0 && !evidence.DelistedHistoryIncluded)) {
		return BiasRobustnessCheck{"survivorship", "incomplete", "delisted-instrument coverage is not verified"}
	}
	return BiasRobustnessCheck{"survivorship", "pass", "point-in-time universe and delisted-history evidence satisfy policy"}
}

func checkMultipleTesting(manifest backtest.BacktestRunManifest, e MultipleTestingEvidence, policy BiasRobustnessPolicy) BiasRobustnessCheck {
	if e.TrialsConsidered < policy.MinimumTrialsConsidered || e.SuccessfulTrials < 0 || e.FailedTrials < 0 ||
		e.SuccessfulTrials+e.FailedTrials != e.TrialsConsidered || strings.TrimSpace(e.SelectionMetric) == "" || !validSensitivityDigest(e.TrialLedgerFingerprint) {
		return BiasRobustnessCheck{"data_snooping", "incomplete", "complete trial accounting and selection metric are required"}
	}
	requiredFamilies := []string{
		"base_experiment_trials",
		"base_trial_attempt_events",
		"parameter_interactions",
		"parameter_sensitivity_inventory",
		"walk_forward_inventory",
	}
	if len(e.SourceFamilies) == 0 || len(e.SourceFamilyFingerprints) != len(e.SourceFamilies) || len(e.MissingSourceFamilies) > 0 {
		return BiasRobustnessCheck{"data_snooping", "incomplete", "one or more research candidate families have no authoritative persisted lineage"}
	}
	for _, family := range requiredFamilies {
		fingerprint, ok := e.SourceFamilyFingerprints[family]
		if !ok || !validSensitivityDigest(fingerprint) {
			return BiasRobustnessCheck{"data_snooping", "incomplete", "required research trial source-family fingerprint is missing or invalid"}
		}
	}
	for _, family := range e.SourceFamilies {
		if _, ok := e.SourceFamilyFingerprints[family]; !ok {
			return BiasRobustnessCheck{"data_snooping", "incomplete", "source-family names do not match the fingerprint inventory"}
		}
	}
	if err := e.SelectionWindow.Validate(); err != nil {
		return BiasRobustnessCheck{"data_snooping", "incomplete", "selection window is invalid"}
	}
	if err := e.EvaluationWindow.Validate(); err != nil {
		return BiasRobustnessCheck{"data_snooping", "incomplete", "evaluation window is invalid"}
	}
	if err := e.FinalTestWindow.Validate(); err != nil {
		return BiasRobustnessCheck{"data_snooping", "incomplete", "final-test window is invalid"}
	}
	source := manifest.Input.Range
	if e.SelectionWindow.Start.Before(source.Start) || e.SelectionWindow.End.After(source.End) ||
		e.EvaluationWindow.Start.Before(source.Start) || e.EvaluationWindow.End.After(source.End) ||
		e.FinalTestWindow.Start.Before(source.Start) || e.FinalTestWindow.End.After(source.End) ||
		e.SelectionWindow.End.After(e.EvaluationWindow.Start) || e.EvaluationWindow.End.After(e.FinalTestWindow.Start) || !e.FinalTestUntouched {
		return BiasRobustnessCheck{"data_snooping", "fail", "selection, evaluation, and untouched final-test windows are not strictly isolated"}
	}
	return BiasRobustnessCheck{"data_snooping", "pass", "trial accounting is complete and final-test window is isolated"}
}

func checkOverlap(pairs int, policy BiasRobustnessPolicy) BiasRobustnessCheck {
	if pairs > policy.MaximumOverlapPairs {
		return BiasRobustnessCheck{"overlapping_samples", "fail", "overlapping trade intervals exceed the explicit policy limit"}
	}
	return BiasRobustnessCheck{"overlapping_samples", "pass", "trade interval overlap is within the explicit policy limit"}
}

func checkExecutionStress(manifest backtest.BacktestRunManifest, scenarios []ExecutionStressScenario, baselineNetPnL string, policy BiasRobustnessPolicy) BiasRobustnessCheck {
	if len(scenarios) < policy.MinimumAdverseScenarios {
		return BiasRobustnessCheck{"execution_cost_sensitivity", "incomplete", "insufficient adverse execution/cost scenarios"}
	}
	nonCostFingerprint, err := fingerprintNonCostInputs(manifest.Input)
	if err != nil {
		return BiasRobustnessCheck{"execution_cost_sensitivity", "incomplete", "cannot fingerprint comparable non-cost assumptions"}
	}
	baseline, baselineOK := new(big.Rat).SetString(baselineNetPnL)
	if !baselineOK {
		return BiasRobustnessCheck{"execution_cost_sensitivity", "incomplete", "baseline net PnL is invalid"}
	}
	seenIDs, seenCosts := map[string]struct{}{}, map[string]struct{}{}
	baselineCosts, err := fingerprintJSON(manifest.Input.TradingCosts)
	if err != nil {
		return BiasRobustnessCheck{"execution_cost_sensitivity", "incomplete", "cannot fingerprint baseline cost assumptions"}
	}
	adverseCount := 0
	for _, scenario := range scenarios {
		if strings.TrimSpace(scenario.ID) == "" || strings.TrimSpace(scenario.RunID) == "" || !validSensitivityDigest(scenario.InputFingerprint) || !validSensitivityDigest(scenario.ResultFingerprint) ||
			!validSensitivityDigest(scenario.NonCostInputFingerprint) || !validSensitivityDigest(scenario.CostPolicyFingerprint) ||
			scenario.AmbiguousOHLCRule != "stop_first" {
			return BiasRobustnessCheck{"execution_cost_sensitivity", "fail", "stress scenario is missing verified identity or conservative execution assumptions"}
		}
		if _, ok := seenIDs[scenario.ID]; ok {
			return BiasRobustnessCheck{"execution_cost_sensitivity", "fail", "duplicate stress scenario ID"}
		}
		if _, ok := seenCosts[scenario.CostPolicyFingerprint]; ok {
			return BiasRobustnessCheck{"execution_cost_sensitivity", "fail", "duplicate stress cost policy"}
		}
		seenIDs[scenario.ID], seenCosts[scenario.CostPolicyFingerprint] = struct{}{}, struct{}{}
		if scenario.NonCostInputFingerprint != nonCostFingerprint || scenario.CostPolicyFingerprint == baselineCosts {
			return BiasRobustnessCheck{"execution_cost_sensitivity", "fail", "stress scenario changes non-cost assumptions or reuses baseline costs"}
		}
		value, ok := new(big.Rat).SetString(scenario.NetPnL)
		if !ok || canonicalSensitivityDecimal(value) != scenario.NetPnL {
			return BiasRobustnessCheck{"execution_cost_sensitivity", "incomplete", "stress scenario net PnL is not a canonical exact decimal"}
		}
		if scenario.Adverse {
			adverseCount++
			if value.Cmp(baseline) > 0 {
				return BiasRobustnessCheck{"execution_cost_sensitivity", "fail", "adverse scenario net PnL is better than the baseline"}
			}
		}
	}
	if adverseCount < policy.MinimumAdverseScenarios {
		return BiasRobustnessCheck{"execution_cost_sensitivity", "incomplete", "insufficient adverse scenarios"}
	}
	return BiasRobustnessCheck{"execution_cost_sensitivity", "pass", "distinct adverse cost scenarios preserve identical non-cost assumptions"}
}

func checkAmbiguousOHLC(rule string) BiasRobustnessCheck {
	if rule != "stop_first" {
		return BiasRobustnessCheck{"ambiguous_ohlc", "fail", "ambiguous OHLC outcomes are not resolved conservatively"}
	}
	return BiasRobustnessCheck{"ambiguous_ohlc", "pass", "ambiguous OHLC collisions use stop-first handling"}
}

// FingerprintNonCostBacktestInputs returns the canonical identity of every
// reproducibility input except TradingCosts. It is used to prove stress runs
// differ from baseline only in their trading-cost policy.
func FingerprintNonCostBacktestInputs(input backtest.BacktestReproducibilityInput) (string, error) {
	if err := input.Validate(); err != nil {
		return "", fmt.Errorf("%w: validate backtest input: %v", ErrInvalidExperiment, err)
	}
	return fingerprintNonCostInputs(input)
}

func fingerprintNonCostInputs(input backtest.BacktestReproducibilityInput) (string, error) {
	payload := struct {
		Strategy       backtest.StrategyConfiguration `json:"strategy"`
		Dataset        backtest.DatasetIdentity       `json:"dataset"`
		Scopes         []backtest.InstrumentScope     `json:"scopes"`
		Range          backtest.EvaluationRange       `json:"range"`
		UniversePolicy string                         `json:"universe_policy"`
		Execution      backtest.ExecutionPolicy       `json:"execution"`
		Portfolio      backtest.PortfolioConfig       `json:"portfolio"`
		CarryCosts     backtest.CarryCostPolicy       `json:"carry_costs"`
		EngineVersion  string                         `json:"engine_version"`
		Performance    backtest.PerformancePolicy     `json:"performance"`
	}{input.Strategy, input.Dataset, input.Scopes, input.Range, input.UniversePolicy, input.Execution, input.Portfolio, input.CarryCosts, input.EngineVersion, input.Performance}
	return fingerprintJSON(payload)
}

// FingerprintTradingCostPolicy returns a stable SHA-256 identity for an
// immutable M13 trading-cost policy.
func FingerprintTradingCostPolicy(policy backtest.TradingCostPolicy) (string, error) {
	if err := policy.Validate(); err != nil {
		return "", fmt.Errorf("%w: invalid trading-cost policy: %v", ErrInvalidExperiment, err)
	}
	return fingerprintJSON(policy)
}

func fingerprintJSON(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func sumTradeNetPnL(trades []backtest.TradeRecord) string {
	total := new(big.Rat)
	for _, trade := range trades {
		value, ok := new(big.Rat).SetString(trade.NetPnL)
		if ok {
			total.Add(total, value)
		}
	}
	return total.FloatString(18)
}

func fingerprintBiasRobustnessReport(report BiasRobustnessReport) (string, error) {
	report.Fingerprint = ""
	return fingerprintJSON(report)
}

// FingerprintLegacyBiasRobustnessReportV2 preserves integrity reads for
// immutable M15.5.2 report artifacts created before M15.5.3 added source-family
// lineage fields to MultipleTestingEvidence.
func FingerprintLegacyBiasRobustnessReportV2(report BiasRobustnessReport) (string, error) {
	type legacyMultipleTestingEvidence struct {
		TrialsConsidered       int                      `json:"trials_considered"`
		SuccessfulTrials       int                      `json:"successful_trials"`
		FailedTrials           int                      `json:"failed_trials"`
		SelectionMetric        string                   `json:"selection_metric"`
		TrialLedgerFingerprint string                   `json:"trial_ledger_fingerprint"`
		SelectionWindow        backtest.EvaluationRange `json:"selection_window"`
		EvaluationWindow       backtest.EvaluationRange `json:"evaluation_window"`
		FinalTestWindow        backtest.EvaluationRange `json:"final_test_window"`
		FinalTestUntouched     bool                     `json:"final_test_untouched"`
	}
	type legacyBiasRobustnessReport struct {
		SchemaVersion             int                           `json:"schema_version"`
		RunID                     string                        `json:"run_id"`
		InputFingerprint          string                        `json:"input_fingerprint"`
		ResultFingerprint         string                        `json:"result_fingerprint"`
		DatasetFingerprint        string                        `json:"dataset_fingerprint"`
		Policy                    BiasRobustnessPolicy          `json:"policy"`
		UniverseEvidence          UniverseSelectionEvidence     `json:"universe_evidence"`
		MultipleTestingEvidence   legacyMultipleTestingEvidence `json:"multiple_testing_evidence"`
		StressScenarios           []ExecutionStressScenario     `json:"stress_scenarios"`
		StressEvidenceFingerprint string                        `json:"stress_evidence_fingerprint,omitempty"`
		Checks                    []BiasRobustnessCheck         `json:"checks"`
		TradeCount                int                           `json:"trade_count"`
		MissingFeatureProvenance  int                           `json:"missing_feature_provenance"`
		LookAheadViolations       int                           `json:"look_ahead_violations"`
		OverlappingTradePairs     int                           `json:"overlapping_trade_pairs"`
		MaximumConcurrentTrades   int                           `json:"maximum_concurrent_trades"`
		TrialsConsidered          int                           `json:"trials_considered"`
		AdverseScenarioCount      int                           `json:"adverse_scenario_count"`
		BaselineNetPnL            string                        `json:"baseline_net_pnl"`
		PromotionEligible         bool                          `json:"promotion_eligible"`
		Fingerprint               string                        `json:"fingerprint"`
	}
	legacy := legacyBiasRobustnessReport{
		SchemaVersion: report.SchemaVersion, RunID: report.RunID,
		InputFingerprint: report.InputFingerprint, ResultFingerprint: report.ResultFingerprint,
		DatasetFingerprint: report.DatasetFingerprint, Policy: report.Policy,
		UniverseEvidence: report.UniverseEvidence,
		MultipleTestingEvidence: legacyMultipleTestingEvidence{
			TrialsConsidered:       report.MultipleTestingEvidence.TrialsConsidered,
			SuccessfulTrials:       report.MultipleTestingEvidence.SuccessfulTrials,
			FailedTrials:           report.MultipleTestingEvidence.FailedTrials,
			SelectionMetric:        report.MultipleTestingEvidence.SelectionMetric,
			TrialLedgerFingerprint: report.MultipleTestingEvidence.TrialLedgerFingerprint,
			SelectionWindow:        report.MultipleTestingEvidence.SelectionWindow,
			EvaluationWindow:       report.MultipleTestingEvidence.EvaluationWindow,
			FinalTestWindow:        report.MultipleTestingEvidence.FinalTestWindow,
			FinalTestUntouched:     report.MultipleTestingEvidence.FinalTestUntouched,
		},
		StressScenarios:           report.StressScenarios,
		StressEvidenceFingerprint: report.StressEvidenceFingerprint,
		Checks:                    report.Checks, TradeCount: report.TradeCount,
		MissingFeatureProvenance: report.MissingFeatureProvenance,
		LookAheadViolations:      report.LookAheadViolations,
		OverlappingTradePairs:    report.OverlappingTradePairs,
		MaximumConcurrentTrades:  report.MaximumConcurrentTrades,
		TrialsConsidered:         report.TrialsConsidered,
		AdverseScenarioCount:     report.AdverseScenarioCount,
		BaselineNetPnL:           report.BaselineNetPnL,
		PromotionEligible:        report.PromotionEligible,
	}
	legacy.Fingerprint = ""
	encoded, err := json.Marshal(legacy)
	if err != nil {
		return "", fmt.Errorf("encode legacy M15.5.2 robustness report: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
