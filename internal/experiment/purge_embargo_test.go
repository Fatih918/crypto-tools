package experiment

import (
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func TestApplyPurgeEmbargoCreatesConservativeUsableRanges(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	source, err := BuildChronologicalSplit(
		strings.Repeat("a", 64), splitRange(start, 400),
		[]backtest.InstrumentScope{splitScope("BTCUSDT", "1h"), splitScope("ETHUSDT", "4h")},
		DefaultSplitRatios(),
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err := ApplyPurgeEmbargo(source, PurgeEmbargoPolicy{
		PurgeDuration: 4 * time.Hour, EmbargoDuration: 4 * time.Hour,
	})
	if err != nil {
		t.Fatalf("apply purge/embargo: %v", err)
	}
	if result.Fingerprint == "" || result.SourceSplit != source.Fingerprint || result.DatasetFingerprint != source.DatasetFingerprint {
		t.Fatalf("leakage-safe split identity is incomplete: %+v", result)
	}
	wantCounts := []int64{276 + 69, 52 + 13, 56 + 14}
	for i, partition := range result.Partitions {
		if partition.CandleCount != wantCounts[i] {
			t.Errorf("partition %s candle count = %d, want %d", partition.Name, partition.CandleCount, wantCounts[i])
		}
		if !partition.UsableRange.Start.Before(partition.UsableRange.End) {
			t.Errorf("partition %s has empty usable range", partition.Name)
		}
	}
	if result.Partitions[0].PurgedRange == nil || result.Partitions[0].EmbargoedRange != nil {
		t.Fatal("train must have a purged tail and no leading embargo")
	}
	if result.Partitions[1].PurgedRange == nil || result.Partitions[1].EmbargoedRange == nil {
		t.Fatal("validation must have both leading embargo and purged tail")
	}
	if result.Partitions[2].PurgedRange != nil || result.Partitions[2].EmbargoedRange == nil {
		t.Fatal("test must have a leading embargo and no trailing purge")
	}
	if !result.Partitions[0].UsableRange.End.Equal(result.Partitions[0].PurgedRange.Start) ||
		!result.Partitions[1].UsableRange.Start.Equal(result.Partitions[1].EmbargoedRange.End) ||
		!result.Partitions[1].UsableRange.End.Equal(result.Partitions[1].PurgedRange.Start) {
		t.Fatal("purge/embargo exclusions do not match usable range boundaries")
	}
}

func TestApplyPurgeEmbargoRejectsInvalidPolicyAndSource(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	source, err := BuildChronologicalSplit(strings.Repeat("b", 64), splitRange(start, 400),
		[]backtest.InstrumentScope{splitScope("BTCUSDT", "1h")}, DefaultSplitRatios())
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		split  ChronologicalSplit
		policy PurgeEmbargoPolicy
	}{
		{"negative purge", source, PurgeEmbargoPolicy{PurgeDuration: -time.Hour}},
		{"unaligned purge", source, PurgeEmbargoPolicy{PurgeDuration: time.Minute}},
		{"unaligned embargo", source, PurgeEmbargoPolicy{EmbargoDuration: time.Minute}},
		{"purge empties train", source, PurgeEmbargoPolicy{PurgeDuration: 280 * time.Hour}},
		{"embargo empties validation", source, PurgeEmbargoPolicy{EmbargoDuration: 60 * time.Hour}},
		{"tampered split fingerprint", func() ChronologicalSplit { v := source; v.DatasetFingerprint = strings.Repeat("c", 64); return v }(), PurgeEmbargoPolicy{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := ApplyPurgeEmbargo(test.split, test.policy); err == nil {
				t.Fatal("expected invalid purge/embargo request to fail")
			}
		})
	}
}

func TestApplyPurgeEmbargoZeroPolicyPreservesSourceRanges(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	source, err := BuildChronologicalSplit(strings.Repeat("d", 64), splitRange(start, 400),
		[]backtest.InstrumentScope{splitScope("BTCUSDT", "1h")}, DefaultSplitRatios())
	if err != nil {
		t.Fatal(err)
	}
	result, err := ApplyPurgeEmbargo(source, PurgeEmbargoPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range source.Partitions {
		if !result.Partitions[i].UsableRange.Start.Equal(source.Partitions[i].Range.Start) ||
			!result.Partitions[i].UsableRange.End.Equal(source.Partitions[i].Range.End) {
			t.Fatalf("zero policy changed partition %s", source.Partitions[i].Name)
		}
	}
}
