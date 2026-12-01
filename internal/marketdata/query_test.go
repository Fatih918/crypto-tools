package marketdata

import (
	"testing"
	"time"
)

func TestCandleQueryValidate(t *testing.T) {
	valid := CandleQuery{
		ProviderID: "provider", InstrumentID: "instrument", Timeframe: "1m",
		From: time.Unix(0, 0).UTC(), To: time.Unix(600, 0).UTC(),
	}
	tests := []struct {
		name    string
		edit    func(*CandleQuery)
		wantErr bool
	}{
		{name: "default limit", edit: func(*CandleQuery) {}},
		{name: "minimum limit", edit: func(q *CandleQuery) { q.Limit = 1 }},
		{name: "maximum limit", edit: func(q *CandleQuery) { q.Limit = MaxCandleQueryLimit }},
		{name: "missing provider", edit: func(q *CandleQuery) { q.ProviderID = "" }, wantErr: true},
		{name: "missing instrument", edit: func(q *CandleQuery) { q.InstrumentID = "" }, wantErr: true},
		{name: "missing timeframe", edit: func(q *CandleQuery) { q.Timeframe = "" }, wantErr: true},
		{name: "empty range", edit: func(q *CandleQuery) { q.To = q.From }, wantErr: true},
		{name: "reversed range", edit: func(q *CandleQuery) { q.From, q.To = q.To, q.From }, wantErr: true},
		{name: "negative limit", edit: func(q *CandleQuery) { q.Limit = -1 }, wantErr: true},
		{name: "oversized limit", edit: func(q *CandleQuery) { q.Limit = MaxCandleQueryLimit + 1 }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			query := valid
			tt.edit(&query)
			err := query.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestGapScanBounds(t *testing.T) {
	from := time.Unix(0, 0).UTC()
	tests := []struct {
		name            string
		intervalSeconds int64
		to              time.Time
		wantErr         bool
	}{
		{name: "valid one minute range", intervalSeconds: 60, to: from.Add(5 * time.Minute)},
		{name: "zero interval", intervalSeconds: 0, to: from.Add(time.Minute), wantErr: true},
		{name: "unaligned start", intervalSeconds: 60, to: from.Add(5 * time.Minute).Add(time.Second), wantErr: true},
		{name: "unaligned end", intervalSeconds: 60, to: from.Add(5*time.Minute + time.Second), wantErr: true},
		{name: "too many intervals", intervalSeconds: 1, to: from.Add(time.Duration(MaxGapScanIntervals+1) * time.Second), wantErr: true},
		{name: "empty range", intervalSeconds: 60, to: from, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateGapScan("provider", "instrument", "1m", tt.intervalSeconds, from, tt.to)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateGapScan() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
