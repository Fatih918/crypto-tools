package marketdata

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/provider"
)

type fakeCandleSource struct {
	descriptor provider.Descriptor
	pages      []provider.Page[Candle]
	requests   []provider.PageRequest
	fetchErrAt int
	fetchErr   error
}

func (f *fakeCandleSource) Descriptor() provider.Descriptor {
	return f.descriptor
}

func (f *fakeCandleSource) HealthCheck(context.Context) error { return nil }
func (f *fakeCandleSource) Close() error                      { return nil }

func (f *fakeCandleSource) FetchCandles(_ context.Context, _, _ string, request provider.PageRequest) (provider.Page[Candle], error) {
	f.requests = append(f.requests, request)
	if f.fetchErrAt > 0 && len(f.requests) == f.fetchErrAt {
		return provider.Page[Candle]{}, f.fetchErr
	}
	index := len(f.requests) - 1
	if index >= len(f.pages) {
		return provider.Page[Candle]{}, errors.New("unexpected page request")
	}
	return f.pages[index], nil
}

type fakeIngestionStore struct {
	cursor       *SyncCursor
	batches      [][]Candle
	storedStates []SyncCursor
	cursorWrites []SyncCursor
	getErr       error
	storeErrAt   int
	storeErr     error
}

func (f *fakeIngestionStore) GetSyncCursor(context.Context, string, string, string) (*SyncCursor, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.cursor == nil {
		return nil, nil
	}
	copy := *f.cursor
	copy.NextCursor = cloneString(f.cursor.NextCursor)
	copy.LastOpenTime = cloneTime(f.cursor.LastOpenTime)
	return &copy, nil
}

func (f *fakeIngestionStore) StoreCandleBatch(_ context.Context, candles []Candle, cursor SyncCursor) error {
	if f.storeErrAt > 0 && len(f.batches)+1 == f.storeErrAt {
		return f.storeErr
	}
	f.batches = append(f.batches, append([]Candle(nil), candles...))
	f.storedStates = append(f.storedStates, cursor)
	f.cursor = &cursor
	return nil
}

func (f *fakeIngestionStore) StoreSyncCursor(_ context.Context, cursor SyncCursor) error {
	f.cursorWrites = append(f.cursorWrites, cursor)
	f.cursor = &cursor
	return nil
}

func newFakeSource(pages ...provider.Page[Candle]) *fakeCandleSource {
	return &fakeCandleSource{
		descriptor: provider.Descriptor{
			ID: "fixture", Name: "Fixture Provider", Version: "1.0.0",
			Capabilities: []provider.Capability{provider.CapabilityHistoricalCandles},
		},
		pages: pages,
	}
}

func validTestCandle(open time.Time) Candle {
	return Candle{
		ID:              "candle-" + open.Format("150405"),
		InstrumentID:    "instrument-1",
		ProviderID:      "fixture",
		Timeframe:       "1m",
		IntervalSeconds: 60,
		OpenTime:        open,
		CloseTime:       open.Add(time.Minute),
		Open:            "100", High: "102", Low: "99", Close: "101", Volume: "10",
		IsFinal: true, QualityStatus: "valid",
	}
}

func TestIngestionServicePaginatesAndPersistsEachPage(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	firstCursor := "page-2"
	source := newFakeSource(
		provider.Page[Candle]{Items: []Candle{validTestCandle(start)}, NextCursor: firstCursor, HasMore: true},
		provider.Page[Candle]{Items: []Candle{validTestCandle(start.Add(time.Minute))}, HasMore: false},
	)
	store := &fakeIngestionStore{}
	service, err := NewIngestionService(source, store)
	if err != nil {
		t.Fatalf("NewIngestionService() error = %v", err)
	}

	result, err := service.Ingest(context.Background(), IngestionRequest{InstrumentID: "instrument-1", Timeframe: "1m"})
	if err != nil {
		t.Fatalf("Ingest() error = %v", err)
	}
	if result.PagesFetched != 2 || result.CandlesStored != 2 || result.HasMore {
		t.Fatalf("unexpected ingestion result: %+v", result)
	}
	if len(store.batches) != 2 || len(source.requests) != 2 {
		t.Fatalf("stored %d batches and fetched %d pages, want 2 each", len(store.batches), len(source.requests))
	}
	if source.requests[0].Cursor != "" || source.requests[1].Cursor != firstCursor {
		t.Fatalf("unexpected page cursors: %+v", source.requests)
	}
	if store.storedStates[0].NextCursor == nil || *store.storedStates[0].NextCursor != firstCursor {
		t.Fatalf("first page cursor was not persisted: %+v", store.storedStates[0])
	}
	if store.storedStates[1].NextCursor != nil {
		t.Fatalf("terminal page must clear next cursor: %+v", store.storedStates[1])
	}
	if result.LastOpenTime == nil || !result.LastOpenTime.Equal(start.Add(time.Minute)) {
		t.Fatalf("unexpected last open time: %v", result.LastOpenTime)
	}
}

func TestIngestionServiceResumesFromPersistedCursor(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	next := "resume-token"
	last := start.Add(-time.Minute)
	source := newFakeSource(provider.Page[Candle]{Items: []Candle{validTestCandle(start)}, HasMore: false})
	store := &fakeIngestionStore{cursor: &SyncCursor{
		ProviderID: "fixture", InstrumentID: "instrument-1", Timeframe: "1m",
		NextCursor: &next, LastOpenTime: &last,
	}}
	service, err := NewIngestionService(source, store)
	if err != nil {
		t.Fatalf("NewIngestionService() error = %v", err)
	}
	if _, err := service.Ingest(context.Background(), IngestionRequest{InstrumentID: "instrument-1", Timeframe: "1m", MaxPages: 1}); err != nil {
		t.Fatalf("Ingest() error = %v", err)
	}
	if len(source.requests) != 1 || source.requests[0].Cursor != next {
		t.Fatalf("did not resume from persisted cursor: %+v", source.requests)
	}
}

func TestIngestionServiceKeepsCommittedProgressWhenLaterFetchFails(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	source := newFakeSource(provider.Page[Candle]{
		Items: []Candle{validTestCandle(start)}, NextCursor: "next", HasMore: true,
	})
	source.fetchErrAt = 2
	source.fetchErr = errors.New("provider unavailable")
	store := &fakeIngestionStore{}
	service, err := NewIngestionService(source, store)
	if err != nil {
		t.Fatalf("NewIngestionService() error = %v", err)
	}
	result, err := service.Ingest(context.Background(), IngestionRequest{InstrumentID: "instrument-1", Timeframe: "1m", MaxPages: 3})
	if err == nil {
		t.Fatal("Ingest() error = nil, want provider error")
	}
	if result.PagesFetched != 1 || len(store.batches) != 1 {
		t.Fatalf("first page was not committed independently: result=%+v batches=%d", result, len(store.batches))
	}
	if store.cursor == nil || store.cursor.NextCursor == nil || *store.cursor.NextCursor != "next" {
		t.Fatalf("committed cursor was not retained: %+v", store.cursor)
	}
}

func TestIngestionServiceRejectsInvalidAndNonProgressingPages(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		page   provider.Page[Candle]
		cursor string
	}{
		{name: "missing continuation", page: provider.Page[Candle]{HasMore: true}},
		{name: "empty page with continuation", page: provider.Page[Candle]{NextCursor: "next", HasMore: true}},
		{name: "same cursor", page: provider.Page[Candle]{Items: []Candle{validTestCandle(start)}, NextCursor: "same", HasMore: true}, cursor: "same"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := newFakeSource(tt.page)
			store := &fakeIngestionStore{}
			if tt.cursor != "" {
				store.cursor = &SyncCursor{ProviderID: "fixture", InstrumentID: "instrument-1", Timeframe: "1m", NextCursor: &tt.cursor}
			}
			service, err := NewIngestionService(source, store)
			if err != nil {
				t.Fatalf("NewIngestionService() error = %v", err)
			}
			_, err = service.Ingest(context.Background(), IngestionRequest{InstrumentID: "instrument-1", Timeframe: "1m", MaxPages: 1})
			if err == nil {
				t.Fatal("Ingest() error = nil, want error")
			}
			if tt.name == "empty page with continuation" || tt.name == "same cursor" {
				if !errors.Is(err, ErrIngestionNoProgress) {
					t.Fatalf("Ingest() error = %v, want ErrIngestionNoProgress", err)
				}
			}
			if len(store.batches) != 0 {
				t.Fatalf("invalid page was persisted: %d batches", len(store.batches))
			}
		})
	}
}

func TestIngestionServiceStoresEmptyTerminalCursor(t *testing.T) {
	source := newFakeSource(provider.Page[Candle]{})
	store := &fakeIngestionStore{}
	service, err := NewIngestionService(source, store)
	if err != nil {
		t.Fatalf("NewIngestionService() error = %v", err)
	}
	if _, err := service.Ingest(context.Background(), IngestionRequest{InstrumentID: "instrument-1", Timeframe: "1m"}); err != nil {
		t.Fatalf("Ingest() error = %v", err)
	}
	if len(store.cursorWrites) != 1 || store.cursorWrites[0].NextCursor != nil {
		t.Fatalf("empty terminal cursor was not persisted: %+v", store.cursorWrites)
	}
}

func TestNewIngestionServiceRequiresHistoricalCapability(t *testing.T) {
	source := newFakeSource()
	source.descriptor.Capabilities = []provider.Capability{provider.CapabilityLatestSnapshot}
	_, err := NewIngestionService(source, &fakeIngestionStore{})
	if !errors.Is(err, provider.ErrUnsupportedCapability) {
		t.Fatalf("NewIngestionService() error = %v, want ErrUnsupportedCapability", err)
	}
}

func TestIngestionServiceEnforcesPageBounds(t *testing.T) {
	source := newFakeSource()
	service, err := NewIngestionService(source, &fakeIngestionStore{})
	if err != nil {
		t.Fatalf("NewIngestionService() error = %v", err)
	}
	_, err = service.Ingest(context.Background(), IngestionRequest{
		InstrumentID: "instrument-1", Timeframe: "1m", PageSize: provider.MaxPageSize + 1,
	})
	if err == nil {
		t.Fatal("Ingest() error = nil, want page-size validation error")
	}
}

func TestIngestionServiceRejectsStructurallyInvalidCandleBeforeCommit(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	candle := validTestCandle(start)
	candle.High = "98"
	source := newFakeSource(provider.Page[Candle]{Items: []Candle{candle}})
	store := &fakeIngestionStore{}
	service, err := NewIngestionService(source, store)
	if err != nil {
		t.Fatalf("NewIngestionService() error = %v", err)
	}
	result, err := service.Ingest(context.Background(), IngestionRequest{
		InstrumentID: "instrument-1", Timeframe: "1m",
	})
	if err == nil {
		t.Fatal("Ingest() error = nil, want quality validation error")
	}
	if len(store.batches) != 0 || len(store.cursorWrites) != 0 {
		t.Fatalf("invalid candle page was committed: batches=%d cursor writes=%d", len(store.batches), len(store.cursorWrites))
	}
	if result.Quality.RejectedCandles != 1 || !result.Quality.HasErrors() {
		t.Fatalf("quality report did not preserve rejection details: %+v", result.Quality)
	}
}

func TestIngestionServiceReturnsQualityWarningsForGaps(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	source := newFakeSource(provider.Page[Candle]{Items: []Candle{
		validTestCandle(start),
		validTestCandle(start.Add(3 * time.Minute)),
	}})
	store := &fakeIngestionStore{}
	service, err := NewIngestionService(source, store)
	if err != nil {
		t.Fatalf("NewIngestionService() error = %v", err)
	}
	result, err := service.Ingest(context.Background(), IngestionRequest{
		InstrumentID: "instrument-1", Timeframe: "1m",
	})
	if err != nil {
		t.Fatalf("Ingest() error = %v, want gap warning only", err)
	}
	if result.Quality.MissingIntervals != 2 || result.Quality.SuspectCandles != 1 {
		t.Fatalf("unexpected quality report: %+v", result.Quality)
	}
	if len(store.batches) != 1 {
		t.Fatalf("gap warning should not block persistence, batches=%d", len(store.batches))
	}
}
