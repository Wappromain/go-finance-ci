# go-finance-ci

![CI](https://github.com/Wappromain/go-finance-ci/actions/workflows/ci.yml/badge.svg)
![API stack tests](https://github.com/Wappromain/go-finance-ci/actions/workflows/api.yml/badge.svg)

A Go library, command line tool and REST API for personal finance calculations (loan payments, amortization schedules, savings projections). The API stores every loan twice: as an item in a **DynamoDB** table and as a JSON object in an **S3** bucket. Locally and in CI, AWS is mocked by **LocalStack**, and **Docker Compose** runs LocalStack, the API and the tests together. Test results are posted to **Slack**. It is the foundation repository for this semester's assignments.

## Contents

* [Quick start](#quick-start)
* [Architecture](#architecture)
* [Repository layout](#repository-layout)
* [Prerequisites](#prerequisites)
* [REST API](#rest-api)
* [Running the stack](#running-the-stack)
* [Running the tests](#running-the-tests)
* [What the tests cover](#what-the-tests-cover)
* [Looking inside DynamoDB and S3](#looking-inside-dynamodb-and-s3)
* [Slack reports](#slack-reports)
* [Continuous integration](#continuous-integration)
* [LocalStack versions and auth tokens](#localstack-versions-and-auth-tokens)
* [Troubleshooting](#troubleshooting)
* [Command line calculator](#command-line-calculator)

## Quick start

```bash
git clone https://github.com/Wappromain/go-finance-ci.git
cd go-finance-ci

./scripts/run_stack.sh      # LocalStack + API until Ctrl+C, API on http://localhost:8080
./scripts/test_stack.sh     # LocalStack + API + tests, then exits
echo $?                     # 0 = every test passed, non zero = a failure
```

## Architecture

```
Run stack (compose.yml)
  you ───HTTP :8080───▶ api ───AWS SDK───▶ localstack :4566 (DynamoDB + S3)

Test stack (compose.test.yml)
  tests ───HTTP───────▶ api ───AWS SDK───▶ localstack
    │                                          ▲
    └──────── reads DynamoDB and S3 directly ──┘
```

* **localstack** emulates DynamoDB and S3. On startup, `localstack/init/ready.d/create-resources.sh` creates the `loans` table (string key `id`) and the `loans` bucket. Its health check passes only after that script finishes.
* **api** is the Go server (`cmd/server`). It starts only after LocalStack is healthy, and is healthy itself once `GET /healthz` can reach both the table and the bucket.
* **tests** (test stack only) starts after the API is healthy, sends real HTTP requests to it, and reads DynamoDB and S3 **directly** with the AWS SDK to check what was stored.

The same API code runs against real AWS by leaving `AWS_ENDPOINT_URL` blank and using real credentials.

### How a loan is stored

| Where | Key | Content |
|---|---|---|
| DynamoDB table `loans` | `id` (string) | attributes `id`, `principal`, `rate`, `months`, `monthly_payment` |
| S3 bucket `loans` | `loans/{id}.json` | the same loan as JSON |

Every write goes to DynamoDB first, using condition expressions (`attribute_not_exists(id)` for create, `attribute_exists(id)` for update and delete) so duplicates and missing loans are caught atomically. Then the S3 object is written or deleted. If the S3 step fails, the DynamoDB change is rolled back, so the item and the object never disagree.

## Repository layout

```
go-finance-ci/
├── .github/workflows/
│   ├── ci.yml                  # lint, unit test matrix, CLI build
│   └── api.yml                 # compose test stack, run stack check, Slack
├── api/                        # HTTP handlers and their unit tests
├── store/                      # Store interface, DynamoDB + S3 implementation, in memory implementation
├── integration/                # tests against the running stack (build tag "integration")
├── cmd/
│   ├── server/                 # starts the REST API
│   └── fincalc/                # command line calculator
├── loan/  savings/             # finance calculations and tests
├── localstack/init/ready.d/
│   └── create-resources.sh     # creates the table and bucket in LocalStack
├── scripts/
│   ├── run_stack.sh            # run stack until Ctrl+C
│   ├── test_stack.sh           # test stack; exit 0 / non zero; posts to Slack
│   └── notify_slack.sh         # formats and posts the Slack report
├── compose.yml                 # run stack: localstack + api
├── compose.test.yml            # test stack: localstack + api + tests
├── Dockerfile.api              # API image (distroless)
├── Dockerfile.test             # test runner image
├── .env.example                # template for local secrets
├── go.mod / go.sum             # module and pinned dependencies
└── Makefile
```

## Prerequisites

* [Docker](https://docs.docker.com/get-docker/) with Compose v2 (Docker Desktop on Windows or macOS includes both). This is all you need to run the stack and the tests.
* Git, and on Windows run the scripts from **Git Bash** or WSL.
* Optional: Go 1.24 or newer to run unit tests without Docker, and the [AWS CLI](https://aws.amazon.com/cli/) to look inside LocalStack.

## REST API

Every saved loan includes its monthly payment, calculated by the `loan` package and rounded to cents. The client chooses each loan's `id`, which is what makes a duplicate POST detectable.

### Endpoints

| Method | Path | Success | Errors |
|---|---|---|---|
| `GET` | `/loans` | `200` every loan, sorted by id | |
| `GET` | `/loans?id={id}` | `200` the loan | `400` unknown, empty, repeated or invalid parameter, `404` not found |
| `GET` | `/loans/{id}` | `200` the loan | `400` invalid id, `404` not found |
| `POST` | `/loans` | `201` the created loan, with a `Location` header | `400` invalid JSON or values, `409` id already exists, `415` not JSON |
| `PUT` | `/loans/{id}` | `200` the replaced loan | `400` invalid id, JSON or values, or a body id that differs from the URL, `404` not found, `415` not JSON |
| `DELETE` | `/loans/{id}` | `204` no body | `400` invalid id, `404` not found |
| `GET` | `/healthz` | `200 {"status":"ok"}` | `503` table or bucket unreachable |

Other methods on these paths return `405`. Errors are JSON such as `{"error": "loan not found"}`.

**POST and PUT accept JSON only.** The request must have `Content-Type: application/json` (a `charset` parameter is fine), the body must be exactly one JSON object, and unknown fields such as a misspelled `princpal` are rejected rather than ignored.

### Loan fields

| Field | Type | Sent by client | Rules |
|---|---|---|---|
| `id` | string | yes on POST; optional on PUT (the URL decides) | 1 to 64 letters, digits, `-` or `_` |
| `principal` | number | yes | greater than 0 |
| `rate` | number | yes | annual rate as a decimal (`0.045` = 4.5%), not negative |
| `months` | integer | yes | at least 1 |
| `monthly_payment` | number | no, calculated by the server | |

### Example session

With the run stack up (`./scripts/run_stack.sh`):

```bash
# Create (201), then the same id again (409)
curl -i -X POST localhost:8080/loans -H 'Content-Type: application/json' \
  -d '{"id": "car", "principal": 25000, "rate": 0.045, "months": 60}'
# {"id":"car","principal":25000,"rate":0.045,"months":60,"monthly_payment":466.08}

# Read one (200) by parameter or path, read all (200), missing (404), bad parameter (400)
curl -i 'localhost:8080/loans?id=car'
curl -i localhost:8080/loans/car
curl -i localhost:8080/loans
curl -i 'localhost:8080/loans?id=nope'
curl -i 'localhost:8080/loans?name=car'

# Replace (200)
curl -i -X PUT localhost:8080/loans/car -H 'Content-Type: application/json' \
  -d '{"principal": 1200, "rate": 0, "months": 12}'

# Delete (204), then it is gone (404)
curl -i -X DELETE localhost:8080/loans/car
curl -i localhost:8080/loans/car
```

`-i` prints the status line, so you can see each status code.

## Running the stack

```bash
./scripts/run_stack.sh              # API on http://localhost:8080
PORT=9000 ./scripts/run_stack.sh    # API on http://localhost:9000
```

The script builds the API image, starts LocalStack, waits for the table and bucket to exist, then starts the API. Logs from both containers stream to your terminal. Press **Ctrl+C** to stop; the script then removes the containers. LocalStack keeps data in memory, so each start begins empty.

Equivalent Compose commands:

```bash
docker compose up --build           # foreground, Ctrl+C to stop
docker compose up --build -d --wait # background, returns once both are healthy
docker compose down                 # stop and remove
```

## Running the tests

### Everything in Docker (what CI runs)

```bash
./scripts/test_stack.sh
echo $?     # 0 = all tests passed, non zero = at least one failed
```

The script:

1. builds the API and test images (a build failure counts as a failed run);
2. runs `docker compose -f compose.test.yml up --exit-code-from tests`, which starts LocalStack, then the API, then the test container, and stops everything when the tests finish;
3. saves the test output to `test-output.txt`, and on failure also saves the API and LocalStack logs to `stack-logs.txt`;
4. removes the containers;
5. posts the report to Slack if `SLACK_WEBHOOK_URL` is set;
6. exits with the test container's exit status, which is `go test`'s.

The test stack has its own Compose project name and publishes no ports, so you can run it while the run stack is up.

### Without Docker

Unit tests need nothing else running:

```bash
go test ./...          # handlers (with an in memory store), calculations, CLI
```

The integration tests need LocalStack. Start the run stack in one terminal and run them from another:

```bash
./scripts/run_stack.sh                          # terminal 1
go test -tags integration -v ./integration/     # terminal 2
```

With no `API_URL` set, the tests start their own copy of the API in process, connected to LocalStack at `localhost:4566`. Set `API_URL=http://localhost:8080` to test the API container instead. `make test`, `make test-integration`, `make stack` and `make test-stack` are shortcuts.

## What the tests cover

`integration/api_test.go` runs against the real stack. After every request, the test reads the DynamoDB item and the S3 object **directly** (not through the API) and checks that either both exist, equal each other and equal the expected loan, or neither exists.

| # | Requirement | Test | Checks |
|---|---|---|---|
| 1 | GET with appropriate parameters returns expected JSON from the database | `TestGetWithIDReturnsLoanFromDatabase` | Loan seeded straight into DynamoDB and S3; `GET /loans?id=` and `GET /loans/{id}` return `200` and exactly the DynamoDB item |
| 2 | GET that finds no results | `TestGetNoResultsReturns404` | `404` with a JSON error; no item, no object |
| 3 | GET with no parameters | `TestGetNoParametersListsAllLoans` | `200` with a JSON array that includes the seeded loans, matching storage |
| 4 | GET with incorrect parameters | `TestGetIncorrectParametersReturns400` | unknown parameter, repeated id, empty id, bad characters: `400` with a JSON error; existing loan untouched |
| 5 | POST stores an item and an object | `TestPostStoresItemAndObject` | `201`, `Location` header; item and object both match the response |
| 6 | Duplicate POST | `TestPostDuplicateReturns409` | same and different bodies: `409`; original item and object unchanged |
| 7 | PUT on an existing resource updates item and object | `TestPutExistingUpdatesItemAndObject` | `200`; item and object both hold the new values |
| 8 | PUT with no valid target | `TestPutNoValidTarget` | missing loan `404` and nothing created; invalid id `400`; no id `404` |
| 9 | DELETE removes item and object | `TestDeleteRemovesItemAndObject` | `204` with no body; item and object gone; later GET `404` |
| 10 | DELETE with no valid target | `TestDeleteNoValidTarget` | missing loan `404`; invalid id `400`; another loan untouched |
| | POST and PUT accept only JSON | `TestNonJSONBodyIsRejected` | `text/plain` `415`; wrong types `400`; nothing stored |

Each test uses its own unique loan id and removes its data afterwards, so tests never interfere with each other or with loans you created by hand.

The fast unit tests in `api/` cover the same status codes and the input validation edge cases (empty body, unknown fields, two JSON objects, bad values, `charset` parameter, wrong method) using the in memory store.

## Looking inside DynamoDB and S3

With the run stack up, point the AWS CLI at LocalStack (any credentials work):

```bash
export AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_DEFAULT_REGION=us-east-1

aws --endpoint-url http://localhost:4566 dynamodb scan --table-name loans
aws --endpoint-url http://localhost:4566 s3 ls s3://loans/loans/
aws --endpoint-url http://localhost:4566 s3 cp s3://loans/loans/car.json -
```

Without the AWS CLI installed, use the copy inside the container:

```bash
docker compose exec localstack awslocal dynamodb scan --table-name loans
docker compose exec localstack awslocal s3 ls s3://loans/loans/
```

## Slack reports

Every run of `test_stack.sh`, on your machine or in GitHub Actions, posts a report like this:

> ❌ **Tests failed** in Wappromain/go-finance-ci on `main`
> **Result** 11 passed, 1 failed (subtests: 18 passed, 1 failed)
> **Commit** `a1b2c3d` feat: store loans in DynamoDB and S3
> **Ran in** GitHub Actions run #42 (push by Wappromain)
> **Packages** `ok api` · `FAIL integration` · ...
> **Failures** the failing tests and their messages
> **End of test output** the last 25 lines

The full output is in `test-output.txt` (and attached to each GitHub Actions run as an artifact).

### Setup (one time)

1. **Create an incoming webhook.** At <https://api.slack.com/apps> choose **Create New App → From scratch**, pick your workspace, open **Incoming Webhooks**, switch it **On**, click **Add New Webhook to Workspace**, choose the channel, and copy the URL (`https://hooks.slack.com/services/...`).
2. **For local runs**, copy `.env.example` to `.env` and paste the URL after `SLACK_WEBHOOK_URL=`. Git ignores `.env`.
3. **For GitHub Actions**, add a repository secret: **Settings → Secrets and variables → Actions → New repository secret**, name `SLACK_WEBHOOK_URL`.

Never commit the URL: anyone who has it can post to the channel. If it is not set, the tests run normally and Slack is skipped. A failure to reach Slack prints a warning but never changes the test result.

`notify_slack.sh` uses only bash and curl (no jq), so it works in Git Bash. To see the message it would send without posting it:

```bash
SLACK_WEBHOOK_URL=x SLACK_DRY_RUN=1 STATUS=0 bash scripts/notify_slack.sh test-output.txt
```

## Continuous integration

Both workflows run automatically on pushes and pull requests that change relevant files, and manually from **Actions → (workflow) → Run workflow**.

### `api.yml`: API stack tests

| Job | What it does |
|---|---|
| **Run tests (compose.test.yml)** | Runs `scripts/test_stack.sh`, the same command you run locally, which also posts to Slack. Writes a results table and the full output to the run summary and uploads `test-output.txt` and `stack-logs.txt` as an artifact. The job fails when the tests fail. |
| **Start the run stack (compose.yml)** | Starts the run stack with `docker compose up --wait`, uses every verb with curl (201, 409, 200, 200, 204, 404), and prints the DynamoDB item and S3 object in between. Proves `compose.yml` works, not only the test stack. |

A manual run has a **Post the test output to Slack** checkbox, so you can rerun without posting.

### `ci.yml`: library checks

Checks `go mod tidy`, formatting and `go vet` (integration tests included), runs the unit tests on Linux, macOS and Windows against Go 1.24 and the latest release, and builds the CLI.

## LocalStack versions and auth tokens

Since March 2026, new LocalStack images (including `latest`) require a free account and an auth token. The compose files pin `localstack/localstack:4.12`, the last image LocalStack recommends for running without one, so the project works with no account.

To use a newer image instead:

1. Sign up at <https://app.localstack.cloud> (the Hobby plan is free for non commercial use) and copy your auth token.
2. In `.env`, set `LOCALSTACK_AUTH_TOKEN=...` and `LOCALSTACK_IMAGE=localstack/localstack:latest`.
3. For GitHub Actions, add `LOCALSTACK_AUTH_TOKEN` as a repository secret (the workflow already passes it), and change the default image in both compose files.

## Troubleshooting

| Symptom | Fix |
|---|---|
| `permission denied` running a script | `bash scripts/test_stack.sh`, or `chmod +x scripts/*.sh` |
| `$'\r': command not found` | the script has Windows line endings: `git add --renormalize . && git checkout -- .` (`.gitattributes` keeps `.sh` files as LF) |
| `port is already allocated` | something else uses 8080 or 4566: `PORT=9000 ./scripts/run_stack.sh`, or stop the other container |
| `dependency failed to start: container ... is unhealthy` | read `stack-logs.txt`; usually LocalStack could not start (see the auth token section) |
| tests hang at "API never became healthy" | the API cannot reach the table or bucket; `docker compose logs localstack` shows whether the init script ran |

## Command line calculator

```bash
go build -o bin/fincalc ./cmd/fincalc
./bin/fincalc loan -principal 25000 -rate 0.045 -months 60 [-schedule]
./bin/fincalc savings -start 500 -monthly 100 -rate 0.05 -months 24
./bin/fincalc goal -monthly 150 -rate 0.04 -goal 5000
```

## License

MIT
