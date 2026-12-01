package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"

	"github.com/jewell-lgtm/monkeypuzzle/internal/adapters"
	"github.com/jewell-lgtm/monkeypuzzle/internal/config"
	"github.com/jewell-lgtm/monkeypuzzle/internal/core"
	agentcmd "github.com/jewell-lgtm/monkeypuzzle/internal/core/agent"
	piececmd "github.com/jewell-lgtm/monkeypuzzle/internal/core/piece"
	projectcmd "github.com/jewell-lgtm/monkeypuzzle/internal/core/project"
	"github.com/jewell-lgtm/monkeypuzzle/internal/core/session"
	"github.com/jewell-lgtm/monkeypuzzle/internal/registry"
	"github.com/jewell-lgtm/monkeypuzzle/internal/tui/dashboard"
	"github.com/jewell-lgtm/monkeypuzzle/pkg/cli"
)

// maxBranchesPerProject caps the cross-project dashboard's per-project branch
// list to keep the picker bounded before fuzzy filtering.
const maxBranchesPerProject = 10

var goCmd = &cobra.Command{
	Use:   "go",
	Short: "Switch across all registered repos (the cross-project form of `mp switch`)",
	Long: `Pick a registered monkeypuzzle project and jump to its worktree session — from
anywhere, regardless of the current repo. This is ` + "`mp switch --all`" + ` under a
shorter name; bare ` + "`mp`" + ` is the same picker scoped to the current project.

With a terminal, opens an interactive fuzzy picker. Each repo starts collapsed
(one row per repo); press → to expand it and reveal its pieces and branches, or
just press Enter on a collapsed repo to jump to its main worktree. Typing filters
across everything (expanded or not); ↑/↓ and PgUp/PgDn scroll.

With --json (or no TTY) it prints the full per-project detail so automation can
build its own pickers. --pieces-only outputs a smaller JSON snapshot for piece
pickers. --cached reads the last saved snapshot instead of querying projects.
A fresh query updates the matching snapshot.`,
	Args: cobra.NoArgs,
	RunE: runGo,
}

var flagDashJSON, flagGoCached, flagGoPiecesOnly bool

func init() {
	goCmd.Flags().BoolVar(&flagDashJSON, "json", false, "Output JSON instead of the interactive picker")
	goCmd.Flags().BoolVar(&flagGoCached, "cached", false, "Read the last saved project and piece snapshot")
	goCmd.Flags().BoolVar(&flagGoPiecesOnly, "pieces-only", false, "Output JSON for piece pickers without branch candidates or session and agent status")
	rootCmd.AddCommand(goCmd)

	// Bare `mp` opens a fuzzy picker scoped to the current project (repo-local).
	// Outside a monkeypuzzle project it prints context-aware guidance, then
	// falls through to the same cross-project view `mp go` shows (when there
	// are registered projects to jump to).
	rootCmd.Flags().BoolVar(&flagDashJSON, "json", false, "Output JSON instead of the interactive dashboard")
	rootCmd.RunE = runRoot
}

// dashPiece is the JSON shape for a piece worktree in the dashboard.
type dashPiece struct {
	Name         string `json:"name"`
	WorktreePath string `json:"worktree_path"`
	SessionName  string `json:"session_name"`
	HasSession   bool   `json:"has_session"`
	// Branch is the branch checked out in the piece worktree; differs from Name
	// for adopted branches (e.g. "feat/add-foo" → piece "add-foo").
	Branch string `json:"branch,omitempty"`
	// AgentStatus / AgentCounts mirror PieceListItem: the aggregate status of
	// agents reported in the piece, for badges and blocked-first sorting.
	AgentStatus string         `json:"agent_status,omitempty"`
	AgentCounts map[string]int `json:"agent_counts,omitempty"`
	// PRNumber / PRDraft mirror the piece's locally-stored PR metadata (written
	// by `mp pr create`, flipped by `mp pr ready`), so pickers can badge pieces
	// without a forge round-trip.
	PRNumber int  `json:"pr_number,omitempty"`
	PRDraft  bool `json:"pr_draft,omitempty"`
}

// dashBranch is the JSON shape for a git branch that is not yet adopted as a
// piece. The picker uses these rows to adopt a branch on the fly. Remote marks
// a remote-only ref (e.g. "origin/foo") with no local branch yet.
type dashBranch struct {
	Name   string `json:"name"`
	Remote bool   `json:"remote,omitempty"`
}

// dashProject is the JSON shape for one project in the dashboard.
type dashProject struct {
	projectcmd.Info
	MainSession string       `json:"main_session"`
	Pieces      []dashPiece  `json:"pieces"`
	Branches    []dashBranch `json:"branches,omitempty"`
	Error       string       `json:"error,omitempty"`
}

// cwdState classifies the current working directory for bare `mp`.
type cwdState int

const (
	cwdInProject      cwdState = iota // inside a monkeypuzzle project (.monkeypuzzle/monkeypuzzle.json present)
	cwdRepoNotProject                 // inside a git repo that hasn't been `mp init`-ed
	cwdNotRepo                        // not inside a git repo at all
)

// classifyCwd determines whether the current working directory is inside a
// monkeypuzzle project, inside a plain (non-init'd) git repo, or outside any
// repo. It resolves the main repo root so it also works from inside a piece
// worktree, and returns that root for the in-project and repo-not-project cases.
func classifyCwd(ctx context.Context) (root string, state cwdState) {
	wd, err := os.Getwd()
	if err != nil {
		return "", cwdNotRepo
	}
	git := adapters.NewGit(adapters.NewOSExec())
	root, err = git.GetMainRepoRoot(ctx, wd)
	if err != nil {
		if root, err = git.RepoRoot(ctx, wd); err != nil {
			return "", cwdNotRepo
		}
	}
	// The registry stores symlink-resolved paths; match that so lookups succeed
	// on systems where the repo lives under a symlinked prefix.
	if resolved, rerr := filepath.EvalSymlinks(root); rerr == nil {
		root = resolved
	}
	if registry.IsProject(root) {
		return root, cwdInProject
	}
	return root, cwdRepoNotProject
}

func collectDashboard(ctx context.Context, infos []projectcmd.Info, piecesOnly bool) []dashProject {
	// No-op loading: the dashboard renders interactively (and prints JSON in
	// non-TTY mode), so a stray "⏳ Fetching projects..." line printed to stderr
	// during collection would just linger above the picker.
	deps := core.NewDeps(
		adapters.NewOSFS(""),
		adapters.NewTextOutput(os.Stderr),
		adapters.NewOSExec(),
		http.DefaultClient,
		adapters.SetupNoopLoading(),
	)
	var handler *piececmd.Handler
	if piecesOnly {
		handler = piececmd.NewHandler(deps)
	} else {
		handler = newPieceHandler(deps)
	}
	git := adapters.NewGit(adapters.NewOSExec())

	collectProject := func(info projectcmd.Info) dashProject {
		dp := dashProject{Info: info, MainSession: session.MainName(info.Name)}
		// Remote projects are listed but not enumerated: their pieces live on
		// the host (`mp --project <name> list` proxies into them).
		if info.Host == "" && info.Exists && info.IsProject {
			pieces, err := handler.ListPieces(ctx, info.Path)
			if err != nil {
				dp.Error = err.Error()
			} else {
				for _, pc := range pieces {
					d := dashPiece{
						Name:         pc.Name,
						WorktreePath: pc.WorktreePath,
						SessionName:  pc.SessionName,
						HasSession:   pc.HasSession,
						Branch:       pc.Branch,
					}
					if !piecesOnly {
						d.AgentStatus = pc.AgentStatus
						d.AgentCounts = pc.AgentCounts
						if md, err := piececmd.ReadPRMetadata(pc.WorktreePath, deps.FS); err == nil && md.PRNumber > 0 {
							d.PRNumber = md.PRNumber
							d.PRDraft = md.Draft
						}
					}
					dp.Pieces = append(dp.Pieces, d)
				}
			}
			if !piecesOnly {
				piecePaths := make([]string, 0, len(dp.Pieces))
				for _, pc := range dp.Pieces {
					piecePaths = append(piecePaths, pc.WorktreePath)
				}
				dp.Branches = collectProjectBranches(ctx, git, info.Path, piecePaths)
			}
		}
		return dp
	}

	out := make([]dashProject, len(infos))
	if !piecesOnly {
		for i, info := range infos {
			out[i] = collectProject(info)
		}
		return out
	}

	// Repo probes are independent. Bound concurrent Git processes and keep
	// the registry's order in the result.
	var workers sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, info := range infos {
		slots <- struct{}{}
		workers.Go(func() {
			defer func() { <-slots }()
			out[i] = collectProject(info)
		})
	}
	workers.Wait()
	return out
}

// overlayAgentBadges replaces the metadata-derived agent badges with the live
// merged view (hook reports + zero-install pane detection) — the same source
// the agent picker uses, so a crashed or hook-less agent shows correctly.
func overlayAgentBadges(ctx context.Context, deps core.Deps, projectPath string, pieces []dashPiece) {
	items, err := newAgentHandler(deps).List(ctx, projectPath)
	if err != nil {
		return
	}
	counts := make(map[string]map[string]int)
	for _, item := range items {
		if counts[item.Piece] == nil {
			counts[item.Piece] = make(map[string]int)
		}
		counts[item.Piece][item.Status]++
	}
	for i := range pieces {
		pieces[i].AgentCounts = counts[pieces[i].Name]
		pieces[i].AgentStatus = agentcmd.AggregateCounts(counts[pieces[i].Name])
	}
}

// collectProjectBranches returns git branches that are candidates for adoption:
// not main/master, not checked out in the main repo or an existing piece
// worktree, and not held by a locked worktree. A branch checked out in some
// *other* worktree (e.g. one an agent created) still qualifies — adopting it
// relocates that worktree into the pieces dir. Local branches come first,
// then remote-only refs (e.g. "origin/foo") that have no local branch yet —
// adopting one fetches the remote and creates a tracking worktree.
func collectProjectBranches(ctx context.Context, git *adapters.Git, projectPath string, pieceWorktrees []string) []dashBranch {
	locals, err := git.ListLocalBranches(ctx, projectPath)
	if err != nil {
		return nil
	}
	checkedOut := unadoptableBranches(ctx, git, projectPath, pieceWorktrees)

	localSet := make(map[string]bool, len(locals))
	for _, b := range locals {
		localSet[b] = true
	}

	out := make([]dashBranch, 0, maxBranchesPerProject)
	for _, b := range locals {
		if b == "main" || b == "master" || checkedOut[b] {
			continue
		}
		out = append(out, dashBranch{Name: b})
		if len(out) >= maxBranchesPerProject {
			return out
		}
	}

	// Remote-only branches: the bug we're fixing is that you couldn't create a
	// piece from a branch that exists on origin but not locally.
	remotes, err := git.ListRemoteBranches(ctx, projectPath)
	if err != nil {
		return out
	}
	seen := map[string]bool{}
	for _, r := range remotes {
		short := remoteBranchShortName(r)
		if short == "" || short == "main" || short == "master" {
			continue
		}
		// Skip remotes that already have a local branch (the local row covers
		// them) or whose branch is checked out, and dedupe across remotes.
		if localSet[short] || checkedOut[short] || seen[short] {
			continue
		}
		seen[short] = true
		out = append(out, dashBranch{Name: r, Remote: true})
		if len(out) >= maxBranchesPerProject {
			break
		}
	}
	return out
}

// unadoptableBranches returns the set of branch names `mp adopt` cannot take
// over: those checked out in the main repo checkout, in an existing piece
// worktree, or in a locked worktree. On probe failure it returns an empty set —
// better to show too much than to silently hide everything.
func unadoptableBranches(ctx context.Context, git *adapters.Git, projectPath string, pieceWorktrees []string) map[string]bool {
	worktrees, err := git.Worktrees(ctx, projectPath)
	if err != nil {
		return map[string]bool{}
	}
	pieceSet := make(map[string]bool, len(pieceWorktrees))
	for _, p := range pieceWorktrees {
		pieceSet[filepath.Clean(p)] = true
	}
	mainPath := filepath.Clean(projectPath)
	out := map[string]bool{}
	for _, wt := range worktrees {
		if wt.Branch == "" || wt.Prunable {
			// Detached worktrees hold no branch; a prunable record's branch is
			// still adoptable (adopt prunes it first).
			continue
		}
		path := filepath.Clean(wt.Path)
		if path == mainPath || pieceSet[path] || wt.Locked {
			out[wt.Branch] = true
		}
	}
	return out
}

// remoteBranchShortName strips the leading "<remote>/" from a remote ref like
// "origin/foo" → "foo" (preserving any further slashes, e.g.
// "origin/feature/x" → "feature/x"). Returns "" if there's nothing after the
// remote name.
func remoteBranchShortName(ref string) string {
	if i := strings.IndexByte(ref, '/'); i > 0 && i < len(ref)-1 {
		return ref[i+1:]
	}
	return ""
}

func dashboardRows(projects []dashProject) []dashboard.Row {
	var rows []dashboard.Row
	for _, p := range projects {
		rows = append(rows, dashboard.Row{
			Kind:         dashboard.RowProject,
			Project:      p.Name,
			ProjectPath:  p.Path,
			WorktreePath: p.Path,
			SessionName:  p.MainSession,
			Branch:       p.Branch,
			PieceCount:   p.PieceCount,
			Missing:      !p.Exists,
		})
		// Only existing project repos can host a new piece. Missing projects
		// would just fail downstream.
		if p.Exists && p.IsProject {
			rows = append(rows, dashboard.Row{
				Kind:        dashboard.RowNewPiece,
				Project:     p.Name,
				ProjectPath: p.Path,
			})
		}
		for _, pc := range p.Pieces {
			rows = append(rows, dashboard.Row{
				Kind:         dashboard.RowPiece,
				Project:      p.Name,
				ProjectPath:  p.Path,
				Piece:        pc.Name,
				WorktreePath: pc.WorktreePath,
				SessionName:  pc.SessionName,
				HasSession:   pc.HasSession,
			})
		}
		for _, br := range p.Branches {
			rows = append(rows, dashboard.Row{
				Kind:        dashboard.RowBranch,
				Project:     p.Name,
				ProjectPath: p.Path,
				Branch:      br.Name,
				Remote:      br.Remote,
			})
		}
	}
	return rows
}

// runRoot handles bare `mp`: a fuzzy picker scoped to the current monkeypuzzle
// project. Outside a project it prints context-aware guidance (run `mp init`)
// and then falls through to the cross-project picker/JSON `mp go` shows, when
// there are registered projects to jump to.
func runRoot(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	root, state := classifyCwd(ctx)
	if state != cwdInProject {
		return guideOutsideProject(ctx, state, root)
	}
	return renderDashboard(ctx, []projectcmd.Info{projectcmd.Describe(root)})
}

// runGo handles `mp go`: a repo switcher across every registered project. The
// interactive picker shows each repo collapsed (one row per repo) and lets you
// expand a repo to reveal its pieces/branches; Enter on a collapsed repo jumps
// straight to its main worktree. With --json (or no TTY) it prints the full
// per-project detail.
func runGo(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	if flagGoPiecesOnly || flagDashJSON || !cli.IsStdoutTerminal() || !cli.IsTerminal() {
		projects, err := loadGoDashboard(ctx, flagGoCached, flagGoPiecesOnly, true)
		if err != nil {
			return err
		}
		if flagGoPiecesOnly {
			return cli.PrintJSON(map[string]any{"projects": projects})
		}
		return printDashboardJSON(ctx, projects)
	}
	load := goDashboardLoader(ctx, flagGoCached)
	return runDashboardTUI(ctx, func() tea.Msg {
		projects, err := load()
		return dashboard.RowsMsg{Rows: dashboardRows(projects), Err: err}
	})
}

// goDashboardLoader loads the interactive picker's rows. Only the first load
// may read the saved snapshot: the picker reloads after a lifecycle action and
// must show what that action changed.
func goDashboardLoader(ctx context.Context, cached bool) func() ([]dashProject, error) {
	return func() ([]dashProject, error) {
		projects, err := loadGoDashboard(ctx, cached, false, false)
		cached = false
		return projects, err
	}
}

// guideOutsideProject handles bare `mp` outside a monkeypuzzle project: it
// prints context-aware guidance (run `mp init` for an un-init'd repo, cd/clone
// for a non-repo) to stderr, then falls through to the cross-project picker —
// the same view as `mp go` — when there are registered projects to jump to.
// In JSON / non-TTY mode the guidance and the project list are merged into one
// structured object so automation gets a loud, parseable signal.
func guideOutsideProject(ctx context.Context, state cwdState, root string) error {
	infos, err := projectcmd.List()
	if err != nil {
		infos = nil
	}
	hasProjects := len(infos) > 0

	var reason, action string
	switch state {
	case cwdRepoNotProject:
		reason = fmt.Sprintf("This repo (%s) isn't set up for monkeypuzzle yet.", root)
		action = "Run `mp init` here to get started."
	default: // cwdNotRepo
		reason = "You're not inside a git repository."
		action = "cd into a repo and run `mp init`, or clone one first."
	}

	// Human-readable guidance always goes to stderr (per the output convention),
	// regardless of TTY, so it never mixes into the JSON on stdout.
	fmt.Fprintln(os.Stderr, reason)
	fmt.Fprintln(os.Stderr, action)
	if hasProjects && cli.IsTerminal() && cli.IsStdoutTerminal() && !flagDashJSON {
		fmt.Fprintln(os.Stderr, "Pick a registered project to jump to instead:")
		// Fall through to the cross-project picker (the `mp go` view).
		return runDashboardTUI(ctx, dashboardLoadCmd(ctx, infos))
	}

	// JSON / non-TTY: emit the guidance and the full project detail in one
	// object, so "no project here" and "here's everywhere you could go" arrive
	// together instead of an empty list automation might mistake for "no
	// projects exist".
	if flagDashJSON || !cli.IsStdoutTerminal() || !cli.IsTerminal() {
		projects := collectDashboard(ctx, infos, false)
		return cli.PrintJSON(map[string]any{
			"projects":     projects,
			"in_project":   false,
			"reason":       reason,
			"suggestion":   action,
			"has_projects": hasProjects,
		})
	}
	return nil
}

func renderDashboard(ctx context.Context, infos []projectcmd.Info) error {
	// Non-interactive: collect synchronously and print JSON. Only this path
	// pays for the live agent-badge overlay — the interactive TUI doesn't
	// render agent fields, so running detection there would be per-pane tmux
	// execs for nothing.
	if flagDashJSON || !cli.IsStdoutTerminal() || !cli.IsTerminal() {
		projects := collectDashboard(ctx, infos, false)
		refreshAgentBadges(ctx, projects)
		return printDashboardJSON(ctx, projects)
	}

	// Interactive: collect inside the Bubble Tea program so the spinner animates
	// while loading and clears once the rows are ready.
	return runDashboardTUI(ctx, dashboardLoadCmd(ctx, infos))
}

func printDashboardJSON(ctx context.Context, projects []dashProject) error {
	payload := map[string]any{"projects": projects}
	// Tell consumers (the tmux plugin's pickers, agents) which project the
	// caller is standing in, so they can hard-scope without path arithmetic.
	if root, state := classifyCwd(ctx); state == cwdInProject {
		payload["in_project"] = true
		payload["current_project"], _ = registry.ProjectName(root)
	} else {
		payload["in_project"] = false
	}
	return cli.PrintJSON(payload)
}

// dashboardLoadCmd returns a Bubble Tea command that collects the dashboard for
// the given projects and delivers the rows (or an error) as a RowsMsg.
func dashboardLoadCmd(ctx context.Context, infos []projectcmd.Info) tea.Cmd {
	return func() tea.Msg {
		projects := collectDashboard(ctx, infos, false)
		return dashboard.RowsMsg{Rows: dashboardRows(projects)}
	}
}

// runDashboardTUI runs the interactive picker with a spinner that loads via
// loadCmd, then dispatches the chosen row. Shared by `mp go` and `mp switch`.
func runDashboardTUI(ctx context.Context, loadCmd tea.Cmd) error {
	sessionLabel := ""
	if cfg, err := config.LoadUserConfig(); err == nil && cfg.Multiplexer != "" && cfg.Multiplexer != "none" {
		sessionLabel = cfg.Multiplexer
	}
	initial := dashboard.NewLoading(loadCmd)
	initial.SessionLabel = sessionLabel
	// The lifecycle keys act on a row and come back to the list, so the picker
	// runs in a loop: only a switch (or a cancel) leaves it. loadCmd recollects
	// on every call, so the reopened picker reflects what just changed.
	for {
		p := tea.NewProgram(initial)
		m, err := p.Run()
		if err != nil {
			return err
		}
		model := m.(dashboard.Model)
		if model.Err != nil {
			return model.Err
		}
		row, ok := model.SelectedRow()
		if !ok {
			return nil // cancelled
		}
		if model.Action == dashboard.ActionSwitch {
			return dispatchPickedRow(ctx, row)
		}
		reopen, err := finishPickedRow(ctx, row, model.Action)
		if err != nil {
			return err
		}
		if !reopen {
			return nil
		}
		initial = dashboard.NewLoading(loadCmd)
		initial.SessionLabel = sessionLabel
	}
}

// attachSession switches to (creating if needed) the given multiplexer session.
// If no multiplexer is configured, or mp is not in an interactive session
// context (agents/scripts, or a terminal outside the multiplexer — see
// chooseMultiplexer), it prints the worktree path so callers can `cd` into it
// instead. This keeps `mp switch` / `mp go` from creating or hijacking a
// session when driven through the stateless API.
func attachSession(ctx context.Context, sessionName, workDir string) error {
	mux := chooseMultiplexer(adapters.NewOSExec())
	if adapters.IsNoopMultiplexer(mux) || !mux.IsInstalled(ctx) {
		// No session management here: the path, for `cd "$(mp switch ...)"`.
		surfacePath(workDir)
		maybeOpenAfter(ctx, workDir)
		return nil
	}
	if err := mux.SwitchTo(ctx, sessionName, workDir); err != nil {
		// Fall back to the path.
		surfacePath(workDir)
		maybeOpenAfter(ctx, workDir)
		return nil
	}
	fmt.Fprintf(os.Stderr, "Attached %s\n", sessionName)
	maybeOpenAfter(ctx, workDir)
	return nil
}
