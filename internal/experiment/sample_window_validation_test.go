package experiment

import (
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func leakageSafeFixture(t *testing.T) LeakageSafeSplit {
	t.Helper()
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	source, err := BuildChronologicalSplit(strings.Repeat("a", 64), splitRange(start, 400),
		[]backtest.InstrumentScope{splitScope("BTCUSDT", "1h")}, DefaultSplitRatios())
	if err != nil {
		t.Fatal(err)
	}
	split, err := ApplyPurgeEmbargo(source, PurgeEmbargoPolicy{
		PurgeDuration: time.Hour, EmbargoDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	return split
}

func sampleWindow(id string, partition PartitionName, featureStart, featureEnd, availableAt, outcomeStart, outcomeEnd time.Time) SampleWindow {
	return SampleWindow{
		SampleID: id, Partition: partition,
		FeatureRange: UTCInterval{Start: featureStart, End: featureEnd},
		AvailableAt:  availableAt,
		OutcomeRange: UTCInterval{Start: outcomeStart, End: outcomeEnd},
	}
}

func TestValidateSampleWindowsAcceptsOnlyContainedFeatureAndOutcomeIntervals(t *testing.T) {
	split := leakageSafeFixture(t)
	train := split.Partitions[0].UsableRange
	validation := split.Partitions[1].UsableRange
	test := split.Partitions[2].UsableRange

	samples := []SampleWindow{
		sampleWindow("train-valid", PartitionTrain,
			train.Start.Add(time.Hour), train.Start.Add(2*time.Hour), train.Start.Add(2*time.Hour),
			train.Start.Add(2*time.Hour), train.Start.Add(3*time.Hour)),
		sampleWindow("validation-valid", PartitionValidation,
			validation.Start, validation.Start.Add(time.Hour), validation.Start.Add(time.Hour),
			validation.Start.Add(time.Hour), validation.Start.Add(2*time.Hour)),
		sampleWindow("test-valid", PartitionTest,
			test.Start, test.Start.Add(time.Hour), test.Start.Add(time.Hour),
			test.Start.Add(time.Hour), test.Start.Add(2*time.Hour)),
		sampleWindow("train-crosses-purge", PartitionTrain,
			train.End.Add(-2*time.Hour), train.End, train.End,
			train.End, train.End.Add(time.Hour)),
		sampleWindow("validation-crosses-test-boundary", PartitionValidation,
			validation.End.Add(-2*time.Hour), validation.End.Add(-time.Hour), validation.End.Add(-time.Hour),
			validation.End.Add(-time.Hour), validation.End.Add(time.Hour)),
		sampleWindow("test-outcome-before-decision", PartitionTest,
			test.Start, test.Start.Add(time.Hour), test.Start.Add(time.Hour),
			test.Start.Add(-time.Hour), test.Start.Add(time.Hour)),
	}
	result, err := ValidateSampleWindows(split, samples)
	if err != nil {
		t.Fatalf("validate sample windows: %v", err)
	}
	if len(result.Accepted) != 3 || len(result.Rejected) != 3 {
		t.Fatalf("accepted/rejected = %d/%d, want 3/3", len(result.Accepted), len(result.Rejected))
	}
	if result.Fingerprint == "" || result.DatasetFingerprint != split.DatasetFingerprint || result.LeakageSplit != split.Fingerprint {
		t.Fatalf("validation identity is incomplete: %+v", result)
	}
	for _, count := range result.Counts {
		if count.Accepted != 1 || count.Rejected != 1 {
			t.Errorf("partition counts = %+v, want one accepted and one rejected", count)
		}
	}
}

func TestValidateSampleWindowsRejectsMalformedBatch(t *testing.T) {
	split := leakageSafeFixture(t)
	train := split.Partitions[0].UsableRange
	valid := sampleWindow("duplicate", PartitionTrain,
		train.Start, train.Start.Add(time.Hour), train.Start.Add(time.Hour),
		train.Start.Add(time.Hour), train.Start.Add(2*time.Hour))
	tests := []struct {
		name    string
		samples []SampleWindow
	}{
		{"duplicate IDs", []SampleWindow{valid, valid}},
		{"blank ID", []SampleWindow{{Partition: PartitionTrain}}},
		{"unknown partition", []SampleWindow{func() SampleWindow { v := valid; v.SampleID = "unknown"; v.Partition = "test-set"; return v }()}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := ValidateSampleWindows(split, test.samples); err == nil {
				t.Fatal("expected malformed batch to fail closed")
			}
		})
	}
}

func TestValidateSampleWindowsRejectsTamperedSplitAndNonUTCWindow(t *testing.T) {
	split := leakageSafeFixture(t)
	train := split.Partitions[0].UsableRange
	valid := sampleWindow("non-utc", PartitionTrain,
		train.Start, train.Start.Add(time.Hour), train.Start.Add(time.Hour),
		train.Start.Add(time.Hour), train.Start.Add(2*time.Hour))
	nonUTC := time.FixedZone("UTC+7", 7*60*60)
	valid.AvailableAt = train.Start.In(nonUTC).Add(time.Hour)
	if _, err := ValidateSampleWindows(split, []SampleWindow{valid}); err != nil {
		t.Fatalf("batch should return a per-sample rejection, not fail: %v", err)
	}

	tampered := split
	tampered.Partitions = append([]LeakageSafePartition(nil), split.Partitions...)
	tampered.Partitions[0].UsableRange.End = tampered.Partitions[0].UsableRange.End.Add(time.Hour)
	if _, err := ValidateSampleWindows(tampered, []SampleWindow{valid}); err == nil {
		t.Fatal("tampered leakage-safe split must be rejected")
	}
}

func TestValidateSampleWindowsFingerprintIsOrderIndependent(t *testing.T) {
	split := leakageSafeFixture(t)
	train := split.Partitions[0].UsableRange
	first := sampleWindow("a", PartitionTrain, train.Start, train.Start.Add(time.Hour), train.Start.Add(time.Hour),
		train.Start.Add(time.Hour), train.Start.Add(2*time.Hour))
	second := sampleWindow("b", PartitionTrain, train.Start.Add(time.Hour), train.Start.Add(2*time.Hour), train.Start.Add(2*time.Hour),
		train.Start.Add(2*time.Hour), train.Start.Add(3*time.Hour))
	one, err := ValidateSampleWindows(split, []SampleWindow{first, second})
	if err != nil {
		t.Fatal(err)
	}
	two, err := ValidateSampleWindows(split, []SampleWindow{second, first})
	if err != nil {
		t.Fatal(err)
	}
	if one.Fingerprint != two.Fingerprint {
		t.Fatalf("input order changed fingerprint: %s != %s", one.Fingerprint, two.Fingerprint)
	}
}


func TestValidateSampleWindowsAcceptsExplicitZeroSampleResult(t *testing.T) {
	split := leakageSafeFixture(t)
	result, err := ValidateSampleWindows(split, nil)
	if err != nil {
		t.Fatalf("validate explicit zero-sample result: %v", err)
	}
	if len(result.Accepted) != 0 || len(result.Rejected) != 0 {
		t.Fatalf("zero-sample validation contains samples: %+v", result)
	}
	if len(result.Counts) != 3 || result.Fingerprint == "" ||
		result.DatasetFingerprint != split.DatasetFingerprint ||
		result.LeakageSplit != split.Fingerprint {
		t.Fatalf("zero-sample validation identity is incomplete: %+v", result)
	}
	for _, count := range result.Counts {
		if count.Accepted != 0 || count.Rejected != 0 {
			t.Fatalf("zero-sample partition count is not zero: %+v", count)
		}
	}
}

func TestBuildTradeSampleWindowsAcceptsSimulationWithoutRealizedTrades(t *testing.T) {
	split := leakageSafeFixture(t)
	simulation := partitionEvidenceSimulationFixture(split.DatasetFingerprint)
	windows, err := BuildTradeSampleWindows(split, simulation)
	if err != nil {
		t.Fatalf("build zero-trade sample windows: %v", err)
	}
	if len(windows) != 0 {
		t.Fatalf("zero-trade simulation produced %d sample windows", len(windows))
	}
}
