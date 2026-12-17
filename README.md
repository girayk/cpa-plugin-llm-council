<div align="center">
  <img src="./logo.png" width="128" height="128" alt="LLM Council Logo" />
  <h1>LLM Council</h1>
  <p><strong>Karpathy-style 3-stage multi-model deliberation plugin for CLIProxyAPI v8</strong></p>
  <p>Parallel opinions, anonymous peer review, debate personas, consensus short-circuit, and streamed Chairman synthesis — completely in-process with zero extra servers or ports.</p>

  <p>
    <a href="https://github.com/girayk/cpa-plugin-llm-council/releases"><img src="https://img.shields.io/github/v/release/girayk/cpa-plugin-llm-council?style=flat-square&color=fbbf24" alt="Release" /></a>
    <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-a78bfa?style=flat-square" alt="License: MIT" /></a>
    <img src="https://img.shields.io/badge/CLIProxyAPI-v8%20native-0f172a?style=flat-square" alt="CLIProxyAPI v8" />
    <img src="https://img.shields.io/badge/platforms-macOS%20%7C%20Linux%20%7C%20Windows%20(amd64%20%2F%20arm64)-334155?style=flat-square" alt="Platforms" />
  </p>

  <p>
    <strong>English</strong> · <a href="./README.zh-CN.md">简体中文</a>
  </p>
  <p>
    <a href="#features">Features</a> ·
    <a href="#how-it-works">How It Works</a> ·
    <a href="#virtual-models--presets">Presets</a> ·
    <a href="#installation">Installation</a> ·
    <a href="#configuration">Configuration</a> ·
    <a href="#companion-suite">Companion Suite</a>
  </p>
</div>

---

Inspired by Andrej Karpathy's [llm-council](https://github.com/karpathy/llm-council). Select `council`, `council-fast`, `council-review`, `council-arch`, or `council-quick` from **PI-Desktop**, Cursor, Claude Code, Codex CLI, OpenCode, or any OpenAI / Anthropic / Gemini client.

## Features

| Capability | Details |
| :--- | :--- |
| **Zero Hardcoded Models** | Automatically discovers up to 3 strong chat models from distinct families in your live CLIProxyAPI catalog (`host.auth.models`) whenever `members` / `chairman` are left empty. |
| **Per-Member Timeouts & Quorum** | Independent `context.WithTimeout` deadlines (`stage1_timeout_seconds`, `stage2_timeout_seconds`) so one slow or failing member never stalls the council. Proceeds whenever at least `min_quorum` Stage 1 responses succeed (clamped to member count). Stage 2 runs only with Stage 1 survivors. |
| **Role-Assigned Debate Mode** | Toggle `debate_mode` to give Stage 1 members distinct personas (built-in: *Architect*, *Security & Edge-Case Critic*, *Pragmatic Engineer*, *Performance & Reliability Reviewer*, or fully custom `roles`) while keeping Stage 2 peer review anonymized. |
| **Consensus Short-Circuit** | Enable `consensus_skip_stage2` to bypass Stage 2 with zero extra LLM calls whenever the **minimum** pairwise unigram+bigram TF cosine similarity across Stage 1 responses meets `consensus_threshold` (default `0.72`). A single dissenting member prevents skipping Stage 2. |
| **Custom Chairman Prompt & Language Lock** | Append custom synthesis instructions (`chairman_prompt`) and lock Stage 3 output to any language (`output_language`) while keeping code identifiers intact. |
| **Reusable Virtual Model Presets** | Includes `council-review`, `council-arch`, and `council-quick` (inheriting your active members/chairman when omitted), plus full add/edit/delete support in the **Presets** tab. |
| **Tabbed Deliberations Inspector** | Embedded dashboard in CLIProxyAPI's Management UI with **Configuration**, **Presets**, and **Deliberations Inspector** tabs — side-by-side Stage 1 opinions, role & latency pills, timeout/failure badges, consensus skip badges, Stage 2 anonymous rankings, and Light/White/Dark theme sync. |
| **Agent & Streaming Safe** | Stage 1 runs cleanly without tool conflicts; Stage 3 preserves your client's `tools` and streams token-by-token. Multi-step tool-call loops automatically bypass Stages 1–2 and route straight to the Chairman. |

---

## How It Works

```mermaid
flowchart TD
    Q["Client → model: council / council-review / ..."] --> S1["Stage 1: Parallel First Opinions (optional Debate Personas)"]
    S1 --> QG{"min_quorum met?"}
    QG -->|"No"| ERR["Return 504 / 502 with per-member summary"]
    QG -->|"Yes"| CS{"consensus_skip_stage2 & min similarity ≥ threshold?"}
    CS -->|"Yes (or fast mode)"| S3["Stage 3: Chairman Final Synthesis (Streamed)"]
    CS -->|"No"| S2["Stage 2: Anonymous Peer Review & Ranking (survivors only)"]
    S2 --> S3
    S3 --> OUT["Single Authoritative Answer (tools preserved)"]
```

---

## Virtual Models & Presets

| Model ID | Stages | Debate Mode | Notes |
| :--- | :--- | :--- | :--- |
| `council` | 3-stage | Optional | Default full council (Stage 1 → Stage 2 → Stage 3) |
| `council-fast` | 2-stage | Optional | Skips Stage 2 peer review (~2× lower latency) |
| `council-review` | 3-stage | Enabled | Built-in preset focused on bugs, security, edge cases & maintainability |
| `council-arch` | 3-stage | Enabled | Built-in preset focused on architecture trade-offs, scalability & risks |
| `council-quick` | 2-stage | Optional | Built-in preset using up to 2 active members for a concise verdict |

*All built-in presets inherit your configured `council` members/chairman unless overridden, and you can add unlimited custom presets in the **Presets** tab.*

---

## Installation

### Prerequisites
- **CLIProxyAPI v8+** with `plugins.enabled: true`
- **Go 1.24+** with CGO enabled (`clang` / `gcc`) when building from source

### Option 1: CLIProxyAPI Plugins Store
Search for **LLM Council** (`llm-council`) in the official [CLIProxyAPI Plugins Store](https://github.com/router-for-me/CLIProxyAPI-Plugins-Store) and install it with one click.

### Option 2: Prebuilt Release Binary
Download the archive matching your OS and architecture from [Releases](https://github.com/girayk/cpa-plugin-llm-council/releases) (all 6 platforms published with `checksums.txt`: `darwin`, `linux`, `windows` × `amd64`, `arm64`), extract the shared library, and place it into:

```text
~/.cli-proxy-api/plugins/<GOOS>/<GOARCH>/
```

For example on Apple Silicon macOS:
```text
~/.cli-proxy-api/plugins/darwin/arm64/llm-council-v1.1.0.dylib
```

### Option 3: Build & Install from Source

```bash
git clone https://github.com/girayk/cpa-plugin-llm-council.git
cd cpa-plugin-llm-council
make install-local
```

### Enable in `~/.cli-proxy-api/config.yaml`

Minimal setup (auto-discovers from your live catalog until you pick models in the UI):

```yaml
plugins:
  enabled: true
  configs:
    llm-council:
      enabled: true
```

Restart CLIProxyAPI (e.g. `brew services restart cliproxyapi` on macOS).

---

## Configuration

### Visual Panel (Recommended)
1. Open the **CLIProxyAPI Management UI** → **LLM Council** (or visit `/v0/resource/plugins/llm-council/config`).
2. Enter your management key if prompted.
3. Under **Configuration**, search and check any 2+ **Council Members**, select your **Chairman**, and tune **Smarter Deliberation** controls (timeouts, quorum, consensus skip, Debate Mode roles, custom chairman prompt, output language).
4. Click **Save to CLIProxyAPI** to persist and hot-reload (or **Copy YAML**).

### Configuration Fields

| Field | Description | Default |
| :--- | :--- | :--- |
| `enabled` | Enable or disable the plugin | `true` |
| `log_path` | JSONL file storing deliberation transcripts (empty disables disk logging) | `~/.cli-proxy-api/llm-council-history.jsonl` |
| `profiles[].id` | Virtual model ID exposed in `/v1/models` | `council`, `council-fast` |
| `profiles[].members` | Stage 1 & 2 model IDs (`[]` = auto-discover up to 3 distinct families) | `[]` |
| `profiles[].chairman` | Stage 3 synthesizer model ID (`""` = first member) | `""` |
| `profiles[].enable_peer_review` | Run Stage 2 anonymous peer review & ranking | `true` / `false` |
| `profiles[].show_rank_footer` | Append a compact 1-line consensus ranking footer | `false` |
| `profiles[].stage_max_tokens` | Max tokens per Stage 1 opinion | `4096` |
| `stage1_timeout_seconds` | Per-member timeout in seconds for Stage 1 (`0` = none) | `60` |
| `stage2_timeout_seconds` | Per-member timeout in seconds for Stage 2 (`0` = none) | `45` |
| `min_quorum` | Minimum successful Stage 1 responses required (clamped to member count) | `2` |
| `debate_mode` | Assign distinct persona roles to Stage 1 members | `false` |
| `roles` | Custom `{name, instruction}` personas (uses 4 built-in roles when empty) | `[]` |
| `chairman_prompt` | Optional custom synthesis instruction appended to Stage 3 | `""` |
| `output_language` | Optional output language lock for Stage 3 (empty = match user) | `""` |
| `consensus_skip_stage2` | Skip Stage 2 when Stage 1 responses reach `consensus_threshold` | `false` |
| `consensus_threshold` | Min pairwise unigram+bigram TF cosine similarity (`0.30`–`0.99`) | `0.72` |
| `presets` | Virtual model preset overrides | `council-review`, `council-arch`, `council-quick` |
| `member_fallbacks` | Optional fallback list per configured member | `{}` |

### Client Tips (PI-Desktop)
In provider settings, if unknown models default to `128K`, set **Context Window** to `400000`, **Max Output** to `65536`, enable `Images` and `PDF`, and keep `Available for AI delegation` disabled so subagents don't trigger nested councils.

---

## Development

```bash
make test          # Run unit tests
make build         # Compile shared library into dist/
make install-local # Build and install into ~/.cli-proxy-api/plugins/<GOOS>/<GOARCH>/
```

---

## Companion Suite

| Plugin | Role | Repository |
| :--- | :--- | :--- |
| **Smart Auto Router** | Quality-first multi-family router, cooldown circuit breaker & metrics | [cpa-plugin-smart-auto-router](https://github.com/girayk/cpa-plugin-smart-auto-router) |
| **LLM Council** *(this repo)* | Karpathy-style 3-stage multi-model deliberation, debate roles & presets | [cpa-plugin-llm-council](https://github.com/girayk/cpa-plugin-llm-council) |
| **MCP Bridge** | Native Streamable HTTP MCP server with fallback, compare & session handoffs | [cpa-plugin-mcp](https://github.com/girayk/cpa-plugin-mcp) |

## License

Licensed under the [MIT License](./LICENSE).
