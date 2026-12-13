package strategy

import (
	"errors"
	"fmt"
	"sort"
	"sync"

	backtest "github.com/Fatih918/crypto-tools/internal/backtest"
)

var (
	ErrDefinitionNotFound = errors.New("strategy definition not found")
	ErrDefinitionConflict = errors.New("strategy definition already registered")
)

// Catalog is an append-only in-memory catalog. A published ID/version cannot be
// replaced; behavior changes must be registered under a new version.
type Catalog struct {
	mu          sync.RWMutex
	definitions map[string]Definition
}

func NewCatalog() *Catalog {
	return &Catalog{definitions: make(map[string]Definition)}
}

func (c *Catalog) Register(definition Definition) error {
	if c == nil {
		return errors.New("strategy catalog is not initialized")
	}
	if err := definition.Validate(); err != nil {
		return fmt.Errorf("strategy definition: %w", err)
	}
	key := identityKey(definition.Identity)
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.definitions[key]; exists {
		return fmt.Errorf("%w: %s@%d", ErrDefinitionConflict, definition.Identity.ID, definition.Identity.Version)
	}
	c.definitions[key] = cloneDefinition(definition)
	return nil
}

func (c *Catalog) Resolve(identity backtest.StrategyIdentity) (Definition, error) {
	if c == nil {
		return Definition{}, errors.New("strategy catalog is not initialized")
	}
	if err := identity.Validate(); err != nil {
		return Definition{}, fmt.Errorf("strategy identity: %w", err)
	}
	c.mu.RLock()
	definition, exists := c.definitions[identityKey(identity)]
	c.mu.RUnlock()
	if !exists {
		return Definition{}, fmt.Errorf("%w: %s@%d", ErrDefinitionNotFound, identity.ID, identity.Version)
	}
	return cloneDefinition(definition), nil
}

func (c *Catalog) List() []Definition {
	if c == nil {
		return []Definition{}
	}
	c.mu.RLock()
	definitions := make([]Definition, 0, len(c.definitions))
	for _, definition := range c.definitions {
		definitions = append(definitions, cloneDefinition(definition))
	}
	c.mu.RUnlock()
	sort.Slice(definitions, func(i, j int) bool {
		if definitions[i].Identity.ID == definitions[j].Identity.ID {
			return definitions[i].Identity.Version < definitions[j].Identity.Version
		}
		return definitions[i].Identity.ID < definitions[j].Identity.ID
	})
	return definitions
}

func identityKey(identity backtest.StrategyIdentity) string {
	return fmt.Sprintf("%s\x00%d", identity.ID, identity.Version)
}
