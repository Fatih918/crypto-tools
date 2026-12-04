package main

import (
	"testing"
)

func clearIngestEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"CIP_BINANCE_BASE_URL",
		"CIP_INGEST_INSTRUMENT_ID",
		"CIP_INGEST_BINANCE_SYMBOL",
		"CIP_INGEST_TIMEFRAME",
		"CIP_INGEST_PAGE_SIZE",
		"CIP_INGEST_MAX_PAGES",
	} {
		t.Setenv(key, "")
	}
}

func TestLoadIngestConfigRequiresInstrumentMappingAndTimeframe(t *testing.T) {
	clearIngestEnv(t)
	if _, err := loadIngestConfig(); err == nil {
		t.Fatal("expected required ingestion configuration error")
	}
}

func TestLoadIngestConfigDefaultsAndExplicitValues(t *testing.T) {
	clearIngestEnv(t)
	t.Setenv("CIP_INGEST_INSTRUMENT_ID", "instrument-btc-usdt")
	t.Setenv("CIP_INGEST_BINANCE_SYMBOL", "BTCUSDT")
	t.Setenv("CIP_INGEST_TIMEFRAME", "1h")

	cfg, err := loadIngestConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PageSize != 500 || cfg.MaxPages != 10 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	t.Setenv("CIP_INGEST_PAGE_SIZE", "999")
	t.Setenv("CIP_INGEST_MAX_PAGES", "25")
	cfg, err = loadIngestConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PageSize != 999 || cfg.MaxPages != 25 {
		t.Fatalf("unexpected explicit config: %+v", cfg)
	}
}

func TestLoadIngestConfigRejectsUnsafeBounds(t *testing.T) {
	clearIngestEnv(t)
	t.Setenv("CIP_INGEST_INSTRUMENT_ID", "instrument-btc-usdt")
	t.Setenv("CIP_INGEST_BINANCE_SYMBOL", "BTCUSDT")
	t.Setenv("CIP_INGEST_TIMEFRAME", "1h")
	for _, value := range []string{"0", "1000", "not-a-number"} {
		t.Setenv("CIP_INGEST_PAGE_SIZE", value)
		if _, err := loadIngestConfig(); err == nil {
			t.Fatalf("expected page size %q to be rejected", value)
		}
	}
	t.Setenv("CIP_INGEST_PAGE_SIZE", "")
	for _, value := range []string{"0", "1001", "not-a-number"} {
		t.Setenv("CIP_INGEST_MAX_PAGES", value)
		if _, err := loadIngestConfig(); err == nil {
			t.Fatalf("expected max pages %q to be rejected", value)
		}
	}
}

func TestLoadIngestConfigRejectsInvalidBaseURL(t *testing.T) {
	clearIngestEnv(t)
	t.Setenv("CIP_INGEST_INSTRUMENT_ID", "instrument-btc-usdt")
	t.Setenv("CIP_INGEST_BINANCE_SYMBOL", "BTCUSDT")
	t.Setenv("CIP_INGEST_TIMEFRAME", "1h")
	t.Setenv("CIP_BINANCE_BASE_URL", "ftp://invalid.example")
	if _, err := loadIngestConfig(); err == nil {
		t.Fatal("expected invalid Binance base URL error")
	}
}
