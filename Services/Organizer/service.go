// Package Organizer watches the filesystem for files the user just created and
// proposes where they belong. It is propose-first: a new file becomes a card,
// not a move. The user approves one card (or turns on auto), and every applied
// move is reversible.
package Organizer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/anyscapelabs/argus/Services/Proactive"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	enabledKey   = "organizer.enabled"
	autoKey      = "organizer.auto"
	rootKey      = "organizer.root"
	settingAgent = "default"

	settleDelay = 3 * time.Second
	maxWatchers = 60000
)

var categories = map[string]string{
	".pdf": "Documents", ".doc": "Documents", ".docx": "Documents", ".txt": "Documents",
	".md": "Documents", ".rtf": "Documents", ".odt": "Documents", ".epub": "Documents",
	".xls": "Spreadsheets", ".xlsx": "Spreadsheets", ".csv": "Spreadsheets", ".ods": "Spreadsheets",
	".ppt": "Presentations", ".pptx": "Presentations", ".odp": "Presentations", ".key": "Presentations",
	".jpg": "Images", ".jpeg": "Images", ".png": "Images", ".gif": "Images", ".webp": "Images",
	".heic": "Images", ".svg": "Images", ".bmp": "Images", ".tiff": "Images",
	".mp4": "Videos", ".mov": "Videos", ".mkv": "Videos", ".avi": "Videos", ".webm": "Videos",
	".mp3": "Audio", ".wav": "Audio", ".flac": "Audio", ".m4a": "Audio", ".aac": "Audio",
	".zip": "Archives", ".rar": "Archives", ".7z": "Archives", ".tar": "Archives", ".gz": "Archives",
	".dmg": "Installers", ".pkg": "Installers", ".exe": "Installers", ".msi": "Installers",
	".deb": "Installers", ".rpm": "Installers", ".appimage": "Installers",
	".go": "Code", ".ts": "Code", ".tsx": "Code", ".js": "Code", ".py": "Code", ".rs": "Code",
	".java": "Code", ".rb": "Code", ".sh": "Code", ".json": "Code", ".yaml": "Code", ".yml": "Code",
}

type Service struct {
	Core      *Shared.Core
	Proactive *Proactive.Service

	mu      sync.Mutex
	watcher *fsnotify.Watcher
	root    string
	pending map[string]time.Time
	recent  map[string]time.Time
	watched int
	cancel  context.CancelFunc
	done    chan struct{}
}

func New(core *Shared.Core, proactive *Proactive.Service) *Service {
	s := &Service{Core: core, Proactive: proactive, pending: map[string]time.Time{}, recent: map[string]time.Time{}}
	if proactive != nil {
		proactive.Register("file_move", Proactive.Applier{Apply: s.applyMove, Undo: s.undoMove})
	}
	return s
}

func (s *Service) Enabled() bool {
	if s == nil || s.Core == nil || s.Core.DB == nil {
		return false
	}
	v, found, err := s.Core.DB.GetAppSetting(enabledKey)
	return err == nil && found && v == "true"
}

func (s *Service) auto() bool {
	v, found, err := s.Core.DB.GetAppSetting(autoKey)
	return err == nil && found && v == "true"
}

func (s *Service) organizeRoot() string {
	if v, found, err := s.Core.DB.GetAppSetting(rootKey); err == nil && found && strings.TrimSpace(v) != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Argus")
}

func (s *Service) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if err := s.Core.Bootstrap(ctx); err != nil {
		return err
	}
	s.Core.OnEvent(func(name string, data any) {
		if name != Shared.EventSettingsChanged {
			return
		}
		m, ok := data.(map[string]string)
		if !ok || m["key"] != enabledKey {
			return
		}
		if m["value"] == "true" {
			_ = s.Start(context.Background())
		} else {
			s.Stop()
		}
	})
	if s.Enabled() {
		return s.Start(context.Background())
	}
	return nil
}

func (s *Service) ServiceShutdown() error { s.Stop(); return nil }

func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.watcher != nil {
		s.mu.Unlock()
		return nil
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	s.watcher = w
	s.cancel = cancel
	s.done = make(chan struct{})
	s.watched = 0
	s.mu.Unlock()

	root := s.organizeRoot()
	if root == "" {
		return errors.New("organizer: no home directory")
	}
	s.mu.Lock()
	s.root = root
	s.mu.Unlock()
	if err := s.addTree(w, root); err != nil {
		log.Printf("organizer: partial watch: %v", err)
	}
	go s.loop(ctx, w)
	return nil
}

func (s *Service) Stop() {
	s.mu.Lock()
	w := s.watcher
	cancel := s.cancel
	s.watcher = nil
	s.cancel = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if w != nil {
		_ = w.Close()
	}
}

func (s *Service) addTree(w *fsnotify.Watcher, root string) error {
	home, _ := os.UserHomeDir()
	var added int
	err := filepath.WalkDir(home, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if path == root {
			return filepath.SkipDir
		}
		name := d.Name()
		if shouldSkipDir(path, name, root) {
			return filepath.SkipDir
		}
		if err := w.Add(path); err != nil {
			return nil
		}
		added++
		if added >= maxWatchers {
			return filepath.SkipAll
		}
		return nil
	})
	s.mu.Lock()
	s.watched = added
	s.mu.Unlock()
	return err
}

func shouldSkipDir(path, name, root string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch name {
	case "node_modules", "Library", "AppData", "Applications", "System", "Volumes",
		"proc", "sys", "dev", "run", "tmp", "cache", "Cache", "Caches",
		"__pycache__", "site-packages", "venv", ".venv":
		return true
	}
	return strings.HasPrefix(path, root)
}

func (s *Service) loop(ctx context.Context, w *fsnotify.Watcher) {
	defer close(s.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			s.handleEvent(w, ev)
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			log.Printf("organizer: watcher error: %v", err)
		case <-ticker.C:
			s.flushSettled(ctx)
		}
	}
}

func (s *Service) handleEvent(w *fsnotify.Watcher, ev fsnotify.Event) {
	if ev.Op&fsnotify.Create != 0 {
		if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
			_ = w.Add(ev.Name)
			return
		}
		s.consider(ev.Name)
	}
}

func (s *Service) consider(path string) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return
	}
	base := strings.ToLower(filepath.Base(path))
	if strings.HasPrefix(base, ".") || strings.HasSuffix(base, ".part") ||
		strings.HasSuffix(base, ".crdownload") || strings.HasSuffix(base, ".download") {
		return
	}
	s.mu.Lock()
	s.pending[path] = time.Now()
	s.mu.Unlock()
}

func (s *Service) flushSettled(ctx context.Context) {
	s.mu.Lock()
	paths := make([]string, 0, len(s.pending))
	for p, at := range s.pending {
		if time.Since(at) >= settleDelay {
			paths = append(paths, p)
			delete(s.pending, p)
		}
	}
	s.mu.Unlock()
	for _, p := range paths {
		if ctx.Err() != nil {
			return
		}
		s.propose(ctx, p)
	}
}

func (s *Service) propose(ctx context.Context, src string) {
	info, err := os.Stat(src)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	root := s.root
	if root == "" || strings.HasPrefix(src, root) {
		return
	}
	cat := categoryOf(src)
	dst := filepath.Join(root, cat, filepath.Base(src))
	s.mu.Lock()
	if at, ok := s.recent[dst]; ok && time.Since(at) < 10*time.Minute {
		s.mu.Unlock()
		return
	}
	s.recent[dst] = time.Now()
	s.mu.Unlock()

	payload, _ := json.Marshal(map[string]string{"src": src, "dst": dst})
	evidence, _ := json.Marshal(map[string]any{"size": info.Size(), "modified": info.ModTime().UnixMilli(), "category": cat})
	p := Storage.ProactiveAction{
		AgentID:      settingAgent,
		Kind:         "file_move",
		Title:        fmt.Sprintf("Move %s to %s", filepath.Base(src), cat),
		Detail:       src + "  →  " + dst,
		PayloadJSON:  payload,
		EvidenceJSON: evidence,
		Confidence:   0.9,
	}
	id, err := s.Proactive.Propose(ctx, p)
	if err != nil {
		log.Printf("organizer: could not propose %s: %v", src, err)
		return
	}
	if s.auto() {
		if _, err := s.Proactive.Approve(ctx, id); err != nil {
			log.Printf("organizer: auto-apply %s failed: %v", src, err)
		}
	}
}

func categoryOf(path string) string {
	if cat, ok := categories[strings.ToLower(filepath.Ext(path))]; ok {
		return cat
	}
	return "Other"
}

func (s *Service) applyMove(_ context.Context, p Storage.ProactiveAction) (map[string]any, error) {
	var m struct{ Src, Dst string }
	if err := json.Unmarshal(p.PayloadJSON, &m); err != nil || m.Src == "" || m.Dst == "" {
		return nil, errors.New("organizer: invalid move payload")
	}
	if _, err := os.Stat(m.Dst); err == nil {
		m.Dst = uniquePath(m.Dst)
	}
	if err := os.MkdirAll(filepath.Dir(m.Dst), 0o755); err != nil {
		return nil, err
	}
	if err := moveFile(m.Src, m.Dst); err != nil {
		return nil, err
	}
	return map[string]any{"src": m.Src, "dst": m.Dst}, nil
}

func (s *Service) undoMove(_ context.Context, p Storage.ProactiveAction) error {
	var u struct{ Src, Dst string }
	raw := p.UndoJSON
	if len(raw) == 0 || string(raw) == "{}" {
		raw = p.PayloadJSON
	}
	if err := json.Unmarshal(raw, &u); err != nil || u.Src == "" || u.Dst == "" {
		return errors.New("organizer: nothing to undo")
	}
	if err := os.MkdirAll(filepath.Dir(u.Src), 0o755); err != nil {
		return err
	}
	return moveFile(u.Dst, u.Src)
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Remove(src)
}

func uniquePath(dst string) string {
	ext := filepath.Ext(dst)
	base := strings.TrimSuffix(dst, ext)
	for i := 2; i < 1000; i++ {
		candidate := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
	return dst
}
