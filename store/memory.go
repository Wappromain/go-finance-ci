package store

import (
	"context"
	"sort"
	"sync"
)

// Memory is an in-memory Store for unit tests. It follows the same rules as
// the AWS store (duplicate IDs fail, updates need an existing ID).
type Memory struct {
	mu    sync.Mutex
	loans map[string]Loan
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory { return &Memory{loans: make(map[string]Loan)} }

func (m *Memory) Create(_ context.Context, l Loan) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.loans[l.ID]; ok {
		return ErrExists
	}
	m.loans[l.ID] = l
	return nil
}

func (m *Memory) Get(_ context.Context, id string) (Loan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.loans[id]
	if !ok {
		return Loan{}, ErrNotFound
	}
	return l, nil
}

func (m *Memory) List(_ context.Context) ([]Loan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]Loan, 0, len(m.loans))
	for _, l := range m.loans {
		list = append(list, l)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list, nil
}

func (m *Memory) Update(_ context.Context, l Loan) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.loans[l.ID]; !ok {
		return ErrNotFound
	}
	m.loans[l.ID] = l
	return nil
}

func (m *Memory) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.loans[id]; !ok {
		return ErrNotFound
	}
	delete(m.loans, id)
	return nil
}

func (m *Memory) Ping(context.Context) error { return nil }
