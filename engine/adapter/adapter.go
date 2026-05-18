package adapter

import (
	"net/http"
)

// UsageStats holds normalised token usage extracted from a provider response.
type UsageStats struct {
	PromptTokens    int
	CandidateTokens int
	Provider        string
	TargetModel     string
}

// ProviderAdapter defines the contract every backend provider must implement.
// The core proxy engine only interacts with this interface, satisfying the
// Open/Closed Principle: new providers can be added without modifying the
// routing engine.
type ProviderAdapter interface {
	// Name returns the canonical provider identifier (e.g. "vertex", "claude", "openai").
	Name() string

	// TransformRequest converts a v1internal request body into the provider's
	// native HTTP request. The caller supplies the target model name and whether
	// the IDE expects a streaming (SSE) response.
	TransformRequest(v1Body map[string]interface{}, targetModel string, isStreaming bool) (*http.Request, error)

	// TransformStreamResponse reads the upstream SSE stream, converts each
	// chunk back into v1internal SSE format, and writes it to the client.
	// It returns aggregated usage statistics collected from the stream.
	TransformStreamResponse(upstreamResp *http.Response, w http.ResponseWriter) (*UsageStats, error)

	// TransformResponse handles a non-streaming upstream response, wrapping
	// it back into the v1internal JSON envelope.
	TransformResponse(upstreamResp *http.Response) ([]byte, *UsageStats, error)
}

// Registry maps provider names to their adapter implementations.
type Registry struct {
	adapters map[string]ProviderAdapter
}

// NewRegistry creates an empty adapter registry.
func NewRegistry() *Registry {
	return &Registry{adapters: make(map[string]ProviderAdapter)}
}

// Register adds a provider adapter to the registry.
func (r *Registry) Register(a ProviderAdapter) {
	r.adapters[a.Name()] = a
}

// Get retrieves an adapter by provider name.
func (r *Registry) Get(name string) (ProviderAdapter, bool) {
	a, ok := r.adapters[name]
	return a, ok
}
