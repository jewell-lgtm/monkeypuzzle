package piece

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jewell-lgtm/monkeypuzzle/internal/adapters"
	"github.com/jewell-lgtm/monkeypuzzle/internal/core"
	"github.com/jewell-lgtm/monkeypuzzle/internal/core/history"
	initcmd "github.com/jewell-lgtm/monkeypuzzle/internal/core/init"
	"github.com/jewell-lgtm/monkeypuzzle/internal/core/session"
	"github.com/jewell-lgtm/monkeypuzzle/internal/projectdir"
)

const (
	// DefaultDirPerm is the default permission for directories (0755 = rwxr-xr-x)
	DefaultDirPerm = 0755
)

// Handler executes piece-related commands
type Handler struct {
	deps core.Deps
	git  *adapters.Git
	// mergeStrategyDefault is the user-level merge strategy fallback.
	mergeStrategyDefault string
	mux                  core.Multiplexer
	hooks                *HookRunner
	// doneRequireMerged mirrors the user config key done_require_merged:
	// when false, DonePiece cleans up unmerged pieces without --force.
	doneRequireMerged bool
	// mergeRequireUpdated mirrors the user config key merge_require_updated:
	// when false, MergePiece proceeds even if the target is ahead.
	mergeRequireUpdated bool
}

// NewHandler creates a new piece handler with dependencies.
// Uses NoopMultiplexer by default. Use NewHandlerWithMultiplexer to specify a multiplexer.
func NewHandler(deps core.Deps) *Handler {
	return NewHandlerWithMultiplexer(deps, adapters.NewNoopMultiplexer())
}

// NewHandlerWithMultiplexer creates a new piece handler with a specific multiplexer.
func NewHandlerWithMultiplexer(deps core.Deps, mux core.Multiplexer) *Handler {
	return &Handler{
		deps:                deps,
		git:                 adapters.NewGit(deps.Exec),
		mux:                 mux,
		hooks:               NewHookRunner(deps),
		doneRequireMerged:   true,
		mergeRequireUpdated: true,
	}
}

// SetDoneRequireMerged applies the done_require_merged user config key.
func (h *Handler) SetDoneRequireMerged(v bool) {
	h.doneRequireMerged = v
}

// SetMergeRequireUpdated applies the merge_require_updated user config key.
func (h *Handler) SetMergeRequireUpdated(v bool) {
	h.mergeRequireUpdated = v
}

// CreatePieceOptions configures piece creation behavior
type CreatePieceOptions struct {
	HandoverReader   io.Reader // Only used for --handover -.
	handover         *handover
	OverwriteSession bool   // If true, replace existing main repo session
	Parent           string // Parent piece name, defaults to "main"
	// RepoRoot, when set, anchors creation at this main repo root instead of
	// resolving from the current working directory. Lets callers create a piece
	// from inside a worktree (e.g. `mp stack append`) without scoping the pieces
	// dir to the worktree.
	RepoRoot string
	// Branch, when set, names the new git branch verbatim (slashes allowed)
	// instead of defaulting to the piece name.
	Branch string
}

// CreatePieceWithInput creates a piece from validated input.
// Routes to CreatePieceFromPrompt if Prompt is set, otherwise CreatePiece.
func (h *Handler) CreatePieceWithInput(ctx context.Context, input NewPieceInput, opts CreatePieceOptions) (PieceInfo, error) {
	// Pass parent from input to options
	opts.Parent = input.Parent
	if opts.Parent == "" {
		opts.Parent = "main"
	}
	if opts.Branch == "" {
		opts.Branch = input.Branch
	}

	if input.Handover != "" || input.HandoverMarkdown != "" {
		if err := ValidateNewPieceInput(input); err != nil {
			return PieceInfo{}, err
		}
		if input.HandoverMarkdown != "" {
			input.Handover = "-"
			opts.HandoverReader = strings.NewReader(input.HandoverMarkdown)
		}
		brief, err := readHandover(input.Handover, opts.HandoverReader)
		if err != nil {
			return PieceInfo{}, err
		}
		opts.handover = brief
		if input.Name == "" {
			input.Name = brief.name
		}
	}
	if input.Prompt != "" {
		return h.CreatePieceFromPrompt(ctx, input.Name, input.Prompt, opts)
	}
	return h.CreatePiece(ctx, input.Name, opts)
}

// CreatePiece creates a new git worktree for a piece.
// If pieceName is provided and non-empty, it will be used (after checking it doesn't exist).
// If pieceName is empty, a name will be generated automatically.
// Session management is handled separately by SwitchPiece.
func (h *Handler) CreatePiece(ctx context.Context, pieceName string, opts CreatePieceOptions) (PieceInfo, error) {
	// Resolve repo root: prefer an explicit one (lets callers create from inside a
	// worktree), otherwise detect from the current working directory.
	var wd string
	repoRoot := strings.TrimSpace(opts.RepoRoot)
	if repoRoot != "" {
		wd = repoRoot
	} else {
		var err error
		wd, err = os.Getwd()
		if err != nil {
			return PieceInfo{}, fmt.Errorf("failed to get working directory: %w", err)
		}
		// Resolve to the *main* repo root, not `git rev-parse --show-toplevel`:
		// from inside a piece worktree the latter returns the worktree itself,
		// which would nest the new piece (and its registry entry) under it.
		repoRoot, err = h.git.GetMainRepoRoot(ctx, wd)
		if err != nil {
			return PieceInfo{}, fmt.Errorf("not in a git repository: %w", err)
		}
	}

	// Get current branch before creating worktree (for piece metadata)
	currentBranch, err := h.git.CurrentBranch(ctx, wd)
	if err != nil {
		// Non-fatal: use empty string if we can't determine branch
		currentBranch = ""
	}

	// Get pieces directory (scoped to this repo)
	piecesDir, err := getPiecesDir(repoRoot)
	if err != nil {
		return PieceInfo{}, fmt.Errorf("failed to get pieces directory: %w", err)
	}
	if opts.handover != nil {
		state := filepath.ToSlash(projectdir.RelDir(repoRoot))
		if strings.EqualFold(opts.handover.path, state) || strings.HasPrefix(strings.ToLower(opts.handover.path), strings.ToLower(state)+"/") {
			return PieceInfo{}, fmt.Errorf("handover_path must be outside the mp state directory %s", state)
		}
	}
	h.ensureStateExcluded(ctx, repoRoot)

	// Use provided name or generate one
	if pieceName == "" {
		var err error
		pieceName, err = h.GeneratePieceName(piecesDir)
		if err != nil {
			return PieceInfo{}, fmt.Errorf("failed to generate piece name: %w", err)
		}
	} else {
		// Sanitize the provided name (convert spaces to hyphens, lowercase, etc.)
		pieceName = SanitizePieceName(pieceName)
		// Validate that the sanitized name doesn't already exist (as a
		// worktree here or as a placement on a box)
		if taken, err := h.PieceExists(repoRoot, pieceName); err != nil {
			return PieceInfo{}, err
		} else if taken {
			return PieceInfo{}, fmt.Errorf("%w: %q in %s", ErrPieceExists, pieceName, repoRoot)
		}
	}

	// Create pieces directory if it doesn't exist
	if err := h.deps.FS.MkdirAll(piecesDir, DefaultDirPerm); err != nil {
		return PieceInfo{}, fmt.Errorf("failed to create pieces directory at %s: %w", piecesDir, err)
	}

	// Determine parent and start point for worktree
	parent := opts.Parent
	if parent == "" {
		parent = "main"
	}

	// The new branch defaults to the piece name; an explicit opts.Branch names
	// it verbatim instead (e.g. "feat/login-rework" → piece "login-rework").
	newBranch := strings.TrimSpace(opts.Branch)
	if newBranch == "" {
		newBranch = pieceName
	} else if h.git.LocalBranchExists(ctx, repoRoot, newBranch) {
		return PieceInfo{}, fmt.Errorf("branch %q already exists; adopt it instead (mp adopt %s)", newBranch, newBranch)
	}

	// Create worktree
	worktreePath := filepath.Join(piecesDir, pieceName)
	if parent != "main" {
		// Branching from a parent piece - validate it exists and get its branch
		parentPath := filepath.Join(piecesDir, parent)
		if _, err := h.deps.FS.Stat(parentPath); err != nil {
			return PieceInfo{}, fmt.Errorf("parent piece %q not found", parent)
		}
		// The parent's branch name is the same as the parent piece name; the new
		// piece gets its own branch (defaulting to the piece name).
		if err := h.git.WorktreeAddFrom(ctx, repoRoot, worktreePath, newBranch, parent); err != nil {
			return PieceInfo{}, fmt.Errorf("failed to create worktree from parent %s: %w", parent, err)
		}
	} else {
		// Top-level piece: branch off the trunk's *remote* tip (origin/main) so a
		// new piece never inherits commits from whatever branch happens to be
		// checked out in the repo root. Fetch first to refresh the remote ref.
		// With no remote (local-only repo), fall back to the local trunk.
		trunk := h.repoMainBranch(ctx, repoRoot)
		startPoint := trunk
		if remote := h.trunkRemote(ctx, repoRoot); remote != "" {
			if err := h.git.Fetch(ctx, repoRoot, remote, trunk); err != nil {
				return PieceInfo{}, fmt.Errorf("failed to fetch %s/%s: %w", remote, trunk, err)
			}
			startPoint = remote + "/" + trunk
		}
		if err := h.git.WorktreeAddFrom(ctx, repoRoot, worktreePath, newBranch, startPoint); err != nil {
			return PieceInfo{}, fmt.Errorf("failed to create worktree at %s from %s: %w", worktreePath, startPoint, err)
		}
	}

	// Write piece metadata (parent-child relationship)
	pieceMetadata := PieceMetadata{
		ID:                NewPieceID(),
		Parent:            parent,
		CreatedFromBranch: currentBranch,
		PlacementHost:     h.hooks.placementHost,
		Stack:             []StackEntry{{Branch: newBranch, Base: parent}},
	}
	if opts.handover != nil {
		if err := h.installHandover(ctx, worktreePath, opts.handover); err != nil {
			return PieceInfo{}, fmt.Errorf("created %s at %s but could not install handover (setup skipped): %w", pieceName, worktreePath, err)
		}
		pieceMetadata.HandoverPath = opts.handover.path
	}
	if err := WritePieceMetadata(worktreePath, pieceMetadata, h.deps.FS); err != nil {
		// Non-fatal: log warning but continue
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("Failed to write piece metadata: %v", err),
		})
	}

	sessionName := h.pieceSessionName(repoRoot, pieceName)
	info := PieceInfo{
		ID:           pieceMetadata.ID,
		Name:         pieceName,
		WorktreePath: worktreePath,
		SessionName:  sessionName,
	}

	if opts.handover != nil {
		info.HandoverPath = filepath.Join(worktreePath, opts.handover.path)
	}
	// Run on-piece-create hook
	hookCtx := HookContext{
		PieceName:    pieceName,
		WorktreePath: worktreePath,
		RepoRoot:     repoRoot,
		Branch:       newBranch,
		Parent:       parent,
	}
	// MP_SESSION_NAME only when mp actually manages a session: a hook that
	// targets it (tmux send-keys …) would otherwise fail silently for a user
	// with no multiplexer.
	if !adapters.IsNoopMultiplexer(h.mux) {
		hookCtx.SessionName = sessionName
	}
	if err := h.hooks.RunHookDetached(repoRoot, HookOnPieceCreate, hookCtx); err != nil {
		// The hook runs fire-and-forget so its setup work (dependency installs,
		// submodule init) never blocks piece creation. Only a failure to *start*
		// it lands here, and it's non-fatal: keep the worktree and warn. The
		// hook's own output is in its log file.
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("on-piece-create hook failed to start (piece kept): %v", err),
		})
	}

	h.deps.Output.Write(core.Message{
		Type:    core.MsgSuccess,
		Content: fmt.Sprintf("Created piece %s from %s at %s", pieceName, parent, worktreePath),
		Data:    info,
	})

	return info, nil
}

// AdoptPiece converts an existing git branch into a piece.
// Must be run from the main repo (not a worktree).
// If input.Branch is provided, adopts that branch; otherwise uses current branch.
// Creates a worktree for the branch and sets up piece metadata.
func (h *Handler) AdoptPiece(ctx context.Context, input AdoptPieceInput) (PieceInfo, error) {
	// Determine the directory we use to probe git state. If the caller passes
	// an explicit RepoRoot, we trust it and skip the cwd-based discovery — this
	// lets callers like `mp switch` adopt a branch in a project other than the
	// one they're running from.
	var wd string
	var repoRoot string
	if strings.TrimSpace(input.RepoRoot) != "" {
		repoRoot = strings.TrimSpace(input.RepoRoot)
		wd = repoRoot
	} else {
		var err error
		wd, err = os.Getwd()
		if err != nil {
			return PieceInfo{}, fmt.Errorf("failed to get working directory: %w", err)
		}
		repoRoot, err = h.git.GetMainRepoRoot(ctx, wd)
		if err != nil {
			repoRoot, err = h.git.GetMainRepoRoot(ctx, wd)
			if err != nil {
				return PieceInfo{}, fmt.Errorf("not in a git repository: %w", err)
			}
		}
	}

	h.ensureStateExcluded(ctx, repoRoot)

	// Detect if we're inside a worktree — affects defaulting and clean check.
	// When the caller provides RepoRoot we treat it as a main repo (not a
	// worktree); the new entrypoint never points us at a worktree.
	gitDir, err := h.git.RevParseGitDir(ctx, wd)
	if err != nil {
		return PieceInfo{}, fmt.Errorf("failed to get git dir: %w", err)
	}
	inWorktree := h.git.IsWorktree(gitDir)

	// Determine branch to adopt. From a worktree, the current branch is the
	// piece's own branch (already a piece), so require an explicit --branch.
	branchToAdopt := strings.TrimSpace(input.Branch)
	if branchToAdopt == "" {
		if inWorktree {
			return PieceInfo{}, fmt.Errorf("--branch is required when running from inside a piece worktree")
		}
		branchToAdopt, err = h.git.CurrentBranch(ctx, wd)
		if err != nil {
			return PieceInfo{}, fmt.Errorf("failed to get current branch: %w", err)
		}
	}

	// Resolve remote-ref form (e.g. "origin/foo") by consulting the actual remotes.
	remoteName, remoteBranch := h.detectRemoteRef(ctx, repoRoot, branchToAdopt)
	isRemote := remoteName != ""

	// Disallow adopting main/master branches (after stripping the remote prefix).
	plainBranch := branchToAdopt
	if isRemote {
		plainBranch = remoteBranch
	}
	if plainBranch == "main" || plainBranch == "master" {
		return PieceInfo{}, fmt.Errorf("cannot adopt main or master branch as a piece")
	}

	// No clean-working-directory check: adopt always creates a *separate*
	// worktree via `git worktree add`, which neither requires a clean tree nor
	// touches the current checkout's files. The only case that would relocate the
	// current checkout — adopting the branch already checked out here — is blocked
	// up front by ensureBranchAdoptable, so uncommitted changes in wd are safe.

	// Determine piece name (use input.Name or branch name).
	pieceName := input.Name
	if pieceName == "" {
		pieceName = SanitizePieceName(StripBranchPrefix(plainBranch))
	} else {
		pieceName = SanitizePieceName(pieceName)
	}

	// Get pieces directory
	piecesDir, err := getPiecesDir(repoRoot)
	if err != nil {
		return PieceInfo{}, fmt.Errorf("failed to get pieces directory: %w", err)
	}

	// Check if piece name already exists (worktree here or placement on a box)
	if taken, err := h.PieceExists(repoRoot, pieceName); err != nil {
		return PieceInfo{}, err
	} else if taken {
		return PieceInfo{}, fmt.Errorf("%w: %q in %s", ErrPieceExists, pieceName, repoRoot)
	}

	// Create pieces directory if it doesn't exist
	if err := h.deps.FS.MkdirAll(piecesDir, DefaultDirPerm); err != nil {
		return PieceInfo{}, fmt.Errorf("failed to create pieces directory: %w", err)
	}

	// Determine parent
	parent := input.Parent
	if parent == "" {
		parent = "main"
	}

	worktreePath := filepath.Join(piecesDir, pieceName)

	if isRemote {
		// Fetch the remote branch, then add a worktree with a new local branch
		// tracking it.
		if err := h.git.Fetch(ctx, repoRoot, remoteName, remoteBranch); err != nil {
			return PieceInfo{}, err
		}
		if h.git.LocalBranchExists(ctx, repoRoot, remoteBranch) {
			return PieceInfo{}, fmt.Errorf("local branch %q already exists; pass --name to adopt under a different piece name, or adopt the local branch directly", remoteBranch)
		}
		if err := h.git.WorktreeAddTracking(ctx, repoRoot, worktreePath, remoteBranch, branchToAdopt); err != nil {
			return PieceInfo{}, err
		}
		// Record the local branch we just created as the adopted branch for
		// metadata + the success message.
		branchToAdopt = remoteBranch
	} else {
		// Local branch path. Git refuses to create a worktree for a branch that is
		// already checked out elsewhere, so first find who (if anyone) holds it:
		//   - the main worktree: free it by returning main to its main branch,
		//     carrying any work-in-progress into the new piece
		//   - a foreign worktree (e.g. created by an agent's worktree isolation):
		//     relocate the whole worktree into the pieces dir, uncommitted
		//     changes and all
		//   - a stale record whose directory is gone: prune it and adopt normally
		//   - another piece worktree: error — the branch is already a piece
		holder := h.worktreeHoldingBranch(ctx, repoRoot, branchToAdopt)
		// "Main worktree holds it" is detected by asking the main checkout for
		// its current branch rather than comparing paths: git reports worktree
		// paths as registered, which may differ from repoRoot through symlinks.
		mainHolds := false
		if holder != nil && !holder.Prunable {
			if cur, err := h.git.CurrentBranch(ctx, repoRoot); err == nil && cur == branchToAdopt {
				mainHolds = true
			}
		}
		movedWIP := false
		relocated := false
		switch {
		case holder == nil:
			// Branch is free; adopt normally below.
		case holder.Prunable:
			if err := h.git.WorktreePrune(ctx, repoRoot); err != nil {
				return PieceInfo{}, fmt.Errorf("branch %q was checked out in a worktree whose directory is gone, and pruning the stale record failed: %w", branchToAdopt, err)
			}
		case IsPathInside(holder.Path, piecesDir):
			return PieceInfo{}, fmt.Errorf("branch %q is already a piece (checked out at %s); use `mp switch` instead", branchToAdopt, holder.Path)
		case mainHolds:
			stashed, err := h.git.StashPush(ctx, repoRoot)
			if err != nil {
				return PieceInfo{}, fmt.Errorf("failed to stash main worktree changes before adopting %s: %w", branchToAdopt, err)
			}
			mainBranch := h.repoMainBranch(ctx, repoRoot)
			if err := h.git.Checkout(ctx, repoRoot, mainBranch); err != nil {
				if stashed {
					_ = h.git.StashPop(ctx, repoRoot) // best-effort restore
				}
				return PieceInfo{}, fmt.Errorf("failed to reset main worktree to %s before adopting %s: %w", mainBranch, branchToAdopt, err)
			}
			movedWIP = stashed
		case holder.Locked:
			return PieceInfo{}, fmt.Errorf("branch %q is checked out in a locked worktree at %s; run `git worktree unlock %s` first, then adopt again", branchToAdopt, holder.Path, holder.Path)
		default:
			// Foreign worktree: move it into the pieces dir. `git worktree move`
			// carries uncommitted changes with the directory.
			if err := h.git.WorktreeMove(ctx, repoRoot, holder.Path, worktreePath); err != nil {
				return PieceInfo{}, fmt.Errorf("branch %q is checked out in worktree %s and relocating it failed: %w", branchToAdopt, holder.Path, err)
			}
			relocated = true
		}
		if !relocated {
			if err := h.git.WorktreeAddExisting(ctx, repoRoot, worktreePath, branchToAdopt); err != nil {
				return PieceInfo{}, fmt.Errorf("failed to create worktree for branch %s: %w", branchToAdopt, err)
			}
		}
		if movedWIP {
			// The WIP was stashed from the main worktree; restore it into the new
			// piece so the branch's in-flight work travels with it. Git's stash is
			// shared across worktrees, so this pops the same entry here.
			if err := h.git.StashPop(ctx, worktreePath); err != nil {
				h.deps.Output.Write(core.Message{
					Type:    core.MsgWarning,
					Content: fmt.Sprintf("Carried-over changes left stashed (could not pop into %s: %v); run `git stash pop` there to restore them", pieceName, err),
				})
			}
		}
	}

	// Write piece metadata
	pieceMetadata := PieceMetadata{
		ID:                NewPieceID(),
		Parent:            parent,
		CreatedFromBranch: branchToAdopt,
		PlacementHost:     h.hooks.placementHost,
	}
	if err := WritePieceMetadata(worktreePath, pieceMetadata, h.deps.FS); err != nil {
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("Failed to write piece metadata: %v", err),
		})
	}

	sessionName := h.pieceSessionName(repoRoot, pieceName)
	info := PieceInfo{
		ID:           pieceMetadata.ID,
		Name:         pieceName,
		WorktreePath: worktreePath,
		SessionName:  sessionName,
	}

	// Run on-piece-create hook
	hookCtx := HookContext{
		PieceName:    pieceName,
		WorktreePath: worktreePath,
		RepoRoot:     repoRoot,
		SessionName:  sessionName,
		Branch:       branchToAdopt,
		Parent:       parent,
	}
	if err := h.hooks.RunHookDetached(repoRoot, HookOnPieceCreate, hookCtx); err != nil {
		// Fire-and-forget; only a failure to start lands here. Non-fatal: keep
		// the adopted worktree and warn. See CreatePiece.
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("on-piece-create hook failed to start (piece kept): %v", err),
		})
	}

	h.deps.Output.Write(core.Message{
		Type:    core.MsgSuccess,
		Content: fmt.Sprintf("Adopted branch %s as piece: %s at %s", branchToAdopt, pieceName, worktreePath),
		Data:    info,
	})
	h.record(repoRoot, "piece.adopted", pieceName, branchToAdopt, "", nil)

	return info, nil
}

// detectRemoteRef checks if branchRef has the form "<remote>/<name>" where
// <remote> is a configured git remote. Returns the remote and branch name when
// it matches; otherwise returns ("", "") so the caller treats branchRef as a
// local branch (which may itself contain slashes, e.g. "feature/foo").
func (h *Handler) detectRemoteRef(ctx context.Context, repoRoot, branchRef string) (string, string) {
	idx := strings.Index(branchRef, "/")
	if idx <= 0 || idx == len(branchRef)-1 {
		return "", ""
	}
	candidate := branchRef[:idx]
	remotes, err := h.git.Remotes(ctx, repoRoot)
	if err != nil {
		return "", ""
	}
	for _, r := range remotes {
		if r == candidate {
			return candidate, branchRef[idx+1:]
		}
	}
	return "", ""
}

// CreatePieceFromPrompt creates a new piece, recording the prompt it was
// created from in the piece's (gitignored) metadata.
func (h *Handler) CreatePieceFromPrompt(ctx context.Context, name, prompt string, opts CreatePieceOptions) (PieceInfo, error) {
	if prompt == "" {
		return PieceInfo{}, fmt.Errorf("prompt is empty")
	}

	// Derive name from prompt if not provided
	if name == "" {
		name = SanitizePieceName(prompt)
	}

	// Create the piece worktree
	info, err := h.CreatePiece(ctx, name, opts)
	if err != nil {
		return PieceInfo{}, err
	}

	// Record the prompt in piece metadata so `mp status` can surface it.
	metadata, err := ReadPieceMetadata(info.WorktreePath, h.deps.FS)
	if err != nil {
		def := DefaultPieceMetadata()
		metadata = &def
	}
	metadata.Prompt = prompt
	if err := WritePieceMetadata(info.WorktreePath, *metadata, h.deps.FS); err != nil {
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("Failed to record piece prompt: %v", err),
		})
	}

	return info, nil
}

// Status detects if we're currently in a piece worktree or main repo
func (h *Handler) Status(ctx context.Context, workDir string) (PieceStatus, error) {
	gitDir, err := h.git.RevParseGitDir(ctx, workDir)
	if err != nil {
		// Not in a git repo
		return PieceStatus{
			InPiece: false,
		}, nil
	}

	isWorktree := h.git.IsWorktree(gitDir)
	if !isWorktree {
		// In main repo
		repoRoot, err := h.git.RepoRoot(ctx, workDir)
		if err != nil {
			// If we can't get repo root, leave it empty
			repoRoot = ""
		}
		return PieceStatus{
			InPiece:  false,
			RepoRoot: repoRoot,
		}, nil
	}

	// In worktree - extract piece name from path
	worktreePath, err := h.git.RepoRoot(ctx, workDir)
	if err != nil {
		// Fallback: use workDir if we can't get worktree path
		worktreePath = workDir
	}
	pieceName := filepath.Base(worktreePath)

	// Get main repo root from worktree
	repoRoot, err := h.git.GetMainRepoRoot(ctx, workDir)
	if err != nil {
		// If we can't get main repo root, leave it empty
		repoRoot = ""
	}

	// Read-only: minting an id here would dirty the worktree, which is enough
	// to make `mp cleanup` refuse the piece. Use EnsurePieceID explicitly.
	pieceID := ""
	var needsHuman *HumanQuestion
	if metadata, err := ReadPieceMetadata(worktreePath, h.deps.FS); err == nil {
		pieceID = metadata.ID
		needsHuman = metadata.NeedsHuman
	}

	return PieceStatus{
		InPiece:      true,
		ID:           pieceID,
		PieceName:    pieceName,
		WorktreePath: worktreePath,
		RepoRoot:     repoRoot,
		NeedsHuman:   needsHuman,
	}, nil
}

// GetPieceHierarchyStatus returns piece status with hierarchy information.
// It includes parent, children, stack depth, and merge readiness.
func (h *Handler) GetPieceHierarchyStatus(ctx context.Context, workDir, mainBranch string) (PieceHierarchyStatus, error) {
	status, err := h.Status(ctx, workDir)
	if err != nil {
		return PieceHierarchyStatus{}, err
	}

	result := PieceHierarchyStatus{
		PieceStatus: status,
		Children:    []string{},
		StackDepth:  0,
		CanMerge:    true,
	}

	// If not in a piece, return basic status
	if !status.InPiece {
		return result, nil
	}

	// Get pieces directory
	piecesDir, err := getPiecesDir(status.RepoRoot)
	if err != nil {
		return result, fmt.Errorf("failed to get pieces directory: %w", err)
	}

	// Read piece metadata to get parent
	metadata, err := ReadPieceMetadata(status.WorktreePath, h.deps.FS)
	if err != nil {
		// Non-fatal: use default parent
		defaultMeta := DefaultPieceMetadata()
		metadata = &defaultMeta
	}
	result.Parent = metadata.Parent
	result.HandoverPath = h.findHandover(ctx, status.WorktreePath, metadata.HandoverPath)

	// Get children
	children, err := GetPieceChildren(status.PieceName, piecesDir, h.deps.FS)
	if err != nil {
		// Non-fatal: continue without children info
		children = []string{}
	}
	result.Children = children

	// Calculate stack depth by traversing up the parent chain
	result.StackDepth = h.calculateStackDepth(status.PieceName, piecesDir, metadata.Parent)

	// Check if can merge: no children OR all children are merged
	if len(children) == 0 {
		result.CanMerge = true
	} else {
		// Check if all children are merged
		allMerged := true
		for _, childName := range children {
			childPath := filepath.Join(piecesDir, childName)
			branchName, err := h.git.CurrentBranch(ctx, childPath)
			if err != nil {
				// If we can't get branch, assume not merged
				allMerged = false
				break
			}

			mergeStatus, err := h.IsBranchMerged(ctx, childPath, branchName, mainBranch)
			if err != nil || !mergeStatus.IsMerged {
				allMerged = false
				break
			}
		}
		result.CanMerge = allMerged
	}

	return result, nil
}

// calculateStackDepth calculates the stack depth by traversing up the parent chain.
// Returns 1 for direct children of main, 2 for grandchildren, etc.
func (h *Handler) calculateStackDepth(pieceName, piecesDir, parent string) int {
	if parent == "main" {
		return 1
	}

	// Traverse up the parent chain
	depth := 1
	currentParent := parent
	visited := make(map[string]bool) // Prevent infinite loops

	for currentParent != "main" && !visited[currentParent] {
		visited[currentParent] = true
		depth++

		// Read parent's metadata
		parentPath := filepath.Join(piecesDir, currentParent)
		metadata, err := ReadPieceMetadata(parentPath, h.deps.FS)
		if err != nil {
			// If we can't read parent metadata, stop traversing
			break
		}

		currentParent = metadata.Parent
	}

	return depth
}

// GeneratePieceName generates a unique piece name with timestamp and counter
func (h *Handler) GeneratePieceName(baseDir string) (string, error) {
	timestamp := time.Now().Format("20060102-150405")
	baseName := fmt.Sprintf("piece-%s", timestamp)

	// Check for existing pieces and increment counter if needed
	counter := 0
	for {
		pieceName := baseName
		if counter > 0 {
			pieceName = fmt.Sprintf("%s-%d", baseName, counter)
		}

		piecePath := filepath.Join(baseDir, pieceName)
		_, err := h.deps.FS.Stat(piecePath)
		if err != nil {
			// Path doesn't exist, we can use this name
			return pieceName, nil
		}

		counter++
		// Safety limit to avoid infinite loop
		if counter > 1000 {
			return "", fmt.Errorf("too many pieces with similar names")
		}
	}
}

// UpdatePiece merges the main branch into the current piece's history
func (h *Handler) UpdatePiece(ctx context.Context, workDir, mainBranch string) (UpdateResult, error) {
	// Check if we're in a piece worktree
	status, err := h.Status(ctx, workDir)
	if err != nil {
		return UpdateResult{}, fmt.Errorf("failed to get piece status: %w", err)
	}

	if !status.InPiece {
		return UpdateResult{}, ErrNotInPiece
	}

	// Get current branch to verify we're on a branch
	branch, err := h.git.CurrentBranch(ctx, workDir)
	if err != nil {
		return UpdateResult{}, fmt.Errorf("failed to get current branch: %w", err)
	}

	// Build hook context
	hookCtx := HookContext{
		PieceName:    status.PieceName,
		WorktreePath: status.WorktreePath,
		RepoRoot:     status.RepoRoot,
		MainBranch:   mainBranch,
		Branch:       branch,
	}

	// Run before-piece-update hook
	if err := h.hooks.RunHook(ctx, status.RepoRoot, HookBeforePieceUpdate, hookCtx); err != nil {
		return UpdateResult{}, fmt.Errorf("before-piece-update hook failed: %w", err)
	}

	// Merge the main branch
	if err := h.git.Merge(ctx, workDir, mainBranch); err != nil {
		return UpdateResult{}, err
	}

	// Run after-piece-update hook
	if err := h.hooks.RunHook(ctx, status.RepoRoot, HookAfterPieceUpdate, hookCtx); err != nil {
		return UpdateResult{}, fmt.Errorf("after-piece-update hook failed: %w", err)
	}

	result := UpdateResult{
		PieceName:  status.PieceName,
		MainBranch: mainBranch,
		Status:     "updated",
	}

	h.deps.Output.Write(core.Message{
		Type:    core.MsgSuccess,
		Content: fmt.Sprintf("Merged %s into %s", mainBranch, status.PieceName),
		Data:    result,
	})

	return result, nil
}

// SyncPiece merges the current piece's parent into the piece. The parent comes
// from piece metadata; "main" resolves to input.MainBranch. By default origin's
// version of the parent is preferred: origin/<parent> is fetched and merged.
// The local parent branch is used only when origin doesn't have the branch (or
// isn't configured), or when input.Local is set. input.From overrides the ref
// entirely (its remote part is fetched first when configured).
func (h *Handler) SyncPiece(ctx context.Context, workDir string, input SyncInput) (SyncResult, error) {
	status, err := h.Status(ctx, workDir)
	if err != nil {
		return SyncResult{}, fmt.Errorf("failed to get piece status: %w", err)
	}
	if !status.InPiece {
		return SyncResult{}, ErrNotInPiece
	}

	branch, err := h.git.CurrentBranch(ctx, workDir)
	if err != nil {
		return SyncResult{}, fmt.Errorf("failed to get current branch: %w", err)
	}

	parent := "main"
	if meta, err := ReadPieceMetadata(status.WorktreePath, h.deps.FS); err == nil && meta != nil && meta.Parent != "" {
		parent = meta.Parent
	}
	parentBranch := parent
	if parent == "main" {
		parentBranch = input.MainBranch
	}

	mergeRef, source, err := h.resolveSyncRef(ctx, workDir, parentBranch, input)
	if err != nil {
		return SyncResult{}, err
	}

	// MP_MAIN_BRANCH is documented (and used by existing hooks, e.g. the
	// after-piece-merge example in docs/workflow.md) as the repo's actual trunk
	// branch name. Only set it here when the parent really is main; syncing a
	// stacked child against a parent piece has no trunk branch to report, and
	// passing the parent piece's name would silently violate that contract.
	hookMainBranch := ""
	if parent == "main" {
		hookMainBranch = parentBranch
	}

	hookCtx := HookContext{
		PieceName:    status.PieceName,
		WorktreePath: status.WorktreePath,
		RepoRoot:     status.RepoRoot,
		MainBranch:   hookMainBranch,
		Branch:       branch,
		Parent:       parent,
	}

	if err := h.hooks.RunHook(ctx, status.RepoRoot, HookBeforePieceUpdate, hookCtx); err != nil {
		return SyncResult{}, fmt.Errorf("before-piece-update hook failed: %w", err)
	}

	if err := h.git.Merge(ctx, workDir, mergeRef); err != nil {
		return SyncResult{}, err
	}

	if err := h.hooks.RunHook(ctx, status.RepoRoot, HookAfterPieceUpdate, hookCtx); err != nil {
		return SyncResult{}, fmt.Errorf("after-piece-update hook failed: %w", err)
	}

	result := SyncResult{
		PieceName: status.PieceName,
		Parent:    parent,
		MergedRef: mergeRef,
		Source:    source,
		Status:    "synced",
	}

	h.deps.Output.Write(core.Message{
		Type:    core.MsgSuccess,
		Content: fmt.Sprintf("Merged %s into %s", mergeRef, status.PieceName),
		Data:    result,
	})

	return result, nil
}

// resolveSyncRef decides which ref SyncPiece merges and fetches it when remote.
// Precedence: explicit From override, then Local, then origin/<parentBranch>
// when origin has the branch, else the local parent branch.
func (h *Handler) resolveSyncRef(ctx context.Context, workDir, parentBranch string, input SyncInput) (mergeRef, source string, err error) {
	if input.From != "" {
		if remote, ref := splitSyncRemoteRef(input.From); remote != "" && h.remoteConfigured(ctx, workDir, remote) {
			if err := h.git.Fetch(ctx, workDir, remote, ref); err != nil {
				return "", "", err
			}
		}
		return input.From, "override", nil
	}

	if input.Local {
		return parentBranch, "local", nil
	}

	exists, err := h.git.BranchExistsOnRemote(ctx, workDir, parentBranch)
	if err != nil {
		// Origin exists but couldn't be queried (e.g. offline). Fall back to the
		// local parent rather than blocking the sync, but say so.
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("Could not reach origin (%v); syncing from local %q", err, parentBranch),
		})
		return parentBranch, "local", nil
	}
	if !exists {
		return parentBranch, "local", nil
	}
	if err := h.git.Fetch(ctx, workDir, "origin", parentBranch); err != nil {
		return "", "", err
	}
	return "origin/" + parentBranch, "origin", nil
}

// remoteConfigured reports whether the named remote exists in the repo.
func (h *Handler) remoteConfigured(ctx context.Context, workDir, name string) bool {
	remotes, err := h.git.Remotes(ctx, workDir)
	if err != nil {
		return false
	}
	for _, r := range remotes {
		if r == name {
			return true
		}
	}
	return false
}

// splitSyncRemoteRef splits a ref like "origin/main" into remote ("origin") and
// branch ("main") on the first "/". A ref with no "/" has no remote part.
func splitSyncRemoteRef(from string) (remote, ref string) {
	if i := strings.IndexByte(from, '/'); i >= 0 {
		return from[:i], from[i+1:]
	}
	return "", from
}

// MergePiece squash-merges the piece branch into its target branch.
// For root pieces (parent=main), merges into main.
// For child pieces, merges into the parent piece's branch.
// Blocks if piece has unmerged children unless Force is set. By default it
// refuses when the target has commits the piece lacks; input.NoUpdateCheck or
// merge_require_updated=false lets it through.
func (h *Handler) MergePiece(ctx context.Context, workDir string, input MergeInput) (MergeResult, error) {
	// Check if we're in a piece worktree
	status, err := h.Status(ctx, workDir)
	if err != nil {
		return MergeResult{}, fmt.Errorf("failed to get piece status: %w", err)
	}

	if !status.InPiece {
		return MergeResult{}, ErrNotInPiece
	}

	// Get current branch (piece branch)
	pieceBranch, err := h.git.CurrentBranch(ctx, workDir)
	if err != nil {
		return MergeResult{}, fmt.Errorf("failed to get current branch: %w", err)
	}

	// Get main repo root
	mainRepoRoot, err := h.git.GetMainRepoRoot(ctx, workDir)
	if err != nil {
		return MergeResult{}, fmt.Errorf("failed to get main repo root: %w", err)
	}

	// Read piece metadata to determine parent
	pieceMetadata, err := ReadPieceMetadata(status.WorktreePath, h.deps.FS)
	if err != nil {
		return MergeResult{}, fmt.Errorf("failed to read piece metadata: %w", err)
	}

	// Determine target branch: parent piece's branch or main
	targetBranch := input.MainBranch
	if pieceMetadata.Parent != "main" && pieceMetadata.Parent != "" {
		targetBranch = pieceMetadata.Parent
		h.deps.Output.Write(core.Message{
			Type:    core.MsgInfo,
			Content: fmt.Sprintf("Merging into parent piece '%s'", pieceMetadata.Parent),
		})
	}

	// Determine direct children of this piece.
	piecesDir, err := getPiecesDir(mainRepoRoot)
	if err != nil {
		return MergeResult{}, fmt.Errorf("failed to get pieces directory: %w", err)
	}
	children, err := GetPieceChildren(status.PieceName, piecesDir, h.deps.FS)
	if err != nil {
		return MergeResult{}, fmt.Errorf("failed to check for children: %w", err)
	}
	if len(children) > 0 && !input.Force && !input.ReparentChildren {
		return MergeResult{}, fmt.Errorf("cannot merge: piece has child pieces: %v. Merge them first, or pass --reparent-children to rebase them onto %s and merge anyway", children, targetBranch)
	}
	// When re-homing children, every descendant worktree must be clean (rebase
	// would refuse otherwise, possibly leaving the stack half-migrated).
	if len(children) > 0 && input.ReparentChildren {
		if err := h.ensureSubtreeClean(ctx, piecesDir, children); err != nil {
			return MergeResult{}, err
		}
	}

	// Build hook context
	hookCtx := HookContext{
		PieceName:    status.PieceName,
		WorktreePath: status.WorktreePath,
		RepoRoot:     mainRepoRoot,
		MainBranch:   targetBranch,
		Branch:       pieceBranch,
		Parent:       pieceMetadata.Parent,
	}

	// Check if target branch has commits not in the piece branch
	isAhead, err := h.git.IsMainAhead(ctx, mainRepoRoot, targetBranch, pieceBranch)
	if err != nil {
		return MergeResult{}, fmt.Errorf("failed to check if target is ahead: %w", err)
	}

	if isAhead && !input.NoUpdateCheck && h.mergeRequireUpdated {
		return MergeResult{}, fmt.Errorf("%w: %s has commits not in piece worktree; run 'mp update', pass --no-update-check (stdin {\"no_update_check\":true}), or set 'mp config set merge_require_updated false'", ErrTargetAhead, targetBranch)
	}

	mergeStrategy, err := ResolveMergeStrategy(mainRepoRoot, h.deps.FS, input.Strategy, h.mergeStrategyDefault)
	if err != nil {
		return MergeResult{}, err
	}

	// Everything that can refuse the merge runs before the hook. A
	// before-piece-merge.sh has real side effects — a version bump, a changelog
	// entry, a CI trigger — and firing it for a merge mp then declines would
	// leave those behind with no after-piece-merge.sh to answer them.
	var forgePlan OpenPR
	if mergeStrategy == MergeForge {
		forgePlan, err = h.planForgeMerge(ctx, mainRepoRoot, status.WorktreePath, pieceBranch, targetBranch)
		if err != nil {
			return MergeResult{}, err
		}
	}

	if isAhead {
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("%s has commits not in %s; merging anyway (conflicts will surface from git)", targetBranch, pieceBranch),
		})
	}

	// Run before-piece-merge hook
	if err := h.hooks.RunHook(ctx, mainRepoRoot, HookBeforePieceMerge, hookCtx); err != nil {
		return MergeResult{}, fmt.Errorf("before-piece-merge hook failed: %w", err)
	}

	var prNumber int
	if mergeStrategy == MergeForge {
		prNumber = forgePlan.Number
		if err := h.executeForgeMerge(ctx, mainRepoRoot, targetBranch, forgePlan); err != nil {
			return MergeResult{}, err
		}
	} else {
		// Get commit messages from piece branch for the squash commit message
		commitMsgs, err := h.git.GetCommitMessages(ctx, mainRepoRoot, targetBranch, pieceBranch)
		if err != nil {
			return MergeResult{}, fmt.Errorf("failed to get commit messages: %w", err)
		}

		// Build squash commit message
		commitMsg := h.buildSquashCommitMessage(status.PieceName, commitMsgs)

		// Switch to target branch
		if err := h.git.Checkout(ctx, mainRepoRoot, targetBranch); err != nil {
			return MergeResult{}, fmt.Errorf("failed to checkout %s: %w", targetBranch, err)
		}

		// Squash merge the piece branch into target
		if err := h.git.MergeSquash(ctx, mainRepoRoot, pieceBranch); err != nil {
			return MergeResult{}, fmt.Errorf("failed to squash merge piece branch into %s: %w", targetBranch, err)
		}

		// Commit the squashed changes
		if err := h.git.Commit(ctx, mainRepoRoot, commitMsg); err != nil {
			return MergeResult{}, fmt.Errorf("failed to commit squashed changes: %w", err)
		}
	}

	// Record the durable merged marker now that the squash + commit succeeded.
	// This is the authoritative signal cleanup/done consult first: a multi-commit
	// squash leaves a single commit on the target whose patch-id matches none of
	// the piece's commits, so git heuristics never detect it. Recording here makes
	// both single- and multi-commit `mp merge` squashes detectable.
	if err := MarkPieceMerged(status.WorktreePath, h.deps.FS); err != nil {
		return MergeResult{}, fmt.Errorf("piece merged into %s, but failed to record merged marker: %w", targetBranch, err)
	}

	// Run after-piece-merge hook
	if err := h.hooks.RunHook(ctx, mainRepoRoot, HookAfterPieceMerge, hookCtx); err != nil {
		return MergeResult{}, fmt.Errorf("after-piece-merge hook failed: %w", err)
	}

	// Re-home child pieces onto the merge target, if requested. The merged piece's
	// branch (pieceBranch) still points at its pre-merge tip — the cut point for a
	// rebase of its direct children.
	strategy := input.ReparentStrategy
	if strategy == "" {
		strategy = ReparentRebase
	}
	var reparented []string
	if input.ReparentChildren && len(children) > 0 {
		newParent := pieceMetadata.Parent
		if newParent == "" {
			newParent = "main"
		}
		for _, child := range children {
			var migrated []string
			switch strategy {
			case ReparentMerge:
				if err := h.mergeIntoChild(ctx, piecesDir, child, targetBranch); err != nil {
					return MergeResult{}, fmt.Errorf("piece merged into %s, but re-homing child %q failed: %w", targetBranch, child, err)
				}
				migrated = []string{child}
			default: // ReparentRebase
				m, err := h.rebaseSubtree(ctx, mainRepoRoot, piecesDir, child, targetBranch, pieceBranch)
				if err != nil {
					return MergeResult{}, fmt.Errorf("piece merged into %s, but re-homing children failed: %w", targetBranch, err)
				}
				migrated = m
			}
			childPath := filepath.Join(piecesDir, child)
			meta, err := ReadPieceMetadata(childPath, h.deps.FS)
			if err != nil {
				return MergeResult{}, fmt.Errorf("piece merged, but failed to read metadata for child %q: %w", child, err)
			}
			meta.Parent = newParent
			if err := WritePieceMetadata(childPath, *meta, h.deps.FS); err != nil {
				return MergeResult{}, fmt.Errorf("piece merged, but failed to update metadata for child %q: %w", child, err)
			}
			reparented = append(reparented, migrated...)
			note := fmt.Sprintf("Re-homed %s onto %s", child, targetBranch)
			if strategy == ReparentRebase {
				note += " (force-push it if it has an open PR)"
			}
			h.deps.Output.Write(core.Message{Type: core.MsgInfo, Content: note})
		}
	}

	result := MergeResult{
		PieceName:          status.PieceName,
		PieceBranch:        pieceBranch,
		TargetBranch:       targetBranch,
		Status:             "merged",
		ReparentedChildren: reparented,
		UpdateCheckSkipped: isAhead,
		Strategy:           string(mergeStrategy),
		PRNumber:           prNumber,
	}

	summary := fmt.Sprintf("Squash merged %s into %s", pieceBranch, targetBranch)
	if mergeStrategy == MergeForge {
		summary = fmt.Sprintf("Merged PR #%d (%s into %s) on the forge", prNumber, pieceBranch, targetBranch)
	}
	h.deps.Output.Write(core.Message{
		Type:    core.MsgSuccess,
		Content: summary,
		Data:    result,
	})

	return result, nil
}

// SetMergeStrategyDefault records the user-level merge strategy, consulted when
// the project declares none. The CLI reads user config and passes it in.
func (h *Handler) SetMergeStrategyDefault(v string) { h.mergeStrategyDefault = v }

// planForgeMerge resolves the PR/MR the forge strategy would land and runs
// every check that can refuse it. It changes nothing, so a caller can run it
// before any side effect — notably the before-piece-merge hook.
func (h *Handler) planForgeMerge(ctx context.Context, mainRepoRoot, worktreePath, pieceBranch, targetBranch string) (OpenPR, error) {
	mc := h.getMergeChecker(mainRepoRoot)
	if mc == nil {
		return OpenPR{}, ErrNoForgeProvider
	}

	open, err := mc.FindOpenByBranch(ctx, mainRepoRoot, pieceBranch)
	if err != nil {
		return OpenPR{}, fmt.Errorf("failed to look up an open PR for %s: %w", pieceBranch, err)
	}
	if open.Number == 0 {
		return OpenPR{}, fmt.Errorf("%w: %s; run 'mp pr create' first, or 'mp merge --local'", ErrNoOpenPR, pieceBranch)
	}

	// The forge merges a PR into the base it was opened against, which is not
	// necessarily the branch mp was asked to merge into. Merging anyway would
	// land the work somewhere else while reporting this target, so refuse and
	// name both branches.
	if open.Base != targetBranch {
		return OpenPR{}, fmt.Errorf("%w: PR #%d for %s targets %s, not %s; re-point it with 'mp stack set-parent', or 'mp merge --local'",
			ErrPRBaseMismatch, open.Number, pieceBranch, open.Base, targetBranch)
	}

	// A draft is not up for merging. gh/glab would refuse with a raw forge
	// error; say which command flips it instead.
	if open.IsDraft {
		return OpenPR{}, fmt.Errorf("%w: PR #%d for %s is a draft; run 'mp pr ready' first", ErrPRIsDraft, open.Number, pieceBranch)
	}

	// Commits that exist only here are not in the PR, so merging it would land
	// less than the piece contains. Refuse rather than push on the user's
	// behalf: `mp merge` is not the command that publishes work.
	ahead, _, err := h.git.CommitsAheadBehind(ctx, worktreePath, "origin/"+pieceBranch, pieceBranch)
	if err != nil {
		// Usually origin/<branch> is missing locally: a single-branch clone, a
		// pruned tracking ref, or a PR head on another remote. The guard did
		// not run, so say so rather than merging as though it had passed.
		return OpenPR{}, fmt.Errorf("cannot confirm PR #%d contains every commit on %s (could not compare against origin/%s: %w); fetch the branch, or 'mp merge --local'",
			open.Number, pieceBranch, pieceBranch, err)
	}
	if ahead > 0 {
		return OpenPR{}, fmt.Errorf("%s has %d commit(s) not pushed, so PR #%d does not contain them; push first, or 'mp merge --local'", pieceBranch, ahead, open.Number)
	}

	return open, nil
}

// executeForgeMerge merges the planned PR/MR and brings the local target branch
// up to the result.
//
// After the merge call succeeds, a failure to sync the local trunk is a warning:
// the piece really is merged, and erroring here would leave callers believing it
// was not.
func (h *Handler) executeForgeMerge(ctx context.Context, mainRepoRoot, targetBranch string, open OpenPR) error {
	mc := h.getMergeChecker(mainRepoRoot)
	if mc == nil {
		return ErrNoForgeProvider
	}
	if err := mc.Merge(ctx, mainRepoRoot, open.Number); err != nil {
		return err
	}

	// Past this point the merge has happened. Warn, never fail.
	if err := h.syncTargetToRemote(ctx, mainRepoRoot, targetBranch); err != nil {
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("Merged PR #%d, but could not fast-forward local %s: %v", open.Number, targetBranch, err),
		})
	}
	return nil
}

// syncTargetToRemote fast-forwards the local target branch onto what the forge
// just produced, so `mp done` and the next `mp create` start from the merged
// trunk rather than a stale one.
//
// The target is not always checked out in the main repo: merging a stacked
// piece targets its parent's branch, which lives in the parent's own worktree.
// Fast-forwarding there is the whole point — the parent is what has to receive
// the merged child — so the sync runs wherever the branch actually is.
func (h *Handler) syncTargetToRemote(ctx context.Context, mainRepoRoot, targetBranch string) error {
	if err := h.git.Fetch(ctx, mainRepoRoot, "origin", targetBranch); err != nil {
		return err
	}

	holder, err := h.worktreeForBranch(ctx, mainRepoRoot, targetBranch)
	if err != nil {
		return err
	}
	if holder == "" {
		// Nothing has it checked out: take it in the main repo as before.
		if err := h.git.Checkout(ctx, mainRepoRoot, targetBranch); err != nil {
			return err
		}
		holder = mainRepoRoot
	}
	return h.git.MergeFFOnly(ctx, holder, "origin/"+targetBranch)
}

// worktreeForBranch returns the worktree with branch checked out, or "" when no
// worktree holds it.
func (h *Handler) worktreeForBranch(ctx context.Context, mainRepoRoot, branch string) (string, error) {
	worktrees, err := h.git.Worktrees(ctx, mainRepoRoot)
	if err != nil {
		return "", err
	}
	for _, wt := range worktrees {
		if wt.Branch == branch && !wt.Prunable {
			return wt.Path, nil
		}
	}
	return "", nil
}

// buildSquashCommitMessage composes the commit message for a squash merge.
//
// One commit keeps its message verbatim. It is what the author wrote about
// exactly this change, and inventing a subject over it lost the body and
// asserted a conventional-commit type the change need not have — a fix landed
// as "feat: <piece>" with the real subject demoted to a bullet.
//
// Several commits have no single authored subject, so the piece name stands in.
// It carries no type prefix: mp cannot know whether the result is a feat or a
// fix, and guessing wrong is what made the old format misleading. Every message
// is kept whole underneath.
func (h *Handler) buildSquashCommitMessage(pieceName string, commitMsgs []string) string {
	if len(commitMsgs) == 1 {
		return strings.TrimSpace(commitMsgs[0]) + "\n"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", pieceName)
	if len(commitMsgs) > 0 {
		b.WriteString("\nSquashed commits:\n")
		for _, msg := range commitMsgs {
			fmt.Fprintf(&b, "\n%s\n", strings.TrimSpace(msg))
		}
	}
	return b.String()
}

// getPiecesDir returns the directory for storing pieces scoped to the given repo.
// Honors any relocation of the monkeypuzzle directory.
// ensureStateExcluded keeps mp's piece-state paths in git's info/exclude so the
// worktree about to be created never shows them as untracked, even when its
// base commit predates the committed .gitignore (see init.EnsureExclude).
// Best-effort: init owns the authoritative, warning call.
func (h *Handler) ensureStateExcluded(ctx context.Context, repoRoot string) {
	_ = initcmd.NewHandler(h.deps).EnsureExclude(ctx, repoRoot, projectdir.RelDir(repoRoot))
}

func getPiecesDir(repoRoot string) (string, error) {
	return projectdir.PiecesDir(repoRoot)
}

// MergeStatus represents the merge status of a branch
type MergeStatus struct {
	// IsMerged is true if the branch has been merged to main
	IsMerged bool `json:"is_merged"`
	// Method indicates how the merge was detected: "recorded", "pr", "git",
	// "squash", or "commit"
	Method string `json:"method,omitempty"`
	// PRNumber is set if merge was detected via PR status
	PRNumber int `json:"pr_number,omitempty"`
	// ExistsOnRemote is true if the branch still exists on the remote
	ExistsOnRemote bool `json:"exists_on_remote"`
}

// IsBranchMerged checks if a piece branch has been merged to main.
// Detection priority: -1) recorded merged marker (set by `mp merge`; the only
// signal that survives a multi-commit squash), 0) is-piece-done.sh user hook
// (opt-in escape hatch), 1) PR metadata, 2) provider PR list by branch,
// 3) git branch --merged, 3.5) git cherry patch-id equivalence (squash-merge),
// 4) commit history. Before the ancestry heuristics (3 & 4) it short-circuits
// "unstarted" branches (no commits of their own, strictly behind main), which
// would otherwise be indistinguishable from a fast-forward merge.
func (h *Handler) IsBranchMerged(ctx context.Context, repoRoot, branchName, mainBranch string) (MergeStatus, error) {
	status := MergeStatus{}

	// Check if branch exists on remote
	existsOnRemote, err := h.git.BranchExistsOnRemote(ctx, repoRoot, branchName)
	if err != nil {
		// Non-fatal: continue with other checks
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("Failed to check remote branch: %v", err),
		})
	}
	status.ExistsOnRemote = existsOnRemote

	// Method "recorded" (highest priority): consult the durable marker `mp merge`
	// persists in piece metadata. This is the only signal that survives a
	// multi-commit squash-merge — git heuristics see a single combined commit
	// whose patch-id matches none of the piece's commits. repoRoot here is the
	// piece worktree path (cleanup/done pass it before removal), so the metadata
	// is still readable. A missing/unreadable marker just falls through.
	if metadata, err := ReadPieceMetadata(repoRoot, h.deps.FS); err == nil && metadata.Merged {
		status.IsMerged = true
		status.Method = "recorded"
		return status, nil
	}

	// Method 0: Defer to is-piece-done.sh if the user provided one. Exit 0 means
	// merged. Anything else means "no opinion" and we fall through to built-ins.
	if h.runIsPieceDoneHook(ctx, repoRoot, branchName, mainBranch) {
		status.IsMerged = true
		status.Method = "hook"
		return status, nil
	}

	// Method 1: Check via PR metadata file (fastest, no API call)
	merged, prNumber, err := h.checkPRMergeStatus(ctx, repoRoot)
	if err == nil && merged {
		status.IsMerged = true
		status.Method = "pr"
		status.PRNumber = prNumber
		return status, nil
	}

	// Method 2: Check via provider PR/MR list by branch name (catches squash-merged PRs without metadata)
	if mc := h.getMergeChecker(repoRoot); mc != nil {
		merged, prNumber, err = mc.FindMergedByBranch(ctx, repoRoot, branchName)
		if err == nil && merged {
			status.IsMerged = true
			status.Method = "pr-branch"
			status.PRNumber = prNumber
			return status, nil
		}
	}

	// Guard: a branch with no commits of its own that is strictly behind main
	// was never worked on — e.g. freshly created, or its work reached main by
	// another route (committed straight to main). Such a branch is
	// graph-indistinguishable from a fast-forward merge, so the ancestry
	// heuristics below (Methods 3 & 4) would wrongly report it as "merged" and
	// let cleanup sweep an in-progress piece. Treat it as not merged. Genuine
	// merges are still caught by the positive PR/hook checks above, and a real
	// fast-forward merge leaves the branch level with main (0 behind), so it is
	// not mistaken for unstarted here.
	ahead, behind, abErr := h.git.CommitsAheadBehind(ctx, repoRoot, mainBranch, branchName)
	if abErr != nil {
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("Failed to compute ahead/behind for %s: %v", branchName, abErr),
		})
	} else if ahead == 0 && behind > 0 {
		status.Method = "unstarted"
		return status, nil
	}

	// Method 3: Check via git branch --merged
	merged, err = h.git.IsBranchMerged(ctx, repoRoot, mainBranch, branchName)
	if err != nil {
		// Log warning but continue to fallback
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("git branch --merged check failed: %v", err),
		})
	} else if merged {
		status.IsMerged = true
		status.Method = "git"
		return status, nil
	}

	// Method 3.5: Check via patch-id equivalence (git cherry). This catches
	// squash-merges — including mp's own `mp merge` — where the piece commits
	// land on main under a new SHA, so the branch is neither an ancestor nor
	// listed by `git branch --merged`.
	merged, err = h.git.IsBranchSquashMerged(ctx, repoRoot, mainBranch, branchName)
	if err != nil {
		// Log warning but continue to fallback
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("git cherry squash-merge check failed: %v", err),
		})
	} else if merged {
		status.IsMerged = true
		status.Method = "squash"
		return status, nil
	}

	// Method 4: Fallback - check if branch HEAD commit is in main history
	merged, err = h.checkCommitMerged(ctx, repoRoot, branchName, mainBranch)
	if err != nil {
		// This is the last resort, so return error
		return status, fmt.Errorf("failed to check commit history: %w", err)
	}
	if merged {
		status.IsMerged = true
		status.Method = "commit"
		return status, nil
	}

	status.Method = "none"
	return status, nil
}

// runIsPieceDoneHook invokes the optional is-piece-done.sh hook.
// Returns true if the hook exited 0; false otherwise (including hook missing).
func (h *Handler) runIsPieceDoneHook(ctx context.Context, repoRoot, branchName, mainBranch string) bool {
	hookCtx := HookContext{
		PieceName:    branchName,
		WorktreePath: repoRoot,
		RepoRoot:     repoRoot,
		MainBranch:   mainBranch,
	}
	err := h.hooks.RunHook(ctx, repoRoot, HookIsPieceDone, hookCtx)
	return err == nil && h.hookExists(repoRoot, HookIsPieceDone)
}

// hookExists returns true if the named hook file exists and is executable.
// Distinct from "hook ran successfully" — a missing hook also returns nil from RunHook.
func (h *Handler) hookExists(repoRoot, hookName string) bool {
	hookPath := filepath.Join(projectdir.HooksDir(repoRoot), hookName)
	info, err := h.deps.FS.Stat(hookPath)
	if err != nil {
		return false
	}
	return info.Mode()&0111 != 0
}

// checkPRMergeStatus checks if a PR associated with the piece has been merged.
// Returns (merged, prNumber, error).
func (h *Handler) checkPRMergeStatus(ctx context.Context, worktreePath string) (bool, int, error) {
	// Try to read PR metadata from the piece
	metadata, err := ReadPRMetadata(worktreePath, h.deps.FS)
	if err != nil {
		// No PR metadata - skip this check
		return false, 0, fmt.Errorf("no PR metadata found: %w", err)
	}

	if metadata.PRNumber == 0 {
		return false, 0, fmt.Errorf("PR number not set in metadata")
	}

	// Check via the configured provider (gh / glab / etc.)
	mc := h.getMergeChecker(worktreePath)
	if mc == nil {
		return false, metadata.PRNumber, fmt.Errorf("no PR provider configured")
	}
	merged, err := mc.IsMerged(ctx, worktreePath, metadata.PRNumber)
	if err != nil {
		return false, metadata.PRNumber, fmt.Errorf("failed to check PR status: %w", err)
	}

	return merged, metadata.PRNumber, nil
}

// checkCommitMerged checks if the branch's HEAD commit exists in main's history.
func (h *Handler) checkCommitMerged(ctx context.Context, repoRoot, branchName, mainBranch string) (bool, error) {
	// Get the branch's HEAD commit
	branchCommit, err := h.git.GetBranchCommit(ctx, repoRoot, branchName)
	if err != nil {
		return false, fmt.Errorf("failed to get branch commit: %w", err)
	}

	// Check if this commit is in main's history
	return h.git.IsCommitInBranch(ctx, repoRoot, branchCommit, mainBranch)
}

// CleanupResult contains information about a cleaned up piece
type CleanupResult struct {
	PieceName    string `json:"piece_name"`
	WorktreePath string `json:"worktree_path"`
	// ReparentedChildren lists child pieces re-homed onto this piece's parent.
	ReparentedChildren []string `json:"reparented_children,omitempty"`
}

// CleanupOptions configures the cleanup behavior
type CleanupOptions struct {
	DryRun     bool   // If true, only report what would be cleaned
	Force      bool   // If true, skip confirmation prompts (unused for now)
	MainBranch string // Main branch name to check for merged status
}

// CleanupMergedPieces finds and cleans up pieces whose branches have been merged.
// It removes worktrees and kills tmux sessions.
func (h *Handler) CleanupMergedPieces(ctx context.Context, repoRoot string, opts CleanupOptions) ([]CleanupResult, error) {
	// Get pieces directory (scoped to this repo)
	piecesDir, err := getPiecesDir(repoRoot)
	if err != nil {
		return nil, fmt.Errorf("failed to get pieces directory: %w", err)
	}

	// List all piece directories
	entries, err := h.deps.FS.ReadDir(piecesDir)
	if err != nil {
		// If pieces directory doesn't exist, no pieces to clean
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to read pieces directory: %w", err)
	}

	var results []CleanupResult

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		pieceName := entry.Name()
		worktreePath := filepath.Join(piecesDir, pieceName)

		// Get the branch name from the worktree
		branchName, err := h.git.CurrentBranch(ctx, worktreePath)
		if err != nil {
			h.deps.Output.Write(core.Message{
				Type:    core.MsgWarning,
				Content: fmt.Sprintf("Skipping %s: failed to get branch: %v", pieceName, err),
			})
			continue
		}

		// Check if branch is merged
		mergeStatus, err := h.IsBranchMerged(ctx, worktreePath, branchName, opts.MainBranch)
		if err != nil {
			h.deps.Output.Write(core.Message{
				Type:    core.MsgWarning,
				Content: fmt.Sprintf("Skipping %s: failed to check merge status: %v", pieceName, err),
			})
			continue
		}

		if !mergeStatus.IsMerged {
			continue
		}

		result := CleanupResult{
			PieceName:    pieceName,
			WorktreePath: worktreePath,
		}

		if opts.DryRun {
			h.deps.Output.Write(core.Message{
				Type:    core.MsgInfo,
				Content: fmt.Sprintf("[dry-run] Would cleanup: %s (merged via %s)", pieceName, mergeStatus.Method),
			})
			result.ReparentedChildren, _ = h.ReparentChildrenOf(piecesDir, pieceName, true)
			results = append(results, result)
			continue
		}

		// Re-home children before the worktree (and its metadata) disappears.
		reparented, err := h.ReparentChildrenOf(piecesDir, pieceName, false)
		if err != nil {
			h.deps.Output.Write(core.Message{
				Type:    core.MsgWarning,
				Content: fmt.Sprintf("Skipping %s: %v", pieceName, err),
			})
			continue
		}
		result.ReparentedChildren = reparented

		// Cleanup the piece
		metadata, _ := ReadPieceMetadata(worktreePath, h.deps.FS)
		if err := h.removePiece(ctx, repoRoot, pieceName, worktreePath); err != nil {
			h.deps.Output.Write(core.Message{
				Type:    core.MsgWarning,
				Content: fmt.Sprintf("Failed to cleanup %s: %v", pieceName, err),
			})
			continue
		}

		h.deps.Output.Write(core.Message{
			Type:    core.MsgSuccess,
			Content: fmt.Sprintf("Cleaned up: %s", pieceName),
		})
		var id string
		if metadata != nil {
			id = metadata.ID
		}
		h.record(repoRoot, "piece.cleaned", pieceName, branchName, id, map[string]any{"merged_via": mergeStatus.Method})

		results = append(results, result)
	}

	return results, nil
}

// ReparentChildrenOf re-homes every direct child of pieceName onto pieceName's
// own parent (metadata only; branches are untouched) so removing a piece never
// orphans its subtree — an orphan is invisible to `mp stack sync` and shown as
// "(orphaned)" by `mp list`. Returns the re-homed child names. With dryRun it
// only reports what would change.
func (h *Handler) ReparentChildrenOf(piecesDir, pieceName string, dryRun bool) ([]string, error) {
	children, err := GetPieceChildren(pieceName, piecesDir, h.deps.FS)
	if err != nil {
		return nil, err
	}
	if len(children) == 0 {
		return nil, nil
	}
	meta, err := ReadPieceMetadata(filepath.Join(piecesDir, pieceName), h.deps.FS)
	if err != nil {
		return nil, err
	}
	newParent := meta.Parent
	if newParent == "" {
		newParent = "main"
	}
	sort.Strings(children)
	for _, child := range children {
		if dryRun {
			h.deps.Output.Write(core.Message{Type: core.MsgInfo, Content: fmt.Sprintf("[dry-run] Would re-home %s onto %s", child, newParent)})
			continue
		}
		childPath := filepath.Join(piecesDir, child)
		cm, err := ReadPieceMetadata(childPath, h.deps.FS)
		if err != nil {
			return nil, fmt.Errorf("failed to read metadata for child %q: %w", child, err)
		}
		cm.Parent = newParent
		if err := WritePieceMetadata(childPath, *cm, h.deps.FS); err != nil {
			return nil, fmt.Errorf("failed to re-home child %q onto %s: %w", child, newParent, err)
		}
		h.deps.Output.Write(core.Message{Type: core.MsgInfo, Content: fmt.Sprintf("Re-homed %s onto %s (run 'mp stack sync' to restack it)", child, newParent)})
	}
	return children, nil
}

// removePiece removes a piece worktree and associated session.
func (h *Handler) removePiece(ctx context.Context, repoRoot, pieceName, worktreePath string) error {
	sessionName := h.pieceSessionName(repoRoot, pieceName)

	// Kill session (ignore errors - session may not exist)
	_ = h.mux.Kill(ctx, sessionName)

	// Remove worktree
	if err := h.git.WorktreeRemove(ctx, repoRoot, worktreePath); err != nil {
		return fmt.Errorf("failed to remove worktree: %w", err)
	}

	return nil
}

// switchClientToMainIfInside moves the active multiplexer client to the main
// repo session when the caller is running from inside the worktree about to
// be removed. Without this, abandoning/finishing the piece you're currently
// attached to strands the client in a dying session.
func (h *Handler) switchClientToMainIfInside(ctx context.Context, mainRepoRoot, worktreePath string) {
	if !h.shouldSwitchClientToMain(worktreePath) {
		return
	}
	h.switchClientToMain(ctx, mainRepoRoot)
}

func (h *Handler) shouldSwitchClientToMain(worktreePath string) bool {
	if adapters.IsNoopMultiplexer(h.mux) || !h.mux.InSession() {
		return false
	}
	wd, err := os.Getwd()
	if err != nil {
		return false
	}
	return IsPathInside(wd, worktreePath)
}

func (h *Handler) switchClientToMain(ctx context.Context, mainRepoRoot string) {
	mainSession := h.mainSessionName(mainRepoRoot)
	if err := h.mux.SwitchTo(ctx, mainSession, mainRepoRoot); err != nil {
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("Failed to switch to main session: %v", err),
		})
	}
}

// IsPathInside reports whether child is the same as or nested under parent.
func IsPathInside(child, parent string) bool {
	absChild, err := filepath.Abs(child)
	if err != nil {
		return false
	}
	absParent, err := filepath.Abs(parent)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absParent, absChild)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// AbandonOptions configures the abandon behavior
type AbandonOptions struct {
	Force        bool // Force removal even with uncommitted changes
	DeleteBranch bool // Also delete the git branch
	// RepoRoot names the project to look the piece up in. Empty means the
	// project the caller is standing in; a cross-project caller (the picker)
	// sets it so the name resolves against the right repo.
	RepoRoot string
}

// AbandonResult contains information about the abandoned piece
type AbandonResult struct {
	PieceName     string `json:"piece_name"`
	WorktreePath  string `json:"worktree_path"`
	BranchName    string `json:"branch_name,omitempty"`
	BranchDeleted bool   `json:"branch_deleted,omitempty"`
	MainPath      string `json:"main_path,omitempty"`
	// ReparentedChildren lists child pieces re-homed onto this piece's parent.
	ReparentedChildren []string `json:"reparented_children,omitempty"`
}

// AbandonPiece removes a piece worktree, tmux session, and optionally the branch.
// Unlike cleanup, this works on unmerged pieces.
func (h *Handler) AbandonPiece(ctx context.Context, pieceName string, opts AbandonOptions) (AbandonResult, error) {
	result := AbandonResult{PieceName: pieceName}

	// Detect repo root from current working directory first
	// Use GetMainRepoRoot to handle running from within a worktree
	repoRoot := opts.RepoRoot
	wd, err := os.Getwd()
	if repoRoot == "" && err == nil {
		// Try GetMainRepoRoot first (handles worktrees)
		detectedRoot, err := h.git.GetMainRepoRoot(ctx, wd)
		if err != nil {
			// Fallback to RepoRoot
			detectedRoot, err = h.git.RepoRoot(ctx, wd)
			if err == nil {
				repoRoot = detectedRoot
			}
		} else {
			repoRoot = detectedRoot
		}
	}

	// Find the piece
	pieces, err := h.ListPieces(ctx, repoRoot)
	if err != nil {
		return result, fmt.Errorf("failed to list pieces: %w", err)
	}

	var target *PieceListItem
	for i := range pieces {
		if pieces[i].Name == pieceName {
			target = &pieces[i]
			break
		}
	}
	if target != nil && target.IsPlaced() {
		return result, fmt.Errorf("%w: %q is on %s", ErrPiecePlaced, pieceName, target.Host)
	}
	if target == nil {
		var names []string
		for _, p := range pieces {
			names = append(names, p.Name)
		}
		if len(names) == 0 {
			return result, fmt.Errorf("piece %q not found (no pieces exist)", pieceName)
		}
		return result, fmt.Errorf("piece %q not found. Available: %s", pieceName, strings.Join(names, ", "))
	}

	result.WorktreePath = target.WorktreePath

	// Get branch name and repo root before removing worktree
	branchName, err := h.git.CurrentBranch(ctx, target.WorktreePath)
	if err != nil {
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("Could not get branch name: %v", err),
		})
	} else {
		result.BranchName = branchName
	}

	// Get repo root from piece worktree (more reliable than current directory)
	detectedRepoRoot, err := h.git.GetMainRepoRoot(ctx, target.WorktreePath)
	if err != nil {
		return result, fmt.Errorf("failed to get repo root: %w", err)
	}
	repoRoot = detectedRepoRoot

	shouldSwitchToMain := h.shouldSwitchClientToMain(target.WorktreePath)

	// Re-home children before the worktree (and its metadata) disappears.
	piecesDir, err := getPiecesDir(repoRoot)
	if err != nil {
		return result, fmt.Errorf("failed to get pieces directory: %w", err)
	}
	if result.ReparentedChildren, err = h.ReparentChildrenOf(piecesDir, pieceName, false); err != nil {
		return result, err
	}

	// Do the destructive git work (remove worktree, delete branch) BEFORE
	// killing the session. When `mp abandon` runs from inside the piece's own
	// tmux session, killing that session terminates this very process — it
	// lives in one of the session's panes — so anything ordered after the kill
	// silently never runs. That is exactly how a piece could survive an abandon:
	// the session died but the worktree removal never happened, leaving the
	// directory on disk and the piece still listed in the picker. Kill last.
	//
	// Do not switch the tmux client to main until after worktree removal succeeds:
	// if removal fails (for example because the worktree is dirty and --force was
	// not passed), the user must see the error in the piece session that ran the
	// command instead of being moved away to main.

	// Remove worktree (force if requested)
	if opts.Force {
		if err := h.git.WorktreeRemoveForce(ctx, repoRoot, target.WorktreePath); err != nil {
			return result, fmt.Errorf("failed to remove worktree: %w", err)
		}
	} else {
		if err := h.git.WorktreeRemove(ctx, repoRoot, target.WorktreePath); err != nil {
			return result, fmt.Errorf("failed to remove worktree (use --force to discard changes): %w", err)
		}
	}

	// Delete branch if requested
	if opts.DeleteBranch && branchName != "" {
		if err := h.git.BranchDelete(ctx, repoRoot, branchName, true); err != nil {
			h.deps.Output.Write(core.Message{
				Type:    core.MsgWarning,
				Content: fmt.Sprintf("Failed to delete branch: %v", err),
			})
		} else {
			result.BranchDeleted = true
		}
	}

	// If we're running inside the worktree being removed, switch the active
	// client to the main repo session so the user isn't stranded when the piece
	// session is killed below. This happens only after all fatal operations have
	// succeeded, so failures remain visible in the piece session.
	if shouldSwitchToMain {
		h.switchClientToMain(ctx, repoRoot)
	}

	// Set main repo path for caller to navigate to
	result.MainPath = repoRoot

	h.deps.Output.Write(core.Message{
		Type:    core.MsgSuccess,
		Content: fmt.Sprintf("Abandoned piece: %s", pieceName),
		Data:    result,
	})
	h.record(repoRoot, "piece.abandoned", pieceName, branchName, target.ID, map[string]any{"branch_deleted": result.BranchDeleted})

	// Kill the session last. All destructive work is now done and persisted, so
	// even if this tears down the very session we're running in, the abandon has
	// already fully succeeded.
	if target.HasSession {
		if err := h.mux.Kill(ctx, target.SessionName); err != nil {
			h.deps.Output.Write(core.Message{
				Type:    core.MsgWarning,
				Content: fmt.Sprintf("Failed to kill session: %v", err),
			})
		}
	}

	return result, nil
}

// FlattenOptions configures the flatten behavior.
type FlattenOptions struct {
	Force          bool // Force removal even with uncommitted changes
	DeleteBranches bool // Also delete each piece's git branch
	DryRun         bool // Only report what would be removed
}

// FlattenItem describes the outcome for a single piece during a flatten.
type FlattenItem struct {
	PieceName     string `json:"piece_name"`
	WorktreePath  string `json:"worktree_path"`
	BranchName    string `json:"branch_name,omitempty"`
	BranchDeleted bool   `json:"branch_deleted,omitempty"`
	Error         string `json:"error,omitempty"`
}

// FlattenResult contains the result of a flatten operation.
type FlattenResult struct {
	Removed  []FlattenItem `json:"removed"`          // pieces removed (or that would be removed, in dry-run)
	Failed   []FlattenItem `json:"failed,omitempty"` // pieces that could not be removed
	Count    int           `json:"count"`            // number removed
	MainPath string        `json:"main_path"`        // main repo root to navigate back to
	DryRun   bool          `json:"dry_run,omitempty"`
}

// FlattenPieces removes every piece worktree for the repo, returning it to a
// flat main-only state. Unlike CleanupMergedPieces it does not check merge
// status, and unlike AbandonPiece it operates on all pieces at once. A failure
// removing one piece does not abort the rest; failures are collected in Failed.
func (h *Handler) FlattenPieces(ctx context.Context, repoRoot string, opts FlattenOptions) (FlattenResult, error) {
	result := FlattenResult{DryRun: opts.DryRun, Removed: []FlattenItem{}}

	// Detect the main repo root, handling the case of running from within a
	// piece worktree.
	if repoRoot == "" {
		wd, err := os.Getwd()
		if err != nil {
			return result, fmt.Errorf("failed to get working directory: %w", err)
		}
		detected, err := h.git.GetMainRepoRoot(ctx, wd)
		if err != nil {
			detected, err = h.git.RepoRoot(ctx, wd)
			if err != nil {
				return result, fmt.Errorf("not in a git repository")
			}
		}
		repoRoot = detected
	}
	result.MainPath = repoRoot

	pieces, err := h.ListPieces(ctx, repoRoot)
	if err != nil {
		return result, fmt.Errorf("failed to list pieces: %w", err)
	}

	// Sessions to tear down, collected during the loop and killed only after
	// every worktree has been removed. Killing a session inline is unsafe here:
	// if flatten is run from inside one of the pieces being removed, killing
	// that session terminates this process mid-loop (it lives in the session's
	// pane), stranding every remaining piece. See the same hazard in
	// AbandonPiece.
	var sessionsToKill []string

	for i := range pieces {
		p := pieces[i]
		if p.IsPlaced() {
			continue // lives on a box; nothing local to remove
		}
		item := FlattenItem{PieceName: p.Name, WorktreePath: p.WorktreePath}

		// Capture the branch name before the worktree goes away.
		if branch, err := h.git.CurrentBranch(ctx, p.WorktreePath); err == nil {
			item.BranchName = branch
		}

		if opts.DryRun {
			h.deps.Output.Write(core.Message{
				Type:    core.MsgInfo,
				Content: fmt.Sprintf("[dry-run] Would remove: %s", p.Name),
			})
			result.Removed = append(result.Removed, item)
			continue
		}

		// If we're inside the worktree about to be removed, move the active
		// client to the main repo session first.
		h.switchClientToMainIfInside(ctx, repoRoot, p.WorktreePath)

		var removeErr error
		if opts.Force {
			removeErr = h.git.WorktreeRemoveForce(ctx, repoRoot, p.WorktreePath)
		} else {
			removeErr = h.git.WorktreeRemove(ctx, repoRoot, p.WorktreePath)
		}
		if removeErr != nil {
			item.Error = removeErr.Error()
			h.deps.Output.Write(core.Message{
				Type:    core.MsgWarning,
				Content: fmt.Sprintf("Failed to remove %s (use --force to discard changes): %v", p.Name, removeErr),
			})
			result.Failed = append(result.Failed, item)
			continue
		}

		if opts.DeleteBranches && item.BranchName != "" {
			if err := h.git.BranchDelete(ctx, repoRoot, item.BranchName, true); err != nil {
				h.deps.Output.Write(core.Message{
					Type:    core.MsgWarning,
					Content: fmt.Sprintf("Removed %s but failed to delete branch %s: %v", p.Name, item.BranchName, err),
				})
			} else {
				item.BranchDeleted = true
			}
		}

		// Defer the session kill (ignore errors later — it may be gone).
		if p.HasSession {
			sessionsToKill = append(sessionsToKill, p.SessionName)
		}

		result.Removed = append(result.Removed, item)
		h.deps.Output.Write(core.Message{
			Type:    core.MsgSuccess,
			Content: fmt.Sprintf("Removed piece: %s", p.Name),
		})
	}

	result.Count = len(result.Removed)

	// All worktrees are gone; now it's safe to kill the sessions. If one of them
	// is the session we're running in, tearing it down here can only lose the
	// final return — the removals are already done and persisted.
	for _, s := range sessionsToKill {
		_ = h.mux.Kill(ctx, s)
	}

	return result, nil
}

// DonePiece cleans up the current piece after it has been merged.
// Must be run from within a piece worktree. By default it refuses an unmerged
// piece; input.Force or done_require_merged=false lets it through (the branch
// is never deleted).
func (h *Handler) DonePiece(ctx context.Context, workDir string, input DoneInput) (DoneResult, error) {
	// Check if we're in a piece worktree
	status, err := h.Status(ctx, workDir)
	if err != nil {
		return DoneResult{}, fmt.Errorf("failed to get piece status: %w", err)
	}

	if !status.InPiece {
		return DoneResult{}, ErrNotInPiece
	}

	// Get main repo root
	mainRepoRoot, err := h.git.GetMainRepoRoot(ctx, workDir)
	if err != nil {
		return DoneResult{}, fmt.Errorf("failed to get main repo root: %w", err)
	}

	// Get current branch
	branchName, err := h.git.CurrentBranch(ctx, workDir)
	if err != nil {
		return DoneResult{}, fmt.Errorf("failed to get current branch: %w", err)
	}

	// Verify piece is merged
	mergeStatus, err := h.IsBranchMerged(ctx, status.WorktreePath, branchName, input.MainBranch)
	if err != nil {
		return DoneResult{}, fmt.Errorf("failed to check merge status: %w", err)
	}

	if !mergeStatus.IsMerged && !input.Force && h.doneRequireMerged {
		return DoneResult{}, fmt.Errorf("%w; pass --force (stdin {\"force\":true}), set 'mp config set done_require_merged false', or use 'mp abandon'", ErrNotMerged)
	}

	result := DoneResult{
		PieceName:    status.PieceName,
		WorktreePath: status.WorktreePath,
		MainPath:     mainRepoRoot,
		Forced:       !mergeStatus.IsMerged,
	}

	if result.Forced {
		h.warnUnmergedDone(ctx, status.WorktreePath, branchName, input.MainBranch)
	}

	// Re-home children before the worktree (and its metadata) disappears.
	piecesDir, err := getPiecesDir(mainRepoRoot)
	if err != nil {
		return result, fmt.Errorf("failed to get pieces directory: %w", err)
	}
	if result.ReparentedChildren, err = h.ReparentChildrenOf(piecesDir, status.PieceName, false); err != nil {
		return result, err
	}

	// If we're running inside the worktree being removed, switch the active
	// client to the main repo session before the piece session dies.
	h.switchClientToMainIfInside(ctx, mainRepoRoot, status.WorktreePath)

	// Remove the worktree first and report success BEFORE killing the session:
	// when `mp done` runs inside the piece's own session, kill-session
	// terminates this very process, so the kill must be the final act.
	if err := h.git.WorktreeRemoveForce(ctx, mainRepoRoot, status.WorktreePath); err != nil {
		return result, fmt.Errorf("failed to cleanup piece: %w", err)
	}

	result.Cleaned = true

	h.deps.Output.Write(core.Message{
		Type:    core.MsgSuccess,
		Content: fmt.Sprintf("Done with piece: %s", status.PieceName),
		Data:    result,
	})
	h.record(mainRepoRoot, "piece.done", status.PieceName, branchName, status.ID, map[string]any{"merged_via": mergeStatus.Method, "forced": result.Forced})

	_ = h.mux.Kill(ctx, h.pieceSessionName(mainRepoRoot, status.PieceName))

	return result, nil
}

// warnUnmergedDone reports that an unmerged piece is being cleaned up: the
// branch stays local, and any commits its upstream lacks are called out so
// nothing is lost silently.
func (h *Handler) warnUnmergedDone(ctx context.Context, worktreePath, branchName, mainBranch string) {
	h.deps.Output.Write(core.Message{
		Type:    core.MsgWarning,
		Content: fmt.Sprintf("Piece is not merged; removing worktree anyway (branch %s kept locally)", branchName),
	})
	n, hasUpstream, err := h.git.CommitsNotOnUpstream(ctx, worktreePath, branchName, mainBranch)
	if err != nil {
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("Failed to count unpushed commits on %s: %v", branchName, err),
		})
		return
	}
	if n == 0 {
		return
	}
	suffix := ""
	if !hasUpstream {
		suffix = " (no upstream)"
	}
	h.deps.Output.Write(core.Message{
		Type:    core.MsgWarning,
		Content: fmt.Sprintf("%d commits on %s not pushed%s", n, branchName, suffix),
	})
}

// ensureSubtreeClean errors if any worktree in the subtree rooted at the given
// piece names has uncommitted changes (a rebase would refuse).
func (h *Handler) ensureSubtreeClean(ctx context.Context, piecesDir string, names []string) error {
	for _, name := range names {
		wt := filepath.Join(piecesDir, name)
		clean, err := h.git.IsClean(ctx, wt)
		if err != nil {
			return fmt.Errorf("failed to check worktree status for piece %q: %w", name, err)
		}
		if !clean {
			return fmt.Errorf("piece %q has uncommitted changes; commit or stash before merging the stack base", name)
		}
		grandchildren, err := GetPieceChildren(name, piecesDir, h.deps.FS)
		if err != nil {
			return err
		}
		if err := h.ensureSubtreeClean(ctx, piecesDir, grandchildren); err != nil {
			return err
		}
	}
	return nil
}

// mergeIntoChild merges targetBranch into the given child piece's branch
// (in its worktree), without rewriting history. Aborts the merge on conflict.
func (h *Handler) mergeIntoChild(ctx context.Context, piecesDir, childName, targetBranch string) error {
	childWorktree := filepath.Join(piecesDir, childName)
	if err := h.git.Merge(ctx, childWorktree, targetBranch); err != nil {
		_ = h.git.MergeAbort(ctx, childWorktree)
		return fmt.Errorf("failed to merge %s into piece %q (resolve manually with `mp update` from that worktree): %w", targetBranch, childName, err)
	}
	return nil
}

// rebaseSubtree rebases childName's branch onto ontoRef (cutting at fromRef),
// then recursively rebases its descendants so the whole stack stays connected.
// A piece's branch name is the same as the piece name. Returns the names of all
// pieces whose branches were rewritten.
func (h *Handler) rebaseSubtree(ctx context.Context, repoRoot, piecesDir, childName, ontoRef, fromRef string) ([]string, error) {
	childWorktree := filepath.Join(piecesDir, childName)

	grandchildren, err := GetPieceChildren(childName, piecesDir, h.deps.FS)
	if err != nil {
		return nil, err
	}
	oldChildTip, err := h.git.GetBranchCommit(ctx, repoRoot, childName)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve piece branch %q: %w", childName, err)
	}

	if err := h.git.RebaseOnto(ctx, childWorktree, ontoRef, fromRef, childName); err != nil {
		_ = h.git.RebaseAbort(ctx, childWorktree)
		return nil, fmt.Errorf("failed to rebase piece %q onto %s: %w", childName, ontoRef, err)
	}

	newChildTip, err := h.git.GetBranchCommit(ctx, repoRoot, childName)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve rebased branch %q: %w", childName, err)
	}

	migrated := []string{childName}
	for _, gc := range grandchildren {
		sub, err := h.rebaseSubtree(ctx, repoRoot, piecesDir, gc, newChildTip, oldChildTip)
		if err != nil {
			return nil, err
		}
		migrated = append(migrated, sub...)
	}
	return migrated, nil
}

// EnsureSubtreeClean verifies every worktree in the subtree rooted at each of
// names has no uncommitted changes. Exported wrapper over ensureSubtreeClean for
// reuse by the stack package.
func (h *Handler) EnsureSubtreeClean(ctx context.Context, piecesDir string, names []string) error {
	return h.ensureSubtreeClean(ctx, piecesDir, names)
}

// MergeIntoChild merges targetBranch into the given child piece's branch (in its
// worktree), aborting the merge on conflict. Exported wrapper for the stack package.
func (h *Handler) MergeIntoChild(ctx context.Context, piecesDir, childName, targetBranch string) error {
	return h.mergeIntoChild(ctx, piecesDir, childName, targetBranch)
}

// RebaseSubtree rebases childName onto ontoRef (cutting at fromRef) and recursively
// re-points its descendants, aborting on conflict. Returns the names of all pieces
// whose branches were rewritten. Exported wrapper for the stack package.
func (h *Handler) RebaseSubtree(ctx context.Context, repoRoot, piecesDir, childName, ontoRef, fromRef string) ([]string, error) {
	return h.rebaseSubtree(ctx, repoRoot, piecesDir, childName, ontoRef, fromRef)
}

// projectName returns the project name for repoRoot from its monkeypuzzle
// config, falling back to the directory base name.
// worktreeHoldingBranch returns the worktree that currently has branchToAdopt
// checked out, or nil when the branch is free. AdoptPiece decides per holder
// whether it can free the branch (reset main, relocate a foreign worktree,
// prune a stale record) — git alone would fail with a bare "exit status 128".
func (h *Handler) worktreeHoldingBranch(ctx context.Context, repoRoot, branchToAdopt string) *adapters.Worktree {
	worktrees, err := h.git.Worktrees(ctx, repoRoot)
	if err != nil {
		// If we can't inspect worktrees, let the worktree-add attempt surface the
		// underlying error rather than blocking on a probe failure.
		return nil
	}
	for i := range worktrees {
		if worktrees[i].Branch == branchToAdopt {
			return &worktrees[i]
		}
	}
	return nil
}

// repoMainBranch returns the branch the main worktree should return to when a
// piece branch is graduated out of it: "main" when that branch exists, otherwise
// "master", falling back to "main". Mirrors the main/master convention used
// elsewhere in the handler.
func (h *Handler) repoMainBranch(ctx context.Context, repoRoot string) string {
	if h.git.LocalBranchExists(ctx, repoRoot, "main") {
		return "main"
	}
	if h.git.LocalBranchExists(ctx, repoRoot, "master") {
		return "master"
	}
	return "main"
}

// trunkRemote picks the remote to base a top-level piece on: "origin" when it
// exists, otherwise the first configured remote, or "" for a local-only repo.
func (h *Handler) trunkRemote(ctx context.Context, repoRoot string) string {
	remotes, err := h.git.Remotes(ctx, repoRoot)
	if err != nil || len(remotes) == 0 {
		return ""
	}
	for _, r := range remotes {
		if r == "origin" {
			return r
		}
	}
	return remotes[0]
}

func (h *Handler) projectName(repoRoot string) string {
	return ProjectName(repoRoot, h.deps.FS)
}

// ProjectName is the project's configured name (project.name in
// monkeypuzzle.json), falling back to the repo directory's base name.
func ProjectName(repoRoot string, fs core.FS) string {
	if cfg, err := ReadConfig(repoRoot, fs); err == nil && strings.TrimSpace(cfg.Project.Name) != "" {
		return cfg.Project.Name
	}
	return filepath.Base(repoRoot)
}

// record appends a history event for a transition that has no hook of its own.
func (h *Handler) record(repoRoot, event, pieceName, branch, pieceID string, data map[string]any) {
	history.Record(h.deps.Output, history.Event{Event: event, Project: h.projectName(repoRoot), Piece: pieceName, PieceID: pieceID, Branch: branch, Data: data})
}

// pieceSessionName returns the tmux session name for a piece in a repo.
func (h *Handler) pieceSessionName(repoRoot, pieceName string) string {
	return session.Name(h.projectName(repoRoot), pieceName)
}

// mainSessionName returns the tmux session name for a repo's main worktree.
func (h *Handler) mainSessionName(repoRoot string) string {
	return session.MainName(h.projectName(repoRoot))
}

// ListPieces returns all available pieces in the pieces directory.
// Results are sorted by modification time (newest first).
// If repoRoot is empty, it will be detected from the current working directory.
func (h *Handler) ListPieces(ctx context.Context, repoRoot string) ([]PieceListItem, error) {
	// If repoRoot not provided, detect from current working directory
	if repoRoot == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("failed to get working directory: %w", err)
		}
		// Use GetMainRepoRoot to handle worktrees correctly
		detectedRoot, err := h.git.GetMainRepoRoot(ctx, wd)
		if err != nil {
			// Fallback to RepoRoot if not in a worktree
			detectedRoot, err = h.git.RepoRoot(ctx, wd)
			if err != nil {
				// If not in a git repo, use empty repoRoot (global directory)
				repoRoot = ""
			} else {
				repoRoot = detectedRoot
			}
		} else {
			repoRoot = detectedRoot
		}
	}

	piecesDir, err := getPiecesDir(repoRoot)
	if err != nil {
		return nil, fmt.Errorf("failed to get pieces directory: %w", err)
	}

	entries, err := h.deps.FS.ReadDir(piecesDir)
	if err != nil {
		if os.IsNotExist(err) {
			// No local worktrees yet, but pieces may still be placed on boxes.
			placed := h.placedItems(repoRoot)
			if placed == nil {
				return []PieceListItem{}, nil
			}
			return placed, nil
		}
		return nil, fmt.Errorf("failed to read pieces directory: %w", err)
	}

	// One worktree listing serves every piece: the branch checked out in each
	// piece worktree (usually == piece name, but not for adopted branches).
	branchByPath := map[string]string{}
	if worktrees, err := h.git.Worktrees(ctx, repoRoot); err == nil {
		for _, wt := range worktrees {
			if wt.Branch != "" {
				branchByPath[canonicalWorktreePath(wt.Path)] = wt.Branch
			}
		}
	}

	// Non-nil even when nothing matches: this slice is marshalled straight to
	// stdout, and a nil one encodes as `null`, which every JSON consumer has
	// to special-case before it can iterate.
	pieces := make([]PieceListItem, 0, len(entries))
	sessionLive := core.SessionSet(ctx, h.mux)
	projectName := h.projectName(repoRoot)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		name := entry.Name()
		worktreePath := filepath.Join(piecesDir, name)
		sessionName := session.Name(projectName, name)

		// Get modification time
		info, err := entry.Info()
		var modTime time.Time
		if err == nil {
			modTime = info.ModTime()
		}

		// Check if session exists
		hasSession := sessionLive(sessionName)

		// Read piece metadata for parent + agent info
		parent := "main"
		agentStatus := ""
		pieceID := ""
		branch := branchByPath[canonicalWorktreePath(worktreePath)]
		var agentCounts map[string]int
		var needsHuman *HumanQuestion
		if metadata, err := ReadPieceMetadata(worktreePath, h.deps.FS); err == nil {
			parent = metadata.Parent
			pieceID = metadata.ID
			needsHuman = metadata.NeedsHuman
			live := LiveAgents(metadata.Agents)
			agentStatus = AggregateAgents(live)
			agentCounts = CountAgents(live)
			// Detached or unreadable worktrees fall back to the branch the piece
			// was adopted from.
			if branch == "" {
				branch = metadata.CreatedFromBranch
			}
		}

		pieces = append(pieces, PieceListItem{
			ID:           pieceID,
			Name:         name,
			WorktreePath: worktreePath,
			SessionName:  sessionName,
			HasSession:   hasSession,
			Branch:       branch,
			ModTime:      modTime,
			Parent:       parent,
			AgentStatus:  agentStatus,
			AgentCounts:  agentCounts,
			NeedsHuman:   needsHuman,
		})
	}

	// Placed pieces (on a box) join the same list; they are never local
	// worktrees and are skipped by anything that walks piecesDir.
	pieces = append(pieces, h.placedItems(repoRoot)...)

	// Sort by modification time (newest first)
	sort.Slice(pieces, func(i, j int) bool {
		return pieces[i].ModTime.After(pieces[j].ModTime)
	})

	return pieces, nil
}

// canonicalWorktreePath makes filesystem paths comparable with paths emitted
// by Git. This matters on macOS, where temporary paths commonly enter through
// /var while `git worktree list` reports the same directory through /private/var.
func canonicalWorktreePath(path string) string {
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(resolved)
	}
	return path
}

// TreeNode represents a node in the piece tree
type TreeNode struct {
	Piece    *PieceListItem // nil for root/main node
	Children []*TreeNode
	IsOrphan bool // true if parent piece doesn't exist
}

// BuildPieceTree builds a tree structure from a list of pieces.
// Returns the root node (representing "main") with children attached.
// Orphaned pieces (parent doesn't exist) are grouped under a special orphan node.
//
// Two-phase: create one node per piece up front, then link each node to its
// parent. Linking against the pre-built node map means input order is
// irrelevant — a child sorting before its parent (the mod-time sort puts the
// newest piece first) can never create a duplicate node.
func BuildPieceTree(pieces []PieceListItem) *TreeNode {
	root := &TreeNode{Piece: nil, Children: []*TreeNode{}}

	// First pass: one node per piece
	nodes := make(map[string]*TreeNode, len(pieces))
	for i := range pieces {
		nodes[pieces[i].Name] = &TreeNode{Piece: &pieces[i], Children: []*TreeNode{}}
	}

	// Second pass: link to parent, or group under the orphan node
	var orphanNode *TreeNode
	for i := range pieces {
		piece := &pieces[i]
		node := nodes[piece.Name]
		switch {
		case piece.Parent == "main":
			root.Children = append(root.Children, node)
		case nodes[piece.Parent] != nil:
			parent := nodes[piece.Parent]
			parent.Children = append(parent.Children, node)
		default:
			// This piece's parent doesn't exist - it's orphaned
			if orphanNode == nil {
				orphanNode = &TreeNode{Piece: nil, Children: []*TreeNode{}, IsOrphan: true}
				root.Children = append(root.Children, orphanNode)
			}
			orphanNode.Children = append(orphanNode.Children, node)
		}
	}

	return root
}

// SwitchPiece switches to a piece by name.
// Returns a SwitchResult naming the method used ("multiplexer" or "path");
// the caller presents the path itself when there's no session to attach.
// Special case: "main" or "master" switches to the main repo session.
func (h *Handler) SwitchPiece(ctx context.Context, name string) (SwitchResult, error) {
	// Detect repo root from current working directory or piece worktree
	wd, err := os.Getwd()
	if err != nil {
		return SwitchResult{}, fmt.Errorf("failed to get working directory: %w", err)
	}

	// Get main repo root (handles being inside a worktree)
	mainRepoRoot, err := h.git.GetMainRepoRoot(ctx, wd)
	if err != nil {
		// Fallback to regular repo root
		mainRepoRoot, err = h.git.RepoRoot(ctx, wd)
		if err != nil {
			return SwitchResult{}, fmt.Errorf("not in a git repository: %w", err)
		}
	}

	// Special handling for "main" or "master" - switch to main repo
	if name == "main" || name == "master" {
		return h.switchToMain(ctx, mainRepoRoot, name)
	}

	pieces, err := h.ListPieces(ctx, mainRepoRoot)
	if err != nil {
		return SwitchResult{}, err
	}

	// Find the piece
	var target *PieceListItem
	for i := range pieces {
		if pieces[i].Name == name {
			target = &pieces[i]
			break
		}
	}
	if target == nil {
		// Build list of available pieces for error message
		var names []string
		for _, p := range pieces {
			names = append(names, p.Name)
		}
		if len(names) == 0 {
			return SwitchResult{}, fmt.Errorf("piece %q not found (no pieces exist)", name)
		}
		return SwitchResult{}, fmt.Errorf("piece %q not found. Available: %s", name, strings.Join(names, ", "))
	}

	if target.IsPlaced() {
		return SwitchResult{}, fmt.Errorf("%w: %q is on %s at %s (ssh %s, then cd there; with tmux on the box: `ssh -t %s tmux new -A -s %s -c %s`)", ErrPiecePlaced, name, target.Host, target.WorktreePath, target.Host, target.Host, target.SessionName, target.WorktreePath)
	}

	result := SwitchResult{Piece: *target}
	h.record(mainRepoRoot, "piece.switched", target.Name, target.Branch, "", nil)

	// No session management: callers surface the path from the result JSON.
	if adapters.IsNoopMultiplexer(h.mux) {
		result.Method = "path"
		return result, nil
	}

	// Try to switch using multiplexer (creates session if needed)
	if err := h.mux.SwitchTo(ctx, target.SessionName, target.WorktreePath); err != nil {
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("session switch failed (%v); falling back to path", err),
		})
		result.Method = "path"
		return result, nil
	}

	result.Method = "multiplexer"
	result.Piece.HasSession = true
	h.deps.Output.Write(core.Message{
		Type:    core.MsgSuccess,
		Content: fmt.Sprintf("Switched to piece: %s", name),
		Data:    result,
	})
	return result, nil
}

// switchToMain switches to the main repo session.
func (h *Handler) switchToMain(ctx context.Context, mainRepoRoot, name string) (SwitchResult, error) {
	sessionName := h.mainSessionName(mainRepoRoot)

	// Build result with main repo info
	result := SwitchResult{
		Piece: PieceListItem{
			Name:         name,
			WorktreePath: mainRepoRoot,
			SessionName:  sessionName,
			HasSession:   h.mux.Exists(ctx, sessionName),
		},
	}
	h.record(mainRepoRoot, "piece.switched", name, name, "", nil)

	// No session management: callers surface the path from the result JSON.
	if adapters.IsNoopMultiplexer(h.mux) {
		result.Method = "path"
		return result, nil
	}

	// Try to switch using multiplexer (creates session if needed)
	if err := h.mux.SwitchTo(ctx, sessionName, mainRepoRoot); err != nil {
		h.deps.Output.Write(core.Message{
			Type:    core.MsgWarning,
			Content: fmt.Sprintf("session switch failed (%v); falling back to path", err),
		})
		result.Method = "path"
		return result, nil
	}

	result.Method = "multiplexer"
	result.Piece.HasSession = true
	h.deps.Output.Write(core.Message{
		Type:    core.MsgSuccess,
		Content: fmt.Sprintf("Switched to %s", name),
		Data:    result,
	})
	return result, nil
}

// PieceForBranch returns the piece whose worktree has the given branch checked
// out (falling back to created_from_branch metadata for detached worktrees), or
// nil when no piece holds it. This is the branch → piece reverse lookup: an
// adopted "feat/add-foo" lives in piece "add-foo", and switching by either name
// must find the same piece.
func (h *Handler) PieceForBranch(ctx context.Context, repoRoot, branch string) (*PieceListItem, error) {
	pieces, err := h.ListPieces(ctx, repoRoot)
	if err != nil {
		return nil, err
	}
	for i := range pieces {
		if pieces[i].Branch == branch {
			return &pieces[i], nil
		}
	}
	return nil, nil
}

// ResolveSwitchTarget classifies a free-form switch target — a piece name, a
// branch (local, remote, or already adopted), or a brand-new name — without
// side effects. Precedence: trunk, existing piece (by name, then sanitized
// name, then checked-out branch), local branch, remote ref, new. A piece always
// beats an unadopted branch of the same name so switching stays idempotent;
// explicit --branch/--piece selectors bypass this resolver.
func (h *Handler) ResolveSwitchTarget(ctx context.Context, repoRoot, target string) (SwitchTarget, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return SwitchTarget{}, fmt.Errorf("empty switch target")
	}
	if target == "main" || target == "master" {
		return SwitchTarget{Kind: TargetMain}, nil
	}

	pieces, err := h.ListPieces(ctx, repoRoot)
	if err != nil {
		return SwitchTarget{}, err
	}
	// Exact piece name first; the sanitized form only when nothing matches raw,
	// so a piece literally named like the paste always wins.
	for i := range pieces {
		if pieces[i].Name == target {
			return SwitchTarget{Kind: TargetPiece, Piece: &pieces[i]}, nil
		}
	}
	if sanitized := SanitizePieceName(target); sanitized != target {
		for i := range pieces {
			if pieces[i].Name == sanitized {
				return SwitchTarget{Kind: TargetPiece, Piece: &pieces[i]}, nil
			}
		}
	}
	// Branch → piece reverse lookup: the target may be the branch checked out
	// in a piece whose name differs (adopted "feat/x" → piece "x").
	for i := range pieces {
		if pieces[i].Branch == target {
			return SwitchTarget{Kind: TargetPiece, Piece: &pieces[i]}, nil
		}
	}

	derivedName := SanitizePieceName(StripBranchPrefix(target))
	if h.git.LocalBranchExists(ctx, repoRoot, target) {
		return SwitchTarget{Kind: TargetAdoptLocal, Branch: target, PieceName: derivedName}, nil
	}

	// Remote form pasted verbatim ("origin/foo")? detectRemoteRef only checks
	// that "origin" is a configured remote name — verify the branch actually
	// exists there too, so a typo'd remote ref (origin/typo-branch) falls
	// through to TargetNew (create-gated) instead of TargetAdoptRemote, which
	// would fail later with a raw `git fetch` error instead of the
	// --create hint.
	remotes, remotesErr := h.git.ListRemoteBranches(ctx, repoRoot)
	if remoteName, remoteBranch := h.detectRemoteRef(ctx, repoRoot, target); remoteName != "" {
		if remotesErr == nil && remoteRefExists(remotes, target) {
			return SwitchTarget{
				Kind:      TargetAdoptRemote,
				Branch:    target,
				PieceName: SanitizePieceName(StripBranchPrefix(remoteBranch)),
			}, nil
		}
	} else if remotesErr == nil {
		// Bare name that only exists on a remote ("foo" → "origin/foo")?
		// Prefer origin when the name exists on more than one remote, so
		// resolution is deterministic in multi-remote setups.
		if match := bestRemoteMatch(remotes, target); match != "" {
			return SwitchTarget{Kind: TargetAdoptRemote, Branch: match, PieceName: derivedName}, nil
		}
	}

	return SwitchTarget{Kind: TargetNew, Branch: target, PieceName: derivedName}, nil
}

// remoteRefExists reports whether ref (e.g. "origin/foo") is present among
// remote-tracking branches.
func remoteRefExists(remotes []string, ref string) bool {
	for _, r := range remotes {
		if r == ref {
			return true
		}
	}
	return false
}

// bestRemoteMatch finds a remote-tracking ref whose branch name (the part
// after the first "/") equals name, preferring "origin" when the name exists
// on more than one remote so resolution stays deterministic.
func bestRemoteMatch(remotes []string, name string) string {
	match := ""
	for _, r := range remotes {
		idx := strings.IndexByte(r, '/')
		if idx <= 0 || r[idx+1:] != name {
			continue
		}
		if match == "" {
			match = r
		}
		if strings.HasPrefix(r, "origin/") {
			return r
		}
	}
	return match
}
