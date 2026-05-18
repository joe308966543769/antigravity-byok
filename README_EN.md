# Antigravity Vertex Proxy Plugin 🔌 (Exclusive Proxy Plugin for Antigravity IDE)

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go Version](https://img.shields.io/badge/Go-1.21%2B-blue.svg)](https://golang.org)
[![TypeScript](https://img.shields.io/badge/TypeScript-5.x-blue.svg)](https://www.typescriptlang.org)
[![Platform](https://img.shields.io/badge/Platform-macOS%20%7C%20Windows%20%7C%20Linux-lightgrey.svg)](#)

This is an **industrial-grade local AI proxy plugin system** tailored specifically for the **Antigravity IDE** (an intelligent AI-assisted development environment built on top of the VSCode architecture). Adopting a **Client-Server architecture** (Node.js/TypeScript extension frontend + high-performance Go proxy engine), this system intercepts, parses, and dynamically routes the IDE's low-level proprietary requests to support **Bring Your Own Key (BYOK)**.

---

## 📢 Pain Points & Project Vision

**Why do we need this project?**

Recently, Google **silently changed the Google Gemini Advanced / Ultra subscription quotas for family groups into a shared pool without any prior notice or announcement**. This decision meant that family members' quotas are now tightly bundled and rapidly consumed, heavily impacting developers and heavy-users in their daily coding workflows. The IDE now frequently encounters quota depletion or degraded performance.

To reclaim our "quota freedom" and "model sovereignty", we launched this project. By running a high-performance local proxy that intercepts and translates Antigravity's proprietary protocol, we enable **Bring Your Own Key (BYOK)**. You can freely map your IDE's LLM requests to:
* **Your own Google Cloud Vertex AI Key** (providing high-stability concurrency and ultra-long contexts).
* **Official Claude / Anthropic Keys** (via gateways like GPTProto to enjoy the ultimate Sonnet coding capability).
* **Official OpenAI Keys** (to leverage models like GPT-4o).
* **Other custom LLM gateways or self-hosted models**.

This is a **fully open-source project and we warmly invite the community to co-build it**. We want to consolidate the power of the community, bypass arbitrary quota limitations, and return full control of AI-assisted development back to the hands of developers!

---

## ✨ Key Features

* 🔌 **Seamless Config Hijacking**  
  Automatically reads and writes the low-level Antigravity user configurations (`settings.json`'s `jetski.cloudCodeUrl`), redirecting traffic to the local proxy. Provides a **one-click window reload** warning upon switching modes for a seamless setup.
* ⚡ **High-Performance Go Proxy Engine**  
  A light and fast backend engine built with Go. Emulates standard Chrome TLS fingerprints (`refraction-networking/utls HelloChrome_120`) to bypass official anti-bot/WAF detections. Uses read-write locks (`sync.RWMutex`) to guarantee thread-safe operation and sub-millisecond latencies during high-frequency code completions.
* 🧩 **Extensible Provider Adapters (Completion & Tool Calling)**  
  Not only supports standard completion/streaming payloads, but also fully handles **Tool Calling (Function Calling / Tool Use)** translations. Seamlessly converts the proprietary `v1internal` protocol back and forth with Vertex AI, Claude, and OpenAI formats, allowing IDE Agent features like Web Search, File Analysis, and terminal operations to work perfectly.
* 🗺️ **Dynamic Model Mapping & Hot Reloading**  
  Define highly flexible routing maps. Link the internal models requested by the IDE to any target models from third-party providers. Changes to keys, configurations, and mappings are **hot-reloaded** via Admin APIs, taking effect instantly without disrupting your flow or requiring an IDE restart.
* 📊 **Granular Token Analytics & SQLite Storage**  
  Built-in Server-Sent Events (SSE) parser that asynchronously counts tokens (inputs, outputs, and totals) in a non-blocking way. Uses a pure Go SQLite engine (`modernc.org/sqlite`, zero-CGO dependencies) to store usage metrics persistently.
* 🎨 **Modern Webview Dashboard**  
  An interactive dashboard embedded directly inside the IDE that respects native dark/light themes. Displays token usage trends (via Chart.js), dynamic routing CRUD tables, and provider credentials.
* ⚪🟢🟣 **Multi-Mode StatusBar Switch**  
  - **Direct Mode (直连)**: Shutdown the proxy process, restore settings to official defaults, and interact directly with Google servers.
  - **Proxy Mode (代理)**: Spawns the Go proxy backend and activates BYOK routing + Token metrics.
  - **Debug/Sniffing Mode (抓包调试)**: Serves as a transparent Man-In-The-Middle (MITM) proxy. Resolves, decrypts, and dumps the original raw HTTP Request/Response bodies locally—extremely useful for reverse-engineering official protocol updates.

---

## 🏗️ Architecture Overview

The project relies on a classic Client-Server design. The TypeScript extension manages process hosting and UI, while the Go backend handles network requests and format conversions.

```mermaid
graph TB
    subgraph "VSCode Plugin (TypeScript / Node.js)"
        A[Extension Host] --> B[Process Manager]
        A --> C[Status Bar Indicator]
        A --> D[Webview Dashboard]
        A --> E[Config Hijacker]
        B -->|Spawn/Monitor/SIGTERM| F[Go Engine Binary Process]
    end
    
    subgraph "Go Proxy Engine"
        G[HTTP Router/Server] --> H[Admin API Server (Port 8082)]
        G --> I[Proxy Handler (Port 8081)]
        I --> J[Provider Adapter Interface]
        J --> K[Vertex AI Adapter]
        J --> L[Claude Adapter]
        J --> M[OpenAI Adapter]
        J --> N[Wavespeed Adapter]
        I --> O[SSE Parser / Token Counter]
        O -->|Async Write| P[SQLite DB: usage.db]
    end
    
    F -.-> G
    D -.->|Admin API with Bearer Token| H
```

---

## 🛠️ Prerequisites

To run or develop the project locally, please make sure you have:
* **Node.js** (v18.x or higher)
* **npm** (compatible with your Node version)
* **Go** (v1.21 or higher)
* **Antigravity IDE** (installed on your macOS/Windows/Linux system)

---

## 🚀 Compilation & Deployment

We provide an automated utility script, `update_plugin.sh` (located in `/vs-plugin`), which compiles both TypeScript frontend assets and the Go backend, packaging them together directly into the Antigravity extensions directory.

### Method 1: Automated Script Installation (macOS/Linux)

```bash
cd vs-plugin

# 1. Install dependencies
npm install

# 2. Grant execution permissions and run the script
chmod +x update_plugin.sh
./update_plugin.sh
```

> **Note**: `update_plugin.sh` will:
> 1. Compile the TypeScript frontend to `out/`.
> 2. Compile the Go engine binary into the plugin's `engine/` subdirectory.
> 3. Clear previous builds and register the extension to `~/.antigravity/extensions/extensions.json`.
> 4. Prompt you to reload/restart your Antigravity IDE to activate the plugin.

### Method 2: Manual Development Build

1. **Compile Go Proxy Engine**
   ```bash
   cd vs-plugin/engine
   go build -o engine main.go
   ```
   You can manually run and test the engine in your shell:
   ```bash
   ./engine --proxy-port 8081 --admin-port 8082 --config-path ./config.json --db-path ./usage.db --mode proxy
   ```

2. **Compile TypeScript Frontend**
   ```bash
   cd vs-plugin
   npm install
   npm run compile
   ```

---

## ⚙️ Configurations & Parameters

The Go proxy engine supports several command-line flags and configurations.

### Command-Line Flags (CLI)

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--proxy-port` | `8081` | Local port for proxy server (intercepts IDE LLM queries) |
| `--admin-port` | `8082` | Local port for Admin API (serves Webview Dashboard) |
| `--config-path`| `config.json` | Destination path for the JSON configuration file |
| `--db-path` | `usage.db` | Destination path for the persistent SQLite database file |
| `--mode` | `proxy` | Running Mode: `proxy` (BYOK), `debug` (MITM Sniffing), `direct` (bypass) |
| `--sa-key` | `""` | Path to GCP Service Account JSON key (required for `vertex-openai` adapter) |

### Sample `config.json`

```json
{
  "providers": {
    "vertex": {
      "api_key": "AIzaSy...",
      "base_url": "https://us-central1-aiplatform.googleapis.com"
    },
    "claude": {
      "api_key": "sk-ant-...",
      "base_url": "https://api.anthropic.com/v1"
    },
    "openai": {
      "api_key": "sk-proj-...",
      "base_url": "https://api.openai.com/v1"
    }
  },
  "default_route": {
    "provider": "vertex",
    "model": "gemini-1.5-pro-002"
  },
  "mappings": {
    "antigravity-3.5-sonnet": {
      "provider": "claude",
      "model": "claude-3-5-sonnet-20241022"
    },
    "antigravity-4o": {
      "provider": "openai",
      "model": "gpt-4o"
    }
  }
}
```

---

## 🤝 Community Call: How to Contribute?

**Antigravity Vertex Proxy** belongs to all developers who love programming freely! If you have ideas, spot a bug, or want to support a new LLM provider, we invite you to open Issues or pull requests.

### Key Focus Areas for Contribution:
1. 💡 **Writing New Adapters**
   - If your model provider is compatible with existing interfaces, or if you want to support a brand-new API schema (e.g., self-hosted Ollama, official DeepSeek API, etc.).
   - Just implement the standard `ProviderAdapter` interface inside `engine/adapter/`:
     ```go
     type ProviderAdapter interface {
         Name() string
         TransformRequest(v1internalBody map[string]interface{}, targetModel string, isStreaming bool) (*http.Request, error)
         TransformStreamResponse(upstreamResp *http.Response, w http.ResponseWriter) (*UsageStats, error)
         TransformResponse(upstreamResp *http.Response) ([]byte, *UsageStats, error)
     }
     ```
2. 💻 **Cross-Platform Compilation & Windows/Linux Support**
   - The automation script is currently optimized for macOS. Contributions for Windows script templates (`.bat` / `.ps1`) and Linux setups are highly appreciated.
   - Improving Go engine process spawning and graceful lifecycle management under Windows.
3. 🎨 **Webview Dashboard UI Polish & Analytics Charts**
   - Refining Chart.js configurations inside `src/dashboard/webview.html` to offer a sleeker dark/light appearance.
   - Enhancing layout responsiveness and theme-matching rules.

---

## ⚠️ Disclaimer

This plugin is created solely for personal learning, development, debugging, and research purposes. All API billing costs incurred by using this plugin with third-party keys are the user's sole responsibility. Please ensure your usage complies with your third-party providers' Terms of Service (ToS).
