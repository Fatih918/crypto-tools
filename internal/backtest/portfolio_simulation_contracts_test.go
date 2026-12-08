package backtest

import (
	"strings"
	"testing"
	"time"
)

func portfolioContractTime(hour int) time.Time {
	return time.Date(2026, 3, 1, hour, 0, 0, 0, time.UTC)
}

func validPortfolioSimulationRequest() PortfolioSimulationRequest {
	scope := InstrumentScope{
		InstrumentID: "BTCUSDT", VenueID: "binance_spot",
		MarketType: "spot", Timeframe: "1h",
	}
	return PortfolioSimulationRequest{
		RunID:              "run-portfolio-1",
		DatasetFingerprint: FingerprintDataset([]byte("portfolio dataset v1")),
		Range:              EvaluationRange{Start: portfolioContractTime(0), End: portfolioContractTime(4)},
		Scopes:             []InstrumentScope{scope},
		Config:             validPortfolioConfig(),
		Execution:          DefaultExecutionPolicy(),
		TradingCosts:       DefaultTradingCostPolicy(),
		Signals: []PortfolioSignal{{
			CandidateID: "candidate-1", InstrumentID: "BTCUSDT", Timeframe: "1h",
			Side: OutcomeSideLong, ConfirmedAt: portfolioContractTime(1), StructuralStop: "95",
		}},
		Candles: []PortfolioCandle{
			{InstrumentID: "BTCUSDT", Timeframe: "1h", OpenTime: portfolioContractTime(0), Open: "100", High: "102", Low: "99", Close: "101", IsFinal: true, QualityStatus: "valid"},
			{InstrumentID: "BTCUSDT", Timeframe: "1h", OpenTime: portfolioContractTime(1), Open: "101", High: "103", Low: "100", Close: "102", IsFinal: true, QualityStatus: "valid"},
			{InstrumentID: "BTCUSDT", Timeframe: "1h", OpenTime: portfolioContractTime(2), Open: "102", High: "104", Low: "101", Close: "103", IsFinal: true, QualityStatus: "valid"},
		},
	}
}

func TestPortfolioSimulationRequestValidate(t *testing.T) {
	if err := validPortfolioSimulationRequest().Validate(); err != nil {
		t.Fatalf("valid portfolio simulation request rejected: %v", err)
	}
}

func TestPortfolioSimulationRequestRejectsSignalWithoutExactNextOpen(t *testing.T) {
	request := validPortfolioSimulationRequest()
	request.Signals[0].ConfirmedAt = portfolioContractTime(3)
	if err := request.Validate(); err == nil || !strings.Contains(err.Error(), "no candle") {
		t.Fatalf("expected missing next-open candle error, got %v", err)
	}
}

func TestPortfolioSimulationRequestRejectsDuplicateCandidates(t *testing.T) {
	request := validPortfolioSimulationRequest()
	request.Signals = append(request.Signals, request.Signals[0])
	if err := request.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate candidate error, got %v", err)
	}
}

func TestPortfolioSimulationRequestRejectsInvalidOHLC(t *testing.T) {
	request := validPortfolioSimulationRequest()
	request.Candles[1].High = "99"
	if err := request.Validate(); err == nil || !strings.Contains(err.Error(), "OHLC") {
		t.Fatalf("expected invalid OHLC error, got %v", err)
	}
}

func TestPortfolioSimulationRequestRejectsUnfinalizedOrSuspectCandles(t *testing.T) {
	for _, mutate := range []func(*PortfolioCandle){
		func(c *PortfolioCandle) { c.IsFinal = false },
		func(c *PortfolioCandle) { c.QualityStatus = "suspect" },
	} {
		request := validPortfolioSimulationRequest()
		mutate(&request.Candles[1])
		if err := request.Validate(); err == nil {
			t.Fatal("expected invalid candle quality to be rejected")
		}
	}
}

func TestSortPortfolioSignalsIsStableByTimestampAndCandidateID(t *testing.T) {
	signals := []PortfolioSignal{
		{CandidateID: "z", ConfirmedAt: portfolioContractTime(2)},
		{CandidateID: "b", ConfirmedAt: portfolioContractTime(1)},
		{CandidateID: "a", ConfirmedAt: portfolioContractTime(1)},
	}
	sorted := SortPortfolioSignals(signals)
	if sorted[0].CandidateID != "a" || sorted[1].CandidateID != "b" || sorted[2].CandidateID != "z" {
		t.Fatalf("unexpected deterministic signal order: %+v", sorted)
	}
	if signals[0].CandidateID != "z" {
		t.Fatal("sorting must not mutate caller input")
	}
}

func TestPortfolioSimulationResultValidate(t *testing.T) {
	result := PortfolioSimulationResult{
		RunID:        "run-portfolio-1",
		TradingCosts: DefaultTradingCostPolicy(),
		Equity:       []PortfolioEquityPoint{
			{At: portfolioContractTime(1), Cash: "10000", Equity: "10000", OpenPositions: 0},
			{At: portfolioContractTime(2), Cash: "8000", Equity: "10050", OpenPositions: 1},
		},
		Rejections: []PortfolioOrderRejection{{
			CandidateID: "candidate-2", At: portfolioContractTime(2), Reason: "maximum open positions reached",
		}},
	}
	if err := result.Validate(); err != nil {
		t.Fatalf("valid portfolio simulation result rejected: %v", err)
	}
	result.Equity[1].At = result.Equity[0].At
	if err := result.Validate(); err == nil {
		t.Fatal("expected unordered equity points to be rejected")
	}
}

func TestPortfolioSimulationRequestRequiresExplicitTradingCostPolicy(t *testing.T) {
	request := validPortfolioSimulationRequest()
	request.TradingCosts = TradingCostPolicy{}
	if err := request.Validate(); err == nil || !strings.Contains(err.Error(), "trading cost policy") {
		t.Fatalf("expected missing trading cost policy to be rejected, got %v", err)
	}
}
