package checkpoint

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Checkpoint struct {
	ID    string         `json:"id"`
	Label string         `json:"label"`
	TS    string         `json:"ts"`
	Files []FileSnapshot `json:"files"`
}

type FileSnapshot struct {
	Path    string `json:"path"`
	Content []byte `json:"content,omitempty"`
	Exists  bool   `json:"exists"`
}

type Store struct {
	Dir string
}

func Open(workspace string) *Store {
	dir := filepath.Join(workspace, ".argus", "checkpoints")
	_ = os.MkdirAll(dir, 0o755)
	return &Store{Dir: dir}
}

func (s *Store) Create(label string, paths []string, workspace string) (*Checkpoint, error) {
	cp := &Checkpoint{ID: id(), Label: label, TS: time.Now().UTC().Format(time.RFC3339)}
	for _, p := range paths {
		abs := p
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(workspace, p)
		}
		fs := FileSnapshot{Path: abs}
		if data, err := os.ReadFile(abs); err == nil {
			fs.Content = data
			fs.Exists = true
		}
		cp.Files = append(cp.Files, fs)
	}
	data, _ := json.MarshalIndent(cp, "", "  ")
	if err := os.WriteFile(filepath.Join(s.Dir, cp.ID+".json"), data, 0o600); err != nil {
		return nil, err
	}
	return cp, nil
}

func (s *Store) Undo(cpID string) error {
	data, err := os.ReadFile(filepath.Join(s.Dir, cpID+".json"))
	if err != nil {
		return err
	}
	var cp Checkpoint
	if err := json.Unmarshal(data, &cp); err != nil {
		return err
	}
	for _, f := range cp.Files {
		if f.Exists {
			if err := os.WriteFile(f.Path, f.Content, 0o644); err != nil {
				return err
			}
		} else {
			_ = os.Remove(f.Path)
		}
	}
	return nil
}

func (s *Store) List() ([]Checkpoint, error) {
	entries, _ := os.ReadDir(s.Dir)
	var out []Checkpoint
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.Dir, e.Name()))
		if err != nil {
			continue
		}
		var cp Checkpoint
		if json.Unmarshal(data, &cp) == nil {
			out = append(out, cp)
		}
	}
	return out, nil
}

func id() string { return fmt.Sprintf("cp_%d", time.Now().UnixNano()) }
