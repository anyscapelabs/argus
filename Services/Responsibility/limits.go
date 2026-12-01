package Responsibility

import "github.com/anyscapelabs/argus/Services/Shared"

// Defaults for every guardrail, in one place. All limits are enforced in Go;
// none of them depends on the model obeying its prompt.
const (
	// Creation
	MinTitleLength      = 10 // reject vague titles under 10 chars
	MinGoalLength       = 10 // reject vague goals under 10 chars
	MaxOpenPerAgent     = 10 // cap on open responsibilities per agent
	MaxOpenPerAccount   = 50 // cap on open responsibilities per account
	DefaultDeadlineDays = 30 // deadline_at defaults to 30 days
	MaxDeadlineDays     = 90 // max 90 days

	// Scheduler and triggers
	MinGapMinutes         = 15 // minimum gap between runs; next_run_in_minutes clamped up
	MaxRunsPerDay         = 20 // runs per responsibility per day
	MaxConcurrentPerAgent = 1  // concurrent silent runs per agent (never while chat is busy)
	MaxConcurrentTotal    = 2  // concurrent silent runs across the app
	RunLeaseMinutes       = 5  // claim lease moving next_run_at forward
	SweepBatchSize        = 3  // at most 3 per sweep
	MaxSweepSleepSeconds  = 60
	EventDebounceSeconds  = 60 // 10 events in 1 min collapse into one wake
	MaxEventsPerMinute    = 10
	MaxTriggerBatch       = 25

	// Run execution (budget)
	RunTimeoutSeconds                  = 60 // context.WithTimeout(60s)
	MaxToolCallsPerRun                 = 15 // below the global 25
	MaxRoundsPerRun                    = 8
	MaxSpendPerRunUSD                  = 0.10
	MaxSpendPerResponsibilityPerDayUSD = 1.00
	MaxSpendPerAccountPerDayUSD        = 5.00
	ContextPackMaxTokens               = 8000 // cap on the context pack
	LastRunSummaries                   = 3    // last N run summaries in the pack

	// Failure and loop protection
	MaxConsecutiveFailures = 3 // 3 failed or no_report runs in a row -> blocked

	// Approvals
	ApprovalExpiryDays       = 7
	MaxBatchItemsPerApproval = 25 // at most 25 recipients or items per approval

	// Notifications
	MaxNoticesPerAgentPerHour = 5

	// Retention
	RetentionDays                 = 90
	KeepLastRunsPerResponsibility = 20
)

// FeatureFlagSetting is the legacy preference key; responsibilities are always on.
const FeatureFlagSetting = Shared.ResponsibilityFlag
