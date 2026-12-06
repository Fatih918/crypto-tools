package intelligence

import (
	"fmt"
	"math/big"
	"strings"
)

// LiquidityMetrics summarizes venue-reported candle activity over a validated
// observation window. Totals are exposed only when the entire expected window
// is represented by valid candles with the relevant observation.
type LiquidityMetrics struct {
	ExpectedIntervals          int64
	ObservedIntervals          int64
	MissingIntervals           int64
	ValidCandles               int64
	SuspectCandles             int64
	QuoteVolumeObservedCandles int64
	QuoteVolumeMissingCandles  int64
	TradeCountObservedCandles  int64
	TradeCountMissingCandles   int64
	QuoteTurnover              string
	QuoteTurnoverComplete      bool
	TradeCountTotal            string
	TradeCountComplete         bool
}

// CalculateLiquidityMetrics derives deterministic activity metrics. Suspect
// candles are counted and their missing fields are reported, but they are
// excluded from trusted totals. Missing intervals or fields make totals
// incomplete; missing observations are never treated as zero.
func CalculateLiquidityMetrics(window LiquidityWindow) (LiquidityMetrics, error) {
	var metrics LiquidityMetrics
	if err := window.Validate(); err != nil {
		return metrics, err
	}
	expected, err := window.ExpectedIntervals()
	if err != nil {
		return metrics, err
	}
	metrics.ExpectedIntervals = expected
	metrics.ObservedIntervals = int64(len(window.Candles))
	metrics.MissingIntervals = expected - metrics.ObservedIntervals

	quoteTotal := new(big.Rat)
	tradeTotal := new(big.Int)
	maxScale := 0
	quoteComplete := metrics.MissingIntervals == 0
	tradesComplete := metrics.MissingIntervals == 0

	for index, candle := range window.Candles {
		switch candle.QualityStatus {
		case "valid":
			metrics.ValidCandles++
		case "suspect":
			metrics.SuspectCandles++
			quoteComplete = false
			tradesComplete = false
		}

		if candle.QuoteVolume == nil {
			metrics.QuoteVolumeMissingCandles++
			quoteComplete = false
		} else if candle.QualityStatus == "valid" {
			value, scale, parseErr := parseNonNegativeDecimal(*candle.QuoteVolume)
			if parseErr != nil {
				return LiquidityMetrics{}, fmt.Errorf("candle %d quote volume: %w", index, parseErr)
			}
			metrics.QuoteVolumeObservedCandles++
			quoteTotal.Add(quoteTotal, value)
			if scale > maxScale {
				maxScale = scale
			}
		} else {
			// The source value exists, but suspect data is not included in the
			// trusted quote-volume observation count or turnover.
			metrics.QuoteVolumeObservedCandles++
		}

		if candle.TradeCount == nil {
			metrics.TradeCountMissingCandles++
			tradesComplete = false
		} else if candle.QualityStatus == "valid" {
			metrics.TradeCountObservedCandles++
			tradeTotal.Add(tradeTotal, big.NewInt(*candle.TradeCount))
		} else {
			metrics.TradeCountObservedCandles++
		}
	}

	if quoteComplete && metrics.ValidCandles == expected {
		metrics.QuoteTurnover = formatExactDecimal(quoteTotal, maxScale)
		metrics.QuoteTurnoverComplete = true
	}
	if tradesComplete && metrics.ValidCandles == expected {
		metrics.TradeCountTotal = tradeTotal.String()
		metrics.TradeCountComplete = true
	}
	return metrics, nil
}

func parseNonNegativeDecimal(value string) (*big.Rat, int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, 0, fmt.Errorf("value must not be empty")
	}
	parts := strings.Split(value, ".")
	if len(parts) > 2 || parts[0] == "" {
		return nil, 0, fmt.Errorf("value %q is not a plain decimal", value)
	}
	for _, part := range parts {
		if part == "" && len(parts) == 2 {
			return nil, 0, fmt.Errorf("value %q is not a plain decimal", value)
		}
		for _, char := range part {
			if char < '0' || char > '9' {
				return nil, 0, fmt.Errorf("value %q is not a non-negative decimal", value)
			}
		}
	}
	scale := 0
	if len(parts) == 2 {
		scale = len(parts[1])
	}
	rational, ok := new(big.Rat).SetString(value)
	if !ok {
		return nil, 0, fmt.Errorf("value %q is not a valid decimal", value)
	}
	return rational, scale, nil
}

func formatExactDecimal(value *big.Rat, scale int) string {
	multiplier := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale)), nil)
	scaled := new(big.Int).Mul(value.Num(), multiplier)
	scaled.Quo(scaled, value.Denom())
	digits := scaled.String()
	if scale == 0 {
		return digits
	}
	for len(digits) <= scale {
		digits = "0" + digits
	}
	whole := digits[:len(digits)-scale]
	fraction := strings.TrimRight(digits[len(digits)-scale:], "0")
	if fraction == "" {
		return whole
	}
	return whole + "." + fraction
}
