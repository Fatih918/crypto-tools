// Package contracttest contains reusable checks for provider adapter implementations.
package contracttest

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/provider"
)

// Verify checks the provider-neutral adapter contract against an expected descriptor.
// It performs a bounded health check and closes the adapter during test cleanup.
func Verify(t *testing.T, adapter provider.Adapter, expected provider.Descriptor) {
	t.Helper()
	if adapter == nil {
		t.Fatal("provider adapter is required")
	}
	if err := expected.Validate(); err != nil {
		t.Fatalf("expected descriptor is invalid: %v", err)
	}

	t.Cleanup(func() {
		if err := adapter.Close(); err != nil {
			t.Errorf("adapter Close() error = %v", err)
		}
	})

	first := adapter.Descriptor()
	if err := first.Validate(); err != nil {
		t.Fatalf("adapter descriptor is invalid: %v", err)
	}
	if !reflect.DeepEqual(first, expected) {
		t.Fatalf("adapter descriptor = %#v, want %#v", first, expected)
	}
	if second := adapter.Descriptor(); !reflect.DeepEqual(second, first) {
		t.Fatalf("adapter descriptor changed between calls: first=%#v second=%#v", first, second)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := adapter.HealthCheck(ctx); err != nil {
		t.Fatalf("adapter HealthCheck() error = %v", err)
	}
}
