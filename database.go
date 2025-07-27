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
			log.Printf("Upserting metric %d/%d: Model=%s, Cost=%f",
				i+1, len(metrics), metric.Model, metric.Cost)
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
		"timestamp":     metric.Timestamp,
		"session_id":    metric.SessionID,
	})
	
	// Store in daily aggregation table
	query := `
		INSERT INTO usage (date, model, total_cost, session_count)
		VALUES (?, ?, ?, 1)
		ON CONFLICT(date, model) DO UPDATE SET
			total_cost = total_cost + excluded.total_cost,
			session_count = session_count + 1
	`
	
	if _, err := tx.Exec(query, date, metric.Model, costToStore); err != nil {
		log.Printf("Database exec error (usage): %v", err)
		return err
	}
	
	// Store session-specific metrics if session ID is present
	if metric.SessionID != "" {
		sessionQuery := `
			INSERT INTO session_metrics (session_id, timestamp, model, cost)
			VALUES (?, ?, ?, ?)
		`
		if _, err := tx.Exec(sessionQuery, metric.SessionID, time.Unix(0, metric.Timestamp), 
			metric.Model, costToStore); err != nil {
			log.Printf("Database exec error (session_metrics): %v", err)
			return err
		}
		
		// Update session information in memory
		if session, exists := s.sessionManager.GetSession(metric.SessionID); exists {
			session.Model = metric.Model
		}
	}
	
	return nil
}

func (s *Server) updateSessionTotals(sessionID string) error {
	query := `
		UPDATE sessions 
		SET total_cost = (
			SELECT COALESCE(SUM(cost), 0) 
			FROM session_metrics 
			WHERE session_id = ?
		),
		models_used = (
			SELECT GROUP_CONCAT(DISTINCT model) 
			FROM session_metrics 
			WHERE session_id = ?
		)
		WHERE session_id = ?
	`
	
	_, err := s.db.Exec(query, sessionID, sessionID, sessionID)
	if err != nil {
		s.logEvent("update_session_totals_error", map[string]interface{}{
			"session_id": sessionID,
			"error": err.Error(),
		})
	}
	return err
}