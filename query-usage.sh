#!/bin/bash

# Simple script to query the usage database

DB_PATH="$HOME/claude-code-usage/usage.db"

if [ ! -f "$DB_PATH" ]; then
    echo "Database not found at $DB_PATH"
    echo "Have you run claude with the usage tracker yet?"
    exit 1
fi

echo "Claude Usage Summary:"
echo "===================="
sqlite3 "$DB_PATH" -header -column "
SELECT 
    date,
    model,
    printf('$%.2f', total_cost) as cost,
    session_count
FROM usage
ORDER BY date DESC, model;
"

echo ""
echo "Total cost by model:"
echo "===================="
sqlite3 "$DB_PATH" -header -column "
SELECT 
    model,
    printf('$%.2f', SUM(total_cost)) as total_cost,
    SUM(session_count) as sessions
FROM usage
GROUP BY model
ORDER BY SUM(total_cost) DESC;
"

echo ""
echo "Recent sessions:"
echo "================"
sqlite3 "$DB_PATH" -header -column "
SELECT 
    substr(session_id, 1, 8) as session,
    datetime(start_time) as started,
    CASE 
        WHEN end_time IS NULL THEN 'Active'
        ELSE datetime(end_time)
    END as ended,
    printf('$%.2f', total_cost) as cost,
    models_used as models
FROM sessions
ORDER BY start_time DESC
LIMIT 10;
"