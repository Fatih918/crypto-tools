package marketdata

import (
	"testing"
	"time"
)

func TestValidateCandleBatchReportsValidAndMissingIntervals(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	candles := []Candle{
		validTestCandle(start),
		validTestCandle(start.Add(3 * time.Minute)),
	}
	report := ValidateCandleBatch(candles)
	if report.ValidCandles != 1 || report.SuspectCandles != 1 || report.RejectedCandles != 0 {
		t.Fatalf("unexpected quality counts: %+v", report)
	}
	if report.MissingIntervals != 2 {
		t.Fatalf("MissingIntervals = %d, want 2", report.MissingIntervals)
	}
	if len(report.Issues) != 1 || report.Issues[0].Code != "missing_intervals" {
		t.Fatalf("unexpected issues: %+v", report.Issues)
	}
	if report.HasErrors() {
		t.Fatalf("gap warning must not be a hard error: %+v", report.Issues)
	}
}

func TestValidateCandleBatchRejectsMalformedValuesAndUnalignedTime(t *testing.T) {
	candle := validTestCandle(time.Date(2026, 1, 1, 0, 0, 30, 0, time.UTC))
	candle.High = "not-a-number"
	report := ValidateCandleBatch([]Candle{candle})
	if report.RejectedCandles != 1 || !report.HasErrors() {
		t.Fatalf("expected rejected candle with errors, got %+v", report)
	}
	codes := map[string]bool{}
	for _, issue := range report.Issues {
		codes[issue.Code] = true
	}
	if !codes["invalid_numeric_value"] || !codes["unaligned_open_time"] {
		t.Fatalf("missing expected quality issues: %+v", report.Issues)
	}
}

func TestValidateCandleBatchRejectsDuplicateAndOutOfOrderCandles(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	report := ValidateCandleBatch([]Candle{
		validTestCandle(start),
		validTestCandle(start),
	})
	if report.RejectedCandles != 1 || !report.HasErrors() {
		t.Fatalf("expected duplicate timestamp rejection, got %+v", report)
	}
	if report.Issues[len(report.Issues)-1].Code != "duplicate_or_out_of_order" {
		t.Fatalf("unexpected issues: %+v", report.Issues)
	}
}

func TestValidateCandleBatchUsesExactDecimalComparisons(t *testing.T) {
	candle := validTestCandle(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	candle.Open = "100.000000000000000001"
	candle.Close = "100.000000000000000002"
	candle.High = "100.000000000000000002"
	candle.Low = "100.000000000000000001"
	report := ValidateCandleBatch([]Candle{candle})
	if report.ValidCandles != 1 || report.HasErrors() {
		t.Fatalf("valid high precision decimals were rejected: %+v", report)
	}
}

func TestValidateCandleBatchRejectsMixedIntervals(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	first := validTestCandle(start)
	second := validTestCandle(start.Add(time.Minute))
	second.IntervalSeconds = 120
	second.CloseTime = second.OpenTime.Add(2 * time.Minute)
	report := ValidateCandleBatch([]Candle{first, second})
	if report.RejectedCandles != 1 || !report.HasErrors() {
		t.Fatalf("expected mixed interval rejection, got %+v", report)
	}
}
