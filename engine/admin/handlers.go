package admin

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"antigravity-proxy-engine/config"
)

// handleStatus returns engine runtime status.
func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "method not allowed", 405)
		return
	}
	uptime := time.Since(s.startTime)
	prompt, candidate, _ := s.db.TodaySummary()
	writeJSON(w, map[string]interface{}{
		"status":           "running",
		"mode":             s.mode,
		"proxy_port":       s.proxyPort,
		"uptime_seconds":   int(uptime.Seconds()),
		"uptime_human":     fmt.Sprintf("%dh%dm", int(uptime.Hours()), int(uptime.Minutes())%60),
		"today_prompt":     prompt,
		"today_candidate":  candidate,
	})
}

// handleConfig returns or updates the full configuration.
func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		cfg := s.cfg.Get()
		writeJSON(w, cfg)
	case "PUT":
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read body failed", 400)
			return
		}
		var incoming config.Config
		if err := json.Unmarshal(body, &incoming); err != nil {
			http.Error(w, "invalid json", 400)
			return
		}
		if err := s.cfg.Update(&incoming); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, map[string]string{"status": "updated"})
	default:
		http.Error(w, "method not allowed", 405)
	}
}

// handleMappings manages model mapping table.
func (s *Server) handleMappings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		cfg := s.cfg.Get()
		writeJSON(w, cfg.Mappings)
	case "PUT":
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read body failed", 400)
			return
		}
		var mappings map[string]config.RouteTarget
		if err := json.Unmarshal(body, &mappings); err != nil {
			http.Error(w, "invalid json", 400)
			return
		}
		if err := s.cfg.UpdateMappings(mappings); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, map[string]string{"status": "mappings_updated"})
	default:
		http.Error(w, "method not allowed", 405)
	}
}

// handleProviders manages provider credentials.
func (s *Server) handleProviders(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		cfg := s.cfg.Get()
		writeJSON(w, cfg.Providers)
	case "PUT":
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read body failed", 400)
			return
		}
		var providers map[string]config.ProviderConfig
		if err := json.Unmarshal(body, &providers); err != nil {
			http.Error(w, "invalid json", 400)
			return
		}
		if err := s.cfg.UpdateProviders(providers); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, map[string]string{"status": "providers_updated"})
	default:
		http.Error(w, "method not allowed", 405)
	}
}

// handleUsage returns aggregated token usage by provider/model.
func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "method not allowed", 405)
		return
	}
	rangeType := r.URL.Query().Get("range")
	if rangeType == "" {
		rangeType = "day"
	}
	usage, err := s.db.QueryUsage(rangeType)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, usage)
}

// handleUsageSummary returns today's total usage.
func (s *Server) handleUsageSummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "method not allowed", 405)
		return
	}
	prompt, candidate, err := s.db.TodaySummary()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, map[string]interface{}{
		"today_prompt_tokens":    prompt,
		"today_candidate_tokens": candidate,
		"today_total_tokens":     prompt + candidate,
	})
}

// handleDailyUsage returns per-day usage for the last 30 days.
func (s *Server) handleDailyUsage(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "method not allowed", 405)
		return
	}
	daily, err := s.db.QueryDailyUsage(30)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, daily)
}

// handleRestart triggers an engine restart.
func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "method not allowed", 405)
		return
	}
	log.Println("[admin] restart requested")
	writeJSON(w, map[string]string{"status": "restarting"})

	// Give time to write response.
	go func() {
		time.Sleep(1 * time.Second)
		os.Exit(0)
	}()
}

// handleTrace toggles request/response tracing on or off.
func (s *Server) handleTrace(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		writeJSON(w, map[string]interface{}{
			"enabled": s.tracer.Enabled(),
		})
	case "POST":
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", 400)
			return
		}
		s.tracer.SetEnabled(req.Enabled)
		log.Printf("[admin] tracing %s", map[bool]string{true: "enabled", false: "disabled"}[req.Enabled])
		writeJSON(w, map[string]interface{}{
			"enabled": req.Enabled,
			"status":  "updated",
		})
	default:
		http.Error(w, "method not allowed", 405)
	}
}
