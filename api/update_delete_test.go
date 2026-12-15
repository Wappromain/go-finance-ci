package api

import (
	"net/http"
	"testing"
)

func TestUpdateLoanReturns200(t *testing.T) {
	srv := newTestServer()
	mustCreate(t, srv, carLoan)

	rec := do(srv, http.MethodPut, "/loans/car", `{"principal": 1200, "rate": 0, "months": 12}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	want := Loan{ID: "car", Principal: 1200, Rate: 0, Months: 12, MonthlyPayment: 100}
	if got := decode[Loan](t, rec); got != want {
		t.Errorf("PUT returned %+v, want %+v", got, want)
	}
	// The change sticks: a later GET sees it.
	if got := decode[Loan](t, do(srv, http.MethodGet, "/loans/car", "")); got != want {
		t.Errorf("GET after PUT = %+v, want %+v", got, want)
	}
}

func TestUpdateErrors(t *testing.T) {
	tests := []struct {
		name, path, body string
		want             int
	}{
		{"no such loan", "/loans/missing", `{"principal": 1200, "rate": 0, "months": 12}`, http.StatusNotFound},
		{"no id in URL", "/loans/", `{"principal": 1200, "rate": 0, "months": 12}`, http.StatusNotFound},
		{"bad id", "/loans/car!", `{"principal": 1200, "rate": 0, "months": 12}`, http.StatusBadRequest},
		{"body id differs", "/loans/car", `{"id": "other", "principal": 1200, "rate": 0, "months": 12}`, http.StatusBadRequest},
		{"invalid values", "/loans/car", `{"principal": -5, "rate": 0, "months": 12}`, http.StatusBadRequest},
		{"no body", "/loans/car", "", http.StatusUnsupportedMediaType},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer()
			mustCreate(t, srv, carLoan)
			if rec := do(srv, http.MethodPut, tc.path, tc.body); rec.Code != tc.want {
				t.Errorf("PUT %s status = %d, want %d (%s)", tc.path, rec.Code, tc.want, rec.Body)
			}
		})
	}
}

func TestDeleteLoanReturns204(t *testing.T) {
	srv := newTestServer()
	mustCreate(t, srv, carLoan)

	rec := do(srv, http.MethodDelete, "/loans/car", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE status = %d, want 204", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("204 response has a body: %q", rec.Body)
	}
	if rec := do(srv, http.MethodGet, "/loans/car", ""); rec.Code != http.StatusNotFound {
		t.Errorf("GET after DELETE status = %d, want 404", rec.Code)
	}
}

func TestDeleteErrors(t *testing.T) {
	srv := newTestServer()
	if rec := do(srv, http.MethodDelete, "/loans/missing", ""); rec.Code != http.StatusNotFound {
		t.Errorf("DELETE missing status = %d, want 404", rec.Code)
	}
	if rec := do(srv, http.MethodDelete, "/loans/car!", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("DELETE bad id status = %d, want 400", rec.Code)
	}
}
