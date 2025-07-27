#!/bin/bash

# Get the directory where this script is located
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# Build the Go server if not already built
if [ ! -f "$SCRIPT_DIR/claude-usage-tracker" ]; then
    echo "Building usage tracker..."
    cd "$SCRIPT_DIR" && go build -o claude-usage-tracker .
    if [ $? -ne 0 ]; then
        echo "Failed to build usage tracker"
        exit 1
    fi
fi

# Start the usage tracking server in the background
"$SCRIPT_DIR/claude-usage-tracker" &
SERVER_PID=$!

# Wait a moment for the server to start
sleep 1

# Check if server is running
if ! kill -0 $SERVER_PID 2>/dev/null; then
    echo "Failed to start usage tracking server"
    exit 1
fi

# Function to cleanup on exit
cleanup() {
    # Send SIGTERM to the server for graceful shutdown
    kill -TERM $SERVER_PID 2>/dev/null
    # Wait for the server to finish
    wait $SERVER_PID
}

# Set up signal handlers for graceful shutdown
trap cleanup EXIT INT TERM

# Run Claude with OTLP environment variables
export CLAUDE_CODE_ENABLE_TELEMETRY=1
export OTEL_METRICS_EXPORTER=otlp
export OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf
export OTEL_EXPORTER_OTLP_METRICS_ENDPOINT=http://localhost:4318/v1/metrics

# Pass all arguments to claude
claude "$@"
CLAUDE_EXIT_CODE=$?

# Exit with the same code as claude
exit $CLAUDE_EXIT_CODE