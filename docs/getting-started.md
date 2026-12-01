# Getting started

This page gets a new contributor from clone to a running app. For day-to-day
workflows (bindings, packaging, server mode, conventions), see the
[development guide](development.md).

## Prerequisites

- **Go** 1.25+ (check `go.mod` for the exact toolchain)
- **Node.js** 24+ and npm
- **Wails v3 CLI**: <https://v3.wails.io/>
- (Linux) the usual desktop/webkit build dependencies for Wails

## Install and run

```sh
# install frontend dependencies
cd frontend && npm install
cd ..

# run the app with hot reload
wails3 dev -config ./build/config.yml -port 9245

# or via Task
task dev
```

## Sign in

1. Select **Sign in** in Argus. The app opens the Gateway console in your browser.
2. Sign in or create an account, verify your email, and approve the code shown on your desktop.
3. Choose **Return to Argus**, or switch back yourself. The desktop finishes sign-in even when your browser cannot open `argus://` links.

Argus keeps its own session in the OS keyring and caches verified entitlements for offline use. Existing installations with a saved API key can continue using it. To use a different gateway for development, see [configuration](reference/configuration.md).

## Build and test

```sh
# production build
wails3 build        # or: task build

# both test suites (Go + frontend Vitest)
task test
```

Frontend tests alone: `task test:frontend` or `cd frontend && npm test`.

## Repo orientation

| Directory | What it is |
|---|---|
| `frontend/` | React 18 + TypeScript UI; `frontend/bindings/` holds generated Wails bindings (do not hand-edit) |
| `Services/` | Backend domain services (chat, account, permissions, MCP, browser, scheduler, artifacts, uploads, skills, ...) |
| `Storage/` | SQLite database, migrations, persistence helpers |
| `Provider/`, `Catalog/`, `Router/`, `Protocol/` | Provider overlay, catalog, routing, model protocol adapters |
| `Keyring/` | OS keyring access |
| `build/`, `Taskfile.yml` | Wails/platform build configuration and tasks |

## What to read next

1. [Architecture overview](concepts/architecture.md) — how the pieces fit.
2. [Chat pipeline](concepts/chat-pipeline.md) — the core workflow.
3. [Features](reference/features.md) — what each service does and where it lives.
4. [Development guide](development.md) — bindings regeneration, testing, conventions.
