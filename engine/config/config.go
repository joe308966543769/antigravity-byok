package config

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
)

// ProviderConfig holds authentication and endpoint info for a single provider.
type ProviderConfig struct {
	APIKey  string `json:"api_key"`
	BaseURL string `json:"base_url,omitempty"`
}

// RouteTarget specifies which provider and model to route a request to.
type RouteTarget struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// Config is the root configuration structure persisted to disk.
type Config struct {
	Providers    map[string]ProviderConfig `json:"providers"`
	DefaultRoute RouteTarget               `json:"default_route"`
	Mappings     map[string]RouteTarget    `json:"mappings"`
	AdminToken   string                    `json:"admin_api_token"`
}

// Manager provides thread-safe access to the live configuration.
type Manager struct {
	mu       sync.RWMutex
	cfg      *Config
	filePath string
}

// NewManager creates a Manager, loading from filePath if it exists,
// otherwise initialising with sensible defaults.
func NewManager(filePath string) (*Manager, error) {
	m := &Manager{filePath: filePath}

	if _, err := os.Stat(filePath); err == nil {
		data, err := os.ReadFile(filePath)
		if err != nil {
			return nil, fmt.Errorf("read config: %w", err)
		}
		var cfg Config
		if err := json.Unmarshal(data, &cfg); err != nil {
			return nil, fmt.Errorf("parse config: %w", err)
		}
		m.cfg = &cfg
	} else {
		m.cfg = defaultConfig()
	}

	// Ensure maps are never nil.
	if m.cfg.Providers == nil {
		m.cfg.Providers = make(map[string]ProviderConfig)
	}
	if m.cfg.Mappings == nil {
		m.cfg.Mappings = make(map[string]RouteTarget)
	}

	return m, nil
}

// Get returns a snapshot of the current configuration.
func (m *Manager) Get() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return *m.cfg
}

// Update atomically replaces the live config and persists it to disk.
func (m *Manager) Update(cfg *Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = cfg
	return m.save()
}

// UpdateMappings hot-reloads only the model mapping table.
func (m *Manager) UpdateMappings(mappings map[string]RouteTarget) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.Mappings = mappings
	return m.save()
}

// UpdateProviders hot-reloads only the provider credentials.
func (m *Manager) UpdateProviders(providers map[string]ProviderConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.Providers = providers
	return m.save()
}

// Resolve looks up the mapping table for the given IDE model name and
// returns the target provider + model. Falls back to DefaultRoute.
func (m *Manager) Resolve(ideModel string) RouteTarget {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if t, ok := m.cfg.Mappings[ideModel]; ok {
		return t
	}
	return m.cfg.DefaultRoute
}

// ProviderCfg returns the credential config for a given provider name.
func (m *Manager) ProviderCfg(name string) (ProviderConfig, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.cfg.Providers[name]
	return p, ok
}

// save persists the current config to disk (caller must hold mu).
func (m *Manager) save() error {
	data, err := json.MarshalIndent(m.cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	return os.WriteFile(m.filePath, data, 0600)
}

func defaultConfig() *Config {
	return &Config{
		Providers: map[string]ProviderConfig{
			"vertex":       {APIKey: "YOUR_VERTEX_API_KEY"},
			"vertex-openai": {APIKey: "", BaseURL: "YOUR_GCP_PROJECT_ID"}, // APIKey = GCP access token (refreshed at runtime), BaseURL = project ID
			"claude":       {APIKey: "YOUR_CLAUDE_API_KEY", BaseURL: "https://gptproto.com"},
			"openai":       {APIKey: "YOUR_OPENAI_API_KEY", BaseURL: "https://gptproto.com"},
			"wavespeed":    {APIKey: "YOUR_WAVESPEED_API_KEY", BaseURL: "https://llm.wavespeed.ai"},
		},
		DefaultRoute: RouteTarget{Provider: "vertex", Model: "gemini-3.1-flash-lite"},
		Mappings: map[string]RouteTarget{
			"claude-opus-4-6-thinking":    {"vertex", "claude-opus-4-6-thinking"},
			"claude-sonnet-4-6":           {"wavespeed", "anthropic/claude-sonnet-4.6"},
			"gemini-3.1-flash-lite":       {"vertex", "gemini-3.1-flash-lite"},
			"gemini-3.1-pro-low":          {"vertex", "gemini-3.1-flash-lite"},
			"gemini-3.1-pro-high":         {"vertex", "gemini-3.1-pro-preview"},
			"gemini-3.1-pro-preview":      {"vertex", "gemini-3.1-pro-preview"},
			"gemini-pro-agent":            {"vertex", "gemini-3.1-pro-preview"},
			"tab_jump_flash_lite_preview": {"wavespeed", "deepseek/deepseek-v4-flash"},
			"tab_flash_lite_preview":      {"wavespeed", "deepseek/deepseek-v4-flash"},
			"gpt-oss-120b-medium":         {"wavespeed", "deepseek/deepseek-v4-pro"},
			// Vertex AI Model Garden — OpenAI-compatible endpoint
			"qwen3-coder-480b":            {"vertex-openai", "qwen/qwen3-coder-480b-a35b-instruct-maas"},
			"kimi-k2-thinking":            {"vertex-openai", "moonshotai/kimi-k2-thinking-maas"},
		},
		AdminToken: "",
	}
}
