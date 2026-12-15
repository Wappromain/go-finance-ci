// Package store saves loans. The AWS implementation keeps every loan in two
// places at once: as an item in a DynamoDB table and as a JSON object in an
// S3 bucket. The Memory implementation keeps them in a map, for fast unit
// tests that need no AWS at all.
package store

import (
	"context"
	"errors"
	"regexp"
)

// Loan is one saved loan. The json tags name the fields in API bodies and in
// the S3 object; the dynamodbav tags name the DynamoDB attributes. They are
// the same on purpose, so the item and the object look alike.
type Loan struct {
	ID             string  `json:"id" dynamodbav:"id"`
	Principal      float64 `json:"principal" dynamodbav:"principal"`
	Rate           float64 `json:"rate" dynamodbav:"rate"`
	Months         int     `json:"months" dynamodbav:"months"`
	MonthlyPayment float64 `json:"monthly_payment" dynamodbav:"monthly_payment"`
}

var (
	// ErrNotFound means no loan has the requested ID.
	ErrNotFound = errors.New("loan not found")
	// ErrExists means a loan with that ID is already saved.
	ErrExists = errors.New("loan already exists")
)

// Store is everything the API needs from storage.
type Store interface {
	Create(ctx context.Context, l Loan) error // ErrExists if the ID is taken
	Get(ctx context.Context, id string) (Loan, error)
	List(ctx context.Context) ([]Loan, error) // sorted by ID
	Update(ctx context.Context, l Loan) error // ErrNotFound if the ID is unknown
	Delete(ctx context.Context, id string) error
	Ping(ctx context.Context) error // nil when storage is reachable
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// ValidID reports whether id is 1 to 64 letters, digits, '-' or '_'.
// Keeping IDs this simple makes them safe as S3 keys and in URLs.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// ObjectKey is where a loan's JSON lives in the bucket.
func ObjectKey(id string) string { return "loans/" + id + ".json" }
