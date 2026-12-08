package backtest

import (
	"math/big"
	"strings"
	"testing"
)

func TestSimulatePortfolioLongTakeProfitAndLedger(t *testing.T) {
	request := validPortfolioSimulationRequest()
	request.Candles[1].High = "114"
	request.Candles[1].Close = "112"
	result, err := SimulatePortfolio(request)
	if err != nil {
		t.Fatalf("simulation failed: %v", err)
	}
	if len(result.Trades) != 1 {
		t.Fatalf("expected one trade, got %d", len(result.Trades))
	}
	trade := result.Trades[0]
	if trade.ExitReason != "take_profit" || trade.EntryPrice != "101" || trade.ExitPrice != "113" {
		t.Fatalf("unexpected trade: %+v", trade)
	}
	if trade.Timeframe != "1h" || !trade.EntryAt.Equal(portfolioContractTime(1)) || !trade.ExitAt.Equal(portfolioContractTime(2)) {
		t.Fatalf("trade timeframe/timestamps not preserved: %+v", trade)
	}
	if trade.GrossPnL == "0" {
		t.Fatal("expected positive gross PnL")
	}
	if len(result.Equity) == 0 || !result.Equity[len(result.Equity)-1].At.Equal(portfolioContractTime(3)) || result.Equity[len(result.Equity)-1].OpenPositions != 0 {
		t.Fatalf("final equity snapshot must be timestamped at dataset close: %+v", result.Equity)
	}
	if err := result.Validate(); err != nil {
		t.Fatalf("invalid result: %v", err)
	}
}

func TestSimulatePortfolioUsesStopFirstForAmbiguousIntrabar(t *testing.T) {
	request := validPortfolioSimulationRequest()
	request.Candles[1].High = "114"
	request.Candles[1].Low = "94"
	result, err := SimulatePortfolio(request)
	if err != nil {
		t.Fatalf("simulation failed: %v", err)
	}
	if len(result.Trades) != 1 || result.Trades[0].ExitReason != "stop_loss" || result.Trades[0].ExitPrice != "95" {
		t.Fatalf("expected conservative stop-first exit, got %+v", result.Trades)
	}
}

func TestSimulatePortfolioRejectsShortWhenDisabled(t *testing.T) {
	request := validPortfolioSimulationRequest()
	request.Signals[0].Side = OutcomeSideShort
	request.Signals[0].StructuralStop = "106"
	result, err := SimulatePortfolio(request)
	if err != nil {
		t.Fatalf("simulation failed: %v", err)
	}
	if len(result.Trades) != 0 || len(result.Rejections) != 1 || result.Rejections[0].Reason != "short_positions_disabled" {
		t.Fatalf("expected explicit short rejection, got %+v", result)
	}
}

func TestSimulatePortfolioRejectsDataGapForOpenPosition(t *testing.T) {
	request := validPortfolioSimulationRequest()
	request.Candles = append(request.Candles[:2], request.Candles[2])
	request.Candles[2].OpenTime = portfolioContractTime(3)
	_, err := SimulatePortfolio(request)
	if err == nil || !strings.Contains(err.Error(), "data gap for open position") {
		t.Fatalf("expected open-position data gap error, got %v", err)
	}
}

func TestSimulatePortfolioRejectsInsufficientCashWithoutPartialFill(t *testing.T) {
	request := validPortfolioSimulationRequest()
	request.Config.InitialCash = "100"
	request.Config.Sizing.MaxNotionalBPS = 10000
	request.Config.Sizing.RiskBudgetBPS = 10000

	// The first instrument consumes nearly all available cash. A second
	// simultaneous signal is sized against portfolio equity (including the
	// first position's marked value), but must still be rejected atomically
	// because its full notional cannot be funded from available cash.
	request.Scopes = append(request.Scopes, InstrumentScope{
		InstrumentID: "ETHUSDT", VenueID: "binance_spot",
		MarketType: "spot", Timeframe: "1h",
	})
	request.Signals = append(request.Signals, PortfolioSignal{
		CandidateID: "candidate-2", InstrumentID: "ETHUSDT", Timeframe: "1h",
		Side: OutcomeSideLong, ConfirmedAt: portfolioContractTime(1), StructuralStop: "95",
	})
	request.Candles = append(request.Candles, PortfolioCandle{
		InstrumentID: "ETHUSDT", Timeframe: "1h", OpenTime: portfolioContractTime(1),
		Open: "101", High: "103", Low: "100", Close: "102",
		IsFinal: true, QualityStatus: "valid",
	})

	result, err := SimulatePortfolio(request)
	if err != nil {
		t.Fatalf("simulation failed: %v", err)
	}
	if len(result.Trades) != 1 || result.Trades[0].TradeID != "candidate-1" ||
		len(result.Rejections) != 1 || result.Rejections[0].CandidateID != "candidate-2" ||
		result.Rejections[0].Reason != "insufficient_available_cash" {
		t.Fatalf("expected second order to be rejected all-or-none, got %+v", result)
	}
	if result.Trades[0].Quantity != "0.99" {
		t.Fatalf("first order should retain its complete sized quantity, got %+v", result.Trades[0])
	}
}

func TestSimulatePortfolioAppliesEntryAndExitCostsToLedgerAndCash(t *testing.T) {
	request := validPortfolioSimulationRequest()
	request.TradingCosts = TradingCostPolicy{
		ID: "maker-taker-neutral-v1", Version: 1, FeeRate: "0.001",
		SpreadBPS: 20, SlippageBPS: 10,
	}
	request.Candles[1].High = "120"

	result, err := SimulatePortfolio(request)
	if err != nil {
		t.Fatalf("simulation with trading costs failed: %v", err)
	}
	if len(result.Trades) != 1 {
		t.Fatalf("expected one trade, got %d", len(result.Trades))
	}
	trade := result.Trades[0]
	entryReference, _ := decimalRat(trade.EntryPrice)
	entryExecuted, _ := decimalRat(trade.ExecutedEntryPrice)
	exitReference, _ := decimalRat(trade.ExitPrice)
	exitExecuted, _ := decimalRat(trade.ExecutedExitPrice)
	if entryExecuted.Cmp(entryReference) <= 0 || exitExecuted.Cmp(exitReference) >= 0 {
		t.Fatalf("buy/sell execution prices did not apply adverse costs: %+v", trade)
	}
	if trade.TotalTradingCost == "0" || trade.NetPnL == trade.GrossPnL {
		t.Fatalf("costs were not reflected in trade result: %+v", trade)
	}
	gross, _ := decimalRat(trade.GrossPnL)
	net, _ := decimalRat(trade.NetPnL)
	costs, _ := decimalRat(trade.TotalTradingCost)
	if new(big.Rat).Sub(gross, costs).Cmp(net) != 0 {
		t.Fatalf("net PnL does not reconcile: gross=%s costs=%s net=%s", trade.GrossPnL, trade.TotalTradingCost, trade.NetPnL)
	}
	finalCash, _ := decimalRat(result.Equity[len(result.Equity)-1].Cash)
	initialCash, _ := decimalRat(request.Config.InitialCash)
	expectedCash := new(big.Rat).Add(initialCash, net)
	if finalCash.Cmp(expectedCash) != 0 {
		t.Fatalf("cash ledger does not reconcile to net PnL: got=%s want=%s", canonicalDecimalRat(finalCash), canonicalDecimalRat(expectedCash))
	}
	if result.TradingCosts != request.TradingCosts {
		t.Fatalf("result did not preserve cost policy: %+v", result.TradingCosts)
	}
}

func TestSimulatePortfolioZeroCostPolicyPreservesGrossAsNet(t *testing.T) {
	request := validPortfolioSimulationRequest()
	request.Candles[1].High = "114"
	result, err := SimulatePortfolio(request)
	if err != nil {
		t.Fatalf("simulation failed: %v", err)
	}
	trade := result.Trades[0]
	if trade.TotalTradingCost != "0" || trade.NetPnL != trade.GrossPnL ||
		trade.ExecutedEntryPrice != trade.EntryPrice || trade.ExecutedExitPrice != trade.ExitPrice {
		t.Fatalf("zero-cost baseline changed execution economics: %+v", trade)
	}
}
