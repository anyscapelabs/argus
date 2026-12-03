---
{"id": "gmail", "name": "Gmail", "description": "Search, read threads, draft, reply, send, and label email in Gmail. Use whenever user mentions email, inbox, messages, threads, or replying.", "version": "1.0.0", "connectors": ["gmail"], "allowed_tools": [], "auto_enable": true, "min_app_version": "", "channel": "stable", "publisher": "argus"}
---

# Gmail Workflow

Gmail is provided through Composio. Live tools appear as `composio__<SLUG>` (for example `composio__GMAIL_FETCH_EMAILS`). The names here are examples, not an exhaustive list: call `search_tools` first to get the exact live tool name and input schema, then call `invoke_tool` with that name and an `arguments_json` object matching the schema.

Sending uses the dedicated `email_send` tool. It requires user approval in the app and returns a receipt stating whether the message was actually sent, failed, or could not be confirmed. If a Composio send tool (such as `composio__GMAIL_SEND_EMAIL`) appears in `search_tools`, still prefer `email_send`. Never claim an email was sent unless the `email_send` result confirms it; a created draft is not a sent email.

## Standard Chains

1. **Find & Read an Email / Thread**
   - Call `search_tools` with a query like "search Gmail messages" or "read Gmail thread".
   - Call `invoke_tool` with the matching tool (for example `composio__GMAIL_FETCH_EMAILS`) using Gmail search syntax such as `from:bob invoice`, `is:unread`, or `newer_than:7d`.
   - Take `threadId` / `messageId` from the result, then invoke the thread or message fetch tool (for example `composio__GMAIL_FETCH_MESSAGE_BY_THREAD_ID`) before summarizing or replying.

2. **Reply to an Existing Thread**
   - NEVER compose a brand-new email when the user asks to reply.
   - First run Chain 1 to get the `threadId`, original subject, and sender `From` address.
   - Use the Composio draft tool (for example `composio__GMAIL_CREATE_EMAIL_DRAFT`) with the `threadId` so the reply stays threaded. A draft is not sent; ask the user to review it.
   - `email_send` sends a new message and has no thread-id parameter. To keep a reply threaded, create the draft with the `threadId` and have the user send it from Gmail.

3. **Draft, Send, Label, Archive, or Trash**
   - Draft: use the Composio draft tool (for example `composio__GMAIL_CREATE_EMAIL_DRAFT`). The draft appears in Gmail's Drafts folder.
   - Send: call `email_send` with `to`, `subject`, and `body` (plus optional `cc` and `connection_id`). The user approves the send in the app; report only what the tool result says.
   - Labels: use the live label tools and modify tool (for example `composio__GMAIL_BATCH_MODIFY_MESSAGES` with `addLabelIds` / `removeLabelIds`). Resolve label ids with the label listing tool instead of guessing.
   - Archive: remove the `INBOX` label with `composio__GMAIL_BATCH_MODIFY_MESSAGES`; the message remains in All Mail.
   - Trash: use `composio__GMAIL_MOVE_TO_TRASH`. Trashing is reversible from Gmail's Trash for its retention window; permanent deletion is a different, destructive tool.

## Gotchas
- Always use the schema returned by `search_tools`; Composio parameter names vary (`threadId` vs `thread_id`, `q` vs `query`).
- Never expose raw message ids, thread ids, or tool names in your final reply to the user.
