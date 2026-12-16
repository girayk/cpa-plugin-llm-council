# cpa-plugin-llm-council

A native **CLIProxyAPI v8** dynamic library plugin implementing Andrej Karpathy's [LLM Council](https://github.com/karpathy/llm-council) 3-stage multi-model deliberation architecture — running completely **in-process** on your existing CLIProxyAPI port with **zero extra servers or ports**.

Select `council` (or `council-fast`) from any OpenAI, Anthropic, or Gemini-compatible client (such as **PI-Desktop**, Cursor, Claude Code, Codex CLI, OpenCode, or Open WebUI), and get a single synthesized answer produced by multiple frontier models deliberating and anonymously peer-reviewing each other.

---

## How It Works

```text
Client (PI-Desktop / IDE / CLI)  ──►  model: "council"
                                             │
                       ┌─────────────────────┴─────────────────────┐
                       ▼                     ▼                     ▼
               [Stage 1: Parallel First Opinions — Any 2+ Models from Your CPA Catalog]
                 Model A (e.g. Claude)   Model B (e.g. Gemini)   Model C (e.g. GPT/Codex)
                       └─────────────────────┬─────────────────────┘
                                             ▼
               [Stage 2: Parallel Anonymous Peer Review & Ranking]
                 Each model evaluates "Response A / B / C" blindly for bugs,
                 missed edge cases, and insight — then outputs FINAL RANKING.
                                             │
                                             ▼
               [Stage 3: Chairman Final Synthesis (Streamed)]
                 Chairman synthesizes Stage 1 answers + Stage 2 peer critiques
                 into ONE authoritative final answer (preserving client tools!).
```

---

## Features

* **No Hardcoded Models Required:** Works out-of-the-box with *any* user's CLIProxyAPI providers. If you leave `members` / `chairman` empty, the plugin automatically discovers up to 3 top chat models from distinct model families in your live CLIProxyAPI catalog (`host.auth.models`).
* **Built-In Visual Configuration Panel:** Pick your exact **Council Members**, **Chairman**, **Stage 2 Peer Review**, **Consensus Rank Footer**, and custom profiles right inside CLIProxyAPI's Management UI (**LLM Council** panel) with live model search, automatic Light/White/Dark theme sync with the host WebUI, and one-click hot-reload save.
* **Karpathy-Style Tabbed Deliberations Inspector:** Inspect every past council run in the same UI — switch tabs to read each model's Stage 1 opinion side-by-side and see the Stage 2 anonymous peer reviews and aggregate consensus ranking.
* **Two Default Profiles:**
  * `council`: Full 3-stage council (Stage 1 parallel opinions → Stage 2 anonymous peer review & ranking → Stage 3 Chairman synthesis).
  * `council-fast`: Fast 2-stage council (skips Stage 2 peer review for ~2x lower latency).
* **Agent & Tool-Calling Safe:**
  * Stage 1 members deliberate cleanly without conflicting tool executions, while Stage 3 Chairman keeps your client's original `tools` intact.
  * During multi-step tool-call loops (`tool` / `tool_result` / `function_call_output`), Stages 1–2 are automatically bypassed so follow-up tool turns go straight to the Chairman.
* **Streaming Safe:** Relies on CLIProxyAPI's native SSE keep-alive while Stages 1 & 2 run in parallel so clients never hit TTFB timeouts, then streams the Chairman's final response token-by-token.
* **Protocol Agnostic:** Works across OpenAI Chat Completions (`/v1/chat/completions`), OpenAI Responses (`/v1/responses`), Anthropic Messages (`/v1/messages`), and Gemini payloads.

---

## Installation

### Prerequisites
* **CLIProxyAPI v8+** with `plugins.enabled: true`
* **Go 1.24+** with CGO enabled (`clang` / `gcc`) when building from source

### Option 1: Prebuilt Release Binary
Download the library matching your OS and architecture from the [Releases](https://github.com/girayk/cpa-plugin-llm-council/releases) page and place it into:

```text
~/.cli-proxy-api/plugins/<GOOS>/<GOARCH>/
```

For example on Apple Silicon macOS:
`~/.cli-proxy-api/plugins/darwin/arm64/llm-council-v1.0.0.dylib`

### Option 2: Build & Install from Source

```bash
git clone https://github.com/girayk/cpa-plugin-llm-council.git
cd cpa-plugin-llm-council
make install-local
```

This compiles the native shared library (`llm-council-v1.0.0.dylib` on macOS, `.so` on Linux, `.dll` on Windows) and installs it directly into `~/.cli-proxy-api/plugins/<GOOS>/<GOARCH>/`.

### Enable in `~/.cli-proxy-api/config.yaml`

Minimal setup (uses live catalog auto-discovery until you pick models in the UI):

```yaml
plugins:
  enabled: true
  configs:
    llm-council:
      enabled: true
```

Then restart CLIProxyAPI (e.g., `brew services restart cliproxyapi` on macOS).

---

## Selecting Models in the Config Panel (Recommended)

Because every CLIProxyAPI user has different providers and model IDs, you can choose your exact models visually without editing YAML by hand:

1. Open your **CLIProxyAPI Management UI** and select **LLM Council** from the plugin menu (or open `/v0/resource/plugins/llm-council/config` on your CLIProxyAPI host).
2. Enter your CLIProxyAPI management key if prompted.
3. Under **Configuration**, search and check any 2+ models from your live CLIProxyAPI catalog as **Council Members**, and pick your **Chairman** model.
4. Click **Save to CLIProxyAPI** to persist directly into `config.yaml` and hot-reload (or click **Copy YAML** if you manage your config via Git/dotfiles).

---

## Manual YAML Configuration Reference

You can also define custom profiles directly in `~/.cli-proxy-api/config.yaml`:

```yaml
plugins:
  enabled: true
  configs:
    llm-council:
      enabled: true
      log_path: "/Users/you/.cli-proxy-api/llm-council-history.jsonl"
      profiles:
        - id: "council"
          description: "Full 3-stage LLM Council"
          members:
            - "claude-opus-4-6"
            - "gemini-2.5-pro"
            - "gpt-5.2"
          chairman: "claude-opus-4-6"
          enable_peer_review: true
          show_rank_footer: false
          context_length: 400000
          max_completion_tokens: 65536
          stage_max_tokens: 4096

        - id: "council-fast"
          description: "2-stage fast council (no peer review)"
          members:
            - "claude-sonnet-4-6"
            - "gemini-2.5-pro"
            - "gpt-5.2"
          chairman: "claude-opus-4-6"
          enable_peer_review: false
          show_rank_footer: false
          context_length: 400000
          max_completion_tokens: 65536
          stage_max_tokens: 3072

      member_fallbacks:
        claude-opus-4-6: ["claude-sonnet-4-6"]
        gemini-2.5-pro: ["gemini-2.5-flash"]
```

### Configuration Fields

| Field | Description | Default |
| :--- | :--- | :--- |
| `enabled` | Enable or disable the plugin | `true` |
| `log_path` | JSONL file storing full 3-stage transcripts (leave empty to disable disk logging) | `~/.cli-proxy-api/llm-council-history.jsonl` |
| `profiles[].id` | Virtual model name exposed in `/v1/models` | `council`, `council-fast` |
| `profiles[].members` | List of Stage 1 & Stage 2 model IDs (`[]` = auto-discover up to 3 distinct families from live catalog) | `[]` |
| `profiles[].chairman` | Stage 3 final synthesizer model ID (`""` = auto-pick first member) | `""` |
| `profiles[].enable_peer_review` | Run Stage 2 anonymous peer review & ranking | `true` (`council`), `false` (`council-fast`) |
| `profiles[].show_rank_footer` | Ask Chairman to append a compact 1-line consensus ranking footer | `false` |
| `profiles[].context_length` | Advertised context window metadata | `400000` |
| `profiles[].max_completion_tokens` | Advertised max output tokens metadata | `65536` |
| `profiles[].stage_max_tokens` | Max tokens per Stage 1 individual opinion | `4096` |
| `member_fallbacks` | Optional fallback model list when a configured member is not currently available | `{}` |

---

## Client Setup Tips (PI-Desktop & OpenAI Clients)

1. Refresh your model list in your client — `council` and `council-fast` will appear directly under your existing CLIProxyAPI provider.
2. In **PI-Desktop**, if your custom provider defaults unknown models to `128K`, edit `council` in provider settings and set:
   * **Context Window:** `400000`
   * **Max Output:** `65536`
   * **Capabilities:** enable `Images` and `PDF`; keep `Available for AI delegation` disabled so subagents don't trigger nested 7-call councils.

---

## Development & Testing

```bash
make test          # Run unit tests (auto-discovery, 3-stage, fast 2-stage, streaming, tool-loop, management API)
make build         # Compile shared library into dist/
make install-local # Build and copy into ~/.cli-proxy-api/plugins/<GOOS>/<GOARCH>/
```

---

## Credits & License

* Inspired by Andrej Karpathy's [llm-council](https://github.com/karpathy/llm-council).
* Built for [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) v8 native plugin ABI.
* Licensed under the [MIT License](LICENSE).
