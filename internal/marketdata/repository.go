package marketdata

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Repository persists canonical market identities and provider-scoped market observations.
type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) (*Repository, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	return &Repository{pool: pool}, nil
}

type Asset struct {
	ID              string
	Kind            string
	Name            string
	Symbol          string
	ChainID         string
	ContractAddress string
	Decimals        *int16
}

type Venue struct {
	ID   string
	Code string
	Name string
}

type Instrument struct {
	ID           string
	VenueID      string
	BaseAssetID  string
	QuoteAssetID string
	MarketType   string
	VenueSymbol  string
	Status       string
	PriceTick    string
	QuantityStep string
}

type Candle struct {
	ID                string
	InstrumentID      string
	ProviderID        string
	Timeframe         string
	IntervalSeconds   int64
	OpenTime          time.Time
	CloseTime         time.Time
	Open              string
	High              string
	Low               string
	Close             string
	Volume            string
	QuoteVolume       *string
	TradeCount        *int64
	IsFinal           bool
	QualityStatus     string
	SourcePayloadHash []byte
}

type SyncCursor struct {
	ProviderID   string
	InstrumentID string
	Timeframe    string
	NextCursor   *string
	LastOpenTime *time.Time
}

// CreateAsset inserts a canonical asset. Tickers are intentionally not unique.
func (r *Repository) CreateAsset(ctx context.Context, asset Asset) error {
	if err := validateAsset(asset); err != nil {
		return err
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO cip.assets
			(id, asset_kind, name, symbol, chain_id, contract_address, decimals)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''), NULLIF($6, ''), $7)`,
		asset.ID, asset.Kind, asset.Name, asset.Symbol, asset.ChainID, asset.ContractAddress, asset.Decimals)
	if err != nil {
		return fmt.Errorf("insert asset: %w", err)
	}
	return nil
}

func (r *Repository) CreateVenue(ctx context.Context, venue Venue) error {
	if strings.TrimSpace(venue.ID) == "" || strings.TrimSpace(venue.Code) == "" || strings.TrimSpace(venue.Name) == "" {
		return errors.New("venue id, code, and name are required")
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO cip.venues (id, venue_code, name) VALUES ($1, $2, $3)`,
		venue.ID, venue.Code, venue.Name)
	if err != nil {
		return fmt.Errorf("insert venue: %w", err)
	}
	return nil
}

func (r *Repository) CreateInstrument(ctx context.Context, instrument Instrument) error {
	if strings.TrimSpace(instrument.ID) == "" || strings.TrimSpace(instrument.VenueID) == "" ||
		strings.TrimSpace(instrument.BaseAssetID) == "" || strings.TrimSpace(instrument.QuoteAssetID) == "" ||
		strings.TrimSpace(instrument.VenueSymbol) == "" {
		return errors.New("instrument identity fields are required")
	}
	if instrument.BaseAssetID == instrument.QuoteAssetID {
		return errors.New("base and quote assets must differ")
	}
	if instrument.MarketType != "spot" && instrument.MarketType != "perpetual" && instrument.MarketType != "future" {
		return errors.New("market type must be spot, perpetual, or future")
	}
	status := instrument.Status
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "inactive" && status != "delisted" {
		return errors.New("instrument status must be active, inactive, or delisted")
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO cip.instruments
			(id, venue_id, base_asset_id, quote_asset_id, market_type, venue_symbol, status,
			 price_tick, quantity_step)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, '')::numeric, NULLIF($9, '')::numeric)`,
		instrument.ID, instrument.VenueID, instrument.BaseAssetID, instrument.QuoteAssetID,
		instrument.MarketType, instrument.VenueSymbol, status, instrument.PriceTick, instrument.QuantityStep)
	if err != nil {
		return fmt.Errorf("insert instrument: %w", err)
	}
	return nil
}

// StoreCandleBatch atomically upserts one provider/instrument/timeframe batch,
// advances its opaque cursor, and refreshes coverage metadata. A later provisional
// observation can never downgrade an already-final candle.
func (r *Repository) StoreCandleBatch(ctx context.Context, candles []Candle, cursor SyncCursor) error {
	if len(candles) == 0 {
		return errors.New("candle batch must not be empty")
	}
	if err := validateCursor(cursor); err != nil {
		return err
	}
	for i, candle := range candles {
		if err := ValidateCandle(candle); err != nil {
			return fmt.Errorf("candle %d: %w", i, err)
		}
		if candle.ProviderID != cursor.ProviderID || candle.InstrumentID != cursor.InstrumentID || candle.Timeframe != cursor.Timeframe {
			return errors.New("all candles must match the sync cursor provider, instrument, and timeframe")
		}
		if i > 0 && !candle.OpenTime.After(candles[i-1].OpenTime) {
			return errors.New("candle batch must be strictly ordered by open time")
		}
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin candle batch: %w", err)
	}
	defer tx.Rollback(ctx)

	for _, candle := range candles {
		qualityStatus := candle.QualityStatus
		if qualityStatus == "" {
			qualityStatus = "valid"
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO cip.market_candles (
				id, instrument_id, provider_id, timeframe, interval_seconds,
				open_time, close_time, open, high, low, close, volume,
				quote_volume, trade_count, is_final, quality_status, source_payload_hash
			) VALUES (
				$1, $2, $3, $4, $5, $6, $7, $8::numeric, $9::numeric, $10::numeric,
				$11::numeric, $12::numeric, $13::numeric, $14, $15, $16, $17
			)
			ON CONFLICT (instrument_id, provider_id, timeframe, open_time)
			DO UPDATE SET
				interval_seconds = EXCLUDED.interval_seconds,
				close_time = EXCLUDED.close_time,
				open = EXCLUDED.open, high = EXCLUDED.high, low = EXCLUDED.low,
				close = EXCLUDED.close, volume = EXCLUDED.volume,
				quote_volume = EXCLUDED.quote_volume, trade_count = EXCLUDED.trade_count,
				is_final = cip.market_candles.is_final OR EXCLUDED.is_final,
				quality_status = EXCLUDED.quality_status,
				source_payload_hash = EXCLUDED.source_payload_hash,
				ingested_at = NOW()`,
			candle.ID, candle.InstrumentID, candle.ProviderID, candle.Timeframe, candle.IntervalSeconds,
			candle.OpenTime.UTC(), candle.CloseTime.UTC(), candle.Open, candle.High, candle.Low,
			candle.Close, candle.Volume, candle.QuoteVolume, candle.TradeCount, candle.IsFinal,
			qualityStatus, nullableHash(candle.SourcePayloadHash))
		if err != nil {
			return fmt.Errorf("upsert candle at %s: %w", candle.OpenTime.Format(time.RFC3339), err)
		}
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO cip.market_data_sync_cursors
			(provider_id, instrument_id, timeframe, next_cursor, last_open_time, updated_at)
		VALUES ($1, $2, $3, $4, $5, NOW())
		ON CONFLICT (provider_id, instrument_id, timeframe)
		DO UPDATE SET next_cursor = EXCLUDED.next_cursor,
			last_open_time = EXCLUDED.last_open_time, updated_at = NOW()`,
		cursor.ProviderID, cursor.InstrumentID, cursor.Timeframe, cursor.NextCursor, cursor.LastOpenTime)
	if err != nil {
		return fmt.Errorf("update market data cursor: %w", err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO cip.market_data_coverage (
			provider_id, instrument_id, timeframe, first_open_time, last_open_time, candle_count, updated_at
		)
		SELECT $1, $2, $3, MIN(open_time), MAX(open_time), COUNT(*), NOW()
		FROM cip.market_candles
		WHERE provider_id = $1 AND instrument_id = $2 AND timeframe = $3
		ON CONFLICT (provider_id, instrument_id, timeframe)
		DO UPDATE SET first_open_time = EXCLUDED.first_open_time,
			last_open_time = EXCLUDED.last_open_time,
			candle_count = EXCLUDED.candle_count, updated_at = NOW()`,
		cursor.ProviderID, cursor.InstrumentID, cursor.Timeframe)
	if err != nil {
		return fmt.Errorf("refresh market data coverage: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit candle batch: %w", err)
	}
	return nil
}

func ValidateCandle(c Candle) error {
	if strings.TrimSpace(c.ID) == "" || strings.TrimSpace(c.InstrumentID) == "" ||
		strings.TrimSpace(c.ProviderID) == "" || strings.TrimSpace(c.Timeframe) == "" {
		return errors.New("candle identity fields are required")
	}
	if c.IntervalSeconds < 1 {
		return errors.New("candle interval must be positive")
	}
	if c.OpenTime.IsZero() || c.CloseTime.IsZero() || !c.CloseTime.After(c.OpenTime) {
		return errors.New("candle open and close timestamps are required and close must follow open")
	}
	if c.CloseTime.After(c.OpenTime.Add(time.Duration(c.IntervalSeconds) * time.Second)) {
		return errors.New("candle close time exceeds its interval")
	}
	if strings.TrimSpace(c.Open) == "" || strings.TrimSpace(c.High) == "" ||
		strings.TrimSpace(c.Low) == "" || strings.TrimSpace(c.Close) == "" || strings.TrimSpace(c.Volume) == "" {
		return errors.New("candle OHLCV values are required")
	}
	if c.QualityStatus == "" {
		c.QualityStatus = "valid"
	}
	if c.QualityStatus != "valid" && c.QualityStatus != "suspect" && c.QualityStatus != "rejected" {
		return errors.New("candle quality status must be valid, suspect, or rejected")
	}
	if len(c.SourcePayloadHash) != 0 && len(c.SourcePayloadHash) != 32 {
		return errors.New("source payload hash must be a SHA-256 digest")
	}
	return nil
}

func validateAsset(asset Asset) error {
	if strings.TrimSpace(asset.ID) == "" || strings.TrimSpace(asset.Name) == "" || strings.TrimSpace(asset.Symbol) == "" {
		return errors.New("asset id, name, and symbol are required")
	}
	switch asset.Kind {
	case "native", "token", "fiat", "other":
	default:
		return errors.New("asset kind must be native, token, fiat, or other")
	}
	if (asset.ChainID == "") != (asset.ContractAddress == "") {
		return errors.New("chain id and contract address must be supplied together")
	}
	if asset.Decimals != nil && *asset.Decimals < 0 {
		return errors.New("asset decimals must not be negative")
	}
	return nil
}

func validateCursor(cursor SyncCursor) error {
	if strings.TrimSpace(cursor.ProviderID) == "" || strings.TrimSpace(cursor.InstrumentID) == "" || strings.TrimSpace(cursor.Timeframe) == "" {
		return errors.New("sync cursor provider, instrument, and timeframe are required")
	}
	return nil
}

func nullableHash(hash []byte) []byte {
	if len(hash) == 0 {
		return nil
	}
	return hash
}

 
// StoreSyncCursor persists provider progress for an empty terminal page. Candle pages
// with observations must use StoreCandleBatch so rows and cursor remain atomic.
func (r *Repository) StoreSyncCursor(ctx context.Context, cursor SyncCursor) error {
	if err := validateCursor(cursor); err != nil {
		return err
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO cip.market_data_sync_cursors
			(provider_id, instrument_id, timeframe, next_cursor, last_open_time, updated_at)
		VALUES ($1, $2, $3, $4, $5, NOW())
		ON CONFLICT (provider_id, instrument_id, timeframe)
		DO UPDATE SET next_cursor = EXCLUDED.next_cursor,
			last_open_time = EXCLUDED.last_open_time, updated_at = NOW()`,
		cursor.ProviderID, cursor.InstrumentID, cursor.Timeframe, cursor.NextCursor, cursor.LastOpenTime)
	if err != nil {
		return fmt.Errorf("store market data sync cursor: %w", err)
	}
	return nil
}
