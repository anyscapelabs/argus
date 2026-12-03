---
{"id": "google-calendar", "name": "Google Calendar", "description": "List calendars, check availability, create, update, or cancel calendar events and meetings.", "version": "1.0.0", "connectors": ["google-calendar"], "allowed_tools": [], "auto_enable": true, "min_app_version": "", "channel": "stable", "publisher": "argus"}
---

# Google Calendar Workflow

Google Calendar is provided through Composio. Live tools appear as `composio__<SLUG>` (for example `composio__GOOGLECALENDAR_EVENTS_LIST` and `composio__GOOGLECALENDAR_CREATE_EVENT`). These are examples, not an exhaustive list: call `search_tools` first to get the exact live tool name and input schema, then call `invoke_tool` with that name and an `arguments_json` object matching the schema.

## Standard Chains
1. **Check Clock & Timezone First**: Call `get_time_and_location` before resolving relative dates ("tomorrow", "next Friday", "this afternoon").
2. **List / Check Availability**: Call `search_tools` for "list calendar events", then `invoke_tool` the matching tool (for example `composio__GOOGLECALENDAR_EVENTS_LIST`) with `calendarId: "primary"` and RFC3339 `timeMin` / `timeMax` bounds.
3. **Create Event**: Call `search_tools` for "create calendar event", then `invoke_tool` the matching tool (for example `composio__GOOGLECALENDAR_CREATE_EVENT`) with `calendarId: "primary"`, `summary`, and `start` / `end` using the shape the live schema requires.
4. **Update / Delete Event**: First list events in the target window to obtain the exact event id, then invoke the update or delete tool returned by `search_tools` with that id.

## Gotchas
- Use the live schema from `search_tools`: Composio may expect `start` / `end` as objects with `dateTime` and `timeZone` for timed events, or `date` for all-day events.
- Include the user's timezone explicitly (`timeZone` or an RFC3339 offset such as `2026-11-13T15:00:00+02:00`); never pass a bare date for a timed meeting.
- Attendees and notifications depend on the account's permissions and the tool's attendee / `sendUpdates` fields; confirm with the live schema and do not promise that invitations were delivered.
