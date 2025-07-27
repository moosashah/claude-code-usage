package main

import (
	"database/sql"
	"fmt"
	"log"
	"time"
)

func (s *Server) storeMetrics(metrics []UsageMetrics) error {
	if debugEnabled() {
		log.Printf("Storing %d metrics to database", len(metrics))
	}
	s.logEvent("db_store_start", map[string]interface{}{
		"metric_count": len(metrics),
	})

	tx, err := s.db.Begin()
	if err != nil {
		s.logEvent("db_transaction_error", map[string]interface{}{
			"error": err.Error(),
		})
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	for i, metric := range metrics {
		if debugEnabled() {
			log.Printf("Upserting metric %d/%d: Model=%s, Cost=%f, InputTokens=%d, OutputTokens=%d",
				i+1, len(metrics), metric.Model, metric.Cost, metric.InputTokens, metric.OutputTokens)
		}
		if err := s.upsertMetric(tx, metric); err != nil {
			s.logEvent("db_upsert_error", map[string]interface{}{
				"error":  err.Error(),
				"metric": metric,
			})
			return fmt.Errorf("failed to upsert metric: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		s.logEvent("db_commit_error", map[string]interface{}{
			"error": err.Error(),
		})
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	s.logEvent("db_store_complete", map[string]interface{}{
		"metric_count": len(metrics),
	})
	if debugEnabled() {
		log.Printf("Successfully stored %d metrics", len(metrics))
	}
	return nil
}

func (s *Server) upsertMetric(tx *sql.Tx, metric UsageMetrics) error {
	date := time.Unix(0, metric.Timestamp).Format("2006-01-02")
	
	// Handle cumulative cost metrics by tracking deltas
	costToStore := metric.Cost
	if metric.Cost > 0 {
		s.costMutex.Lock()
		lastCost, exists := s.lastSeenCost[metric.Model]
		if exists && metric.Cost > lastCost {
			// This is a cumulative metric - only store the delta
			costToStore = metric.Cost - lastCost
			if debugEnabled() {
				log.Printf("Cumulative cost detected for %s: current=%f, last=%f, delta=%f", 
					metric.Model, metric.Cost, lastCost, costToStore)
			}
		}
		s.lastSeenCost[metric.Model] = metric.Cost
		s.costMutex.Unlock()
	}
	
	s.logEvent("db_upsert_attempt", map[string]interface{}{
		"date":          date,
		"model":         metric.Model,
		"cost":          metric.Cost,
		"cost_to_store": costToStore,
		"input_tokens":  metric.InputTokens,
		"output_tokens": metric.OutputTokens,
		"timestamp":     metric.Timestamp,
	})
	
	// Now we can safely add the delta cost to the database
	query := `
		INSERT INTO usage (date, model, total_cost, input_tokens, output_tokens, session_count)
		VALUES (?, ?, ?, ?, ?, 1)
		ON CONFLICT(date, model) DO UPDATE SET
			total_cost = total_cost + excluded.total_cost,
			input_tokens = input_tokens + excluded.input_tokens,
			output_tokens = output_tokens + excluded.output_tokens,
			session_count = session_count + 1
	`
	
	_, err := tx.Exec(query, date, metric.Model, costToStore, metric.InputTokens, metric.OutputTokens)
	if err != nil {
		log.Printf("Database exec error: %v", err) // Always log errors
	}
	return err
}