package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateLoanReturns201(t *testing.T) {
	srv := newTestServer()
	rec := do(srv, http.MethodPost, "/loans", carLoan)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	if loc := rec.Header().Get("Location"); loc != "/loans/car" {
		t.Errorf("Location = %q, want /loans/car", loc)
	}
	got := decode[Loan](t, rec)
	want := Loan{ID: "car", Principal: 25000, Rate: 0.045, Months: 60, MonthlyPayment: 466.08}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestCreateDuplicateReturns409(t *testing.T) {
	srv := newTestServer()
	mustCreate(t, srv, carLoan)
	if rec := do(srv, http.MethodPost, "/loans", carLoan); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate POST status = %d, want 409", rec.Code)
	}
}

func TestCreateBadInput(t *testing.T) {
	tests := []struct{ name, body string }{
		{"empty body", ""},
		{"not JSON", "principal=100"},
		{"missing id", `{"principal": 100, "rate": 0, "months": 12}`},
		{"bad id", `{"id": "a b", "principal": 100, "rate": 0, "months": 12}`},
		{"unknown field", `{"id": "a", "princpal": 100, "rate": 0, "months": 12}`},
		{"two objects", `{"id": "a", "principal": 100, "rate": 0, "months": 12} {}`},
		{"zero principal", `{"id": "a", "principal": 0, "rate": 0.05, "months": 12}`},
		{"negative rate", `{"id": "a", "principal": 100, "rate": -0.01, "months": 12}`},
		{"zero months", `{"id": "a", "principal": 100, "rate": 0.05, "months": 0}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/loans", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			newTestServer().ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400 (%s)", rec.Code, rec.Body)
			}
		})
	}
}

func TestCreateRequiresJSONContentType(t *testing.T) {
	for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded"} {
		req := httptest.NewRequest(http.MethodPost, "/loans", strings.NewReader(carLoan))
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		newTestServer().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("Content-Type %q: status = %d, want 415", ct, rec.Code)
		}
	}
	// A charset parameter is still JSON.
	req := httptest.NewRequest(http.MethodPost, "/loans", strings.NewReader(carLoan))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	rec := httptest.NewRecorder()
	newTestServer().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Errorf("application/json; charset=utf-8: status = %d, want 201", rec.Code)
	}
}
