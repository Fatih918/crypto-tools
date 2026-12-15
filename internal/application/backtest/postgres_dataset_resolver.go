package backtest

import (
	"context"
	"errors"
	"fmt"
	"strings"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
	"github.com/jackc/pgx/v5"
)

var (
	ErrDatasetFingerprintMismatch = errors.New("backtest dataset fingerprint mismatch")
	ErrDatasetScopeMismatch       = errors.New("backtest dataset scope does not match canonical instrument")
	ErrDatasetTooLarge            = errors.New("backtest dataset exceeds configured candle limit")
)

type datasetQueryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type datasetSnapshotBeginner interface {
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

// PostgresDatasetResolver reads provider-specific finalized observations from
// PostgreSQL. A pool is wrapped in a read-only REPEATABLE READ transaction so
// every scope is resolved from one MVCC snapshot. A caller-owned transaction
// remains caller-controlled and must provide equivalent snapshot isolation.
type PostgresDatasetResolverConfig struct {
	MaxCandles int
}

type PostgresDatasetResolver struct {
	db         datasetQueryer
	maxCandles int
}

func NewPostgresDatasetResolver(db datasetQueryer) (*PostgresDatasetResolver, error) {
	return NewPostgresDatasetResolverWithConfig(db, PostgresDatasetResolverConfig{
		MaxCandles: DefaultBacktestDatasetCandles,
	})
}

func NewPostgresDatasetResolverWithConfig(db datasetQueryer, config PostgresDatasetResolverConfig) (*PostgresDatasetResolver, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL dataset queryer is required")
	}
	if config.MaxCandles < 1 || config.MaxCandles > MaxBacktestDatasetCandles {
		return nil, fmt.Errorf("backtest dataset candle limit must be between 1 and %d", MaxBacktestDatasetCandles)
	}
	return &PostgresDatasetResolver{db: db, maxCandles: config.MaxCandles}, nil
}

// Resolve loads every candle in the manifest's exact half-open range, verifies
// canonical venue/market identity, recomputes the versioned dataset digest, and
// compares it with the immutable manifest before returning executable candles.
func (r *PostgresDatasetResolver) Resolve(ctx context.Context, manifest domain.BacktestRunManifest) (DatasetSnapshot, error) {
	if r == nil || r.db == nil {
		return DatasetSnapshot{}, errors.New("PostgreSQL dataset resolver is not initialized")
	}
	if err := manifest.Validate(); err != nil {
		return DatasetSnapshot{}, fmt.Errorf("validate backtest manifest: %w", err)
	}

	if beginner, ok := r.db.(datasetSnapshotBeginner); ok {
		tx, err := beginner.BeginTx(ctx, pgx.TxOptions{
			IsoLevel:   pgx.RepeatableRead,
			AccessMode: pgx.ReadOnly,
		})
		if err != nil {
			return DatasetSnapshot{}, fmt.Errorf("begin repeatable-read dataset snapshot: %w", err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		snapshot, err := r.resolveWithQueryer(ctx, tx, manifest)
		if err != nil {
			return DatasetSnapshot{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return DatasetSnapshot{}, fmt.Errorf("commit read-only dataset snapshot: %w", err)
		}
		return snapshot, nil
	}
	return r.resolveWithQueryer(ctx, r.db, manifest)
}

func (r *PostgresDatasetResolver) resolveWithQueryer(ctx context.Context, db datasetQueryer, manifest domain.BacktestRunManifest) (DatasetSnapshot, error) {
	input := manifest.Input
	// Partition runs carry the full immutable source range separately from
	// their narrowed evaluation range. Verify the dataset digest over the
	// complete source snapshot before selecting executable partition candles.
	sourceRange := input.Range
	if input.Dataset.SourceRange != nil {
		sourceRange = *input.Dataset.SourceRange
	}
	observations := make([]marketdata.Candle, 0)
	for _, scope := range input.Scopes {
		var scopeExists bool
		if err := db.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM cip.instruments
				WHERE id = $1 AND venue_id = $2 AND market_type = $3
			)
		`, scope.InstrumentID, scope.VenueID, scope.MarketType).Scan(&scopeExists); err != nil {
			return DatasetSnapshot{}, fmt.Errorf("verify canonical instrument scope %s: %w", scope.InstrumentID, err)
		}
		if !scopeExists {
			return DatasetSnapshot{}, fmt.Errorf("%w: instrument=%s venue=%s market_type=%s", ErrDatasetScopeMismatch, scope.InstrumentID, scope.VenueID, scope.MarketType)
		}
		remaining := r.maxCandles - len(observations)
		if remaining <= 0 {
			return DatasetSnapshot{}, ErrDatasetTooLarge
		}
		rows, err := db.Query(ctx, `
			SELECT
				c.id::text,
				c.instrument_id::text,
				c.provider_id,
				c.timeframe,
				c.interval_seconds,
				c.open_time,
				c.close_time,
				c.open::text,
				c.high::text,
				c.low::text,
				c.close::text,
				c.volume::text,
				COALESCE(c.quote_volume::text, ''),
				COALESCE(c.trade_count, -1),
				c.is_final,
				c.quality_status,
				COALESCE(c.source_payload_hash, ''::bytea)
			FROM cip.market_candles c
			JOIN cip.instruments i ON i.id = c.instrument_id
			WHERE c.provider_id = $1
				AND c.instrument_id = $2
				AND c.timeframe = $3
				AND i.venue_id = $4
				AND i.market_type = $5
				AND c.open_time >= $6
				AND c.open_time < $7
			ORDER BY c.open_time ASC
			LIMIT $8
		`, input.Dataset.ProviderID, scope.InstrumentID, scope.Timeframe,
			scope.VenueID, scope.MarketType, sourceRange.Start, sourceRange.End, remaining+1)
		if err != nil {
			return DatasetSnapshot{}, fmt.Errorf("query dataset scope %s/%s: %w", scope.InstrumentID, scope.Timeframe, err)
		}

		scopeCount := 0
		for rows.Next() {
			if len(observations) >= r.maxCandles {
				rows.Close()
				return DatasetSnapshot{}, ErrDatasetTooLarge
			}
			var candle marketdata.Candle
			var quoteVolume string
			var tradeCount int64
			if err := rows.Scan(
				&candle.ID, &candle.InstrumentID, &candle.ProviderID,
				&candle.Timeframe, &candle.IntervalSeconds, &candle.OpenTime,
				&candle.CloseTime, &candle.Open, &candle.High, &candle.Low,
				&candle.Close, &candle.Volume, &quoteVolume, &tradeCount,
				&candle.IsFinal, &candle.QualityStatus, &candle.SourcePayloadHash,
			); err != nil {
				rows.Close()
				return DatasetSnapshot{}, fmt.Errorf("scan dataset candle: %w", err)
			}
			if candle.InstrumentID != scope.InstrumentID {
				rows.Close()
				return DatasetSnapshot{}, fmt.Errorf("%w: requested %s, received %s", ErrDatasetScopeMismatch, scope.InstrumentID, candle.InstrumentID)
			}
			if quoteVolume != "" {
				candle.QuoteVolume = &quoteVolume
			}
			if tradeCount >= 0 {
				candle.TradeCount = &tradeCount
			}
			observations = append(observations, candle)
			scopeCount++
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return DatasetSnapshot{}, fmt.Errorf("iterate dataset candles: %w", err)
		}
		rows.Close()
		if scopeCount > remaining {
			return DatasetSnapshot{}, ErrDatasetTooLarge
		}
	}

	snapshot, err := BuildDatasetSnapshotWithLimit(
		input.Dataset.ProviderID,
		input.Scopes,
		sourceRange,
		observations,
		r.maxCandles,
	)
	if err != nil {
		return DatasetSnapshot{}, fmt.Errorf("validate resolved market dataset: %w", err)
	}
	if !strings.EqualFold(snapshot.Fingerprint, input.Dataset.Fingerprint) {
		return DatasetSnapshot{}, fmt.Errorf(
			"%w: manifest=%s resolved=%s",
			ErrDatasetFingerprintMismatch,
			input.Dataset.Fingerprint,
			snapshot.Fingerprint,
		)
	}

	// The fingerprint identifies the full immutable source dataset, while the
	// strategy and portfolio must see only candles in the partition range.
	if !input.Range.Start.Equal(sourceRange.Start) || !input.Range.End.Equal(sourceRange.End) {
		partitionObservations := make([]marketdata.Candle, 0, len(snapshot.Observations))
		for _, candle := range snapshot.Observations {
			if !candle.OpenTime.Before(input.Range.Start) && candle.OpenTime.Before(input.Range.End) {
				partitionObservations = append(partitionObservations, candle)
			}
		}
		partitionPortfolioCandles := make([]domain.PortfolioCandle, 0, len(snapshot.PortfolioCandles))
		for _, candle := range snapshot.PortfolioCandles {
			if !candle.OpenTime.Before(input.Range.Start) && candle.OpenTime.Before(input.Range.End) {
				partitionPortfolioCandles = append(partitionPortfolioCandles, candle)
			}
		}
		if len(partitionObservations) == 0 || len(partitionPortfolioCandles) == 0 {
			return DatasetSnapshot{}, errors.New("resolved partition contains no executable candles")
		}
		snapshot.Observations = partitionObservations
		snapshot.PortfolioCandles = partitionPortfolioCandles
	}
	return snapshot, nil
}
