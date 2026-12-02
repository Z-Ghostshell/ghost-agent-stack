package config

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/fsnotify/fsnotify"
)

// MDFiles holds the parsed contents of all agent configuration files.
//   - Soul, Goal, Agent, User: markdown prose injected into the LLM prompt.
//   - Config: machine-readable config (provider, model, limits) parsed by ParseAgentMD.
type MDFiles struct {
	Soul     string // soul.md — identity, personality, traits
	Goal     string // goal.md — purpose, objectives, task types
	Agent    string // agent.md — operational how-to (tools, tasks, skills)
	Config   string // config.md — provider, model, limits, skills, tool access
	User     string // user.md — who the agent serves
	Calling  string // calling.md — conditions for self-creating tasks (used by Ghost Whisper)
	Greeting string // greeting.md — first-contact greeting sent via WebSocket (not part of LLM prompt)
}

var knownFiles = []string{"soul.md", "goal.md", "agent.md", "config.md", "user.md", "calling.md", "greeting.md"}

// Loader watches a config directory and hot-reloads MD files on change.
type Loader struct {
	dir     string
	engine  *TemplateEngine
	current atomic.Pointer[MDFiles]
	watcher *fsnotify.Watcher

	mu        sync.RWMutex
	listeners []func(*MDFiles)
}

// LoaderOpt configures optional Loader behavior.
type LoaderOpt func(*Loader)

// WithTemplateEngine enables DSL processing (front-matter, extends, template
// expressions) on loaded MD files.
func WithTemplateEngine(e *TemplateEngine) LoaderOpt {
	return func(l *Loader) { l.engine = e }
}

func NewLoader(dir string, opts ...LoaderOpt) (*Loader, error) {
	l := &Loader{dir: dir}
	for _, opt := range opts {
		opt(l)
	}
	files, err := l.load()
	if err != nil {
		return nil, fmt.Errorf("config: initial load from %s: %w", dir, err)
	}
	l.current.Store(files)
	return l, nil
}

// Get returns the current snapshot of MD files. Safe for concurrent use.
func (l *Loader) Get() *MDFiles {
	return l.current.Load()
}

// OnChange registers a callback invoked when config files change.
func (l *Loader) OnChange(fn func(*MDFiles)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.listeners = append(l.listeners, fn)
}

// Watch starts watching the config directory for changes. Blocks until ctx-based
// stop or error. Call from a goroutine.
func (l *Loader) Watch(done <-chan struct{}) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("config: create watcher: %w", err)
	}
	l.watcher = w
	defer func() { _ = w.Close() }()

	if err := w.Add(l.dir); err != nil {
		return fmt.Errorf("config: watch %s: %w", l.dir, err)
	}

	slog.Info("config watcher started", "dir", l.dir)

	for {
		select {
		case <-done:
			return nil
		case event, ok := <-w.Events:
			if !ok {
				return nil
			}
			if event.Op&(fsnotify.Write|fsnotify.Create) == 0 {
				continue
			}
			if !isKnownFile(filepath.Base(event.Name)) {
				continue
			}
			slog.Debug("config file changed", "file", event.Name)
			files, err := l.load()
			if err != nil {
				slog.Error("config: reload failed", "error", err)
				continue
			}
			l.current.Store(files)
			l.notifyListeners(files)
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			slog.Error("config watcher error", "error", err)
		}
	}
}

func (l *Loader) load() (*MDFiles, error) {
	read := func(name string) (string, error) {
		data, err := os.ReadFile(filepath.Join(l.dir, name))
		if os.IsNotExist(err) {
			return "", nil
		}
		return string(data), err
	}

	var files MDFiles
	var err error
	if files.Soul, err = read("soul.md"); err != nil {
		return nil, err
	}
	if files.Goal, err = read("goal.md"); err != nil {
		return nil, err
	}
	if files.Agent, err = read("agent.md"); err != nil {
		return nil, err
	}
	if files.Config, err = read("config.md"); err != nil {
		return nil, err
	}
	if files.User, err = read("user.md"); err != nil {
		return nil, err
	}
	if files.Calling, err = read("calling.md"); err != nil {
		return nil, err
	}
	if files.Greeting, err = read("greeting.md"); err != nil {
		return nil, err
	}

	if l.engine != nil {
		expanded, expandErr := l.engine.Expand(l.dir, &files)
		if expandErr != nil {
			slog.Error("dsl: template expansion failed, using raw content", "dir", l.dir, "error", expandErr)
			return &files, nil
		}
		return expanded, nil
	}

	return &files, nil
}

func (l *Loader) notifyListeners(files *MDFiles) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	for _, fn := range l.listeners {
		fn(files)
	}
}

func isKnownFile(name string) bool {
	for _, f := range knownFiles {
		if f == name {
			return true
		}
	}
	return false
}
