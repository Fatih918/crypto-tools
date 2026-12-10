package backtest

import (
	"context"
	"errors"
	"fmt"
	"sync"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
)

var (
	ErrStrategyExecutorNotFound = errors.New("backtest strategy executor not found")
	ErrStrategyExecutorConflict = errors.New("backtest strategy executor already registered")
)

type StrategyExecutionInput struct {
	Manifest domain.BacktestRunManifest
	Candles  []marketdata.Candle
}

// StrategyExecutor is an exact, versioned strategy implementation. Implementors
// must be deterministic for the same manifest and finalized candle input.
type StrategyExecutor interface {
	Identity() domain.StrategyIdentity
	Execute(context.Context, StrategyExecutionInput) ([]domain.PortfolioSignal, error)
}

type StrategyExecutorRegistry struct {
	mu        sync.RWMutex
	executors map[string]StrategyExecutor
}

func NewStrategyExecutorRegistry() *StrategyExecutorRegistry {
	return &StrategyExecutorRegistry{executors: make(map[string]StrategyExecutor)}
}

func (r *StrategyExecutorRegistry) Register(executor StrategyExecutor) error {
	if r == nil {
		return errors.New("strategy executor registry is not initialized")
	}
	if executor == nil {
		return errors.New("strategy executor is required")
	}
	identity := executor.Identity()
	if err := identity.Validate(); err != nil {
		return fmt.Errorf("strategy executor identity: %w", err)
	}
	key := strategyIdentityKey(identity)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.executors[key]; exists {
		return fmt.Errorf("%w: %s@%d", ErrStrategyExecutorConflict, identity.ID, identity.Version)
	}
	r.executors[key] = executor
	return nil
}

func (r *StrategyExecutorRegistry) Resolve(identity domain.StrategyIdentity) (StrategyExecutor, error) {
	if r == nil {
		return nil, errors.New("strategy executor registry is not initialized")
	}
	if err := identity.Validate(); err != nil {
		return nil, fmt.Errorf("strategy identity: %w", err)
	}
	r.mu.RLock()
	executor := r.executors[strategyIdentityKey(identity)]
	r.mu.RUnlock()
	if executor == nil {
		return nil, fmt.Errorf("%w: %s@%d", ErrStrategyExecutorNotFound, identity.ID, identity.Version)
	}
	return executor, nil
}

func strategyIdentityKey(identity domain.StrategyIdentity) string {
	return fmt.Sprintf("%s\x00%d", identity.ID, identity.Version)
}
