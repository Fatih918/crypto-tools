package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"sort"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const MarketRegimePerformanceReportSchemaVersion = 1

type MarketRegimeTradeAttributionStatus string

const (
	MarketRegimeTradeMatched      MarketRegimeTradeAttributionStatus = "matched"
	MarketRegimeTradeInsufficient MarketRegimeTradeAttributionStatus = "insufficient_evidence"
	MarketRegimeTradeStale        MarketRegimeTradeAttributionStatus = "stale_artifact"
	MarketRegimeTradeMissing      MarketRegimeTradeAttributionStatus = "missing_artifact"
)

type MarketRegimeTradeAttribution struct {
	TradeID                    string                             `json:"trade_id"`
	InstrumentID               string                             `json:"instrument_id"`
	Timeframe                  string                             `json:"timeframe"`
	EntryAt                    time.Time                          `json:"entry_at"`
	GrossPnL                   string                             `json:"gross_pnl"`
	NetPnL                     string                             `json:"net_pnl"`
	InitialRiskAmount          string                             `json:"initial_risk_amount"`
	Status                     MarketRegimeTradeAttributionStatus `json:"status"`
	Reason                     string                             `json:"reason,omitempty"`
	ArtifactFingerprint        string                             `json:"artifact_fingerprint,omitempty"`
	ArtifactDatasetFingerprint string                             `json:"artifact_dataset_fingerprint,omitempty"`
	ArtifactEvaluatedAt        *time.Time                         `json:"artifact_evaluated_at,omitempty"`
	ArtifactPolicyVersion      int                                `json:"artifact_policy_version,omitempty"`
	ArtifactBarIntervalSeconds int64                              `json:"artifact_bar_interval_seconds,omitempty"`
	Trend                      MarketRegimeLabel                  `json:"trend"`
	Volatility                 MarketVolatilityBand               `json:"volatility"`
	Liquidity                  MarketLiquidityBand                `json:"liquidity"`
}

type MarketRegimePerformanceCoverage struct {
	TradeCount                    int        `json:"trade_count"`
	ClassifiedTradeCount          int        `json:"classified_trade_count"`
	InsufficientEvidenceCount     int        `json:"insufficient_evidence_count"`
	StaleArtifactCount            int        `json:"stale_artifact_count"`
	MissingArtifactCount          int        `json:"missing_artifact_count"`
	ArtifactCoveragePercent       string     `json:"artifact_coverage_percent"`
	ClassificationCoveragePercent string     `json:"classification_coverage_percent"`
	Status                        string     `json:"status"`
	DateCoverageStart             *time.Time `json:"date_coverage_start,omitempty"`
	DateCoverageEnd               *time.Time `json:"date_coverage_end,omitempty"`
}

type MarketRegimePerformanceSegment struct {
	Dimension         string    `json:"dimension"`
	Value             string    `json:"value"`
	Definition        string    `json:"definition"`
	SampleCount       int       `json:"sample_count"`
	WinCount          int       `json:"win_count"`
	LossCount         int       `json:"loss_count"`
	BreakevenCount    int       `json:"breakeven_count"`
	WinRatePercent    string    `json:"win_rate_percent"`
	GrossPnL          string    `json:"gross_pnl"`
	NetPnL            string    `json:"net_pnl"`
	AverageNetPnL     string    `json:"average_net_pnl"`
	AverageRealizedR  string    `json:"average_realized_r"`
	DateCoverageStart time.Time `json:"date_coverage_start"`
	DateCoverageEnd   time.Time `json:"date_coverage_end"`
	DataQualityStatus string    `json:"data_quality_status"`
}

type MarketRegimePerformanceReport struct {
	SchemaVersion      int                              `json:"schema_version"`
	RunID              string                           `json:"run_id"`
	InputFingerprint   string                           `json:"input_fingerprint"`
	ResultFingerprint  string                           `json:"result_fingerprint"`
	DatasetFingerprint string                           `json:"dataset_fingerprint"`
	ProviderID         string                           `json:"provider_id"`
	PolicyFingerprint  string                           `json:"policy_fingerprint"`
	EvaluationRange    backtest.EvaluationRange         `json:"evaluation_range"`
	Coverage           MarketRegimePerformanceCoverage  `json:"coverage"`
	Segments           []MarketRegimePerformanceSegment `json:"segments"`
	Attributions       []MarketRegimeTradeAttribution   `json:"attributions"`
	Limitations        []string                         `json:"limitations"`
	Fingerprint        string                           `json:"fingerprint"`
}

type marketRegimeSegmentAccumulator struct {
	segment   MarketRegimePerformanceSegment
	gross     *big.Rat
	net       *big.Rat
	realizedR *big.Rat
}

func BuildMarketRegimePerformanceReport(
	manifest backtest.BacktestRunManifest,
	simulation backtest.PortfolioSimulationResult,
	resultFingerprint, policyFingerprint string,
	artifacts []MarketRegimeArtifact,
) (MarketRegimePerformanceReport, error) {
	if err := manifest.Validate(); err != nil {
		return MarketRegimePerformanceReport{}, fmt.Errorf("%w: invalid run manifest: %v", ErrInvalidExperiment, err)
	}
	if manifest.Status != backtest.BacktestRunSucceeded {
		return MarketRegimePerformanceReport{}, fmt.Errorf("%w: only succeeded runs can be regime-segmented", ErrInvalidExperiment)
	}
	if err := simulation.Validate(); err != nil {
		return MarketRegimePerformanceReport{}, fmt.Errorf("%w: invalid backtest result: %v", ErrInvalidExperiment, err)
	}
	if simulation.RunID != manifest.RunID ||
		simulation.DatasetFingerprint != manifest.Input.Dataset.Fingerprint ||
		!validMarketRegimeDigest(resultFingerprint) ||
		!validMarketRegimeDigest(policyFingerprint) {
		return MarketRegimePerformanceReport{}, fmt.Errorf("%w: result and run identity mismatch", ErrInvalidExperiment)
	}

	scopes := make(map[string]struct{}, len(manifest.Input.Scopes))
	for _, scope := range manifest.Input.Scopes {
		scopes[scope.InstrumentID+"\x00"+scope.Timeframe] = struct{}{}
	}
	byScope := make(map[string][]MarketRegimeArtifact)
	for _, artifact := range artifacts {
		if err := artifact.Validate(); err != nil {
			return MarketRegimePerformanceReport{}, fmt.Errorf("%w: invalid source regime artifact: %v", ErrInvalidExperiment, err)
		}
		if artifact.ProviderID != manifest.Input.Dataset.ProviderID ||
			artifact.PolicyFingerprint != policyFingerprint {
			return MarketRegimePerformanceReport{}, fmt.Errorf("%w: regime artifact provider or policy differs from report identity", ErrInvalidExperiment)
		}
		key := artifact.InstrumentID + "\x00" + artifact.Timeframe
		if _, ok := scopes[key]; !ok {
			return MarketRegimePerformanceReport{}, fmt.Errorf("%w: regime artifact is outside the run's declared scopes", ErrInvalidExperiment)
		}
		byScope[key] = append(byScope[key], artifact)
	}
	for key := range byScope {
		sort.Slice(byScope[key], func(i, j int) bool {
			return byScope[key][i].EvaluatedAt.Before(byScope[key][j].EvaluatedAt)
		})
	}

	attributions := make([]MarketRegimeTradeAttribution, 0, len(simulation.Trades))
	for _, trade := range simulation.Trades {
		key := trade.InstrumentID + "\x00" + trade.Timeframe
		if _, ok := scopes[key]; !ok {
			return MarketRegimePerformanceReport{}, fmt.Errorf("%w: trade %s is outside the immutable run scopes", ErrInvalidExperiment, trade.TradeID)
		}
		if trade.EntryAt.Before(manifest.Input.Range.Start) || !trade.EntryAt.Before(manifest.Input.Range.End) {
			return MarketRegimePerformanceReport{}, fmt.Errorf("%w: trade %s entry is outside the run evaluation range", ErrInvalidExperiment, trade.TradeID)
		}
		attribution := MarketRegimeTradeAttribution{
			TradeID: trade.TradeID, InstrumentID: trade.InstrumentID, Timeframe: trade.Timeframe,
			EntryAt: trade.EntryAt, GrossPnL: trade.GrossPnL, NetPnL: trade.NetPnL,
			InitialRiskAmount: trade.InitialRiskAmount,
			Trend:             MarketRegimeUnknown, Volatility: MarketVolatilityUnknown, Liquidity: MarketLiquidityUnknown,
			Status: MarketRegimeTradeMissing, Reason: "no regime artifact found in the bounded report lookback",
		}
		candidates := byScope[key]
		index := sort.Search(len(candidates), func(i int) bool {
			return candidates[i].EvaluatedAt.After(trade.EntryAt)
		})
		if index > 0 {
			artifact := candidates[index-1]
			evaluatedAt := artifact.EvaluatedAt.UTC()
			attribution.ArtifactFingerprint = artifact.Fingerprint
			attribution.ArtifactDatasetFingerprint = artifact.DatasetFingerprint
			attribution.ArtifactEvaluatedAt = &evaluatedAt
			attribution.ArtifactPolicyVersion = artifact.Classification.Policy.Version
			attribution.ArtifactBarIntervalSeconds = artifact.Classification.Policy.BarIntervalSeconds
			attribution.Trend = artifact.Classification.Trend
			attribution.Volatility = artifact.Classification.Volatility
			attribution.Liquidity = artifact.Classification.Liquidity
			age := trade.EntryAt.Sub(artifact.EvaluatedAt)
			if age > time.Duration(artifact.Classification.Policy.BarIntervalSeconds)*time.Second {
				attribution.Status = MarketRegimeTradeStale
				attribution.Reason = "latest regime artifact is older than one policy bar interval"
			} else if artifact.Classification.Status == MarketRegimeInsufficient {
				attribution.Status = MarketRegimeTradeInsufficient
				attribution.Reason = "regime artifact has insufficient source bars"
			} else {
				attribution.Status = MarketRegimeTradeMatched
				attribution.Reason = ""
			}
		}
		attributions = append(attributions, attribution)
	}
	sort.Slice(attributions, func(i, j int) bool {
		return attributions[i].TradeID < attributions[j].TradeID
	})

	report := MarketRegimePerformanceReport{
		SchemaVersion: MarketRegimePerformanceReportSchemaVersion,
		RunID:         manifest.RunID, InputFingerprint: manifest.InputFingerprint,
		ResultFingerprint: resultFingerprint, DatasetFingerprint: manifest.Input.Dataset.Fingerprint,
		ProviderID: manifest.Input.Dataset.ProviderID, PolicyFingerprint: policyFingerprint,
		EvaluationRange: manifest.Input.Range, Attributions: attributions,
		Limitations: []string{
			"Regime attribution uses the latest artifact evaluated at or before trade entry; artifacts older than one policy bar interval are excluded.",
			"Segment metrics are descriptive trade-level aggregates and do not establish causality or statistical significance.",
			"Portfolio-level drawdown and exposure are not segmented because overlapping positions make trade attribution non-additive.",
			"Missing artifacts mean no matching evidence was found within the bounded report lookback; they are not evidence of an unknown market regime.",
		},
	}
	report.Coverage, report.Segments = summarizeMarketRegimeAttributions(attributions)
	fingerprint, err := report.calculateFingerprint()
	if err != nil {
		return MarketRegimePerformanceReport{}, err
	}
	report.Fingerprint = fingerprint
	return report, nil
}

func summarizeMarketRegimeAttributions(attributions []MarketRegimeTradeAttribution) (MarketRegimePerformanceCoverage, []MarketRegimePerformanceSegment) {
	coverage := MarketRegimePerformanceCoverage{
		TradeCount: len(attributions), ArtifactCoveragePercent: "0",
		ClassificationCoveragePercent: "0", Status: "no_trades",
	}
	if len(attributions) == 0 {
		return coverage, []MarketRegimePerformanceSegment{}
	}
	var coverageStart, coverageEnd time.Time
	accumulators := make(map[string]*marketRegimeSegmentAccumulator)
	for _, attribution := range attributions {
		if coverageStart.IsZero() || attribution.EntryAt.Before(coverageStart) {
			coverageStart = attribution.EntryAt
		}
		if coverageEnd.IsZero() || attribution.EntryAt.After(coverageEnd) {
			coverageEnd = attribution.EntryAt
		}
		switch attribution.Status {
		case MarketRegimeTradeMatched:
			coverage.ClassifiedTradeCount++
		case MarketRegimeTradeInsufficient:
			coverage.InsufficientEvidenceCount++
		case MarketRegimeTradeStale:
			coverage.StaleArtifactCount++
		case MarketRegimeTradeMissing:
			coverage.MissingArtifactCount++
		}
		if attribution.Status != MarketRegimeTradeMatched && attribution.Status != MarketRegimeTradeInsufficient {
			continue
		}
		for _, item := range []struct{ dimension, value, definition string }{
			{"trend", string(attribution.Trend), "Trailing close-to-close return label from the versioned market-regime policy."},
			{"volatility", string(attribution.Volatility), "Average candle range percentage label from the versioned market-regime policy."},
			{"liquidity", string(attribution.Liquidity), "Average quote-volume label from the versioned market-regime policy."},
		} {
			key := item.dimension + "\x00" + item.value
			acc := accumulators[key]
			if acc == nil {
				acc = &marketRegimeSegmentAccumulator{
					segment: MarketRegimePerformanceSegment{
						Dimension: item.dimension, Value: item.value, Definition: item.definition,
						WinRatePercent: "0", GrossPnL: "0", NetPnL: "0", AverageNetPnL: "0", AverageRealizedR: "0",
						DataQualityStatus: "sufficient",
					},
					gross: new(big.Rat), net: new(big.Rat), realizedR: new(big.Rat),
				}
				if item.value == "unknown" {
					acc.segment.DataQualityStatus = "insufficient_evidence"
				}
				accumulators[key] = acc
			}
			acc.segment.SampleCount++
			if acc.segment.DateCoverageStart.IsZero() || attribution.EntryAt.Before(acc.segment.DateCoverageStart) {
				acc.segment.DateCoverageStart = attribution.EntryAt
			}
			if acc.segment.DateCoverageEnd.IsZero() || attribution.EntryAt.After(acc.segment.DateCoverageEnd) {
				acc.segment.DateCoverageEnd = attribution.EntryAt
			}
			gross, _ := new(big.Rat).SetString(attribution.GrossPnL)
			net, _ := new(big.Rat).SetString(attribution.NetPnL)
			risk, _ := new(big.Rat).SetString(attribution.InitialRiskAmount)
			acc.gross.Add(acc.gross, gross)
			acc.net.Add(acc.net, net)
			if risk.Sign() > 0 {
				acc.realizedR.Add(acc.realizedR, new(big.Rat).Quo(net, risk))
			}
			switch net.Sign() {
			case 1:
				acc.segment.WinCount++
			case -1:
				acc.segment.LossCount++
			default:
				acc.segment.BreakevenCount++
			}
		}
	}
	if coverageStartUTC := coverageStart.UTC(); !coverageStart.IsZero() {
		coverage.DateCoverageStart = &coverageStartUTC
	}
	if coverageEndUTC := coverageEnd.UTC(); !coverageEnd.IsZero() {
		coverage.DateCoverageEnd = &coverageEndUTC
	}
	attributed := coverage.ClassifiedTradeCount + coverage.InsufficientEvidenceCount
	coverage.ArtifactCoveragePercent = canonicalMarketRegimeOutputDecimal(new(big.Rat).Mul(big.NewRat(int64(attributed), int64(len(attributions))), big.NewRat(100, 1)))
	coverage.ClassificationCoveragePercent = canonicalMarketRegimeOutputDecimal(new(big.Rat).Mul(big.NewRat(int64(coverage.ClassifiedTradeCount), int64(len(attributions))), big.NewRat(100, 1)))
	switch {
	case coverage.ClassifiedTradeCount == len(attributions):
		coverage.Status = "complete"
	case attributed > 0:
		coverage.Status = "partial"
	default:
		coverage.Status = "unavailable"
	}
	segments := make([]MarketRegimePerformanceSegment, 0, len(accumulators))
	for _, acc := range accumulators {
		s := acc.segment
		n := big.NewRat(int64(s.SampleCount), 1)
		s.GrossPnL = canonicalMarketRegimeOutputDecimal(acc.gross)
		s.NetPnL = canonicalMarketRegimeOutputDecimal(acc.net)
		s.AverageNetPnL = canonicalMarketRegimeOutputDecimal(new(big.Rat).Quo(acc.net, n))
		s.WinRatePercent = canonicalMarketRegimeOutputDecimal(new(big.Rat).Mul(big.NewRat(int64(s.WinCount), int64(s.SampleCount)), big.NewRat(100, 1)))
		s.AverageRealizedR = canonicalMarketRegimeOutputDecimal(new(big.Rat).Quo(acc.realizedR, n))
		segments = append(segments, s)
	}
	dimensionOrder := map[string]int{"trend": 0, "volatility": 1, "liquidity": 2}
	sort.Slice(segments, func(i, j int) bool {
		if dimensionOrder[segments[i].Dimension] != dimensionOrder[segments[j].Dimension] {
			return dimensionOrder[segments[i].Dimension] < dimensionOrder[segments[j].Dimension]
		}
		return segments[i].Value < segments[j].Value
	})
	return coverage, segments
}

func (r MarketRegimePerformanceReport) Validate() error {
	if r.SchemaVersion != MarketRegimePerformanceReportSchemaVersion ||
		r.RunID == "" || !validMarketRegimeDigest(r.InputFingerprint) ||
		!validMarketRegimeDigest(r.ResultFingerprint) || !validMarketRegimeDigest(r.DatasetFingerprint) ||
		!validMarketRegimeDigest(r.PolicyFingerprint) || r.ProviderID == "" {
		return fmt.Errorf("%w: invalid market-regime report identity", ErrInvalidExperiment)
	}
	if err := r.EvaluationRange.Validate(); err != nil {
		return fmt.Errorf("%w: invalid market-regime report range: %v", ErrInvalidExperiment, err)
	}
	seen := make(map[string]struct{}, len(r.Attributions))
	for _, attribution := range r.Attributions {
		if attribution.TradeID == "" || attribution.InstrumentID == "" || attribution.Timeframe == "" ||
			attribution.EntryAt.IsZero() || attribution.EntryAt.Before(r.EvaluationRange.Start) || !attribution.EntryAt.Before(r.EvaluationRange.End) {
			return fmt.Errorf("%w: invalid market-regime trade attribution identity", ErrInvalidExperiment)
		}
		if _, exists := seen[attribution.TradeID]; exists {
			return fmt.Errorf("%w: duplicate trade attribution", ErrInvalidExperiment)
		}
		seen[attribution.TradeID] = struct{}{}
		if _, ok := new(big.Rat).SetString(attribution.GrossPnL); !ok {
			return fmt.Errorf("%w: invalid attribution gross PnL", ErrInvalidExperiment)
		}
		if _, ok := new(big.Rat).SetString(attribution.NetPnL); !ok {
			return fmt.Errorf("%w: invalid attribution net PnL", ErrInvalidExperiment)
		}
		if _, ok := new(big.Rat).SetString(attribution.InitialRiskAmount); !ok {
			return fmt.Errorf("%w: invalid attribution initial risk", ErrInvalidExperiment)
		}
		switch attribution.Status {
		case MarketRegimeTradeMissing:
			if attribution.ArtifactFingerprint != "" || attribution.ArtifactEvaluatedAt != nil ||
				attribution.ArtifactDatasetFingerprint != "" || attribution.ArtifactBarIntervalSeconds != 0 ||
				attribution.Trend != MarketRegimeUnknown || attribution.Volatility != MarketVolatilityUnknown ||
				attribution.Liquidity != MarketLiquidityUnknown {
				return fmt.Errorf("%w: missing attribution must not claim artifact evidence", ErrInvalidExperiment)
			}
		case MarketRegimeTradeMatched, MarketRegimeTradeInsufficient, MarketRegimeTradeStale:
			if !validMarketRegimeDigest(attribution.ArtifactFingerprint) ||
				!validMarketRegimeDigest(attribution.ArtifactDatasetFingerprint) ||
				attribution.ArtifactEvaluatedAt == nil || attribution.ArtifactEvaluatedAt.After(attribution.EntryAt) ||
				attribution.ArtifactPolicyVersion != MarketRegimePolicyVersion || attribution.ArtifactBarIntervalSeconds <= 0 {
				return fmt.Errorf("%w: invalid regime artifact reference in trade attribution", ErrInvalidExperiment)
			}
			age := attribution.EntryAt.Sub(*attribution.ArtifactEvaluatedAt)
			if attribution.Status == MarketRegimeTradeStale && age <= time.Duration(attribution.ArtifactBarIntervalSeconds)*time.Second {
				return fmt.Errorf("%w: stale attribution is not stale", ErrInvalidExperiment)
			}
			if attribution.Status != MarketRegimeTradeStale && age > time.Duration(attribution.ArtifactBarIntervalSeconds)*time.Second {
				return fmt.Errorf("%w: current attribution references a stale artifact", ErrInvalidExperiment)
			}
			if attribution.Status == MarketRegimeTradeMatched &&
				(attribution.Trend == MarketRegimeUnknown || attribution.Volatility == MarketVolatilityUnknown || attribution.Liquidity == MarketLiquidityUnknown) {
				return fmt.Errorf("%w: matched attribution contains unknown labels", ErrInvalidExperiment)
			}
			if attribution.Status == MarketRegimeTradeInsufficient &&
				(attribution.Trend != MarketRegimeUnknown || attribution.Volatility != MarketVolatilityUnknown || attribution.Liquidity != MarketLiquidityUnknown) {
				return fmt.Errorf("%w: insufficient attribution must contain unknown labels", ErrInvalidExperiment)
			}
		default:
			return fmt.Errorf("%w: unsupported trade attribution status", ErrInvalidExperiment)
		}
	}
	coverage, segments := summarizeMarketRegimeAttributions(r.Attributions)
	if !reflect.DeepEqual(coverage, r.Coverage) || !reflect.DeepEqual(segments, r.Segments) {
		return fmt.Errorf("%w: market-regime report aggregates differ from trade evidence", ErrInvalidExperiment)
	}
	fingerprint, err := r.calculateFingerprint()
	if err != nil {
		return err
	}
	if !validMarketRegimeDigest(r.Fingerprint) || fingerprint != r.Fingerprint {
		return errors.New("market-regime report fingerprint mismatch")
	}
	return nil
}

func (r MarketRegimePerformanceReport) calculateFingerprint() (string, error) {
	copy := r
	copy.Fingerprint = ""
	payload, err := json.Marshal(copy)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}
