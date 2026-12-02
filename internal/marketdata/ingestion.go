package marketdata

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/provider"
)

const (
	DefaultIngestionPageSize = provider.DefaultPageSize
	MaxIngestionPages        = 1000
	DefaultIngestionPages    = 100
)

var (
	ErrIngestionPageLimit  = errors.New("market data ingestion page limit reached")
	ErrIngestionNoProgress = errors.New("market data provider pagination made no progress")
)

// CandlePageSource is implemented by provider adapters that support historical candles.
// Provider-specific pagination tokens remain opaque to the ingestion service.
type CandlePageSource interface {
	Descriptor() provider.Descriptor
	FetchCandles(context.Context, string, string, provider.PageRequest) (provider.Page[Candle], error)
}

// IngestionStore is the persistence boundary used by the ingestion orchestrator.
type IngestionStore interface {
	GetSyncCursor(context.Context, string, string, string) (*SyncCursor, error)
	StoreCandleBatch(context.Context, []Candle, SyncCursor) error
	StoreSyncCursor(context.Context, SyncCursor) error
}

type IngestionRequest struct {
	InstrumentID string
	Timeframe    string
	PageSize     int
	MaxPages     int
}

type IngestionResult struct {
	Quality       QualityReport
	ProviderID    string
	InstrumentID  string
	Timeframe     string
	PagesFetched  int
	CandlesStored int
	LastOpenTime  *time.Time
	HasMore       bool
}

type IngestionService struct {
	source     CandlePageSource
	store      IngestionStore
	descriptor provider.Descriptor
}

func NewIngestionService(source CandlePageSource, store IngestionStore) (*IngestionService, error) {
	if source == nil {
		return nil, errors.New("candle page source is required")
	}
	if store == nil {
		return nil, errors.New("market data ingestion store is required")
	}
	descriptor := source.Descriptor()
	if err := descriptor.Validate(); err != nil {
		return nil, fmt.Errorf("validate candle source descriptor: %w", err)
	}
	if !hasHistoricalCandleCapability(descriptor.Capabilities) {
		return nil, provider.UnsupportedCapability(descriptor.ID, provider.CapabilityHistoricalCandles)
	}
	descriptor.Capabilities = append([]provider.Capability(nil), descriptor.Capabilities...)
	return &IngestionService{source: source, store: store, descriptor: descriptor}, nil
}

// Ingest fetches and commits at most MaxPages pages. Each page's observations and
// continuation cursor are committed together, so a failed later page can safely resume.
func (s *IngestionService) Ingest(ctx context.Context, request IngestionRequest) (IngestionResult, error) {
	descriptor := s.descriptor
	result := IngestionResult{
		ProviderID:   descriptor.ID,
		InstrumentID: request.InstrumentID,
		Timeframe:    request.Timeframe,
	}
	if strings.TrimSpace(request.InstrumentID) == "" || strings.TrimSpace(request.Timeframe) == "" {
		return result, errors.New("ingestion instrument and timeframe are required")
	}
	pageSize := request.PageSize
	if pageSize == 0 {
		pageSize = DefaultIngestionPageSize
	}
	if pageSize < 1 || pageSize > provider.MaxPageSize {
		return result, fmt.Errorf("ingestion page size must be between 1 and %d", provider.MaxPageSize)
	}
	maxPages := request.MaxPages
	if maxPages == 0 {
		maxPages = DefaultIngestionPages
	}
	if maxPages < 1 || maxPages > MaxIngestionPages {
		return result, fmt.Errorf("ingestion max pages must be between 1 and %d", MaxIngestionPages)
	}

	persisted, err := s.store.GetSyncCursor(ctx, descriptor.ID, request.InstrumentID, request.Timeframe)
	if err != nil {
		return result, fmt.Errorf("load ingestion cursor: %w", err)
	}
	cursor := SyncCursor{
		ProviderID:   descriptor.ID,
		InstrumentID: request.InstrumentID,
		Timeframe:    request.Timeframe,
	}
	if persisted != nil {
		cursor.NextCursor = cloneString(persisted.NextCursor)
		cursor.LastOpenTime = cloneTime(persisted.LastOpenTime)
	}

	seenCursors := map[string]struct{}{requestCursorValue(cursor.NextCursor): {}}
	for result.PagesFetched < maxPages {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		requestCursor := ""
		if cursor.NextCursor != nil {
			requestCursor = *cursor.NextCursor
		}
		pageRequest := provider.PageRequest{Cursor: requestCursor, Limit: pageSize}
		page, err := s.source.FetchCandles(ctx, request.InstrumentID, request.Timeframe, pageRequest)
		if err != nil {
			return result, fmt.Errorf("fetch market candle page %d: %w", result.PagesFetched+1, err)
		}
		if err := page.Validate(); err != nil {
			return result, fmt.Errorf("validate market candle page %d: %w", result.PagesFetched+1, err)
		}
		if len(page.Items) > pageSize {
			return result, fmt.Errorf("provider returned %d candles for page limit %d", len(page.Items), pageSize)
		}
		if page.HasMore && len(page.Items) == 0 {
			return result, ErrIngestionNoProgress
		}
		if page.HasMore {
			if _, seen := seenCursors[page.NextCursor]; seen {
				return result, ErrIngestionNoProgress
			}
			seenCursors[page.NextCursor] = struct{}{}
		}

		quality := ValidateCandleBatch(page.Items)
		result.Quality.merge(quality, result.PagesFetched+1)
		if quality.HasErrors() {
			return result, fmt.Errorf("market candle page %d failed quality validation", result.PagesFetched+1)
		}

		var pageLastOpen *time.Time
		for i := range page.Items {
			candle := page.Items[i]
			if err := ValidateCandle(candle); err != nil {
				return result, fmt.Errorf("validate candle on page %d at index %d: %w", result.PagesFetched+1, i, err)
			}
			if candle.ProviderID != descriptor.ID || candle.InstrumentID != request.InstrumentID || candle.Timeframe != request.Timeframe {
				return result, fmt.Errorf("candle on page %d at index %d does not match ingestion scope", result.PagesFetched+1, i)
			}
			if i > 0 && !candle.OpenTime.After(page.Items[i-1].OpenTime) {
				return result, fmt.Errorf("candle page %d is not strictly ordered by open time", result.PagesFetched+1)
			}
			if pageLastOpen == nil || candle.OpenTime.After(*pageLastOpen) {
				openTime := candle.OpenTime.UTC()
				pageLastOpen = &openTime
			}
		}

		nextCursor := (*string)(nil)
		if page.HasMore {
			next := page.NextCursor
			nextCursor = &next
		}
		nextLastOpen := cloneTime(cursor.LastOpenTime)
		if pageLastOpen != nil && (nextLastOpen == nil || pageLastOpen.After(*nextLastOpen)) {
			nextLastOpen = cloneTime(pageLastOpen)
		}
		nextState := SyncCursor{
			ProviderID:   descriptor.ID,
			InstrumentID: request.InstrumentID,
			Timeframe:    request.Timeframe,
			NextCursor:   nextCursor,
			LastOpenTime: nextLastOpen,
		}

		if len(page.Items) > 0 {
			if err := s.store.StoreCandleBatch(ctx, page.Items, nextState); err != nil {
				return result, fmt.Errorf("commit market candle page %d: %w", result.PagesFetched+1, err)
			}
			result.CandlesStored += len(page.Items)
		} else {
			if err := s.store.StoreSyncCursor(ctx, nextState); err != nil {
				return result, fmt.Errorf("commit empty market candle page %d cursor: %w", result.PagesFetched+1, err)
			}
		}

		cursor = nextState
		result.PagesFetched++
		result.LastOpenTime = cloneTime(cursor.LastOpenTime)
		result.HasMore = page.HasMore
		if !page.HasMore {
			return result, nil
		}
	}
	result.HasMore = cursor.NextCursor != nil
	if result.HasMore {
		return result, ErrIngestionPageLimit
	}
	return result, nil
}

func requestCursorValue(cursor *string) string {
	if cursor == nil {
		return ""
	}
	return *cursor
}

func hasHistoricalCandleCapability(capabilities []provider.Capability) bool {
	for _, capability := range capabilities {
		if capability == provider.CapabilityHistoricalCandles {
			return true
		}
	}
	return false
}

func cloneString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copy := value.UTC()
	return &copy
}
