// Package model holds the plain types shared by the service, store and handlers.
package model

import "time"

// Link is a short link.
type Link struct {
	Code      string     `json:"code"`
	URL       string     `json:"url"`
	Owner     string     `json:"owner"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// Expired reports whether the link is past its expiry at the given time.
// DynamoDB TTL deletion can lag by up to 48 hours, so reads must check this.
func (l Link) Expired(now time.Time) bool {
	return l.ExpiresAt != nil && !now.Before(*l.ExpiresAt)
}

// DailyCount is the aggregated click count for one UTC day (YYYY-MM-DD).
type DailyCount struct {
	Day    string `json:"day"`
	Clicks int64  `json:"clicks"`
}

// ClickEvent is what the redirect Lambda publishes to the stream.
type ClickEvent struct {
	Code      string    `json:"code"`
	At        time.Time `json:"at"`
	Referer   string    `json:"referer,omitempty"`
	UserAgent string    `json:"user_agent,omitempty"`
}

// DayFormat is the layout used for the day part of stats sort keys.
const DayFormat = "2006-01-02"
