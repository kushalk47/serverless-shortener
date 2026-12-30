package aggregator_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"

	"github.com/kushalk47/serverless-shortener/internal/aggregator"
	"github.com/kushalk47/serverless-shortener/internal/model"
)

type call struct {
	code, day string
	n         int64
}

type fakeCounter struct {
	mu     sync.Mutex
	calls  []call
	failOn string // code that errors
}

func (f *fakeCounter) IncrementDaily(_ context.Context, code, day string, n int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if code == f.failOn {
		return errors.New("write failed")
	}
	f.calls = append(f.calls, call{code, day, n})
	return nil
}

func record(seq string, data []byte) events.KinesisEventRecord {
	return events.KinesisEventRecord{Kinesis: events.KinesisRecord{SequenceNumber: seq, Data: data}}
}

func click(seq, code string, at time.Time) events.KinesisEventRecord {
	b, _ := json.Marshal(model.ClickEvent{Code: code, At: at})
	return record(seq, b)
}

func newAgg(c *fakeCounter) *aggregator.Aggregator {
	return &aggregator.Aggregator{Counter: c, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

var (
	d1 = time.Date(2026, 12, 29, 23, 59, 0, 0, time.UTC)
	d2 = time.Date(2026, 12, 30, 0, 1, 0, 0, time.UTC)
)

func TestGroupsByCodeAndDay(t *testing.T) {
	c := &fakeCounter{}
	ev := events.KinesisEvent{Records: []events.KinesisEventRecord{
		click("1", "abc", d1), click("2", "abc", d1), click("3", "abc", d2), click("4", "xyz", d1), click("5", "abc", d1),
	}}
	resp, err := newAgg(c).Handle(context.Background(), ev)
	if err != nil || len(resp.BatchItemFailures) != 0 {
		t.Fatalf("unexpected: %+v, %v", resp, err)
	}
	want := []call{{"abc", "2026-12-29", 3}, {"abc", "2026-12-30", 1}, {"xyz", "2026-12-29", 1}}
	if fmt.Sprint(c.calls) != fmt.Sprint(want) {
		t.Fatalf("calls %v, want %v", c.calls, want)
	}
}

func TestDayBoundaryUsesUTC(t *testing.T) {
	c := &fakeCounter{}
	ist := time.FixedZone("IST", 5*3600+1800)
	ev := events.KinesisEvent{Records: []events.KinesisEventRecord{click("1", "abc", time.Date(2026, 12, 30, 2, 0, 0, 0, ist))}}
	if _, err := newAgg(c).Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if c.calls[0].day != "2026-12-29" {
		t.Fatalf("day %s, want 2026-12-29 (UTC)", c.calls[0].day)
	}
}

func TestMalformedRecordsAreSkippedNotRetried(t *testing.T) {
	c := &fakeCounter{}
	ev := events.KinesisEvent{Records: []events.KinesisEventRecord{
		record("1", []byte("not json")),
		record("2", []byte(`{"code":"","at":"2026-12-30T00:00:00Z"}`)),
		record("3", []byte(`{"code":"abc"}`)),
		click("4", "abc", d2),
	}}
	resp, _ := newAgg(c).Handle(context.Background(), ev)
	if len(resp.BatchItemFailures) != 0 {
		t.Fatalf("poison records must not be reported as failures: %+v", resp)
	}
	if len(c.calls) != 1 || c.calls[0].n != 1 {
		t.Fatalf("calls %v", c.calls)
	}
}

func TestReportsEarliestFailedRecord(t *testing.T) {
	c := &fakeCounter{failOn: "bad"}
	ev := events.KinesisEvent{Records: []events.KinesisEventRecord{
		click("seq-1", "ok", d1), click("seq-2", "bad", d1), click("seq-3", "ok", d1), click("seq-4", "bad", d2),
	}}
	resp, err := newAgg(c).Handle(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.BatchItemFailures) != 1 || resp.BatchItemFailures[0].ItemIdentifier != "seq-2" {
		t.Fatalf("got %+v, want seq-2", resp.BatchItemFailures)
	}
}

func TestEmptyBatch(t *testing.T) {
	c := &fakeCounter{}
	resp, err := newAgg(c).Handle(context.Background(), events.KinesisEvent{})
	if err != nil || len(resp.BatchItemFailures) != 0 || len(c.calls) != 0 {
		t.Fatalf("%+v %v %v", resp, err, c.calls)
	}
}
