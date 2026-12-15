#!/usr/bin/env bash
# Builds and starts the application stack (LocalStack + the API) and keeps it
# running until you press Ctrl+C, then removes the containers.
#
# Usage: ./scripts/run_stack.sh            API on http://localhost:8080
#        PORT=9000 ./scripts/run_stack.sh  API on http://localhost:9000
set -euo pipefail

cd "$(dirname "$0")/.."   # run from the repository root

COMPOSE=(docker compose -f compose.yml)

stop_stack() {
  echo
  echo "==> Stopping the stack"
  "${COMPOSE[@]}" down --remove-orphans
}
trap stop_stack EXIT   # runs on Ctrl+C and on errors too

echo "==> Starting LocalStack and the API"
echo "    API:        http://localhost:${PORT:-8080}"
echo "    LocalStack: http://localhost:4566"
echo "    Press Ctrl+C to stop."
"${COMPOSE[@]}" up --build
