#!/bin/bash
# LocalStack runs every script in /etc/localstack/init/ready.d once it is
# ready. This one creates the DynamoDB table and S3 bucket the API uses.
# The compose health check waits for it to finish before starting the API.
set -euo pipefail

TABLE="${TABLE_NAME:-loans}"
BUCKET="${BUCKET_NAME:-loans}"

echo "Creating DynamoDB table '$TABLE' and S3 bucket '$BUCKET' in ${AWS_DEFAULT_REGION:-us-east-1}"

if ! awslocal dynamodb describe-table --table-name "$TABLE" >/dev/null 2>&1; then
  awslocal dynamodb create-table \
    --table-name "$TABLE" \
    --attribute-definitions AttributeName=id,AttributeType=S \
    --key-schema AttributeName=id,KeyType=HASH \
    --billing-mode PAY_PER_REQUEST >/dev/null
  awslocal dynamodb wait table-exists --table-name "$TABLE"
fi

if ! awslocal s3api head-bucket --bucket "$BUCKET" >/dev/null 2>&1; then
  awslocal s3 mb "s3://$BUCKET"
fi

echo "Resources ready"
