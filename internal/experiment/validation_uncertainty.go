package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const (
	ValidationUncertaintySchemaVersion = 1
	ValidationUncertaintyMethod        = "moving-block-bootstrap-realized-r-v1"
	MaxUncertaintyTrades               = 5000
	MaxUncertaintyResamples            = 10000
)

type ValidationUncertaintyPolicy struct {
	ConfidenceLevel string `json:"confidence_level"`
	BlockLength     int    `json:"block_length"`
	Resamples       int    `json:"resamples"`
	Seed            uint64 `json:"seed"`
}

type ValidationUncertaintyArtifact struct {
	SchemaVersion      int      `json:"schema_version"`
	RunID              string   `json:"run_id"`
	ResultFingerprint  string   `json:"result_fingerprint"`
	DatasetFingerprint string   `json:"dataset_fingerprint"`
	Method             string   `json:"method"`
	Assumptions        []string `json:"assumptions"`
	TradeCount         int      `json:"trade_count"`
	BlockLength        int      `json:"block_length"`
	Resamples          int      `json:"resamples"`
	Seed               uint64   `json:"seed"`
	ConfidenceLevel    string   `json:"confidence_level"`
	EstimateMeanR      string   `json:"estimate_mean_r"`
	LowerBound         string   `json:"lower_bound"`
	UpperBound         string   `json:"upper_bound"`
	SourceFingerprint  string   `json:"source_fingerprint"`
	Fingerprint        string   `json:"fingerprint"`
}

// BuildValidationUncertaintyArtifact computes a deterministic moving-block
// bootstrap interval over trade-level realized R. Trades must come from an
// integrity-verified result repository; this pure function cannot establish
// persistence provenance itself.
func BuildValidationUncertaintyArtifact(runID, resultFingerprint, datasetFingerprint string, trades []backtest.TradeRecord, policy ValidationUncertaintyPolicy) (ValidationUncertaintyArtifact, error) {
	if runID == "" || !isValidationSHA256(resultFingerprint) || !isValidationSHA256(datasetFingerprint) {
		return ValidationUncertaintyArtifact{}, fmt.Errorf("%w: uncertainty source identity is incomplete", ErrInvalidExperiment)
	}
	if policy.ConfidenceLevel != "0.90" && policy.ConfidenceLevel != "0.95" && policy.ConfidenceLevel != "0.99" {
		return ValidationUncertaintyArtifact{}, fmt.Errorf("%w: confidence level must be 0.90, 0.95, or 0.99", ErrInvalidExperiment)
	}
	if len(trades) < 30 || len(trades) > MaxUncertaintyTrades {
		return ValidationUncertaintyArtifact{}, fmt.Errorf("%w: trade count must be between 30 and %d", ErrInvalidExperiment, MaxUncertaintyTrades)
	}
	if policy.BlockLength < 2 || policy.BlockLength > len(trades)/2 {
		return ValidationUncertaintyArtifact{}, fmt.Errorf("%w: block length must be between 2 and half the sample count", ErrInvalidExperiment)
	}
	if policy.Resamples < 500 || policy.Resamples > MaxUncertaintyResamples || policy.Seed == 0 {
		return ValidationUncertaintyArtifact{}, fmt.Errorf("%w: resamples must be 500..%d and seed must be non-zero", ErrInvalidExperiment, MaxUncertaintyResamples)
	}

	ordered := append([]backtest.TradeRecord(nil), trades...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].EntryAt.Equal(ordered[j].EntryAt) {
			return ordered[i].TradeID < ordered[j].TradeID
		}
		return ordered[i].EntryAt.Before(ordered[j].EntryAt)
	})
	values := make([]*big.Rat, len(ordered))
	for i, trade := range ordered {
		if err := trade.Validate(); err != nil {
			return ValidationUncertaintyArtifact{}, fmt.Errorf("%w: trade %d: %v", ErrInvalidExperiment, i, err)
		}
		if trade.RunID != runID {
			return ValidationUncertaintyArtifact{}, fmt.Errorf("%w: trade %d belongs to another run", ErrInvalidExperiment, i)
		}
		net, ok := new(big.Rat).SetString(trade.NetPnL)
		if !ok {
			return ValidationUncertaintyArtifact{}, fmt.Errorf("%w: invalid net PnL", ErrInvalidExperiment)
		}
		risk, ok := new(big.Rat).SetString(trade.InitialRiskAmount)
		if !ok || risk.Sign() <= 0 {
			return ValidationUncertaintyArtifact{}, fmt.Errorf("%w: invalid initial risk", ErrInvalidExperiment)
		}
		values[i] = new(big.Rat).Quo(net, risk)
	}

	sourcePayload := struct {
		RunID              string                 `json:"run_id"`
		ResultFingerprint  string                 `json:"result_fingerprint"`
		DatasetFingerprint string                 `json:"dataset_fingerprint"`
		Trades             []backtest.TradeRecord `json:"trades"`
	}{runID, resultFingerprint, datasetFingerprint, ordered}
	sourceBytes, err := json.Marshal(sourcePayload)
	if err != nil {
		return ValidationUncertaintyArtifact{}, err
	}
	sourceSum := sha256.Sum256(sourceBytes)
	sourceFingerprint := hex.EncodeToString(sourceSum[:])

	total := new(big.Rat)
	for _, value := range values {
		total.Add(total, value)
	}
	estimate := new(big.Rat).Quo(total, big.NewRat(int64(len(values)), 1))

	rng := uncertaintyPRNG{state: policy.Seed}
	bootstrap := make([]*big.Rat, policy.Resamples)
	for sample := 0; sample < policy.Resamples; sample++ {
		sum := new(big.Rat)
		count := 0
		for count < len(values) {
			maxStart := len(values) - policy.BlockLength
			start := int(rng.next() % uint64(maxStart+1))
			for offset := 0; offset < policy.BlockLength && count < len(values); offset++ {
				sum.Add(sum, values[start+offset])
				count++
			}
		}
		bootstrap[sample] = new(big.Rat).Quo(sum, big.NewRat(int64(len(values)), 1))
	}
	sort.Slice(bootstrap, func(i, j int) bool { return bootstrap[i].Cmp(bootstrap[j]) < 0 })
	tailPermille := map[string]int{"0.90": 50, "0.95": 25, "0.99": 5}[policy.ConfidenceLevel]
	lowerIndex := (tailPermille * policy.Resamples) / 1000
	upperIndex := ((1000-tailPermille)*policy.Resamples+999)/1000 - 1
	if upperIndex >= len(bootstrap) {
		upperIndex = len(bootstrap) - 1
	}

	artifact := ValidationUncertaintyArtifact{
		SchemaVersion: ValidationUncertaintySchemaVersion, RunID: runID,
		ResultFingerprint: resultFingerprint, DatasetFingerprint: datasetFingerprint,
		Method: ValidationUncertaintyMethod,
		Assumptions: []string{
			"trade-level realized R is net PnL divided by initial risk",
			"moving blocks preserve local serial dependence in entry-time ordered trades",
			"block length is fixed by policy and is not estimated from the sample",
			"the sample is bounded to one immutable final-test run; inference does not establish future profitability",
			"cross-instrument dependence is not explicitly modeled by this single ordered block series",
		},
		TradeCount: len(ordered), BlockLength: policy.BlockLength, Resamples: policy.Resamples,
		Seed: policy.Seed, ConfidenceLevel: policy.ConfidenceLevel,
		EstimateMeanR:     canonicalSensitivityDecimal(estimate),
		LowerBound:        canonicalSensitivityDecimal(bootstrap[lowerIndex]),
		UpperBound:        canonicalSensitivityDecimal(bootstrap[upperIndex]),
		SourceFingerprint: sourceFingerprint,
	}
	fingerprintPayload := artifact
	fingerprintPayload.Fingerprint = ""
	fingerprintBytes, err := json.Marshal(fingerprintPayload)
	if err != nil {
		return ValidationUncertaintyArtifact{}, err
	}
	fingerprintSum := sha256.Sum256(fingerprintBytes)
	artifact.Fingerprint = hex.EncodeToString(fingerprintSum[:])
	return artifact, nil
}

type uncertaintyPRNG struct{ state uint64 }

func (r *uncertaintyPRNG) next() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}
