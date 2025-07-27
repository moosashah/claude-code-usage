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

The codebase follows a single-package Go architecture with session tracking:

1. **server.go** - HTTP server that listens on port 4318 for OTLP metrics
   - Runs as a persistent daemon (single instance shared by all Claude sessions)
   - Handles session registration and lifecycle via HTTP endpoints
   - Manages SQLite database connections
   - Routes metrics to storage

2. **session_manager.go** - In-memory session tracking
   - Tracks active Claude Code sessions with unique IDs
   - Stores session start/end times and process IDs
   - No timeout-based detection - sessions explicitly start/end

3. **parser.go** - OTLP protobuf parsing logic
   - Extracts cost_of_session metrics
   - Extracts session IDs from OTEL_RESOURCE_ATTRIBUTES
   - Handles both model and llm.model attribute names
   - Processes gauge and sum metric types

4. **database.go** - SQLite storage layer
   - Three tables:
     - `usage`: Daily aggregated metrics by model
     - `sessions`: Individual session tracking with totals
     - `session_metrics`: Detailed per-session metric history
   - Handles cumulative cost metrics by tracking deltas
   - Updates session totals on session end

5. **Shell scripts**:
   - `setup.sh` - Builds the server and adds claude alias to shell config
   - `claude-wrapper.sh` - Generates session ID, registers with server, runs claude, notifies on exit
   - `query-usage.sh` - SQLite queries to view usage data and session history
   - `tracker-manage.sh` - Management script to check server status, stop, restart, view logs

## Key Design Decisions

- Single SQLite database at `~/claude-code-usage/usage.db` for simplicity
- Graceful shutdown ensures all metrics are saved before exit
- Daily aggregation reduces database size while maintaining useful granularity
- Wrapper script pattern allows transparent usage tracking without modifying claude itself