package binance

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/provider"
)

func newTestClient(t *testing.T, server *httptest.Server) *provider.HTTPClient {
	t.Helper()
	client, err := provider.NewHTTPClient(ProviderID, server.Client(), provider.RetryPolicy{MaxAttempts: 1})
	if err != nil { t.Fatal(err) }
	return client
}

func TestSpotAdapterFetchCandles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/klines" { t.Fatalf("path = %s", r.URL.Path) }
		if r.URL.Query().Get("symbol") != "BTCUSDT" || r.URL.Query().Get("interval") != "1m" {
			t.Fatalf("unexpected query: %s", r.URL.RawQuery)
		}
		io.WriteString(w, `[[1700000000000,"10","12","9","11","100",1700000059999,"1100","7","50","550","0"]]`)
	}))
	defer server.Close()
	adapter, err := NewSpotAdapter(newTestClient(t, server), server.URL, map[string]string{"instrument-btc-usdt":"btcusdt"})
	if err != nil { t.Fatal(err) }
	adapter.now = func() time.Time { return time.UnixMilli(1700000060000) }
	page, err := adapter.FetchCandles(context.Background(), "instrument-btc-usdt", "1m", provider.PageRequest{Limit: 10})
	if err != nil { t.Fatal(err) }
	if len(page.Items) != 1 || page.HasMore { t.Fatalf("unexpected page: %+v", page) }
	candle := page.Items[0]
	if candle.Open != "10" || candle.Close != "11" || candle.Volume != "100" || candle.ProviderID != ProviderID {
		t.Fatalf("unexpected candle mapping: %+v", candle)
	}
	if !candle.IsFinal || candle.TradeCount == nil || *candle.TradeCount != 7 || len(candle.SourcePayloadHash) != 32 {
		t.Fatalf("unexpected candle metadata: %+v", candle)
	}
}

func TestSpotAdapterRejectsInvalidResponsesAndMappings(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `[[1700000000000,"10"]]`)
	}))
	defer server.Close()
	adapter, err := NewSpotAdapter(newTestClient(t, server), server.URL, nil)
	if err != nil { t.Fatal(err) }
	if _, err := adapter.FetchCandles(context.Background(), "unknown", "1m", provider.PageRequest{Limit: 1}); err == nil {
		t.Fatal("expected missing mapping error")
	}
	adapter.symbols["known"] = "BTCUSDT"
	if _, err := adapter.FetchCandles(context.Background(), "known", "1m", provider.PageRequest{Limit: 1}); err == nil {
		t.Fatal("expected malformed kline error")
	}
	if _, err := adapter.FetchCandles(context.Background(), "known", "1M", provider.PageRequest{Limit: 1}); err == nil {
		t.Fatal("expected unsupported monthly interval error")
	}
}

func TestCursorRoundTrip(t *testing.T) {
	const start int64 = 1700000000000
	if got, err := decodeCursor(encodeCursor(start)); err != nil || got != start {
		t.Fatalf("cursor round trip = %d, %v", got, err)
	}
	if _, err := decodeCursor("invalid"); err == nil {
		t.Fatal("expected invalid cursor error")
	}
}

func TestSpotAdapterPaginationUsesStartTime(t *testing.T) {
	var requestedStart string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedStart = r.URL.Query().Get("startTime")
		io.WriteString(w, `[[1700000000000,"10","12","9","11","100",1700000059999,"1100","7","50","550","0"]]`)
	}))
	defer server.Close()
	adapter, err := NewSpotAdapter(newTestClient(t, server), server.URL, map[string]string{"instrument":"BTCUSDT"})
	if err != nil { t.Fatal(err) }
	page, err := adapter.FetchCandles(context.Background(), "instrument", "1m", provider.PageRequest{Cursor: encodeCursor(1700000000000), Limit: 1})
	if err != nil { t.Fatal(err) }
	if requestedStart != "1700000000000" || !page.HasMore || page.NextCursor == "" {
		t.Fatalf("unexpected pagination result: start=%s page=%+v", requestedStart, page)
	}
}

func TestSpotAdapterRejectsOversizedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, strings.Repeat(" ", MaxResponseBytes+1))
	}))
	defer server.Close()
	adapter, err := NewSpotAdapter(newTestClient(t, server), server.URL, map[string]string{"instrument":"BTCUSDT"})
	if err != nil { t.Fatal(err) }
	if _, err := adapter.FetchCandles(context.Background(), "instrument", "1m", provider.PageRequest{Limit: 1}); err == nil {
		t.Fatal("expected oversized response error")
	}
}
