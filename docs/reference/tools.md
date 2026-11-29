# Tools reference

Catalog of the built-in tools the agent can call, as defined by the
`tooldefs_*.go` files in `Services/Chat` and dispatched by `Services/Chat/tool_dispatch.go`.
MCP tools are not listed here; they are discovered per connection and exposed
through the MCP gateway (see [MCP and integrations](../guides/mcp-integrations.md)).

Tool access is checked against [permissions](../concepts/security.md) before
side effects occur. Sensitive tools require a permission grant or interactive
approval; unattended runs (scheduled wakes) hold the action and leave an
actionable message instead of waiting for approval nobody can give.

## Files and terminal

| Tool | What it does | Permission |
|---|---|---|
| `execute_command` | Runs one shell command on the user's machine with `/bin/sh`, with an optional timeout (1–300s, default 60). | `execute_command` family |
| `read_file` | Reads one text file, paged by lines; returns content plus total line count. | `file_access` |
| `write_file` | Creates or replaces a text file (up to 1 MB), creating parent folders; supports append mode. | `file_access` |
| `edit_file` | Replaces exact `old_text` with `new_text` atomically, with a required match count. | `file_access` |
| `grep_files` | Searches files under one folder for a Go regular expression, with an optional filename glob. | `file_access` |

## Web and browser

| Tool | What it does | Permission |
|---|---|---|
| `web_search` | Searches the public web through the Anyscape Gateway when the plan allows, with free SearXNG fallback; returns titles, URLs, snippets. | plan-dependent |
| `browser` | Drives a real browser by its accessibility tree (open, read, click, fill, press, scroll, find, tabs, JS, profile import); each call returns an accessibility snapshot. | `browser_use`; sensitive actions also hit `browser_action` |

## Memory

| Tool | What it does |
|---|---|
| `remember` | Saves a durable memory item for the agent. |
| `forget` | Deletes a memory item. |
| `recall_memories` | Reads back stored memories for context. |
| `save_agent_note` | Saves an agent-private note (part of the `memory_items` system). |

## Scheduling

| Tool | What it does |
|---|---|
| `schedule_reminder` | Creates a one-time reminder the app fires even if the chat is closed. |
| `create_routine` | Creates a recurring routine (see [scheduler guide](../guides/scheduler.md)). |
| `list_scheduled` | Lists the agent's scheduled tasks. |
| `cancel_scheduled` | Cancels a scheduled task. |

## Responsibilities

Available when [Responsibilities](../guides/responsibilities.md) is enabled.

| Tool | Where it runs | What it does |
|---|---|---|
| `create_responsibility`, `update_responsibility` | Interactive chat | Create or edit this agent’s goal, criteria, and triggers. A suggestion starts as a draft. |
| `list_responsibilities` | Interactive chat or silent run | List this agent’s open goals. |
| `save_artifact` | Silent run | Save a validated Markdown result and return its `artifact:<id>` evidence reference. |
| `report_run` | Silent run | Propose progress, waiting, a block, or completion. The backend validates evidence and the target before applying the report. |
| `request_approval` | Silent run | End the run with an exact `email_send` draft for user review. Only the approval card can authorize the send. |

## Documents and artifacts

| Tool | What it does |
|---|---|
| `write_artifact` | Saves or extends a document or slide deck in the `artifacts` store; the artifact card is the only delivery surface for documents (see [chat pipeline](../concepts/chat-pipeline.md)). |
| `create_slides` | Creates a slide deck artifact. |

## Conversation and self

| Tool | What it does |
|---|---|
| `ask_user` | Pauses the run to ask the user a question; refused in unattended contexts. |
| `set_agent_name` | Saves the display name the user chose for the agent; refused in unattended contexts. |
| `conversation_read` | Reads conversation history (search/list with pagination). |
| `list_messages` | Lists messages, including other threads where permitted. |
| `delete_message` | Deletes a message. |
| `get_time_and_location` | Returns current time and the user's location context. |
| `install_skill` | Installs/enables a skill (permission-gated via `skill_install`). |
| `read_skill` | Loads a skill's instructions progressively (progressive disclosure). |

## Agents and delegation (multi-agent)

| Tool | What it does |
|---|---|
| `list_agents` | Lists the other agents on the device. |
| `message_agent` | Sends a message to another agent/thread (delegation via `agent_messages`). |
| `reply` | Replies within a delegated thread. |
| `set_my_role` | Sets the agent's role. |

## MCP gateway

| Tool | What it does |
|---|---|
| `connect_mcp` | Starts a connect/bind flow for an MCP integration. |
| `search_tools` | Discovers MCP tools available to the agent, so schemas are loaded progressively rather than attached wholesale. |
| `invoke_tool` | Invokes a discovered MCP tool (subject to access tiers). |
| `gmail__create_draft` / `send_email` / `create_draft` | Examples of connector-specific tools exposed through the gateway. |

## Notes for contributors

- Tool definitions live in `tooldefs_*.go` (schema) and `tool_*.go` /
  `*_tool.go` (handlers); a handler is reached from `runTool` via a single
  dispatch line — keep `runTool` a router.
- Tool results are persisted as `tool_round` message rows; handlers must not
  write chat rows themselves (see [chat pipeline](../concepts/chat-pipeline.md)).
- If you add a tool that mutates state, decides whether it belongs in a
  permission family and update `Services/Permission` accordingly.
