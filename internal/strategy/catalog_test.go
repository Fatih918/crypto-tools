package strategy

import (
	"errors"
	"testing"

	backtest "github.com/Fatih918/crypto-tools/internal/backtest"
)

func TestCatalogRegistersAndResolvesExactVersion(t *testing.T) {
	catalog := NewCatalog()
	definition := testDefinition()
	if err := catalog.Register(definition); err != nil {
		t.Fatalf("register: %v", err)
	}
	resolved, err := catalog.Resolve(definition.Identity)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.Identity != definition.Identity {
		t.Fatalf("identity mismatch: %+v", resolved.Identity)
	}
	if _, err := catalog.Resolve(backtest.StrategyIdentity{ID: definition.Identity.ID, Version: 2}); !errors.Is(err, ErrDefinitionNotFound) {
		t.Fatalf("expected exact-version miss, got %v", err)
	}
}

func TestCatalogRejectsReplacementAndProtectsStoredDefinition(t *testing.T) {
	catalog := NewCatalog()
	definition := testDefinition()
	if err := catalog.Register(definition); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Register(definition); !errors.Is(err, ErrDefinitionConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}

	definition.Name = "mutated before resolve"
	definition.Parameters[0].Default[0] = '9'
	resolved, err := catalog.Resolve(testDefinition().Identity)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Name != "Pattern Pullback" || string(resolved.Parameters[0].Default) != "20" {
		t.Fatalf("catalog state was mutated: %+v", resolved)
	}
	resolved.Parameters[0].Default[0] = '8'
	again, err := catalog.Resolve(testDefinition().Identity)
	if err != nil {
		t.Fatal(err)
	}
	if string(again.Parameters[0].Default) != "20" {
		t.Fatalf("resolved value mutated catalog: %s", again.Parameters[0].Default)
	}
}

func TestCatalogListIsStableAndSorted(t *testing.T) {
	catalog := NewCatalog()
	first := testDefinition()
	second := testDefinition()
	second.Identity.Version = 2
	other := testDefinition()
	other.Identity.ID = "alpha"
	for _, definition := range []Definition{first, second, other} {
		if err := catalog.Register(definition); err != nil {
			t.Fatal(err)
		}
	}
	listed := catalog.List()
	if len(listed) != 3 {
		t.Fatalf("got %d definitions", len(listed))
	}
	if listed[0].Identity.ID != "alpha" || listed[1].Identity.Version != 1 || listed[2].Identity.Version != 2 {
		t.Fatalf("unexpected catalog order: %+v", []backtest.StrategyIdentity{listed[0].Identity, listed[1].Identity, listed[2].Identity})
	}
}
