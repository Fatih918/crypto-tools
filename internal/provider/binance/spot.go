package binance

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/marketdata"
	"github.com/Fatih918/crypto-tools/internal/provider"
)

const (
	ProviderID       = "binance_spot"
	DefaultBaseURL   = "https://data-api.binance.vision"
	MaxResponseBytes = 8 << 20
)

type SpotAdapter struct {
	client  *provider.HTTPClient
	baseURL string
	symbols map[string]string
	now     func() time.Time
}

func NewSpotAdapter(client *provider.HTTPClient, baseURL string, instrumentSymbols map[string]string) (*SpotAdapter, error) {
	if client == nil {
		return nil, errors.New("Binance HTTP client is required")
	}
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("Binance base URL must be an absolute HTTP(S) origin")
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return nil, errors.New("Binance base URL must not contain a path")
	}
	symbols := make(map[string]string, len(instrumentSymbols))
	for instrumentID, symbol := range instrumentSymbols {
		if strings.TrimSpace(instrumentID) != instrumentID || instrumentID == "" ||
			strings.TrimSpace(symbol) != symbol || symbol == "" {
			return nil, errors.New("Binance instrument IDs and symbols must be non-empty and trimmed")
		}
		symbols[instrumentID] = strings.ToUpper(symbol)
	}
	return &SpotAdapter{client: client, baseURL: strings.TrimRight(baseURL, "/"), symbols: symbols, now: time.Now}, nil
}

func (a *SpotAdapter) Descriptor() provider.Descriptor {
	return provider.Descriptor{
		ID: ProviderID, Name: "Binance Spot", Version: "1.0.0",
		Capabilities: []provider.Capability{provider.CapabilityHistoricalCandles},
	}
}

func (a *SpotAdapter) HealthCheck(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL+"/api/v3/ping", nil)
	if err != nil {
		return fmt.Errorf("create Binance ping request: %w", err)
	}
	response, err := a.client.Do(req)
	if err != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return fmt.Errorf("Binance ping: %w", err)
	}
	defer response.Body.Close()
	_, err = io.Copy(io.Discard, io.LimitReader(response.Body, 1024))
	if err != nil {
		return fmt.Errorf("read Binance ping response: %w", err)
	}
	return nil
}

func (a *SpotAdapter) Close() error { return nil }

func (a *SpotAdapter) FetchCandles(ctx context.Context, instrumentID, timeframe string, request provider.PageRequest) (provider.Page[marketdata.Candle], error) {
	if strings.TrimSpace(instrumentID) != instrumentID || instrumentID == "" {
		return provider.Page[marketdata.Candle]{}, errors.New("instrument ID is required")
	}
	if err := request.Validate(); err != nil {
		return provider.Page[marketdata.Candle]{}, err
	}
	if request.Limit >= 1000 {
		return provider.Page[marketdata.Candle]{}, errors.New("Binance adapter requires a page limit below 1000 for safe pagination")
	}
	symbol, ok := a.symbols[instrumentID]
	if !ok {
		return provider.Page[marketdata.Candle]{}, fmt.Errorf("Binance symbol mapping not found for instrument %q", instrumentID)
	}
	interval, seconds, err := binanceInterval(timeframe)
	if err != nil {
		return provider.Page[marketdata.Candle]{}, err
	}
	query := url.Values{}
	query.Set("symbol", symbol)
	query.Set("interval", interval)
	query.Set("limit", strconv.Itoa(request.Limit+1))
	if request.Cursor != "" {
		startTime, err := decodeCursor(request.Cursor)
		if err != nil {
			return provider.Page[marketdata.Candle]{}, err
		}
		query.Set("startTime", strconv.FormatInt(startTime, 10))
	}
	endpoint := a.baseURL + "/api/v3/klines?" + query.Encode()
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return provider.Page[marketdata.Candle]{}, fmt.Errorf("create Binance kline request: %w", err)
	}
	httpRequest.Header.Set("Accept", "application/json")
	response, err := a.client.Do(httpRequest)
	if err != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return provider.Page[marketdata.Candle]{}, fmt.Errorf("fetch Binance klines: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, MaxResponseBytes+1))
	if err != nil {
		return provider.Page[marketdata.Candle]{}, fmt.Errorf("read Binance kline response: %w", err)
	}
	if len(body) > MaxResponseBytes {
		return provider.Page[marketdata.Candle]{}, errors.New("Binance kline response exceeds size limit")
	}
	var rows [][]json.RawMessage
	if err := json.Unmarshal(body, &rows); err != nil {
		return provider.Page[marketdata.Candle]{}, fmt.Errorf("decode Binance kline response: %w", err)
	}
	if len(rows) > request.Limit+1 {
		return provider.Page[marketdata.Candle]{}, fmt.Errorf("Binance returned %d klines for requested bound %d", len(rows), request.Limit+1)
	}
	hasMore := len(rows) > request.Limit
	if hasMore {
		rows = rows[:request.Limit]
	}
	candles := make([]marketdata.Candle, 0, len(rows))
	var lastOpen int64
	for index, row := range rows {
		candle, openTime, err := a.decodeKline(row, instrumentID, timeframe, seconds)
		if err != nil {
			return provider.Page[marketdata.Candle]{}, fmt.Errorf("decode Binance kline %d: %w", index, err)
		}
		if index > 0 && openTime <= lastOpen {
			return provider.Page[marketdata.Candle]{}, errors.New("Binance klines are not strictly ordered by open time")
		}
		lastOpen = openTime
		candles = append(candles, candle)
	}
	page := provider.Page[marketdata.Candle]{Items: candles}
	if hasMore && len(candles) > 0 {
		page.HasMore = true
		page.NextCursor = encodeCursor(lastOpen + seconds*1000)
	}
	return page, nil
}

func (a *SpotAdapter) decodeKline(row []json.RawMessage, instrumentID, timeframe string, intervalSeconds int64) (marketdata.Candle, int64, error) {
	if len(row) < 9 {
		return marketdata.Candle{}, 0, errors.New("kline row has fewer than 9 fields")
	}
	var openMillis, closeMillis int64
	var open, high, low, closePrice, volume, quoteVolume string
	var tradeCount int64
	fields := []struct {
		target any
		index  int
	}{
		{&openMillis, 0}, {&open, 1}, {&high, 2}, {&low, 3},
		{&closePrice, 4}, {&volume, 5}, {&closeMillis, 6},
		{&quoteVolume, 7}, {&tradeCount, 8},
	}
	for _, field := range fields {
		if err := json.Unmarshal(row[field.index], field.target); err != nil {
			return marketdata.Candle{}, 0, fmt.Errorf("invalid field %d: %w", field.index, err)
		}
	}
	if openMillis < 0 || closeMillis < openMillis {
		return marketdata.Candle{}, 0, errors.New("kline timestamps are invalid")
	}
	openTime := time.UnixMilli(openMillis).UTC()
	closeTime := openTime.Add(time.Duration(intervalSeconds) * time.Second)
	isFinal := closeMillis < a.now().UnixMilli()
	rowBytes, err := json.Marshal(row)
	if err != nil {
		return marketdata.Candle{}, 0, fmt.Errorf("encode source kline: %w", err)
	}
	hash := sha256.Sum256(rowBytes)
	identity := fmt.Sprintf("%s:%s:%s:%d", ProviderID, instrumentID, timeframe, openMillis)
	idHash := sha256.Sum256([]byte(identity))
	id := fmt.Sprintf("%x-%x-%x-%x-%x", idHash[:4], idHash[4:6], idHash[6:8], idHash[8:10], idHash[10:16])
	return marketdata.Candle{
		ID: id, InstrumentID: instrumentID, ProviderID: ProviderID, Timeframe: timeframe,
		IntervalSeconds: intervalSeconds, OpenTime: openTime, CloseTime: closeTime,
		Open: open, High: high, Low: low, Close: closePrice, Volume: volume,
		QuoteVolume: &quoteVolume, TradeCount: &tradeCount, IsFinal: isFinal,
		QualityStatus: "valid", SourcePayloadHash: hash[:],
	}, openMillis, nil
}

func binanceInterval(value string) (string, int64, error) {
	seconds := map[string]int64{
		"1m": 60, "3m": 180, "5m": 300, "15m": 900, "30m": 1800,
		"1h": 3600, "2h": 7200, "4h": 14400, "6h": 21600, "8h": 28800,
		"12h": 43200, "1d": 86400, "3d": 259200, "1w": 604800,
	}
	if value == "1M" {
		return value, 0, errors.New("monthly candles are not supported by the fixed-second market data contract")
	}
	interval, ok := seconds[value]
	if !ok {
		return "", 0, fmt.Errorf("unsupported Binance spot timeframe %q", value)
	}
	return value, interval, nil
}

func encodeCursor(startMillis int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(startMillis, 10)))
}

func decodeCursor(cursor string) (int64, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, errors.New("Binance kline cursor is invalid")
	}
	value, err := strconv.ParseInt(string(decoded), 10, 64)
	if err != nil || value < 0 {
		return 0, errors.New("Binance kline cursor is invalid")
	}
	return value, nil
}

var _ interface {
	Descriptor() provider.Descriptor
	HealthCheck(context.Context) error
	Close() error
	FetchCandles(context.Context, string, string, provider.PageRequest) (provider.Page[marketdata.Candle], error)
} = (*SpotAdapter)(nil)
