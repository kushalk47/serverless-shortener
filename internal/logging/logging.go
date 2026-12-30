// Package logging builds the structured JSON logger used by every Lambda.
package logging

import (
	"io"
	"log/slog"
	"os"
)

// New returns a JSON logger tagged with the service name. Lambda ships stdout
// to CloudWatch Logs, so one JSON object per line is all that is needed.
func New(service string) *slog.Logger {
	return NewWithWriter(service, os.Stdout)
}

// NewWithWriter is New with an explicit sink, used by tests.
func NewWithWriter(service string, w io.Writer) *slog.Logger {
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: levelFromEnv()})
	return slog.New(h).With("service", service)
}

func levelFromEnv() slog.Level {
	var l slog.Level
	if err := l.UnmarshalText([]byte(os.Getenv("LOG_LEVEL"))); err != nil {
		return slog.LevelInfo
	}
	return l
}
