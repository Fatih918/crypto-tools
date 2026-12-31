package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"time"
)

const MarketRegimePolicyVersion = 1

type MarketRegimeLabel string
type MarketVolatilityBand string
type MarketLiquidityBand string
type MarketRegimeEvidenceStatus string

const (
	MarketRegimeUp       MarketRegimeLabel = "up"
	MarketRegimeDown     MarketRegimeLabel = "down"
	MarketRegimeSideways MarketRegimeLabel = "sideways"
	MarketRegimeUnknown  MarketRegimeLabel = "unknown"

	MarketVolatilityLow     MarketVolatilityBand = "low"
	MarketVolatilityNormal  MarketVolatilityBand = "normal"
	MarketVolatilityHigh    MarketVolatilityBand = "high"
	MarketVolatilityUnknown MarketVolatilityBand = "unknown"

	MarketLiquidityLow     MarketLiquidityBand = "low"
	MarketLiquidityNormal  MarketLiquidityBand = "normal"
	MarketLiquidityHigh    MarketLiquidityBand = "high"
	MarketLiquidityUnknown MarketLiquidityBand = "unknown"

	MarketRegimeSufficient   MarketRegimeEvidenceStatus = "sufficient"
	MarketRegimeInsufficient MarketRegimeEvidenceStatus = "insufficient_evidence"
)

// MarketRegimePolicy makes every classification threshold explicit and
// versioned. Decimal values are canonical base-10 strings; no float rounding
// is introduced into regime boundaries.
type MarketRegimePolicy struct {
	Version                   int    `json:"version"`
	LookbackBars              int    `json:"lookback_bars"`
	MinimumBars               int    `json:"minimum_bars"`
	BarIntervalSeconds        int64  `json:"bar_interval_seconds"`
	TrendThresholdPercent     string `json:"trend_threshold_percent"`
	LowVolatilityMaximumPct   string `json:"low_volatility_maximum_percent"`
	HighVolatilityMinimumPct  string `json:"high_volatility_minimum_percent"`
	LowLiquidityMaximumQuote  string `json:"low_liquidity_maximum_quote_volume"`
	HighLiquidityMinimumQuote string `json:"high_liquidity_minimum_quote_volume"`
}

func (p MarketRegimePolicy) Validate() error {
	if p.Version != MarketRegimePolicyVersion || p.LookbackBars < 2 || p.LookbackBars > 500 ||
		p.MinimumBars < 2 || p.MinimumBars > p.LookbackBars ||
		p.BarIntervalSeconds <= 0 || p.BarIntervalSeconds > 31_536_000 {
		return fmt.Errorf("%w: invalid market-regime policy bounds", ErrInvalidExperiment)
	}
	positive := func(name, raw string) (*big.Rat, error) {
		v, ok := new(big.Rat).SetString(raw)
		if !ok || v.Sign() <= 0 || canonicalSensitivityDecimal(v) != raw {
			return nil, fmt.Errorf("%w: %s must be a canonical positive decimal", ErrInvalidExperiment, name)
		}
		return v, nil
	}
	trend, err := positive("trend threshold", p.TrendThresholdPercent)
	if err != nil {
		return err
	}
	lowVol, err := positive("low-volatility threshold", p.LowVolatilityMaximumPct)
	if err != nil {
		return err
	}
	highVol, err := positive("high-volatility threshold", p.HighVolatilityMinimumPct)
	if err != nil {
		return err
	}
	lowLiq, err := positive("low-liquidity threshold", p.LowLiquidityMaximumQuote)
	if err != nil {
		return err
	}
	highLiq, err := positive("high-liquidity threshold", p.HighLiquidityMinimumQuote)
	if err != nil {
		return err
	}
	if lowVol.Cmp(highVol) >= 0 || lowLiq.Cmp(highLiq) >= 0 || trend.Cmp(big.NewRat(100, 1)) > 0 {
		return fmt.Errorf("%w: regime threshold ranges overlap or are invalid", ErrInvalidExperiment)
	}
	return nil
}

// MarketRegimeObservation represents one completed candle. All prices and
// quote volume are exact decimal strings, not binary floating-point values.
type MarketRegimeObservation struct {
	ClosedAt    time.Time `json:"closed_at"`
	High        string    `json:"high"`
	Low         string    `json:"low"`
	Close       string    `json:"close"`
	QuoteVolume string    `json:"quote_volume"`
}

type MarketRegimeClassification struct {
	SchemaVersion       int                        `json:"schema_version"`
	Policy              MarketRegimePolicy         `json:"policy"`
	DatasetFingerprint  string                     `json:"dataset_fingerprint"`
	EvaluatedAt         time.Time                  `json:"evaluated_at"`
	WindowStart         time.Time                  `json:"window_start"`
	WindowEnd           time.Time                  `json:"window_end"`
	SampleCount         int                        `json:"sample_count"`
	Status              MarketRegimeEvidenceStatus `json:"status"`
	Trend               MarketRegimeLabel          `json:"trend"`
	Volatility          MarketVolatilityBand       `json:"volatility"`
	Liquidity           MarketLiquidityBand        `json:"liquidity"`
	TrendReturnPercent  string                     `json:"trend_return_percent,omitempty"`
	AverageRangePercent string                     `json:"average_range_percent,omitempty"`
	AverageQuoteVolume  string                     `json:"average_quote_volume,omitempty"`
	Fingerprint         string                     `json:"fingerprint"`
}

// canonicalMarketRegimeOutputDecimal serializes derived rational metrics with
// deterministic 18-place decimal rounding. All classification comparisons
// remain exact rational operations; rounding is only for persisted display values.
func canonicalMarketRegimeOutputDecimal(value *big.Rat) string {
	formatted := value.FloatString(18)
	if strings.Contains(formatted, ".") {
		formatted = strings.TrimRight(strings.TrimRight(formatted, "0"), ".")
	}
	if formatted == "-0" || formatted == "" {
		return "0"
	}
	return formatted
}

// BuildMarketRegime classifies a trailing window ending no later than
// evaluatedAt. Future observations are rejected, and insufficient windows
// return explicit unknown labels instead of inferred market conditions.
func BuildMarketRegime(datasetFingerprint string, evaluatedAt time.Time, observations []MarketRegimeObservation, policy MarketRegimePolicy) (MarketRegimeClassification, error) {
	if err := policy.Validate(); err != nil {
		return MarketRegimeClassification{}, err
	}
	if len(datasetFingerprint) != 64 {
		return MarketRegimeClassification{}, fmt.Errorf("%w: dataset fingerprint must be SHA-256", ErrInvalidExperiment)
	}
	if _, err := hex.DecodeString(datasetFingerprint); err != nil {
		return MarketRegimeClassification{}, fmt.Errorf("%w: dataset fingerprint must be hexadecimal", ErrInvalidExperiment)
	}
	_, evaluationOffset := evaluatedAt.Zone()
	if evaluatedAt.IsZero() || evaluationOffset != 0 {
		return MarketRegimeClassification{}, fmt.Errorf("%w: evaluation timestamp must be UTC", ErrInvalidExperiment)
	}
	if len(observations) == 0 || len(observations) > policy.LookbackBars {
		return MarketRegimeClassification{}, fmt.Errorf("%w: observation count must be within the policy lookback", ErrInvalidExperiment)
	}
	window := append([]MarketRegimeObservation(nil), observations...)
	for i, o := range window {
		_, observationOffset := o.ClosedAt.Zone()
		if o.ClosedAt.IsZero() || observationOffset != 0 || o.ClosedAt.After(evaluatedAt) {
			return MarketRegimeClassification{}, fmt.Errorf("%w: observation %d is invalid or occurs after evaluation time", ErrInvalidExperiment, i)
		}
		if i > 0 && o.ClosedAt.Sub(window[i-1].ClosedAt) != time.Duration(policy.BarIntervalSeconds)*time.Second {
			return MarketRegimeClassification{}, fmt.Errorf("%w: observations must be strictly contiguous at the declared bar interval", ErrInvalidExperiment)
		}
		high, okH := new(big.Rat).SetString(o.High)
		low, okL := new(big.Rat).SetString(o.Low)
		closeValue, okC := new(big.Rat).SetString(o.Close)
		volume, okV := new(big.Rat).SetString(o.QuoteVolume)
		if !okH || !okL || !okC || !okV || high.Sign() <= 0 || low.Sign() <= 0 ||
			closeValue.Sign() <= 0 || volume.Sign() < 0 ||
			canonicalSensitivityDecimal(high) != o.High || canonicalSensitivityDecimal(low) != o.Low ||
			canonicalSensitivityDecimal(closeValue) != o.Close || canonicalSensitivityDecimal(volume) != o.QuoteVolume ||
			high.Cmp(low) < 0 || high.Cmp(closeValue) < 0 || low.Cmp(closeValue) > 0 {
			return MarketRegimeClassification{}, fmt.Errorf("%w: observation %d has invalid OHLC/quote-volume decimals", ErrInvalidExperiment, i)
		}
	}
	result := MarketRegimeClassification{
		SchemaVersion: MarketRegimePolicyVersion, Policy: policy, DatasetFingerprint: strings.ToLower(datasetFingerprint),
		EvaluatedAt: evaluatedAt, WindowStart: window[0].ClosedAt, WindowEnd: window[len(window)-1].ClosedAt,
		SampleCount: len(window), Status: MarketRegimeInsufficient,
		Trend: MarketRegimeUnknown, Volatility: MarketVolatilityUnknown, Liquidity: MarketLiquidityUnknown,
	}
	if len(window) >= policy.MinimumBars {
		first, _ := new(big.Rat).SetString(window[0].Close)
		last, _ := new(big.Rat).SetString(window[len(window)-1].Close)
		trendReturn := new(big.Rat).Mul(new(big.Rat).Quo(new(big.Rat).Sub(last, first), first), big.NewRat(100, 1))
		result.TrendReturnPercent = canonicalMarketRegimeOutputDecimal(trendReturn)
		threshold, _ := new(big.Rat).SetString(policy.TrendThresholdPercent)
		switch {
		case trendReturn.Cmp(threshold) > 0:
			result.Trend = MarketRegimeUp
		case trendReturn.Cmp(new(big.Rat).Neg(threshold)) < 0:
			result.Trend = MarketRegimeDown
		default:
			result.Trend = MarketRegimeSideways
		}
		rangeTotal := new(big.Rat)
		volumeTotal := new(big.Rat)
		for _, o := range window {
			high, _ := new(big.Rat).SetString(o.High)
			low, _ := new(big.Rat).SetString(o.Low)
			closeValue, _ := new(big.Rat).SetString(o.Close)
			volume, _ := new(big.Rat).SetString(o.QuoteVolume)
			rangePct := new(big.Rat).Mul(new(big.Rat).Quo(new(big.Rat).Sub(high, low), closeValue), big.NewRat(100, 1))
			rangeTotal.Add(rangeTotal, rangePct)
			volumeTotal.Add(volumeTotal, volume)
		}
		count := big.NewRat(int64(len(window)), 1)
		averageRange := new(big.Rat).Quo(rangeTotal, count)
		averageVolume := new(big.Rat).Quo(volumeTotal, count)
		result.AverageRangePercent = canonicalMarketRegimeOutputDecimal(averageRange)
		result.AverageQuoteVolume = canonicalMarketRegimeOutputDecimal(averageVolume)
		lowVol, _ := new(big.Rat).SetString(policy.LowVolatilityMaximumPct)
		highVol, _ := new(big.Rat).SetString(policy.HighVolatilityMinimumPct)
		switch {
		case averageRange.Cmp(lowVol) <= 0:
			result.Volatility = MarketVolatilityLow
		case averageRange.Cmp(highVol) >= 0:
			result.Volatility = MarketVolatilityHigh
		default:
			result.Volatility = MarketVolatilityNormal
		}
		lowLiq, _ := new(big.Rat).SetString(policy.LowLiquidityMaximumQuote)
		highLiq, _ := new(big.Rat).SetString(policy.HighLiquidityMinimumQuote)
		switch {
		case averageVolume.Cmp(lowLiq) <= 0:
			result.Liquidity = MarketLiquidityLow
		case averageVolume.Cmp(highLiq) >= 0:
			result.Liquidity = MarketLiquidityHigh
		default:
			result.Liquidity = MarketLiquidityNormal
		}
		result.Status = MarketRegimeSufficient
	}
	payload, err := json.Marshal(result)
	if err != nil {
		return MarketRegimeClassification{}, fmt.Errorf("%w: encode regime classification: %v", ErrInvalidExperiment, err)
	}
	sum := sha256.Sum256(payload)
	result.Fingerprint = hex.EncodeToString(sum[:])
	return result, nil
}
