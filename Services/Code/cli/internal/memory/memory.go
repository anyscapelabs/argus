package memory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"argus-code/internal/git"
	"argus-code/internal/secrets"
)

type ProjectInfo struct {
	Name      string   `json:"name"`
	Root      string   `json:"root"`
	GitRemote string   `json:"git_remote,omitempty"`
	Branch    string   `json:"branch,omitempty"`
	Languages []string `json:"languages,omitempty"`
	Summary   string   `json:"summary,omitempty"`
	UpdatedAt string   `json:"updated_at"`
}

type Store struct {
	Workspace string
	Dir       string
}

func Open(workspace string) *Store {
	dir := filepath.Join(workspace, ".argus")
	_ = os.MkdirAll(dir, 0o755)
	s := &Store{Workspace: workspace, Dir: dir}
	s.registerProject()
	return s
}

func (s *Store) registerProject() {
	info := ProjectInfo{Name: filepath.Base(s.Workspace), Root: s.Workspace, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
	if git.IsRepo(s.Workspace) {
		info.GitRemote = git.RemoteURL(s.Workspace)
		info.Branch = git.Branch(s.Workspace)
	}
	info.Languages = detectLanguages(s.Workspace)
	path := filepath.Join(s.Dir, "project.json")
	_ = writeJSON(path, info)
	registerGlobal(info)
}

func registerGlobal(info ProjectInfo) {
	home := secrets.ArgusHome()
	_ = os.MkdirAll(home, 0o755)
	path := filepath.Join(home, "projects.json")
	var registry []ProjectInfo
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &registry)
	}
	found := false
	for i := range registry {
		if registry[i].Root == info.Root {
			registry[i] = info
			found = true
		}
	}
	if !found {
		registry = append(registry, info)
	}
	_ = writeJSON(path, registry)
}

func (s *Store) SystemBlock() string {
	var parts []string
	if data, err := os.ReadFile(filepath.Join(s.Dir, "current-work.md")); err == nil {
		parts = append(parts, "current work:\n"+strings.TrimSpace(string(data)))
	}
	if data, err := os.ReadFile(filepath.Join(s.Dir, "memory", "MEMORY.md")); err == nil {
		parts = append(parts, strings.TrimSpace(string(data)))
	}
	if data, err := os.ReadFile(filepath.Join(s.Dir, "handoff.md")); err == nil {
		parts = append(parts, "last session handoff:\n"+strings.TrimSpace(string(data)))
	}
	return strings.Join(parts, "\n\n")
}

func (s *Store) ReadProject() string { return s.SystemBlock() }

func (s *Store) Note(text string) error {
	if secrets.ContainsSecret(text) {
		return errSecret
	}
	dir := filepath.Join(s.Dir, "memory")
	_ = os.MkdirAll(dir, 0o755)
	f, err := os.OpenFile(filepath.Join(dir, "MEMORY.md"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString("- " + strings.TrimSpace(text) + "\n")
	return err
}

func (s *Store) SetCurrentWork(text string) error {
	if secrets.ContainsSecret(text) {
		return errSecret
	}
	return os.WriteFile(filepath.Join(s.Dir, "current-work.md"), []byte(text), 0o644)
}

func (s *Store) WriteHandoff(text string) error {
	if secrets.ContainsSecret(text) {
		return errSecret
	}
	return os.WriteFile(filepath.Join(s.Dir, "handoff.md"), []byte(text), 0o644)
}

func (s *Store) ProjectInfo() ProjectInfo {
	var info ProjectInfo
	if data, err := os.ReadFile(filepath.Join(s.Dir, "project.json")); err == nil {
		_ = json.Unmarshal(data, &info)
	}
	return info
}

func GlobalProjects() []ProjectInfo {
	var registry []ProjectInfo
	if data, err := os.ReadFile(filepath.Join(secrets.ArgusHome(), "projects.json")); err == nil {
		_ = json.Unmarshal(data, &registry)
	}
	return registry
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func detectLanguages(root string) []string {
	exts := map[string]string{
		".go": "Go", ".ts": "TypeScript", ".js": "JavaScript", ".py": "Python",
		".rs": "Rust", ".java": "Java", ".rb": "Ruby", ".c": "C", ".cpp": "C++",
		".php": "PHP", ".swift": "Swift", ".kt": "Kotlin",
	}
	found := map[string]bool{}
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			if info.Name() == ".git" || info.Name() == "node_modules" || info.Name() == ".argus" {
				return filepath.SkipDir
			}
			return nil
		}
		if lang, ok := exts[strings.ToLower(filepath.Ext(p))]; ok {
			found[lang] = true
		}
		return nil
	})
	var out []string
	for l := range found {
		out = append(out, l)
	}
	return out
}

var errSecret = &memError{"refusing to store secret"}

type memError struct{ msg string }

func (e *memError) Error() string { return e.msg }
