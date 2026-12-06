package intelligenceapp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/intelligence"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type fakeLiquidityWindowLoader struct {
	window intelligence.LiquidityWindow
	err    error
	calls  int
}

func (f *fakeLiquidityWindowLoader) LoadWindow(_ context.Context, _ LiquidityWindowRequest) (intelligence.LiquidityWindow, error) {
	f.calls++
	return f.window, f.err
}

type fakeRiskAssessmentCreator struct {
	input database.RiskAssessmentSnapshotInput
	err   error
	calls int
}

func (f *fakeRiskAssessmentCreator) Create(_ context.Context, input database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error) {
	f.calls++
	f.input = input
	if f.err != nil {
		return database.StoredRiskAssessmentSnapshot{}, f.err
	}
	return database.StoredRiskAssessmentSnapshot{ID: input.ID}, nil
}

func liquidityAssessmentFixture() (intelligence.LiquidityWindow, LiquidityWindowRequest) {
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	quoteA, quoteB := "100.25", "25.00"
	tradesA, tradesB := int64(10), int64(20)
	provenance := intelligence.SourceProvenance{
		SourceID: "binance-market-data", Reference: "fixture:btc-usdt:1m",
		ObservedAt: from, RetrievedAt: from.Add(30 * time.Second),
	}
	window := intelligence.LiquidityWindow{
		ProviderID: "binance_spot", InstrumentID: "instrument-btc-usdt",
		Timeframe: "1m", IntervalSeconds: 60, From: from, To: from.Add(2 * time.Minute),
		Provenance: provenance,
		Candles: []intelligence.LiquidityCandle{
			{OpenTime: from, QuoteVolume: &quoteA, TradeCount: &tradesA, IsFinal: true, QualityStatus: "valid"},
			{OpenTime: from.Add(time.Minute), QuoteVolume: &quoteB, TradeCount: &tradesB, IsFinal: true, QualityStatus: "valid"},
		},
	}
	request := LiquidityWindowRequest{
		ProviderID: "binance_spot", InstrumentID: "instrument-btc-usdt",
		Timeframe: "1m", IntervalSeconds: 60, From: from, To: from.Add(2 * time.Minute),
		Provenance: provenance,
	}
	return window, request
}

func liquidityAssessmentPolicy() intelligence.RiskAssessmentPolicy {
	return intelligence.RiskAssessmentPolicy{
		Version: "liquidity-only-v1",
		Dimensions: []intelligence.RiskDimensionPolicy{{
			Dimension: intelligence.DimensionLiquidity, WeightBPS: 10000,
			RequiredMetrics:    []string{intelligence.LiquidityMetricQuoteTurnover, intelligence.LiquidityMetricTradeCount},
			MinimumCoverageBPS: 10000,
		}},
		MinimumOverallCoverageBPS: 10000,
		SeverityPoints: intelligence.SeverityPoints{
			Informational: 0, Low: 2000, Medium: 5000, High: 7500, Critical: 10000,
		},
		UnavailableEvidence: intelligence.UnavailableEvidencePolicy{
			Missing:     intelligence.UnavailableExcludeFromDimensionScore,
			Stale:       intelligence.UnavailableExcludeFromDimensionScore,
			Unsupported: intelligence.UnavailableInvalidateDimension,
			Conflicted:  intelligence.UnavailableInvalidateDimension,
		},
	}
}

func liquidityAssessmentRequest(window LiquidityWindowRequest) LiquidityRiskAssessmentRequest {
	return LiquidityRiskAssessmentRequest{
		SnapshotID:  "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
		AssetID:     "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
		GeneratedAt: time.Date(2026, 12, 1, 0, 3, 0, 0, time.UTC),
		Policy:      liquidityAssessmentPolicy(),
		Source: intelligence.SourceDescriptor{
			ID: "binance-market-data", Name: "Binance market data",
			Capabilities: []intelligence.SourceCapability{intelligence.CapabilityMarketLiquidity},
		},
		Capability: intelligence.CapabilityDeclaration{
			Capability: intelligence.CapabilityMarketLiquidity, Status: intelligence.CapabilitySupported,
		},
		Window: window,
		FreshnessPolicy: intelligence.LiquidityFreshnessPolicy{
			AsOf: window.To.Add(time.Minute), MaxSourceAge: time.Hour,
			MaxRetrievalAge: time.Hour, MaxCandleAge: time.Hour,
		},
		EvidenceIDPrefix: "assessment-1",
		SeverityPolicy: intelligence.LiquidityMetricSeverityPolicy{
			QuoteTurnover: intelligence.SeverityLow, TradeCount: intelligence.SeverityMedium,
		},
	}
}

func TestLiquidityRiskAssessmentServiceCreatesSnapshotFromPersistedLiquidity(t *testing.T) {
	window, windowRequest := liquidityAssessmentFixture()
	loader := &fakeLiquidityWindowLoader{window: window}
	creator := &fakeRiskAssessmentCreator{}
	service, err := NewLiquidityRiskAssessmentService(loader, creator)
	if err != nil {
		t.Fatal(err)
	}

	result, err := service.Create(context.Background(), liquidityAssessmentRequest(windowRequest))
	if err != nil {
		t.Fatalf("Create(): %v", err)
	}
	if loader.calls != 1 || creator.calls != 1 {
		t.Fatalf("loader calls=%d creator calls=%d, want 1 each", loader.calls, creator.calls)
	}
	if result.Snapshot.ID != "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa" ||
		len(creator.input.Evidence) != 2 || len(creator.input.Metrics) != 2 {
		t.Fatalf("snapshot input/result incomplete: result=%+v input=%+v", result, creator.input)
	}
	if result.Mapping.Metrics.QuoteTurnover != "125.25" ||
		result.Mapping.Metrics.TradeCountTotal != "30" ||
		result.Mapping.Freshness.Status != intelligence.LiquidityFreshnessFresh {
		t.Fatalf("unexpected liquidity mapping: %+v", result.Mapping)
	}
}

func TestLiquidityRiskAssessmentServiceDoesNotLoadUnsupportedSource(t *testing.T) {
	_, windowRequest := liquidityAssessmentFixture()
	loader := &fakeLiquidityWindowLoader{}
	creator := &fakeRiskAssessmentCreator{}
	service, err := NewLiquidityRiskAssessmentService(loader, creator)
	if err != nil {
		t.Fatal(err)
	}
	request := liquidityAssessmentRequest(windowRequest)
	request.Source = intelligence.SourceDescriptor{ID: "metadata-only", Name: "Metadata only"}
	request.Capability = intelligence.CapabilityDeclaration{
		Capability: intelligence.CapabilityMarketLiquidity,
		Status:     intelligence.CapabilityUnsupported,
		Reason:     "source does not publish liquidity activity",
	}

	result, err := service.Create(context.Background(), request)
	if err != nil {
		t.Fatalf("Create(): %v", err)
	}
	if loader.calls != 0 || creator.calls != 1 {
		t.Fatalf("loader calls=%d creator calls=%d, want 0 and 1", loader.calls, creator.calls)
	}
	for _, evidence := range creator.input.Evidence {
		if evidence.Status != intelligence.EvidenceUnsupported || evidence.Value != "" || evidence.Unit != "" {
			t.Fatalf("unsupported evidence contains fabricated observation: %+v", evidence)
		}
	}
	if result.Mapping.Freshness.Status != intelligence.LiquidityFreshnessUnknown {
		t.Fatalf("unsupported source freshness = %q, want unknown", result.Mapping.Freshness.Status)
	}
}

func TestLiquidityRiskAssessmentServiceRejectsProvenanceMismatchBeforeLoad(t *testing.T) {
	_, windowRequest := liquidityAssessmentFixture()
	loader := &fakeLiquidityWindowLoader{}
	creator := &fakeRiskAssessmentCreator{}
	service, err := NewLiquidityRiskAssessmentService(loader, creator)
	if err != nil {
		t.Fatal(err)
	}
	request := liquidityAssessmentRequest(windowRequest)
	request.Window.Provenance.SourceID = "different-source"
	if _, err := service.Create(context.Background(), request); !errors.Is(err, intelligence.ErrInvalidLiquidityCapabilityMapping) {
		t.Fatalf("error = %v, want capability mapping error", err)
	}
	if loader.calls != 0 || creator.calls != 0 {
		t.Fatalf("invalid request reached dependencies: loader=%d creator=%d", loader.calls, creator.calls)
	}
}

func TestLiquidityRiskAssessmentServicePropagatesSnapshotFailure(t *testing.T) {
	_, windowRequest := liquidityAssessmentFixture()
	loader := &fakeLiquidityWindowLoader{}
	creator := &fakeRiskAssessmentCreator{err: errors.New("database unavailable")}
	service, err := NewLiquidityRiskAssessmentService(loader, creator)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(context.Background(), liquidityAssessmentRequest(windowRequest)); err == nil {
		t.Fatal("expected persistence error")
	}
}

func TestLiquidityRiskAssessmentServiceHonorsCanceledContext(t *testing.T) {
	_, windowRequest := liquidityAssessmentFixture()
	loader := &fakeLiquidityWindowLoader{}
	creator := &fakeRiskAssessmentCreator{}
	service, err := NewLiquidityRiskAssessmentService(loader, creator)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.Create(ctx, liquidityAssessmentRequest(windowRequest)); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if loader.calls != 0 || creator.calls != 0 {
		t.Fatalf("canceled request reached dependencies: loader=%d creator=%d", loader.calls, creator.calls)
	}
}
