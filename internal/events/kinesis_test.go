package events_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/kushalk47/serverless-shortener/internal/events"
	"github.com/kushalk47/serverless-shortener/internal/fakes"
	"github.com/kushalk47/serverless-shortener/internal/model"
)

func TestPublishUsesCodeAsPartitionKey(t *testing.T) {
	fk := &fakes.FakeKinesis{}
	pub := &events.Kinesis{Client: fk, Stream: "clicks"}
	ev := model.ClickEvent{Code: "abc", At: time.Date(2026, 12, 30, 1, 2, 3, 0, time.UTC), Referer: "r"}
	if err := pub.Publish(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if len(fk.Records) != 1 {
		t.Fatalf("got %d records", len(fk.Records))
	}
	rec := fk.Records[0]
	if *rec.StreamName != "clicks" || *rec.PartitionKey != "abc" {
		t.Fatalf("stream %q key %q", *rec.StreamName, *rec.PartitionKey)
	}
	var back model.ClickEvent
	if err := json.Unmarshal(rec.Data, &back); err != nil || back.Code != "abc" || !back.At.Equal(ev.At) {
		t.Fatalf("payload round trip failed: %+v, %v", back, err)
	}
}

func TestPublishWrapsErrors(t *testing.T) {
	boom := errors.New("boom")
	pub := &events.Kinesis{Client: &fakes.FakeKinesis{Err: boom}, Stream: "s"}
	if err := pub.Publish(context.Background(), model.ClickEvent{Code: "a"}); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
}
