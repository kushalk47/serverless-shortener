package store_test

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/kushalk47/serverless-shortener/internal/fakes"
	"github.com/kushalk47/serverless-shortener/internal/model"
	"github.com/kushalk47/serverless-shortener/internal/shortener"
	"github.com/kushalk47/serverless-shortener/internal/store"
)

func newStore() (*store.Dynamo, *fakes.FakeDynamo) {
	f := fakes.NewFakeDynamo()
	return &store.Dynamo{DB: f, Table: "t", StatsRetention: 30 * 24 * time.Hour}, f
}

var created = time.Date(2026, 12, 30, 10, 0, 0, 123, time.UTC)

func TestPutGetRoundTrip(t *testing.T) {
	d, _ := newStore()
	exp := created.Add(time.Hour).Truncate(time.Second)
	in := model.Link{Code: "abc", URL: "https://e.com/x", Owner: "u1", CreatedAt: created, ExpiresAt: &exp}
	if err := d.PutLink(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetLink(context.Background(), "abc")
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != in.URL || got.Owner != "u1" || !got.CreatedAt.Equal(created) || got.ExpiresAt == nil || !got.ExpiresAt.Equal(exp) {
		t.Fatalf("round trip mismatch: %+v", got)
	}
}

func TestPutLinkIsConditional(t *testing.T) {
	d, f := newStore()
	ctx := context.Background()
	if err := d.PutLink(ctx, model.Link{Code: "abc", URL: "https://first", Owner: "u", CreatedAt: created}); err != nil {
		t.Fatal(err)
	}
	err := d.PutLink(ctx, model.Link{Code: "abc", URL: "https://second", Owner: "u", CreatedAt: created})
	if !errors.Is(err, shortener.ErrAliasTaken) {
		t.Fatalf("got %v, want ErrAliasTaken", err)
	}
	got, _ := d.GetLink(ctx, "abc")
	if got.URL != "https://first" {
		t.Fatal("existing link was overwritten")
	}
	f.Err = errors.New("throttled")
	if err := d.PutLink(ctx, model.Link{Code: "zzz", CreatedAt: created}); err == nil || errors.Is(err, shortener.ErrAliasTaken) {
		t.Fatalf("other errors must not look like a collision: %v", err)
	}
}

func TestGetLinkNotFound(t *testing.T) {
	d, _ := newStore()
	if _, err := d.GetLink(context.Background(), "nope"); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestIncrementAndDailyCounts(t *testing.T) {
	d, f := newStore()
	ctx := context.Background()
	for _, c := range []struct {
		day string
		n   int64
	}{{"2026-12-28", 2}, {"2026-12-29", 1}, {"2026-12-29", 4}, {"2026-12-30", 7}} {
		if err := d.IncrementDaily(ctx, "abc", c.day, c.n); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.IncrementDaily(ctx, "other", "2026-12-29", 99); err != nil {
		t.Fatal(err)
	}

	f.PageSize = 1 // force pagination
	got, err := d.DailyCounts(ctx, "abc", "2026-12-29", "2026-12-30")
	if err != nil {
		t.Fatal(err)
	}
	want := []model.DailyCount{{Day: "2026-12-29", Clicks: 5}, {Day: "2026-12-30", Clicks: 7}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestIncrementSetsRetentionTTL(t *testing.T) {
	d, f := newStore()
	if err := d.IncrementDaily(context.Background(), "abc", "2026-12-30", 1); err != nil {
		t.Fatal(err)
	}
	it := f.Items["LINK#abc|DAY#2026-12-30"]
	ttl := it["ttl"].(*types.AttributeValueMemberN).Value
	want := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC).Add(30 * 24 * time.Hour).Unix()
	if ttl != itoa(want) {
		t.Fatalf("ttl %s, want %d", ttl, want)
	}
}

func TestIncrementRejectsBadDay(t *testing.T) {
	d, _ := newStore()
	if err := d.IncrementDaily(context.Background(), "abc", "30-12-2026", 1); err == nil {
		t.Fatal("expected error")
	}
}

func TestLinksByOwnerNewestFirst(t *testing.T) {
	d, _ := newStore()
	ctx := context.Background()
	for i, code := range []string{"one", "two", "three"} {
		l := model.Link{Code: code, URL: "https://e.com", Owner: "u1", CreatedAt: created.Add(time.Duration(i) * time.Minute)}
		if err := d.PutLink(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.PutLink(ctx, model.Link{Code: "x", URL: "https://e.com", Owner: "u2", CreatedAt: created}); err != nil {
		t.Fatal(err)
	}
	got, err := d.LinksByOwner(ctx, "u1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Code != "three" || got[1].Code != "two" {
		t.Fatalf("got %+v", got)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
