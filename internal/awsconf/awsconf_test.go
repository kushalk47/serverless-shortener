package awsconf

import (
	"testing"
	"time"
)

func TestRequired(t *testing.T) {
	t.Setenv("X_SET", "v")
	if v, err := Required("X_SET"); err != nil || v != "v" {
		t.Fatalf("got %q, %v", v, err)
	}
	if _, err := Required("X_DEFINITELY_UNSET"); err == nil {
		t.Fatal("expected error")
	}
}

func TestDaysOrDefault(t *testing.T) {
	t.Setenv("D", "10")
	if got := DaysOrDefault("D", 365); got != 10*24*time.Hour {
		t.Fatalf("got %v", got)
	}
	t.Setenv("D", "junk")
	if got := DaysOrDefault("D", 365); got != 365*24*time.Hour {
		t.Fatalf("got %v", got)
	}
}
