# Claude Code Usage Tracker

A lightweight Go-based tool to track Claude Code usage and costs by intercepting OpenTelemetry metrics.

## Setup

1. Run the setup script:
   ```bash
   ./setup.sh
   ```

2. Restart your terminal or source your shell config:
   ```bash
   source ~/.zshrc  # or ~/.bashrc
   ```

3. Use `claude` as normal - usage will be automatically tracked

## How it works

- The wrapper script starts a Go server on port 4318 to receive OTLP metrics
- When you run `claude`, it sets the OTEL environment variables to point to the local server
- Metrics are parsed and stored in SQLite at `~/claude-code-usage/usage.db`
- When claude exits, the server shuts down gracefully after saving all data

## Database Schema

The SQLite database stores daily aggregated usage:
- `date`: YYYY-MM-DD format
- `model`: The Claude model used
- `total_cost`: Cumulative cost in USD for that model on that day
- `input_tokens`: Total input tokens
- `output_tokens`: Total output tokens
- `session_count`: Number of sessions

## Manual Build

If you need to rebuild the server:
```bash
go build -o claude-usage-tracker .
```