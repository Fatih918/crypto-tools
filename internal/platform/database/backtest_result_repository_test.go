package database

import (
	"testing"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func TestFingerprintBacktestResultNormalizesLedgerOrder(t *testing.T) {
	first := backtestResultSnapshot{
		Simulation: backtest.PortfolioSimulationResult{
			RunID:        "run-1",
			Trades:       []backtest.TradeRecord{{TradeID: "trade-b"}, {TradeID: "trade-a"}},
			CarryRecords: []backtest.PortfolioCarryRecord{{ID: "carry-b"}, {ID: "carry-a"}},
		},
	}
	second := backtestResultSnapshot{
		Simulation: backtest.PortfolioSimulationResult{
			RunID:        "run-1",
			Trades:       []backtest.TradeRecord{{TradeID: "trade-a"}, {TradeID: "trade-b"}},
			CarryRecords: []backtest.PortfolioCarryRecord{{ID: "carry-a"}, {ID: "carry-b"}},
		},
	}
	left, err := fingerprintBacktestResult(first)
	if err != nil {
		t.Fatalf("fingerprint first: %v", err)
	}
	right, err := fingerprintBacktestResult(second)
	if err != nil {
		t.Fatalf("fingerprint second: %v", err)
	}
	if left != right {
		t.Fatalf("fingerprints differ for equivalent ledgers: %s != %s", left, right)
	}
}
