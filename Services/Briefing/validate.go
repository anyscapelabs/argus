package Briefing

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

type Line struct {
	FactIDs  []string `json:"fact_ids"`
	Headline string   `json:"headline,omitempty"`
	Detail   string   `json:"detail,omitempty"`
	Line     string   `json:"line,omitempty"`
	Offer    string   `json:"offer,omitempty"`
}
type Content struct {
	Opening     string   `json:"opening"`
	Attention   []Line   `json:"attention"`
	Handled     []Line   `json:"handled"`
	Noticed     []Line   `json:"noticed"`
	Empty       string   `json:"empty,omitempty"`
	SourceNotes []string `json:"source_notes,omitempty"`
}

// The structured content is the audit trail. Only these validated sentences
// become a chat message; IDs, scores and candidates never enter the transcript.
func conversation(c Content) string {
	var paragraphs []string
	add := func(v string) {
		if v = strings.TrimSpace(v); v != "" {
			paragraphs = append(paragraphs, v)
		}
	}
	add(c.Opening)
	for _, line := range c.Attention {
		add(line.Headline + " " + line.Detail)
	}
	for _, section := range [][]Line{c.Handled, c.Noticed} {
		var sentences []string
		for _, line := range section {
			sentences = append(sentences, line.Line)
		}
		add(strings.Join(sentences, " "))
	}
	add(c.Empty)
	add(strings.Join(c.SourceNotes, " "))
	return strings.Join(paragraphs, "\n\n")
}

func fixedCopy(s Snapshot) (string, []string) {
	var notes []string
	for _, source := range s.Unavailable {
		label := map[string]string{"calendar": "your calendar", "gmail": "Gmail", "responsibilities": "your responsibilities", "activity": "your activity"}[source]
		notes = append(notes, "Couldn't reach "+label+".")
	}
	empty := ""
	if len(s.Pack) == 0 && s.EmptyPolicy != "skip" {
		empty = "Nothing urgent today."
		if len(notes) > 0 {
			empty = "Nothing urgent in the sources I could check."
		}
	}
	return empty, notes
}

func template(s Snapshot) Content {
	c := Content{Opening: s.Opening}
	c.Empty, c.SourceNotes = fixedCopy(s)
	for _, f := range s.Pack {
		ids := []string{f.ID}
		if f.Section == "handled" {
			c.Handled = append(c.Handled, Line{FactIDs: ids, Line: f.Headline})
			continue
		}
		c.Attention = append(c.Attention, Line{FactIDs: ids, Headline: f.Headline, Detail: f.Detail})
		if f.Offer != "" && len(c.Noticed) < maxNoticed {
			c.Noticed = append(c.Noticed, Line{FactIDs: ids, Line: f.Observation, Offer: f.Offer})
		}
	}
	return c
}
func decode(raw string, v any) error {
	if len(raw) > 32000 || !json.Valid([]byte(raw)) {
		return errors.New("invalid JSON")
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

// A name/number regex cannot distinguish “invoice paid” from “invoice unpaid”.
// Use complete verified phrases. Group facts carry their actual constituent
// IDs in the snapshot; no free-text or cross-fact splicing can invent a claim.
func validate(s Snapshot, c Content) error {
	bad := errors.New("briefing does not match cited evidence")
	empty, notes := fixedCopy(s)
	if c.Empty != empty || !slices.Equal(c.SourceNotes, notes) {
		return bad
	}
	opening := strings.ToLower(strings.TrimSpace(c.Opening))
	if opening == "" || strings.Contains(opening, "review") || strings.Contains(opening, "briefing") || strings.Contains(opening, "checked") || (s.Opening == firstOpening && c.Opening != firstOpening) || len(c.Attention) > maxAttention || len(c.Handled) > maxHandled || len(c.Noticed) > maxNoticed {
		return bad
	}
	by := map[string]Evidence{}
	for _, f := range s.Pack {
		by[f.ID] = f
	}
	seen := map[string]bool{}
	offers := map[string]bool{}
	for _, section := range []struct {
		name  string
		lines []Line
	}{{"attention", c.Attention}, {"handled", c.Handled}, {"noticed", c.Noticed}} {
		for _, l := range section.lines {
			if len(l.FactIDs) != 1 {
				return bad
			}
			id := l.FactIDs[0]
			f, ok := by[id]
			if !ok || len(s.Proof[id]) == 0 {
				return bad
			}
			if section.name == "noticed" {
				if offers[id] || f.Offer == "" || l.Offer != f.Offer || l.Line != f.Observation || l.Headline != "" || l.Detail != "" {
					return bad
				}
				offers[id] = true
				continue
			}
			if seen[id] || f.Section != section.name || l.Offer != "" {
				return bad
			}
			seen[id] = true
			if section.name == "handled" {
				if l.Line != f.Headline || l.Headline != "" || l.Detail != "" {
					return bad
				}
			} else if (l.Headline != f.Headline && (f.Alternative == "" || l.Headline != f.Alternative)) || l.Detail != f.Detail || l.Line != "" {
				return bad
			}
		}
	}
	if len(seen) != len(by) {
		return bad
	}
	return nil
}
