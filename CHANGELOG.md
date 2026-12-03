# Releases 0.1.3 – 0.1.7

_All work landed since V0.1.2. Each feature shipped in the version listed under Release split._

## Proactive assistant

Argus now has a propose-first layer for background work. Nothing is applied without an explicit approval unless the user turns on that surface's auto switch, and every applied action records how to undo itself.

### Proactive Queue

- New `Proactive` service: durable proposals with `proposed`, `applied`, `dismissed`, `undone` and `failed` states.
- Bound queue APIs: list, approve, dismiss and undo. Approve runs the registered applier once and stores its inverse; undo reverses an applied action.
- Proposals surface as in-chat notices as well as cards in the Assistant settings page.
- New `proactive_actions` table (migration 29) and tenant purge coverage.

### File Organizer

- New `Organizer` service watches a configurable root with `fsnotify`, waits for writes to settle, and proposes a destination by file category.
- Approving a move is reversible with one undo; the auto switch applies moves directly while still recording the inverse.
- Watcher is idempotent and starts/stops when the setting changes.

### Zero-Inbox Agent

- New `Inbox` service reads Gmail metadata through Composio and proposes archive, trash, label and draft actions.
- It never sends mail, never permanently deletes, and leaves ambiguous messages alone.
- Rules run first; the model is only asked when the rules are unsure. Seen proposals are tracked in observations so the same mail is not proposed twice.
- 30-minute background loop, a first pass shortly after launch, and an on-demand "Check now" action.

### Learned Routines and Smart Reminders

- New `Routines` service mines the last 28 days of local history for repeated work (at least three occurrences on two different dates) and proposes a routine.
- It also reads recent assistant commitments and proposes a reminder when the assistant promised follow-up.
- Approving a proposal creates a responsibility through `Responsibility.CreateProposed`, so the user's approval is the authorization and no interactive turn is needed.
- Six-hour background loop plus on-demand checks.

### Assistant Settings Page

- New **Assistant** tab with switches for file organizing, inbox triage, learned routines and smart reminders.
- Parent/child switches are disabled while the parent is off, and a pending-proposal queue with approve, dismiss and undo is shown in the same page.
- Settings changes are emitted live on `settings:changed`; Inbox and Routines react immediately instead of waiting for a restart or the next timer.
- New Wails bindings for the Assistant, Inbox and Routines surfaces.

## Context management

Long chats keep their context while replaying far fewer tokens.

### Rolling Conversation Summary

- New `conversation_summaries` table (migration 30), one compact summary per agent and thread.
- After a turn, the cheap model slot folds messages that fell outside the replay window into the summary. A deterministic fallback covers a failed model call.
- Summary writes are monotonic, so a racing older summary can never move the covered point backwards.
- The summary is injected into the system prompt as "Earlier in this conversation" and its token cost is subtracted from the replay budget.

### Wider Replay Window

- The replayed window now allows up to 40 messages instead of 16; the existing token budget remains the primary limit, so small-context models still get a short window.

### Stronger `conversation_read`

- Searches both message text and stored blocks, so tool calls and tool results are findable.
- New `after_seq` and `before_seq` filters and an `include_tool_output` switch.
- Snippet and full-read rendering are bounded by total character budgets; block-only rows render short previews instead of raw tool JSON.

### In-Run Compaction

- Oversized assistant prose from older rounds of a long run is elided to its opening while tool blocks and recent messages are untouched.

## Self-healing agent harness

### Learned Guardrails and Recoveries

- New `Learning` package turns a stalled run into a compact guardrail, and a retry that succeeded into a recovery lesson, both derived from run metrics without an extra model call.
- Guardrails expire after 30 days without reinforcement and are pruned hourly.
- New tables for guardrails and recoveries (migration 28), plus `failing_tools` on `agent_run_metrics`.

### In-Band Steering

- The agent loop counts tool failures per run. From the second failure it injects a plain steer telling the model to change arguments, change tools, or ask the user instead of resending the same call.
- Successful retries record a `recovery`, and failure-derived lessons are appended to the next run's prompt.

### Reflect Tool

- New `reflect` tool lets an interactive agent save a reusable situation/approach/outcome/rule playbook note after a multi-step task or tricky recovery.
- The system prompts point agents at `reflect` and at the automatically injected lessons.

## Google connectors are Composio-only

The desktop app no longer ships or asks for a Google OAuth client.

- The integration catalog forces every Google connector to Composio mode and collapses duplicate ids/slugs (`google-calendar` and `googlecalendar` describe one app).
- Removed Google OAuth client plumbing from the MCP service, build configuration, `.env.example`, CI secrets, release docs and the build-config generator.
- Fixed Composio toolkit slug resolution (`googlecalendar`, `googledrive`, `googledocs`, `googlesheets`, `googletasks`, `googleslides`).
- Gmail/Calendar skill documents now describe the Composio tool model (`search_tools` → `composio__<SLUG>`) and `read_skill` unlocks Composio-projected tools instead of claiming the connector is not connected.
- Daily briefing reads Gmail and Calendar through Composio when connected, with the native MCP reader kept as a fallback. Connected sources now include Composio connections.
- Gmail sends go through `GMAIL_SEND_EMAIL` when the mailbox is Composio-managed; an ambiguous transport error is recorded as `unknown` instead of claiming failure, and the user is asked to check Sent.
- Responsibility Gmail triggers drain Composio events (`GMAIL_NEW_GMAIL_MESSAGE`) through the router instead of polling a device-held token.
- New Composio event/trigger APIs and a per-account cursor.

## Browser autonomy and live view

### `browser_task`

- New opt-in tool hands a whole goal to the bundled browser-use sidecar when the deterministic browser verbs are too rigid.
- The sidecar is a separate process with a one-time approval per run, a five-minute timeout, an empty environment and router credentials passed over stdin.
- The tool is only advertised when the sidecar binary is present, so builds without it stay correct.

### Live Handover Frames

- The takeover card can now show a live JPEG stream (`Page.startScreencast`) while the user is driving, instead of a still screenshot.
- New `StartBrowserStream` / `StopBrowserStream` APIs, `browser:screencast:*` events and frontend frame handling. Frames are acknowledged so Chrome keeps streaming.

### Sidecar Packaging

- New `build/browser` PyInstaller project and a separate `browser-sidecar` workflow that uploads per-OS artifacts without blocking the desktop release.
- macOS packaging copies `argus-browser` into the app bundle when present.

## Automatic updates

- New idle-aware auto-updater: after a check finds a release it installs in the background once no chat turn or browser takeover is active, polling every 15 seconds for up to 30 minutes.
- New **Install updates automatically** switch on the Updates page and the `updates.auto` setting (default on).
- The updater never restarts under a live run.

## Briefing reliability

- A missed briefing is no longer skipped as "past cutoff": it waits for connectivity and is generated and delivered when the app is back online, even hours later.
- Tests updated to cover late catch-up and the offline-wait path.

## Scheduler and responsibility ergonomics

- `get_time_and_location` now prints a "Unix ms now" anchor so models stop computing epoch values by hand.
- Clearer tool-schema and validation messages for `deadline_at`, schedule `freq`, and `time`, including the difference between interval schedules and clock-time schedules.

## Release and platform

- `build/stamp-version.sh` now stamps the git tag into the app version, macOS/iOS plists, Windows version resources and MSIX manifests, Linux `nfpm.yaml`, and the frontend workspace packages, so release metadata cannot drift.
- Added an iOS `main_stub.go` so `go build ./...` and `go vet ./...` stay green off-device.
- Removed the now-unused Google secret entries from the release documentation; iOS and desktop version metadata refreshed.

## Release split

- **0.1.3 (2026-12-03)** — Composio-only Google sign-in, briefing Composio reads and catch-up, email-send proxy, skills/`read_skill`, release-secret cleanup, tag-driven version stamping, iOS stub.
- **0.1.4 (2026-12-03)** — Proactive assistant: queue, organizer, inbox, routines/reminders, Assistant settings page.
- **0.1.5 (2026-12-03)** — Context management and self-healing harness: rolling summaries, wider replay, `conversation_read`, in-run compaction, guardrails/recoveries, `reflect`.
- **0.1.6 (2026-12-03)** — Browser autonomy and live handover frames, sidecar packaging.
- **0.1.7 (2026-12-03)** — Automatic updates, scheduler and responsibility ergonomics, release polish.

---

# V0.1.2 - 2026-12-01

V0.1.2 is a major feature release that introduces browser-based device sign-in, agent acknowledgment reactions, iMessage-style reaction clouds, and immediate Composio tool exposure after connection.

### Browser Device Sign-In (Device Authorization Flow)

The desktop app no longer requires pasting a service-account key. On first launch you see a single **Sign in** button. Clicking it opens the Anyscape Gateway console in your browser. After you sign in (or create an account and verify your email), you approve the device code shown in Argus. The console redirects back to the desktop app, which receives a Better Auth session. The entire flow is resilient to the macOS second-instance URL bug — if the deep link is lost, the desktop polls the gateway and recovers automatically. The old service-account key paste flow still works for existing installations until you sign in.

### Agent Acknowledgment Reactions

Agents can now acknowledge user messages that don't need a full reply (thanks, confirmations, quick jokes) by calling the new `react_to_message` tool with a single emoji. The reaction appears on the user's message, the turn ends without a text reply, and the chat history stays clean. The tool is only offered in interactive user runs (not scheduled, delegated, or unattended runs) and only when the user's message truly needs no reply.

### iMessage-Style Reaction Clouds

Reactions now render as iMessage-style floating clouds beside the message bubble instead of as small badges on the bubble. The cloud reserves its own space in the layout so it never overlays message text. The cloud uses a softer grey background, a subtle white outline, a deeper drop shadow, and a subtle tail pointing at the bubble. Works for both user reactions to agent messages and agent reactions to user messages.

### Immediate Composio Tool Exposure After Connection

Previously, connecting a new Composio toolkit required a cache expiry (up to 24 hours) before new tools appeared in `search_tools`. Now, after you approve the device link in the console, the gateway immediately invalidates its tool cache and warm-loads the fresh tool list. The desktop also emits an `account:authenticated` event that triggers the MCP service to re-attach the Composio session. Tools are available in `search_tools` and the system prompt within seconds.

### Composio Slug Fix

Fixed the toolkit slug sent to Composio's link endpoint. The desktop now sends the catalog slug (`googlecalendar`) instead of the human label (`Google Calendar`), which previously caused a 404/502 from the Composio gateway. Verified working for `gmail`, `googlecalendar`, `googlesheets`, `googledrive`, `googledocs`, `googletasks`, `googleslides`, `slack`.

### Better Auth Session Integration

The desktop now stores Better Auth sessions in the OS keyring instead of service-account API keys. Sessions are preferred over API keys for all gateway calls (Bearer token). API keys (`asp_live_*`) are kept as a fallback for existing installations. Session cookies are not required; Bearer tokens work for all gateway endpoints including `/v1/account/entitlements`, `/v1/models`, `/v1/chat/completions`, and `/v1/search`.

### Cloud Reaction UI

Reactions now render as iMessage-style floating clouds beside message bubbles instead of small badges on the bubbles. The cloud uses a softer grey background, subtle white outline, deeper drop shadow, and a subtle tail pointing at the message bubble. The cloud reserves its own space in the flex layout so it never overlaps message text. Works for both user and agent reactions.

### System Prompt Composio Connected State

The system prompt now correctly shows Composio integrations as "connected" even though they share a single manager connection. The PromptBlock queries the SQLite connection table for active Composio sessions and displays them as connected in the system prompt.

### Sign-In Page Redesign

Removed the "Create one" link and the Onboarding paste-key page. The Sign In page now shows only a **Sign in** button that triggers the device authorization flow. The "Create account" link is available on the console login page if the user doesn't have an account.

### New Files

- `Services/Account/device.go` – Device authorization flow implementation
- `Services/Account/device_test.go` – Tests for device flow
- `Services/Chat/tool_reaction.go` – `react_to_message` tool runner
- `Services/Chat/tooldefs_reaction.go` – `react_to_message` tool definition
- `Services/Chat/tool_reaction.go` – Tool runner
- `Services/MCPConnect/service_test.go` – Unit test for composioToolkit
- `frontend/src/domains/account/useDeviceSignIn.ts` – Device flow hook
- `frontend/src/components/chat/ReactionPicker.tsx` – ReactionCloud component
- `apps/dashboard/src/app/auth/desktop/page.tsx` – Device approval page
- `apps/dashboard/src/domains/auth/device.ts` – Device API helpers
- `Services/Chat/tooldefs_reaction.go` – Tool definition
- `Services/Chat/reactions.go` – `setUserMessageReaction` internal API
- `Services/MCPConnect/service_test.go` – composioToolkit test

### Fixed

- `google_calendar` slug now correctly maps to Composio's `googlecalendar`
- Composio 502 errors from invalid slug mapping (human label vs slug)
- Cloud reaction visibility (larger, brighter, stronger shadow, better offset)
- Reaction clouds no longer float over message text (they now reserve layout space)
- PromptBlock now correctly shows Composio integrations as connected
- Composio cache invalidated and warmed on new connection
- Session token preferred over API key for gateway calls

### Responsibility Engine

The Responsibility system lets you define multi-step goals with time-based triggers, event-based triggers, and chains of actions. Responsibilities run as background agents that can schedule themselves, wait for events (email arrival, calendar events, file changes, webhooks), and execute multi-step workflows using the agent's tools. Features include:

- **Goal-like persistence** – Responsibilities survive app restarts and can span days/weeks.
- **Event triggers** – Gmail watcher, calendar events, file system changes, webhooks, and scheduled times.
- **Chain reactions** – One responsibility can create another, forming multi-step workflows.
- **Approval gates** – Critical actions require explicit confirmation via the approval card before execution.
- **State machine** – Each responsibility runs through a deterministic state machine (pending → running → waiting → completed/failed) with full audit trail.
- **Replay & recovery** – Interrupted responsibilities resume from their last checkpoint; failed steps can be retried or rolled back.
- **Debounce & deduplication** – Duplicate events within a configurable window are merged.
- **Worker pool** – Background worker pool processes responsibilities concurrently with configurable concurrency limits.

### Daily Briefing

The Daily Briefing delivers a personalized morning summary that combines:

- **Calendar** – Upcoming meetings with prep notes and travel time.
- **Email** – Unread Gmail messages prioritized by sender importance.
- **Tasks** – Due/overdue tasks from connected task managers (Todoist, Linear, etc.).
- **Responsibilities** – Active responsibilities and their next steps.
- **Weather & commute** – Local conditions and travel time to first meeting.
- **News & feeds** – Optional RSS/Atom feeds and Hacker News highlights.

Briefings are generated by a dedicated agent run each morning, rendered as an artifact (Markdown → PDF/slide deck), and delivered via notification or email. Templates are configurable per user.

### Code Execution Tool

A new `code` tool lets agents execute code in a sandboxed environment (Python, JavaScript, TypeScript, Go, Rust). The tool supports:

- **Language detection** – Auto-detects language from file extension or shebang.
- **Dependency management** – Auto-installs packages from `requirements.txt`, `package.json`, `Cargo.toml`, `go.mod`, `pyproject.toml`.
- **Artifact output** – Files written to the working directory are automatically uploaded as artifacts.
- **Time/memory limits** – Configurable CPU/time/memory limits per execution.
- **Streaming output** – Stdout/stderr streamed back to the chat in real time.

### Code Search Tool

New `search_code` tool lets agents search the user's codebase using ripgrep with regex, file-type filters, and context lines. Results include file paths, line numbers, and context snippets.

### Artifact Improvements

- **Slide deck export** – Artifacts can be exported as PowerPoint (.pptx) with theme support.
- **Document versioning** – Each save creates a new version; diff view available in the artifact viewer.
- **Front-matter support** – Markdown front-matter (title, author, date, tags) parsed and displayed in the artifact viewer.

### Scheduler & Wake System

- **Cron-like schedules** – Natural language schedule parsing ("every Monday at 9am", "first Friday of the month").
- **Catch-up logic** – Missed runs due to sleep/offline are caught up on wake with configurable grace period.
- **Timezone awareness** – Schedules respect the user's IANA timezone; DST transitions handled correctly.

### Live Voice Improvements

- **Reduced latency** – Optimized WebSocket framing and Opus encoding.
- **Interruption handling** – User can interrupt at any time; model stops generating and listens.
- **Voice activity detection** – Better VAD reduces false triggers.
- **Transcript persistence** – Full voice transcripts saved as chat artifacts.

### Notifications

- **Native notifications** – System tray / notification center integration on all platforms.
- **Action buttons** – Notifications can include "Reply", "Dismiss", "Open" actions that deep-link into the app.
- **Do-not-disturb** – Respects OS DND mode; queues notifications for later.

### Search & Web Improvements

- **Brave Search integration** – Fallback to Brave when primary search fails.
- **Result caching** – 5-minute cache for identical queries reduces API calls.
- **Source citations** – Web search results include source URLs and snippets in tool output.

### Updated

- `CHANGELOG.md` – Added this entry

---

# V0.1.1 - 2026-11-25

V0.1.1 is a polish and reliability release on top of the initial launch. It makes stopping a reply read as a deliberate stop, keeps thinking state alive while you move around the app or leave it in the tray, adds unread counters and recency ordering to the agent list, and fixes the Windows installer packaging so releases ship the real signed installer.

### Stopped Streams Are No Longer Shown as Errors

Stopping a streaming reply now shows a calm "Streaming stopped by you." notice instead of "An error has occurred. Try again later". Text that had already streamed stays visible in the reply instead of being replaced by the error notice, and the distinction is preserved in stored history so it still reads correctly after reload.

### Thinking State Survives Navigation and the Tray

The thinking indicator and active run state are now held in a shared Zustand store rather than in the chat page's local state. Moving from chat to settings and back, switching agents, or leaving Argus running in the system tray no longer drops the live run state or its event listeners. A per-agent run ID is exposed through the status API, so returning to a chat reattaches to an in-flight run and the Stop control keeps working. Events from other agents are tracked too, so their indicators settle correctly when their runs finish.

### Unread Message Counters

When an agent finishes a reply while you are in another agent's chat or in settings, its row in the agent list now shows an accent-colored unread counter below the timestamp. Counts survive restarts, clear as soon as you open that agent, and are ignored for runs you stopped yourself.

### Recent-First Agent List With Clearer Times

The agent list is now ordered by the time of the last message rather than by name or creation order, so the agent you spoke to most recently is at the top. Pinned agents still stay in front. Timestamps read naturally: the clock time for today, "Yesterday" for the previous day, the weekday within the last week, a month and day beyond that, and a full numeric date beyond a year.

### Wider Agent Replies

Agent reply bubbles can now use up to 85% of the conversation column, up from 70%, giving longer answers and wide tables more room to breathe.

### Windows Installer Packaging

Windows release builds now put NSIS on the PATH and call `makensis` directly against the already signed executable, instead of going through a task that rebuilds and replaces it with an unsigned binary. Packaging failures no longer pass silently: a missing installer or one too small to contain the app fails the release, and the WebView2 bootstrapper in the build directory is never collected as the installer.

# V0.1.0 - 2026-11-25

Argus V0.1.0 is the initial release of Argus, a desktop AI agent app for Mac, Windows, and Linux. This release brings the core Argus experience together in one app, with secure account pairing, persistent agent conversations, built-in tools, integrations, and desktop-native workflows.

### Account Pairing and Secure Access

Argus connects to your workspace through a service account key that you paste during sign-in. The key is verified against the Anyscape Gateway and stored in the operating system keyring, while entitlements are cached locally so Argus can continue working within a supported offline grace period. Signing out clears pairing state, and pairing a different account isolates account-scoped local data to prevent cross-account leakage.

### Persistent Chat with Streaming Agent Runs

Chat is the main workspace in Argus, where conversations with agents persist across sessions and reload with history. Assistant responses stream in real time, with visible run activity as the agent thinks, uses tools, and completes work. You can stop an active run, react to messages, and continue conversations with full context preserved in durable local chat history.

### Built-in Agent Tools

Argus agents can take action through built-in tools for everyday work, including reading and editing files, running terminal commands, searching the web, inspecting time and location, and working with conversation history. These tools let the agent move beyond text responses and complete practical tasks directly inside your desktop workflow, with tool results captured as part of the conversation.

### Permissions and Safety Approvals

Sensitive actions in Argus are protected by permission controls. You can set global defaults and per-agent overrides for areas such as terminal commands, file access, browser actions, and skill installation, choosing whether Argus should ask, allow, or block an action. When approval is needed during chat, Argus presents a clear permission prompt, and unattended background runs hold actions that require attention instead of silently proceeding.

### Integrations and MCP Connectors

Argus supports MCP integrations so agents can connect to external services and tools. From the Integrations experience, you can connect accounts, manage bindings per agent, choose access tiers, reconnect or disconnect services, and add custom MCP servers. When an agent needs an integration during a task, Argus can prompt you to connect it and make the newly available tools usable in chat.

### Browser Automation with Takeover

Argus includes an Argus-managed browser that agents can use to navigate pages, read content, click, fill forms, manage tabs, and gather information from the web. For sensitive steps such as logins, CAPTCHAs, or confirmations, Argus hands control back to you through a takeover flow so you can complete the action safely before the agent continues.

### Scheduled Routines and Reminders

You can schedule one-time reminders or recurring routines that run as durable background work. Argus stores scheduled tasks locally, catches up missed work when appropriate, and runs due tasks as unattended wakes that can notify you of outcomes. If a scheduled run needs permission, Argus holds the action and leaves an actionable notice so you can continue it interactively.

### Artifacts, Documents, and Slide Decks

Argus can create artifacts such as documents and slide decks as persistent deliverables from chat. Artifacts open in a dedicated viewer, keep their own versioned history, and can be exported in supported formats, including document exports and PowerPoint slide deck exports. This makes agent output easier to review, reuse, and share outside the conversation.

### File Uploads and Attachments

Chat supports file attachments so you can bring documents and images into the conversation. Argus validates uploads, stores them locally, extracts document text for agent reasoning, and shows attachment previews where appropriate. Attachments remain part of the conversation context, allowing agents to work with the files you provide.

### Memory, Personalization, and Skills

Argus can remember durable preferences and useful context, recall them when relevant, and forget them when needed. It also supports skills, which provide specialized instructions and workflows that agents can discover, read, and install with permission. Together, memory and skills help Argus adapt to how you work while keeping sensitive capability changes visible and controlled.

### Voice Interactions

Argus includes voice capabilities for live interactions inside the desktop app. You can start voice sessions from chat, see live voice state in the interface, and keep voice call records as part of the conversation history. This gives you a hands-free way to interact with Argus while preserving the context of the interaction.

### Desktop Experience and App Updates

The initial release delivers a native desktop experience with settings for appearance, notifications, browser behavior, permissions, usage, profile, billing, and updates. Argus can run in the background from the system tray, keep active work alive when the window is closed, and support launch-at-login background startup. The Updates screen lets you check for new versions and install available updates when they are ready.
