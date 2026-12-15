// Package integration tests the whole stack: HTTP requests go to the API,
// and every test then reads DynamoDB and S3 directly (not through the API)
// to check that the item and the object exist, or don't, and match.
//
// Run it with the stack up:
//
//	./scripts/test_stack.sh                    # everything in Docker
//	go test -tags integration ./integration/   # against ./scripts/run_stack.sh
//
// Settings (environment variables, with defaults for the run stack):
//
//	API_URL           API to test; blank starts one inside the test process
//	AWS_ENDPOINT_URL  http://localhost:4566
//	AWS_REGION        us-east-1
//	TABLE_NAME        loans
//	BUCKET_NAME       loans
package integration
