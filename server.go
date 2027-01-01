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
	// Session management
	sessionManager *SessionManager
	// Auto-shutdown management
	shutdownTimer  *time.Timer
	shutdownMutex  sync.Mutex
	shutdownDelay  time.Duration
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
		db:             db,
		ctx:            ctx,
		cancel:         cancel,
		logFile:        logFile,
		lastSeenCost:   make(map[string]float64),
		sessionManager: NewSessionManager(),
		shutdownDelay:  30 * time.Second, // Wait 30 seconds after last session ends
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
	// Create usage table
	query := `
	CREATE TABLE IF NOT EXISTS usage (
		date TEXT NOT NULL,
		model TEXT NOT NULL,
		total_cost REAL DEFAULT 0,
		session_count INTEGER DEFAULT 0,
		PRIMARY KEY (date, model)
	);
	`
	if _, err := s.db.Exec(query); err != nil {
		return err
	}
	
	// Create sessions table
	query = `
	CREATE TABLE IF NOT EXISTS sessions (
		session_id TEXT PRIMARY KEY,
		start_time TIMESTAMP NOT NULL,
		end_time TIMESTAMP,
		pid INTEGER,
		total_cost REAL DEFAULT 0,
		models_used TEXT
	);
	`
	if _, err := s.db.Exec(query); err != nil {
		return err
	}
	
	// Create session_metrics table for detailed tracking
	query = `
	CREATE TABLE IF NOT EXISTS session_metrics (
		session_id TEXT NOT NULL,
		timestamp TIMESTAMP NOT NULL,
		model TEXT NOT NULL,
		cost REAL DEFAULT 0,
		FOREIGN KEY (session_id) REFERENCES sessions(session_id)
	);
	`
	_, err := s.db.Exec(query)
	return err
}

func (s *Server) Start(port string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/metrics", s.handleMetrics)
	mux.HandleFunc("/session/start", s.handleSessionStart)
	mux.HandleFunc("/session/end", s.handleSessionEnd)
	mux.HandleFunc("/sessions", s.handleListSessions)

	s.httpServer = &http.Server{
		Addr:    "127.0.0.1:" + port,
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

func (s *Server) handleSessionStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		SessionID string `json:"session_id"`
		PID       int    `json:"pid"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.SessionID == "" {
		http.Error(w, "session_id is required", http.StatusBadRequest)
		return
	}

	// Register in memory
	s.sessionManager.RegisterSession(req.SessionID, req.PID)
	
	// Cancel any pending shutdown
	s.cancelShutdownTimer()
	
	// Store in database
	query := `INSERT INTO sessions (session_id, start_time, pid) VALUES (?, ?, ?)`
	if _, err := s.db.Exec(query, req.SessionID, time.Now(), req.PID); err != nil {
		s.logEvent("session_start_db_error", map[string]interface{}{
			"session_id": req.SessionID,
			"error":      err.Error(),
		})
	}
	
	s.logEvent("session_started", map[string]interface{}{
		"session_id": req.SessionID,
		"pid":        req.PID,
	})

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (s *Server) handleSessionEnd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		SessionID string `json:"session_id"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.SessionID == "" {
		http.Error(w, "session_id is required", http.StatusBadRequest)
		return
	}

	if err := s.sessionManager.EndSession(req.SessionID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	
	// Update database
	query := `UPDATE sessions SET end_time = ? WHERE session_id = ?`
	if _, err := s.db.Exec(query, time.Now(), req.SessionID); err != nil {
		s.logEvent("session_end_db_error", map[string]interface{}{
			"session_id": req.SessionID,
			"error":      err.Error(),
		})
	}
	
	// Calculate and update session totals
	s.updateSessionTotals(req.SessionID)

	s.logEvent("session_ended", map[string]interface{}{
		"session_id": req.SessionID,
	})
	
	// Check if we should shutdown
	s.checkAutoShutdown()

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	sessions := s.sessionManager.GetAllSessions()
	
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"active_sessions": s.sessionManager.GetActiveSessions(),
		"total_sessions":  len(sessions),
	})
}

func (s *Server) cancelShutdownTimer() {
	s.shutdownMutex.Lock()
	defer s.shutdownMutex.Unlock()
	
	if s.shutdownTimer != nil {
		s.shutdownTimer.Stop()
		s.shutdownTimer = nil
		s.logEvent("shutdown_timer_cancelled", nil)
	}
}

func (s *Server) checkAutoShutdown() {
	s.shutdownMutex.Lock()
	defer s.shutdownMutex.Unlock()
	
	if !s.sessionManager.HasActiveSessions() {
		s.logEvent("no_active_sessions", map[string]interface{}{
			"shutdown_delay": s.shutdownDelay.String(),
		})
		
		// Start shutdown timer
		s.shutdownTimer = time.AfterFunc(s.shutdownDelay, func() {
			s.logEvent("auto_shutdown_triggered", nil)
			if !s.sessionManager.HasActiveSessions() {
				s.cancel() // This will trigger shutdown in Start()
			}
		})
	}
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