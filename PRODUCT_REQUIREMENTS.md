# Antigravity Vertex Proxy - 产品需求与架构设计文档 (PRD & ARD)

> **版本:** v1.1.0 (Draft)
> **状态:** 需求评估与架构设计阶段 (含多供应商适配器扩展)
> **目标产品:** Antigravity IDE (VSCode-based) 专属本地 AI API 网关插件

---

## 1. 业务目标与愿景

本项目的核心目标是为 Antigravity IDE 提供一个**工业生产级别**的本地 AI 代理插件。通过无缝接管 IDE 的底层大模型网络请求，将其重定向至**多个后端 AI 平台**（GCP Vertex AI、Claude/Anthropic、OpenAI 等），并提供强大的**模型动态映射**、**多供应商适配器 (Provider Adapter)**、**账单级用量统计**和**一键开关控制**能力。

从用户视角看，这不仅仅是一个“网络代理”，而是一个完全内置于 IDE、开箱即用的**个人 AI 模型管控面板**，彻底解决以往依赖终端脚本 (`toggle_endpoint.sh`) 和黑盒 token 消耗的痛点。系统架构需遵循**开闭原则 (Open/Closed Principle)**，新增后端模型供应商时只需实现标准 Adapter 接口，无需修改核心转发引擎。

---

## 2. 核心系统架构 (C/S 架构设计)

为了实现解耦、高可靠性以及未来支持远端部署，系统采用经典的 **Client-Server** 架构：

*   **Server 端 (Go 代理引擎)**：
    *   作为底层二进制文件被打包进 VSCode 插件发布。
    *   **流量与协议处理**：负责核心高并发流量转发、SSE 协议解析、Token 统计入库、模型路由表匹配。
    *   **多供应商适配器 (Provider Adapters)**：内置标准化的 Adapter 接口，实现 `v1internal` (Antigravity 专有协议) 与各大公开平台协议 (Vertex AI、Claude、OpenAI 等) 之间的 Request/Response 双向协议转换。
    *   暴露 `Proxy Port`（处理 IDE 模型请求）和 `Admin API Port`（处理插件控制面板请求）。
*   **Client 端 (Node.js 插件前端)**：
    *   完全融入 VSCode UI 生态。
    *   负责管理 Go 引擎的生命周期（启动、保活、平滑退出）。
    *   负责拦截并修改 Antigravity 底层配置文件。
    *   提供可视化 Webview 面板和状态栏交互。

---

## 3. 功能需求 (Functional Requirements)

### 3.1 代理引擎的生命周期管理 (进程托管)
*   **静默启动**：插件激活时，Node.js 进程在后台静默 `spawn` 启动 Go 代理二进制文件。
*   **自动保活机制**：监控 Go 进程状态，如发生崩溃 (Crash)，自动重试拉起，并在 IDE Output 面板输出错误日志。
*   **平滑退出 (Graceful Shutdown)**：IDE 关闭时（触发 `deactivate` 钩子），向 Go 进程发送 `SIGTERM` 信号，确保数据刷盘和无僵尸进程残留。

### 3.2 工作模式控制与底层配置劫持
提供三种明确的工作模式，通过插件状态栏一键切换，并由插件自动完成底层配置文件的修改：

1.  **直连模式 (Direct Mode)**：
    *   **行为**：完全关闭并销毁 Go 代理进程。
    *   **配置**：插件将 Antigravity 的配置文件还原为官方默认的直连状态。没有任何中间层，恢复最原生体验。
2.  **代理模式 (Proxy Mode - 核心态)**：
    *   **行为**：启动托管的 Go 代理进程。
    *   **配置**：插件修改 Antigravity 配置文件，将 Endpoint 指向本地代理端口。代理负责拦截请求、应用模型映射、解析统计数据，并根据映射规则将流量路由至对应的后端 AI 平台（Vertex AI / Claude / OpenAI 等）。
3.  **抓包调试模式 (Debug/Sniffing Mode)**：
    *   **行为**：启动托管的 Go 代理进程，并开启 Debug 日志级别。
    *   **配置**：插件修改配置指向本地代理。但此时代理**不连接 Vertex**，而是作为透明中间人（MITM）将流量转发给 Antigravity 官方服务端。核心目的是**Dump 官方原生的 Request/Response 数据包**，方便开发者分析官方协议更新、逆向新特性。

*   **原生重启提示**：当检测到模式切换导致配置文件被修改后，通过 VSCode 的 `window.showInformationMessage` 弹出标准化提示，引导用户点击“立即重启窗口”以使网络配置生效。

### 3.3 动态模型映射与多供应商适配器 (Routing & Adapters)
*   **高内聚低耦合的 Adapter 模式**：核心转发引擎只与抽象的 `ProviderAdapter` 接口交互。每个供应商（Vertex, Claude, OpenAI）独立实现该接口，分别处理 `TransformRequest` (v1internal -> 供应商特有格式) 和 `TransformResponse` (供应商特有 SSE 格式 -> v1internal SSE 流)。
*   **核心能力覆盖 (Text + Tool Calling)**：每个 Adapter 必须同时支持**文本生成**和**工具调用 (Function Calling / Tool Use)**。IDE 的 Agent 工作流（代码编辑、文件操作、Web 搜索等）严重依赖工具调用链，Adapter 需完成各平台工具调用协议的双向转换（v1internal 的 `functionCall`/`functionResponse` ↔ 各平台原生 tool_use 格式）。
*   **跨平台自定义映射表**：支持用户将 IDE 内部模型请求动态映射到具体供应商的特定模型（如映射到 `provider: claude, model: claude-opus-4-6-thinking` 或 `provider: openai, model: gpt-5.2-codex`）。
*   **热更新 (Hot Reload)**：映射关系及各平台 API Key 的修改通过 Admin API 实时同步给 Go 引擎，立即生效，**无需重启 IDE**，不打断当前对话。
*   **默认回退 (Fallback Model)**：当 IDE 请求未在映射表中定义的模型时，强制路由到用户配置的“默认平台与模型”。
*   **持久化**：映射规则需保存在本地磁盘的独立配置文件中。

### 3.4 账单级用量统计 (Usage Analytics)
*   **流式响应解析 (SSE Parsing)**：Go 引擎在转发流式响应时，由各 `ProviderAdapter` 负责从各自的 SSE 格式中提取 Token 用量（Vertex: `usageMetadata`，Claude: `usage.input_tokens`，OpenAI: `usage.prompt_tokens`），统一归一化为 `prompt_tokens` / `candidate_tokens` 后入库。
*   **多维度聚合**：按照 **供应商 (provider) + 目标模型名称** 和 **时间粒度 (天/月)** 对 Token 消耗进行聚合统计。
*   **本地轻量级存储**：使用 SQLite 或 JSON (BoltDB) 将统计数据落盘于插件私有工作区 (`globalStorageUri`)。

### 3.5 可视化控制台 (Dashboard UI)
*   **Webview 仪表盘**：提供一个现代化的内嵌网页控制台，展示数据和配置：
    *   **大盘监控**：按月/日展示 Token 消耗柱状图或折线图。
    *   **路由管理表格**：增删改查模型映射关系。
    *   **代理服务状态**：显示 Go 引擎运行状态、端口号、运行时间等。
### 3.6 多供应商协议差异参考 (Provider Protocol Reference)

以下对照表记录了各平台 Adapter 实现时需要处理的核心协议差异（文本生成 + 工具调用场景）：

| 维度 | Vertex AI (Gemini) | Claude (Anthropic) | OpenAI (Responses API) |
|---|---|---|---|
| **API Endpoint** | `aiplatform.googleapis.com/.../models/{m}:streamGenerateContent` | `{base_url}/v1/messages` | `{base_url}/v1/responses` |
| **认证方式** | URL Param `key=` | Header `Authorization: {key}` + `anthropic-version: 2023-06-01` | Header `Authorization: Bearer {key}` |
| **请求体 - 消息字段** | `contents[].parts[].text` | `messages[].content` (string 或 content blocks) | `input[].content[].text` (type: `input_text`) |
| **请求体 - 角色** | `user` / `model` | `user` / `assistant` | `user` / `assistant` / `system` / `developer` |
| **流式触发方式** | URL 路径含 `stream` + `?alt=sse` | Body: `"stream": true` | Body: `"stream": true` |
| **SSE 格式** | `data: {"candidates":[...]}` | `event: content_block_delta` + `data: {...}` | `data: {"type":"response.output_text.delta",...}` |
| **Token 用量字段** | `usageMetadata.promptTokenCount` / `candidatesTokenCount` | `usage.input_tokens` / `output_tokens` | `usage.prompt_tokens` / `completion_tokens` |
| **停止原因** | `finishReason: "STOP"` | `stop_reason: "end_turn"` | Response 对象 `status: "completed"` |
| **工具定义格式 (GPTProto定制)** | `tools[].functionDeclarations[{name, description, parameters}]` | `tools[{type: "web_search_20250305", name, max_uses, allowed_domains}]` | `tools[{type: "web_search", filters: {allowed_domains}, search_context_size}]` |
| **模型发起工具调用** | `parts[].functionCall: {name, args}` | `content[{type:"tool_use", id, name, input}]` | `output[{type:"function_call", call_id, name, arguments}]` |
| **用户回传工具结果** | `parts[].functionResponse: {name, response}` | `content[{type:"tool_result", tool_use_id, content}]` | `input[{type:"function_call_output", call_id, output}]` |

> **注意**：Claude 和 OpenAI 的接入均通过 GPTProto 聚合网关 (`gptproto.com`)，实际 `base_url` 可在 `config.json` 的 `providers` 中自定义配置。同时注意 GPTProto 对于 `web_search` 工具拥有定制的结构和参数（如 `allowed_domains`, `user_location`）。

---

## 4. 非功能性需求 (Non-Functional Requirements)

### 4.1 性能与并发 (Performance)
*   代码补全请求极其高频（通常是每敲击几次按键就触发一次）。Go 代理在处理并发请求、读写映射表时，必须使用读写锁 (`sync.RWMutex`) 防止竞态。
*   SSE 解析引擎必须做到“旁路提取”，极低延迟，**不能因为统计功能阻塞数据流的回传**，影响打字手感。

### 4.2 可靠性与隔离性 (Reliability)
*   插件及其衍生的 Go 进程**绝对不能**导致 VSCode 主进程卡顿或崩溃。
*   数据存储路径隔离：禁止硬编码绝对路径，必须通过 CLI 参数将 VSCode 分配的 `globalStorage` 路径传递给 Go 引擎，确保干净卸载。

### 4.3 安全性 (Security)
*   Admin API 虽然默认运行在 `localhost`，但为了商业化标准和未来支持远程部署，插件与 Go 引擎的控制通信必须携带鉴权 Token (`Bearer Token`)。
*   防止日志泄露用户的 Prompt 和代码隐私，Go 引擎仅在 Debug 模式下打印 Body 内容，生产模式仅记录请求元信息。

---

## 5. UI 交互与用户心智设计

本插件的 UI 设计必须完全符合 VSCode 原生插件的心智模型（无感、克制、专业）：

### 5.1 状态栏指示器 (Status Bar Indicator)
始终固定在 VSCode 右下角，直观反映当前网络路由与引擎状态，点击可呼出模式切换菜单：
*   ⚪️ `[🤖 Antigravity: 直连]` (灰色/休眠态) - Go 引擎未运行，IDE 直接与官方服务器通信。
*   🟢 `[🤖 Antigravity: 代理模式]` (绿色/活跃态) - Go 引擎运行中，流量路由至配置的后端平台。悬浮(Hover)显示今日用量与当前活跃供应商。
*   🟣 `[🤖 Antigravity: 抓包调试]` (紫色/调试态) - Go 引擎运行中，作为透明代理抓取并记录官方协议包。
*   ⚠️ `[🤖 Antigravity: 引擎异常]` (橙色/警告态) - 预期 Go 引擎应运行但发生崩溃或端口冲突时展示，点击打开日志。

### 5.2 设置集成 (VSCode Settings)
在 VSCode 原生设置界面提供配置项，符合用户习惯：
*   `antigravityProxy.enable`: 是否启用拦截
*   `antigravityProxy.enginePort`: Go 引擎绑定的本地端口
*   `antigravityProxy.adminToken`: API 鉴权密钥 (随机生成并保存在本地 Keychain)

### 5.3 Webview Dashboard (控制面板)
交互设计对标优秀的商业产品 (如 Vercel 控制台)：
*   **配色**：跟随 VSCode 主题 (Dark/Light 模式自适应)。
*   **布局**：左侧边栏导航 (概览 / 模型路由 / 代理设置)，右侧主体内容区。
*   **交互反馈**：修改模型映射后，呈现明确的 Toast 提示 (“配置已热更新，即时生效”)，不打断用户心流。

---

## 6. 数据与存储架构 (Storage Schema)

### 6.1 引擎配置文件 (`config.json`)
由 Go 引擎维护，保存核心路由规则与多平台鉴权：
```json
{
  "providers": {
    "vertex": { "api_key": "AQ.xxx" },
    "claude": { "api_key": "sk-ant-xxx" },
    "openai": { "api_key": "sk-proj-xxx", "base_url": "https://gptproto.com/v1" }
  },
  "default_route": { "provider": "vertex", "model": "gemini-1.5-pro-002" },
  "mappings": {
    "antigravity-opus": { "provider": "claude", "model": "claude-opus-4-6-thinking" },
    "antigravity-sonnet": { "provider": "openai", "model": "gpt-5.2-codex" }
  },
  "admin_api_token": "secret_abc123"
}
```

### 6.2 统计数据库 (SQLite / local DB)
核心表结构设计 (`token_usage_logs`)：
*   `id` (PK)
*   `provider` (e.g., "vertex", "claude", "openai")
*   `target_model_name` (e.g., "claude-opus-4-6-thinking")
*   `antigravity_model_name` (e.g., "antigravity-opus")
*   `request_type` (Enum: "completion", "chat", "search")
*   `prompt_tokens` (Int)
*   `candidate_tokens` (Int)
*   `timestamp` (Datetime)

---

## 7. 下一步演进路线 (Roadmap)

1.  **Phase 1 (Go 核心与多平台 Adapter)**：重构 Go 代理核心，抽象 `ProviderAdapter` 接口。实现 Vertex AI、Claude、OpenAI 三大平台的 Request/Response SSE 协议转换器。加入多平台配置文件 (`config.json`) 及热更新机制。
2.  **Phase 2 (IDE 基础管控)**：初始化 VSCode 插件工程，完成 Go 进程管理、状态栏指示器、Antigravity 配置文件接管与重启提示。
3.  **Phase 3 (面板与可视化)**：开发 Webview 面板，实现与 Admin API 的联调，打通多平台模型映射设置、API Key 管理和数据大盘。
4.  **Phase 4 (商业化打磨)**：完善跨平台打包脚本 (`GOOS/GOARCH`)，加入日志管理与 Crash 恢复机制。
