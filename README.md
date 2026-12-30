# serverless-shortener

A serverless URL shortener with click analytics on AWS, written in Go and deployed with Terraform.

- `POST /links` creates a short link (random code or custom alias, optional expiry)
- `GET /{code}` redirects with a 302 and records the click
- `GET /links/{code}/stats` returns daily click counts
- `GET /links` lists the caller's links (uses the owner GSI)

Clicks flow through a Kinesis Data Stream to a consumer Lambda that aggregates them into daily counters in DynamoDB.

## Architecture

```mermaid
flowchart LR
    client([Client]) --> apigw[API Gateway HTTP API]
    apigw -->|POST /links| create[Lambda: create]
    apigw -->|GET /code| redirect[Lambda: redirect]
    apigw -->|GET /links, /links/code/stats| stats[Lambda: stats]
    create -->|PutItem, conditional| ddb[(DynamoDB single table<br/>TTL on expiry)]
    redirect -->|GetItem| ddb
    stats -->|GetItem, Query, GSI1| ddb
    redirect -->|PutRecord key=code| kds[[Kinesis stream]]
    kds -->|batches, partial-batch response| agg[Lambda: aggregator]
    agg -->|UpdateItem ADD clicks| ddb
    kds -. failed batches .-> dlq[(SQS DLQ)]
    subgraph observability
      cw[CloudWatch logs, alarms, dashboard] --> sns[SNS topic]
    end
    apigw -.-> cw
    create -.-> cw
    redirect -.-> cw
    stats -.-> cw
    agg -.-> cw
```

### DynamoDB single-table design

| Item | PK | SK | Other attributes |
|---|---|---|---|
| Link | `LINK#<code>` | `META` | `url`, `owner`, `created_at`, `ttl` (expiry), `GSI1PK=OWNER#<owner>`, `GSI1SK=<created_at>#<code>` |
| Daily counter | `LINK#<code>` | `DAY#<yyyy-mm-dd>` | `clicks`, `ttl` (retention) |

- A link and its stats share a partition, so stats is one `Query` with `SK BETWEEN DAY#from AND DAY#to`.
- `GSI1` answers "which links does this owner have, newest first" without a scan.
- Creation uses `attribute_not_exists(PK)`. A random-code collision is retried (up to 5 times); a taken custom alias returns `409`.
- `ttl` is the DynamoDB TTL attribute. TTL deletion can lag by up to 48 hours, so the redirect also checks `expires_at` and returns `410 Gone` for expired links.

### Why Kinesis and not SQS

I chose Kinesis Data Streams for the click events:

- **Per-link ordering and locality.** The partition key is the link code, so one link's clicks land on one shard in order, and a hot link does not need a FIFO queue's message-group tuning.
- **Replay.** Records stay in the stream for the retention period (24h by default). If the aggregator has a bug, you can fix it and reprocess instead of losing counts. SQS deletes a message once it is consumed.
- **More consumers later.** A second consumer (for example, shipping raw clicks to S3) reads the same stream independently. With SQS you would add SNS fan-out and more queues.
- **Batching controls.** The event source mapping gives batch size, a batching window, partial-batch failure reporting, batch bisecting on error and a failure destination.

The trade-off is cost shape: a provisioned shard bills per hour even when idle, so SQS is cheaper for a low-traffic service. `stream_mode` is a variable (dev uses one provisioned shard, prod uses on-demand) and the publisher is behind a one-method interface, so swapping to SQS only touches `internal/events` and the `infra` stream resources.

### Delivery semantics

Kinesis delivery is at-least-once. The aggregator folds a batch into one `UpdateItem ... ADD` per (code, day) and reports the earliest failed record, so a retry can recount records after that point that had already succeeded. Counts are therefore "approximately exact": fine for analytics, not for billing. Making it exact would need an idempotency key per click (for example a conditional write per event ID). Malformed records are logged and skipped so a bad record cannot block a shard. The redirect never fails because publishing failed: the click is logged and dropped.

## Layout

```
cmd/{create,redirect,stats,aggregator}   Lambda entrypoints (build to `bootstrap`)
internal/shortener   business rules (validation, collision retry, expiry, stats ranges)
internal/store       DynamoDB single-table implementation behind a small interface
internal/events      Kinesis publisher behind a one-method interface
internal/aggregator  Kinesis batch -> daily counters
internal/api         HTTP API (payload v2) handlers
internal/fakes       in-memory fakes of the store, publisher, DynamoDB and Kinesis
infra/               Terraform root + modules (lambda, dynamodb, api, monitoring)
local/               LocalStack compose + deploy script
Jenkinsfile, .github/workflows/ci.yml, Makefile
```

## Run and test

Requires Go 1.26.

```sh
make test      # go test -race -count=1 ./...  (no Docker, no AWS)
make lint      # go vet + golangci-lint when installed
make build     # linux/arm64 zips in dist/ (create, redirect, stats, aggregator)
```

The unit tests use fakes for DynamoDB and Kinesis through the `store.DynamoAPI` and `events.KinesisAPI` interfaces. The fake DynamoDB only understands the expressions this project issues.

### Local with LocalStack (optional)

```sh
docker compose -f local/docker-compose.yml up -d   # creates the table and stream on startup
pip install awscli-local && ./local/deploy.sh      # builds zips, creates the functions, the stream mapping and an HTTP API
```

Copy `.env.example` for the values used locally. The LocalStack scripts were written against the documented `awslocal` commands but have not been run in this repository's development environment (no Docker was available), so expect to adjust them.

## API

```sh
curl -X POST "$API/links" -H 'content-type: application/json' \
  -d '{"url":"https://example.com/some/long/path","alias":"docs","ttl_seconds":86400}'
# 201 {"code":"docs","short_url":"https://.../docs","url":"...","expires_at":"..."}

curl -i "$API/docs"                              # 302 Location: https://example.com/some/long/path
curl "$API/links/docs/stats?from=2026-12-01&to=2026-12-30"
```

| Status | Meaning |
|---|---|
| 400 | invalid URL, alias, TTL or date range |
| 403 | link or list belongs to another user |
| 404 | unknown code |
| 409 | alias already taken |
| 410 | link expired |

Authentication is optional. With `jwt_issuer` set, the HTTP API requires a JWT on every route except the redirect and the Lambda reads the `sub` claim as the owner. Without it everything is created as `anonymous`, whose stats are public. This project does not ship an identity provider.

## Infrastructure

`infra/` is plain Terraform (>= 1.6) and also validates with OpenTofu.

- `modules/lambda`: function, IAM role with an inline least-privilege policy (logs limited to its own log group, plus the statements the caller passes in), log group with retention, error and throttle alarms
- `modules/dynamodb`: single table, GSI1, TTL, optional PITR and deletion protection
- `modules/api`: HTTP API, per-route integrations, per-route `lambda:InvokeFunction` permissions, optional JWT authorizer, access logs, throttling, and a 5xx-rate alarm (metric math: 5xx / Count)
- `modules/monitoring`: CloudWatch dashboard (API, Lambda, Kinesis iterator age, DynamoDB capacity)
- root: Kinesis stream, SQS dead-letter queue, SNS alarm topic (optional email subscription), aggregator event source mapping, iterator-age alarm

Each function gets only the actions it needs: `create` has `PutItem`; `redirect` has `GetItem` and `kinesis:PutRecord`; `stats` has `GetItem` and `Query` on the table and GSI; `aggregator` has `UpdateItem`, the Kinesis read actions on one stream and `sqs:SendMessage` on the DLQ.

Environments are tfvars files: `infra/envs/dev.tfvars` and `infra/envs/prod.tfvars`. Remote state is shown as a commented example in `infra/backend.tf.example` (S3 bucket + DynamoDB lock table).

Validate locally without credentials:

```sh
make tf-fmt tf-validate TF=tofu
# same as: tofu -chdir=infra init -backend=false && tofu -chdir=infra validate && tofu -chdir=infra fmt -check -recursive
```

`infra/.tflint.hcl` and `infra/.checkov.yaml` are included (each Checkov skip is explained in the file). Neither tool was run here because neither is installed.

## Deploy

1. Create the remote state bucket and lock table once, copy `infra/backend.tf.example` to `infra/backend.tf` and edit it.
2. Build the artifacts and plan:
   ```sh
   make build
   make tf-plan ENV=dev      # init, plan -var-file=envs/dev.tfvars, writes infra/tfplan
   ```
3. Review the plan, then `make tf-apply`.
4. For prod use `ENV=prod`. The Jenkins pipeline does this for you: lint, test, build, plan, a manual approval step, then `apply` of the exact reviewed plan, on `main` for `ENVIRONMENT=prod` only. It expects a Jenkins credential with id `aws-deploy`.

GitHub Actions (`.github/workflows/ci.yml`) runs `go vet`, `go test -race`, the build, golangci-lint, and `fmt`, `validate` and tflint on the Terraform. It never applies.

## Cost notes

No figures here, since prices change by region and over time; check the AWS pricing pages and use the calculator with your own traffic.

- Pay per use, near zero when idle: Lambda (arm64), API Gateway HTTP API, DynamoDB on-demand, SQS DLQ.
- Fixed while it exists: a provisioned Kinesis shard bills per hour even with no clicks (the main idle cost, and the reason `dev` uses one shard), each CloudWatch alarm, and the CloudWatch dashboard. On-demand Kinesis has a different, usage-based pricing shape that suits spiky or unknown traffic.
- Scales with traffic: DynamoDB writes. Batching in the aggregator turns a burst of clicks on one link into one write per (link, day) per batch instead of one per click.
- Log cost is bounded by retention (7 days dev, 30 days prod) and the access-log format only carries a few fields.
- If traffic stays low, replacing Kinesis with SQS removes the shard-hour cost (see the trade-off above).

## Design decisions and limits

- Interfaces at the edges (`Store`, `Publisher`, `DynamoAPI`, `KinesisAPI`, `Counter`), with business logic free of the AWS SDK.
- Stats are daily and UTC; there is no hourly or per-referrer breakdown yet, though the event already carries referer and user agent.
- Raw IP addresses are not stored.
- `GET /{code}` and `GET /links` coexist because API Gateway prefers the more specific static route, and `links` is a reserved alias.
- No custom domain, WAF or abuse protection (URL scanning, rate limits per owner) is included.
