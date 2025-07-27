package main

import (
	"os"
	"strings"
)

// Check if debug logging is enabled via environment variable
func debugEnabled() bool {
	debug := os.Getenv("CLAUDE_USAGE_DEBUG")
	return debug == "1" || strings.ToLower(debug) == "true"
}