package Shared

// RouterProviderID is the single provider id in the desktop app. All model
// traffic goes through the argus-router (OpenAI-compat endpoint) using the
// user's asp_live service-account key. See Provider/overlay.json.
const (
	RouterProviderID   = "argus-router"
	RouterAutoModelID  = "argus/auto"
	RouterAutoModelRef = RouterProviderID + "/" + RouterAutoModelID
)

const (
	EventCatalogUpdated      = "catalog:updated"
	EventSkillsUpdated       = "skills:updated"
	EventProvidersChanged    = "providers:changed"
	EventSlotsChanged        = "slots:changed"
	EventSelectionsChanged   = "selections:changed"
	EventModelStream         = "model:stream"
	EventStreamCancelled     = "model:stream_cancelled"
	EventChatMessage         = "chat:message"
	EventChatTyping          = "chat:typing"
	EventChatRunFinished     = "chat:run_finished"
	EventChatRunStarted      = "chat:run_started"
	EventChatPhase           = "chat:phase"
	EventPermissionRequested = "permission:requested"
	EventPermissionResolved  = "permission:resolved"
	EventMCPConnectRequested = "mcp:connect:requested"
	EventMCPConnectResolved  = "mcp:connect:resolved"
	EventMCPConnectStatus    = "mcp:connect:status"
	EventIntegrationsChanged = "integrations:changed"
	// EventAccountAuthenticated fires after a desktop session is verified, so
	// services that need the account credential can attach to the live router.
	EventAccountAuthenticated = "account:authenticated"
	EventActivity             = "agent:activity"
	// EventScheduleUpdated fires whenever scheduled_tasks changes — the agent
	// created or cancelled one, or the engine advanced, retired or paused it —
	// so the routines panel redraws from the database instead of polling.
	EventScheduleUpdated = "schedule:updated"
	// EventTakeoverRequested fires when the agent (or a captcha detection)
	// offers the user the browser window. EventTakeoverStatus carries every
	// later step of that card's life — the user taking over, finishing, or
	// declining — so the card redraws from events like the permission one.
	EventTakeoverRequested = "browser:takeover:requested"
	EventTakeoverStatus    = "browser:takeover:status"
	// EventBrowserFrame carries one base64 JPEG frame of the live browser view;
	// EventBrowserStream marks whether the stream is on. They exist only while
	// the user is driving, so the card shows motion without polling.
	EventBrowserFrame  = "browser:screencast:frame"
	EventBrowserStream = "browser:screencast:state"
	// EventArtifactUpdated fires whenever artifacts changes: the agent wrote or
	// extended a document, or one was deleted. The Artifacts panel refetches on
	// it, so a report appears the moment it is stored rather than on remount.
	EventArtifactUpdated  = "artifact:updated"
	EventAskUserRequested = "ask_user:requested"
	EventAskUserResolved  = "ask_user:resolved"
	// action:requested carries the draft an agent wants to send (the approval
	// itself rides permission:requested); action:status carries every later
	// transition of that action's life.
	EventActionRequested = "action:requested"
	EventActionStatus    = "action:status"
	// EventUpdatesAvailable fires when the background update checker finds a
	// build newer than the running one, so an open "This App" page offers the
	// Update button without the user pressing "Check for update" first.
	EventUpdatesAvailable = "updates:available"
	// Responsibility Engine events. responsibility:updated is silent panel
	// invalidation; run_started/run_finished drive the tray dot only; only
	// chat:message with kind responsibility_notice reaches chat (3 notices).
	EventResponsibilityUpdated     = "responsibility:updated"
	EventBriefingUpdated           = "briefing:updated"
	EventBriefingClock             = "briefing:clock"
	EventResponsibilityFlag        = "responsibility:setting"
	ResponsibilityFlag             = "responsibilities_enabled"
	EventResponsibilityRunStarted  = "responsibility:run_started"
	EventResponsibilityRunFinished = "responsibility:run_finished"
	// Cross-service wake-ups.
	// Proactive surfaces (organizer, inbox, learned routines, smart
	// reminders) propose first. proposed fires when a card is queued; resolved
	// fires when it is applied, dismissed or undone.
	EventSettingsChanged    = "settings:changed"
	EventProactiveProposed  = "proactive:proposed"
	EventProactiveResolved  = "proactive:resolved"
	EventUserReplied        = "user.replied"
	EventMCPConnected       = "mcp.connected"
	EventApprovalResolved   = "approval.resolved"
	EventGmailEmailReceived = "gmail.email_received"
)

const (
	AvailabilityAvailable  = "available"
	AvailabilityUnverified = "unverified"
	AvailabilityLiveOnly   = "live_only"
	AvailabilityCustom     = "custom"
)

const (
	SlotMain     = "main"
	SlotCheap    = "cheap"
	SlotFallback = "fallback"
)

var SlotNames = []string{SlotMain, SlotCheap, SlotFallback}

const (
	StatusOK                    = "ok"
	StatusProviderNotConfigured = "provider_not_configured"
	StatusModelNotInCatalog     = "model_not_in_catalog"
	StatusUnset                 = "unset"
)
