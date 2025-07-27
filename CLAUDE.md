# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Overview

This is a Go-based tool for tracking Claude Code usage and costs by intercepting OpenTelemetry metrics. The system consists of an OTLP server that receives metrics from Claude Code sessions and stores them in SQLite.

## Common Commands

### Building
```bash
go build -o claude-usage-tracker .
```

### Testing
No test files are currently present in the repository. To add tests:
```bash
go test ./...
```

### Running
```bash
# Use the wrapper script (after setup)
claude [args]

# Query usage statistics
./query-usage.sh
```

## Architecture

The codebase follows a simple single-package Go architecture:

1. **server.go** - HTTP server that listens on port 4318 for OTLP metrics
   - Handles graceful shutdown with signal handling
   - Manages SQLite database connections
   - Routes metrics to storage

2. **parser.go** - OTLP protobuf parsing logic
   - Extracts cost_of_session and token metrics
   - Handles both model and llm.model attribute names
   - Processes gauge and sum metric types

3. **database.go** - SQLite storage layer
   - Aggregates metrics by date and model
   - Uses ON CONFLICT for atomic upserts
   - Schema: date, model, total_cost, input_tokens, output_tokens, session_count
   - **Important**: Handles cumulative cost metrics by tracking deltas between consecutive values to avoid double-counting

4. **Shell scripts**:
   - `setup.sh` - Builds the server and adds claude alias to shell config
   - `claude-wrapper.sh` - Starts server, sets OTEL env vars, runs claude, then cleanly shuts down
   - `query-usage.sh` - Simple SQLite queries to view usage data

## Key Design Decisions

- Single SQLite database at `~/claude-code-usage/usage.db` for simplicity
- Graceful shutdown ensures all metrics are saved before exit
- Daily aggregation reduces database size while maintaining useful granularity
- Wrapper script pattern allows transparent usage tracking without modifying claude itself