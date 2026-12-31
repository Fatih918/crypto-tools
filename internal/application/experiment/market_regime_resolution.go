package experiment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/marketdata"
	domainexperiment "github.com/Fatih918/crypto-tools/internal/experiment"
)

const MaxMarketRegimeResolutionBars = 500

// MarketRegimeCandleReader is the narrow persisted-market-data capability
// required by the resolver.
type MarketRegimeCandleReader interface {
	ListCandles(context.Context, marketdata.CandleQuery) ([]marketdata.Candle, error)
}

type MarketRegimeResolutionRequest struct {
	ProviderID   string
	InstrumentID string
	Timeframe    string
	From         time.Time
	To           time.Time
	EvaluatedAt  time.Time
	Policy       domainexperiment.MarketRegimePolicy
}

type MarketRegimeResolution struct {
	ProviderID         string
	InstrumentID       string
	Timeframe          string
	DatasetFingerprint string
	Classification     domainexperiment.MarketRegimeClassification
}

type marketRegimeDatasetIdentity struct {
	SchemaVersion   int                         `json:"schema_version"`
	ProviderID      string                      `json:"provider_id"`
	InstrumentID    string                      `json:"instrument_id"`
	Timeframe       string                      `json:"timeframe"`
	IntervalSeconds int64                       `json:"interval_seconds"`
	From            time.Time                   `json:"from"`
	To              time.Time                   `json:"to"`
	Candles         []marketRegimeDatasetCandle `json:"candles"`
}

type marketRegimeDatasetCandle struct {
	OpenTime          time.Time `json:"open_time"`
	Open              string    `json:"open"`
	High              string    `json:"high"`
	Low               string    `json:"low"`
	Close             string    `json:"close"`
	Volume            string    `json:"volume"`
	QuoteVolume       string    `json:"quote_volume"`
	SourcePayloadHash string    `json:"source_payload_hash"`
}

func isMarketRegimeUTCInstant(value time.Time) bool {
	_, offset := value.Zone()
	return offset == 0
}

// ResolveMarketRegime loads a complete provider-scoped window of final,
// quality-approved persisted candles, fingerprints the selected data, and
// delegates classification to the pure domain builder.
func ResolveMarketRegime(ctx context.Context, reader MarketRegimeCandleReader, request MarketRegimeResolutionRequest) (MarketRegimeResolution, error) {
	if reader == nil {
		return MarketRegimeResolution{}, errors.New("market-regime candle reader is required")
	}
	if strings.TrimSpace(request.ProviderID) == "" || strings.TrimSpace(request.InstrumentID) == "" || strings.TrimSpace(request.Timeframe) == "" {
		return MarketRegimeResolution{}, errors.New("provider, instrument, and timeframe are required")
	}
	if err := request.Policy.Validate(); err != nil {
		return MarketRegimeResolution{}, err
	}
	if request.Policy.LookbackBars > MaxMarketRegimeResolutionBars {
		return MarketRegimeResolution{}, fmt.Errorf("%w: market-regime resolution exceeds %d bars", domainexperiment.ErrInvalidExperiment, MaxMarketRegimeResolutionBars)
	}
	if request.From.IsZero() || request.To.IsZero() || request.EvaluatedAt.IsZero() ||
		!isMarketRegimeUTCInstant(request.From) || !isMarketRegimeUTCInstant(request.To) || !isMarketRegimeUTCInstant(request.EvaluatedAt) ||
		!request.To.After(request.From) {
		return MarketRegimeResolution{}, fmt.Errorf("%w: resolution timestamps must be UTC and form a valid window", domainexperiment.ErrInvalidExperiment)
	}
	maxIntervalSeconds := int64((time.Duration(1<<63-1) / time.Second) / time.Duration(request.Policy.LookbackBars))
	if request.Policy.BarIntervalSeconds > maxIntervalSeconds ||
		request.To.Sub(request.From) != time.Duration(request.Policy.LookbackBars)*time.Duration(request.Policy.BarIntervalSeconds)*time.Second {
		return MarketRegimeResolution{}, fmt.Errorf("%w: resolution window must exactly match the policy lookback within duration bounds", domainexperiment.ErrInvalidExperiment)
	}
	interval := time.Duration(request.Policy.BarIntervalSeconds) * time.Second
	if request.From.Unix()%request.Policy.BarIntervalSeconds != 0 || request.To.Unix()%request.Policy.BarIntervalSeconds != 0 {
		return MarketRegimeResolution{}, fmt.Errorf("%w: resolution window must align to UTC bar boundaries", domainexperiment.ErrInvalidExperiment)
	}
	if request.To.After(request.EvaluatedAt) {
		return MarketRegimeResolution{}, fmt.Errorf("%w: resolution window extends beyond evaluation time", domainexperiment.ErrInvalidExperiment)
	}
	query := marketdata.CandleQuery{
		ProviderID: request.ProviderID, InstrumentID: request.InstrumentID, Timeframe: request.Timeframe,
		From: request.From, To: request.To, Limit: request.Policy.LookbackBars, FinalOnly: true,
	}
	candles, err := reader.ListCandles(ctx, query)
	if err != nil {
		return MarketRegimeResolution{}, fmt.Errorf("resolve persisted market-regime candles: %w", err)
	}
	if len(candles) != request.Policy.LookbackBars {
		return MarketRegimeResolution{}, fmt.Errorf("%w: market-regime window is incomplete: expected %d final candles, got %d", domainexperiment.ErrInvalidExperiment, request.Policy.LookbackBars, len(candles))
	}
	identity := marketRegimeDatasetIdentity{
		SchemaVersion: 1, ProviderID: request.ProviderID, InstrumentID: request.InstrumentID,
		Timeframe: request.Timeframe, IntervalSeconds: request.Policy.BarIntervalSeconds,
		From: request.From, To: request.To,
		Candles: make([]marketRegimeDatasetCandle, 0, len(candles)),
	}
	observations := make([]domainexperiment.MarketRegimeObservation, 0, len(candles))
	for i, candle := range candles {
		expectedOpen := request.From.Add(time.Duration(i) * interval)
		if candle.ProviderID != request.ProviderID || candle.InstrumentID != request.InstrumentID ||
			candle.Timeframe != request.Timeframe || candle.IntervalSeconds != request.Policy.BarIntervalSeconds ||
			!candle.OpenTime.Equal(expectedOpen) || !candle.IsFinal || candle.QualityStatus != "valid" ||
			candle.QuoteVolume == nil {
			return MarketRegimeResolution{}, fmt.Errorf("%w: candle %d is mismatched, provisional, suspect, or missing quote volume", domainexperiment.ErrInvalidExperiment, i)
		}
		closedAt := candle.OpenTime.Add(interval)
		if closedAt.After(request.EvaluatedAt) {
			return MarketRegimeResolution{}, fmt.Errorf("%w: candle %d was not closed at evaluation time", domainexperiment.ErrInvalidExperiment, i)
		}
		observations = append(observations, domainexperiment.MarketRegimeObservation{
			ClosedAt: closedAt.UTC(), High: candle.High, Low: candle.Low, Close: candle.Close,
			QuoteVolume: *candle.QuoteVolume,
		})
		hash := ""
		if len(candle.SourcePayloadHash) != 0 {
			if len(candle.SourcePayloadHash) != sha256.Size {
				return MarketRegimeResolution{}, fmt.Errorf("%w: candle %d has invalid source payload digest", domainexperiment.ErrInvalidExperiment, i)
			}
			hash = hex.EncodeToString(candle.SourcePayloadHash)
		}
		identity.Candles = append(identity.Candles, marketRegimeDatasetCandle{
			OpenTime: candle.OpenTime.UTC(), Open: candle.Open, High: candle.High, Low: candle.Low,
			Close: candle.Close, Volume: candle.Volume, QuoteVolume: *candle.QuoteVolume, SourcePayloadHash: hash,
		})
	}
	payload, err := json.Marshal(identity)
	if err != nil {
		return MarketRegimeResolution{}, fmt.Errorf("encode market-regime dataset identity: %w", err)
	}
	digest := sha256.Sum256(payload)
	datasetFingerprint := hex.EncodeToString(digest[:])
	classification, err := domainexperiment.BuildMarketRegime(datasetFingerprint, request.EvaluatedAt, observations, request.Policy)
	if err != nil {
		return MarketRegimeResolution{}, err
	}
	return MarketRegimeResolution{
		ProviderID: request.ProviderID, InstrumentID: request.InstrumentID, Timeframe: request.Timeframe,
		DatasetFingerprint: datasetFingerprint, Classification: classification,
	}, nil
}
