package provider

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	MaxInstrumentDiscoveryQueryLength = 256
	MaxInstrumentExternalIDLength      = 512
	MaxVenueCodeLength                 = 64
	MaxVenueSymbolLength               = 128
	MaxAssetExternalReferenceLength    = 512
	MaxInstrumentStepLength            = 128
)

type InstrumentMarketType string

const (
	InstrumentMarketSpot      InstrumentMarketType = "spot"
	InstrumentMarketPerpetual InstrumentMarketType = "perpetual"
	InstrumentMarketFuture    InstrumentMarketType = "future"
)

type InstrumentTradingStatus string

const (
	InstrumentStatusActive   InstrumentTradingStatus = "active"
	InstrumentStatusInactive InstrumentTradingStatus = "inactive"
	InstrumentStatusDelisted InstrumentTradingStatus = "delisted"
)

// InstrumentDiscoveryRequest filters one provider's venue listings. Asset
// references are provider-scoped external asset IDs, never canonical asset IDs.
type InstrumentDiscoveryRequest struct {
	Query           string
	VenueCode       string
	MarketType      InstrumentMarketType
	BaseExternalID  string
	QuoteExternalID string
	Cursor          string
	Limit           int
}

func (r InstrumentDiscoveryRequest) Validate() error {
	if err := (PageRequest{Cursor: r.Cursor, Limit: r.Limit}).Validate(); err != nil {
		return err
	}
	if !utf8.ValidString(r.Cursor) || len(r.Cursor) > MaxAssetDiscoveryCursorLength {
		return fmt.Errorf("instrument discovery cursor must be valid UTF-8 and at most %d bytes", MaxAssetDiscoveryCursorLength)
	}
	if !utf8.ValidString(r.Query) || utf8.RuneCountInString(r.Query) > MaxInstrumentDiscoveryQueryLength {
		return fmt.Errorf("instrument discovery query must be valid UTF-8 and at most %d characters", MaxInstrumentDiscoveryQueryLength)
	}
	if strings.TrimSpace(r.Query) != r.Query || strings.TrimSpace(r.VenueCode) != r.VenueCode ||
		strings.TrimSpace(r.BaseExternalID) != r.BaseExternalID || strings.TrimSpace(r.QuoteExternalID) != r.QuoteExternalID {
		return errors.New("instrument discovery filters must not contain surrounding whitespace")
	}
	if len(r.VenueCode) > MaxVenueCodeLength || len(r.BaseExternalID) > MaxAssetExternalReferenceLength ||
		len(r.QuoteExternalID) > MaxAssetExternalReferenceLength {
		return errors.New("instrument discovery filter exceeds its maximum length")
	}
	if r.MarketType != "" && !validInstrumentMarketType(r.MarketType) {
		return fmt.Errorf("unsupported instrument market type %q", r.MarketType)
	}
	return nil
}

// InstrumentCandidate is a normalized venue listing. Base and quote asset
// references remain provider-scoped until asset identity resolution succeeds.
type InstrumentCandidate struct {
	ExternalID       string
	VenueCode        string
	VenueSymbol      string
	MarketType       InstrumentMarketType
	Status           InstrumentTradingStatus
	BaseExternalID   string
	QuoteExternalID  string
	PriceTick        string
	QuantityStep     string
}

func (c InstrumentCandidate) Validate() error {
	if !validRequiredText(c.ExternalID, MaxInstrumentExternalIDLength) {
		return errors.New("instrument candidate external id is required, trimmed, and bounded")
	}
	if !validRequiredText(c.VenueCode, MaxVenueCodeLength) {
		return errors.New("instrument candidate venue code is required, trimmed, and bounded")
	}
	if !validRequiredText(c.VenueSymbol, MaxVenueSymbolLength) {
		return errors.New("instrument candidate venue symbol is required, trimmed, and bounded")
	}
	if !validRequiredText(c.BaseExternalID, MaxAssetExternalReferenceLength) ||
		!validRequiredText(c.QuoteExternalID, MaxAssetExternalReferenceLength) {
		return errors.New("instrument candidate base and quote external IDs are required and bounded")
	}
	if c.BaseExternalID == c.QuoteExternalID {
		return errors.New("instrument candidate base and quote assets must differ")
	}
	if !validInstrumentMarketType(c.MarketType) {
		return fmt.Errorf("unsupported instrument market type %q", c.MarketType)
	}
	if c.Status != InstrumentStatusActive && c.Status != InstrumentStatusInactive && c.Status != InstrumentStatusDelisted {
		return fmt.Errorf("unsupported instrument trading status %q", c.Status)
	}
	if err := validateOptionalPositiveDecimal("price tick", c.PriceTick); err != nil {
		return err
	}
	if err := validateOptionalPositiveDecimal("quantity step", c.QuantityStep); err != nil {
		return err
	}
	return nil
}

func validRequiredText(value string, max int) bool {
	return value != "" && value == strings.TrimSpace(value) && utf8.ValidString(value) && utf8.RuneCountInString(value) <= max
}

func validInstrumentMarketType(value InstrumentMarketType) bool {
	return value == InstrumentMarketSpot || value == InstrumentMarketPerpetual || value == InstrumentMarketFuture
}

var decimalPattern = regexp.MustCompile(`^[0-9]+(\\.[0-9]+)?package provider

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	MaxInstrumentDiscoveryQueryLength = 256
	MaxInstrumentExternalIDLength      = 512
	MaxVenueCodeLength                 = 64
	MaxVenueSymbolLength               = 128
	MaxAssetExternalReferenceLength    = 512
	MaxInstrumentStepLength            = 128
)

type InstrumentMarketType string

const (
	InstrumentMarketSpot      InstrumentMarketType = "spot"
	InstrumentMarketPerpetual InstrumentMarketType = "perpetual"
	InstrumentMarketFuture    InstrumentMarketType = "future"
)

type InstrumentTradingStatus string

const (
	InstrumentStatusActive   InstrumentTradingStatus = "active"
	InstrumentStatusInactive InstrumentTradingStatus = "inactive"
	InstrumentStatusDelisted InstrumentTradingStatus = "delisted"
)

// InstrumentDiscoveryRequest filters one provider's venue listings. Asset
// references are provider-scoped external asset IDs, never canonical asset IDs.
type InstrumentDiscoveryRequest struct {
	Query           string
	VenueCode       string
	MarketType      InstrumentMarketType
	BaseExternalID  string
	QuoteExternalID string
	Cursor          string
	Limit           int
}

func (r InstrumentDiscoveryRequest) Validate() error {
	if err := (PageRequest{Cursor: r.Cursor, Limit: r.Limit}).Validate(); err != nil {
		return err
	}
	if !utf8.ValidString(r.Cursor) || len(r.Cursor) > MaxAssetDiscoveryCursorLength {
		return fmt.Errorf("instrument discovery cursor must be valid UTF-8 and at most %d bytes", MaxAssetDiscoveryCursorLength)
	}
	if !utf8.ValidString(r.Query) || utf8.RuneCountInString(r.Query) > MaxInstrumentDiscoveryQueryLength {
		return fmt.Errorf("instrument discovery query must be valid UTF-8 and at most %d characters", MaxInstrumentDiscoveryQueryLength)
	}
	if strings.TrimSpace(r.Query) != r.Query || strings.TrimSpace(r.VenueCode) != r.VenueCode ||
		strings.TrimSpace(r.BaseExternalID) != r.BaseExternalID || strings.TrimSpace(r.QuoteExternalID) != r.QuoteExternalID {
		return errors.New("instrument discovery filters must not contain surrounding whitespace")
	}
	if len(r.VenueCode) > MaxVenueCodeLength || len(r.BaseExternalID) > MaxAssetExternalReferenceLength ||
		len(r.QuoteExternalID) > MaxAssetExternalReferenceLength {
		return errors.New("instrument discovery filter exceeds its maximum length")
	}
	if r.MarketType != "" && !validInstrumentMarketType(r.MarketType) {
		return fmt.Errorf("unsupported instrument market type %q", r.MarketType)
	}
	return nil
}

// InstrumentCandidate is a normalized venue listing. Base and quote asset
// references remain provider-scoped until asset identity resolution succeeds.
type InstrumentCandidate struct {
	ExternalID       string
	VenueCode        string
	VenueSymbol      string
	MarketType       InstrumentMarketType
	Status           InstrumentTradingStatus
	BaseExternalID   string
	QuoteExternalID  string
	PriceTick        string
	QuantityStep     string
}

func (c InstrumentCandidate) Validate() error {
	if !validRequiredText(c.ExternalID, MaxInstrumentExternalIDLength) {
		return errors.New("instrument candidate external id is required, trimmed, and bounded")
	}
	if !validRequiredText(c.VenueCode, MaxVenueCodeLength) {
		return errors.New("instrument candidate venue code is required, trimmed, and bounded")
	}
	if !validRequiredText(c.VenueSymbol, MaxVenueSymbolLength) {
		return errors.New("instrument candidate venue symbol is required, trimmed, and bounded")
	}
	if !validRequiredText(c.BaseExternalID, MaxAssetExternalReferenceLength) ||
		!validRequiredText(c.QuoteExternalID, MaxAssetExternalReferenceLength) {
		return errors.New("instrument candidate base and quote external IDs are required and bounded")
	}
	if c.BaseExternalID == c.QuoteExternalID {
		return errors.New("instrument candidate base and quote assets must differ")
	}
	if !validInstrumentMarketType(c.MarketType) {
		return fmt.Errorf("unsupported instrument market type %q", c.MarketType)
	}
	if c.Status != InstrumentStatusActive && c.Status != InstrumentStatusInactive && c.Status != InstrumentStatusDelisted {
		return fmt.Errorf("unsupported instrument trading status %q", c.Status)
	}
	if err := validateOptionalPositiveDecimal("price tick", c.PriceTick); err != nil {
		return err
	}
	if err := validateOptionalPositiveDecimal("quantity step", c.QuantityStep); err != nil {
		return err
	}
	return nil
}

func validRequiredText(value string, max int) bool {
	return value != "" && value == strings.TrimSpace(value) && utf8.ValidString(value) && utf8.RuneCountInString(value) <= max
}

func validInstrumentMarketType(value InstrumentMarketType) bool {
	return value == InstrumentMarketSpot || value == InstrumentMarketPerpetual || value == InstrumentMarketFuture
}

)

func validateOptionalPositiveDecimal(field, value string) error {
	if value == "" {
		return nil
	}
	if len(value) > MaxInstrumentStepLength || strings.TrimSpace(value) != value {
		return fmt.Errorf("instrument candidate %s must be trimmed and at most %d bytes", field, MaxInstrumentStepLength)
	}
	if !decimalPattern.MatchString(value) {
		return fmt.Errorf("instrument candidate %s must use plain decimal notation", field)
	}
	rational, ok := new(big.Rat).SetString(value)
	if !ok || rational.Sign() <= 0 {
		return fmt.Errorf("instrument candidate %s must be a positive decimal", field)
	}
	return nil
}

type InstrumentDiscoveryAdapter interface {
	Adapter
	DiscoverInstruments(context.Context, InstrumentDiscoveryRequest) (Page[InstrumentCandidate], error)
}

func ValidateInstrumentDiscoveryPage(request InstrumentDiscoveryRequest, page Page[InstrumentCandidate]) error {
	if err := request.Validate(); err != nil {
		return fmt.Errorf("invalid instrument discovery request: %w", err)
	}
	if err := page.Validate(); err != nil {
		return fmt.Errorf("invalid instrument discovery page: %w", err)
	}
	if len(page.NextCursor) > MaxAssetDiscoveryCursorLength || !utf8.ValidString(page.NextCursor) {
		return fmt.Errorf("instrument discovery next cursor must be valid UTF-8 and at most %d bytes", MaxAssetDiscoveryCursorLength)
	}
	if len(page.Items) > request.Limit {
		return fmt.Errorf("instrument discovery page contains %d items; limit is %d", len(page.Items), request.Limit)
	}
	seen := make(map[string]struct{}, len(page.Items))
	for i, candidate := range page.Items {
		if err := candidate.Validate(); err != nil {
			return fmt.Errorf("instrument discovery item %d: %w", i, err)
		}
		if _, exists := seen[candidate.ExternalID]; exists {
			return fmt.Errorf("instrument discovery page contains duplicate external id %q", candidate.ExternalID)
		}
		seen[candidate.ExternalID] = struct{}{}
	}
	return nil
}

func ValidateInstrumentDiscoveryAdapter(adapter InstrumentDiscoveryAdapter) error {
	if adapter == nil {
		return errors.New("instrument discovery adapter is required")
	}
	descriptor := adapter.Descriptor()
	if err := descriptor.Validate(); err != nil {
		return fmt.Errorf("invalid provider descriptor: %w", err)
	}
	for _, capability := range descriptor.Capabilities {
		if capability == CapabilityInstrumentDiscovery {
			return nil
		}
	}
	return fmt.Errorf("%w: provider %q does not advertise %q", ErrUnsupportedCapability, descriptor.ID, CapabilityInstrumentDiscovery)
}
