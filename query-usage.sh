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
    input_tokens,
    output_tokens,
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