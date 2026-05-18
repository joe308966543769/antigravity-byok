package admin

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"antigravity-proxy-engine/config"
	"antigravity-proxy-engine/storage"
	"antigravity-proxy-engine/tracer"
)

// Server provides the Admin API HTTP handlers.
type Server struct {
	cfg       *config.Manager
	db        *storage.DB
	token     string
	startTime time.Time
	mode      string
	proxyPort int
	tracer    *tracer.Tracer
}

// NewServer creates a new Admin API server.
func NewServer(cfg *config.Manager, db *storage.DB, token, mode string, proxyPort int, tr *tracer.Tracer) *Server {
	return &Server{
		cfg:       cfg,
		db:        db,
		token:     token,
		startTime: time.Now(),
		mode:      mode,
		proxyPort: proxyPort,
		tracer:    tr,
	}
}

// Handler returns the HTTP handler with all admin routes registered.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", s.authMiddleware(s.handleStatus))
	mux.HandleFunc("/api/config", s.authMiddleware(s.handleConfig))
	mux.HandleFunc("/api/mappings", s.authMiddleware(s.handleMappings))
	mux.HandleFunc("/api/providers", s.authMiddleware(s.handleProviders))
	mux.HandleFunc("/api/usage", s.authMiddleware(s.handleUsage))
	mux.HandleFunc("/api/usage/summary", s.authMiddleware(s.handleUsageSummary))
	mux.HandleFunc("/api/usage/daily", s.authMiddleware(s.handleDailyUsage))
	mux.HandleFunc("/api/restart", s.authMiddleware(s.handleRestart))
	mux.HandleFunc("/api/trace", s.authMiddleware(s.handleTrace))
	return corsMiddleware(mux)
}

// authMiddleware validates the Bearer token.
func (s *Server) authMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		log.Printf("[admin] %s %s", r.Method, r.URL.Path)
		if s.token != "" {
			auth := r.Header.Get("Authorization")
			expected := "Bearer " + s.token
			if !strings.EqualFold(auth, expected) {
				log.Printf("[admin] unauthorized: got %q, want Bearer %s...", auth, s.token[:min(len(s.token), 4)])
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
		}
		next(w, r)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("[admin-access] %s %s", r.Method, r.URL.Path)
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, PUT, POST, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		if r.Method == "OPTIONS" {
			w.WriteHeader(204)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
