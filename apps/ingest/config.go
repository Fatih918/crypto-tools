package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/provider"
	"github.com/Fatih918/crypto-tools/internal/provider/binance"
)

type ingestConfig struct {
	BaseURL      string
	InstrumentID string
	Symbol       string
	Timeframe    string
	PageSize     int
	MaxPages     int
}

func loadIngestConfig() (ingestConfig, error) {
	cfg := ingestConfig{
		BaseURL:      strings.TrimSpace(os.Getenv("CIP_BINANCE_BASE_URL")),
		InstrumentID: strings.TrimSpace(os.Getenv("CIP_INGEST_INSTRUMENT_ID")),
		Symbol:       strings.TrimSpace(os.Getenv("CIP_INGEST_BINANCE_SYMBOL")),
		Timeframe:    strings.TrimSpace(os.Getenv("CIP_INGEST_TIMEFRAME")),
		PageSize:     500,
		MaxPages:     10,
	}
	if cfg.InstrumentID == "" || cfg.Symbol == "" || cfg.Timeframe == "" {
		return ingestConfig{}, errors.New("CIP_INGEST_INSTRUMENT_ID, CIP_INGEST_BINANCE_SYMBOL, and CIP_INGEST_TIMEFRAME are required")
	}
	if cfg.BaseURL != "" {
		// Validate the configured origin using the same constructor as the adapter.
		client, err := provider.NewHTTPClient(binance.ProviderID, nil, provider.DefaultRetryPolicy())
		if err != nil {
			return ingestConfig{}, err
		}
		if _, err := binance.NewSpotAdapter(client, cfg.BaseURL, map[string]string{cfg.InstrumentID: cfg.Symbol}); err != nil {
			return ingestConfig{}, fmt.Errorf("validate CIP_BINANCE_BASE_URL: %w", err)
		}
	}
	if raw := strings.TrimSpace(os.Getenv("CIP_INGEST_PAGE_SIZE")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 999 {
			return ingestConfig{}, errors.New("CIP_INGEST_PAGE_SIZE must be an integer between 1 and 999")
		}
		cfg.PageSize = value
	}
	if raw := strings.TrimSpace(os.Getenv("CIP_INGEST_MAX_PAGES")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > marketDataMaxIngestionPages {
			return ingestConfig{}, fmt.Errorf("CIP_INGEST_MAX_PAGES must be an integer between 1 and %d", marketDataMaxIngestionPages)
		}
		cfg.MaxPages = value
	}
	return cfg, nil
}

func (c ingestConfig) rateLimiter() *provider.RateLimiter {
	limiter, _ := provider.NewRateLimiter(binance.ProviderID, 250*time.Millisecond, 2)
	return limiter
}

const marketDataMaxIngestionPages = 1000
