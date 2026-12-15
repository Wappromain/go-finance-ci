//go:build integration

package integration

import (
	"net/http"
	"strings"
	"testing"
)

// 1. A GET with appropriate parameters returns the JSON that is in the database.
func TestGetWithIDReturnsLoanFromDatabase(t *testing.T) {
	want := makeLoan(t, newID("get"), 25000, 0.045, 60)
	seed(t, want) // written straight to DynamoDB and S3, not through the API

	for name, path := range map[string]string{"query parameter": "/loans?id=" + want.ID, "path": "/loans/" + want.ID} {
		t.Run(name, func(t *testing.T) {
			r := send(t, http.MethodGet, path, "")
			expectStatus(t, r, http.StatusOK)
			if ct := r.header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}
			var got Loan
			decodeStrict(t, r.body, &got)
			if item, _ := dbItem(t, want.ID); got != item {
				t.Errorf("API returned %+v, DynamoDB has %+v", got, item)
			}
			expectStored(t, want)
		})
	}
}

// 2. A GET that finds no results returns 404 with an error message.
func TestGetNoResultsReturns404(t *testing.T) {
	id := newID("missing")
	for name, path := range map[string]string{"query parameter": "/loans?id=" + id, "path": "/loans/" + id} {
		t.Run(name, func(t *testing.T) {
			r := send(t, http.MethodGet, path, "")
			expectStatus(t, r, http.StatusNotFound)
			expectError(t, r)
			expectAbsent(t, id)
		})
	}
}

// 3. A GET with no parameters returns 200 and every loan in the database.
func TestGetNoParametersListsAllLoans(t *testing.T) {
	a := makeLoan(t, newID("list"), 1200, 0, 12)
	b := makeLoan(t, newID("list"), 300000, 0.065, 360)
	seed(t, a)
	seed(t, b)

	r := send(t, http.MethodGet, "/loans", "")
	expectStatus(t, r, http.StatusOK)
	var list []Loan
	decodeStrict(t, r.body, &list)

	found := map[string]Loan{}
	for _, l := range list {
		found[l.ID] = l
	}
	for _, want := range []Loan{a, b} {
		if got, ok := found[want.ID]; !ok || got != want {
			t.Errorf("list has %+v (present %v), want %+v", got, ok, want)
		}
		expectStored(t, want)
	}
}

// 4. A GET with incorrect parameters returns 400 and changes nothing.
func TestGetIncorrectParametersReturns400(t *testing.T) {
	existing := makeLoan(t, newID("params"), 1200, 0, 12)
	seed(t, existing)

	for name, path := range map[string]string{
		"unknown parameter":      "/loans?loan_id=" + existing.ID,
		"id given twice":         "/loans?id=" + existing.ID + "&id=" + existing.ID,
		"empty id":               "/loans?id=",
		"id with bad characters": "/loans?id=" + existing.ID + "%21",
		"bad id in path":         "/loans/bad%20id",
	} {
		t.Run(name, func(t *testing.T) {
			r := send(t, http.MethodGet, path, "")
			expectStatus(t, r, http.StatusBadRequest)
			expectError(t, r)
			expectStored(t, existing) // untouched
		})
	}
}

// 5. A POST stores the JSON body as a DynamoDB item and an S3 object.
func TestPostStoresItemAndObject(t *testing.T) {
	want := makeLoan(t, newID("post"), 25000, 0.045, 60)
	cleanup(t, want.ID)
	expectAbsent(t, want.ID)

	r := send(t, http.MethodPost, "/loans", `{"id":"`+want.ID+`","principal":25000,"rate":0.045,"months":60}`)
	expectStatus(t, r, http.StatusCreated)
	if loc := r.header.Get("Location"); loc != "/loans/"+want.ID {
		t.Errorf("Location = %q, want /loans/%s", loc, want.ID)
	}
	var got Loan
	decodeStrict(t, r.body, &got)
	if got != want {
		t.Errorf("API returned %+v, want %+v", got, want)
	}
	expectStored(t, want)
}

// 6. A duplicate POST returns 409 and leaves the original loan as it was.
func TestPostDuplicateReturns409(t *testing.T) {
	original := makeLoan(t, newID("dup"), 25000, 0.045, 60)
	cleanup(t, original.ID)
	expectStatus(t, send(t, http.MethodPost, "/loans", body(original)), http.StatusCreated)

	for name, dup := range map[string]Loan{
		"same body":      original,
		"different body": makeLoan(t, original.ID, 999, 0.1, 6),
	} {
		t.Run(name, func(t *testing.T) {
			r := send(t, http.MethodPost, "/loans", body(dup))
			expectStatus(t, r, http.StatusConflict)
			expectError(t, r)
			expectStored(t, original)
		})
	}
}

// 7. A PUT on an existing loan updates both the DynamoDB item and the S3 object.
func TestPutExistingUpdatesItemAndObject(t *testing.T) {
	original := makeLoan(t, newID("put"), 25000, 0.045, 60)
	cleanup(t, original.ID)
	expectStatus(t, send(t, http.MethodPost, "/loans", body(original)), http.StatusCreated)
	expectStored(t, original)

	want := makeLoan(t, original.ID, 1200, 0, 12)
	r := send(t, http.MethodPut, "/loans/"+original.ID, `{"principal":1200,"rate":0,"months":12}`)
	expectStatus(t, r, http.StatusOK)
	var got Loan
	decodeStrict(t, r.body, &got)
	if got != want {
		t.Errorf("API returned %+v, want %+v", got, want)
	}
	expectStored(t, want)
}

// 8. A PUT with no valid target returns an error and stores nothing.
func TestPutNoValidTarget(t *testing.T) {
	newValues := `{"principal":1200,"rate":0,"months":12}`

	t.Run("loan does not exist", func(t *testing.T) {
		id := newID("put-missing")
		cleanup(t, id) // in case a bug creates it
		r := send(t, http.MethodPut, "/loans/"+id, newValues)
		expectStatus(t, r, http.StatusNotFound)
		expectError(t, r)
		expectAbsent(t, id)
	})
	t.Run("invalid id", func(t *testing.T) {
		r := send(t, http.MethodPut, "/loans/bad%20id", newValues)
		expectStatus(t, r, http.StatusBadRequest)
		expectError(t, r)
	})
	t.Run("no id", func(t *testing.T) {
		expectStatus(t, send(t, http.MethodPut, "/loans/", newValues), http.StatusNotFound)
	})
}

// 9. A DELETE removes both the DynamoDB item and the S3 object.
func TestDeleteRemovesItemAndObject(t *testing.T) {
	l := makeLoan(t, newID("delete"), 25000, 0.045, 60)
	cleanup(t, l.ID)
	expectStatus(t, send(t, http.MethodPost, "/loans", body(l)), http.StatusCreated)
	expectStored(t, l)

	r := send(t, http.MethodDelete, "/loans/"+l.ID, "")
	expectStatus(t, r, http.StatusNoContent)
	if len(r.body) != 0 {
		t.Errorf("204 response has a body: %s", r.body)
	}
	expectAbsent(t, l.ID)
	expectStatus(t, send(t, http.MethodGet, "/loans/"+l.ID, ""), http.StatusNotFound)
}

// 10. A DELETE with no valid target returns an error and deletes nothing else.
func TestDeleteNoValidTarget(t *testing.T) {
	bystander := makeLoan(t, newID("bystander"), 1200, 0, 12)
	seed(t, bystander)

	t.Run("loan does not exist", func(t *testing.T) {
		id := newID("delete-missing")
		r := send(t, http.MethodDelete, "/loans/"+id, "")
		expectStatus(t, r, http.StatusNotFound)
		expectError(t, r)
		expectAbsent(t, id)
		expectStored(t, bystander)
	})
	t.Run("invalid id", func(t *testing.T) {
		r := send(t, http.MethodDelete, "/loans/bad%20id", "")
		expectStatus(t, r, http.StatusBadRequest)
		expectError(t, r)
		expectStored(t, bystander)
	})
}

// Extra: POST and PUT accept only JSON, and a rejected request stores nothing.
func TestNonJSONBodyIsRejected(t *testing.T) {
	id := newID("notjson")
	cleanup(t, id)

	req, _ := http.NewRequest(http.MethodPost, apiURL+"/loans",
		strings.NewReader(`{"id":"`+id+`","principal":1200,"rate":0,"months":12}`))
	req.Header.Set("Content-Type", "text/plain")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain POST status = %d, want 415", resp.StatusCode)
	}

	r := send(t, http.MethodPost, "/loans", `{"id":"`+id+`", "principal": "lots"}`)
	expectStatus(t, r, http.StatusBadRequest)
	expectError(t, r)
	expectAbsent(t, id)
}
