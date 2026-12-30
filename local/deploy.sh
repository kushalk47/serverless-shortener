#!/bin/bash
# Deploys the four functions and an HTTP API to LocalStack. Requires `awslocal`
# (pip install awscli-local) and LocalStack running via local/docker-compose.yml.
set -euo pipefail
cd "$(dirname "$0")/.."
make build

ROLE=arn:aws:iam::000000000000:role/local
ENVVARS="Variables={TABLE_NAME=shortener-local,STREAM_NAME=shortener-clicks-local,AWS_ENDPOINT_URL=http://localstack:4566,BASE_URL=http://localhost:4566}"

for fn in create redirect stats aggregator; do
  awslocal lambda create-function --function-name "local-$fn" \
    --runtime provided.al2023 --architectures arm64 --handler bootstrap \
    --role "$ROLE" --zip-file "fileb://dist/$fn.zip" --environment "$ENVVARS" >/dev/null \
  || awslocal lambda update-function-code --function-name "local-$fn" --zip-file "fileb://dist/$fn.zip" >/dev/null
done

STREAM_ARN=$(awslocal kinesis describe-stream --stream-name shortener-clicks-local --query 'StreamDescription.StreamARN' --output text)
awslocal lambda create-event-source-mapping --function-name local-aggregator \
  --event-source-arn "$STREAM_ARN" --starting-position LATEST --batch-size 100 \
  --function-response-types ReportBatchItemFailures >/dev/null || true

API_ID=$(awslocal apigatewayv2 create-api --name shortener-local --protocol-type HTTP --query ApiId --output text)
route() { # route-key function
  local arn="arn:aws:lambda:us-east-1:000000000000:function:local-$2"
  local integ
  integ=$(awslocal apigatewayv2 create-integration --api-id "$API_ID" --integration-type AWS_PROXY \
    --integration-uri "$arn" --payload-format-version 2.0 --query IntegrationId --output text)
  awslocal apigatewayv2 create-route --api-id "$API_ID" --route-key "$1" --target "integrations/$integ" >/dev/null
}
route "POST /links" create
route "GET /{code}" redirect
route "GET /links" stats
route "GET /links/{code}/stats" stats
awslocal apigatewayv2 create-stage --api-id "$API_ID" --stage-name '$default' --auto-deploy >/dev/null

echo "API: http://localhost:4566/restapis/$API_ID/\$default/_user_request_/  (or http://$API_ID.execute-api.localhost.localstack.cloud:4566/)"
