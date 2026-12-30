package model

import (
	"testing"
	"time"
)

func TestExpired(t *testing.T) {
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Second), now.Add(time.Second)
	if (Link{}).Expired(now) {
		t.Error("no expiry must never expire")
	}
	if !(Link{ExpiresAt: &past}).Expired(now) || !(Link{ExpiresAt: &now}).Expired(now) {
		t.Error("past or exact expiry must be expired")
	}
	if (Link{ExpiresAt: &future}).Expired(now) {
		t.Error("future expiry must not be expired")
	}
}
