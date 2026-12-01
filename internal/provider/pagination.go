package provider

import (
	"errors"
	"fmt"
)

const (
	DefaultPageSize = 100
	MaxPageSize     = 1000
)

// PageRequest describes one page fetch. Cursor is opaque to callers and is
// interpreted only by the provider adapter. An empty cursor requests the first page.
type PageRequest struct {
	Cursor string
	Limit  int
}

// Validate checks the provider-neutral pagination request bounds.
func (r PageRequest) Validate() error {
	if r.Limit < 1 || r.Limit > MaxPageSize {
		return fmt.Errorf("page limit must be between 1 and %d", MaxPageSize)
	}
	return nil
}

// Page contains one normalized page of provider results.
type Page[T any] struct {
	Items      []T
	NextCursor string
	HasMore    bool
}

// Validate checks that continuation metadata is internally consistent.
func (p Page[T]) Validate() error {
	if p.HasMore && p.NextCursor == "" {
		return errors.New("next cursor is required when more pages are available")
	}
	if !p.HasMore && p.NextCursor != "" {
		return errors.New("next cursor must be empty when no more pages are available")
	}
	return nil
}
