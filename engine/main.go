package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"antigravity-proxy-engine/adapter"
	"antigravity-proxy-engine/admin"
	"antigravity-proxy-engine/config"
	"antigravity-proxy-engine/proxy"
	"antigravity-proxy-engine/storage"
	"antigravity-proxy-engine/tracer"
)

func main() {
	proxyPort := flag.Int("proxy-port", 8081, "Port for the proxy server")
	adminPort := flag.Int("admin-port", 8082, "Port for the admin API")
	configPath := flag.String("config-path", "", "Path to config.json")
	dbPath := flag.String("db-path", "", "Path to SQLite database")
	mode := flag.String("mode", "proxy", "Mode: proxy, debug, direct")
	saKeyPath := flag.String("sa-key", "", "Path to GCP service account JSON (for vertex-openai)")
	flag.Parse()

	adminToken := os.Getenv("ANTIGRAVITY_ADMIN_TOKEN")

	// Resolve paths.
	if *configPath == "" {
		*configPath = "config.json"
	}
	if *dbPath == "" {
		*dbPath = "usage.db"
	}

	// Ensure parent directories exist.
	os.MkdirAll(filepath.Dir(*configPath), 0755)
	os.MkdirAll(filepath.Dir(*dbPath), 0755)

	log.Println("==================================================")
	log.Printf("🚀 Antigravity Proxy Engine starting...")
	log.Printf("   Mode: %s", *mode)
	log.Printf("   Proxy port: %d", *proxyPort)
	log.Printf("   Admin port: %d", *adminPort)
	log.Printf("   Config: %s", *configPath)
	log.Printf("   DB: %s", *dbPath)
	if *saKeyPath != "" {
		log.Printf("   SA key: %s", *saKeyPath)
	}
	log.Println("==================================================")

	// Load config.
	cfgMgr, err := config.NewManager(*configPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// Open database.
	db, err := storage.NewDB(*dbPath)
	if err != nil {
		log.Fatalf("Failed to open database: %v", err)
	}
	defer db.Close()

	// Build adapter registry.
	registry, vertexOAI := buildRegistry(cfgMgr)

	// Start background GCP token refresher for vertex-openai adapter.
	if vertexOAI != nil {
		// Resolve SA key path: flag > env > default location next to config.
		saPath := *saKeyPath
		if saPath == "" {
			saPath = os.Getenv("GOOGLE_APPLICATION_CREDENTIALS")
		}
		if saPath == "" {
			// Default: vertex-sa.json next to config.json.
			saPath = filepath.Join(filepath.Dir(*configPath), "vertex-sa.json")
		}

		saJSON, err := os.ReadFile(saPath)
		if err != nil {
			log.Printf("⚠️  vertex-openai: cannot read SA key %q: %v — token refresh disabled", saPath, err)
		} else {
			refresher, err := adapter.NewGCPTokenRefresher(saJSON, vertexOAI)
			if err != nil {
				log.Printf("⚠️  vertex-openai: invalid SA key: %v — token refresh disabled", err)
			} else {
				// Fetch the first token synchronously — adapter must be ready
				// before the proxy server starts accepting requests.
				log.Printf("   ⏳ Fetching initial GCP access token...")
				if err := refresher.RefreshNow(); err != nil {
					log.Printf("⚠️  vertex-openai: initial token fetch failed: %v — requests will fail until token is available", err)
				} else {
					log.Printf("   ✓ GCP token ready")
				}
				// Continue refreshing every 45 min in the background.
				go refresher.StartLoop()
			}
		}
	}

	// Shared transport for connection pooling.
	sharedTransport := proxy.NewChromeTransport()

	// Create tracer (writes to engine dir, disabled by default).
	tracePath := filepath.Join(filepath.Dir(*configPath), "proxy-trace.log")
	tr, err := tracer.New(tracePath)
	if err != nil {
		log.Fatalf("Failed to create tracer: %v", err)
	}
	log.Printf("   ✓ Tracer ready (log: %s, enabled=false)", tracePath)

	// Create proxy handler.
	proxyHandler := proxy.NewHandler(cfgMgr, registry, db, sharedTransport, *mode == "debug", *mode, tr)

	// Create admin API.
	adminSrv := admin.NewServer(cfgMgr, db, adminToken, *mode, *proxyPort, tr)

	// Start servers.
	proxySrv := &http.Server{
		Addr:    fmt.Sprintf(":%d", *proxyPort),
		Handler: proxyHandler,
	}
	adminHTTP := &http.Server{
		Addr:    fmt.Sprintf(":%d", *adminPort),
		Handler: adminSrv.Handler(),
	}

	go func() {
		log.Printf("✅ Proxy server listening on :%d", *proxyPort)
		if err := proxySrv.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatalf("Proxy server error: %v", err)
		}
	}()

	go func() {
		log.Printf("✅ Admin API listening on :%d", *adminPort)
		if err := adminHTTP.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatalf("Admin API error: %v", err)
		}
	}()

	// Watchdog: exit if parent process dies (stdin pipe closes).
	go func() {
		buf := make([]byte, 1)
		_, err := os.Stdin.Read(buf)
		if err != nil {
			log.Printf("⏳ Parent process disconnected (stdin error: %v), exiting...", err)
			os.Exit(0)
		}
	}()

	// Graceful shutdown.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGTERM, syscall.SIGINT)
	<-quit

	log.Println("⏳ Shutting down gracefully...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	proxySrv.Shutdown(ctx)
	adminHTTP.Shutdown(ctx)
	log.Println("✅ Engine stopped.")
}

// buildRegistry creates adapter instances from the current configuration.
func buildRegistry(cfgMgr *config.Manager) (*adapter.Registry, *adapter.VertexOpenAIAdapter) {
	reg := adapter.NewRegistry()
	cfg := cfgMgr.Get()

	var vertexOAI *adapter.VertexOpenAIAdapter

	// Vertex AI adapter (Gemini native API).
	if vCfg, ok := cfg.Providers["vertex"]; ok {
		reg.Register(adapter.NewVertexAdapter(vCfg.APIKey, vCfg.BaseURL))
		log.Printf("   ✓ Registered adapter: vertex")
	}

	// Vertex AI OpenAI-compatible adapter (Model Garden third-party models).
	if voCfg, ok := cfg.Providers["vertex-openai"]; ok {
		projectID := voCfg.BaseURL // reuse base_url field to store project ID
		vertexOAI = adapter.NewVertexOpenAIAdapter(voCfg.APIKey, projectID)
		reg.Register(vertexOAI)
		log.Printf("   ✓ Registered adapter: vertex-openai (project=%s)", projectID)
	}

	// Claude adapter (GPTProto).
	if cCfg, ok := cfg.Providers["claude"]; ok {
		reg.Register(adapter.NewClaudeAdapter(cCfg.APIKey, cCfg.BaseURL))
		log.Printf("   ✓ Registered adapter: claude (base=%s)", cCfg.BaseURL)
	}

	// OpenAI adapter (GPTProto).
	if oCfg, ok := cfg.Providers["openai"]; ok {
		reg.Register(adapter.NewOpenAIAdapter(oCfg.APIKey, oCfg.BaseURL))
		log.Printf("   ✓ Registered adapter: openai (base=%s)", oCfg.BaseURL)
	}

	// Wavespeed adapter.
	if _, ok := cfg.Providers["wavespeed"]; ok {
		reg.Register(adapter.NewWavespeedAdapter(cfgMgr))
		log.Printf("   ✓ Registered adapter: wavespeed (dynamic key)")
	}

	return reg, vertexOAI
}


