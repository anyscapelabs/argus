// Package Briefing prepares an evidence-backed morning message for the
// default agent's conversation, without starting a chat run.
package Briefing

import "time"

const (
	manualLimit    = 3
	catchUpHour    = 14
	offlineGrace   = 2 * time.Hour
	sourceTimeout  = 15 * time.Second
	collectTimeout = 45 * time.Second
	maxEmails      = 50
	maxEvents      = 30
	maxActivity    = 100
	keepScore      = .6
	maxAttention   = 7
	maxHandled     = 6
	maxNoticed     = 2
	maxInput       = 4000 // conservative UTF-8 byte upper bound on text tokens
	maxOutput      = 800
	dailyUSD       = .05
	retentionDays  = 90
)
