package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const MarketRegimeArtifactSchemaVersion = 1

type MarketRegimeArtifact struct {
	SchemaVersion      int                        `json:"schema_version"`
	ProviderID         string                     `json:"provider_id"`
	InstrumentID       string                     `json:"instrument_id"`
	Timeframe          string                     `json:"timeframe"`
	DatasetFingerprint string                     `json:"dataset_fingerprint"`
	PolicyFingerprint  string                     `json:"policy_fingerprint"`
	EvaluatedAt        time.Time                  `json:"evaluated_at"`
	Classification     MarketRegimeClassification `json:"classification"`
	Fingerprint        string                     `json:"fingerprint"`
}

func BuildMarketRegimeArtifact(providerID, instrumentID, timeframe string, classification MarketRegimeClassification) (MarketRegimeArtifact, error) {
	if strings.TrimSpace(providerID) != providerID || providerID == "" ||
		strings.TrimSpace(instrumentID) != instrumentID || instrumentID == "" ||
		strings.TrimSpace(timeframe) != timeframe || timeframe == "" {
		return MarketRegimeArtifact{}, fmt.Errorf("%w: provider, instrument, and timeframe are required", ErrInvalidExperiment)
	}
	if err := classification.Validate(); err != nil {
		return MarketRegimeArtifact{}, err
	}
	policyPayload, err := json.Marshal(classification.Policy)
	if err != nil {
		return MarketRegimeArtifact{}, err
	}
	policyDigest := sha256.Sum256(policyPayload)
	artifact := MarketRegimeArtifact{
		SchemaVersion: MarketRegimeArtifactSchemaVersion,
		ProviderID:    providerID, InstrumentID: instrumentID, Timeframe: timeframe,
		DatasetFingerprint: classification.DatasetFingerprint,
		PolicyFingerprint:  hex.EncodeToString(policyDigest[:]),
		EvaluatedAt:        classification.EvaluatedAt, Classification: classification,
	}
	if err := artifact.seal(); err != nil {
		return MarketRegimeArtifact{}, err
	}
	return artifact, nil
}

func (c MarketRegimeClassification) Validate() error {
	if c.SchemaVersion != MarketRegimePolicyVersion || c.Policy.Validate() != nil ||
		!validMarketRegimeDigest(c.DatasetFingerprint) || c.EvaluatedAt.IsZero() ||
		c.WindowStart.IsZero() || c.WindowEnd.IsZero() || c.SampleCount < 1 ||
		c.SampleCount > c.Policy.LookbackBars || c.WindowEnd.Before(c.WindowStart) {
		return fmt.Errorf("%w: invalid market-regime classification identity", ErrInvalidExperiment)
	}
	_, evalOffset := c.EvaluatedAt.Zone()
	_, startOffset := c.WindowStart.Zone()
	_, endOffset := c.WindowEnd.Zone()
	if evalOffset != 0 || startOffset != 0 || endOffset != 0 || c.WindowEnd.After(c.EvaluatedAt) {
		return fmt.Errorf("%w: classification timestamps must be UTC and not exceed evaluation time", ErrInvalidExperiment)
	}
	if c.Status == MarketRegimeSufficient {
		if c.SampleCount < c.Policy.MinimumBars || c.Trend == MarketRegimeUnknown ||
			c.Volatility == MarketVolatilityUnknown || c.Liquidity == MarketLiquidityUnknown ||
			c.TrendReturnPercent == "" || c.AverageRangePercent == "" || c.AverageQuoteVolume == "" {
			return fmt.Errorf("%w: sufficient classification is missing derived metrics: status=%q trend=%q volatility=%q liquidity=%q trend_return=%q average_range=%q average_quote_volume=%q sample_count=%d minimum_bars=%d", ErrInvalidExperiment, c.Status, c.Trend, c.Volatility, c.Liquidity, c.TrendReturnPercent, c.AverageRangePercent, c.AverageQuoteVolume, c.SampleCount, c.Policy.MinimumBars)
		}
	} else if c.Status == MarketRegimeInsufficient {
		if c.Trend != MarketRegimeUnknown || c.Volatility != MarketVolatilityUnknown ||
			c.Liquidity != MarketLiquidityUnknown || c.TrendReturnPercent != "" ||
			c.AverageRangePercent != "" || c.AverageQuoteVolume != "" {
			return fmt.Errorf("%w: insufficient classification must not contain derived metrics", ErrInvalidExperiment)
		}
	} else {
		return fmt.Errorf("%w: unknown market-regime evidence status", ErrInvalidExperiment)
	}
	expected := c
	expected.Fingerprint = ""
	payload, err := json.Marshal(expected)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(payload)
	if c.Fingerprint != hex.EncodeToString(sum[:]) {
		return fmt.Errorf("%w: market-regime classification fingerprint mismatch", ErrInvalidExperiment)
	}
	return nil
}

func (a *MarketRegimeArtifact) seal() error {
	a.Fingerprint = ""
	payload, err := json.Marshal(a)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(payload)
	a.Fingerprint = hex.EncodeToString(sum[:])
	return nil
}

func (a MarketRegimeArtifact) Validate() error {
	if a.SchemaVersion != MarketRegimeArtifactSchemaVersion ||
		strings.TrimSpace(a.ProviderID) != a.ProviderID || a.ProviderID == "" ||
		strings.TrimSpace(a.InstrumentID) != a.InstrumentID || a.InstrumentID == "" ||
		strings.TrimSpace(a.Timeframe) != a.Timeframe || a.Timeframe == "" ||
		!validMarketRegimeDigest(a.DatasetFingerprint) ||
		!validMarketRegimeDigest(a.PolicyFingerprint) || a.EvaluatedAt.IsZero() {
		return fmt.Errorf("%w: invalid market-regime artifact identity", ErrInvalidExperiment)
	}
	if err := a.Classification.Validate(); err != nil {
		return err
	}
	if a.DatasetFingerprint != a.Classification.DatasetFingerprint ||
		!a.EvaluatedAt.Equal(a.Classification.EvaluatedAt) {
		return fmt.Errorf("%w: artifact identity differs from classification", ErrInvalidExperiment)
	}
	policyPayload, err := json.Marshal(a.Classification.Policy)
	if err != nil {
		return err
	}
	policyDigest := sha256.Sum256(policyPayload)
	if a.PolicyFingerprint != hex.EncodeToString(policyDigest[:]) {
		return fmt.Errorf("%w: regime policy fingerprint mismatch", ErrInvalidExperiment)
	}
	expected := a
	expected.Fingerprint = ""
	payload, err := json.Marshal(expected)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(payload)
	if a.Fingerprint != hex.EncodeToString(sum[:]) {
		return fmt.Errorf("%w: market-regime artifact fingerprint mismatch", ErrInvalidExperiment)
	}
	return nil
}

func validMarketRegimeDigest(value string) bool {
	if len(value) != sha256.Size*2 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
