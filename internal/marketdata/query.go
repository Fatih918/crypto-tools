package marketdata

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	DefaultCandleQueryLimit = 500
	MaxCandleQueryLimit     = 1000
	MaxGapScanIntervals     = 10000
)

// CandleQuery selects observations from exactly one provider. The end timestamp is exclusive.
type CandleQuery struct {
	ProviderID   string
	InstrumentID string
	Timeframe    string
	From         time.Time
	To           time.Time
	Limit        int
	FinalOnly    bool
}

// Validate checks bounded query parameters before they reach PostgreSQL.
func (q CandleQuery) Validate() error {
	if strings.TrimSpace(q.ProviderID) == "" || strings.TrimSpace(q.InstrumentID) == "" || strings.TrimSpace(q.Timeframe) == "" {
		return errors.New("candle query provider, instrument, and timeframe are required")
	}
	if q.From.IsZero() || q.To.IsZero() || !q.To.After(q.From) {
		return errors.New("candle query requires a valid half-open time range")
	}
	if q.Limit == 0 {
		return nil
	}
	if q.Limit < 1 || q.Limit > MaxCandleQueryLimit {
		return fmt.Errorf("candle query limit must be between 1 and %d", MaxCandleQueryLimit)
	}
	return nil
}

// CandleCoverage summarizes stored observations for one provider/instrument/timeframe.
type CandleCoverage struct {
	ProviderID   string
	InstrumentID string
	Timeframe    string
	FirstOpen    *time.Time
	LastOpen     *time.Time
	CandleCount  int64
	UpdatedAt    time.Time
}

// ListCandles returns provider-scoped observations in ascending open-time order.
// Rejected observations are excluded; provisional observations are included unless FinalOnly is set.
func (r *Repository) ListCandles(ctx context.Context, query CandleQuery) ([]Candle, error) {
	if err := query.Validate(); err != nil {
		return nil, err
	}
	limit := query.Limit
	if limit == 0 {
		limit = DefaultCandleQueryLimit
	}

	rows, err := r.pool.Query(ctx, `
		SELECT id::text, instrument_id::text, provider_id, timeframe, interval_seconds,
			open_time, close_time, open::text, high::text, low::text, close::text, volume::text,
			quote_volume::text, trade_count, is_final, quality_status, source_payload_hash
		FROM cip.market_candles
		WHERE provider_id = $1 AND instrument_id = $2 AND timeframe = $3
			AND open_time >= $4 AND open_time < $5
			AND quality_status <> 'rejected'
			AND (NOT $6 OR is_final)
		ORDER BY open_time ASC
		LIMIT $7`,
		query.ProviderID, query.InstrumentID, query.Timeframe,
		query.From.UTC(), query.To.UTC(), query.FinalOnly, limit)
	if err != nil {
		return nil, fmt.Errorf("query market candles: %w", err)
	}
	defer rows.Close()

	candles := make([]Candle, 0)
	for rows.Next() {
		var candle Candle
		var quoteVolume *string
		var tradeCount *int64
		if err := rows.Scan(
			&candle.ID, &candle.InstrumentID, &candle.ProviderID, &candle.Timeframe,
			&candle.IntervalSeconds, &candle.OpenTime, &candle.CloseTime,
			&candle.Open, &candle.High, &candle.Low, &candle.Close, &candle.Volume,
			&quoteVolume, &tradeCount, &candle.IsFinal, &candle.QualityStatus,
			&candle.SourcePayloadHash,
		); err != nil {
			return nil, fmt.Errorf("scan market candle: %w", err)
		}
		candle.QuoteVolume = quoteVolume
		candle.TradeCount = tradeCount
		candles = append(candles, candle)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate market candles: %w", err)
	}
	return candles, nil
}

// GetSyncCursor returns the last committed provider continuation state, if present.
func (r *Repository) GetSyncCursor(ctx context.Context, providerID, instrumentID, timeframe string) (*SyncCursor, error) {
	if providerID == "" || instrumentID == "" || timeframe == "" {
		return nil, errors.New("sync cursor provider, instrument, and timeframe are required")
	}
	var cursor SyncCursor
	var nextCursor *string
	var lastOpenTime *time.Time
	err := r.pool.QueryRow(ctx, `
		SELECT provider_id, instrument_id::text, timeframe, next_cursor, last_open_time
		FROM cip.market_data_sync_cursors
		WHERE provider_id = $1 AND instrument_id = $2 AND timeframe = $3`,
		providerID, instrumentID, timeframe,
	).Scan(&cursor.ProviderID, &cursor.InstrumentID, &cursor.Timeframe, &nextCursor, &lastOpenTime)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get market data sync cursor: %w", err)
	}
	cursor.NextCursor = nextCursor
	cursor.LastOpenTime = lastOpenTime
	return &cursor, nil
}

// GetCoverage returns the persisted coverage summary, if observations have been recorded.
func (r *Repository) GetCoverage(ctx context.Context, providerID, instrumentID, timeframe string) (*CandleCoverage, error) {
	if providerID == "" || instrumentID == "" || timeframe == "" {
		return nil, errors.New("coverage provider, instrument, and timeframe are required")
	}
	var coverage CandleCoverage
	var firstOpen, lastOpen *time.Time
	err := r.pool.QueryRow(ctx, `
		SELECT provider_id, instrument_id::text, timeframe, first_open_time,
			last_open_time, candle_count, updated_at
		FROM cip.market_data_coverage
		WHERE provider_id = $1 AND instrument_id = $2 AND timeframe = $3`,
		providerID, instrumentID, timeframe,
	).Scan(&coverage.ProviderID, &coverage.InstrumentID, &coverage.Timeframe,
		&firstOpen, &lastOpen, &coverage.CandleCount, &coverage.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get market data coverage: %w", err)
	}
	coverage.FirstOpen = firstOpen
	coverage.LastOpen = lastOpen
	return &coverage, nil
}

// FindMissingCandleOpenTimes finds absent or rejected fixed-interval bars in [from, to).
// Timestamps must be UTC-epoch aligned and the requested scan is strictly bounded.
func (r *Repository) FindMissingCandleOpenTimes(
	ctx context.Context,
	providerID, instrumentID, timeframe string,
	intervalSeconds int64,
	from, to time.Time,
) ([]time.Time, error) {
	if err := validateGapScan(providerID, instrumentID, timeframe, intervalSeconds, from, to); err != nil {
		return nil, err
	}
	from = from.UTC()
	to = to.UTC()

	rows, err := r.pool.Query(ctx, `
		SELECT expected.open_time
		FROM generate_series(
			$4::timestamptz,
			$5::timestamptz - make_interval(secs => $6::double precision),
			make_interval(secs => $6::double precision)
		) AS expected(open_time)
		WHERE NOT EXISTS (
			SELECT 1 FROM cip.market_candles AS candle
			WHERE candle.provider_id = $1
				AND candle.instrument_id = $2
				AND candle.timeframe = $3
				AND candle.open_time = expected.open_time
				AND candle.quality_status <> 'rejected'
		)
		ORDER BY expected.open_time ASC`,
		providerID, instrumentID, timeframe, from, to, intervalSeconds)
	if err != nil {
		return nil, fmt.Errorf("find missing market candles: %w", err)
	}
	defer rows.Close()

	missing := make([]time.Time, 0)
	for rows.Next() {
		var openTime time.Time
		if err := rows.Scan(&openTime); err != nil {
			return nil, fmt.Errorf("scan missing candle timestamp: %w", err)
		}
		missing = append(missing, openTime)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate missing candle timestamps: %w", err)
	}
	return missing, nil
}

func validateGapScan(providerID, instrumentID, timeframe string, intervalSeconds int64, from, to time.Time) error {
	if strings.TrimSpace(providerID) == "" || strings.TrimSpace(instrumentID) == "" || strings.TrimSpace(timeframe) == "" {
		return errors.New("gap scan provider, instrument, and timeframe are required")
	}
	if intervalSeconds < 1 || intervalSeconds > int64((time.Duration(1<<63-1))/time.Second) {
		return errors.New("gap scan interval is outside the supported duration range")
	}
	if from.IsZero() || to.IsZero() || !to.After(from) {
		return errors.New("gap scan requires a valid half-open time range")
	}
	from = from.UTC()
	span := to.UTC().Sub(from)
	interval := time.Duration(intervalSeconds) * time.Second
	if from.Unix()%intervalSeconds != 0 || span%interval != 0 {
		return errors.New("gap scan range must align to UTC epoch interval boundaries")
	}
	if int64(span/interval) > MaxGapScanIntervals {
		return fmt.Errorf("gap scan exceeds maximum of %d intervals", MaxGapScanIntervals)
	}
	return nil
}
