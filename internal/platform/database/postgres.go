package database

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultMaxConns      int32 = 10
	defaultMinConns      int32 = 1
	defaultHealthTimeout       = 3 * time.Second
)

type PoolConfig struct {
	URL           string
	MaxConns      int32
	MinConns      int32
	HealthTimeout time.Duration
}

// Open creates and verifies a bounded PostgreSQL pool. The caller owns its lifecycle.
func Open(ctx context.Context, cfg PoolConfig) (*pgxpool.Pool, error) {
	if _, err := url.ParseRequestURI(cfg.URL); err != nil {
		return nil, fmt.Errorf("parse database URL: %w", err)
	}

	parsed, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("parse PostgreSQL pool config: %w", err)
	}

	maxConns := cfg.MaxConns
	if maxConns == 0 {
		maxConns = defaultMaxConns
	}
	minConns := cfg.MinConns
	if minConns == 0 {
		minConns = defaultMinConns
	}
	if maxConns < 1 || minConns < 0 || minConns > maxConns {
		return nil, errors.New("database pool requires max_conns >= 1 and 0 <= min_conns <= max_conns")
	}

	parsed.MaxConns = maxConns
	parsed.MinConns = minConns
	pool, err := pgxpool.NewWithConfig(ctx, parsed)
	if err != nil {
		return nil, fmt.Errorf("create PostgreSQL pool: %w", err)
	}

	timeout := cfg.HealthTimeout
	if timeout <= 0 {
		timeout = defaultHealthTimeout
	}
	pingCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping PostgreSQL: %w", err)
	}
	return pool, nil
}
