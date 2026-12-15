package api

// Unit tests for the handlers. They use the in-memory store, so they run in
// milliseconds with no AWS or LocalStack. The tests that check DynamoDB and
// S3 themselves are in the integration folder.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/patrick/go-finance-ci/store"
)

const carLoan = `{"id": "car", "principal": 25000, "rate": 0.045, "months": 60}`

func newTestServer() *Server { return NewServer(store.NewMemory()) }

// do sends one request (with a JSON Content-Type when there is a body).
func do(srv *Server, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

// mustCreate POSTs a loan and fails the test if that doesn't work.
func mustCreate(t *testing.T, srv *Server, body string) Loan {
	t.Helper()
	rec := do(srv, http.MethodPost, "/loans", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup: POST /loans status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	return decode[Loan](t, rec)
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(rec.Body).Decode(&v); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	return v
}

func TestHealthReturns200(t *testing.T) {
	if rec := do(newTestServer(), http.MethodGet, "/healthz", ""); rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want 200", rec.Code)
	}
}

func TestWrongMethodReturns405(t *testing.T) {
	if rec := do(newTestServer(), http.MethodPatch, "/loans/car", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PATCH status = %d, want 405", rec.Code)
	}
}
