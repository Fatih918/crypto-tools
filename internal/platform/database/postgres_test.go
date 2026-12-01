package database

import (
	"context"
	"strings"
	"testing"
)

func TestOpenRejectsInvalidURL(t *testing.T) {
	t.Parallel()
	_, err := Open(context.Background(), PoolConfig{URL: "not a database URL"})
	if err == nil || !strings.Contains(err.Error(), "parse database URL") {
		t.Fatalf("expected URL parsing error, got %v", err)
	}
}

func TestOpenRejectsInvalidPoolBounds(t *testing.T) {
	t.Parallel()
	_, err := Open(context.Background(), PoolConfig{
		URL:      "postgres://user:pass@localhost:5432/cip",
		MaxConns: 2,
		MinConns: 3,
	})
	if err == nil || !strings.Contains(err.Error(), "max_conns") {
		t.Fatalf("expected pool bounds error, got %v", err)
	}
}
