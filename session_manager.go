package main

import (
	"fmt"
	"sync"
	"time"
)

type SessionInfo struct {
	ID        string
	StartTime time.Time
	EndTime   *time.Time
	PID       int
	Active    bool
	Model     string
}

type SessionManager struct {
	sessions map[string]*SessionInfo
	mu       sync.RWMutex
}

func NewSessionManager() *SessionManager {
	return &SessionManager{
		sessions: make(map[string]*SessionInfo),
	}
}

func (sm *SessionManager) RegisterSession(sessionID string, pid int) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	
	sm.sessions[sessionID] = &SessionInfo{
		ID:        sessionID,
		StartTime: time.Now(),
		PID:       pid,
		Active:    true,
	}
}

func (sm *SessionManager) SessionExists(sessionID string) bool {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	
	_, exists := sm.sessions[sessionID]
	return exists
}

func (sm *SessionManager) GetSession(sessionID string) (*SessionInfo, bool) {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	
	session, exists := sm.sessions[sessionID]
	if exists {
		// Return a copy to avoid race conditions
		sessionCopy := *session
		return &sessionCopy, true
	}
	return nil, false
}

func (sm *SessionManager) EndSession(sessionID string) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	
	session, exists := sm.sessions[sessionID]
	if !exists {
		return fmt.Errorf("session %s not found", sessionID)
	}
	
	if !session.Active {
		return fmt.Errorf("session %s already ended", sessionID)
	}
	
	now := time.Now()
	session.Active = false
	session.EndTime = &now
	return nil
}

func (sm *SessionManager) GetActiveSessions() []SessionInfo {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	
	var active []SessionInfo
	for _, session := range sm.sessions {
		if session.Active {
			active = append(active, *session)
		}
	}
	
	return active
}

func (sm *SessionManager) GetAllSessions() []SessionInfo {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	
	var all []SessionInfo
	for _, session := range sm.sessions {
		all = append(all, *session)
	}
	
	return all
}

func (sm *SessionManager) HasActiveSessions() bool {
	return len(sm.GetActiveSessions()) > 0
}

func (sm *SessionManager) GetSessionCount() int {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return len(sm.sessions)
}