// Package aggregator turns a batch of Kinesis click records into daily counters.
package aggregator

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"

	"github.com/aws/aws-lambda-go/events"

	"github.com/kushalk47/serverless-shortener/internal/model"
)

// Counter adds to a (code, day) click counter. Implemented by store.Dynamo.
type Counter interface {
	IncrementDaily(ctx context.Context, code, day string, n int64) error
}

// Aggregator folds click records into per-(code, day) counts.
type Aggregator struct {
	Counter Counter
	Log     *slog.Logger
}

type key struct{ code, day string }

type bucket struct {
	n          int64
	firstIndex int // index of the first record that contributed, for partial-batch reporting
}

// Handle aggregates the batch in memory so a hot link costs one DynamoDB write
// per batch instead of one per click, then flushes each bucket.
//
// Malformed records are logged and skipped: retrying them would block the
// shard forever. If a flush fails the response reports the earliest record
// that contributed to a failed bucket, so Kinesis resumes from there
// (ReportBatchItemFailures). Records after that point that were already counted
// will be counted again on retry; delivery is at-least-once (see README).
func (a *Aggregator) Handle(ctx context.Context, ev events.KinesisEvent) (events.KinesisEventResponse, error) {
	buckets := map[key]*bucket{}
	for i, r := range ev.Records {
		var ce model.ClickEvent
		if err := json.Unmarshal(r.Kinesis.Data, &ce); err != nil || ce.Code == "" || ce.At.IsZero() {
			a.Log.Warn("skipping malformed click record", "sequence", r.Kinesis.SequenceNumber, "error", err)
			continue
		}
		k := key{ce.Code, ce.At.UTC().Format(model.DayFormat)}
		b := buckets[k]
		if b == nil {
			b = &bucket{firstIndex: i}
			buckets[k] = b
		}
		b.n++
	}

	keys := make([]key, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return buckets[keys[i]].firstIndex < buckets[keys[j]].firstIndex
	})

	failedAt := -1
	for _, k := range keys {
		b := buckets[k]
		if err := a.Counter.IncrementDaily(ctx, k.code, k.day, b.n); err != nil {
			a.Log.Error("increment failed", "code", k.code, "day", k.day, "clicks", b.n, "error", err)
			if failedAt == -1 || b.firstIndex < failedAt {
				failedAt = b.firstIndex
			}
		}
	}

	resp := events.KinesisEventResponse{BatchItemFailures: []events.KinesisBatchItemFailure{}}
	if failedAt >= 0 {
		resp.BatchItemFailures = append(resp.BatchItemFailures, events.KinesisBatchItemFailure{
			ItemIdentifier: ev.Records[failedAt].Kinesis.SequenceNumber,
		})
	}
	a.Log.Info("batch aggregated", "records", len(ev.Records), "buckets", len(buckets), "failed", failedAt >= 0)
	return resp, nil
}
