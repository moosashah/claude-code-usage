#!/bin/bash

# Get the directory where this script is located
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# Generate a unique session ID
SESSION_ID=$(uuidgen 2>/dev/null || cat /proc/sys/kernel/random/uuid 2>/dev/null || echo "$(date +%s)-$$")

# Check if server is already running
if ! curl -s http://localhost:4318/sessions > /dev/null 2>&1; then
    # Build the Go server if not already built
    if [ ! -f "$SCRIPT_DIR/claude-usage-tracker" ]; then
        echo "Building usage tracker..."
        cd "$SCRIPT_DIR" && go build -o claude-usage-tracker .
        if [ $? -ne 0 ]; then
            echo "Failed to build usage tracker"
            exit 1
        fi
    fi
    
    # Start the server if not running
    echo "Starting usage tracking server..."
    nohup "$SCRIPT_DIR/claude-usage-tracker" > "$SCRIPT_DIR/tracker.log" 2>&1 &
    
    # Wait for server to be ready
    for i in {1..10}; do
        if curl -s http://localhost:4318/sessions > /dev/null 2>&1; then
            break
        fi
        sleep 0.5
    done
    
    if ! curl -s http://localhost:4318/sessions > /dev/null 2>&1; then
        echo "Failed to start usage tracking server"
        exit 1
    fi
fi

# Register this session
curl -s -X POST http://localhost:4318/session/start \
    -H "Content-Type: application/json" \
    -d "{\"session_id\": \"$SESSION_ID\", \"pid\": $$}" > /dev/null

# Function to cleanup on exit
cleanup() {
    # Notify server that this session is ending
    curl -s -X POST http://localhost:4318/session/end \
        -H "Content-Type: application/json" \
        -d "{\"session_id\": \"$SESSION_ID\"}" > /dev/null
}

# Set up signal handlers for graceful shutdown
trap cleanup EXIT INT TERM

# Run Claude with OTLP environment variables
export CLAUDE_CODE_ENABLE_TELEMETRY=1
export OTEL_METRICS_EXPORTER=otlp
export OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf
export OTEL_EXPORTER_OTLP_METRICS_ENDPOINT=http://localhost:4318/v1/metrics
# Pass session ID as resource attribute so metrics are tagged with it
export OTEL_RESOURCE_ATTRIBUTES="session.id=$SESSION_ID"

# Pass all arguments to claude
claude "$@"
CLAUDE_EXIT_CODE=$?

# Exit with the same code as claude
exit $CLAUDE_EXIT_CODE