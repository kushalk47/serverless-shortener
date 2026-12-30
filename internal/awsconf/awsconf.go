// Package awsconf reads the environment shared by the Lambda entrypoints.
package awsconf

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

// Required returns the env var or an error naming it.
func Required(name string) (string, error) {
	v := os.Getenv(name)
	if v == "" {
		return "", fmt.Errorf("environment variable %s is required", name)
	}
	return v, nil
}

// DaysOrDefault parses an integer number of days from env, falling back to def.
func DaysOrDefault(name string, def int) time.Duration {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil && n > 0 {
		return time.Duration(n) * 24 * time.Hour
	}
	return time.Duration(def) * 24 * time.Hour
}
