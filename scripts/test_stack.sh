#!/usr/bin/env bash
# Builds and runs the test stack (LocalStack + the API + the tests), posts the
# test output to Slack, removes the containers, and exits with the tests'
# status: 0 if every test passed, non zero otherwise.
#
# Usage: ./scripts/test_stack.sh
#        echo $?
#
# Slack: set SLACK_WEBHOOK_URL in the environment or in a .env file in the
# repository root. Without it, the tests still run; Slack is skipped.
set -uo pipefail   # no -e: a failing step must not skip the Slack report

cd "$(dirname "$0")/.." || exit 1   # run from the repository root

if [ -f .env ]; then      # optional local settings (SLACK_WEBHOOK_URL, ...)
  set -a
  # shellcheck disable=SC1091
  . ./.env
  set +a
fi

COMPOSE=(docker compose -f compose.test.yml)
OUTPUT="test-output.txt"  # what the tests printed; goes to Slack
LOGS="stack-logs.txt"     # API and LocalStack logs, saved when tests fail

stop_stack() { "${COMPOSE[@]}" down --volumes --remove-orphans >/dev/null 2>&1; }
trap stop_stack EXIT
stop_stack                # clear anything left from an interrupted run
: > "$OUTPUT"
rm -f "$LOGS"

echo "==> Building images"
if ! "${COMPOSE[@]}" build; then
  echo "Docker build failed, so no tests ran. See the build output above." | tee -a "$OUTPUT"
  status=1
else
  echo "==> Starting LocalStack and the API, then running the tests"
  # --exit-code-from: stop everything when the tests finish, and exit with
  #   the test container's status.
  # --attach tests --no-log-prefix: show only the test output, unprefixed.
  "${COMPOSE[@]}" up --no-build --exit-code-from tests --attach tests --no-log-prefix 2>&1 | tee -a "$OUTPUT"
  status=${PIPESTATUS[0]}
fi

if [ "$status" -ne 0 ]; then
  "${COMPOSE[@]}" logs --no-color --timestamps api localstack > "$LOGS" 2>&1 || true
  echo "==> API and LocalStack logs saved to $LOGS"
fi

stop_stack

STATUS="$status" bash scripts/notify_slack.sh "$OUTPUT" \
  || echo "WARNING: could not post to Slack (the test result is unchanged)"

if [ "$status" -eq 0 ]; then
  echo "==> All tests passed"
else
  echo "==> Tests failed (exit status $status)"
fi
exit "$status"
