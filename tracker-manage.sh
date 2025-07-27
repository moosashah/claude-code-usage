#!/bin/bash

# Management script for the Claude usage tracker server

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

case "$1" in
    status)
        if curl -s http://localhost:4318/sessions > /dev/null 2>&1; then
            echo "Tracker server is running"
            SESSIONS=$(curl -s http://localhost:4318/sessions)
            echo "Session info: $SESSIONS"
        else
            echo "Tracker server is not running"
        fi
        ;;
        
    stop)
        echo "Stopping tracker server..."
        # Find and kill the tracker process
        pkill -f "claude-usage-tracker"
        echo "Server stopped"
        ;;
        
    restart)
        $0 stop
        sleep 2
        # Next claude command will start it
        echo "Server stopped. Will restart on next claude command."
        ;;
        
    logs)
        if [ -f "$SCRIPT_DIR/tracker.log" ]; then
            tail -f "$SCRIPT_DIR/tracker.log"
        else
            echo "No log file found"
        fi
        ;;
        
    *)
        echo "Usage: $0 {status|stop|restart|logs}"
        exit 1
        ;;
esac