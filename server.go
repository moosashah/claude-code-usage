package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type Server struct {
	db         *sql.DB
	httpServer *http.Server
	wg         sync.WaitGroup
	ctx        context.Context
	cancel     context.CancelFunc
	logFile    *os.File
	logMutex   sync.Mutex
	// Track last seen cost per model to handle cumulative metrics
	lastSeenCost map[string]float64
	costMutex    sync.Mutex
}

func NewServer(dbPath string) (*Server, error) {
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	// Create log file
	logPath := dbPath[:len(dbPath)-len("/usage.db")] + "/debug.json"
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, fmt.Errorf("failed to create log file: %w", err)
	}

	s := &Server{
		db:           db,
		ctx:          ctx,
		cancel:       cancel,
		logFile:      logFile,
		lastSeenCost: make(map[string]float64),
	}

	if err := s.initDB(); err != nil {
		return nil, fmt.Errorf("failed to initialize database: %w", err)
	}

	s.logEvent("server_started", map[string]interface{}{
		"db_path": dbPath,
		"log_path": logPath,
	})

	return s, nil
}

func (s *Server) initDB() error {
	query := `
	CREATE TABLE IF NOT EXISTS usage (
		date TEXT NOT NULL,
		model TEXT NOT NULL,
		total_cost REAL DEFAULT 0,
		input_tokens INTEGER DEFAULT 0,
		output_tokens INTEGER DEFAULT 0,
		session_count INTEGER DEFAULT 0,
		PRIMARY KEY (date, model)
	);
	`
	_, err := s.db.Exec(query)
	return err
}

func (s *Server) Start(port string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/metrics", s.handleMetrics)

	s.httpServer = &http.Server{
		Addr:    ":" + port,
		Handler: mux,
	}

	go func() {
		if debugEnabled() {
			log.Printf("Starting OTLP server on port %s", port)
		} else {
			log.Printf("Claude usage tracker started")
		}
		if err := s.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("HTTP server error: %v", err) // Always log errors
		}
	}()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	select {
	case <-sigChan:
		if debugEnabled() {
			log.Println("Received shutdown signal")
		}
		return s.Shutdown()
	case <-s.ctx.Done():
		return s.Shutdown()
	}
}

func (s *Server) Shutdown() error {
	if debugEnabled() {
		log.Println("Shutting down gracefully...")
	}
	s.logEvent("shutdown_initiated", nil)
	
	// Log final cost tracking state
	s.costMutex.Lock()
	s.logEvent("final_cost_state", map[string]interface{}{
		"last_seen_costs": s.lastSeenCost,
	})
	s.costMutex.Unlock()
	
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := s.httpServer.Shutdown(ctx); err != nil {
		log.Printf("HTTP server shutdown error: %v", err) // Always log errors
	}

	s.wg.Wait()

	if err := s.db.Close(); err != nil {
		return fmt.Errorf("failed to close database: %w", err)
	}

	s.logEvent("shutdown_complete", nil)
	s.logFile.Close()

	if debugEnabled() {
		log.Println("Shutdown complete")
	} else {
		log.Println("Claude usage tracker stopped")
	}
	return nil
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	s.wg.Add(1)
	defer s.wg.Done()

	// Log incoming request
	body, err := io.ReadAll(r.Body)
	if err != nil {
		s.logEvent("request_read_error", map[string]interface{}{
			"error": err.Error(),
		})
		http.Error(w, "Failed to read body", http.StatusBadRequest)
		return
	}

	s.logEvent("request_received", map[string]interface{}{
		"content_length": len(body),
		"content_type":   r.Header.Get("Content-Type"),
		"headers":        r.Header,
	})

	metrics, err := parseOTLPMetricsFromBytes(body)
	if err != nil {
		if debugEnabled() {
			log.Printf("Failed to parse metrics: %v", err)
		}
		s.logEvent("parse_error", map[string]interface{}{
			"error":        err.Error(),
			"body_length":  len(body),
			"body_preview": string(body[:min(100, len(body))]),
		})
		http.Error(w, "Failed to parse metrics", http.StatusBadRequest)
		return
	}

	s.logEvent("metrics_parsed", map[string]interface{}{
		"metric_count": len(metrics),
		"metrics":      metrics,
	})

	if len(metrics) > 0 {
		if err := s.storeMetrics(metrics); err != nil {
			log.Printf("Failed to store metrics: %v", err) // Always log errors
			s.logEvent("store_error", map[string]interface{}{
				"error":   err.Error(),
				"metrics": metrics,
			})
			http.Error(w, "Failed to store metrics", http.StatusInternalServerError)
			return
		}
		if debugEnabled() {
			log.Printf("Stored %d metrics", len(metrics))
		}
		s.logEvent("metrics_stored", map[string]interface{}{
			"count": len(metrics),
		})
	}

	w.WriteHeader(http.StatusOK)
}

func (s *Server) logEvent(event string, data map[string]interface{}) {
	s.logMutex.Lock()
	defer s.logMutex.Unlock()

	logEntry := map[string]interface{}{
		"timestamp": time.Now().Format(time.RFC3339),
		"event":     event,
		"data":      data,
	}

	jsonData, err := json.Marshal(logEntry)
	if err != nil {
		if debugEnabled() {
			log.Printf("Failed to marshal log entry: %v", err)
		}
		return
	}

	s.logFile.Write(jsonData)
	s.logFile.WriteString("\n")
	s.logFile.Sync()
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func main() {
	dbPath := os.Getenv("CLAUDE_USAGE_DB")
	if dbPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			log.Fatal("Failed to get home directory:", err)
		}
		dbPath = home + "/claude-code-usage/usage.db"
	}

	dbDir := dbPath[:len(dbPath)-len("/usage.db")]
	if err := os.MkdirAll(dbDir, 0755); err != nil {
		log.Fatal("Failed to create directory:", err)
	}

	server, err := NewServer(dbPath)
	if err != nil {
		log.Fatal("Failed to create server:", err)
	}

	if err := server.Start("4318"); err != nil {
		log.Fatal("Server error:", err)
	}
}