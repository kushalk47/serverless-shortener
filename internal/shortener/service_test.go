package shortener_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"testing"
	"time"

	"github.com/kushalk47/serverless-shortener/internal/fakes"
	"github.com/kushalk47/serverless-shortener/internal/model"
	"github.com/kushalk47/serverless-shortener/internal/shortener"
)

var fixedNow = time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)

func newSvc(codes ...string) (*shortener.Service, *fakes.MemStore, *fakes.MemPublisher) {
	st, pub := fakes.NewMemStore(), &fakes.MemPublisher{}
	svc := shortener.New(st, pub, slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.Now = func() time.Time { return fixedNow }
	if len(codes) > 0 {
		i := 0
		svc.NewCode = func() (string, error) {
			c := codes[min(i, len(codes)-1)]
			i++
			return c, nil
		}
	}
	return svc, st, pub
}

func TestCreateRandomCode(t *testing.T) {
	svc, st, _ := newSvc()
	l, err := svc.Create(context.Background(), shortener.CreateInput{URL: "https://example.com/a?b=1"})
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9A-Za-z]{7}$`).MatchString(l.Code) {
		t.Fatalf("unexpected code %q", l.Code)
	}
	if l.Owner != shortener.AnonymousOwner || l.ExpiresAt != nil {
		t.Fatalf("unexpected defaults: %+v", l)
	}
	if _, ok := st.Links[l.Code]; !ok {
		t.Fatal("link not stored")
	}
}

func TestCreateRetriesOnCollision(t *testing.T) {
	svc, st, _ := newSvc("taken01", "taken01", "fresh02")
	st.Links["taken01"] = model.Link{Code: "taken01"}
	l, err := svc.Create(context.Background(), shortener.CreateInput{URL: "https://example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if l.Code != "fresh02" {
		t.Fatalf("got %q, want fresh02", l.Code)
	}
}

func TestCreateGivesUpAfterRepeatedCollisions(t *testing.T) {
	svc, st, _ := newSvc("same001")
	st.Links["same001"] = model.Link{Code: "same001"}
	if _, err := svc.Create(context.Background(), shortener.CreateInput{URL: "https://example.com"}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestCreateAlias(t *testing.T) {
	svc, _, _ := newSvc()
	ctx := context.Background()
	in := shortener.CreateInput{URL: "https://example.com", Alias: "my-link_1", Owner: "u1"}
	l, err := svc.Create(ctx, in)
	if err != nil || l.Code != "my-link_1" || l.Owner != "u1" {
		t.Fatalf("got %+v, %v", l, err)
	}
	if _, err := svc.Create(ctx, in); !errors.Is(err, shortener.ErrAliasTaken) {
		t.Fatalf("second create: got %v, want ErrAliasTaken", err)
	}
}

func TestCreateValidation(t *testing.T) {
	svc, _, _ := newSvc()
	tests := []struct {
		name string
		in   shortener.CreateInput
		want error
	}{
		{"empty url", shortener.CreateInput{}, shortener.ErrInvalidURL},
		{"no scheme", shortener.CreateInput{URL: "example.com"}, shortener.ErrInvalidURL},
		{"ftp scheme", shortener.CreateInput{URL: "ftp://example.com"}, shortener.ErrInvalidURL},
		{"javascript scheme", shortener.CreateInput{URL: "javascript:alert(1)"}, shortener.ErrInvalidURL},
		{"too long", shortener.CreateInput{URL: "https://e.com/" + string(make([]byte, 2100))}, shortener.ErrInvalidURL},
		{"short alias", shortener.CreateInput{URL: "https://e.com", Alias: "ab"}, shortener.ErrInvalidAlias},
		{"bad alias chars", shortener.CreateInput{URL: "https://e.com", Alias: "a/b c"}, shortener.ErrInvalidAlias},
		{"reserved alias", shortener.CreateInput{URL: "https://e.com", Alias: "Links"}, shortener.ErrInvalidAlias},
		{"negative ttl", shortener.CreateInput{URL: "https://e.com", TTL: -time.Second}, shortener.ErrInvalidTTL},
		{"huge ttl", shortener.CreateInput{URL: "https://e.com", TTL: 400 * 24 * time.Hour}, shortener.ErrInvalidTTL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := svc.Create(context.Background(), tt.in); !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}

func TestCreateTTLSetsExpiry(t *testing.T) {
	svc, _, _ := newSvc()
	l, err := svc.Create(context.Background(), shortener.CreateInput{URL: "https://e.com", TTL: time.Hour})
	if err != nil || l.ExpiresAt == nil || !l.ExpiresAt.Equal(fixedNow.Add(time.Hour)) {
		t.Fatalf("got %+v, %v", l, err)
	}
}

func TestResolvePublishesClick(t *testing.T) {
	svc, st, pub := newSvc()
	st.Links["abc"] = model.Link{Code: "abc", URL: "https://example.com/x"}
	got, err := svc.Resolve(context.Background(), "abc", shortener.ClickMeta{Referer: "https://r.example", UserAgent: "ua"})
	if err != nil || got != "https://example.com/x" {
		t.Fatalf("got %q, %v", got, err)
	}
	if len(pub.Events) != 1 {
		t.Fatalf("published %d events", len(pub.Events))
	}
	if e := pub.Events[0]; e.Code != "abc" || e.Referer != "https://r.example" || !e.At.Equal(fixedNow) {
		t.Fatalf("bad event %+v", e)
	}
}

func TestResolveNotFoundAndExpired(t *testing.T) {
	svc, st, pub := newSvc()
	if _, err := svc.Resolve(context.Background(), "nope", shortener.ClickMeta{}); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	past := fixedNow.Add(-time.Minute)
	st.Links["old"] = model.Link{Code: "old", URL: "https://e.com", ExpiresAt: &past}
	if _, err := svc.Resolve(context.Background(), "old", shortener.ClickMeta{}); !errors.Is(err, shortener.ErrExpired) {
		t.Fatalf("got %v", err)
	}
	if len(pub.Events) != 0 {
		t.Fatal("clicks on missing or expired links must not be published")
	}
}

func TestResolveSurvivesPublishFailure(t *testing.T) {
	svc, st, pub := newSvc()
	st.Links["abc"] = model.Link{Code: "abc", URL: "https://example.com"}
	pub.Err = errors.New("kinesis down")
	got, err := svc.Resolve(context.Background(), "abc", shortener.ClickMeta{})
	if err != nil || got != "https://example.com" {
		t.Fatalf("redirect must still work, got %q, %v", got, err)
	}
}

func TestStats(t *testing.T) {
	svc, st, _ := newSvc()
	st.Links["abc"] = model.Link{Code: "abc", URL: "https://e.com", Owner: shortener.AnonymousOwner}
	st.Counts["abc"] = map[string]int64{"2026-12-28": 3, "2026-12-29": 5, "2026-10-01": 100}

	res, err := svc.Stats(context.Background(), "", "abc", "", "")
	if err != nil {
		t.Fatal(err)
	}
	// default window is the last 30 days, which excludes 2026-10-01.
	if res.Total != 8 || len(res.Daily) != 2 || res.From != "2026-12-01" || res.To != "2026-12-30" {
		t.Fatalf("unexpected stats %+v", res)
	}

	res, err = svc.Stats(context.Background(), "", "abc", "2026-10-01", "2026-12-31")
	if err != nil || res.Total != 108 {
		t.Fatalf("explicit range: %+v, %v", res, err)
	}
}

func TestStatsRangeErrors(t *testing.T) {
	svc, st, _ := newSvc()
	st.Links["abc"] = model.Link{Code: "abc", Owner: shortener.AnonymousOwner}
	for _, r := range [][2]string{{"bad", ""}, {"", "bad"}, {"2026-12-10", "2026-12-01"}, {"2024-01-01", "2026-12-01"}} {
		if _, err := svc.Stats(context.Background(), "", "abc", r[0], r[1]); !errors.Is(err, shortener.ErrInvalidRange) {
			t.Errorf("range %v: got %v", r, err)
		}
	}
}

func TestStatsOwnership(t *testing.T) {
	svc, st, _ := newSvc()
	st.Links["mine"] = model.Link{Code: "mine", Owner: "u1"}
	if _, err := svc.Stats(context.Background(), "u2", "mine", "", ""); !errors.Is(err, shortener.ErrForbidden) {
		t.Fatalf("got %v", err)
	}
	if _, err := svc.Stats(context.Background(), "u1", "mine", "", ""); err != nil {
		t.Fatalf("owner must be allowed: %v", err)
	}
	if _, err := svc.Stats(context.Background(), "u1", "ghost", "", ""); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestListMine(t *testing.T) {
	svc, st, _ := newSvc()
	st.Links["a"] = model.Link{Code: "a", Owner: "u1", CreatedAt: fixedNow.Add(-time.Hour)}
	st.Links["b"] = model.Link{Code: "b", Owner: "u1", CreatedAt: fixedNow}
	st.Links["c"] = model.Link{Code: "c", Owner: "u2", CreatedAt: fixedNow}

	links, err := svc.ListMine(context.Background(), "u1", 0)
	if err != nil || len(links) != 2 || links[0].Code != "b" {
		t.Fatalf("got %+v, %v", links, err)
	}
	if _, err := svc.ListMine(context.Background(), "", 10); !errors.Is(err, shortener.ErrForbidden) {
		t.Fatalf("anonymous must be forbidden, got %v", err)
	}
}

func TestStoreErrorsPropagate(t *testing.T) {
	svc, st, _ := newSvc()
	st.Err = errors.New("boom")
	if _, err := svc.Create(context.Background(), shortener.CreateInput{URL: "https://e.com"}); err == nil {
		t.Fatal("expected error")
	}
	if _, err := svc.Resolve(context.Background(), "x", shortener.ClickMeta{}); err == nil {
		t.Fatal("expected error")
	}
}
