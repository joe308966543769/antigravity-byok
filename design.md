# Antigravity Vertex Proxy Plugin - 完整实现计划

## 概述

基于 `PRODUCT_REQUIREMENTS.md` 的完整需求，在 `/Users/yeqing/code/vertex-proxy/vs-plugin/` 目录下从零实现一个工业级 Antigravity IDE 插件系统，包含 **Go 后端代理引擎** 和 **VSCode 插件前端**。不修改原有 `main.go` 等任何文件。

## 架构总览

```mermaid
graph TB
    subgraph "VSCode Plugin (Node.js)"
        A[Extension Host] --> B[Process Manager]
        A --> C[Status Bar]
        A --> D[Webview Dashboard]
        A --> E[Config Hijacker]
        B --> F[Go Engine Process]
    end
    
    subgraph "Go Proxy Engine"
        G[HTTP Router] --> H[Admin API]
        G --> I[Proxy Handler]
        I --> J[Provider Adapter Interface]
        J --> K[Vertex AI Adapter]
        J --> L[Claude Adapter]
        J --> M[OpenAI Adapter]
        I --> N[SSE Parser / Token Counter]
        N --> O[SQLite DB]
    end
    
    F -.-> G
    D -.->|Admin API| H
```

---

## Proposed Changes

### Component 1: Go 代理引擎 (`vs-plugin/engine/`)

完全独立于原有 `main.go`，在 `vs-plugin/engine/` 下构建新的 Go 模块。

#### [NEW] [go.mod](file:///Users/yeqing/code/vertex-proxy/vs-plugin/engine/go.mod)
新的 Go 模块 `antigravity-proxy-engine`，依赖 `modernc.org/sqlite` (纯 Go SQLite)、`github.com/google/uuid`。

#### [NEW] [main.go](file:///Users/yeqing/code/vertex-proxy/vs-plugin/engine/main.go)
引擎入口：
- CLI 参数: `--proxy-port`, `--admin-port`, `--config-path`, `--db-path`, `--mode` (proxy/debug/direct), `--admin-token`
- 启动两个 HTTP Server: Proxy Server (处理 IDE 请求) + Admin API Server
- 优雅退出 (SIGTERM/SIGINT)

#### [NEW] [config/config.go](file:///Users/yeqing/code/vertex-proxy/vs-plugin/engine/config/config.go)
配置管理:
- 加载/保存 `config.json`
- 热更新机制 (读写锁保护)
- Provider 配置、映射表、默认路由

#### [NEW] [adapter/adapter.go](file:///Users/yeqing/code/vertex-proxy/vs-plugin/engine/adapter/adapter.go)
`ProviderAdapter` 接口定义:
```go
type ProviderAdapter interface {
    Name() string
    TransformRequest(v1internalBody map[string]interface{}, targetModel string, isStreaming bool) (*http.Request, error)
    TransformStreamResponse(upstreamResp *http.Response, w http.ResponseWriter) (*UsageStats, error)
    TransformResponse(upstreamResp *http.Response) ([]byte, *UsageStats, error)
}
```

#### [NEW] [adapter/vertex.go](file:///Users/yeqing/code/vertex-proxy/vs-plugin/engine/adapter/vertex.go)
Vertex AI 适配器:
- 复用原有 `main.go` 的 v1internal 解包/打包逻辑
- `contents[].parts[].text` ↔ v1internal
- `functionCall`/`functionResponse` 清理
- Google Search Grounding 注入
- SSE 包装 (`{response: ...}`)
- `usageMetadata.promptTokenCount` / `candidatesTokenCount` 提取

#### [NEW] [adapter/claude.go](file:///Users/yeqing/code/vertex-proxy/vs-plugin/engine/adapter/claude.go)
Claude (GPTProto) 适配器:
- Endpoint: `{base_url}/v1/messages`
- Headers: `Authorization: {key}`, `anthropic-version: 2023-06-01`
- Request: v1internal → Claude messages 格式
- Tool Calling: `functionCall`/`functionResponse` ↔ `tool_use`/`tool_result`
- Web Search: `web_search_20250305` 工具注入
- 文件分析: `document` 类型支持
- SSE: `event: content_block_delta` → v1internal SSE
- Usage: `usage.input_tokens` / `output_tokens`
- 流式支持: `"stream": true`

#### [NEW] [adapter/openai.go](file:///Users/yeqing/code/vertex-proxy/vs-plugin/engine/adapter/openai.go)
OpenAI Responses API (GPTProto) 适配器:
- Endpoint: `{base_url}/v1/responses`
- Headers: `Authorization: Bearer {key}`
- Request: v1internal → OpenAI input 格式 (`input_text` types)
- Tool Calling: `functionCall`/`functionResponse` ↔ `function_call`/`function_call_output`
- Web Search: `web_search_preview` 工具注入
- 图片输入: `input_image` 类型支持
- SSE: `response.output_text.delta` → v1internal SSE
- Usage: `usage.prompt_tokens` / `completion_tokens`
- 流式支持: `"stream": true`

#### [NEW] [proxy/handler.go](file:///Users/yeqing/code/vertex-proxy/vs-plugin/engine/proxy/handler.go)
核心路由处理器:
- 路径匹配: 拦截 `models/` 和 `generatecontent` 请求
- 从请求 body 提取 model name
- 查映射表 → 选 Provider + Model
- 调用对应 Adapter 的 TransformRequest/TransformResponse
- 透传非推理请求到 Antigravity 官方端点
- 指标上报拦截

#### [NEW] [proxy/passthrough.go](file:///Users/yeqing/code/vertex-proxy/vs-plugin/engine/proxy/passthrough.go)
透传代理 (Debug 模式):
- MITM 透传到官方端点，dump request/response

#### [NEW] [admin/api.go](file:///Users/yeqing/code/vertex-proxy/vs-plugin/engine/admin/api.go)
Admin API (Bearer Token 鉴权):
- `GET /api/status` - 引擎状态 (uptime, mode, port)
- `GET /api/config` - 获取配置
- `PUT /api/config` - 更新配置 (热更新)
- `PUT /api/mappings` - 更新映射表
- `PUT /api/providers` - 更新 Provider 配置
- `GET /api/usage?range=day|month` - 用量统计
- `GET /api/usage/summary` - 概览数据

#### [NEW] [storage/db.go](file:///Users/yeqing/code/vertex-proxy/vs-plugin/engine/storage/db.go)
SQLite 存储层:
- `token_usage_logs` 表 (按 PRD 设计)
- 写入用量记录 (异步，不阻塞数据流)
- 按天/月聚合查询
- 按 provider + model 分组

---

### Component 2: VSCode 插件前端 (`vs-plugin/`)

#### [NEW] [package.json](file:///Users/yeqing/code/vertex-proxy/vs-plugin/package.json)
插件清单:
- `activationEvents: ["onStartupFinished"]`
- Commands: `toggleMode`, `openDashboard`, `showLogs`
- Status bar 配置
- Settings contributions (`antigravityProxy.enable`, `enginePort`, `adminToken`)

#### [NEW] [tsconfig.json](file:///Users/yeqing/code/vertex-proxy/vs-plugin/tsconfig.json)
TypeScript 配置

#### [NEW] [src/extension.ts](file:///Users/yeqing/code/vertex-proxy/vs-plugin/src/extension.ts)
插件入口:
- `activate()`: 初始化所有模块
- `deactivate()`: 平滑退出

#### [NEW] [src/processManager.ts](file:///Users/yeqing/code/vertex-proxy/vs-plugin/src/processManager.ts)
Go 引擎进程管理:
- `spawn` 启动 Go binary
- 自动保活 (crash → 重启, 最多 5 次)
- `SIGTERM` 平滑退出
- stdout/stderr 输出到 VSCode Output Channel

#### [NEW] [src/configHijacker.ts](file:///Users/yeqing/code/vertex-proxy/vs-plugin/src/configHijacker.ts)
Antigravity 配置劫持:
- 读写 `~/Library/Application Support/Antigravity/User/settings.json`
- 设置/移除 `jetski.cloudCodeUrl`
- 重启提示弹窗

#### [NEW] [src/statusBar.ts](file:///Users/yeqing/code/vertex-proxy/vs-plugin/src/statusBar.ts)
状态栏指示器:
- 四种状态 (直连/代理/调试/异常)
- 点击弹出模式切换菜单
- Hover 显示今日用量

#### [NEW] [src/adminClient.ts](file:///Users/yeqing/code/vertex-proxy/vs-plugin/src/adminClient.ts)
Admin API 客户端封装

#### [NEW] [src/dashboard/DashboardPanel.ts](file:///Users/yeqing/code/vertex-proxy/vs-plugin/src/dashboard/DashboardPanel.ts)
Webview 面板管理器

#### [NEW] [src/dashboard/webview.html](file:///Users/yeqing/code/vertex-proxy/vs-plugin/src/dashboard/webview.html)
Dashboard HTML/CSS/JS:
- 跟随 VSCode 主题
- 左侧导航 (概览/模型路由/代理设置)
- Token 消耗图表 (Chart.js)
- 路由映射表 CRUD
- Provider API Key 管理
- 引擎状态展示
- Toast 通知

---

## 关键设计决策

1. **Go binary 打包**: 引擎在 `vs-plugin/engine/` 下独立编译，binary 输出到 `vs-plugin/bin/`
2. **SQLite 无 CGo**: 使用 `modernc.org/sqlite` 纯 Go 实现，避免交叉编译问题
3. **Admin API 鉴权**: 插件启动时生成随机 token，通过 CLI 参数传给 Go 引擎
4. **SSE 旁路统计**: Token 计数在 SSE 转发时异步写入 DB，不阻塞流

## Verification Plan

### Automated Tests
1. `cd vs-plugin/engine && go build ./...` - 确保 Go 代码编译通过
2. `cd vs-plugin && npm install && npm run compile` - 确保 TypeScript 编译通过

### Manual Verification
- 编译 Go 引擎二进制
- 启动引擎验证 Admin API 响应
- 验证各 Provider Adapter 的请求转换逻辑
