package experiment

import (
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func splitScope(instrument, timeframe string) backtest.InstrumentScope {
	return backtest.InstrumentScope{
		InstrumentID: instrument,
		VenueID:      "binance",
		MarketType:   "spot",
		Timeframe:    timeframe,
	}
}

func splitRange(start time.Time, hours int) backtest.EvaluationRange {
	return backtest.EvaluationRange{Start: start.UTC(), End: start.UTC().Add(time.Duration(hours) * time.Hour)}
}

func TestBuildChronologicalSplitPartitionsContiguousRangesAndCounts(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	scopes := []backtest.InstrumentScope{splitScope("BTCUSDT", "1h"), splitScope("ETHUSDT", "4h")}
	split, err := BuildChronologicalSplit(strings.Repeat("a", 64), splitRange(start, 400), scopes, DefaultSplitRatios())
	if err != nil {
		t.Fatalf("build chronological split: %v", err)
	}
	if split.SchemaVersion != ChronologicalSplitSchemaVersion || split.Fingerprint == "" {
		t.Fatalf("split identity is incomplete: %+v", split)
	}
	if len(split.Partitions) != 3 {
		t.Fatalf("partition count = %d, want 3", len(split.Partitions))
	}

	wantNames := []PartitionName{PartitionTrain, PartitionValidation, PartitionTest}
	wantBTC := []int64{280, 60, 60}
	wantETH := []int64{70, 15, 15}
	for i, partition := range split.Partitions {
		if partition.Name != wantNames[i] {
			t.Fatalf("partition %d name = %q, want %q", i, partition.Name, wantNames[i])
		}
		if partition.Range.Start.IsZero() || partition.Range.End.IsZero() || !partition.Range.Start.Before(partition.Range.End) {
			t.Fatalf("partition %s has invalid range: %+v", partition.Name, partition.Range)
		}
		if len(partition.ScopeCandleCounts) != 2 {
			t.Fatalf("partition %s scope count rows = %d, want 2", partition.Name, len(partition.ScopeCandleCounts))
		}
		if partition.ScopeCandleCounts[0].Count != wantBTC[i] || partition.ScopeCandleCounts[1].Count != wantETH[i] {
			t.Fatalf("partition %s per-scope counts = %+v", partition.Name, partition.ScopeCandleCounts)
		}
		if partition.CandleCount != wantBTC[i]+wantETH[i] {
			t.Fatalf("partition %s total candle count = %d", partition.Name, partition.CandleCount)
		}
	}
	if !split.Partitions[0].Range.Start.Equal(split.SourceRange.Start) ||
		!split.Partitions[0].Range.End.Equal(split.Partitions[1].Range.Start) ||
		!split.Partitions[1].Range.End.Equal(split.Partitions[2].Range.Start) ||
		!split.Partitions[2].Range.End.Equal(split.SourceRange.End) {
		t.Fatal("partitions are not contiguous and exhaustive over the source range")
	}
}

func TestBuildChronologicalSplitIsDeterministicAcrossScopeOrder(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	scopes := []backtest.InstrumentScope{splitScope("BTCUSDT", "1h"), splitScope("ETHUSDT", "4h")}
	first, err := BuildChronologicalSplit(strings.Repeat("b", 64), splitRange(start, 400), scopes, DefaultSplitRatios())
	if err != nil {
		t.Fatal(err)
	}
	second, err := BuildChronologicalSplit(strings.Repeat("b", 64), splitRange(start, 400), []backtest.InstrumentScope{scopes[1], scopes[0]}, DefaultSplitRatios())
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint != second.Fingerprint {
		t.Fatalf("scope order changed split fingerprint: %s != %s", first.Fingerprint, second.Fingerprint)
	}
}

func TestBuildChronologicalSplitUsesAllRemainingBarsForTest(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	ratios := SplitRatios{TrainBPS: 3333, ValidationBPS: 3333, TestBPS: 3334}
	split, err := BuildChronologicalSplit(strings.Repeat("c", 64), splitRange(start, 101), []backtest.InstrumentScope{splitScope("BTCUSDT", "1h")}, ratios)
	if err != nil {
		t.Fatal(err)
	}
	counts := []int64{
		split.Partitions[0].CandleCount,
		split.Partitions[1].CandleCount,
		split.Partitions[2].CandleCount,
	}
	if counts[0] != 33 || counts[1] != 33 || counts[2] != 35 {
		t.Fatalf("floor/remainder allocation = %v, want [33 33 35]", counts)
	}
}

func TestBuildChronologicalSplitSupportsWeeklyTimeframeAlignment(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC) // Monday UTC.
	split, err := BuildChronologicalSplit(
		strings.Repeat("d", 64),
		backtest.EvaluationRange{Start: start, End: start.Add(10 * 7 * 24 * time.Hour)},
		[]backtest.InstrumentScope{splitScope("BTCUSDT", "1w")},
		DefaultSplitRatios(),
	)
	if err != nil {
		t.Fatalf("build weekly split: %v", err)
	}
	if split.Partitions[0].CandleCount != 7 || split.Partitions[1].CandleCount != 1 || split.Partitions[2].CandleCount != 2 {
		t.Fatalf("weekly partition counts = [%d %d %d], want [7 1 2]",
			split.Partitions[0].CandleCount, split.Partitions[1].CandleCount, split.Partitions[2].CandleCount)
	}
}

func TestBuildChronologicalSplitRejectsInvalidInputs(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	validScopes := []backtest.InstrumentScope{splitScope("BTCUSDT", "1h")}
	validRange := splitRange(start, 400)
	validFingerprint := strings.Repeat("e", 64)

	tests := []struct {
		name        string
		fingerprint string
		rangeValue  backtest.EvaluationRange
		scopes      []backtest.InstrumentScope
		ratios      SplitRatios
	}{
		{"invalid fingerprint", "not-a-digest", validRange, validScopes, DefaultSplitRatios()},
		{"empty scopes", validFingerprint, validRange, nil, DefaultSplitRatios()},
		{"duplicate scopes", validFingerprint, validRange, []backtest.InstrumentScope{validScopes[0], validScopes[0]}, DefaultSplitRatios()},
		{"duplicate instrument timeframe", validFingerprint, validRange, []backtest.InstrumentScope{validScopes[0], {InstrumentID: "BTCUSDT", VenueID: "other-venue", MarketType: "spot", Timeframe: "1h"}}, DefaultSplitRatios()},
		{"invalid ratios", validFingerprint, validRange, validScopes, SplitRatios{TrainBPS: 7000, ValidationBPS: 1500, TestBPS: 1000}},
		{"zero ratio", validFingerprint, validRange, validScopes, SplitRatios{TrainBPS: 8500, ValidationBPS: 1500}},
		{"unaligned start", validFingerprint, backtest.EvaluationRange{Start: start.Add(time.Minute), End: validRange.End}, validScopes, DefaultSplitRatios()},
		{"too few intervals", validFingerprint, splitRange(start, 2), validScopes, DefaultSplitRatios()},
		{"ratio rounds to empty partition", validFingerprint, splitRange(start, 3), validScopes, SplitRatios{TrainBPS: 9998, ValidationBPS: 1, TestBPS: 1}},
		{"unsupported timeframe", validFingerprint, validRange, []backtest.InstrumentScope{splitScope("BTCUSDT", "1s")}, DefaultSplitRatios()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := BuildChronologicalSplit(test.fingerprint, test.rangeValue, test.scopes, test.ratios); err == nil {
				t.Fatal("expected invalid split input to be rejected")
			}
		})
	}
}

func TestBuildChronologicalSplitRejectsIncompatibleWeeklyBoundaries(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	rangeValue := backtest.EvaluationRange{Start: start, End: start.Add(10 * 7 * 24 * time.Hour)}
	scopes := []backtest.InstrumentScope{splitScope("BTCUSDT", "1w"), splitScope("ETHUSDT", "3d")}
	if _, err := BuildChronologicalSplit(strings.Repeat("f", 64), rangeValue, scopes, DefaultSplitRatios()); err == nil {
		t.Fatal("incompatible weekly and three-day alignment was accepted")
	}
}
