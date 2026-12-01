package provider_test

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/provider"
	"github.com/Fatih918/crypto-tools/internal/provider/contracttest"
)

//go:embed testdata/fixtures/health.json
var healthFixture []byte

type fixtureHealthResponse struct {
	Status   string `json:"status"`
	Provider string `json:"provider"`
}

type fixtureAdapter struct {
	endpoint string
	client   *http.Client
	mu       sync.Mutex
	closed   bool
}

func (a *fixtureAdapter) Descriptor() provider.Descriptor {
	return provider.Descriptor{
		ID:           "fixture-provider",
		Name:         "Deterministic Fixture Provider",
		Version:      "1.0.0",
		Capabilities: []provider.Capability{provider.CapabilityLatestSnapshot},
	}
}

func (a *fixtureAdapter) HealthCheck(ctx context.Context) error {
	a.mu.Lock()
	closed := a.closed
	a.mu.Unlock()
	if closed {
		return errors.New("fixture adapter is closed")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.endpoint, nil)
	if err != nil {
		return err
	}
	response, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("fixture health endpoint returned non-200 status")
	}

	var payload fixtureHealthResponse
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return err
	}
	if payload.Status != "ok" || payload.Provider != "fixture-provider" {
		return errors.New("fixture health response did not match the expected provider")
	}
	return nil
}

func (a *fixtureAdapter) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return nil
	}
	a.closed = true
	a.client.CloseIdleConnections()
	return nil
}

func TestFixtureAdapterSatisfiesProviderContract(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.Copy(w, bytes.NewReader(healthFixture))
	}))
	t.Cleanup(server.Close)

	adapter := &fixtureAdapter{
		endpoint: server.URL,
		client:   &http.Client{Timeout: 500 * time.Millisecond},
	}
	expected := provider.Descriptor{
		ID:           "fixture-provider",
		Name:         "Deterministic Fixture Provider",
		Version:      "1.0.0",
		Capabilities: []provider.Capability{provider.CapabilityLatestSnapshot},
	}
	contracttest.Verify(t, adapter, expected)
}

func TestFixtureAdapterHealthCheckRejectsClosedAdapter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.Copy(w, bytes.NewReader(healthFixture))
	}))
	defer server.Close()

	adapter := &fixtureAdapter{endpoint: server.URL, client: server.Client()}
	if err := adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := adapter.HealthCheck(context.Background()); err == nil {
		t.Fatal("HealthCheck() after Close() expected an error")
	}
}
