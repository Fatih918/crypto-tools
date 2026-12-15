package experiment

import (
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func tradeSampleFixture(candidateID string, availableAt, entryAt, exitAt time.Time) backtest.TradeRecord {
	return backtest.TradeRecord{
		TradeID: "trade-" + candidateID, CandidateID: candidateID,
		RunID: "sample-run", InstrumentID: "BTCUSDT", Timeframe: "1h",
		Side: backtest.OutcomeSideLong, Quantity: "1",
		EntryPrice: "100", ExitPrice: "110",
		ExecutedEntryPrice: "100", ExecutedExitPrice: "110",
		EntryFee: "0", ExitFee: "0", EntrySpreadCost: "0", ExitSpreadCost: "0",
		EntrySlippageCost: "0", ExitSlippageCost: "0",
		TotalTradingCost: "0", TotalCarryCost: "0", InitialRiskAmount: "10",
		EntryAt: entryAt, ExitAt: exitAt,
		FeatureRangeStart: availableAt.Add(-time.Hour),
		FeatureRangeEnd:   availableAt, AvailableAt: availableAt,
		ExitReason: "take_profit", GrossPnL: "10", NetPnL: "10",
	}
}

func tradeSimulationFixture(datasetFingerprint string, trades ...backtest.TradeRecord) backtest.PortfolioSimulationResult {
	return backtest.PortfolioSimulationResult{
		RunID: "sample-run", DatasetFingerprint: datasetFingerprint,
		TradingCosts: backtest.DefaultTradingCostPolicy(),
		CarryCosts:   backtest.DefaultCarryCostPolicy(),
		CarryRecords: []backtest.PortfolioCarryRecord{},
		Trades:       trades, Equity: []backtest.PortfolioEquityPoint{},
		Rejections: []backtest.PortfolioOrderRejection{},
	}
}

func TestBuildTradeSampleWindowsBindsRealizedTradesToSourcePartitions(t *testing.T) {
	split := leakageSafeFixture(t)
	trades := make([]backtest.TradeRecord, 0, len(split.Partitions))
	candidateIDs := []string{"candidate-train", "candidate-validation", "candidate-test"}
	for i, partition := range split.Partitions {
		availableAt := partition.UsableRange.Start.Add(2 * time.Hour)
		trades = append(trades, tradeSampleFixture(
			candidateIDs[i],
			availableAt, availableAt.Add(time.Hour), availableAt.Add(2*time.Hour),
		))
	}

	windows, err := BuildTradeSampleWindows(split, tradeSimulationFixture(split.DatasetFingerprint, trades...))
	if err != nil {
		t.Fatalf("build trade sample windows: %v", err)
	}
	if len(windows) != 3 {
		t.Fatalf("window count = %d, want 3", len(windows))
	}

	// The builder returns windows in stable SampleID order, not partition order.
	// Assert the semantic association by sample identity rather than slice index.
	wantPartitions := map[string]PartitionName{
		"candidate-train":      PartitionTrain,
		"candidate-validation": PartitionValidation,
		"candidate-test":       PartitionTest,
	}
	seen := make(map[string]bool, len(windows))
	for _, window := range windows {
		expected, exists := wantPartitions[window.SampleID]
		if !exists {
			t.Errorf("unexpected sample ID %q", window.SampleID)
			continue
		}
		seen[window.SampleID] = true
		if window.Partition != expected {
			t.Errorf("sample %q partition = %q, want %q", window.SampleID, window.Partition, expected)
		}
		if window.SampleID == "" || !window.OutcomeRange.Start.Before(window.OutcomeRange.End) {
			t.Errorf("sample %q has incomplete sample/outcome identity: %+v", window.SampleID, window)
		}
	}
	for sampleID := range wantPartitions {
		if !seen[sampleID] {
			t.Errorf("missing sample %q", sampleID)
		}
	}

	validation, err := ValidateSampleWindows(split, windows)
	if err != nil {
		t.Fatalf("validate built windows: %v", err)
	}
	if len(validation.Accepted) != 3 || len(validation.Rejected) != 0 {
		t.Fatalf("accepted/rejected = %d/%d, want 3/0", len(validation.Accepted), len(validation.Rejected))
	}
}

func TestBuildTradeSampleWindowsPreservesPurgeAndEmbargoRejections(t *testing.T) {
	split := leakageSafeFixture(t)
	validationSource := split.Partitions[1].SourceRange
	availableAt := validationSource.Start.Add(time.Hour) // inside embargoed head
	trade := tradeSampleFixture("candidate-embargoed", availableAt,
		availableAt.Add(time.Hour), availableAt.Add(2*time.Hour))

	windows, err := BuildTradeSampleWindows(split, tradeSimulationFixture(split.DatasetFingerprint, trade))
	if err != nil {
		t.Fatalf("builder must retain source-partition sample: %v", err)
	}
	if len(windows) != 1 || windows[0].Partition != PartitionValidation {
		t.Fatalf("expected validation source assignment, got %+v", windows)
	}
	validation, err := ValidateSampleWindows(split, windows)
	if err != nil {
		t.Fatalf("validate embargoed sample: %v", err)
	}
	if len(validation.Accepted) != 0 || len(validation.Rejected) != 1 {
		t.Fatalf("embargoed sample must remain explicitly rejected: %+v", validation)
	}
}

func TestBuildTradeSampleWindowsFailsClosedOnIdentityAndProvenanceGaps(t *testing.T) {
	split := leakageSafeFixture(t)
	usable := split.Partitions[0].UsableRange
	availableAt := usable.Start.Add(2 * time.Hour)
	valid := tradeSampleFixture("candidate-a", availableAt, availableAt.Add(time.Hour), availableAt.Add(2*time.Hour))

	tests := []struct {
		name        string
		fingerprint string
		trades      []backtest.TradeRecord
	}{
		{name: "dataset mismatch", fingerprint: strings.Repeat("b", 64), trades: []backtest.TradeRecord{valid}},
		{name: "missing provenance", fingerprint: split.DatasetFingerprint, trades: []backtest.TradeRecord{func() backtest.TradeRecord {
			v := valid
			v.FeatureRangeStart = time.Time{}
			v.FeatureRangeEnd = time.Time{}
			v.AvailableAt = time.Time{}
			return v
		}()}},
		{name: "duplicate candidate", fingerprint: split.DatasetFingerprint, trades: []backtest.TradeRecord{valid, func() backtest.TradeRecord { v := valid; v.TradeID = "trade-duplicate"; return v }()}},
		{name: "availability outside source", fingerprint: split.DatasetFingerprint, trades: []backtest.TradeRecord{tradeSampleFixture("candidate-outside", split.Partitions[2].SourceRange.End, split.Partitions[2].SourceRange.End.Add(time.Hour), split.Partitions[2].SourceRange.End.Add(2*time.Hour))}},
		{name: "no trades", fingerprint: split.DatasetFingerprint, trades: nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := BuildTradeSampleWindows(split, tradeSimulationFixture(test.fingerprint, test.trades...))
			if err == nil {
				t.Fatal("expected fail-closed error")
			}
		})
	}
}
