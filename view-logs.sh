#!/bin/bash

# Script to view and analyze claude-usage-tracker debug logs

LOG_FILE="${HOME}/claude-code-usage/debug.json"

if [ "$1" = "tail" ]; then
    # Follow log in real-time
    tail -f "$LOG_FILE" | jq -r '. | "\(.timestamp) [\(.event)] \(.data)"'
elif [ "$1" = "metrics" ]; then
    # Show only metric-related events
    cat "$LOG_FILE" | jq -r 'select(.event | contains("metric")) | "\(.timestamp) [\(.event)] \(.data)"'
elif [ "$1" = "errors" ]; then
    # Show only error events
    cat "$LOG_FILE" | jq -r 'select(.event | contains("error")) | "\(.timestamp) [\(.event)] \(.data)"'
elif [ "$1" = "raw" ]; then
    # Show raw JSON with pretty printing
    tail -20 "$LOG_FILE" | jq '.'
else
    # Show recent entries formatted
    echo "Recent log entries:"
    tail -20 "$LOG_FILE" | jq -r '. | "\(.timestamp) [\(.event)] \(.data)"'
    echo ""
    echo "Usage:"
    echo "  $0          - Show recent entries"
    echo "  $0 tail     - Follow log in real-time"
    echo "  $0 metrics  - Show only metric events"
    echo "  $0 errors   - Show only error events"
    echo "  $0 raw      - Show raw JSON"
fi