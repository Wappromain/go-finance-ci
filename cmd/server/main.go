// Command server runs the loan REST API until it is stopped (Ctrl+C or
// docker stop). Loans are saved to DynamoDB and S3.
//
// Settings come from environment variables:
//
//	PORT              port to listen on (default 8080)
//	AWS_REGION        AWS region (default us-east-1)
//	AWS_ENDPOINT_URL  blank for real AWS, http://localstack:4566 for LocalStack
//	TABLE_NAME        DynamoDB table (default loans)
//	BUCKET_NAME       S3 bucket (default loans)
//
// "server -healthcheck" asks a running server for GET /healthz and exits 0
// when it answers 200. The distroless image has no curl, so Docker Compose
// uses this for its health check.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/patrick/go-finance-ci/api"
	"github.com/patrick/go-finance-ci/store"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	healthcheck := flag.Bool("healthcheck", false, "check a running server's /healthz and exit")
	flag.Parse()

	port := env("PORT", "8080")
	if *healthcheck {
		os.Exit(checkHealth("http://127.0.0.1:" + port + "/healthz"))
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	cfg := store.Config{
		Region:   env("AWS_REGION", "us-east-1"),
		Endpoint: os.Getenv("AWS_ENDPOINT_URL"),
		Table:    env("TABLE_NAME", "loans"),
		Bucket:   env("BUCKET_NAME", "loans"),
	}
	st, err := store.NewAWS(context.Background(), cfg)
	if err != nil {
		logger.Error("cannot set up storage", "err", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           logRequests(logger, api.NewServer(st)),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Stop cleanly on Ctrl+C (SIGINT) or docker stop (SIGTERM).
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("loan API listening", "port", port, "table", cfg.Table, "bucket", cfg.Bucket, "endpoint", cfg.Endpoint)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server error", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown error", "err", err)
		os.Exit(1)
	}
}

func checkHealth(url string) int {
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

// statusRecorder remembers the status code a handler wrote, for the log.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// logRequests writes one line per request, e.g.
// level=INFO msg=request method=POST path=/loans status=201 duration=4.2ms
func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path == "/healthz" && rec.status == http.StatusOK {
			return // health checks every few seconds would drown the log
		}
		logger.Info("request", "method", r.Method, "path", r.URL.Path, "query", r.URL.RawQuery,
			"status", rec.status, "duration", time.Since(start))
	})
}
