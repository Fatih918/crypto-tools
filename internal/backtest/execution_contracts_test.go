package backtest

import (
	"strings"
	"testing"
	"time"
)

func executionTimestamp(hour int) time.Time {
	return time.Date(2026, 1, 1, hour, 0, 0, 0, time.UTC)
}

func validExecutionOrder() ExecutionOrderIntent {
	return ExecutionOrderIntent{
		ID: "order-1", RunID: "run-1", InstrumentID: "BTCUSDT",
		Side: OrderSideBuy, Purpose: OrderPurposeEntry, Quantity: "0.025",
		SubmittedAt: executionTimestamp(1), EligibleAt: executionTimestamp(2),
	}
}

func validExecutionFill() ExecutionFill {
	return ExecutionFill{
		OrderID: "order-1", InstrumentID: "BTCUSDT", Timeframe: "1h", Quantity: "0.025",
		Price: "42000.50", FilledAt: executionTimestamp(2),
		CandleOpenTime:     executionTimestamp(2),
		DatasetFingerprint: FingerprintDataset([]byte("execution dataset")),
		ExecutionModelID:   "ohlcv-next-open", ExecutionModelVersion: 1,
	}
}

func validPortfolioConfig() PortfolioConfig {
	return PortfolioConfig{
		QuoteCurrency: "USDT", InitialCash: "10000", MaxOpenPositions: 3,
		Sizing: PositionSizingPolicy{
			Method: "fixed_risk", RiskBudgetBPS: 100, MaxNotionalBPS: 5000,
			QuantityStep: "0.001", MinimumQuantity: "0.001",
		},
	}
}

func TestExecutionOrderIntentValidate(t *testing.T) {
	if err := validExecutionOrder().Validate(); err != nil {
		t.Fatalf("valid order rejected: %v", err)
	}
	order := validExecutionOrder()
	order.EligibleAt = order.SubmittedAt.Add(-time.Minute)
	if err := order.Validate(); err == nil || !strings.Contains(err.Error(), "must not precede") {
		t.Fatalf("expected eligibility-time error, got %v", err)
	}
}

func TestExecutionFillRequiresExactNextOpenTimestamp(t *testing.T) {
	fill := validExecutionFill()
	if err := fill.Validate(); err != nil {
		t.Fatalf("valid fill rejected: %v", err)
	}
	fill.FilledAt = fill.FilledAt.Add(time.Second)
	if err := fill.Validate(); err == nil || !strings.Contains(err.Error(), "equal to candle open") {
		t.Fatalf("expected next-open timestamp error, got %v", err)
	}
}

func TestExecutionPolicyDefinesConservativeOHLCVBehavior(t *testing.T) {
	policy := DefaultExecutionPolicy()
	if err := policy.Validate(); err != nil {
		t.Fatalf("default execution policy invalid: %v", err)
	}
	if policy.PartialFillPolicy != "all_or_none" || policy.IntrabarCollisionRule != "stop_first" {
		t.Fatalf("unexpected execution policy: %+v", policy)
	}
	policy.PartialFillPolicy = "pro_rata"
	if err := policy.Validate(); err == nil {
		t.Fatal("expected unsupported partial fill policy to be rejected")
	}
}

func TestPortfolioConfigValidate(t *testing.T) {
	if err := validPortfolioConfig().Validate(); err != nil {
		t.Fatalf("valid portfolio config rejected: %v", err)
	}
	config := validPortfolioConfig()
	config.Sizing.RiskBudgetBPS = 10001
	if err := config.Validate(); err == nil {
		t.Fatal("expected risk budget above 100% to be rejected")
	}
}

func TestPortfolioPositionValidatesDirectionalBarrierGeometry(t *testing.T) {
	position := PortfolioPosition{
		TradeID: "trade-1", InstrumentID: "BTCUSDT", Side: OutcomeSideLong,
		Quantity: "0.1", EntryPrice: "100", StopPrice: "95", TargetPrice: "110",
		OpenedAt: executionTimestamp(2),
	}
	if err := position.Validate(); err != nil {
		t.Fatalf("valid long position rejected: %v", err)
	}
	position.StopPrice = "105"
	if err := position.Validate(); err == nil {
		t.Fatal("expected invalid long barrier geometry to be rejected")
	}
}

func TestTradeRecordValidate(t *testing.T) {
	trade := TradeRecord{
		TradeID: "trade-1", RunID: "run-1", InstrumentID: "BTCUSDT", Timeframe: "1h",
		Side: OutcomeSideLong, Quantity: "0.1", EntryPrice: "100", ExitPrice: "110",
		ExecutedEntryPrice: "100", ExecutedExitPrice: "110",
		EntryFee: "0", ExitFee: "0",
		EntrySpreadCost: "0", ExitSpreadCost: "0",
		EntrySlippageCost: "0", ExitSlippageCost: "0",
		TotalTradingCost: "0", TotalCarryCost: "0", InitialRiskAmount: "0.5", NetPnL: "1",
		EntryAt: executionTimestamp(2), ExitAt: executionTimestamp(3),
		ExitReason: "take_profit", GrossPnL: "1",
	}
	if err := trade.Validate(); err != nil {
		t.Fatalf("valid trade rejected: %v", err)
	}
	trade.InitialRiskAmount = "0"
	if err := trade.Validate(); err == nil {
		t.Fatal("expected zero initial risk amount to be rejected")
	}
	trade.InitialRiskAmount = "0.5"
	trade.ExitAt = trade.EntryAt
	if err := trade.Validate(); err == nil {
		t.Fatal("expected non-positive trade duration to be rejected")
	}
}
