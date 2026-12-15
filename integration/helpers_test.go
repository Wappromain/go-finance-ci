//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/patrick/go-finance-ci/api"
	"github.com/patrick/go-finance-ci/loan"
	"github.com/patrick/go-finance-ci/store"
)

type Loan = store.Loan

var (
	apiURL string
	ddb    *dynamodb.Client
	s3c    *s3.Client
	table  string
	bucket string
	client = &http.Client{Timeout: 10 * time.Second}
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx := context.Background()
	endpoint := env("AWS_ENDPOINT_URL", "http://localhost:4566")
	region := env("AWS_REGION", "us-east-1")
	table = env("TABLE_NAME", "loans")
	bucket = env("BUCKET_NAME", "loans")

	opts := []func(*config.LoadOptions) error{config.WithRegion(region)}
	if os.Getenv("AWS_ACCESS_KEY_ID") == "" { // LocalStack accepts any keys
		opts = append(opts, config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")))
	}
	cfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		fmt.Fprintln(os.Stderr, "load AWS config:", err)
		return 1
	}
	ddb = dynamodb.NewFromConfig(cfg, func(o *dynamodb.Options) { o.BaseEndpoint = aws.String(endpoint) })
	s3c = s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = true
	})

	apiURL = os.Getenv("API_URL")
	if apiURL == "" {
		st, err := store.NewAWS(ctx, store.Config{Region: region, Endpoint: endpoint, Table: table, Bucket: bucket})
		if err != nil {
			fmt.Fprintln(os.Stderr, "set up store:", err)
			return 1
		}
		ts := httptest.NewServer(api.NewServer(st))
		defer ts.Close()
		apiURL = ts.URL
	}

	if err := waitHealthy(60 * time.Second); err != nil {
		fmt.Fprintln(os.Stderr, "API never became healthy:", err)
		return 1
	}
	fmt.Printf("testing %s (DynamoDB table %q, S3 bucket %q at %s)\n", apiURL, table, bucket, endpoint)
	return m.Run()
}

func waitHealthy(limit time.Duration) error {
	deadline := time.Now().Add(limit)
	var last error
	for time.Now().Before(deadline) {
		resp, err := client.Get(apiURL + "/healthz")
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			err = fmt.Errorf("status %d: %s", resp.StatusCode, body)
		}
		last = err
		time.Sleep(time.Second)
	}
	return last
}

// ---- requests ----

type response struct {
	status int
	header http.Header
	body   []byte
}

// send makes one request. A non-empty body is sent as application/json.
func send(t *testing.T, method, path, body string) response {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = bytes.NewBufferString(body)
	}
	req, err := http.NewRequest(method, apiURL+path, r)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %s -> %d %s", method, path, resp.StatusCode, bytes.TrimSpace(b))
	return response{status: resp.StatusCode, header: resp.Header, body: b}
}

func expectStatus(t *testing.T, got response, want int) {
	t.Helper()
	if got.status != want {
		t.Fatalf("status = %d, want %d (body %s)", got.status, want, got.body)
	}
}

// decodeStrict parses JSON and rejects fields that Loan does not have.
func decodeStrict(t *testing.T, b []byte, v any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("not the expected JSON (%v): %s", err, b)
	}
}

// expectError checks for a JSON body like {"error": "..."}.
func expectError(t *testing.T, r response) {
	t.Helper()
	if ct := r.header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var body map[string]string
	if err := json.Unmarshal(r.body, &body); err != nil || body["error"] == "" {
		t.Errorf("want a JSON error message, got %s", r.body)
	}
}

// ---- test data ----

var counter atomic.Int64

// newID gives every test its own loan ID, so tests never collide with each
// other or with loans left over from manual use of the stack.
func newID(prefix string) string {
	return fmt.Sprintf("it-%s-%d-%d", prefix, time.Now().UnixNano(), counter.Add(1))
}

// makeLoan builds the loan the API should produce for these inputs.
func makeLoan(t *testing.T, id string, principal, rate float64, months int) Loan {
	t.Helper()
	pmt, err := loan.MonthlyPayment(principal, rate, months)
	if err != nil {
		t.Fatal(err)
	}
	return Loan{ID: id, Principal: principal, Rate: rate, Months: months, MonthlyPayment: math.Round(pmt*100) / 100}
}

func body(l Loan) string {
	b, _ := json.Marshal(l)
	return string(b)
}

// seed writes a loan straight into DynamoDB and S3, without the API, so a
// GET test proves the API reads what is really in the database.
func seed(t *testing.T, l Loan) {
	t.Helper()
	ctx := context.Background()
	item, err := attributevalue.MarshalMap(l)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ddb.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(table), Item: item}); err != nil {
		t.Fatalf("seed DynamoDB: %v", err)
	}
	obj, _ := json.Marshal(l)
	if _, err := s3c.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(bucket), Key: aws.String(store.ObjectKey(l.ID)),
		Body: bytes.NewReader(obj), ContentType: aws.String("application/json"),
	}); err != nil {
		t.Fatalf("seed S3: %v", err)
	}
	cleanup(t, l.ID)
}

// cleanup removes a loan's item and object when the test ends.
func cleanup(t *testing.T, id string) {
	t.Cleanup(func() {
		ctx := context.Background()
		ddb.DeleteItem(ctx, &dynamodb.DeleteItemInput{
			TableName: aws.String(table),
			Key:       map[string]ddbtypes.AttributeValue{"id": &ddbtypes.AttributeValueMemberS{Value: id}},
		})
		s3c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(bucket), Key: aws.String(store.ObjectKey(id))})
	})
}

// ---- reading DynamoDB and S3 directly ----

func dbItem(t *testing.T, id string) (Loan, bool) {
	t.Helper()
	out, err := ddb.GetItem(context.Background(), &dynamodb.GetItemInput{
		TableName:      aws.String(table),
		Key:            map[string]ddbtypes.AttributeValue{"id": &ddbtypes.AttributeValueMemberS{Value: id}},
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		t.Fatalf("read DynamoDB item %q: %v", id, err)
	}
	if len(out.Item) == 0 {
		return Loan{}, false
	}
	var l Loan
	if err := attributevalue.UnmarshalMap(out.Item, &l); err != nil {
		t.Fatalf("decode DynamoDB item %q: %v", id, err)
	}
	return l, true
}

func s3Object(t *testing.T, id string) (Loan, bool) {
	t.Helper()
	out, err := s3c.GetObject(context.Background(), &s3.GetObjectInput{
		Bucket: aws.String(bucket), Key: aws.String(store.ObjectKey(id)),
	})
	var noKey *s3types.NoSuchKey
	if errors.As(err, &noKey) {
		return Loan{}, false
	}
	if err != nil {
		t.Fatalf("read S3 object %q: %v", store.ObjectKey(id), err)
	}
	defer out.Body.Close()
	b, err := io.ReadAll(out.Body)
	if err != nil {
		t.Fatal(err)
	}
	var l Loan
	decodeStrict(t, b, &l)
	return l, true
}

// expectStored checks that the DynamoDB item and the S3 object both exist,
// equal each other, and equal want.
func expectStored(t *testing.T, want Loan) {
	t.Helper()
	item, inDB := dbItem(t, want.ID)
	obj, inS3 := s3Object(t, want.ID)
	if !inDB || !inS3 {
		t.Fatalf("loan %q: in DynamoDB = %v, in S3 = %v; want both", want.ID, inDB, inS3)
	}
	if item != obj {
		t.Errorf("DynamoDB item and S3 object differ:\n item   %+v\n object %+v", item, obj)
	}
	if item != want {
		t.Errorf("stored loan = %+v, want %+v", item, want)
	}
}

// expectAbsent checks that neither DynamoDB nor S3 has the loan.
func expectAbsent(t *testing.T, id string) {
	t.Helper()
	_, inDB := dbItem(t, id)
	_, inS3 := s3Object(t, id)
	if inDB || inS3 {
		t.Errorf("loan %q: in DynamoDB = %v, in S3 = %v; want neither", id, inDB, inS3)
	}
}
