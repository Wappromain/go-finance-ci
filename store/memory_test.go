package store

import (
	"context"
	"errors"
	"testing"
)

func TestMemoryFollowsStoreRules(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()
	l := Loan{ID: "car", Principal: 1200, Months: 12, MonthlyPayment: 100}

	if err := m.Create(ctx, l); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := m.Create(ctx, l); !errors.Is(err, ErrExists) {
		t.Errorf("second Create error = %v, want ErrExists", err)
	}
	if got, err := m.Get(ctx, "car"); err != nil || got != l {
		t.Errorf("Get = %+v, %v; want %+v", got, err, l)
	}
	if err := m.Update(ctx, Loan{ID: "nope"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("Update unknown error = %v, want ErrNotFound", err)
	}
	if err := m.Delete(ctx, "car"); err != nil {
		t.Errorf("Delete: %v", err)
	}
	if _, err := m.Get(ctx, "car"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get after Delete error = %v, want ErrNotFound", err)
	}
}

func TestValidID(t *testing.T) {
	for id, want := range map[string]bool{
		"car-2026": true, "A_1": true, "": false, "has space": false,
		"../etc": false, "slash/id": false,
		"0123456789012345678901234567890123456789012345678901234567890123":  true,  // 64
		"01234567890123456789012345678901234567890123456789012345678901234": false, // 65
	} {
		if got := ValidID(id); got != want {
			t.Errorf("ValidID(%q) = %v, want %v", id, got, want)
		}
	}
}
