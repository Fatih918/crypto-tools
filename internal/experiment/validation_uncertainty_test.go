package experiment

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func uncertaintyTrade(runID string, i int, start time.Time, pnl string) backtest.TradeRecord {
	at := start.Add(time.Duration(i) * time.Hour)
	return backtest.TradeRecord{
		TradeID: fmt.Sprintf("trade-%03d", i), RunID: runID, InstrumentID: "BTCUSDT", Timeframe: "1h",
		Side: backtest.OutcomeSideLong, Quantity: "1", EntryPrice: "100", ExitPrice: "101",
		ExecutedEntryPrice: "100", ExecutedExitPrice: "101", EntryFee: "0", ExitFee: "0",
		EntrySpreadCost: "0", ExitSpreadCost: "0", EntrySlippageCost: "0", ExitSlippageCost: "0",
		TotalTradingCost: "0", TotalCarryCost: "0", InitialRiskAmount: "1",
		EntryAt: at, ExitAt: at.Add(30 * time.Minute), ExitReason: "take_profit", GrossPnL: pnl, NetPnL: pnl,
	}
}

func TestValidationUncertaintyBootstrapIsDeterministicAndBounded(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	trades := make([]backtest.TradeRecord, 40)
	for i := range trades {
		pnl := "1"
		if i%4 == 0 {
			pnl = "-1"
		}
		trades[i] = uncertaintyTrade("run-1", i, start, pnl)
	}
	policy := ValidationUncertaintyPolicy{ConfidenceLevel: "0.95", BlockLength: 4, Resamples: 1000, Seed: 42}
	first, err := BuildValidationUncertaintyArtifact("run-1", strings.Repeat("a", 64), strings.Repeat("b", 64), trades, policy)
	if err != nil {
		t.Fatal(err)
	}
	second, err := BuildValidationUncertaintyArtifact("run-1", strings.Repeat("a", 64), strings.Repeat("b", 64), trades, policy)
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint != second.Fingerprint || first.LowerBound != second.LowerBound || first.UpperBound != second.UpperBound {
		t.Fatal("identical inputs must produce identical uncertainty artifacts")
	}
	if first.TradeCount != 40 || first.Method != ValidationUncertaintyMethod || first.SourceFingerprint == "" {
		t.Fatalf("incomplete artifact: %+v", first)
	}
}

func TestValidationUncertaintyRejectsInsufficientAndForeignEvidence(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	trades := make([]backtest.TradeRecord, 29)
	for i := range trades {
		trades[i] = uncertaintyTrade("run-1", i, start, "1")
	}
	policy := ValidationUncertaintyPolicy{ConfidenceLevel: "0.95", BlockLength: 2, Resamples: 500, Seed: 7}
	if _, err := BuildValidationUncertaintyArtifact("run-1", strings.Repeat("a", 64), strings.Repeat("b", 64), trades, policy); err == nil {
		t.Fatal("expected insufficient sample to fail")
	}
	trades = append(trades, uncertaintyTrade("foreign", 29, start, "1"))
	if _, err := BuildValidationUncertaintyArtifact("run-1", strings.Repeat("a", 64), strings.Repeat("b", 64), trades, policy); err == nil {
		t.Fatal("expected foreign run trade to fail")
	}
}

func TestValidationUncertaintyRejectsInvalidPolicy(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	trades := make([]backtest.TradeRecord, 30)
	for i := range trades {
		trades[i] = uncertaintyTrade("run-1", i, start, "1")
	}
	policy := ValidationUncertaintyPolicy{ConfidenceLevel: "0.95", BlockLength: 16, Resamples: 499, Seed: 1}
	if _, err := BuildValidationUncertaintyArtifact("run-1", strings.Repeat("a", 64), strings.Repeat("b", 64), trades, policy); err == nil {
		t.Fatal("expected invalid resample count to fail")
	}
}
