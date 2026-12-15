package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestGetByIDReturnsLoan(t *testing.T) {
	srv := newTestServer()
	created := mustCreate(t, srv, carLoan)

	for _, path := range []string{"/loans/car", "/loans?id=car"} {
		rec := do(srv, http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, rec.Code)
		}
		if got := decode[Loan](t, rec); got != created {
			t.Errorf("GET %s = %+v, want %+v", path, got, created)
		}
	}
}

func TestGetWithNoParametersListsAll(t *testing.T) {
	srv := newTestServer()
	if got := decode[[]Loan](t, do(srv, http.MethodGet, "/loans", "")); len(got) != 0 {
		t.Fatalf("empty store listed %+v, want []", got)
	}
	mustCreate(t, srv, `{"id": "b", "principal": 1200, "rate": 0, "months": 12}`)
	mustCreate(t, srv, `{"id": "a", "principal": 1200, "rate": 0, "months": 12}`)

	rec := do(srv, http.MethodGet, "/loans", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	list := decode[[]Loan](t, rec)
	if len(list) != 2 || list[0].ID != "a" || list[1].ID != "b" {
		t.Errorf("got %+v, want loans a and b in order", list)
	}
}

func TestGetErrors(t *testing.T) {
	tests := []struct {
		name, path string
		want       int
	}{
		{"no such loan (path)", "/loans/missing", http.StatusNotFound},
		{"no such loan (query)", "/loans?id=missing", http.StatusNotFound},
		{"unknown parameter", "/loans?name=car", http.StatusBadRequest},
		{"empty id", "/loans?id=", http.StatusBadRequest},
		{"id given twice", "/loans?id=a&id=b", http.StatusBadRequest},
		{"id with bad characters", "/loans?id=car!", http.StatusBadRequest},
		{"id too long", "/loans/" + strings.Repeat("a", 65), http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(newTestServer(), http.MethodGet, tc.path, "")
			if rec.Code != tc.want {
				t.Errorf("GET %s status = %d, want %d", tc.path, rec.Code, tc.want)
			}
			if body := decode[map[string]string](t, rec); body["error"] == "" {
				t.Errorf("error response has no message: %v", body)
			}
		})
	}
}
