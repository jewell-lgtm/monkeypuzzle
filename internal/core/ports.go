package core

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"sync"
)

// FS abstracts filesystem operations for testability
type FS interface {
	MkdirAll(path string, perm os.FileMode) error
	WriteFile(name string, data []byte, perm os.FileMode) error
	ReadFile(name string) ([]byte, error)
	Stat(name string) (fs.FileInfo, error)
	Remove(name string) error
	Symlink(oldname, newname string) error
	// Readlink returns a symlink's target. Stat follows links, so this is the
	// only way to tell a link from whatever it points at.
	Readlink(name string) (string, error)
	ReadDir(name string) ([]fs.DirEntry, error)
	// Rename atomically replaces newpath with oldpath (same-directory renames
	// only, which is all callers need for atomic write-temp-then-rename).
	Rename(oldpath, newpath string) error
}

// FileLocker is an optional FS extension providing advisory exclusive
// locking, used to serialize read-modify-write cycles on shared state files
// (concurrent `mp agent report` hooks). Callers type-assert; absence (e.g.
// MemoryFS in tests) means no locking.
type FileLocker interface {
	// LockFile blocks until the exclusive lock on path is held and returns
	// the unlock function.
	LockFile(path string) (unlock func(), err error)
}

// MessageType categorizes output messages
type MessageType int

const (
	MsgInfo MessageType = iota
	MsgSuccess
	MsgWarning
	MsgError
)

// Message represents a structured output message
type Message struct {
	Type    MessageType
	Content string
	Data    any // optional structured data for JSON output
}

// Output abstracts how messages are presented to the user
type Output interface {
	Write(msg Message)
}

// Exec abstracts command execution for testability
type Exec interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
	RunWithDir(ctx context.Context, dir, name string, args ...string) ([]byte, error)
	RunWithEnv(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error)
	// StartDetached launches a command in its own process group, redirects its
	// combined stdout/stderr to logPath, and returns once the process has
	// started without waiting for it to finish. The process is deliberately not
	// tied to a context: it is fire-and-forget and survives the caller exiting.
	// An error is returned only if the process fails to start.
	StartDetached(dir string, env []string, logPath, name string, args ...string) error
}

// HTTPClient abstracts HTTP requests for testability
type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

// Multiplexer abstracts terminal multiplexer operations (currently tmux + a no-op).
// Maybe one day this grows zellij / wezterm / kitty implementations.
type Multiplexer interface {
	// SwitchTo switches to (or creates) a session for the given piece
	SwitchTo(ctx context.Context, sessionName, workDir string) error

	// Kill terminates a session
	Kill(ctx context.Context, sessionName string) error

	// Exists checks if session is running
	Exists(ctx context.Context, sessionName string) bool

	// InSession returns true if inside a managed session
	InSession() bool

	// IsInstalled returns true if multiplexer is available
	IsInstalled(ctx context.Context) bool

	// Name returns the provider name ("tmux", "none", ...) for labels and
	// provider-specific gating.
	Name() string
}

// PaneInfo describes one pane in a multiplexer session.
type PaneInfo struct {
	// AgentName is the optional user-assigned name of an agent in this pane.
	AgentName string
	// ID is the pane target (tmux: "%12").
	ID string
	// Command is the pane's foreground process name (tmux:
	// pane_current_command), how agent processes are recognized.
	Command string
	// PID is the pane's root process id.
	PID int
}

// DetachedSessions is the optional extension of Multiplexer that creates a
// piece's session without moving the client to it, so a script or agent can
// start work in a piece while the human stays where they are. tmux and herdr
// implement it.
type DetachedSessions interface {
	// EnsureDetached creates the session in workDir when it does not exist
	// yet and never changes focus. It reports whether it created one.
	EnsureDetached(ctx context.Context, sessionName, workDir string) (bool, error)
}

// PaneOps is the optional pane-level extension of Multiplexer. Callers
// type-assert into it and treat a failed assertion as "unsupported by this
// multiplexer" — tmux and herdr implement it.
type PaneOps interface {
	// SendText types text into a pane (or a session's active pane) followed by
	// Enter, as if the user had typed it — the way to hand a prompt to an
	// agent TUI that owns the pane's stdin.
	SendText(ctx context.Context, target, text string) error

	// CapturePane returns the current visible contents of a pane (or a
	// session's active pane).
	CapturePane(ctx context.Context, target string) ([]byte, error)

	// ListPanes enumerates every pane in a session — the discovery half of
	// zero-install agent detection.
	ListPanes(ctx context.Context, sessionName string) ([]PaneInfo, error)

	// FocusPane switches the client to sessionName and, when pane is
	// non-empty, selects that pane's window and the pane itself — landing
	// focus exactly on it even in a split layout. The session must already
	// exist; callers check that (via Multiplexer.Exists) and fall back to a
	// plain piece switch when it doesn't.
	FocusPane(ctx context.Context, sessionName, pane string) error

	// CurrentPane returns the pane id mp itself was invoked from, or "" when
	// not inside a pane managed by this multiplexer. Each provider reads its
	// own env ($TMUX_PANE, $HERDR_PANE_ID) so callers never hardcode one.
	CurrentPane() string
}

// AgentObservation is one natively-tracked agent in a multiplexer session.
type AgentObservation struct {
	Name string
	// Pane is the pane id the agent runs in.
	Pane string
	// Kind is the agent flavor as the multiplexer reports it ("claude",
	// "codex", ...) — passed through unfiltered, so mp inherits the
	// multiplexer's coverage rather than its own allowlist.
	Kind string
	// Status uses mp's vocabulary: "working", "blocked", "done", or "idle" —
	// the piece.Agent* constants by convention (core cannot import
	// core/piece). Adapters map their provider's states into it.
	Status string
	// PID is the agent's process id, 0 when the multiplexer doesn't expose it.
	PID int
}

// AgentObserver is the optional Multiplexer extension for providers that
// track agent state natively (herdr). Callers type-assert; when present it
// replaces pane screen-scraping entirely — the multiplexer sees process
// identity and state directly instead of reading them off the screen, and
// can report "done", which scraping cannot see at all.
type AgentObserver interface {
	ObserveAgents(ctx context.Context, sessionName string) ([]AgentObservation, error)
}

// LoadingSignal provides pub/sub for loading state.
// Handlers publish loading state changes, UI layers subscribe to display feedback.
type LoadingSignal struct {
	mu   sync.RWMutex
	subs []func(active bool, label string)
}

// NewLoadingSignal creates a new loading signal pub/sub.
func NewLoadingSignal() *LoadingSignal {
	return &LoadingSignal{subs: make([]func(active bool, label string), 0)}
}

// Sub registers a subscriber to receive loading state changes.
func (l *LoadingSignal) Sub(fn func(active bool, label string)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.subs = append(l.subs, fn)
}

// Pub publishes a loading state change to all subscribers.
func (l *LoadingSignal) Pub(active bool, label string) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	for _, fn := range l.subs {
		fn(active, label)
	}
}

// Deps holds all injectable dependencies for handlers
type Deps struct {
	FS      FS
	Output  Output
	Exec    Exec
	HTTP    HTTPClient
	Loading *LoadingSignal
}

// NewDeps creates Deps with all required dependencies.
// Using this constructor ensures the compiler catches missing dependencies.
func NewDeps(fs FS, output Output, exec Exec, http HTTPClient, loading *LoadingSignal) Deps {
	return Deps{FS: fs, Output: output, Exec: exec, HTTP: http, Loading: loading}
}

// SessionLister is the optional Multiplexer extension for providers that can
// enumerate every live session in one call. Read paths that check many pieces
// use it through SessionSet instead of paying one Exists round-trip per piece.
type SessionLister interface {
	ListSessions(ctx context.Context) ([]string, error)
}

// SessionSet returns an existence check for many session names. When mux is a
// SessionLister it lists once; otherwise each check falls back to Exists. A
// failed list reports every session as absent, matching Exists, which treats
// any provider error as "no session".
func SessionSet(ctx context.Context, mux Multiplexer) func(sessionName string) bool {
	lister, ok := mux.(SessionLister)
	if !ok {
		return func(name string) bool { return mux.Exists(ctx, name) }
	}
	names, err := lister.ListSessions(ctx)
	if err != nil {
		return func(string) bool { return false }
	}
	live := make(map[string]bool, len(names))
	for _, n := range names {
		live[n] = true
	}
	return func(name string) bool { return live[name] }
}
