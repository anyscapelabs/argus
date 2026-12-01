package Briefing

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/mail"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// Only these projections cross the collection boundary. Raw connector replies,
// MIME bodies, tokens and model responses are never audit data.
type Link struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Agent string `json:"agent,omitempty"`
	URL   string `json:"url,omitempty"`
}
type Fact struct {
	ID         string   `json:"id"`
	Source     string   `json:"source"`
	Ref        string   `json:"ref"`
	Kind       string   `json:"kind"`
	Title      string   `json:"title"`
	Detail     string   `json:"detail,omitempty"`
	Snippet    string   `json:"quoted_snippet,omitempty"`
	Sender     string   `json:"sender,omitempty"`
	At         int64    `json:"at,omitempty"`
	Attendees  []string `json:"attendees,omitempty"`
	Bulk       bool     `json:"bulk,omitempty"`
	Started    bool     `json:"user_started,omitempty"`
	LastSent   bool     `json:"user_sent_last,omitempty"`
	Known      bool     `json:"known_contact,omitempty"`
	NeedsReply bool     `json:"requires_response,omitempty"`
	Link       Link     `json:"link"`
	Score      float64  `json:"score"`
	Signals    Signals  `json:"signals"`
	Reasons    []string `json:"reasons"`
	Included   bool     `json:"included"`
}
type Evidence struct {
	ID          string `json:"id"`
	Section     string `json:"section"`
	Headline    string `json:"headline"`
	Detail      string `json:"detail,omitempty"`
	Offer       string `json:"offer,omitempty"`
	Observation string `json:"observation,omitempty"`
	Alternative string `json:"alternate_headline,omitempty"`
}
type Snapshot struct {
	Since        int64               `json:"since"`
	Through      int64               `json:"through"`
	Unavailable  []string            `json:"unavailable"`
	Pack         []Evidence          `json:"pack"`
	Proof        map[string][]string `json:"proof"`
	Opening      string              `json:"opening"`
	HandledCount int                 `json:"handled_count"`
	Method       string              `json:"method"`
	EmptyPolicy  string              `json:"empty_policy,omitempty"`
}

func text(v any) string {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return string(b)
}
func clip(v string, n int) string {
	v = strings.Join(strings.Fields(v), " ")
	if len(v) <= n {
		return v
	}
	for n > 0 && !utf8.RuneStart(v[n]) {
		n--
	}
	return v[:n]
}
func factID(f Fact) string {
	h := sha256.Sum256([]byte(f.Source + "\x00" + f.Ref + "\x00" + f.Kind))
	return fmt.Sprintf("%x", h[:8])
}

var activityWords = map[string]struct{ verb, noun, outcome string }{
	"sent": {"sent", "email", "went out"}, "document": {"saved", "document", "saved"},
	"goal_done": {"finished", "goal", "finished"}, "routine_done": {"finished", "scheduled task", "finished"},
}

func quoted(v string, limit int) string { return "“" + clip(v, limit) + "”" }

func handledSentence(kind string, fs []Fact, idx []int) string {
	w := activityWords[kind]
	owned := !slices.ContainsFunc(idx, func(i int) bool { return fs[i].Link.Agent != "default" })
	if len(idx) == 1 {
		title := quoted(fs[idx[0]].Title, 72)
		if owned {
			return "I " + w.verb + " the " + w.noun + " " + title + "."
		}
		if kind == "sent" {
			return "The email " + title + " went out."
		}
		return "The " + w.noun + " " + title + " is " + w.outcome + "."
	}
	if owned {
		return fmt.Sprintf("I %s %d %ss.", w.verb, len(idx), w.noun)
	}
	if kind == "sent" {
		return fmt.Sprintf("%d emails went out.", len(idx))
	}
	return fmt.Sprintf("%d %ss are %s.", len(idx), w.noun, w.outcome)
}

// Use the same evidence-backed sentences whether the writer chooses the order
// or we're offline. In particular, another agent's receipt is never “I sent”.
func attentionEvidence(f Fact, suggestions bool) Evidence {
	title := quoted(f.Title, 120)
	e := Evidence{ID: f.ID, Section: "attention"}
	switch f.Kind {
	case "mail":
		from := clip(f.Sender, 55)
		if addr, err := mail.ParseAddress(f.Sender); err == nil && addr.Name != "" {
			from = clip(addr.Name, 55)
		}
		switch {
		case from == "":
			e.Headline = "You have an unread email about " + title + "."
		case f.Started && !f.LastSent:
			e.Headline = from + " replied in " + title + "."
		default:
			e.Headline = from + " wrote about " + title + "."
		}
		if f.Snippet != "" {
			e.Detail = quoted(f.Snippet, 100)
		}
		if suggestions && f.NeedsReply && !f.LastSent {
			e.Offer, e.Observation = "draft_reply", "I can draft a reply to "+title+" for you."
		}
	case "waiting_approval":
		e.Headline = title + " is waiting for your approval."
	case "blocked":
		e.Headline = title + " needs your input before work can continue."
	case "due_today":
		e.Headline = title + " is due today."
	case "overdue":
		e.Headline = "The deadline for " + title + " has passed."
		if suggestions {
			e.Offer, e.Observation = "follow_up", "I can put together a follow-up on "+title+"."
		}
	case "completed":
		e.Headline = title + " is done."
	case "progress":
		e.Headline = "On " + title + ", " + clip(f.Detail, 140)
	case "event_cancelled":
		e.Headline = title + " was cancelled."
	case "meeting", "event_changed":
		when, attendees, _ := strings.Cut(strings.TrimPrefix(f.Detail, "Updated: "), " · ")
		e.Headline = title + " is on your calendar"
		if f.Kind == "event_changed" {
			e.Headline = "Your calendar was updated for " + title
		}
		if when == "All day" {
			e.Headline += " as an all-day event"
		} else if when != "" {
			e.Headline += " for " + when
		}
		if attendees != "" {
			e.Headline += " with " + clip(attendees, 100)
		}
		e.Headline += "."
		if suggestions && f.Kind == "meeting" {
			e.Offer, e.Observation = "create_responsibility", "I can help you prepare for "+title+"."
		}
	default:
		e.Headline, e.Detail = title, clip(f.Detail, 140)
	}
	return e
}

func makePack(fs []Fact, p Preferences, snap *Snapshot) {
	sort.SliceStable(fs, func(i, j int) bool {
		if fs[i].Score != fs[j].Score {
			return fs[i].Score > fs[j].Score
		}
		return fs[i].ID < fs[j].ID
	})
	snap.Proof = map[string][]string{}
	groups := map[string][]int{}
	add := func(e Evidence, idx []int) bool {
		candidate := append(slices.Clone(snap.Pack), e)
		if len(text(candidate)) > packBytes {
			return false
		}
		snap.Pack = candidate
		for _, i := range idx {
			fs[i].Included = true
			snap.Proof[e.ID] = append(snap.Proof[e.ID], fs[i].ID)
		}
		return true
	}
	for i, f := range fs {
		if f.Source == "activity" && !slices.Contains(f.Reasons, "already_shown") {
			if _, ok := activityWords[f.Kind]; ok {
				groups[f.Kind] = append(groups[f.Kind], i)
			}
		}
	}
	for _, k := range []string{"sent", "document", "goal_done", "routine_done"} {
		idx := groups[k]
		n := len(idx)
		if n == 0 {
			continue
		}
		line := handledSentence(k, fs, idx)
		if add(Evidence{ID: "a_" + k, Section: "handled", Headline: line}, idx) {
			snap.HandledCount += n
		}
	}
	count := 0
	for i, f := range fs {
		if count >= maxAttention {
			break
		}
		if f.Source == "activity" || f.Score < keepScore {
			continue
		}
		e := attentionEvidence(f, slices.Contains(p.Sources, "suggestions"))
		if add(e, []int{i}) {
			count++
		}
	}
}
