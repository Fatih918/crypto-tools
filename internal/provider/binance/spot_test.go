package binance

import (
	"context"
	"fmt"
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
	if err != nil {
		t.Fatal(err)
	}

	return client
}

func TestSpotAdapterFetchCandles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/klines" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.Query().Get("symbol") != "BTCUSDT" || r.URL.Query().Get("interval") != "1m" {
			t.Errorf("unexpected query: %s", r.URL.RawQuery)
		}
		if r.URL.Query().Get("limit") != "11" {
			t.Errorf("limit = %s, want 11", r.URL.Query().Get("limit"))
		}
		_, _ = io.WriteString(w, `[[1700000000000,"10","12","9","11","100",1700000059999,"1100","7","50","550","0"]]`)
	}))
	defer server.Close()

	adapter, err := NewSpotAdapter(newTestClient(t, server), server.URL, map[string]string{"instrument-btc-usdt": "btcusdt"})
	if err != nil {
		t.Fatal(err)
	}
	adapter.now = func() time.Time { return time.UnixMilli(1700000060000) }

	page, err := adapter.FetchCandles(context.Background(), "instrument-btc-usdt", "1m", provider.PageRequest{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.HasMore {
		t.Fatalf("unexpected page: %+v", page)
	}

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
		_, _ = io.WriteString(w, `[[1700000000000,"10"]]`)
	}))
	defer server.Close()

	adapter, err := NewSpotAdapter(newTestClient(t, server), server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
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
	if _, err := adapter.FetchCandles(context.Background(), "known", "1m", provider.PageRequest{Limit: 1000}); err == nil {
		t.Fatal("expected unsafe lookahead limit error")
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

func TestSpotAdapterPaginationUsesLookaheadAndStartTime(t *testing.T) {
	var requestedStart string
	var requestedLimit string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedStart = r.URL.Query().Get("startTime")
		requestedLimit = r.URL.Query().Get("limit")
		_, _ = io.WriteString(w, `[[1700000000000,"10","12","9","11","100",1700000059999,"1100","7","50","550","0"],[1700000060000,"11","13","10","12","120",1700000119999,"1440","8","60","720","0"]]`)
	}))
	defer server.Close()

	adapter, err := NewSpotAdapter(newTestClient(t, server), server.URL, map[string]string{"instrument": "BTCUSDT"})
	if err != nil {
		t.Fatal(err)
	}

	page, err := adapter.FetchCandles(context.Background(), "instrument", "1m", provider.PageRequest{
		Cursor: encodeCursor(1700000000000),
		Limit:  1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if requestedStart != "1700000000000" || requestedLimit != "2" {
		t.Fatalf("request start=%s limit=%s, want start=1700000000000 limit=2", requestedStart, requestedLimit)
	}
	if len(page.Items) != 1 || !page.HasMore || page.NextCursor != encodeCursor(1700000060000) {
		t.Fatalf("unexpected pagination result: %+v", page)
	}
}

func TestSpotAdapterRejectsOversizedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat(" ", MaxResponseBytes+1))
	}))
	defer server.Close()

	adapter, err := NewSpotAdapter(newTestClient(t, server), server.URL, map[string]string{"instrument": "BTCUSDT"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.FetchCandles(context.Background(), "instrument", "1m", provider.PageRequest{Limit: 1}); err == nil {
		t.Fatal("expected oversized response error")
	}
}

func TestSpotAdapterHealthCheckRejectsNonSuccessStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, "unavailable")
	}))
	defer server.Close()

	adapter, err := NewSpotAdapter(newTestClient(t, server), server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := adapter.HealthCheck(context.Background()); err == nil {
		t.Fatal("expected non-success status error")
	}
}

func TestSpotAdapterConstructorRejectsInvalidBaseURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	client := newTestClient(t, server)

	for _, baseURL := range []string{"not-a-url", "ftp://example.com", server.URL + "/api", server.URL + "?key=value"} {
		t.Run(fmt.Sprintf("base_url_%s", baseURL), func(t *testing.T) {
			if _, err := NewSpotAdapter(client, baseURL, nil); err == nil {
				t.Fatalf("expected invalid base URL error for %q", baseURL)
			}
		})
	}
}
