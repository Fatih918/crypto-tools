package provider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"
)

type Capability string

const (
	CapabilityAssetDiscovery     Capability = "asset.discovery"
	CapabilityInstrumentDiscovery Capability = "instrument.discovery"
	CapabilityHistoricalCandles   Capability = "market.candles.history"
	CapabilityLatestSnapshot      Capability = "market.snapshot.latest"
	CapabilityOrderBook            Capability = "market.orderbook"
	CapabilityTokenMetadata        Capability = "asset.token_metadata"
)

var (
	ErrUnsupportedCapability = errors.New("provider capability is unsupported")
	ErrRegistryClosed        = errors.New("provider registry is closed")
	ErrProviderNotFound      = errors.New("provider not found")
	ErrDuplicateProvider     = errors.New("provider already registered")
)

var providerIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,62}$`)

type Descriptor struct {
	ID           string
	Name         string
	Version      string
	Capabilities []Capability
}

func (d Descriptor) Validate() error {
	if !providerIDPattern.MatchString(d.ID) {
		return errors.New("provider id must be 2-63 lowercase letters, digits, underscores, or hyphens and start with a letter")
	}
	if d.Name == "" {
		return errors.New("provider name is required")
	}
	if d.Version == "" {
		return errors.New("provider version is required")
	}
	seen := make(map[Capability]struct{}, len(d.Capabilities))
	for _, capability := range d.Capabilities {
		if !knownCapability(capability) {
			return fmt.Errorf("unknown provider capability %q", capability)
		}
		if _, exists := seen[capability]; exists {
			return fmt.Errorf("duplicate provider capability %q", capability)
		}
		seen[capability] = struct{}{}
	}
	return nil
}

func knownCapability(capability Capability) bool {
	switch capability {
	case CapabilityAssetDiscovery, CapabilityInstrumentDiscovery,
		CapabilityHistoricalCandles, CapabilityLatestSnapshot,
		CapabilityOrderBook, CapabilityTokenMetadata:
		return true
	default:
		return false
	}
}

type Adapter interface {
	Descriptor() Descriptor
	HealthCheck(context.Context) error
	Close() error
}

type ProviderErrorCode string

const (
	ErrorCodeRateLimited  ProviderErrorCode = "rate_limited"
	ErrorCodeUnavailable  ProviderErrorCode = "unavailable"
	ErrorCodeTimeout      ProviderErrorCode = "timeout"
	ErrorCodeInvalidData  ProviderErrorCode = "invalid_data"
	ErrorCodeUnauthorized ProviderErrorCode = "unauthorized"
	ErrorCodeNotFound     ProviderErrorCode = "not_found"
	ErrorCodeUnknown      ProviderErrorCode = "unknown"
)

type ProviderError struct {
	ProviderID string
	Code       ProviderErrorCode
	Message    string
	Retryable  bool
	RetryAfter time.Duration
	Cause      error
}

func (e *ProviderError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Cause != nil {
		return fmt.Sprintf("provider %s (%s): %s: %v", e.ProviderID, e.Code, e.Message, e.Cause)
	}
	return fmt.Sprintf("provider %s (%s): %s", e.ProviderID, e.Code, e.Message)
}

func (e *ProviderError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

func UnsupportedCapability(providerID string, capability Capability) error {
	return fmt.Errorf("%w: provider %q does not implement %q", ErrUnsupportedCapability, providerID, capability)
}
