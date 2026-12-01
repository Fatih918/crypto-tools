package provider

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

type Registry struct {
	mu        sync.RWMutex
	adapters  map[string]Adapter
	closed    bool
}

func NewRegistry() *Registry {
	return &Registry{adapters: make(map[string]Adapter)}
}

func (r *Registry) Register(adapter Adapter) error {
	if adapter == nil {
		return errors.New("provider adapter is required")
	}
	descriptor := adapter.Descriptor()
	if err := descriptor.Validate(); err != nil {
		return fmt.Errorf("validate provider descriptor: %w", err)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrRegistryClosed
	}
	if _, exists := r.adapters[descriptor.ID]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateProvider, descriptor.ID)
	}
	r.adapters[descriptor.ID] = adapter
	return nil
}

func (r *Registry) Get(id string) (Adapter, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		return nil, ErrRegistryClosed
	}
	adapter, exists := r.adapters[id]
	if !exists {
		return nil, fmt.Errorf("%w: %s", ErrProviderNotFound, id)
	}
	return adapter, nil
}

func (r *Registry) List() []Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	descriptors := make([]Descriptor, 0, len(r.adapters))
	for _, adapter := range r.adapters {
		descriptor := adapter.Descriptor()
		descriptor.Capabilities = append([]Capability(nil), descriptor.Capabilities...)
		descriptors = append(descriptors, descriptor)
	}
	sort.Slice(descriptors, func(i, j int) bool { return descriptors[i].ID < descriptors[j].ID })
	return descriptors
}

func (r *Registry) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	adapters := make([]Adapter, 0, len(r.adapters))
	for _, adapter := range r.adapters {
		adapters = append(adapters, adapter)
	}
	r.adapters = nil
	r.mu.Unlock()

	var closeErrors []error
	for _, adapter := range adapters {
		if err := adapter.Close(); err != nil {
			closeErrors = append(closeErrors, err)
		}
	}
	return errors.Join(closeErrors...)
}
