package session

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"argus-code/internal/provider"
	"argus-code/internal/secrets"
)

const Version = 1

type Header struct {
	ID       string `json:"id"`
	CWD      string `json:"cwd"`
	Created  string `json:"created"`
	Model    string `json:"model"`
	Mode     string `json:"mode"`
	Name     string `json:"name,omitempty"`
	Parent   string `json:"parent,omitempty"`
	Version  int    `json:"version"`
	Provider string `json:"provider,omitempty"`
}

type Entry struct {
	ID         string                `json:"id"`
	Parent     string                `json:"parent,omitempty"`
	TS         string                `json:"ts"`
	Kind       string                `json:"kind"`
	Role       provider.Role         `json:"role,omitempty"`
	Text       string                `json:"text,omitempty"`
	ToolCalls  []provider.ToolCall   `json:"tool_calls,omitempty"`
	Results    []provider.ToolResult `json:"results,omitempty"`
	Note       string                `json:"note,omitempty"`
	Checkpoint string                `json:"checkpoint,omitempty"`
}

type Session struct {
	Header  Header
	Path    string
	Entries []Entry
	lastID  string
}

type Info struct {
	ID      string
	CWD     string
	Name    string
	Model   string
	Mode    string
	Created string
	Updated string
	Path    string
	Summary string
	Count   int
}

var dbMap sync.Map

func DBPath() string { return filepath.Join(secrets.ArgusHome(), "arguscode.db") }

func openDB() (*sql.DB, error) {
	path := DBPath()
	if v, ok := dbMap.Load(path); ok {
		return v.(*sql.DB), nil
	}
	if err := os.MkdirAll(secrets.ArgusHome(), 0o755); err != nil {
		return nil, err
	}
	d, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	if _, err := d.Exec(`CREATE TABLE IF NOT EXISTS sessions(
		id TEXT PRIMARY KEY, cwd TEXT, name TEXT, model TEXT, mode TEXT, parent TEXT,
		created TEXT, updated TEXT, version INTEGER);
		CREATE TABLE IF NOT EXISTS messages(
		id TEXT, session_id TEXT, parent TEXT, ts TEXT, kind TEXT, role TEXT, text TEXT,
		tool_calls TEXT, results TEXT, checkpoint TEXT, note TEXT,
		seq INTEGER PRIMARY KEY AUTOINCREMENT);
		CREATE INDEX IF NOT EXISTS idx_messages_session ON messages(session_id, seq);`); err != nil {
		d.Close()
		return nil, err
	}
	if _, err := d.Exec(`CREATE TABLE IF NOT EXISTS bg_runs(
		session_id TEXT PRIMARY KEY, pid INTEGER, status TEXT, error TEXT, updated TEXT)`); err != nil {
		d.Close()
		return nil, err
	}
	if _, err := d.Exec(`CREATE TABLE IF NOT EXISTS bg_inbox(
		id TEXT PRIMARY KEY, session_id TEXT, prompt TEXT, status TEXT, created TEXT, updated TEXT, result TEXT, error TEXT)`); err != nil {
		d.Close()
		return nil, err
	}
	if _, err := d.Exec(`CREATE INDEX IF NOT EXISTS idx_bg_inbox_session ON bg_inbox(session_id, created)`); err != nil {
		d.Close()
		return nil, err
	}
	actual, _ := dbMap.LoadOrStore(path, d)
	if actual != d {
		d.Close()
		return actual.(*sql.DB), nil
	}
	return d, nil
}

func newID() string { return time.Now().UTC().Format("20060102-150405") + "-" + randHex(4) }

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

func Dir() string { return filepath.Join(secrets.ArgusHome(), "sessions") }

func New(cwd, model, mode string) (*Session, error) {
	d, err := openDB()
	if err != nil {
		return nil, err
	}
	id := newID()
	now := time.Now().UTC().Format(time.RFC3339)
	s := &Session{Header: Header{ID: id, CWD: cwd, Created: now, Model: model, Mode: mode, Version: Version}, Path: id}
	_, err = d.Exec(`INSERT INTO sessions(id,cwd,name,model,mode,parent,created,updated,version) VALUES(?,?,?,?,?,?,?,?,?)`,
		id, cwd, "", model, mode, "", now, now, Version)
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Session) Append(e Entry) error {
	d, err := openDB()
	if err != nil {
		return err
	}
	if e.ID == "" {
		e.ID = newID()
	}
	e.Parent = s.lastID
	e.TS = time.Now().UTC().Format(time.RFC3339)
	if secrets.ContainsSecret(e.Text) || secrets.ContainsSecret(e.Note) {
		e.Text = secrets.Redact(e.Text)
		e.Note = secrets.Redact(e.Note)
	}
	for i := range e.ToolCalls {
		e.ToolCalls[i].Input = []byte(secrets.Redact(string(e.ToolCalls[i].Input)))
	}
	for i := range e.Results {
		e.Results[i].Content = secrets.Redact(e.Results[i].Content)
	}
	tc, _ := json.Marshal(e.ToolCalls)
	res, _ := json.Marshal(e.Results)
	_, err = d.Exec(`INSERT INTO messages(id,session_id,parent,ts,kind,role,text,tool_calls,results,checkpoint,note) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		e.ID, s.Header.ID, e.Parent, e.TS, e.Kind, string(e.Role), e.Text, string(tc), string(res), e.Checkpoint, e.Note)
	if err != nil {
		return err
	}
	_, _ = d.Exec(`UPDATE sessions SET updated=? WHERE id=?`, e.TS, s.Header.ID)
	s.Entries = append(s.Entries, e)
	s.lastID = e.ID
	return nil
}

func (s *Session) AppendMessage(m provider.Message) error {
	return s.Append(Entry{Kind: "message", Role: m.Role, Text: secrets.Redact(m.Text), ToolCalls: m.ToolCalls, Results: m.ToolResults})
}

func (s *Session) Messages() []provider.Message {
	var out []provider.Message
	for _, e := range s.Entries {
		if e.Kind != "message" {
			continue
		}
		out = append(out, provider.Message{Role: e.Role, Text: e.Text, ToolCalls: e.ToolCalls, ToolResults: e.Results})
	}
	return out
}

func (s *Session) Rename(name string) error {
	d, err := openDB()
	if err != nil {
		return err
	}
	s.Header.Name = name
	_, err = d.Exec(`UPDATE sessions SET name=? WHERE id=?`, name, s.Header.ID)
	return err
}

func Load(id string) (*Session, error) {
	d, err := openDB()
	if err != nil {
		return nil, err
	}
	var h Header
	row := d.QueryRow(`SELECT id,cwd,name,model,mode,parent,created,version FROM sessions WHERE id=?`, id)
	if err := row.Scan(&h.ID, &h.CWD, &h.Name, &h.Model, &h.Mode, &h.Parent, &h.Created, &h.Version); err != nil {
		return nil, err
	}
	s := &Session{Header: h, Path: id}
	rows, err := d.Query(`SELECT id,parent,ts,kind,role,text,tool_calls,results,checkpoint,note FROM messages WHERE session_id=? ORDER BY seq`, id)
	if err != nil {
		return s, nil
	}
	defer rows.Close()
	for rows.Next() {
		var e Entry
		var role, tc, res string
		_ = rows.Scan(&e.ID, &e.Parent, &e.TS, &e.Kind, &role, &e.Text, &tc, &res, &e.Checkpoint, &e.Note)
		e.Role = provider.Role(role)
		_ = json.Unmarshal([]byte(tc), &e.ToolCalls)
		_ = json.Unmarshal([]byte(res), &e.Results)
		s.Entries = append(s.Entries, e)
		s.lastID = e.ID
	}
	return s, nil
}

func List(cwd string) ([]Info, error) {
	d, err := openDB()
	if err != nil {
		return nil, err
	}
	var rows *sql.Rows
	if cwd != "" {
		rows, err = d.Query(`SELECT id,cwd,name,model,mode,created,updated FROM sessions WHERE cwd=? ORDER BY updated DESC`, cwd)
	} else {
		rows, err = d.Query(`SELECT id,cwd,name,model,mode,created,updated FROM sessions ORDER BY updated DESC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Info
	for rows.Next() {
		var in Info
		_ = rows.Scan(&in.ID, &in.CWD, &in.Name, &in.Model, &in.Mode, &in.Created, &in.Updated)
		in.Path = in.ID
		in.Summary = summaryFor(d, in.ID)
		in.Count = countMessages(d, in.ID)
		out = append(out, in)
	}
	return out, nil
}

func summaryFor(d *sql.DB, id string) string {
	var text string
	_ = d.QueryRow(`SELECT text FROM messages WHERE session_id=? AND kind='message' AND role='user' AND text<>'' ORDER BY seq LIMIT 1`, id).Scan(&text)
	return truncate(strings.ReplaceAll(text, "\n", " "), 80)
}

func countMessages(d *sql.DB, id string) int {
	var n int
	_ = d.QueryRow(`SELECT count(*) FROM messages WHERE session_id=? AND kind='message'`, id).Scan(&n)
	return n
}

func Find(cwd, query string) (*Session, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		infos, err := List(cwd)
		if err != nil {
			return nil, err
		}
		if len(infos) == 0 {
			return nil, errNoSession
		}
		return Load(infos[0].ID)
	}
	infos, _ := List(cwd)
	for _, in := range infos {
		if in.ID == query || in.Name == query {
			return Load(in.ID)
		}
	}
	for _, in := range infos {
		if strings.Contains(in.ID, query) || strings.Contains(strings.ToLower(in.Name), strings.ToLower(query)) {
			return Load(in.ID)
		}
	}
	return Load(query)
}

func Search(cwd, term string) ([]Info, error) {
	infos, _ := List(cwd)
	term = strings.ToLower(strings.TrimSpace(term))
	if term == "" {
		return infos, nil
	}
	var out []Info
	for _, in := range infos {
		if strings.Contains(strings.ToLower(in.Name+" "+in.Summary), term) {
			out = append(out, in)
			continue
		}
		s, err := Load(in.ID)
		if err != nil {
			continue
		}
		for _, e := range s.Entries {
			if strings.Contains(strings.ToLower(e.Text), term) {
				out = append(out, in)
				break
			}
		}
	}
	return out, nil
}

func Fork(s *Session) (*Session, error) {
	n, err := New(s.Header.CWD, s.Header.Model, s.Header.Mode)
	if err != nil {
		return nil, err
	}
	n.Header.Parent = s.Header.ID
	n.Header.Name = s.Header.Name + " (fork)"
	d, _ := openDB()
	if d != nil {
		_, _ = d.Exec(`UPDATE sessions SET parent=?, name=? WHERE id=?`, s.Header.ID, n.Header.Name, n.Header.ID)
	}
	n.Entries = append([]Entry(nil), s.Entries...)
	for _, e := range s.Entries {
		_ = n.Append(e)
	}
	return n, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

var errNoSession = &sessErr{"no sessions"}

type sessErr struct{ msg string }

func (e *sessErr) Error() string { return e.msg }
