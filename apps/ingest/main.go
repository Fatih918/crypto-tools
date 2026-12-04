package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Fatih918/crypto-tools/internal/marketdata"
	"github.com/Fatih918/crypto-tools/internal/platform/config"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/provider"
	"github.com/Fatih918/crypto-tools/internal/provider/binance"
)

func main() {
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "ingest:", err)
		os.Exit(1)
	}
}

func run() error {
	platformConfig, err := config.Load()
	if err != nil {
		return err
	}
	ingestConfig, err := loadIngestConfig()
	if err != nil {
		return err
	}
	if platformConfig.DatabaseURL == "" {
		return errors.New("CIP_DATABASE_URL is required by the ingestion runner")
	}

	level := slog.LevelInfo
	switch platformConfig.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	pool, err := database.Open(context.Background(), database.PoolConfig{
		URL:           platformConfig.DatabaseURL,
		MaxConns:      platformConfig.DatabaseMaxConns,
		MinConns:      platformConfig.DatabaseMinConns,
		HealthTimeout: platformConfig.DatabaseHealthTimeout,
	})
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()

	repository, err := marketdata.NewRepository(pool)
	if err != nil {
		return fmt.Errorf("initialize market data repository: %w", err)
	}
	limiter, err := ingestConfig.rateLimiter()
	if err != nil {
		return fmt.Errorf("initialize Binance rate limiter: %w", err)
	}
	httpClient, err := provider.NewHTTPClientWithLimiter(
		binance.ProviderID,
		&http.Client{Timeout: 15 * time.Second},
		provider.DefaultRetryPolicy(),
		limiter,
	)
	if err != nil {
		return fmt.Errorf("initialize Binance HTTP client: %w", err)
	}
	adapter, err := binance.NewSpotAdapter(httpClient, ingestConfig.BaseURL, map[string]string{
		ingestConfig.InstrumentID: ingestConfig.Symbol,
	})
	if err != nil {
		return fmt.Errorf("initialize Binance Spot adapter: %w", err)
	}
	registry := provider.NewRegistry()
	if err := registry.Register(adapter); err != nil {
		return fmt.Errorf("register Binance Spot adapter: %w", err)
	}
	defer registry.Close()

	registered, err := registry.Get(binance.ProviderID)
	if err != nil {
		return fmt.Errorf("resolve Binance Spot adapter: %w", err)
	}
	source, ok := registered.(marketdata.CandlePageSource)
	if !ok {
		return errors.New("registered Binance adapter does not implement candle ingestion")
	}
	ingestion, err := marketdata.NewIngestionService(source, repository)
	if err != nil {
		return fmt.Errorf("initialize market data ingestion: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger.Info("starting one-shot market data ingestion",
		"provider", binance.ProviderID,
		"instrument_id", ingestConfig.InstrumentID,
		"symbol", ingestConfig.Symbol,
		"timeframe", ingestConfig.Timeframe,
		"page_size", ingestConfig.PageSize,
		"max_pages", ingestConfig.MaxPages,
	)
	result, err := ingestion.Ingest(ctx, marketdata.IngestionRequest{
		InstrumentID: ingestConfig.InstrumentID,
		Timeframe:    ingestConfig.Timeframe,
		PageSize:     ingestConfig.PageSize,
		MaxPages:     ingestConfig.MaxPages,
	})
	if err != nil {
		return fmt.Errorf("ingest Binance candles: %w", err)
	}
	logger.Info("market data ingestion completed",
		"provider", result.ProviderID,
		"instrument_id", result.InstrumentID,
		"timeframe", result.Timeframe,
		"pages_fetched", result.PagesFetched,
		"candles_stored", result.CandlesStored,
		"has_more", result.HasMore,
	)
	return nil
}

