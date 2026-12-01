package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	minRateLimitInterval = time.Millisecond
	maxRateLimitBurst    = 1000
)

// RequestLimiter gates individual outbound provider HTTP attempts.
type RequestLimiter interface {
	Wait(context.Context) error
}

// RateLimiter is a concurrency-safe token bucket intended to be owned by one provider adapter.
type RateLimiter struct {
	providerID string
	interval   time.Duration
	burst      float64

	mu         sync.Mutex
	tokens     float64
	lastRefill time.Time
}

// NewRateLimiter creates a per-provider token bucket. The bucket starts full.
func NewRateLimiter(providerID string, interval time.Duration, burst int) (*RateLimiter, error) {
	if strings.TrimSpace(providerID) == "" {
		return nil, errors.New("provider id is required")
	}
	if interval < minRateLimitInterval {
		return nil, fmt.Errorf("rate limit interval must be at least %s", minRateLimitInterval)
	}
	if burst < 1 || burst > maxRateLimitBurst {
		return nil, fmt.Errorf("rate limit burst must be between 1 and %d", maxRateLimitBurst)
	}
	return &RateLimiter{
		providerID: providerID,
		interval:   interval,
		burst:      float64(burst),
		tokens:     float64(burst),
		lastRefill: time.Now(),
	}, nil
}

// Wait blocks until one request token is available or the context is canceled.
func (l *RateLimiter) Wait(ctx context.Context) error {
	if ctx == nil {
		return errors.New("rate limit context is required")
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		now := time.Now()
		l.mu.Lock()
		elapsed := now.Sub(l.lastRefill)
		if elapsed > 0 {
			l.tokens += float64(elapsed) / float64(l.interval)
			if l.tokens > l.burst {
				l.tokens = l.burst
			}
			l.lastRefill = now
		}
		if l.tokens >= 1 {
			l.tokens--
			l.mu.Unlock()
			return nil
		}
		delay := time.Duration((1 - l.tokens) * float64(l.interval))
		if delay < time.Millisecond {
			delay = time.Millisecond
		}
		l.mu.Unlock()

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return ctx.Err()
		case <-timer.C:
		}
	}
}
