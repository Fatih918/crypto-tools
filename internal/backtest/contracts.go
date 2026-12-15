package backtest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

const (
	PatternOutcomePolicyID      = "pattern-outcome-v1"
	PatternOutcomePolicyVersion = 1
)

type StrategyIdentity struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

func (s StrategyIdentity) Validate() error {
	if strings.TrimSpace(s.ID) == "" {
		return errors.New("strategy ID is required")
	}
	if s.Version <= 0 {
		return errors.New("strategy version must be positive")
	}
	return nil
}

type StrategyConfiguration struct {
	Identity         StrategyIdentity `json:"identity"`
	ImplementationID string           `json:"implementation_id,omitempty"`
	Parameters       json.RawMessage  `json:"parameters"`
}

func (s StrategyConfiguration) Validate() error {
	if err := s.Identity.Validate(); err != nil {
		return fmt.Errorf("strategy identity: %w", err)
	}
	if s.ImplementationID != "" && strings.TrimSpace(s.ImplementationID) == "" {
		return errors.New("strategy implementation ID must not be blank")
	}
	if len(s.Parameters) == 0 || !json.Valid(s.Parameters) {
		return errors.New("strategy parameters must be valid JSON")
	}
	trimmed := bytes.TrimSpace(s.Parameters)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("strategy parameters must be a JSON object")
	}
	return nil
}

type DatasetIdentity struct {
	ID          string           `json:"id"`
	Fingerprint string           `json:"fingerprint"`
	ProviderID  string           `json:"provider_id"`
	SourceRange *EvaluationRange `json:"source_range,omitempty"`
}

func (d DatasetIdentity) Validate() error {
	if strings.TrimSpace(d.ID) == "" {
		return errors.New("dataset ID is required")
	}
	if strings.TrimSpace(d.ProviderID) == "" {
		return errors.New("dataset provider ID is required")
	}
	if len(d.Fingerprint) != sha256.Size*2 {
		return errors.New("dataset fingerprint must be a 64-character SHA-256 hex digest")
	}
	if _, err := hex.DecodeString(d.Fingerprint); err != nil {
		return errors.New("dataset fingerprint must be hexadecimal")
	}
	if d.SourceRange != nil {
		if err := d.SourceRange.Validate(); err != nil {
			return fmt.Errorf("dataset source range: %w", err)
		}
	}
	return nil
}

// FingerprintDataset hashes the exact canonical bytes supplied by the caller.
// It intentionally does not normalize or reorder dataset content.
func FingerprintDataset(canonicalBytes []byte) string {
	sum := sha256.Sum256(canonicalBytes)
	return hex.EncodeToString(sum[:])
}

type InstrumentScope struct {
	InstrumentID string `json:"instrument_id"`
	VenueID      string `json:"venue_id"`
	MarketType   string `json:"market_type"`
	Timeframe    string `json:"timeframe"`
}

var timeframePattern = regexp.MustCompile("^[1-9][0-9]*(m|h|d|w)$")

func (s InstrumentScope) Validate() error {
	if strings.TrimSpace(s.InstrumentID) == "" {
		return errors.New("instrument ID is required")
	}
	if strings.TrimSpace(s.VenueID) == "" {
		return errors.New("venue ID is required")
	}
	if strings.TrimSpace(s.MarketType) == "" {
		return errors.New("market type is required")
	}
	if !timeframePattern.MatchString(s.Timeframe) {
		return errors.New("timeframe must use a positive integer followed by m, h, d, or w")
	}
	return nil
}

type EvaluationRange struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

func (r EvaluationRange) Validate() error {
	if err := validateUTCTimestamp(r.Start); err != nil {
		return fmt.Errorf("range start: %w", err)
	}
	if err := validateUTCTimestamp(r.End); err != nil {
		return fmt.Errorf("range end: %w", err)
	}
	if !r.Start.Before(r.End) {
		return errors.New("range start must precede range end")
	}
	return nil
}

type ExecutionAssumptions struct {
	Model           string  `json:"model"`
	FeeRate         float64 `json:"fee_rate"`
	SpreadBPS       float64 `json:"spread_bps"`
	SlippageBPS     float64 `json:"slippage_bps"`
	FundingCostRate float64 `json:"funding_cost_rate"`
	BorrowCostRate  float64 `json:"borrow_cost_rate"`
}

func (a ExecutionAssumptions) Validate() error {
	if strings.TrimSpace(a.Model) == "" {
		return errors.New("execution model is required")
	}
	values := []struct {
		name  string
		value float64
	}{
		{name: "fee rate", value: a.FeeRate},
		{name: "spread bps", value: a.SpreadBPS},
		{name: "slippage bps", value: a.SlippageBPS},
		{name: "funding cost rate", value: a.FundingCostRate},
		{name: "borrow cost rate", value: a.BorrowCostRate},
	}
	for _, item := range values {
		if math.IsNaN(item.value) || math.IsInf(item.value, 0) || item.value < 0 {
			return fmt.Errorf("%s must be finite and non-negative", item.name)
		}
	}
	return nil
}

type BacktestRunRequest struct {
	Strategy       StrategyConfiguration `json:"strategy"`
	Dataset        DatasetIdentity       `json:"dataset"`
	Scope          InstrumentScope       `json:"scope"`
	Range          EvaluationRange       `json:"range"`
	Execution      ExecutionAssumptions  `json:"execution"`
	UniversePolicy string                `json:"universe_policy"`
}

func (r BacktestRunRequest) Validate() error {
	if err := r.Strategy.Validate(); err != nil {
		return fmt.Errorf("strategy: %w", err)
	}
	if err := r.Dataset.Validate(); err != nil {
		return fmt.Errorf("dataset: %w", err)
	}
	if err := r.Scope.Validate(); err != nil {
		return fmt.Errorf("scope: %w", err)
	}
	if err := r.Range.Validate(); err != nil {
		return fmt.Errorf("range: %w", err)
	}
	if err := r.Execution.Validate(); err != nil {
		return fmt.Errorf("execution: %w", err)
	}
	if strings.TrimSpace(r.UniversePolicy) == "" {
		return errors.New("universe policy is required")
	}
	return nil
}

type PatternOutcomeSide string

const (
	OutcomeSideLong  PatternOutcomeSide = "long"
	OutcomeSideShort PatternOutcomeSide = "short"
)

type PatternOutcomeStatus string

const (
	OutcomeSuccess      PatternOutcomeStatus = "success"
	OutcomeFailure      PatternOutcomeStatus = "failure"
	OutcomeExpired      PatternOutcomeStatus = "expired"
	OutcomeInconclusive PatternOutcomeStatus = "inconclusive"
)

type PatternOutcomePolicy struct {
	ID                    string `json:"id"`
	Version               int    `json:"version"`
	StopMethod            string `json:"stop_method"`
	TargetRiskMultiple    int    `json:"target_risk_multiple"`
	EvaluationCandles     int    `json:"evaluation_candles"`
	EntryTiming           string `json:"entry_timing"`
	AmbiguousIntrabarRule string `json:"ambiguous_intrabar_rule"`
}

func DefaultPatternOutcomePolicy() PatternOutcomePolicy {
	return PatternOutcomePolicy{
		ID:                    PatternOutcomePolicyID,
		Version:               PatternOutcomePolicyVersion,
		StopMethod:            "structural",
		TargetRiskMultiple:    2,
		EvaluationCandles:     20,
		EntryTiming:           "next_candle_open_after_confirmation",
		AmbiguousIntrabarRule: "stop_first",
	}
}

func (p PatternOutcomePolicy) Validate() error {
	if strings.TrimSpace(p.ID) == "" {
		return errors.New("outcome policy ID is required")
	}
	if p.Version <= 0 {
		return errors.New("outcome policy version must be positive")
	}
	if p.StopMethod != "structural" {
		return errors.New("unsupported outcome stop method")
	}
	if p.TargetRiskMultiple <= 0 {
		return errors.New("target risk multiple must be positive")
	}
	if p.EvaluationCandles <= 0 {
		return errors.New("evaluation candle horizon must be positive")
	}
	if p.EntryTiming != "next_candle_open_after_confirmation" {
		return errors.New("unsupported outcome entry timing")
	}
	if p.AmbiguousIntrabarRule != "stop_first" {
		return errors.New("unsupported ambiguous intrabar rule")
	}
	if p.ID == PatternOutcomePolicyID {
		if p.Version != PatternOutcomePolicyVersion ||
			p.TargetRiskMultiple != 2 || p.EvaluationCandles != 20 {
			return errors.New("pattern-outcome-v1 parameters are immutable")
		}
	}
	return nil
}

type PatternOutcomeEvaluationRequest struct {
	CandidateID         string               `json:"candidate_id"`
	DefinitionID        string               `json:"definition_id"`
	DefinitionVersion   int                  `json:"definition_version"`
	SignalConfirmedAt   time.Time            `json:"signal_confirmed_at"`
	DatasetFingerprint  string               `json:"dataset_fingerprint"`
	Side                PatternOutcomeSide   `json:"side"`
	StructuralStop      float64              `json:"structural_stop"`
	StopResolverID      string               `json:"stop_resolver_id"`
	StopResolverVersion int                  `json:"stop_resolver_version"`
	Policy              PatternOutcomePolicy `json:"policy"`
}

func (r PatternOutcomeEvaluationRequest) Validate() error {
	if strings.TrimSpace(r.CandidateID) == "" {
		return errors.New("candidate ID is required")
	}
	if strings.TrimSpace(r.DefinitionID) == "" {
		return errors.New("pattern definition ID is required")
	}
	if r.DefinitionVersion <= 0 {
		return errors.New("pattern definition version must be positive")
	}
	if err := validateUTCTimestamp(r.SignalConfirmedAt); err != nil {
		return fmt.Errorf("signal confirmation time: %w", err)
	}
	if len(r.DatasetFingerprint) != sha256.Size*2 {
		return errors.New("dataset fingerprint must be a 64-character SHA-256 hex digest")
	}
	if _, err := hex.DecodeString(r.DatasetFingerprint); err != nil {
		return errors.New("dataset fingerprint must be hexadecimal")
	}
	if r.Side != OutcomeSideLong && r.Side != OutcomeSideShort {
		return errors.New("outcome side must be long or short")
	}
	if math.IsNaN(r.StructuralStop) || math.IsInf(r.StructuralStop, 0) || r.StructuralStop <= 0 {
		return errors.New("structural stop must be finite and positive")
	}
	if strings.TrimSpace(r.StopResolverID) == "" {
		return errors.New("stop resolver ID is required")
	}
	if r.StopResolverVersion <= 0 {
		return errors.New("stop resolver version must be positive")
	}
	if err := r.Policy.Validate(); err != nil {
		return fmt.Errorf("outcome policy: %w", err)
	}
	return nil
}

type PatternOutcomeResult struct {
	CandidateID         string               `json:"candidate_id"`
	DefinitionID        string               `json:"definition_id"`
	DefinitionVersion   int                  `json:"definition_version"`
	SignalConfirmedAt   time.Time            `json:"signal_confirmed_at"`
	DatasetFingerprint  string               `json:"dataset_fingerprint"`
	StopResolverID      string               `json:"stop_resolver_id"`
	StopResolverVersion int                  `json:"stop_resolver_version"`
	Policy              PatternOutcomePolicy `json:"policy"`
	Side                PatternOutcomeSide   `json:"side"`
	EntryTime           time.Time            `json:"entry_time"`
	EntryPrice          float64              `json:"entry_price"`
	StopPrice           float64              `json:"stop_price"`
	TargetPrice         float64              `json:"target_price"`
	Status              PatternOutcomeStatus `json:"status"`
	CandlesExamined     int                  `json:"candles_examined"`
	ResolvedAt          *time.Time           `json:"resolved_at,omitempty"`
	Reason              string               `json:"reason"`
}

func validateUTCTimestamp(value time.Time) error {
	if value.IsZero() {
		return errors.New("timestamp is required")
	}
	_, offset := value.Zone()
	if offset != 0 {
		return errors.New("timestamp must be UTC")
	}
	return nil
}
