package logging

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestNewWritesJSONWithService(t *testing.T) {
	var buf bytes.Buffer
	NewWithWriter("create", &buf).Info("hello", "code", "abc")

	var got map[string]any
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("log line is not JSON: %v: %s", err, buf.String())
	}
	if got["service"] != "create" || got["msg"] != "hello" || got["code"] != "abc" {
		t.Fatalf("unexpected fields: %v", got)
	}
}

func TestLevelFromEnv(t *testing.T) {
	t.Setenv("LOG_LEVEL", "debug")
	var buf bytes.Buffer
	NewWithWriter("x", &buf).Debug("dbg")
	if buf.Len() == 0 {
		t.Fatal("debug line dropped with LOG_LEVEL=debug")
	}
}
