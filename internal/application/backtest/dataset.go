package backtest

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
)

// Dataset canonicalization is intentionally versioned because persisted run manifests
// depend on the exact byte representation used for their dataset fingerprint.
const (
	DatasetCanonicalizationVersion = "market-candle-dataset-v1"
	// DefaultBacktestDatasetCandles is the initial local-worker budget; hardware
	// benchmarks must validate or revise this value before publishing minimum specs.
	DefaultBacktestDatasetCandles = 50000
	// MaxBacktestDatasetCandles is the absolute safety ceiling. Raising the
	// default requires an explicit worker configuration override.
	MaxBacktestDatasetCandles = 500000
)

var ErrInvalidDataset = errors.New("invalid backtest dataset")

type DatasetSnapshot struct {
	Fingerprint      string
	Observations     []marketdata.Candle
	PortfolioCandles []domain.PortfolioCandle
}

type canonicalDataset struct {
	Version      string                   `json:"version"`
	Provider     string                   `json:"provider_id"`
	Range        domain.EvaluationRange   `json:"range"`
	Scopes       []domain.InstrumentScope `json:"scopes"`
	Observations []canonicalCandle        `json:"observations"`
}

type canonicalCandle struct {
	InstrumentID      string    `json:"instrument_id"`
	Timeframe         string    `json:"timeframe"`
	OpenTime          time.Time `json:"open_time"`
	CloseTime         time.Time `json:"close_time"`
	IntervalSeconds   int64     `json:"interval_seconds"`
	Open              string    `json:"open"`
	High              string    `json:"high"`
	Low               string    `json:"low"`
	Close             string    `json:"close"`
	Volume            string    `json:"volume"`
	QuoteVolume       *string   `json:"quote_volume,omitempty"`
	TradeCount        *int64    `json:"trade_count,omitempty"`
	IsFinal           bool      `json:"is_final"`
	QualityStatus     string    `json:"quality_status"`
	SourcePayloadHash string    `json:"source_payload_hash,omitempty"`
}

// BuildDatasetSnapshot validates a complete, finalized candle set for the
// manifest's exact half-open range and computes its versioned canonical digest.
// Input order does not affect the fingerprint; missing bars and duplicate
// observations are rejected rather than silently skipped or filled.
func BuildDatasetSnapshot(
	providerID string,
	scopes []domain.InstrumentScope,
	evaluationRange domain.EvaluationRange,
	observations []marketdata.Candle,
) (DatasetSnapshot, error) {
	return BuildDatasetSnapshotWithLimit(
		providerID, scopes, evaluationRange, observations, DefaultBacktestDatasetCandles,
	)
}

// BuildDatasetSnapshotWithLimit validates and fingerprints a dataset under an
// explicit candle-count budget. The configured limit can be lowered for small
// devices but cannot exceed the package's absolute safety ceiling.
func BuildDatasetSnapshotWithLimit(
	providerID string,
	scopes []domain.InstrumentScope,
	evaluationRange domain.EvaluationRange,
	observations []marketdata.Candle,
	maxCandles int,
) (DatasetSnapshot, error) {
	if maxCandles < 1 || maxCandles > MaxBacktestDatasetCandles {
		return DatasetSnapshot{}, fmt.Errorf("%w: max candle limit must be between 1 and %d", ErrInvalidDataset, MaxBacktestDatasetCandles)
	}
	if strings.TrimSpace(providerID) == "" {
		return DatasetSnapshot{}, fmt.Errorf("%w: provider ID is required", ErrInvalidDataset)
	}
	if err := evaluationRange.Validate(); err != nil {
		return DatasetSnapshot{}, fmt.Errorf("%w: %v", ErrInvalidDataset, err)
	}
	if len(scopes) == 0 {
		return DatasetSnapshot{}, fmt.Errorf("%w: at least one scope is required", ErrInvalidDataset)
	}
	if len(observations) == 0 {
		return DatasetSnapshot{}, fmt.Errorf("%w: no candle observations supplied", ErrInvalidDataset)
	}
	if len(observations) > maxCandles {
		return DatasetSnapshot{}, fmt.Errorf("%w: candle count %d exceeds configured limit %d", ErrInvalidDataset, len(observations), maxCandles)
	}

	canonicalScopes := append([]domain.InstrumentScope(nil), scopes...)
	sort.Slice(canonicalScopes, func(i, j int) bool {
		left, right := canonicalScopes[i], canonicalScopes[j]
		if left.InstrumentID != right.InstrumentID {
			return left.InstrumentID < right.InstrumentID
		}
		if left.VenueID != right.VenueID {
			return left.VenueID < right.VenueID
		}
		if left.MarketType != right.MarketType {
			return left.MarketType < right.MarketType
		}
		return left.Timeframe < right.Timeframe
	})

	scopeByKey := make(map[string]domain.InstrumentScope, len(canonicalScopes))
	expectedByKey := make(map[string]int64, len(canonicalScopes))
	for i, scope := range canonicalScopes {
		if err := scope.Validate(); err != nil {
			return DatasetSnapshot{}, fmt.Errorf("%w: scope %d: %v", ErrInvalidDataset, i, err)
		}
		key := datasetSeriesKey(scope.InstrumentID, scope.Timeframe)
		if _, exists := scopeByKey[key]; exists {
			return DatasetSnapshot{}, fmt.Errorf("%w: duplicate instrument/timeframe scope", ErrInvalidDataset)
		}
		interval, err := timeframeDuration(scope.Timeframe)
		if err != nil {
			return DatasetSnapshot{}, fmt.Errorf("%w: scope %d: %v", ErrInvalidDataset, i, err)
		}
		seconds := int64(interval / time.Second)
		if !isTimeframeAligned(evaluationRange.Start, scope.Timeframe, seconds) ||
			!isTimeframeAligned(evaluationRange.End, scope.Timeframe, seconds) {
			return DatasetSnapshot{}, fmt.Errorf("%w: range boundaries must align to timeframe %s", ErrInvalidDataset, scope.Timeframe)
		}
		span := evaluationRange.End.Sub(evaluationRange.Start)
		if span%interval != 0 {
			return DatasetSnapshot{}, fmt.Errorf("%w: evaluation range is not an integer number of %s candles", ErrInvalidDataset, scope.Timeframe)
		}
		scopeByKey[key] = scope
		expectedByKey[key] = int64(span / interval)
	}

	candles := append([]marketdata.Candle(nil), observations...)
	sort.Slice(candles, func(i, j int) bool {
		left, right := candles[i], candles[j]
		leftKey, rightKey := datasetSeriesKey(left.InstrumentID, left.Timeframe), datasetSeriesKey(right.InstrumentID, right.Timeframe)
		if leftKey != rightKey {
			return leftKey < rightKey
		}
		return left.OpenTime.Before(right.OpenTime)
	})

	counts := make(map[string]int64, len(scopeByKey))
	lastOpen := make(map[string]time.Time, len(scopeByKey))
	canonicalCandles := make([]canonicalCandle, 0, len(candles))
	portfolioCandles := make([]domain.PortfolioCandle, 0, len(candles))
	for i, candle := range candles {
		if err := marketdata.ValidateCandle(candle); err != nil {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d: %v", ErrInvalidDataset, i, err)
		}
		if candle.ProviderID != providerID {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d belongs to provider %q, expected %q", ErrInvalidDataset, i, candle.ProviderID, providerID)
		}
		key := datasetSeriesKey(candle.InstrumentID, candle.Timeframe)
		if _, exists := scopeByKey[key]; !exists {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d is outside declared scopes", ErrInvalidDataset, i)
		}
		if !candle.IsFinal || candle.QualityStatus != "valid" {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d is not finalized valid market data", ErrInvalidDataset, i)
		}
		interval, _ := timeframeDuration(candle.Timeframe)
		if candle.IntervalSeconds != int64(interval/time.Second) {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d interval does not match timeframe", ErrInvalidDataset, i)
		}
		if candle.OpenTime.Before(evaluationRange.Start) || !candle.OpenTime.Before(evaluationRange.End) ||
			!isTimeframeAligned(candle.OpenTime, candle.Timeframe, candle.IntervalSeconds) {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d open time is outside range or not interval-aligned", ErrInvalidDataset, i)
		}
		if candle.CloseTime.After(evaluationRange.End) {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d closes after evaluation range", ErrInvalidDataset, i)
		}
		if previous, exists := lastOpen[key]; exists {
			if !candle.OpenTime.After(previous) {
				return DatasetSnapshot{}, fmt.Errorf("%w: duplicate or unordered candle timestamp in scope", ErrInvalidDataset)
			}
			if !candle.OpenTime.Equal(previous.Add(interval)) {
				return DatasetSnapshot{}, fmt.Errorf("%w: missing candle interval in scope %s", ErrInvalidDataset, key)
			}
		} else if !candle.OpenTime.Equal(evaluationRange.Start) {
			return DatasetSnapshot{}, fmt.Errorf("%w: first candle for scope %s does not start at range boundary", ErrInvalidDataset, key)
		}
		lastOpen[key] = candle.OpenTime
		counts[key]++

		openValue, err := canonicalMarketDecimal("open", candle.Open)
		if err != nil {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d: %v", ErrInvalidDataset, i, err)
		}
		highValue, err := canonicalMarketDecimal("high", candle.High)
		if err != nil {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d: %v", ErrInvalidDataset, i, err)
		}
		lowValue, err := canonicalMarketDecimal("low", candle.Low)
		if err != nil {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d: %v", ErrInvalidDataset, i, err)
		}
		closeValue, err := canonicalMarketDecimal("close", candle.Close)
		if err != nil {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d: %v", ErrInvalidDataset, i, err)
		}
		volumeValue, err := canonicalMarketDecimal("volume", candle.Volume)
		if err != nil || strings.HasPrefix(volumeValue, "-") {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d: volume must be a non-negative decimal", ErrInvalidDataset, i)
		}
		var quoteVolumeValue *string
		if candle.QuoteVolume != nil {
			value, err := canonicalMarketDecimal("quote volume", *candle.QuoteVolume)
			if err != nil || strings.HasPrefix(value, "-") {
				return DatasetSnapshot{}, fmt.Errorf("%w: candle %d: quote volume must be a non-negative decimal", ErrInvalidDataset, i)
			}
			quoteVolumeValue = &value
		}
		hash := ""
		if len(candle.SourcePayloadHash) > 0 {
			hash = hex.EncodeToString(candle.SourcePayloadHash)
		}
		canonicalCandles = append(canonicalCandles, canonicalCandle{
			InstrumentID: candle.InstrumentID, Timeframe: candle.Timeframe,
			OpenTime: candle.OpenTime.UTC(), CloseTime: candle.CloseTime.UTC(),
			IntervalSeconds: candle.IntervalSeconds, Open: openValue, High: highValue,
			Low: lowValue, Close: closeValue, Volume: volumeValue,
			QuoteVolume: quoteVolumeValue, TradeCount: candle.TradeCount,
			IsFinal: candle.IsFinal, QualityStatus: candle.QualityStatus,
			SourcePayloadHash: hash,
		})
		portfolioCandle := domain.PortfolioCandle{
			InstrumentID: candle.InstrumentID, Timeframe: candle.Timeframe,
			OpenTime: candle.OpenTime.UTC(), Open: candle.Open, High: candle.High,
			Low: candle.Low, Close: candle.Close, IsFinal: candle.IsFinal,
			QualityStatus: candle.QualityStatus,
		}
		if err := portfolioCandle.Validate(); err != nil {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d portfolio validation: %v", ErrInvalidDataset, i, err)
		}
		if err := validateNonNegativeMarketDecimal("volume", candle.Volume); err != nil {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d: %v", ErrInvalidDataset, i, err)
		}
		if candle.QuoteVolume != nil {
			if err := validateNonNegativeMarketDecimal("quote volume", *candle.QuoteVolume); err != nil {
				return DatasetSnapshot{}, fmt.Errorf("%w: candle %d: %v", ErrInvalidDataset, i, err)
			}
		}
		if candle.TradeCount != nil && *candle.TradeCount < 0 {
			return DatasetSnapshot{}, fmt.Errorf("%w: candle %d trade count cannot be negative", ErrInvalidDataset, i)
		}
		portfolioCandles = append(portfolioCandles, portfolioCandle)
	}
	for key, expected := range expectedByKey {
		if counts[key] != expected {
			return DatasetSnapshot{}, fmt.Errorf("%w: scope %s has %d candles, expected %d", ErrInvalidDataset, key, counts[key], expected)
		}
	}

	canonical := canonicalDataset{
		Version: DatasetCanonicalizationVersion, Provider: providerID,
		Range: evaluationRange, Scopes: canonicalScopes, Observations: canonicalCandles,
	}
	payload, err := json.Marshal(canonical)
	if err != nil {
		return DatasetSnapshot{}, fmt.Errorf("marshal canonical market dataset: %w", err)
	}
	return DatasetSnapshot{
		Fingerprint:      domain.FingerprintDataset(payload),
		Observations:     cloneMarketCandles(candles),
		PortfolioCandles: portfolioCandles,
	}, nil
}

func datasetSeriesKey(instrumentID, timeframe string) string {
	return instrumentID + "\x00" + timeframe
}

func timeframeDuration(value string) (time.Duration, error) {
	if len(value) < 2 {
		return 0, errors.New("invalid timeframe")
	}
	unit := value[len(value)-1]
	amount, err := strconv.ParseInt(value[:len(value)-1], 10, 64)
	if err != nil || amount <= 0 {
		return 0, errors.New("timeframe amount must be a positive integer")
	}
	var multiplier int64
	switch unit {
	case 'm':
		multiplier = int64(time.Minute)
	case 'h':
		multiplier = int64(time.Hour)
	case 'd':
		multiplier = int64(24 * time.Hour)
	case 'w':
		multiplier = int64(7 * 24 * time.Hour)
	default:
		return 0, errors.New("unsupported timeframe unit")
	}
	if amount > math.MaxInt64/multiplier {
		return 0, errors.New("timeframe duration overflows")
	}
	duration := time.Duration(amount * multiplier)
	if duration%time.Second != 0 {
		return 0, errors.New("timeframe must resolve to whole seconds")
	}
	return duration, nil
}

func isTimeframeAligned(value time.Time, timeframe string, intervalSeconds int64) bool {
	value = value.UTC()
	if value.Nanosecond() != 0 {
		return false
	}
	if strings.HasSuffix(timeframe, "w") {
		return value.Weekday() == time.Monday &&
			value.Hour() == 0 && value.Minute() == 0 && value.Second() == 0
	}
	return value.Unix()%intervalSeconds == 0
}

func validateNonNegativeMarketDecimal(name, value string) error {
	number, ok := new(big.Rat).SetString(strings.TrimSpace(value))
	if !ok {
		return fmt.Errorf("%s must be a valid decimal", name)
	}
	if number.Sign() < 0 {
		return fmt.Errorf("%s cannot be negative", name)
	}
	return nil
}

func cloneMarketCandles(candles []marketdata.Candle) []marketdata.Candle {
	cloned := make([]marketdata.Candle, len(candles))
	for i, candle := range candles {
		cloned[i] = candle
		if candle.QuoteVolume != nil {
			value := *candle.QuoteVolume
			cloned[i].QuoteVolume = &value
		}
		if candle.TradeCount != nil {
			value := *candle.TradeCount
			cloned[i].TradeCount = &value
		}
		cloned[i].SourcePayloadHash = append([]byte(nil), candle.SourcePayloadHash...)
	}
	return cloned
}

func canonicalMarketDecimal(name, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsAny(value, "eE/") {
		return "", fmt.Errorf("%s must be a plain base-10 decimal", name)
	}
	number, ok := new(big.Rat).SetString(value)
	if !ok {
		return "", fmt.Errorf("%s must be a valid decimal", name)
	}
	negative := number.Sign() < 0
	unsigned := strings.TrimPrefix(strings.TrimPrefix(value, "-"), "+")
	parts := strings.Split(unsigned, ".")
	if len(parts) > 2 {
		return "", fmt.Errorf("%s must be a valid decimal", name)
	}
	integer := parts[0]
	fraction := ""
	if len(parts) == 2 {
		fraction = parts[1]
	}
	if integer == "" {
		integer = "0"
	}
	for _, digit := range integer {
		if digit < '0' || digit > '9' {
			return "", fmt.Errorf("%s must be a valid decimal", name)
		}
	}
	for _, digit := range fraction {
		if digit < '0' || digit > '9' {
			return "", fmt.Errorf("%s must be a valid decimal", name)
		}
	}
	integer = strings.TrimLeft(integer, "0")
	if integer == "" {
		integer = "0"
	}
	fraction = strings.TrimRight(fraction, "0")
	result := integer
	if fraction != "" {
		result += "." + fraction
	}
	if negative && number.Sign() != 0 {
		result = "-" + result
	}
	return result, nil
}
