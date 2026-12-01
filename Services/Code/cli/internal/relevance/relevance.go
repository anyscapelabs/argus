package relevance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"argus-code/internal/secrets"
)

const Version = 1

var Categories = []string{"style", "tooling", "workflow", "testing", "naming", "verbosity", "safety", "architecture", "other"}

type Preference struct {
	ID         string   `json:"id"`
	Text       string   `json:"text"`
	Category   string   `json:"category"`
	Scope      string   `json:"scope"`
	Source     string   `json:"source"`
	Confidence float64  `json:"confidence"`
	Pinned     bool     `json:"pinned"`
	Muted      bool     `json:"muted"`
	Weight     float64  `json:"weight"`
	Evidence   []string `json:"evidence,omitempty"`
	CreatedAt  string   `json:"created_at"`
	UpdatedAt  string   `json:"updated_at"`
	LastSeenAt string   `json:"last_seen_at,omitempty"`
	Revisions  []string `json:"revisions,omitempty"`
}

type Store struct {
	Workspace   string
	enabled     bool
	global      []Preference
	project     []Preference
	globalPath  string
	projectPath string
}

func Open(workspace string) *Store {
	home := secrets.ArgusHome()
	_ = os.MkdirAll(home, 0o755)
	_ = os.MkdirAll(filepath.Join(workspace, ".argus"), 0o755)
	s := &Store{
		Workspace:   workspace,
		enabled:     true,
		globalPath:  filepath.Join(home, "relevance.json"),
		projectPath: filepath.Join(workspace, ".argus", "relevance.json"),
	}
	s.load()
	return s
}

func (s *Store) load() {
	s.global = readPrefs(s.globalPath)
	s.project = readPrefs(s.projectPath)
}

func readPrefs(path string) []Preference {
	var out []Preference
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

func (s *Store) save() error {
	if err := writePrefs(s.globalPath, s.global); err != nil {
		return err
	}
	return writePrefs(s.projectPath, s.project)
}

func writePrefs(path string, prefs []Preference) error {
	data, _ := json.MarshalIndent(prefs, "", "  ")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func (s *Store) Enabled() bool     { return s.enabled }
func (s *Store) SetEnabled(v bool) { s.enabled = v }

func (s *Store) AddPreference(text, category, scope, source string) error {
	return s.Add(text, category, scope, source, "")
}

func (s *Store) Add(text, category, scope, source, evidence string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if secrets.ContainsSecret(text) {
		return errSecret
	}
	if category == "" || !validCategory(category) {
		category = "other"
	}
	if scope == "" {
		scope = "project"
	}
	if source == "" {
		source = "explicit"
	}
	list := s.listFor(scope)
	norm := normalize(text)
	for i := range *list {
		if normalize((*list)[i].Text) == norm {
			(*list)[i].LastSeenAt = now()
			(*list)[i].UpdatedAt = now()
			if evidence != "" {
				(*list)[i].Evidence = append((*list)[i].Evidence, evidence)
			}
			s.save()
			return nil
		}
	}
	p := Preference{
		ID: newID(), Text: text, Category: category, Scope: scope, Source: source,
		Confidence: confidenceFor(source), Weight: 1.0,
		CreatedAt: now(), UpdatedAt: now(), LastSeenAt: now(),
	}
	if evidence != "" {
		p.Evidence = []string{evidence}
	}
	if scope == "global" {
		s.global = append(s.global, p)
	} else {
		s.project = append(s.project, p)
	}
	return s.save()
}

func (s *Store) listFor(scope string) *[]Preference {
	if scope == "global" {
		return &s.global
	}
	return &s.project
}

func (s *Store) ListPreferences() []Preference { return s.All() }

func (s *Store) All() []Preference {
	out := append([]Preference{}, s.global...)
	out = append(out, s.project...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		return out[i].LastSeenAt > out[j].LastSeenAt
	})
	return out
}

func (s *Store) Forget(id string) error {
	s.global = removeByID(s.global, id)
	s.project = removeByID(s.project, id)
	return s.save()
}

func removeByID(list []Preference, id string) []Preference {
	out := list[:0]
	for _, p := range list {
		if p.ID != id {
			out = append(out, p)
		}
	}
	return out
}

func (s *Store) SetPinned(id string, pinned bool) error {
	return s.mutate(id, func(p *Preference) { p.Pinned = pinned })
}
func (s *Store) SetMuted(id string, muted bool) error {
	return s.mutate(id, func(p *Preference) { p.Muted = muted })
}

func (s *Store) mutate(id string, fn func(*Preference)) error {
	for i := range s.global {
		if s.global[i].ID == id {
			fn(&s.global[i])
		}
	}
	for i := range s.project {
		if s.project[i].ID == id {
			fn(&s.project[i])
		}
	}
	return s.save()
}

func (s *Store) Clear(scope string) error {
	if scope == "" || scope == "global" {
		s.global = nil
	}
	if scope == "" || scope == "project" {
		s.project = nil
	}
	return s.save()
}

func (s *Store) Export() ([]byte, error) { return json.MarshalIndent(s.All(), "", "  ") }

func (s *Store) SystemBlock() string {
	if !s.enabled {
		return ""
	}
	prefs := s.All()
	var b strings.Builder
	count := 0
	for _, p := range prefs {
		if p.Muted {
			continue
		}
		b.WriteString("- [" + p.Category + "] " + p.Text)
		if p.Pinned {
			b.WriteString(" (pinned)")
		}
		b.WriteString("\n")
		count++
		if count >= 40 {
			break
		}
	}
	if count == 0 {
		return ""
	}
	return strings.TrimRight(b.String(), "\n")
}

func (s *Store) Score(query string, prefs []Preference) []Scored {
	var out []Scored
	q := strings.ToLower(query)
	for _, p := range prefs {
		if p.Muted {
			continue
		}
		score := p.Confidence + p.Weight
		if p.Pinned {
			score += 2
		}
		switch p.Source {
		case "explicit":
			score += 1
		case "correction":
			score += 1.5
		}
		text := strings.ToLower(p.Text)
		for _, tok := range strings.Fields(q) {
			if len(tok) > 2 && strings.Contains(text, tok) {
				score += 0.5
			}
		}
		out = append(out, Scored{Preference: p, Score: score})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}

type Scored struct {
	Preference Preference
	Score      float64
}

func CaptureFromUserText(text, scope string) []Preference {
	var out []Preference
	lower := strings.ToLower(text)
	triggers := []struct {
		phrase string
		cat    string
	}{
		{"always ", "workflow"}, {"never ", "safety"}, {"i prefer ", "style"}, {"prefer ", "style"},
		{"don't use ", "tooling"}, {"do not use ", "tooling"}, {"we use ", "tooling"},
		{"make sure ", "workflow"}, {"remember ", "other"}, {"from now on ", "workflow"},
	}
	for _, tr := range triggers {
		if strings.Contains(lower, tr.phrase) {
			out = append(out, Preference{Text: strings.TrimSpace(text), Category: tr.cat, Scope: scope, Source: "inferred", Confidence: 0.5})
			break
		}
	}
	return out
}

func validCategory(c string) bool {
	for _, x := range Categories {
		if x == c {
			return true
		}
	}
	return false
}

func confidenceFor(source string) float64 {
	switch source {
	case "explicit":
		return 1.0
	case "correction":
		return 0.95
	case "permission":
		return 0.8
	default:
		return 0.5
	}
}

func normalize(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
func now() string               { return time.Now().UTC().Format(time.RFC3339) }
func newID() string {
	return "pref_" + time.Now().UTC().Format("20060102") + "_" + randHex(4)
}

func randHex(n int) string {
	const hexd = "0123456789abcdef"
	b := make([]byte, n)
	f, _ := os.Open("/dev/urandom")
	if f != nil {
		defer f.Close()
		f.Read(b)
	}
	out := make([]byte, n*2)
	for i, c := range b {
		out[i*2] = hexd[c>>4]
		out[i*2+1] = hexd[c&0x0f]
	}
	return string(out)
}

var errSecret = &relError{"refusing to store secret"}

type relError struct{ msg string }

func (e *relError) Error() string { return e.msg }
