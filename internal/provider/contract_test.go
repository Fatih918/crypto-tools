package provider

import (
	"context"
	"errors"
	"testing"
	"time"
)

type testAdapter struct {
	descriptor Descriptor
	healthErr  error
	closeErr   error
	closed     bool
}

func (a *testAdapter) Descriptor() Descriptor            { return a.descriptor }
func (a *testAdapter) HealthCheck(context.Context) error { return a.healthErr }
func (a *testAdapter) Close() error                      { a.closed = true; return a.closeErr }

func validAdapter(id string) *testAdapter {
	return &testAdapter{descriptor: Descriptor{
		ID: id, Name: "Test Provider", Version: "1.0.0",
		Capabilities: []Capability{CapabilityHistoricalCandles},
	}}
}

func TestDescriptorValidate(t *testing.T) {
	tests := []struct {
		name    string
		edit    func(*Descriptor)
		wantErr bool
	}{
		{name: "valid"},
		{name: "invalid id", edit: func(d *Descriptor) { d.ID = "Bad ID" }, wantErr: true},
		{name: "missing name", edit: func(d *Descriptor) { d.Name = "" }, wantErr: true},
		{name: "missing version", edit: func(d *Descriptor) { d.Version = "" }, wantErr: true},
		{name: "unknown capability", edit: func(d *Descriptor) { d.Capabilities = []Capability{"vendor.magic"} }, wantErr: true},
		{name: "duplicate capability", edit: func(d *Descriptor) { d.Capabilities = []Capability{CapabilityOrderBook, CapabilityOrderBook} }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			descriptor := validAdapter("test-provider").descriptor
			if tt.edit != nil {
				tt.edit(&descriptor)
			}
			err := descriptor.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestRegistryRegisterGetAndList(t *testing.T) {
	registry := NewRegistry()
	first, second := validAdapter("zeta"), validAdapter("alpha")
	if err := registry.Register(first); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(second); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Get("missing"); !errors.Is(err, ErrProviderNotFound) {
		t.Fatalf("Get() error = %v", err)
	}
	if err := registry.Register(validAdapter("alpha")); !errors.Is(err, ErrDuplicateProvider) {
		t.Fatalf("Register() error = %v", err)
	}

	got, err := registry.Get("alpha")
	if err != nil || got != second {
		t.Fatalf("Get() = %v, %v", got, err)
	}
	descriptors := registry.List()
	if len(descriptors) != 2 || descriptors[0].ID != "alpha" || descriptors[1].ID != "zeta" {
		t.Fatalf("List() not sorted: %#v", descriptors)
	}
	descriptors[0].Capabilities[0] = CapabilityOrderBook
	if registry.List()[0].Capabilities[0] != CapabilityHistoricalCandles {
		t.Fatal("List() exposed mutable capability storage")
	}
}

func TestRegistryCloseIsIdempotentAndClosesAdapters(t *testing.T) {
	registry := NewRegistry()
	adapter := validAdapter("test-provider")
	if err := registry.Register(adapter); err != nil {
		t.Fatal(err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	if !adapter.closed {
		t.Fatal("adapter was not closed")
	}
	if err := registry.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
	if _, err := registry.Get("test-provider"); !errors.Is(err, ErrRegistryClosed) {
		t.Fatalf("Get() after close error = %v", err)
	}
	if err := registry.Register(validAdapter("other-provider")); !errors.Is(err, ErrRegistryClosed) {
		t.Fatalf("Register() after close error = %v", err)
	}
}

func TestRegistryCloseJoinsErrors(t *testing.T) {
	registry := NewRegistry()
	want := errors.New("close failed")
	adapter := validAdapter("test-provider")
	adapter.closeErr = want
	if err := registry.Register(adapter); err != nil {
		t.Fatal(err)
	}
	if err := registry.Close(); !errors.Is(err, want) {
		t.Fatalf("Close() error = %v", err)
	}
}

func TestProviderErrorUnwrap(t *testing.T) {
	cause := errors.New("network timeout")
	err := &ProviderError{
		ProviderID: "test-provider", Code: ErrorCodeTimeout,
		Message: "request timed out", Retryable: true,
		RetryAfter: 250 * time.Millisecond, Cause: cause,
	}
	if !errors.Is(err, cause) {
		t.Fatal("ProviderError does not unwrap its cause")
	}
}
