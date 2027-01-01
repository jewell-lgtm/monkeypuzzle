package piece

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jewell-lgtm/monkeypuzzle/internal/adapters"
	"github.com/jewell-lgtm/monkeypuzzle/internal/core"
	initcmd "github.com/jewell-lgtm/monkeypuzzle/internal/core/init"
	"github.com/jewell-lgtm/monkeypuzzle/internal/projectdir"
)

const pieceMetadataFilename = "piece-metadata.json"

// Agent status values, ordered by severity for aggregation.
const (
	AgentBlocked = "blocked" // awaiting human input (permission prompt, question)
	AgentWorking = "working" // actively executing
	AgentDone    = "done"    // finished its turn/task
	AgentIdle    = "idle"    // started but not yet asked to do anything
)

// AgentRecord is one agent process reporting status from inside a piece
// worktree. Keyed in PieceMetadata.Agents by an integration-provided id
// (e.g. a Claude Code session id).
type AgentRecord struct {
	// Kind is the agent flavor: "claude", "codex", ...
	Kind   string `json:"kind,omitempty"`
	Status string `json:"status"`
	// PID is the agent process, used for lazy liveness reaping. 0 = unknown.
	PID int `json:"pid,omitempty"`
	// Pane is the multiplexer pane the agent runs in ($TMUX_PANE, $HERDR_PANE_ID),
	// letting UIs jump focus straight to the agent.
	Pane      string    `json:"pane,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// StackEntry is one branch/PR layer in a piece's linear stack. The first
// entry is the piece's initial branch; each later entry names the branch
// immediately below it in Base.
type StackEntry struct {
	Branch   string `json:"branch"`
	Base     string `json:"base"`
	PRNumber int    `json:"pr_number,omitempty"`
	PRURL    string `json:"pr_url,omitempty"`
	Status   string `json:"status,omitempty"`
}

// HumanQuestion is the decision currently requested for a piece.
type HumanQuestion struct {
	Question string    `json:"question"`
	AskedAt  time.Time `json:"asked_at"`
}

// AggregateAgents collapses a piece's agents to one status by severity:
// blocked > working > done > idle. Empty map returns "".
func AggregateAgents(agents map[string]AgentRecord) string {
	agg := ""
	rank := map[string]int{AgentIdle: 1, AgentDone: 2, AgentWorking: 3, AgentBlocked: 4}
	for _, rec := range agents {
		if rank[rec.Status] > rank[agg] {
			agg = rec.Status
		}
	}
	return agg
}

// CountAgents returns per-status counts, omitting zero statuses.
func CountAgents(agents map[string]AgentRecord) map[string]int {
	if len(agents) == 0 {
		return nil
	}
	counts := make(map[string]int)
	for _, rec := range agents {
		counts[rec.Status]++
	}
	return counts
}

// processAlive is swapped out in tests.
var processAlive = adapters.ProcessAlive

// LiveAgents filters records whose process has died (a SIGKILLed agent never
// reports "gone"), so read paths don't surface stale badges forever.
func LiveAgents(agents map[string]AgentRecord) map[string]AgentRecord {
	live := make(map[string]AgentRecord, len(agents))
	for id, rec := range agents {
		if rec.PID > 0 && !processAlive(rec.PID) {
			continue
		}
		live[id] = rec
	}
	return live
}

// PieceMetadata stores parent-child relationship metadata for a piece
type PieceMetadata struct {
	// Worktree-relative so a moved piece keeps its brief.
	HandoverPath string `json:"handover_path,omitempty"`
	// ID identifies this piece for as long as it exists. A piece's name,
	// branch, and worktree path can all change; this cannot, so it is the only
	// thing an external system should record to refer back to a piece. mp
	// assigns it and never interprets it.
	ID string `json:"id,omitempty"`
	// Parent is the parent piece name or "main" for root pieces
	Parent string `json:"parent"`
	// CreatedFromBranch is the git branch the piece was created from
	CreatedFromBranch string `json:"created_from_branch"`
	// Prompt is the free-form description a prompt-created piece was made from.
	// Empty for pieces created from a bare name.
	Prompt string `json:"prompt,omitempty"`
	// Merged records that `mp merge` squash-merged this piece's branch into its
	// target. It is the authoritative, durable signal cleanup/done consult first:
	// a multi-commit squash collapses into one commit on the target whose
	// patch-id matches none of the piece's individual commits, so git-based
	// heuristics (branch --merged, git cherry) cannot detect it. Recording at
	// merge time sidesteps that entirely.
	Merged bool `json:"merged,omitempty"`
	// Stack is the ordered branch chain managed inside this one worktree.
	// It is omitted in v1 metadata and bootstrapped lazily by stack commands.
	Stack []StackEntry `json:"stack,omitempty"`
	// Agents tracks agent processes running in this piece's worktree, keyed by
	// agent id. Maintained by `mp agent report`; reaped lazily on write.
	Agents     map[string]AgentRecord `json:"agents,omitempty"`
	NeedsHuman *HumanQuestion         `json:"needs_human,omitempty"`
	// PlacementHost is the box name the controller placed this piece under
	// (`mp create --remote=<box>`), written by the box-side create from the
	// MP_PLACEMENT_HOST the proxy exported. Hooks in this worktree read it
	// back, so the placement env no longer depends on how mp was invoked.
	PlacementHost string `json:"placement_host,omitempty"`
}

// MarkPieceMerged sets the durable merged marker on a piece's metadata so that
// cleanup/done recognise it as merged regardless of squash topology. Reads,
// flips the flag, and writes back, preserving all other fields.
func MarkPieceMerged(worktreePath string, fs core.FS) error {
	return UpdatePieceMetadata(worktreePath, fs, func(metadata *PieceMetadata) {
		metadata.Merged = true
	})
}

// NewPieceID mints a piece identifier. rand.Text() is the same source the
// tracking identity uses; 12 of its base32 characters is ~1e18 values, far more
// than enough to keep one developer's pieces distinct, and short enough to sit
// in a tag or a note in whatever system refers back to the piece.
func NewPieceID() string {
	return rand.Text()[:12]
}

// DefaultPieceMetadata returns metadata with default values (parent=main)
func DefaultPieceMetadata() PieceMetadata {
	// No ID here: ReadPieceMetadata hands this back for a worktree with no
	// metadata file, so minting one would make every read report a different
	// id. Ids are minted at create/adopt and backfilled on write.
	return PieceMetadata{
		Parent:            "main",
		CreatedFromBranch: "",
	}
}

// ReadPieceMetadata reads piece metadata from a worktree.
// Returns default metadata (parent=main) if file doesn't exist.
func ReadPieceMetadata(worktreePath string, fs core.FS) (*PieceMetadata, error) {
	mpDir, err := projectdir.WorktreeDir(worktreePath)
	if err != nil {
		return nil, err
	}
	metadataPath := filepath.Join(mpDir, pieceMetadataFilename)
	data, err := fs.ReadFile(metadataPath)
	if err != nil {
		if os.IsNotExist(err) {
			// Return default metadata for backward compatibility
			def := DefaultPieceMetadata()
			return &def, nil
		}
		return nil, fmt.Errorf("failed to read piece metadata: %w", err)
	}

	var metadata PieceMetadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		return nil, fmt.Errorf("failed to parse piece metadata: %w", err)
	}

	return &metadata, nil
}

// WritePieceMetadata writes piece metadata to a worktree
func WritePieceMetadata(worktreePath string, metadata PieceMetadata, fs core.FS) error {
	// Ensure the monkeypuzzle state directory exists
	mpDir, err := projectdir.WorktreeDir(worktreePath)
	if err != nil {
		return err
	}
	if err := fs.MkdirAll(mpDir, DefaultDirPerm); err != nil {
		return fmt.Errorf("failed to create monkeypuzzle directory: %w", err)
	}

	// Backfill: a piece created before ids existed earns one at its next
	// metadata write, and keeps it from then on.
	if metadata.ID == "" {
		metadata.ID = NewPieceID()
	}

	data, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal piece metadata: %w", err)
	}

	// Write-temp-then-rename: a reader never sees a torn file, even with
	// concurrent writers (agent report hooks fire whenever agents feel like it).
	metadataPath := filepath.Join(mpDir, pieceMetadataFilename)
	tmpPath := metadataPath + ".tmp"
	if err := fs.WriteFile(tmpPath, data, initcmd.DefaultFilePerm); err != nil {
		return fmt.Errorf("failed to write piece metadata: %w", err)
	}
	if err := fs.Rename(tmpPath, metadataPath); err != nil {
		return fmt.Errorf("failed to write piece metadata: %w", err)
	}

	return nil
}

// LockPieceMetadata serializes read-modify-write cycles on a piece's metadata
// when the FS supports locking (real filesystems; MemoryFS in tests does
// not). Returns an unlock func, which is a no-op when locking is unavailable.
func LockPieceMetadata(worktreePath string, fs core.FS) (func(), error) {
	locker, ok := fs.(core.FileLocker)
	if !ok {
		return func() {}, nil
	}
	mpDir, err := projectdir.WorktreeDir(worktreePath)
	if err != nil {
		return nil, err
	}
	if err := fs.MkdirAll(mpDir, DefaultDirPerm); err != nil {
		return nil, err
	}
	return locker.LockFile(filepath.Join(mpDir, pieceMetadataFilename+".lock"))
}

// UpdatePieceMetadata applies change to the current metadata under its lock, so
// fields written by other processes survive. change must not take the lock.
func UpdatePieceMetadata(worktreePath string, fs core.FS, change func(*PieceMetadata)) error {
	unlock, err := LockPieceMetadata(worktreePath, fs)
	if err != nil {
		return err
	}
	defer unlock()

	metadata, err := ReadPieceMetadata(worktreePath, fs)
	if err != nil {
		return err
	}
	change(metadata)
	return WritePieceMetadata(worktreePath, *metadata, fs)
}

// UpdateHumanQuestion replaces the recorded question, or clears it when
// question is empty. The metadata lock also protects agent reports.
func UpdateHumanQuestion(worktreePath string, fs core.FS, question string) (*HumanQuestion, error) {
	unlock, err := LockPieceMetadata(worktreePath, fs)
	if err != nil {
		return nil, err
	}
	defer unlock()

	meta, err := ReadPieceMetadata(worktreePath, fs)
	if err != nil {
		return nil, err
	}
	if question == "" {
		if meta.NeedsHuman == nil {
			return nil, nil
		}
		meta.NeedsHuman = nil
	} else {
		meta.NeedsHuman = &HumanQuestion{Question: question, AskedAt: time.Now().UTC()}
	}
	if err := WritePieceMetadata(worktreePath, *meta, fs); err != nil {
		return nil, err
	}
	return meta.NeedsHuman, nil
}

// GetPieceChildren returns the names of all pieces that have the given piece as their parent.
// It scans all pieces in the piecesDir and returns those whose metadata.Parent matches pieceName.
func GetPieceChildren(pieceName string, piecesDir string, fs core.FS) ([]string, error) {
	entries, err := fs.ReadDir(piecesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, fmt.Errorf("failed to read pieces directory: %w", err)
	}

	var children []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		candidateName := entry.Name()
		candidatePath := filepath.Join(piecesDir, candidateName)

		metadata, err := ReadPieceMetadata(candidatePath, fs)
		if err != nil {
			// Log warning for unexpected errors (ReadPieceMetadata returns default if file doesn't exist)
			fmt.Fprintf(os.Stderr, "warning: skipping %s: %v\n", candidateName, err)
			continue
		}

		if metadata.Parent == pieceName {
			children = append(children, candidateName)
		}
	}

	return children, nil
}

// HasChildren returns true if the given piece has any child pieces.
// This is useful for blocking merge operations when children exist.
func HasChildren(pieceName string, piecesDir string, fs core.FS) (bool, error) {
	children, err := GetPieceChildren(pieceName, piecesDir, fs)
	if err != nil {
		return false, err
	}
	return len(children) > 0, nil
}

// EnsurePieceID returns a piece's durable id, assigning and persisting one if
// the piece predates ids. Listing pieces never writes, so this is how a caller
// that actually needs the id materialises it.
func EnsurePieceID(worktreePath string, fs core.FS) (string, error) {
	unlock, err := LockPieceMetadata(worktreePath, fs)
	if err != nil {
		return "", err
	}
	defer unlock()

	metadata, err := ReadPieceMetadata(worktreePath, fs)
	if err != nil {
		return "", err
	}
	if metadata.ID != "" {
		return metadata.ID, nil
	}
	metadata.ID = NewPieceID()
	if err := WritePieceMetadata(worktreePath, *metadata, fs); err != nil {
		return "", err
	}
	return metadata.ID, nil
}
