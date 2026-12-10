package backtest

import (
	"context"
	"errors"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
)

func TestBuildDatasetSnapshotIsOrderIndependentAndContentSensitive(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Hour)
	scopes := []domain.InstrumentScope{{
		InstrumentID: "instrument-1", VenueID: "venue-1", MarketType: "spot", Timeframe: "1h",
	}}
	candles := []marketdata.Candle{
		testDatasetCandle(start, "1.0"),
		testDatasetCandle(start.Add(time.Hour), "2.0"),
	}
	first, err := BuildDatasetSnapshot("provider-1", scopes, domain.EvaluationRange{Start: start, End: end}, candles)
	if err != nil {
		t.Fatalf("build snapshot: %v", err)
	}
	reversed, err := BuildDatasetSnapshot("provider-1", scopes, domain.EvaluationRange{Start: start, End: end}, []marketdata.Candle{candles[1], candles[0]})
	if err != nil {
		t.Fatalf("build reversed snapshot: %v", err)
	}
	if first.Fingerprint != reversed.Fingerprint {
		t.Fatalf("fingerprint changed with input order: %s != %s", first.Fingerprint, reversed.Fingerprint)
	}
	if len(first.PortfolioCandles) != 2 || first.PortfolioCandles[0].OpenTime != start || len(first.Observations) != 2 {
		t.Fatalf("unexpected portfolio candle conversion: %+v", first.PortfolioCandles)
	}

	changed := []marketdata.Candle{candles[0], candles[1]}
	changed[1].Volume = "3.0"
	changedSnapshot, err := BuildDatasetSnapshot("provider-1", scopes, domain.EvaluationRange{Start: start, End: end}, changed)
	if err != nil {
		t.Fatalf("build changed snapshot: %v", err)
	}
	if changedSnapshot.Fingerprint == first.Fingerprint {
		t.Fatal("fingerprint did not change after market data changed")
	}

	scaleVariant := []marketdata.Candle{
		candles[0],
		{
			ID: candles[1].ID, InstrumentID: candles[1].InstrumentID,
			ProviderID: candles[1].ProviderID, Timeframe: candles[1].Timeframe,
			IntervalSeconds: candles[1].IntervalSeconds, OpenTime: candles[1].OpenTime,
			CloseTime: candles[1].CloseTime, Open: "10.000000000000000000",
			High: "12.0000", Low: "9.0", Close: "11.000",
			Volume: "2.000000000000000000", IsFinal: true, QualityStatus: "valid",
		},
	}
	scaleSnapshot, err := BuildDatasetSnapshot("provider-1", scopes, domain.EvaluationRange{Start: start, End: end}, scaleVariant)
	if err != nil {
		t.Fatalf("build decimal scale variant: %v", err)
	}
	if scaleSnapshot.Fingerprint != first.Fingerprint {
		t.Fatalf("numeric scale changed canonical fingerprint: %s != %s", scaleSnapshot.Fingerprint, first.Fingerprint)
	}
}

func TestBuildDatasetSnapshotRejectsIncompleteOrUntrustedData(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Hour)
	scopes := []domain.InstrumentScope{{
		InstrumentID: "instrument-1", VenueID: "venue-1", MarketType: "spot", Timeframe: "1h",
	}}
	valid := []marketdata.Candle{testDatasetCandle(start, "1.0"), testDatasetCandle(start.Add(time.Hour), "2.0")}
	tests := []struct {
		name     string
		candles  []marketdata.Candle
		provider string
		wantErr  bool
	}{
		{name: "missing bar", candles: valid[:1], provider: "provider-1", wantErr: true},
		{name: "wrong provider", candles: valid, provider: "provider-other", wantErr: true},
		{name: "suspect candle", candles: []marketdata.Candle{valid[0], func() marketdata.Candle { c := valid[1]; c.QualityStatus = "suspect"; return c }()}, provider: "provider-1", wantErr: true},
		{name: "provisional candle", candles: []marketdata.Candle{valid[0], func() marketdata.Candle { c := valid[1]; c.IsFinal = false; return c }()}, provider: "provider-1", wantErr: true},
		{name: "duplicate timestamp", candles: []marketdata.Candle{valid[0], valid[0]}, provider: "provider-1", wantErr: true},
		{name: "negative volume", candles: []marketdata.Candle{valid[0], func() marketdata.Candle { c := valid[1]; c.Volume = "-1"; return c }()}, provider: "provider-1", wantErr: true},
		{name: "invalid OHLC geometry", candles: []marketdata.Candle{valid[0], func() marketdata.Candle { c := valid[1]; c.High = "8"; return c }()}, provider: "provider-1", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := BuildDatasetSnapshot(test.provider, scopes, domain.EvaluationRange{Start: start, End: end}, test.candles)
			if (err != nil) != test.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}

func TestBuildDatasetSnapshotRejectsUnalignedRange(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 30, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	_, err := BuildDatasetSnapshot("provider-1", []domain.InstrumentScope{{
		InstrumentID: "instrument-1", VenueID: "venue-1", MarketType: "spot", Timeframe: "1h",
	}}, domain.EvaluationRange{Start: start, End: end}, []marketdata.Candle{testDatasetCandle(start, "1.0")})
	if err == nil {
		t.Fatal("expected unaligned range to be rejected")
	}
}

func testDatasetCandle(openTime time.Time, volume string) marketdata.Candle {
	closeTime := openTime.Add(time.Hour - time.Millisecond)
	return marketdata.Candle{
		ID: "candle-" + openTime.Format("150405"), InstrumentID: "instrument-1",
		ProviderID: "provider-1", Timeframe: "1h", IntervalSeconds: 3600,
		OpenTime: openTime, CloseTime: closeTime,
		Open: "10", High: "12", Low: "9", Close: "11", Volume: volume,
		IsFinal: true, QualityStatus: "valid",
	}
}

type testStrategyExecutor struct {
	identity domain.StrategyIdentity
}

func (e testStrategyExecutor) Identity() domain.StrategyIdentity {
	return e.identity
}

func (e testStrategyExecutor) Execute(_ context.Context, _ StrategyExecutionInput) ([]domain.PortfolioSignal, error) {
	return []domain.PortfolioSignal{}, nil
}

func TestStrategyExecutorRegistryRequiresExactVersion(t *testing.T) {
	registry := NewStrategyExecutorRegistry()
	executor := testStrategyExecutor{identity: domain.StrategyIdentity{ID: "pattern.test", Version: 2}}
	if err := registry.Register(executor); err != nil {
		t.Fatalf("register executor: %v", err)
	}
	resolved, err := registry.Resolve(executor.identity)
	if err != nil {
		t.Fatalf("resolve registered executor: %v", err)
	}
	if resolved.Identity() != executor.identity {
		t.Fatalf("resolved identity = %+v, want %+v", resolved.Identity(), executor.identity)
	}
	if _, err := registry.Resolve(domain.StrategyIdentity{ID: "pattern.test", Version: 1}); !errors.Is(err, ErrStrategyExecutorNotFound) {
		t.Fatalf("unknown version error = %v, want ErrStrategyExecutorNotFound", err)
	}
	if err := registry.Register(executor); !errors.Is(err, ErrStrategyExecutorConflict) {
		t.Fatalf("duplicate registration error = %v, want ErrStrategyExecutorConflict", err)
	}
}

func TestStrategyExecutorRegistryRejectsInvalidExecutor(t *testing.T) {
	registry := NewStrategyExecutorRegistry()
	if err := registry.Register(nil); err == nil {
		t.Fatal("expected nil executor to be rejected")
	}
	if _, err := registry.Resolve(domain.StrategyIdentity{ID: " ", Version: 1}); err == nil {
		t.Fatal("expected invalid identity to be rejected")
	}
}

func TestBuildDatasetSnapshotEnforcesConfiguredCandleBudget(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	scopes := []domain.InstrumentScope{{
		InstrumentID: "instrument-1", VenueID: "venue-1", MarketType: "spot", Timeframe: "1h",
	}}
	candles := []marketdata.Candle{
		testDatasetCandle(start, "1.0"),
		testDatasetCandle(start.Add(time.Hour), "2.0"),
	}
	_, err := BuildDatasetSnapshotWithLimit(
		"provider-1", scopes, domain.EvaluationRange{Start: start, End: start.Add(2 * time.Hour)}, candles, 1,
	)
	if !errors.Is(err, ErrInvalidDataset) {
		t.Fatalf("over-budget dataset error = %v, want ErrInvalidDataset", err)
	}
	for _, limit := range []int{0, MaxBacktestDatasetCandles + 1} {
		_, err := BuildDatasetSnapshotWithLimit(
			"provider-1", scopes, domain.EvaluationRange{Start: start, End: start.Add(2 * time.Hour)}, candles, limit,
		)
		if !errors.Is(err, ErrInvalidDataset) {
			t.Fatalf("invalid limit %d error = %v, want ErrInvalidDataset", limit, err)
		}
	}
	if _, err := BuildDatasetSnapshotWithLimit(
		"provider-1", scopes, domain.EvaluationRange{Start: start, End: start.Add(2 * time.Hour)}, candles, 2,
	); err != nil {
		t.Fatalf("dataset at exact configured budget should pass: %v", err)
	}
}
