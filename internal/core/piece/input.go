package piece

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// PieceInfo contains information about a created piece worktree.
// It includes the piece name, worktree path, and associated tmux session name.
type PieceInfo struct {
	HandoverPath string `json:"handover_path,omitempty"`
	// ID is the piece's durable identifier; see PieceMetadata.ID.
	ID string `json:"id,omitempty"`
	// Name is the unique identifier for this piece (e.g., "piece-20250127-143022")
	Name string `json:"name"`
	// WorktreePath is the absolute path to the git worktree directory
	WorktreePath string `json:"worktree_path"`
	// SessionName is the name of the tmux session created for this piece
	SessionName string `json:"session_name"`
	// Host is the box a placed piece was created on; WorktreePath is then a
	// path on that box. Empty for local pieces.
	Host string `json:"host,omitempty"`
}

// PieceStatus contains information about the current piece status.
// It indicates whether the current directory is in a piece worktree or the main repository.
type PieceStatus struct {
	HandoverPath string `json:"handover_path,omitempty"`
	// InPiece is true if the current directory is within a piece worktree
	InPiece bool `json:"in_piece"`
	// ID is the piece's durable identifier; see PieceMetadata.ID.
	ID string `json:"id,omitempty"`
	// PieceName is the name of the piece, only set when InPiece is true
	PieceName string `json:"piece_name,omitempty"`
	// WorktreePath is the path to the worktree, only set when InPiece is true
	WorktreePath string `json:"worktree_path,omitempty"`
	// RepoRoot is the path to the main repository root
	RepoRoot   string         `json:"repo_root,omitempty"`
	NeedsHuman *HumanQuestion `json:"needs_human,omitempty"`
}

// PieceHierarchyStatus extends PieceStatus with hierarchy information.
// It includes parent/child relationships, stack depth, and merge readiness.
type PieceHierarchyStatus struct {
	PieceStatus
	// Parent is the parent piece name, or "main" if this is a root piece
	Parent string `json:"parent,omitempty"`
	// Children is the list of child piece names
	Children []string `json:"children,omitempty"`
	// StackDepth is the depth of this piece in the stack (1 = direct child of main, 2 = grandchild, etc.)
	StackDepth int `json:"stack_depth,omitempty"`
	// CanMerge is true if this piece can be merged (no children, or all children are merged)
	CanMerge bool `json:"can_merge,omitempty"`
}

// PieceListItem represents a piece available for switching.
type PieceListItem struct {
	// ID is the piece's durable identifier; see PieceMetadata.ID. Empty for a
	// piece created before ids existed that has not been written since.
	ID           string `json:"id,omitempty"`
	Name         string `json:"name"`
	WorktreePath string `json:"worktree_path"`
	SessionName  string `json:"session_name"`
	HasSession   bool   `json:"has_session"`
	// Branch is the git branch checked out in the piece worktree. It usually
	// equals Name, but differs for adopted branches (e.g. "feat/add-foo" →
	// piece "add-foo") and pieces created with an explicit branch name.
	Branch  string    `json:"branch,omitempty"`
	ModTime time.Time `json:"mod_time"`
	Parent  string    `json:"parent,omitempty"` // Parent piece name, or "main" for root pieces
	// AgentStatus is the aggregate of the piece's reported agents (blocked >
	// working > done > idle); empty when no agents have reported.
	AgentStatus string `json:"agent_status,omitempty"`
	// AgentCounts is the per-status agent count behind the aggregate.
	AgentCounts map[string]int `json:"agent_counts,omitempty"`
	NeedsHuman  *HumanQuestion `json:"needs_human,omitempty"`
	// Host is the box a placed piece lives on (`mp create --remote`); empty
	// for local pieces. When set, WorktreePath is a path on that box.
	Host string `json:"host,omitempty"`
	// State is the placed piece's last known box-side state: "unknown" until
	// refreshed, "pending" while its create is in flight. Empty for local
	// pieces.
	State string `json:"state,omitempty"`
}

// SwitchResult contains the result of a switch operation.
type SwitchResult struct {
	Piece  PieceListItem `json:"piece"`
	Method string        `json:"method"` // "tmux-switch", "tmux-attach", "path"
}

// NewPieceInput holds input for the piece create command.
type NewPieceInput struct {
	HandoverMarkdown string `json:"handover_markdown,omitempty"`
	Handover         string `json:"handover,omitempty"` // Source file, or "-" for CLI stdin.
	Name             string `json:"name,omitempty"`
	Prompt           string `json:"prompt,omitempty"`
	Parent           string `json:"parent,omitempty"` // Parent piece name, defaults to "main"
	// Branch names the new git branch verbatim (slashes allowed). Defaults to
	// the piece name, preserving the historical branch == piece invariant.
	Branch           string `json:"branch,omitempty"`
	SkipSwitch       bool   `json:"skip_switch,omitempty"`
	OverwriteSession bool   `json:"overwrite_session,omitempty"`
	// Remote places the piece on this ssh box instead of a local worktree
	// (`mp create --remote=<box>`). Handled at the CLI layer.
	Remote string `json:"remote,omitempty"`
}

// NewPieceSchema returns an example input document for piece create input.
func NewPieceSchema() ([]byte, error) {
	schema := map[string]any{
		"name":              "",
		"prompt":            "",
		"handover":          "",
		"handover_markdown": "",
		"parent":            "main",
		"branch":            "",
		"skip_switch":       false,
		"overwrite_session": false,
		"remote":            "",
	}
	return json.MarshalIndent(schema, "", "  ")
}

// ParseNewPieceJSON parses JSON input into NewPieceInput.
func ParseNewPieceJSON(data []byte) (NewPieceInput, error) {
	var input NewPieceInput
	if err := json.Unmarshal(data, &input); err != nil {
		return NewPieceInput{}, fmt.Errorf("invalid JSON: %w", err)
	}
	return input, nil
}

// ValidateNewPieceInput validates the input.
// A handover can supply the name when the caller omits it.
func ValidateNewPieceInput(input NewPieceInput) error {
	hasName := strings.TrimSpace(input.Name) != ""
	hasPrompt := strings.TrimSpace(input.Prompt) != ""

	if input.Handover != "" && input.HandoverMarkdown != "" {
		return fmt.Errorf("provide a handover file or Markdown, not both")
	}
	if input.Handover != "" || input.HandoverMarkdown != "" {
		if hasPrompt {
			return fmt.Errorf("choose either --prompt or --handover")
		}
		if input.Remote != "" {
			return fmt.Errorf("--handover needs a local worktree; run mp create on the target host")
		}
	} else if !hasName && !hasPrompt {
		return fmt.Errorf("must specify name or prompt or handover")
	}
	return nil
}

// WithNewPieceDefaults returns input with whitespace trimmed and defaults applied.
// When Prompt is set and Name is empty, derives name from prompt.
func WithNewPieceDefaults(input NewPieceInput) NewPieceInput {
	parent := strings.TrimSpace(input.Parent)
	if parent == "" {
		parent = "main"
	}
	prompt := strings.TrimSpace(input.Prompt)
	name := strings.TrimSpace(input.Name)

	// Derive name from prompt if not explicitly set
	if prompt != "" && name == "" {
		name = SanitizePieceName(prompt)
	}

	return NewPieceInput{
		Name:             name,
		Handover:         input.Handover,
		HandoverMarkdown: input.HandoverMarkdown,
		Prompt:           prompt,
		Parent:           parent,
		Branch:           strings.TrimSpace(input.Branch),
		SkipSwitch:       input.SkipSwitch,
		OverwriteSession: input.OverwriteSession,
		Remote:           strings.TrimSpace(input.Remote),
	}
}

// SwitchTargetKind classifies what a free-form switch target resolved to.
type SwitchTargetKind int

const (
	// TargetMain means the target names the trunk ("main"/"master"): attach the
	// project's main worktree session.
	TargetMain SwitchTargetKind = iota
	// TargetPiece means an existing piece matched (by name, sanitized name, or
	// the branch checked out in its worktree): attach it.
	TargetPiece
	// TargetAdoptLocal means a local branch exists but is not a piece yet:
	// adopt it, then attach.
	TargetAdoptLocal
	// TargetAdoptRemote means only a remote ref matched (e.g. "origin/foo"):
	// fetch + adopt with a tracking branch, then attach.
	TargetAdoptRemote
	// TargetNew means nothing matched: creating a piece (with the target as the
	// verbatim branch name) is the only remaining interpretation.
	TargetNew
)

// SwitchTarget is the result of resolving a free-form switch target.
type SwitchTarget struct {
	Kind SwitchTargetKind
	// Piece is the matched piece; set only for TargetPiece.
	Piece *PieceListItem
	// Branch is the branch to adopt (verbatim, including any remote prefix) or
	// to create; empty for TargetMain and TargetPiece.
	Branch string
	// PieceName is the piece name an adopt/create would derive from Branch.
	PieceName string
}

// AbandonInput holds input for the piece abandon command.
type AbandonInput struct {
	Name         string `json:"name"`
	Force        bool   `json:"force,omitempty"`
	DeleteBranch bool   `json:"delete_branch,omitempty"`
}

// AbandonSchema returns an example input document for piece abandon input.
func AbandonSchema() ([]byte, error) {
	schema := map[string]any{
		"name":          "",
		"force":         false,
		"delete_branch": false,
	}
	return json.MarshalIndent(schema, "", "  ")
}

// ParseAbandonJSON parses JSON input into AbandonInput.
func ParseAbandonJSON(data []byte) (AbandonInput, error) {
	var input AbandonInput
	if err := json.Unmarshal(data, &input); err != nil {
		return AbandonInput{}, fmt.Errorf("invalid JSON: %w", err)
	}
	return input, nil
}

// ValidateAbandonInput validates the abandon input.
func ValidateAbandonInput(input AbandonInput) error {
	if strings.TrimSpace(input.Name) == "" {
		return fmt.Errorf("name is required")
	}
	return nil
}

// WithAbandonDefaults returns input with whitespace trimmed.
func WithAbandonDefaults(input AbandonInput) AbandonInput {
	return AbandonInput{
		Name:         strings.TrimSpace(input.Name),
		Force:        input.Force,
		DeleteBranch: input.DeleteBranch,
	}
}

// UpdateInput holds input for the piece update command.
type UpdateInput struct {
	// Main is the trunk branch name (canonical key).
	Main string `json:"main,omitempty"`
	// MainBranch is the deprecated alias for Main.
	MainBranch string `json:"main_branch,omitempty"`
}

// UpdateResult contains the result of an update operation.
type UpdateResult struct {
	PieceName  string `json:"piece_name"`
	MainBranch string `json:"main_branch"`
	Status     string `json:"status"` // "updated", "already-up-to-date"
}

// UpdateSchema returns an example input document for piece update input.
func UpdateSchema() ([]byte, error) {
	schema := map[string]any{
		"main": "main",
	}
	return json.MarshalIndent(schema, "", "  ")
}

// ParseUpdateJSON parses JSON input into UpdateInput.
func ParseUpdateJSON(data []byte) (UpdateInput, error) {
	var input UpdateInput
	if err := json.Unmarshal(data, &input); err != nil {
		return UpdateInput{}, fmt.Errorf("invalid JSON: %w", err)
	}
	return input, nil
}

// WithUpdateDefaults returns input with defaults applied.
func WithUpdateDefaults(input UpdateInput) UpdateInput {
	mainBranch := firstNonEmpty(input.Main, input.MainBranch, "main")
	return UpdateInput{Main: mainBranch, MainBranch: mainBranch}
}

// firstNonEmpty returns the first value that isn't blank after trimming.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// SyncInput holds input for the piece sync command.
type SyncInput struct {
	// Main is the trunk branch name, used when the piece's parent is "main".
	Main string `json:"main,omitempty"`
	// MainBranch is the deprecated alias for Main.
	MainBranch string `json:"main_branch,omitempty"`
	// From is an explicit ref to sync from (e.g. "origin/parent-branch",
	// "upstream/main"). Overrides the default origin/<parent> resolution.
	From string `json:"from,omitempty"`
	// Local syncs from the local parent branch instead of origin's version.
	Local bool `json:"local,omitempty"`
}

// SyncResult contains the result of a sync operation.
type SyncResult struct {
	PieceName string `json:"piece_name"`
	// Parent is the piece's parent as recorded in metadata ("main" for root pieces).
	Parent string `json:"parent"`
	// MergedRef is the ref that was merged into the piece (e.g. "origin/parent" or "parent").
	MergedRef string `json:"merged_ref"`
	// Source is where the parent came from: "origin", "local", or "override".
	Source string `json:"source"`
	Status string `json:"status"` // "synced"
}

// SyncPieceSchema returns an example input document for piece sync input.
func SyncPieceSchema() ([]byte, error) {
	schema := map[string]any{
		"main":  "main",
		"from":  "",
		"local": false,
	}
	return json.MarshalIndent(schema, "", "  ")
}

// ParseSyncJSON parses JSON input into SyncInput.
func ParseSyncJSON(data []byte) (SyncInput, error) {
	var input SyncInput
	if err := json.Unmarshal(data, &input); err != nil {
		return SyncInput{}, fmt.Errorf("invalid JSON: %w", err)
	}
	return input, nil
}

// WithSyncDefaults returns input with whitespace trimmed and defaults applied.
func WithSyncDefaults(input SyncInput) SyncInput {
	mainBranch := firstNonEmpty(input.Main, input.MainBranch, "main")
	return SyncInput{
		Main:       mainBranch,
		MainBranch: mainBranch,
		From:       strings.TrimSpace(input.From),
		Local:      input.Local,
	}
}

// Reparent strategies for merging a piece that has child pieces.
const (
	ReparentRebase = "rebase" // rebase descendants onto the merge target (rewrites history)
	ReparentMerge  = "merge"  // merge the target into direct children (no history rewrite)
)

// MergeInput holds input for the piece merge command.
type MergeInput struct {
	// Main is the trunk branch name (canonical key).
	Main string `json:"main,omitempty"`
	// MainBranch is the deprecated alias for Main.
	MainBranch string `json:"main_branch,omitempty"`
	Force      bool   `json:"force,omitempty"` // Force merge even if piece has children (children are NOT re-homed)
	// ReparentChildren, when true, allows merging a piece that has child pieces:
	// each descendant is re-homed onto the merge target and its parent metadata
	// re-pointed accordingly.
	ReparentChildren bool `json:"reparent_children,omitempty"`
	// ReparentStrategy is "rebase" (default) or "merge"; only used when
	// ReparentChildren is true.
	ReparentStrategy string `json:"reparent_strategy,omitempty"`
	// NoUpdateCheck merges even when the target has commits the piece lacks
	// (conflicts then surface from git).
	NoUpdateCheck bool `json:"no_update_check,omitempty"`
	// Strategy overrides the configured merge strategy for this call:
	// "local" or "forge". Empty defers to project then user config.
	Strategy string `json:"strategy,omitempty"`
}

// MergeResult contains the result of a merge operation.
type MergeResult struct {
	PieceName          string   `json:"piece_name"`
	PieceBranch        string   `json:"piece_branch"`
	TargetBranch       string   `json:"target_branch"` // The branch merged into (parent or main)
	Status             string   `json:"status"`        // "merged"
	ReparentedChildren []string `json:"reparented_children,omitempty"`
	// UpdateCheckSkipped is set when the target was ahead and the update gate
	// was bypassed (--no-update-check or config).
	UpdateCheckSkipped bool `json:"update_check_skipped,omitempty"`
	// Strategy is the route the merge actually took: "local" or "forge".
	Strategy string `json:"strategy,omitempty"`
	// PRNumber is the PR/MR merged under the forge strategy.
	PRNumber int `json:"pr_number,omitempty"`
}

// MergeSchema returns an example input document for piece merge input.
func MergeSchema() ([]byte, error) {
	schema := map[string]any{
		"main":              "main",
		"force":             false,
		"reparent_children": false,
		"reparent_strategy": ReparentRebase,
		"no_update_check":   false,
		"strategy":          MergeLocal,
	}
	return json.MarshalIndent(schema, "", "  ")
}

// ValidateMergeInput checks the reparent and merge strategies are recognised.
func ValidateMergeInput(input MergeInput) error {
	switch input.ReparentStrategy {
	case "", ReparentRebase, ReparentMerge:
	default:
		return fmt.Errorf("invalid reparent strategy %q (valid: %s, %s)", input.ReparentStrategy, ReparentRebase, ReparentMerge)
	}
	// Caught here rather than deep inside MergePiece, which resolves the
	// strategy only after the piece has been located and its children checked.
	if _, err := ParseMergeStrategy(input.Strategy); err != nil {
		return err
	}
	return nil
}

// ParseMergeJSON parses JSON input into MergeInput.
func ParseMergeJSON(data []byte) (MergeInput, error) {
	var input MergeInput
	if err := json.Unmarshal(data, &input); err != nil {
		return MergeInput{}, fmt.Errorf("invalid JSON: %w", err)
	}
	return input, nil
}

// WithMergeDefaults returns input with defaults applied.
func WithMergeDefaults(input MergeInput) MergeInput {
	mainBranch := firstNonEmpty(input.Main, input.MainBranch, "main")
	strategy := strings.TrimSpace(input.ReparentStrategy)
	if input.ReparentChildren && strategy == "" {
		strategy = ReparentRebase
	}
	return MergeInput{
		Main:             mainBranch,
		MainBranch:       mainBranch,
		Force:            input.Force,
		ReparentChildren: input.ReparentChildren,
		ReparentStrategy: strategy,
		NoUpdateCheck:    input.NoUpdateCheck,
		Strategy:         strings.TrimSpace(input.Strategy),
	}
}

// CleanupInput holds input for the piece cleanup command.
type CleanupInput struct {
	// Main is the trunk branch name (canonical key).
	Main string `json:"main,omitempty"`
	// MainBranch is the deprecated alias for Main.
	MainBranch string `json:"main_branch,omitempty"`
	DryRun     bool   `json:"dry_run,omitempty"`
	// Apply performs the cleanup for real (the opt-in to remove worktrees and
	// prune projects). Cleanup is dry-run by default; without Apply a
	// non-interactive invocation only previews.
	Apply bool `json:"apply,omitempty"`
}

// CleanupSchema returns an example input document for piece cleanup input.
func CleanupSchema() ([]byte, error) {
	schema := map[string]any{
		"main":    "main",
		"dry_run": false,
		"apply":   false,
	}
	return json.MarshalIndent(schema, "", "  ")
}

// ParseCleanupJSON parses JSON input into CleanupInput.
func ParseCleanupJSON(data []byte) (CleanupInput, error) {
	var input CleanupInput
	if err := json.Unmarshal(data, &input); err != nil {
		return CleanupInput{}, fmt.Errorf("invalid JSON: %w", err)
	}
	return input, nil
}

// WithCleanupDefaults returns input with defaults applied.
func WithCleanupDefaults(input CleanupInput) CleanupInput {
	mainBranch := firstNonEmpty(input.Main, input.MainBranch, "main")
	return CleanupInput{
		Main:       mainBranch,
		MainBranch: mainBranch,
		DryRun:     input.DryRun,
		Apply:      input.Apply,
	}
}

// FlattenInput holds input for the flatten command.
type FlattenInput struct {
	Force          bool `json:"force,omitempty"`
	DeleteBranches bool `json:"delete_branches,omitempty"`
	DryRun         bool `json:"dry_run,omitempty"`
	// Apply performs the flatten for real. Flatten is dry-run by default for
	// non-interactive callers; without Apply they only preview.
	Apply bool `json:"apply,omitempty"`
}

// FlattenSchema returns an example input document for flatten input.
func FlattenSchema() ([]byte, error) {
	schema := map[string]any{
		"force":           false,
		"delete_branches": false,
		"dry_run":         false,
		"apply":           false,
	}
	return json.MarshalIndent(schema, "", "  ")
}

// ParseFlattenJSON parses JSON input into FlattenInput.
func ParseFlattenJSON(data []byte) (FlattenInput, error) {
	var input FlattenInput
	if err := json.Unmarshal(data, &input); err != nil {
		return FlattenInput{}, fmt.Errorf("invalid JSON: %w", err)
	}
	return input, nil
}

// DoneInput holds input for the piece done command.
type DoneInput struct {
	// Main is the trunk branch name (canonical key).
	Main string `json:"main,omitempty"`
	// MainBranch is the deprecated alias for Main.
	MainBranch string `json:"main_branch,omitempty"`
	// Force cleans up even when the branch is not merged (branch kept locally).
	Force bool `json:"force,omitempty"`
}

// DoneResult contains the result of a done operation.
type DoneResult struct {
	PieceName    string `json:"piece_name"`
	WorktreePath string `json:"worktree_path"`
	MainPath     string `json:"main_path"`
	Cleaned      bool   `json:"cleaned"`
	// Forced is set when the merge gate was bypassed (--force or config).
	Forced bool `json:"forced,omitempty"`
	// ReparentedChildren lists child pieces re-homed onto this piece's parent.
	ReparentedChildren []string `json:"reparented_children,omitempty"`
}

// DoneSchema returns an example input document for piece done input.
func DoneSchema() ([]byte, error) {
	schema := map[string]any{
		"main":  "main",
		"force": false,
	}
	return json.MarshalIndent(schema, "", "  ")
}

// ParseDoneJSON parses JSON input into DoneInput.
func ParseDoneJSON(data []byte) (DoneInput, error) {
	var input DoneInput
	if err := json.Unmarshal(data, &input); err != nil {
		return DoneInput{}, fmt.Errorf("invalid JSON: %w", err)
	}
	return input, nil
}

// WithDoneDefaults returns input with defaults applied.
func WithDoneDefaults(input DoneInput) DoneInput {
	mainBranch := firstNonEmpty(input.Main, input.MainBranch, "main")
	return DoneInput{Main: mainBranch, MainBranch: mainBranch, Force: input.Force}
}

// AdoptPieceInput holds input for the piece adopt command.
// Converts an existing git branch to a piece.
type AdoptPieceInput struct {
	Branch   string `json:"branch,omitempty"`    // Branch to adopt (defaults to current branch)
	Name     string `json:"name,omitempty"`      // Override piece name (defaults to branch name)
	Parent   string `json:"parent,omitempty"`    // Parent piece name (defaults to "main")
	RepoRoot string `json:"repo_root,omitempty"` // Explicit repo root (defaults to resolving from cwd)
}

// AdoptPieceSchema returns an example input document for piece adopt input.
func AdoptPieceSchema() ([]byte, error) {
	schema := map[string]any{
		"branch":    "",
		"name":      "",
		"parent":    "main",
		"repo_root": "",
	}
	return json.MarshalIndent(schema, "", "  ")
}

// ParseAdoptPieceJSON parses JSON input into AdoptPieceInput.
func ParseAdoptPieceJSON(data []byte) (AdoptPieceInput, error) {
	var input AdoptPieceInput
	if err := json.Unmarshal(data, &input); err != nil {
		return AdoptPieceInput{}, fmt.Errorf("invalid JSON: %w", err)
	}
	return input, nil
}

// WithAdoptPieceDefaults returns input with defaults applied.
func WithAdoptPieceDefaults(input AdoptPieceInput) AdoptPieceInput {
	parent := strings.TrimSpace(input.Parent)
	if parent == "" {
		parent = "main"
	}
	return AdoptPieceInput{
		Branch:   strings.TrimSpace(input.Branch),
		Name:     strings.TrimSpace(input.Name),
		Parent:   parent,
		RepoRoot: strings.TrimSpace(input.RepoRoot),
	}
}
