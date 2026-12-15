#!/usr/bin/env bash
# Posts a test report to Slack through an incoming webhook: pass/fail counts,
# each package's result, the failing tests with their messages, and the end
# of the output. Called by test_stack.sh after every run, locally or in CI.
#
# Usage: STATUS=<exit status of the tests> ./scripts/notify_slack.sh test-output.txt
#
# Required: SLACK_WEBHOOK_URL (if blank, the script does nothing)
# Optional: COMMIT_MSG and the GITHUB_* variables that Actions provides
#
# Plain bash and curl only (no jq), so it also works in Git Bash on Windows.
set -euo pipefail
# In bash 5.2+, '&' in a ${var//x/y} replacement means "the match"; turn
# that off so the escaping below works the same in every bash version.
shopt -u patsub_replacement 2>/dev/null || true

OUTPUT_FILE="${1:-test-output.txt}"
STATUS="${STATUS:-1}"

if [ -z "${SLACK_WEBHOOK_URL:-}" ]; then
  echo "SLACK_WEBHOOK_URL is not set, skipping Slack"
  exit 0
fi
[ -f "$OUTPUT_FILE" ] || { echo "no output file $OUTPUT_FILE"; exit 1; }

# ---- what ran ----
REPO="${GITHUB_REPOSITORY:-$(basename "$(git rev-parse --show-toplevel 2>/dev/null || pwd)")}"
BRANCH="${GITHUB_HEAD_REF:-${GITHUB_REF_NAME:-$(git rev-parse --abbrev-ref HEAD 2>/dev/null || echo unknown)}}"
SHA="${GITHUB_SHA:-$(git rev-parse HEAD 2>/dev/null || echo unknown)}"
COMMIT_MSG="${COMMIT_MSG:-$(git log -1 --pretty=%s 2>/dev/null || true)}"
COMMIT_MSG="${COMMIT_MSG%%$'\n'*}"   # first line only
if [ -n "${GITHUB_RUN_ID:-}" ]; then
  RUN_URL="${GITHUB_SERVER_URL:-https://github.com}/$REPO/actions/runs/$GITHUB_RUN_ID"
  WHERE="<$RUN_URL|GitHub Actions run #${GITHUB_RUN_NUMBER:-?}> (${GITHUB_EVENT_NAME:-?} by ${GITHUB_ACTOR:-?})"
else
  WHERE="local run by $(whoami 2>/dev/null || echo someone) on $(hostname 2>/dev/null || echo a computer)"
fi

# ---- what happened ----
# go test -v marks each test "--- PASS: Name" or "--- FAIL: Name"; subtests
# are indented. Packages end with "ok <pkg>" or "FAIL <pkg>".
count() { grep -cE "$1" "$OUTPUT_FILE" || true; }
PASSED=$(count '^--- PASS')
FAILED=$(count '^--- FAIL')
SUB_PASSED=$(count '^\s+--- PASS')
SUB_FAILED=$(count '^\s+--- FAIL')
PACKAGES=$(grep -E '^(ok|FAIL|\?)\s' "$OUTPUT_FILE" | sed -E 's/github\.com\/[^/]+\/go-finance-ci\///' || true)
# Failing tests and their messages (file_test.go:NN: ...).
FAILURES=$(grep -E '^\s*--- FAIL|_test\.go:[0-9]+:' "$OUTPUT_FILE" | grep -vE ' -> [0-9]{3} ' | head -60 || true)
LAST_LINES=$(tail -n 25 "$OUTPUT_FILE")

if [ "$STATUS" = "0" ]; then
  ICON=":white_check_mark:"; TITLE="Tests passed"
else
  ICON=":x:"; TITLE="Tests failed"
fi
SUMMARY="$PASSED passed, $FAILED failed (subtests: $SUB_PASSED passed, $SUB_FAILED failed)"

# ---- build the JSON by hand ----
# Slack wants &, < and > escaped in text; JSON wants \, ", and control
# characters escaped. Blocks hold at most 3000 characters, so long text is
# cut to its last 2800.
slack_text() {
  local s=$1
  s=${s//&/&amp;}; s=${s//</&lt;}; s=${s//>/&gt;}
  printf '%s' "$s"
}
json_str() {
  local s
  s=$(printf '%s' "$1" | tr -d '\000-\010\013\014\016-\037\r')
  s=${s//\\/\\\\}; s=${s//\"/\\\"}; s=${s//$'\t'/\\t}; s=${s//$'\n'/\\n}
  printf '"%s"' "$s"
}
code_block() {   # code_block <title> <text>
  local text=$2
  [ -n "$text" ] || text="(none)"
  if [ "${#text}" -gt 2800 ]; then text="...${text: -2800}"; fi
  json_str "*$1*"$'\n''```'$'\n'"$(slack_text "$text")"$'\n''```'
}
section() { printf '{"type":"section","text":{"type":"mrkdwn","text":%s}}' "$1"; }

BLOCKS=$(section "$(json_str "$ICON *$TITLE* in $(slack_text "$REPO") on \`$(slack_text "$BRANCH")\`")")
BLOCKS+=",$(printf '{"type":"section","fields":[{"type":"mrkdwn","text":%s},{"type":"mrkdwn","text":%s},{"type":"mrkdwn","text":%s},{"type":"mrkdwn","text":%s}]}' \
  "$(json_str "*Result*"$'\n'"$SUMMARY")" \
  "$(json_str "*Commit*"$'\n'"\`${SHA:0:7}\` $(slack_text "$COMMIT_MSG")")" \
  "$(json_str "*Ran in*"$'\n'"$WHERE")" \
  "$(json_str "*Stack*"$'\n'"LocalStack (DynamoDB + S3), API, tests via Docker Compose")")"
BLOCKS+=",$(section "$(code_block "Packages" "$PACKAGES")")"
if [ "$STATUS" != "0" ]; then
  BLOCKS+=",$(section "$(code_block "Failures" "$FAILURES")")"
fi
BLOCKS+=",$(section "$(code_block "End of test output" "$LAST_LINES")")"

PAYLOAD=$(printf '{"text":%s,"blocks":[%s]}' "$(json_str "$ICON $TITLE: $SUMMARY ($REPO@$BRANCH)")" "$BLOCKS")

if [ -n "${SLACK_DRY_RUN:-}" ]; then   # print instead of posting, for checking
  printf '%s\n' "$PAYLOAD"
  exit 0
fi

echo "==> Posting test report to Slack"
curl --fail --silent --show-error -X POST \
  -H 'Content-Type: application/json' \
  --data-binary "$PAYLOAD" \
  "$SLACK_WEBHOOK_URL" >/dev/null
echo "==> Slack report sent"
