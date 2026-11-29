package Briefing

import (
	"math"
	"strings"
	"time"
)

// Contributions to the deterministic score, retained with each candidate so
// the audit can distinguish a rule from a later email-model adjustment.
type Signals struct {
	Urgency      float64 `json:"urgency"`
	Importance   float64 `json:"importance"`
	Involvement  float64 `json:"involvement"`
	Deadline     float64 `json:"deadline"`
	Relationship float64 `json:"relationship"`
	Novelty      float64 `json:"novelty"`
}

func score(f *Fact, day time.Time) {
	f.ID = factID(*f)
	f.Reasons = []string{f.Kind}
	sig := Signals{}
	switch f.Kind {
	case "overdue":
		sig = Signals{Urgency: .4, Deadline: .4, Importance: .2}
	case "due_today":
		sig = Signals{Urgency: .35, Deadline: .37, Importance: .25}
	case "waiting_approval":
		sig = Signals{Urgency: .3, Importance: .2, Involvement: .45}
	case "blocked":
		sig = Signals{Urgency: .3, Importance: .3, Involvement: .3}
	case "meeting", "event_changed", "event_cancelled":
		sig = Signals{Deadline: .4, Involvement: .3, Importance: .1}
		if f.At >= midnight(day).AddDate(0, 0, 1).UnixMilli() && f.Kind == "meeting" {
			sig = Signals{Importance: .08}
		}
	case "progress", "completed":
		sig = Signals{Importance: .25, Novelty: .4}
	case "mail":
		if f.Bulk {
			f.Score = .2
			f.Signals = Signals{Novelty: .2}
			f.Reasons = append(f.Reasons, "automated_or_promotional")
			return
		}
		sig.Novelty = .25
		if f.Known {
			sig.Relationship = .18
			f.Reasons = append(f.Reasons, "known_contact")
		}
		if f.Started && !f.LastSent {
			sig.Involvement = .4
			f.Reasons = append(f.Reasons, "reply_in_your_thread")
			f.NeedsReply = true
		}
		v := strings.ToLower(f.Title + " " + f.Snippet)
		for _, word := range []string{"invoice", "quote", "quotation", "deadline", "due today"} {
			if strings.Contains(v, word) {
				if word == "due today" || word == "deadline" {
					sig.Deadline = .4
				} else {
					sig.Importance = .4
				}
				f.Reasons = append(f.Reasons, "work_keyword:"+word)
				break
			}
		}
		if strings.Contains(v, "?") && !f.LastSent {
			sig.Urgency = .1
			f.NeedsReply = true
			f.Reasons = append(f.Reasons, "question")
		}
		if f.LastSent {
			f.Reasons = append(f.Reasons, "already_replied")
		}
	default:
		if f.Source == "activity" {
			sig = Signals{Importance: .5, Novelty: .5}
			f.Reasons = append(f.Reasons, "recorded_activity")
		} else {
			sig.Importance = .08
		}
	}
	f.Signals = sig
	f.Score = min(1, math.Round((sig.Urgency+sig.Importance+sig.Deadline+sig.Involvement+sig.Relationship+sig.Novelty)*100)/100)
	if f.Source == "gmail" && f.LastSent {
		f.Score = min(.45, f.Score)
	}
}
