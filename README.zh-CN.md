<div align="center">
  <img src="./logo.png" width="128" height="128" alt="LLM Council Logo" />
  <h1>LLM Council</h1>
  <p><strong>面向 CLIProxyAPI v8 的 Karpathy 风格三阶段多模型委员会插件</strong></p>
  <p>并行发表观点、匿名同行评审、角色辩论模式、共识短路与主席流式综合——完全在进程内运行，无需额外服务或端口。</p>

  <p>
    <a href="https://github.com/girayk/cpa-plugin-llm-council/releases"><img src="https://img.shields.io/github/v/release/girayk/cpa-plugin-llm-council?style=flat-square&color=fbbf24" alt="Release" /></a>
    <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-a78bfa?style=flat-square" alt="License: MIT" /></a>
    <img src="https://img.shields.io/badge/CLIProxyAPI-v8%20native-0f172a?style=flat-square" alt="CLIProxyAPI v8" />
    <img src="https://img.shields.io/badge/platforms-macOS%20%7C%20Linux%20%7C%20Windows%20(amd64%20%2F%20arm64)-334155?style=flat-square" alt="Platforms" />
  </p>

  <p>
    <a href="./README.md">English</a> · <strong>简体中文</strong>
  </p>
  <p>
    <a href="#核心特性">核心特性</a> ·
    <a href="#工作原理">工作原理</a> ·
    <a href="#虚拟模型与预设">预设模型</a> ·
    <a href="#安装方式">安装方式</a> ·
    <a href="#配置说明">配置说明</a> ·
    <a href="#配套插件套件">配套插件</a>
  </p>
</div>

---

灵感源自 Andrej Karpathy 的 [llm-council](https://github.com/karpathy/llm-council)。在 **PI-Desktop**、Cursor、Claude Code、Codex CLI、OpenCode 或任何兼容 OpenAI / Anthropic / Gemini 的客户端中选择 `council`、`council-fast`、`council-review`、`council-arch` 或 `council-quick` 即可使用。

## 核心特性

| 能力 | 说明 |
| :--- | :--- |
| **零硬编码模型** | 当 `members` / `chairman` 留空时，自动从 CLIProxyAPI 实时目录（`host.auth.models`）中选取最多 3 个来自不同家族的强对话模型。 |
| **单成员超时与法定人数** | 为第一、二阶段分别设置独立超时（`stage1_timeout_seconds`、`stage2_timeout_seconds`），避免单个慢/故障模型拖垮整个委员会。只要第一阶段成功数达到 `min_quorum` 即继续推进；第二阶段仅由第一阶段存活成员参与评审。 |
| **角色辩论模式** | 开启 `debate_mode` 后，第一阶段各成员按不同角色独立分析（内置：*Architect*、*Security & Edge-Case Critic*、*Pragmatic Engineer*、*Performance & Reliability Reviewer*，支持自定义 `roles`），第二阶段仍保持匿名评审。 |
| **共识短路（早退）** | 开启 `consensus_skip_stage2` 后，无需额外 LLM 调用：当第一阶段所有成员回复的**最小**成对 unigram+bigram TF 余弦相似度达到 `consensus_threshold`（默认 `0.72`）时，自动跳过第二阶段直达主席综合。只要有一位成员持异议就不会跳过。 |
| **自定义主席提示与语言锁定** | 支持通过 `chairman_prompt` 追加综合指令，并通过 `output_language` 锁定最终输出语言（保留代码标识符与专业术语）。 |
| **可复用虚拟模型预设** | 内置 `council-review`、`council-arch`、`council-quick`（未覆盖时自动继承当前成员与主席配置），可在 **Presets** 标签页自由增删改。 |
| **分页审议检查面板** | 内置 **Configuration**、**Presets** 与 **Deliberations Inspector** 标签页：并排查看各模型第一阶段观点、角色与耗时标签、超时/失败标记、共识跳过标记、第二阶段匿名排名，并自动同步宿主 Light/White/Dark 主题。 |
| **Agent 与流式安全** | 第一阶段不触发冲突的工具调用；第三阶段保留客户端原有 `tools` 并逐 token 流式输出。多步工具调用循环会自动跳过前两阶段，直连主席模型。 |

---

## 工作原理

```mermaid
flowchart TD
    Q["客户端 → model: council / council-review / ..."] --> S1["阶段 1：并行首轮观点（可选辩论角色）"]
    S1 --> QG{"达到 min_quorum？"}
    QG -->|"否"| ERR["返回 504 / 502 及各成员错误摘要"]
    QG -->|"是"| CS{"启用共识跳过且最小相似度 ≥ 阈值？"}
    CS -->|"是（或 fast 模式）"| S3["阶段 3：主席最终综合（流式输出）"]
    CS -->|"否"| S2["阶段 2：匿名同行评审与排名（仅存活成员）"]
    S2 --> S3
    S3 --> OUT["输出唯一权威结论（保留工具定义）"]
```

---

## 虚拟模型与预设

| 模型 ID | 阶段数 | 辩论模式 | 说明 |
| :--- | :--- | :--- | :--- |
| `council` | 三阶段 | 可选 | 默认完整委员会（阶段 1 → 阶段 2 → 阶段 3） |
| `council-fast` | 两阶段 | 可选 | 跳过第二阶段匿名评审（延迟约降一半） |
| `council-review` | 三阶段 | 开启 | 内置预设：聚焦 Bug、安全漏洞、边界条件与可维护性 |
| `council-arch` | 三阶段 | 开启 | 内置预设：聚焦架构权衡、可扩展性与风险分析 |
| `council-quick` | 两阶段 | 可选 | 内置预设：最多取 2 个活跃成员快速给出结论 |

*所有内置预设在未指定成员/主席时均自动继承主 `council` 配置，你也可以在 **Presets** 标签页创建任意数量的自定义预设。*

---

## 安装方式

### 环境要求
- **CLIProxyAPI v8+**（需开启 `plugins.enabled: true`）
- 源码编译需 **Go 1.24+** 及 CGO 工具链（`clang` / `gcc`）

### 方式一：CLIProxyAPI 插件商店
在官方 [CLIProxyAPI Plugins Store](https://github.com/router-for-me/CLIProxyAPI-Plugins-Store) 中搜索 **LLM Council**（`llm-council`）一键安装。

### 方式二：下载预编译二进制
前往 [Releases](https://github.com/girayk/cpa-plugin-llm-council/releases) 下载对应系统与架构的压缩包（已提供全部 6 个平台及 `checksums.txt`：`darwin`、`linux`、`windows` × `amd64`、`arm64`），解压后放入：

```text
~/.cli-proxy-api/plugins/<GOOS>/<GOARCH>/
```

例如 Apple Silicon macOS：
```text
~/.cli-proxy-api/plugins/darwin/arm64/llm-council-v1.0.1.dylib
```

### 方式三：源码编译安装

```bash
git clone https://github.com/girayk/cpa-plugin-llm-council.git
cd cpa-plugin-llm-council
make install-local
```

### 在 `~/.cli-proxy-api/config.yaml` 中启用

最小配置（在面板中指定模型前将自动从实时目录发现）：

```yaml
plugins:
  enabled: true
  configs:
    llm-council:
      enabled: true
```

重启 CLIProxyAPI（macOS 示例：`brew services restart cliproxyapi`）。

---

## 配置说明

### 可视化面板（推荐）
1. 打开 **CLIProxyAPI 管理界面** → **LLM Council**（或访问 `/v0/resource/plugins/llm-council/config`）。
2. 按提示输入管理密钥（Management Key）。
3. 在 **Configuration** 中搜索并勾选 2 个及以上 **Council Members**，选择 **Chairman**，按需调整 **Smarter Deliberation** 参数（超时、法定人数、共识跳过、辩论角色、主席提示词、输出语言）。
4. 点击 **Save to CLIProxyAPI** 持久化并热重载（或点击 **Copy YAML**）。

### 配置字段

| 字段 | 说明 | 默认值 |
| :--- | :--- | :--- |
| `enabled` | 启用或禁用插件 | `true` |
| `log_path` | 存储审议记录的 JSONL 路径（留空禁用落盘） | `~/.cli-proxy-api/llm-council-history.jsonl` |
| `profiles[].id` | 暴露在 `/v1/models` 的虚拟模型 ID | `council`, `council-fast` |
| `profiles[].members` | 第一、二阶段模型列表（`[]` = 自动发现最多 3 个不同家族） | `[]` |
| `profiles[].chairman` | 第三阶段主席模型 ID（`""` = 首位成员） | `""` |
| `profiles[].enable_peer_review` | 是否执行第二阶段匿名同行评审 | `true` / `false` |
| `profiles[].show_rank_footer` | 是否在文末追加一行共识排名脚注 | `false` |
| `profiles[].stage_max_tokens` | 第一阶段每位成员的最大输出 token | `4096` |
| `stage1_timeout_seconds` | 第一阶段单成员超时（秒，`0` 表示不限制） | `60` |
| `stage2_timeout_seconds` | 第二阶段单成员超时（秒，`0` 表示不限制） | `45` |
| `min_quorum` | 第一阶段最少成功响应数（自动不超过成员总数） | `2` |
| `debate_mode` | 为第一阶段成员分配不同辩论角色 | `false` |
| `roles` | 自定义 `{name, instruction}` 角色列表（留空使用内置 4 角色） | `[]` |
| `chairman_prompt` | 追加到第三阶段主席提示词的自定义指令 | `""` |
| `output_language` | 锁定第三阶段输出语言（留空则跟随用户语言） | `""` |
| `consensus_skip_stage2` | 达到 `consensus_threshold` 时跳过第二阶段 | `false` |
| `consensus_threshold` | 最小成对 unigram+bigram TF 余弦相似度（`0.30`–`0.99`） | `0.72` |
| `presets` | 虚拟模型预设覆盖配置 | `council-review`, `council-arch`, `council-quick` |
| `member_fallbacks` | 可选的成员级回退模型列表 | `{}` |

### 客户端建议（PI-Desktop）
若自定义提供商默认将未知模型识别为 `128K`，建议在设置中将 **Context Window** 设为 `400000`、**Max Output** 设为 `65536`，勾选 `Images` 与 `PDF`，并关闭 `Available for AI delegation`（避免子 Agent 触发嵌套委员会调用）。

---

## 开发与测试

```bash
make test          # 运行单元测试
make build         # 编译动态库至 dist/
make install-local # 编译并安装到 ~/.cli-proxy-api/plugins/<GOOS>/<GOARCH>/
```

---

## 配套插件套件

| 插件 | 定位 | 仓库 |
| :--- | :--- | :--- |
| **Smart Auto Router** | 质量优先多家族智能路由、熔断冷却与指标监控 | [cpa-plugin-smart-auto-router](https://github.com/girayk/cpa-plugin-smart-auto-router) |
| **LLM Council** *（当前仓库）* | Karpathy 风格三阶段多模型委员会、辩论角色与预设 | [cpa-plugin-llm-council](https://github.com/girayk/cpa-plugin-llm-council) |
| **MCP Bridge** | 原生 Streamable HTTP MCP 服务端、回退对比与跨端交接 | [cpa-plugin-mcp](https://github.com/girayk/cpa-plugin-mcp) |

## 开源协议

基于 [MIT License](./LICENSE) 开源。
