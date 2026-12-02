package marketdata

import (
	"fmt"
	"math/big"
	"strings"
	"time"
)

type QualitySeverity string

const (
	QualitySeverityWarning QualitySeverity = "warning"
	QualitySeverityError   QualitySeverity = "error"
)

type QualityIssue struct {
	Code         string
	Severity     QualitySeverity
	Message      string
	CandleIndex  int
	MissingCount int64
}

type QualityReport struct {
	ValidCandles     int
	SuspectCandles   int
	RejectedCandles  int
	MissingIntervals int64
	Issues           []QualityIssue
}

func (r *QualityReport) merge(other QualityReport, page int) {
	r.ValidCandles += other.ValidCandles
	r.SuspectCandles += other.SuspectCandles
	r.RejectedCandles += other.RejectedCandles
	r.MissingIntervals += other.MissingIntervals
	for _, issue := range other.Issues {
		issue.Message = fmt.Sprintf("page %d: %s", page, issue.Message)
		r.Issues = append(r.Issues, issue)
	}
}

func (r QualityReport) HasErrors() bool {
	for _, issue := range r.Issues {
		if issue.Severity == QualitySeverityError {
			return true
		}
	}
	return false
}

// ValidateCandleBatch performs deterministic structural checks without applying
// statistical anomaly thresholds. Market gaps are warnings, not automatic failures.
func ValidateCandleBatch(candles []Candle) QualityReport {
	report := QualityReport{Issues: make([]QualityIssue, 0)}
	if len(candles) == 0 {
		return report
	}

	interval := candles[0].IntervalSeconds
	for i, candle := range candles {
		issues := validateCandleQuality(candle)
		if candle.IntervalSeconds != interval {
			issues = append(issues, QualityIssue{
				Code: "mixed_interval", Severity: QualitySeverityError,
				Message: "batch contains candles with different interval lengths",
			})
		}
		if i > 0 {
			previous := candles[i-1]
			if !candle.OpenTime.After(previous.OpenTime) {
				issues = append(issues, QualityIssue{
					Code: "duplicate_or_out_of_order", Severity: QualitySeverityError,
					Message: "candle open times must be strictly increasing",
				})
			} else if interval > 0 && candle.IntervalSeconds == interval {
				deltaSeconds := candle.OpenTime.Unix() - previous.OpenTime.Unix()
				if deltaSeconds > interval && deltaSeconds%interval == 0 {
					missing := deltaSeconds/interval - 1
					report.MissingIntervals += missing
					issues = append(issues, QualityIssue{
						Code: "missing_intervals", Severity: QualitySeverityWarning,
						Message: fmt.Sprintf("detected %d missing candle intervals", missing),
						MissingCount: missing,
					})
				}
			}
		}

		hasError, hasWarning := false, false
		for _, issue := range issues {
			issue.CandleIndex = i
			if issue.Severity == QualitySeverityError {
				hasError = true
			} else {
				hasWarning = true
			}
			report.Issues = append(report.Issues, issue)
		}
		switch {
		case hasError || candle.QualityStatus == "rejected":
			report.RejectedCandles++
		case hasWarning || candle.QualityStatus == "suspect":
			report.SuspectCandles++
		default:
			report.ValidCandles++
		}
	}
	return report
}

func validateCandleQuality(c Candle) []QualityIssue {
	issues := make([]QualityIssue, 0)
	add := func(code string, severity QualitySeverity, message string) {
		issues = append(issues, QualityIssue{Code: code, Severity: severity, Message: message})
	}

	if err := ValidateCandle(c); err != nil {
		add("invalid_candle_contract", QualitySeverityError, err.Error())
		return issues
	}
	if c.OpenTime.Nanosecond() != 0 || c.OpenTime.Unix()%c.IntervalSeconds != 0 {
		add("unaligned_open_time", QualitySeverityError, "candle open time is not aligned to its interval boundary")
	}

	values := []struct {
		name  string
		value string
	}{
		{name: "open", value: c.Open},
		{name: "high", value: c.High},
		{name: "low", value: c.Low},
		{name: "close", value: c.Close},
		{name: "volume", value: c.Volume},
	}
	if c.QuoteVolume != nil {
		values = append(values, struct {
			name  string
			value string
		}{name: "quote_volume", value: *c.QuoteVolume})
	}

	parsed := make(map[string]*big.Rat, len(values))
	for _, value := range values {
		number, ok := new(big.Rat).SetString(strings.TrimSpace(value.value))
		if !ok {
			add("invalid_numeric_value", QualitySeverityError, fmt.Sprintf("%s is not a valid decimal number", value.name))
			continue
		}
		if number.Sign() < 0 {
			add("negative_numeric_value", QualitySeverityError, fmt.Sprintf("%s must not be negative", value.name))
		}
		parsed[value.name] = number
	}
	open, hasOpen := parsed["open"]
	high, hasHigh := parsed["high"]
	low, hasLow := parsed["low"]
	closeValue, hasClose := parsed["close"]
	if hasOpen && hasHigh && hasLow && hasClose {
		maxBody := open
		if closeValue.Cmp(maxBody) > 0 {
			maxBody = closeValue
		}
		minBody := open
		if closeValue.Cmp(minBody) < 0 {
			minBody = closeValue
		}
		if high.Cmp(maxBody) < 0 {
			add("high_below_body", QualitySeverityError, "high must be greater than or equal to open and close")
		}
		if low.Cmp(minBody) > 0 {
			add("low_above_body", QualitySeverityError, "low must be less than or equal to open and close")
		}
		if high.Cmp(low) < 0 {
			add("high_below_low", QualitySeverityError, "high must be greater than or equal to low")
		}
	}
	return issues
}
