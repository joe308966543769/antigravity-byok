# Antigravity Vertex Proxy Plugin 🔌 (Antigravity IDE 专属代理插件)

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go Version](https://img.shields.io/badge/Go-1.21%2B-blue.svg)](https://golang.org)
[![TypeScript](https://img.shields.io/badge/TypeScript-5.x-blue.svg)](https://www.typescriptlang.org)
[![Platform](https://img.shields.io/badge/Platform-macOS%20%7C%20Windows%20%7C%20Linux-lightgrey.svg)](#)

这是一个为 **Antigravity IDE**（基于 VSCode 架构的智能 AI 辅助开发环境）量身定制的**工业级本地 AI 代理插件系统**。它采用 **Client-Server 架构**（Node.js 插件前端 + Go 高并发代理引擎），实现了对 IDE 底层请求的无缝劫持、协议解析、动态路由以及 **Bring Your Own Key (BYOK)** 自定义密钥接入。

---

## 📢 痛点背景与项目愿景

**为什么需要这个项目？**

前段时间，官方在**未进行任何通知/公告**的情况下，将 **Google Gemini Advanced / Ultra 订阅的家庭组额度改为了共享额度**。这一“背刺”行为使得原本各自独立的家庭组成员额度被深度捆绑、极速消耗，严重影响了广大开发者和重度用户的日常工作流，导致 IDE 频繁出现额度耗尽或降级。

为了重夺“额度自由”与“模型选择权”，我们发起了本项目。通过在本地搭建高性能代理，接管并劫持 Antigravity 的专有网络协议，实现 **Bring Your Own Key (BYOK)**。你可以将 IDE 的大模型请求自由映射到：
* **你自己的 Google Cloud Vertex AI 密钥**（获取极高的稳定并发与超长上下文）
* **Claude / Anthropic 官方密钥**（通过 GPTProto 等网关，体验最强的 Sonnet 代码能力）
* **OpenAI 官方密钥**（实现对 GPT-4o 等模型的兼容）
* **其他自定义大模型网关与私有部署模型**

这是一个**完全开源、诚邀共建**的项目。我们希望凝聚社区的力量，共同对抗官方的“额度垄断”，把 AI 辅助开发的控制权重新交回开发者手中！

---

## ✨ 核心特性

* 🔌 **无缝配置劫持 (Config Hijack)**  
  自动读写 Antigravity 底层配置文件（`settings.json` 中的 `jetski.cloudCodeUrl`），将流量无感路由到本地代理。模式切换后提供**一键重启 IDE 窗口**的丝滑体验。
* ⚡ **高并发 Go 代理引擎 (Go Proxy Engine)**  
  基于 Go 语言构建的底层高性能服务，完美模拟 Chrome TLS 指纹（`refraction-networking/utls HelloChrome_120`），防御官方反爬与 WAF 拦截；内置读写锁机制，保证高频代码补全时的超低延迟与线程安全。
* 🧩 **多供应商适配器 (Provider Adapters & Tool Calling)**  
  不仅支持**普通文本/流式生成**，更深度重构了 **工具调用 (Tool Calling / Function Calling)** 协议。完美实现官方 `v1internal` 私有协议与 Vertex AI、Claude、OpenAI 格式的双向转换，完美兼容 IDE 的网页搜索（Web Search）、文件分析和 Agent 工作流。
* 🗺️ **动态模型映射与热重载 (Hot Reload)**  
  提供灵活的路由规则。允许将 IDE 内部的请求模型名动态映射为后端真实模型。配置文件的修改和 API Key 的更新采用**热更新机制**实时生效，无需重启 IDE，不打断您的开发心流。
* 📊 **账单级用量统计与 SQLite 存储**  
  内置流式响应解析器（SSE Parser），在转发流式响应时**异步旁路统计** Token 消耗（支持输入、输出、聚合统计），数据落盘于本地纯 Go 实现的 SQLite（`modernc.org/sqlite`，无需安装 CGO，跨平台友好）。
* 🎨 **现代化 Webview 仪表盘**  
  UI 完美融入 VSCode 原生暗色/亮色主题。提供 Token 消耗趋势图表（基于 Chart.js）、路由映射 CRUD 表格、API Key 管理等功能。
* ⚪🟢🟣 **状态栏多模式一键切换**  
  - **直连模式 (Direct)**：彻底关闭 Go 代理进程，将配置还原为官方默认直连，体验原生。
  - **代理模式 (Proxy)**：启动 Go 代理，激活 BYOK 路由与用量统计。
  - **抓包调试模式 (Debug/Sniffing)**：代理作为透明中间人（MITM）转发流量到官方，本地解密并 Dump 原始 Request/Response 报文，极便于逆向分析官方协议更新。

---

## 🏗️ 系统架构设计

本系统采用 Client-Server 架构，前端 Node.js 插件负责进程托管与 UI，后端 Go 引擎负责流量转发与协议适配。

```mermaid
graph TB
    subgraph "VSCode Plugin (TypeScript / Node.js)"
        A[Extension Host] --> B[Process Manager 进程托管]
        A --> C[Status Bar 状态栏控制]
        A --> D[Webview Dashboard 仪表盘]
        A --> E[Config Hijacker 配置劫持]
        B -->|Spawn/Monitor/SIGTERM| F[Go Engine 二进制进程]
    end
    
    subgraph "Go Proxy Engine (Go 后端)"
        G[HTTP Router/Server] --> H[Admin API Server (Port 8082)]
        G --> I[Proxy Handler (Port 8081)]
        I --> J[Provider Adapter 接口]
        J --> K[Vertex AI 适配器]
        J --> L[Claude 适配器]
        J --> M[OpenAI 适配器]
        J --> N[Wavespeed 适配器]
        I --> O[SSE Parser 旁路统计]
        O -->|异步入库| P[SQLite 数据库 usage.db]
    end
    
    F -.-> G
    D -.->|Admin API Bearer Token| H
```

---

## 🛠️ 前置准备

若要参与开发或本地手动构建，您需要准备以下环境：
* **Node.js** (v18.x 或更高版本)
* **npm** (与 Node 匹配)
* **Go** (v1.21 或更高版本)
* **Antigravity IDE** (已安装在您的 macOS/Windows/Linux 系统中)

---

## 🚀 编译与部署

我们提供了一键同步与编译的脚本 `update_plugin.sh`（位于 `/vs-plugin` 目录），可以自动将代码编译并同步安装至 Antigravity 插件目录。

### 方法一：使用一键脚本安装 (macOS/Linux)

```bash
cd vs-plugin

# 1. 安装依赖
npm install

# 2. 赋予脚本执行权限并运行
chmod +x update_plugin.sh
./update_plugin.sh
```

> **提示**：`update_plugin.sh` 将会：
> 1. 编译 TypeScript 插件前端代码到 `out/`；
> 2. 编译 Go 代理引擎二进制，输出到插件的 `engine/` 目录；
> 3. 清理旧插件，并自动向 `~/.antigravity/extensions/extensions.json` 注册当前插件身份；
> 4. 重启 Antigravity IDE 即可激活插件。

### 方法二：手动分步编译开发

1. **编译 Go 代理引擎**
   ```bash
   cd vs-plugin/engine
   go build -o engine main.go
   ```
   你可以通过 CLI 启动并测试引擎：
   ```bash
   ./engine --proxy-port 8081 --admin-port 8082 --config-path ./config.json --db-path ./usage.db --mode proxy
   ```

2. **编译 TypeScript 插件**
   ```bash
   cd vs-plugin
   npm install
   npm run compile
   ```

---

## ⚙️ 配置文件与运行参数

Go 代理引擎支持高度灵活的参数配置。

### 引擎命令行参数 (CLI Flags)

| 参数名 | 默认值 | 描述 |
| :--- | :--- | :--- |
| `--proxy-port` | `8081` | 代理服务器的本地监听端口（承接 IDE 推理请求） |
| `--admin-port` | `8082` | 控制台 Admin API 服务器的本地监听端口 |
| `--config-path`| `config.json` | 引擎配置文件的存放路径 |
| `--db-path` | `usage.db` | SQLite 数据库文件的存放路径 |
| `--mode` | `proxy` | 运行模式：`proxy` (代理BYOK), `debug` (抓包调试), `direct` (直连) |
| `--sa-key` | `""` | GCP Service Account 密钥 JSON 路径（`vertex-openai` 适配器需要） |

### 配置文件 `config.json` 示例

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

## 🤝 诚邀共建：如何贡献？

**Antigravity Vertex Proxy** 属于所有热爱自由编码的开发者！如果你有好的想法、遇到了 Bug，或者希望适配更多模型，欢迎向我们提交 Pull Request 和 Issue。

### 重点征集与贡献方向：
1. 💡 **编写新的 Adapter (供应商适配器)**
   - 只要你的服务商兼容以上某些协议，或者你想增加新的原生适配器（如本地部署的 Ollama、DeepSeek 官方 API 等）。
   - 只需要在 `engine/adapter/` 目录下实现 `ProviderAdapter` 接口：
     ```go
     type ProviderAdapter interface {
         Name() string
         TransformRequest(v1internalBody map[string]interface{}, targetModel string, isStreaming bool) (*http.Request, error)
         TransformStreamResponse(upstreamResp *http.Response, w http.ResponseWriter) (*UsageStats, error)
         TransformResponse(upstreamResp *http.Response) ([]byte, *UsageStats, error)
     }
     ```
2. 💻 **Windows 和 Linux 系统的跨平台构建与适配**
   - 目前一键更新脚本针对 macOS 优化。欢迎贡献 Windows (`.bat` / `.ps1` 脚本) 以及 Linux 安装脚本。
   - 优化 Go 进程在 Windows 等环境下的隐式 `spawn` 和生命周期托管稳定性。
3. 🎨 **Webview 控制面板 UI 交互与图表美化**
   - 优化 `src/dashboard/webview.html` 中的 Chart.js 配置，使数据大盘看起来更加精致高档。
   - 改进响应式布局，修复极端主题下的配色兼容。

---

## ⚠️ 免责声明

本插件仅用于个人学习、开发调试与技术研究目的。使用本插件接入第三方 API 时产生的所有账单费用由使用者自行承担。请确保您的行为符合相关服务商的服务条款 (ToS)。
