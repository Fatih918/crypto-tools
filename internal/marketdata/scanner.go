package marketdata

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	DefaultScannerLimit = 50
	MaxScannerLimit     = 100
	MaxScannerQuerySize = 128
)

type ScannerQuery struct {
	Query           string
	ChainID         string
	AssetKind       string
	VenueCode       string
	MarketType      string
	Status          string
	ProviderID      string
	Timeframe       string
	Cursor          string
	Limit           int
}

func (q ScannerQuery) Validate() error {
	if q.Limit == 0 {
		q.Limit = DefaultScannerLimit
	}
	if q.Limit < 1 || q.Limit > MaxScannerLimit {
		return fmt.Errorf("scanner limit must be between 1 and %d", MaxScannerLimit)
	}
	if !utf8.ValidString(q.Query) || len([]rune(q.Query)) > MaxScannerQuerySize || strings.TrimSpace(q.Query) != q.Query {
		return fmt.Errorf("scanner query must be trimmed and at most %d characters", MaxScannerQuerySize)
	}
	for name, value := range map[string]string{
		"chain_id": q.ChainID, "asset_kind": q.AssetKind, "venue_code": q.VenueCode,
		"market_type": q.MarketType, "status": q.Status, "provider_id": q.ProviderID,
		"timeframe": q.Timeframe,
	} {
		if strings.TrimSpace(value) != value || len(value) > 128 {
			return fmt.Errorf("scanner %s filter is invalid or too long", name)
		}
	}
	if q.AssetKind != "" && q.AssetKind != "native" && q.AssetKind != "token" && q.AssetKind != "fiat" && q.AssetKind != "other" {
		return errors.New("unsupported scanner asset kind")
	}
	if q.MarketType != "" && q.MarketType != "spot" && q.MarketType != "perpetual" && q.MarketType != "future" {
		return errors.New("unsupported scanner market type")
	}
	if q.Status != "" && q.Status != "active" && q.Status != "inactive" && q.Status != "delisted" {
		return errors.New("unsupported scanner instrument status")
	}
	if (q.ProviderID == "") != (q.Timeframe == "") {
		return errors.New("provider_id and timeframe filters must be supplied together")
	}
	if q.Cursor != "" {
		if _, err := decodeScannerCursor(q.Cursor); err != nil {
			return err
		}
	}
	return nil
}

type ScannerItem struct {
	InstrumentID    string     `json:"instrument_id"`
	VenueCode       string     `json:"venue_code"`
	VenueName       string     `json:"venue_name"`
	VenueSymbol     string     `json:"venue_symbol"`
	MarketType      string     `json:"market_type"`
	Status          string     `json:"status"`
	BaseAssetID     string     `json:"base_asset_id"`
	BaseName        string     `json:"base_name"`
	BaseSymbol      string     `json:"base_symbol"`
	BaseKind        string     `json:"base_kind"`
	QuoteAssetID    string     `json:"quote_asset_id"`
	QuoteName       string     `json:"quote_name"`
	QuoteSymbol     string     `json:"quote_symbol"`
	PriceTick       *string    `json:"price_tick,omitempty"`
	QuantityStep    *string    `json:"quantity_step,omitempty"`
	ProviderCount   int64      `json:"provider_count"`
	CandleCount     int64      `json:"candle_count"`
	LastMarketData  *time.Time `json:"last_market_data_at,omitempty"`
}

type ScannerPage struct {
	Items      []ScannerItem `json:"items"`
	NextCursor string        `json:"next_cursor,omitempty"`
	HasMore    bool          `json:"has_more"`
}

func (r *Repository) SearchScanner(ctx context.Context, query ScannerQuery) (ScannerPage, error) {
	if query.Limit == 0 {
		query.Limit = DefaultScannerLimit
	}
	if err := query.Validate(); err != nil {
		return ScannerPage{}, err
	}
	after := ""
	if query.Cursor != "" {
		var err error
		after, err = decodeScannerCursor(query.Cursor)
		if err != nil {
			return ScannerPage{}, err
		}
	}

	rows, err := r.pool.Query(ctx, `
		SELECT i.id::text, v.venue_code, v.name, i.venue_symbol, i.market_type, i.status,
			base.id::text, base.name, base.symbol, base.asset_kind,
			quote.id::text, quote.name, quote.symbol,
			i.price_tick::text, i.quantity_step::text,
			COALESCE(coverage.provider_count, 0), COALESCE(coverage.candle_count, 0),
			coverage.last_market_data_at
		FROM cip.instruments i
		JOIN cip.venues v ON v.id = i.venue_id
		JOIN cip.assets base ON base.id = i.base_asset_id
		JOIN cip.assets quote ON quote.id = i.quote_asset_id
		LEFT JOIN LATERAL (
			SELECT COUNT(DISTINCT c.provider_id)::bigint AS provider_count,
				SUM(c.candle_count)::bigint AS candle_count,
				MAX(c.last_open_time) AS last_market_data_at
			FROM cip.market_data_coverage c
			WHERE c.instrument_id = i.id
				AND ($8 = '' OR c.provider_id = $8)
				AND ($9 = '' OR c.timeframe = $9)
		) coverage ON TRUE
		WHERE i.id::text > $1
			AND ($2 = '' OR base.chain_id = $2)
			AND ($3 = '' OR base.asset_kind = $3)
			AND ($4 = '' OR v.venue_code = $4)
			AND ($5 = '' OR i.market_type = $5)
			AND ($6 = '' OR i.status = $6)
			AND ($7 = '' OR base.name ILIKE '%' || $7 || '%' OR base.symbol ILIKE '%' || $7 || '%' OR
				quote.name ILIKE '%' || $7 || '%' OR quote.symbol ILIKE '%' || $7 || '%' OR i.venue_symbol ILIKE '%' || $7 || '%')
		ORDER BY i.id::text ASC
		LIMIT $10`,
		after, query.ChainID, query.AssetKind, query.VenueCode, query.MarketType, query.Status,
		query.Query, query.ProviderID, query.Timeframe, query.Limit+1)
	if err != nil {
		return ScannerPage{}, fmt.Errorf("search market scanner: %w", err)
	}
	defer rows.Close()

	items := make([]ScannerItem, 0, query.Limit)
	for rows.Next() {
		var item ScannerItem
		if err := rows.Scan(
			&item.InstrumentID, &item.VenueCode, &item.VenueName, &item.VenueSymbol, &item.MarketType, &item.Status,
			&item.BaseAssetID, &item.BaseName, &item.BaseSymbol, &item.BaseKind,
			&item.QuoteAssetID, &item.QuoteName, &item.QuoteSymbol,
			&item.PriceTick, &item.QuantityStep, &item.ProviderCount, &item.CandleCount, &item.LastMarketData,
		); err != nil {
			return ScannerPage{}, fmt.Errorf("scan market scanner row: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return ScannerPage{}, fmt.Errorf("iterate market scanner rows: %w", err)
	}

	page := ScannerPage{Items: items}
	if len(items) > query.Limit {
		page.HasMore = true
		page.Items = items[:query.Limit]
		page.NextCursor = encodeScannerCursor(page.Items[len(page.Items)-1].InstrumentID)
	}
	return page, nil
}

func encodeScannerCursor(instrumentID string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(instrumentID))
}

func decodeScannerCursor(cursor string) (string, error) {
	value, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || len(value) != 36 || string(value)[8] != '-' || string(value)[13] != '-' || string(value)[18] != '-' || string(value)[23] != '-' {
		return "", errors.New("scanner cursor is invalid")
	}
	compact := strings.ReplaceAll(string(value), "-", "")
	if len(compact) != 32 {
		return "", errors.New("scanner cursor is invalid")
	}
	if _, err := hex.DecodeString(compact); err != nil {
		return "", errors.New("scanner cursor is invalid")
	}
	return string(value), nil
}

type scannerResponse struct {
	Data ScannerPage `json:"data"`
}

type scannerErrorResponse struct {
	Error string `json:"error"`
}

func NewScannerHandler(repository *Repository) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if repository == nil {
			writeScannerJSON(w, http.StatusServiceUnavailable, scannerErrorResponse{Error: "market_scanner_unavailable"})
			return
		}
		values := r.URL.Query()
		limit := 0
		if raw := values.Get("limit"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil {
				writeScannerJSON(w, http.StatusBadRequest, scannerErrorResponse{Error: "invalid_limit"})
				return
			}
			limit = parsed
		}
		query := ScannerQuery{
			Query: values.Get("q"), ChainID: values.Get("chain_id"), AssetKind: values.Get("asset_kind"),
			VenueCode: values.Get("venue"), MarketType: values.Get("market_type"), Status: values.Get("status"),
			ProviderID: values.Get("provider_id"), Timeframe: values.Get("timeframe"),
			Cursor: values.Get("cursor"), Limit: limit,
		}
		if err := query.Validate(); err != nil {
			writeScannerJSON(w, http.StatusBadRequest, scannerErrorResponse{Error: "invalid_scanner_query"})
			return
		}
		page, err := repository.SearchScanner(r.Context(), query)
		if err != nil {
			writeScannerJSON(w, http.StatusInternalServerError, scannerErrorResponse{Error: "market_scanner_query_failed"})
			return
		}
		writeScannerJSON(w, http.StatusOK, scannerResponse{Data: page})
	})
}

func writeScannerJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

