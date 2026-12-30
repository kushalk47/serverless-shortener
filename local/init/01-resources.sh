#!/bin/bash
# Runs inside LocalStack when it is ready. Mirrors infra/modules/dynamodb and the Kinesis stream.
set -euo pipefail

awslocal dynamodb create-table \
  --table-name shortener-local \
  --billing-mode PAY_PER_REQUEST \
  --attribute-definitions AttributeName=PK,AttributeType=S AttributeName=SK,AttributeType=S \
      AttributeName=GSI1PK,AttributeType=S AttributeName=GSI1SK,AttributeType=S \
  --key-schema AttributeName=PK,KeyType=HASH AttributeName=SK,KeyType=RANGE \
  --global-secondary-indexes 'IndexName=GSI1,KeySchema=[{AttributeName=GSI1PK,KeyType=HASH},{AttributeName=GSI1SK,KeyType=RANGE}],Projection={ProjectionType=ALL}'

awslocal dynamodb update-time-to-live --table-name shortener-local \
  --time-to-live-specification Enabled=true,AttributeName=ttl

awslocal kinesis create-stream --stream-name shortener-clicks-local --shard-count 1
