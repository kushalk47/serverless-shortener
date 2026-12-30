// Package shortener holds the business rules: creating links, resolving them
// and reading stats. It depends only on small interfaces so it can be tested
// without AWS.
package shortener

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/kushalk47/serverless-shortener/internal/model"
)

var (
	ErrInvalidURL   = errors.New("invalid url")
	ErrInvalidAlias = errors.New("invalid alias")
	ErrInvalidTTL   = errors.New("invalid ttl")
	ErrInvalidRange = errors.New("invalid date range")
	ErrAliasTaken   = errors.New("alias already taken")
	ErrNotFound     = errors.New("link not found")
	ErrExpired      = errors.New("link expired")
	ErrForbidden    = errors.New("forbidden")
)

// Store is the persistence port. Implemented by store.Dynamo.
type Store interface {
	// PutLink writes the link only if the code is free; otherwise ErrAliasTaken.
	PutLink(ctx context.Context, l model.Link) error
	// GetLink returns ErrNotFound when the code does not exist.
	GetLink(ctx context.Context, code string) (model.Link, error)
	// DailyCounts returns counts for days in [from, to] (YYYY-MM-DD, inclusive).
	DailyCounts(ctx context.Context, code, from, to string) ([]model.DailyCount, error)
	// LinksByOwner returns the owner's links, newest first.
	LinksByOwner(ctx context.Context, owner string, limit int32) ([]model.Link, error)
}

// Publisher sends click events to the stream.
type Publisher interface {
	Publish(ctx context.Context, e model.ClickEvent) error
}

const (
	AnonymousOwner = "anonymous"
	maxURLLen      = 2048
	maxTTL         = 366 * 24 * time.Hour
	maxStatsDays   = 366
	defaultDays    = 30
	codeLen        = 7
	maxCodeRetries = 5
	alphabet       = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var (
	aliasRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{3,32}$`)
	reserved = map[string]bool{"links": true, "health": true, "favicon.ico": true, "robots.txt": true}
)

// Service wires the store and publisher together.
type Service struct {
	Store     Store
	Publisher Publisher
	Log       *slog.Logger
	Now       func() time.Time
	// NewCode generates a random code; overridable in tests.
	NewCode func() (string, error)
}

// New returns a Service with production defaults.
func New(s Store, p Publisher, log *slog.Logger) *Service {
	return &Service{Store: s, Publisher: p, Log: log, Now: time.Now, NewCode: randomCode}
}

// CreateInput is the validated-at-the-edge request to create a link.
type CreateInput struct {
	URL   string
	Alias string        // optional custom code
	TTL   time.Duration // optional; zero means never expires
	Owner string
}

// Create stores a new link. Random codes are retried on collision; a custom
// alias that is taken fails with ErrAliasTaken.
func (s *Service) Create(ctx context.Context, in CreateInput) (model.Link, error) {
	if err := validateURL(in.URL); err != nil {
		return model.Link{}, err
	}
	if in.TTL < 0 || in.TTL > maxTTL {
		return model.Link{}, fmt.Errorf("%w: must be between 0 and %d seconds", ErrInvalidTTL, int64(maxTTL.Seconds()))
	}
	owner := in.Owner
	if owner == "" {
		owner = AnonymousOwner
	}
	now := s.Now().UTC()
	link := model.Link{URL: in.URL, Owner: owner, CreatedAt: now}
	if in.TTL > 0 {
		exp := now.Add(in.TTL)
		link.ExpiresAt = &exp
	}

	if in.Alias != "" {
		if !aliasRe.MatchString(in.Alias) || reserved[strings.ToLower(in.Alias)] {
			return model.Link{}, fmt.Errorf("%w: use 3-32 letters, digits, - or _", ErrInvalidAlias)
		}
		link.Code = in.Alias
		if err := s.Store.PutLink(ctx, link); err != nil {
			return model.Link{}, err
		}
		return link, nil
	}

	for range maxCodeRetries {
		code, err := s.NewCode()
		if err != nil {
			return model.Link{}, fmt.Errorf("generate code: %w", err)
		}
		link.Code = code
		err = s.Store.PutLink(ctx, link)
		if err == nil {
			return link, nil
		}
		if !errors.Is(err, ErrAliasTaken) {
			return model.Link{}, err
		}
		s.Log.Warn("code collision, retrying", "code", code)
	}
	return model.Link{}, fmt.Errorf("could not allocate a free code after %d attempts", maxCodeRetries)
}

// ClickMeta is request metadata recorded with a click.
type ClickMeta struct {
	Referer   string
	UserAgent string
}

// Resolve returns the destination for code and records a click. A failure to
// publish the click never blocks the redirect: analytics are best effort.
func (s *Service) Resolve(ctx context.Context, code string, meta ClickMeta) (string, error) {
	l, err := s.Store.GetLink(ctx, code)
	if err != nil {
		return "", err
	}
	now := s.Now().UTC()
	if l.Expired(now) {
		return "", ErrExpired
	}
	ev := model.ClickEvent{Code: code, At: now, Referer: meta.Referer, UserAgent: meta.UserAgent}
	if err := s.Publisher.Publish(ctx, ev); err != nil {
		s.Log.Error("publish click failed", "code", code, "error", err)
	}
	return l.URL, nil
}

// Stats is the response of the stats endpoint.
type Stats struct {
	Link  model.Link         `json:"link"`
	From  string             `json:"from"`
	To    string             `json:"to"`
	Total int64              `json:"total_clicks"`
	Daily []model.DailyCount `json:"daily"`
}

// Stats returns daily click counts for a link. from/to are YYYY-MM-DD and
// optional (default: the last 30 days). A link owned by a real user is only
// visible to that user; anonymous links are public.
func (s *Service) Stats(ctx context.Context, caller, code, from, to string) (Stats, error) {
	l, err := s.Store.GetLink(ctx, code)
	if err != nil {
		return Stats{}, err
	}
	if l.Owner != AnonymousOwner && l.Owner != caller {
		return Stats{}, ErrForbidden
	}
	from, to, err = resolveRange(s.Now().UTC(), from, to)
	if err != nil {
		return Stats{}, err
	}
	days, err := s.Store.DailyCounts(ctx, code, from, to)
	if err != nil {
		return Stats{}, err
	}
	var total int64
	for _, d := range days {
		total += d.Clicks
	}
	return Stats{Link: l, From: from, To: to, Total: total, Daily: days}, nil
}

// ListMine returns the caller's links. Anonymous callers have none to list.
func (s *Service) ListMine(ctx context.Context, caller string, limit int32) ([]model.Link, error) {
	if caller == "" || caller == AnonymousOwner {
		return nil, ErrForbidden
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	return s.Store.LinksByOwner(ctx, caller, limit)
}

func resolveRange(now time.Time, from, to string) (string, string, error) {
	end := now
	if to != "" {
		t, err := time.Parse(model.DayFormat, to)
		if err != nil {
			return "", "", fmt.Errorf("%w: to must be YYYY-MM-DD", ErrInvalidRange)
		}
		end = t
	}
	start := end.AddDate(0, 0, -(defaultDays - 1))
	if from != "" {
		t, err := time.Parse(model.DayFormat, from)
		if err != nil {
			return "", "", fmt.Errorf("%w: from must be YYYY-MM-DD", ErrInvalidRange)
		}
		start = t
	}
	if start.After(end) {
		return "", "", fmt.Errorf("%w: from is after to", ErrInvalidRange)
	}
	if end.Sub(start) > maxStatsDays*24*time.Hour {
		return "", "", fmt.Errorf("%w: at most %d days", ErrInvalidRange, maxStatsDays)
	}
	return start.Format(model.DayFormat), end.Format(model.DayFormat), nil
}

func validateURL(raw string) error {
	if raw == "" || len(raw) > maxURLLen {
		return fmt.Errorf("%w: must be 1-%d characters", ErrInvalidURL, maxURLLen)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("%w: must be an absolute http(s) URL", ErrInvalidURL)
	}
	return nil
}

// randomCode returns a codeLen base62 string using crypto/rand. Bytes >= 248
// are rejected so every character is equally likely (248 = 4*62).
func randomCode() (string, error) {
	out := make([]byte, 0, codeLen)
	buf := make([]byte, codeLen*2)
	for len(out) < codeLen {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		for _, b := range buf {
			if b >= 248 {
				continue
			}
			out = append(out, alphabet[int(b)%len(alphabet)])
			if len(out) == codeLen {
				break
			}
		}
	}
	return string(out), nil
}
