# Argus Code

**Argus Code** is a Claude-Code-style agentic coding CLI written in Go. Single binary `argus`, offline-capable, **bring-your-own-key**, with **Ollama** local-model support, persistent sessions, project memory, **GitHub** integration, graduated autonomy (**plan / build / auto**), and a preference-tracking **Relevance** feature.

> Secrets live only in `.env` (see `.env.example`). Providers are configured in `providers.json`. Nothing secret is logged, persisted, or committed.

## Build

```sh
go build -o argus ./cmd/argus
# or: make build
```

Requires Go 1.26+. Optional: `git`, `gh`, `rg`, `gitleaks`, Ollama.

## Quick start

```sh
cp .env.example .env            # fill in your keys
cp providers.example.json providers.json   # or ~/.argus/providers.json

argus                           # interactive, Claude-Code-like TUI
argus "fix the failing test"    # one-shot
argus -p "summarize this repo"  # headless print mode
argus --mode plan               # read-only planning
argus --mode auto               # autonomous (safeguards still apply)
argus --resume                  # resume last session   (also: --continue, /sessions, /resume)
argus --model anthropic/claude-sonnet-4-6
```

## Providers (BYOK) — `providers.json`

```json
{
  "version": 1,
  "default_model": "anthropic/claude-sonnet-4-6",
  "strict_env_secrets": true,
  "models": [
    { "id": "claude-sonnet-4-6", "provider": "anthropic", "api_key": "${ANTHROPIC_API_KEY}" },
    { "id": "gpt-5.2", "provider": "openai", "api_key": "${OPENAI_API_KEY}" },
    { "id": "llama3.1", "provider": "ollama", "api_key": "", "base_url": "http://127.0.0.1:11434/v1" }
  ]
}
```

`api_key` may be a `${ENV}` reference (recommended) or `api_key_env`; the secret itself lives in `.env`. See `providers.example.json`. `ARGUS_PROVIDERS_CONFIG` overrides the path. Search order: `ARGUS_PROVIDERS_CONFIG` → `.argus/providers.json` → `providers.json` → `~/.argus/providers.json`.

### Ollama (local models)

Run `ollama serve`, `ollama pull llama3.1`, then add `{ "id": "llama3.1", "provider": "ollama", "api_key": "" }`. Base `http://127.0.0.1:11434`, OpenAI-compatible `/v1`, native `/api/tags` discovery. `OLLAMA_HOST` overrides. No key needed locally. Tool-calling requires a tool-capable model.

## Modes

- **`/plan`** — read-only; research + produce a plan; no edits/push.
- **`/build`** — make changes with permission; diffs; verification. (default)
- **`/auto`** — autonomous; no per-action prompts, but deny-first rules, protected paths, no force-push, no secret exfil, budgets, checkpoints, push off unless `--auto-push`. Shift+Tab cycles.

## Slash commands

Sessions: `/sessions` (alias `/history`) · `/resume` · `/fork` · `/rename` · `/clear` · `/compact` · `/context` · `/export` · `/rewind` (`/undo`,`/checkpoint`) · `/session`
Modes: `/plan` · `/build` · `/auto` · `/mode`
Context: `/init` · `/memory` · `/add-dir` · `/context`
Relevance: `/relevance [list|add|forget|pin|unpin|mute|unmute|clear|export|off|on|score]` (alias `/remember`)
Model: `/models` · `/providers` · `/login github` · `/cost`
Git/GitHub: `/git` · `/diff` · `/commit` · `/push` · `/pr` · `/sync`
Safety: `/permissions` · `/sandbox` · `/config` · `/status` · `/doctor`
Misc: `/help` · `/version` · `/quit`
Custom: markdown in `.argus/commands/*.md` + `~/.argus/commands`, `$ARGUMENTS`.
Prefixes: `!cmd` shell · `@file` mention · `/` command.

See `docs/`. 
