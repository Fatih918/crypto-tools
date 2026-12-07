package indicators

import (
	"math"
	"strings"
	"testing"
	"time"
)

func validCandles() []Candle {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return []Candle{
		{OpenTime: start, Open: 10, High: 12, Low: 9, Close: 11, Volume: 100, IsFinal: true, QualityStatus: "valid"},
		{OpenTime: start.Add(time.Hour), Open: 11, High: 13, Low: 10, Close: 12, Volume: 110, IsFinal: true, QualityStatus: "valid"},
	}
}

func TestValidateCandles(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func([]Candle) []Candle
		interval time.Duration
		wantErr  string
	}{
		{name: "valid contiguous series", mutate: func(v []Candle) []Candle { return v }, interval: time.Hour},
		{name: "empty", mutate: func([]Candle) []Candle { return nil }, interval: time.Hour, wantErr: "at least one candle"},
		{name: "invalid interval", mutate: func(v []Candle) []Candle { return v }, interval: 0, wantErr: "interval must be positive"},
		{name: "duplicate timestamp", mutate: func(v []Candle) []Candle { v[1].OpenTime = v[0].OpenTime; return v }, interval: time.Hour, wantErr: "strictly increasing"},
		{name: "gap", mutate: func(v []Candle) []Candle { v[1].OpenTime = v[1].OpenTime.Add(time.Hour); return v }, interval: time.Hour, wantErr: "gap detected"},
		{name: "provisional", mutate: func(v []Candle) []Candle { v[0].IsFinal = false; return v }, interval: time.Hour, wantErr: "provisional"},
		{name: "suspect quality", mutate: func(v []Candle) []Candle { v[0].QualityStatus = "suspect"; return v }, interval: time.Hour, wantErr: "quality status"},
		{name: "non-positive price", mutate: func(v []Candle) []Candle { v[0].Close = 0; return v }, interval: time.Hour, wantErr: "finite and positive"},
		{name: "non-finite volume", mutate: func(v []Candle) []Candle { v[0].Volume = math.Inf(1); return v }, interval: time.Hour, wantErr: "finite and non-negative"},
		{name: "inconsistent OHLC", mutate: func(v []Candle) []Candle { v[0].High = 8; return v }, interval: time.Hour, wantErr: "OHLC range"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateCandles(tt.mutate(validCandles()), tt.interval)
			if tt.wantErr == "" && err != nil {
				t.Fatalf("ValidateCandles() error = %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("ValidateCandles() error = %v, want substring %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidateCandlesRejectsNonUTCTimestamp(t *testing.T) {
	candles := validCandles()
	candles[0].OpenTime = candles[0].OpenTime.In(time.FixedZone("UTC+7", 7*60*60))
	if err := ValidateCandles(candles, time.Hour); err == nil || !strings.Contains(err.Error(), "must be UTC") {
		t.Fatalf("ValidateCandles() error = %v, want UTC error", err)
	}
}

func TestIndicatorSeriesValidate(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	valid := IndicatorSeries{
		Indicator:  "sma",
		Version:    ContractVersion,
		Parameters: map[string]int{"period": 2},
		Points: []IndicatorPoint{
			{OpenTime: start, Status: PointWarmup, Values: map[string]float64{}},
			{OpenTime: start.Add(time.Hour), Status: PointReady, Values: map[string]float64{"value": 10.5}},
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	tests := []struct {
		name    string
		mutate  func(*IndicatorSeries)
		wantErr string
	}{
		{name: "missing name", mutate: func(s *IndicatorSeries) { s.Indicator = " " }, wantErr: "name is required"},
		{name: "unknown version", mutate: func(s *IndicatorSeries) { s.Version = "2" }, wantErr: "unsupported"},
		{name: "empty points", mutate: func(s *IndicatorSeries) { s.Points = nil }, wantErr: "must contain points"},
		{name: "warmup with value", mutate: func(s *IndicatorSeries) { s.Points[0].Values = map[string]float64{"value": 1} }, wantErr: "warmup"},
		{name: "ready without value", mutate: func(s *IndicatorSeries) { s.Points[1].Values = nil }, wantErr: "ready point"},
		{name: "non-finite result", mutate: func(s *IndicatorSeries) { s.Points[1].Values["value"] = math.NaN() }, wantErr: "must be finite"},
		{name: "duplicate output timestamp", mutate: func(s *IndicatorSeries) { s.Points[1].OpenTime = s.Points[0].OpenTime }, wantErr: "strictly increasing"},
		{name: "unknown status", mutate: func(s *IndicatorSeries) { s.Points[0].Status = "missing" }, wantErr: "unsupported status"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			series := valid
			series.Points = append([]IndicatorPoint(nil), valid.Points...)
			series.Points[0].Values = map[string]float64{}
			series.Points[1].Values = map[string]float64{"value": 10.5}
			tt.mutate(&series)
			err := series.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Validate() error = %v, want substring %q", err, tt.wantErr)
			}
		})
	}
}
