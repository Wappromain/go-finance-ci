// Package api exposes the loan calculator as a JSON REST API. Loans are
// saved through a store.Store; in the running stack that is DynamoDB plus S3.
//
//	GET    /loans           200 list of every loan
//	GET    /loans?id={id}   200 loan, 400 bad parameters, 404 not found
//	GET    /loans/{id}      200 loan, 400 bad id, 404 not found
//	POST   /loans           201 created, 400 bad input, 409 duplicate id, 415 not JSON
//	PUT    /loans/{id}      200 updated, 400 bad id or input, 404 not found, 415 not JSON
//	DELETE /loans/{id}      204 no content, 400 bad id, 404 not found
//	GET    /healthz         200 when storage is reachable, 503 otherwise
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"time"

	"github.com/patrick/go-finance-ci/loan"
	"github.com/patrick/go-finance-ci/store"
)

// Loan is what clients send and receive.
type Loan = store.Loan

const maxBodyBytes = 1 << 20 // 1 MB is far more than a loan needs

// Server holds the router and the storage it uses.
type Server struct {
	mux   *http.ServeMux
	store store.Store
	log   *slog.Logger
}

// NewServer registers the routes on top of the given store.
func NewServer(s store.Store) *Server {
	srv := &Server{mux: http.NewServeMux(), store: s, log: slog.Default()}
	srv.mux.HandleFunc("GET /healthz", srv.health)
	srv.mux.HandleFunc("GET /loans", srv.listOrFind)
	srv.mux.HandleFunc("POST /loans", srv.createLoan)
	srv.mux.HandleFunc("GET /loans/{id}", srv.getLoan)
	srv.mux.HandleFunc("PUT /loans/{id}", srv.updateLoan)
	srv.mux.HandleFunc("DELETE /loans/{id}", srv.deleteLoan)
	return srv
}

// ServeHTTP makes Server an http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// storageError turns a store error into a response: 404 and 409 for the
// expected cases, 500 for anything else (which is also logged).
func (s *Server) storageError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "loan not found")
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, "a loan with this id already exists")
	default:
		s.log.Error("storage failed", "method", r.Method, "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, "storage error")
	}
}

// checkID sends a 400 and returns false when id is not usable.
func checkID(w http.ResponseWriter, id string) bool {
	if !store.ValidID(id) {
		writeError(w, http.StatusBadRequest, "id must be 1 to 64 letters, digits, '-' or '_'")
		return false
	}
	return true
}

// decodeLoan reads a JSON loan from the body and fills in MonthlyPayment.
// On bad input it sends 415 (not JSON) or 400 and returns ok=false.
func decodeLoan(w http.ResponseWriter, r *http.Request) (in Loan, ok bool) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return Loan{}, false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields() // a typo such as "princpal" is an error, not silently ignored
	if err := dec.Decode(&in); err != nil {
		msg := "invalid JSON: " + err.Error()
		if errors.Is(err, io.EOF) {
			msg = "request body is empty"
		}
		writeError(w, http.StatusBadRequest, msg)
		return Loan{}, false
	}
	if dec.More() {
		writeError(w, http.StatusBadRequest, "body must hold a single JSON object")
		return Loan{}, false
	}
	pmt, err := loan.MonthlyPayment(in.Principal, in.Rate, in.Months)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return Loan{}, false
	}
	in.MonthlyPayment = math.Round(pmt*100) / 100 // the server decides this, rounded to cents
	return in, true
}

// GET /healthz
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable", "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// GET /loans          → 200 every loan
// GET /loans?id={id}  → 200 that loan, 400 bad parameters, 404 not found
func (s *Server) listOrFind(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if len(q) == 0 {
		list, err := s.store.List(r.Context())
		if err != nil {
			s.storageError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
		return
	}
	for name := range q {
		if name != "id" {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown query parameter %q (the only one is id)", name))
			return
		}
	}
	if len(q["id"]) != 1 {
		writeError(w, http.StatusBadRequest, "give the id parameter once")
		return
	}
	s.findByID(w, r, q.Get("id"))
}

// GET /loans/{id}
func (s *Server) getLoan(w http.ResponseWriter, r *http.Request) {
	s.findByID(w, r, r.PathValue("id"))
}

func (s *Server) findByID(w http.ResponseWriter, r *http.Request, id string) {
	if !checkID(w, id) {
		return
	}
	l, err := s.store.Get(r.Context(), id)
	if err != nil {
		s.storageError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

// POST /loans → 201 with the new loan
func (s *Server) createLoan(w http.ResponseWriter, r *http.Request) {
	in, ok := decodeLoan(w, r)
	if !ok || !checkID(w, in.ID) {
		return
	}
	if err := s.store.Create(r.Context(), in); err != nil {
		s.storageError(w, r, err)
		return
	}
	w.Header().Set("Location", "/loans/"+in.ID)
	writeJSON(w, http.StatusCreated, in)
}

// PUT /loans/{id} → 200 with the replaced loan
func (s *Server) updateLoan(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !checkID(w, id) {
		return
	}
	in, ok := decodeLoan(w, r)
	if !ok {
		return
	}
	if in.ID != "" && in.ID != id {
		writeError(w, http.StatusBadRequest, "id in the body does not match the URL")
		return
	}
	in.ID = id // the URL names the loan; the body may leave id out
	if err := s.store.Update(r.Context(), in); err != nil {
		s.storageError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

// DELETE /loans/{id} → 204 with no body
func (s *Server) deleteLoan(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !checkID(w, id) {
		return
	}
	if err := s.store.Delete(r.Context(), id); err != nil {
		s.storageError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
