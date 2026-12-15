package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jewell-lgtm/monkeypuzzle/pkg/cli"
)

var mp mpRunner = runMP

var now = time.Now

// --- start -----------------------------------------------------------------

func startCmd() *cobra.Command {
	var handover, prompt, project, name, piece, parent, remote string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "start (--handover <path> | --prompt <text>) [flags] [-- <launcher args>]",
		Short: "Create a piece, or take an existing one, and launch its agent",
		Long: `Create a piece (mp create --skip-switch), put it on the desk, and launch its
agent with the desk's launcher, without moving your focus. --piece takes a
piece that already exists instead of creating one; starting a piece that is
already on this desk records the new brief and launches again.

--handover names a brief the agent reads; --prompt is the brief itself. The
args after -- go to the launcher (a configured launcher can take e.g.
--step grill). Without a configured launcher the agent command (default
"claude") is started in the piece's session with 'mp agent start'.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if (handover == "") == (prompt == "") {
				return errors.New("give exactly one of --handover or --prompt")
			}
			extra := args
			if dash := cmd.ArgsLenAtDash(); dash > 0 {
				return errors.New("put launcher args after --")
			}
			if piece != "" && (name != "" || parent != "" || remote != "") {
				return errors.New("--piece takes an existing piece: --name, --parent and --remote are for creating one")
			}
			return runStart(cmd.Context(), startInput{
				handover: handover, prompt: prompt, project: project, name: name, piece: piece,
				parent: parent, remote: remote, extra: extra, json: asJSON,
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&handover, "handover", "", "Path to the handover the agent works from")
	f.StringVar(&prompt, "prompt", "", "The brief itself, when there is no handover")
	f.StringVar(&project, "project", "", "Registered project (name or path); default: the current directory's")
	f.StringVar(&name, "name", "", "Piece name (default: from the handover's file name, or derived from the prompt by mp)")
	f.StringVar(&piece, "piece", "", "Existing piece to start, instead of creating one")
	f.StringVar(&parent, "parent", "", "Parent piece to branch from")
	f.StringVar(&remote, "remote", "", "Place the piece on this ssh box (mp create --remote)")
	f.BoolVar(&asJSON, "json", false, "Output JSON even on a terminal")
	return cmd
}

type startInput struct {
	handover, prompt, project, name, piece, parent, remote string
	extra                                                  []string
	json                                                   bool
}

type startResult struct {
	Desk         string   `json:"desk"`
	PieceID      string   `json:"piece_id"`
	Piece        string   `json:"piece"`
	Project      string   `json:"project"`
	WorktreePath string   `json:"worktree_path"`
	Host         string   `json:"host,omitempty"`
	Launcher     []string `json:"launcher"`
	LaunchError  string   `json:"launch_error,omitempty"`
}

var slugUnsafe = regexp.MustCompile(`[^a-z0-9]+`)

func slugFromPath(path string) string {
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return strings.Trim(slugUnsafe.ReplaceAllString(strings.ToLower(stem), "-"), "-")
}

func runStart(ctx context.Context, in startInput) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	desk, err := resolveDesk(flagDesk, cfg)
	if err != nil {
		return err
	}
	brief := in.prompt
	if in.handover != "" {
		abs, err := filepath.Abs(in.handover)
		if err != nil {
			return err
		}
		if _, err := os.Stat(abs); err != nil {
			return fmt.Errorf("handover: %w", err)
		}
		in.handover = abs
		brief = "Read the handover at " + abs + " and work it."
		if in.name == "" {
			in.name = slugFromPath(abs)
		}
	}

	var created mpCreated
	if in.piece != "" {
		created, err = existingPiece(ctx, in.project, in.piece)
	} else {
		created, err = createPiece(ctx, in)
		if err != nil && strings.Contains(err.Error(), "piece already exists") {
			return fmt.Errorf("%w: pass --piece to start the existing piece", err)
		}
	}
	if err != nil {
		return err
	}
	if created.ID == "" {
		return fmt.Errorf("mp gave piece %q no id", created.Name)
	}

	projectName, projectRoot, host, err := locateByID(ctx, created.ID)
	if err != nil {
		return err
	}
	t := now()
	entry := Entry{
		PieceID: created.ID, Desk: desk, ProjectRoot: projectRoot, Piece: created.Name,
		State: "working", Line: "started by the desk", UpdatedAt: t,
		Handover: in.handover, Prompt: in.prompt, StartedAt: t,
	}
	if err := withStore(func(s *Store) error {
		old, err := s.Get(created.ID)
		switch {
		case errors.Is(err, errNotFound):
		case err != nil:
			return err
		case old.Desk != desk:
			return fmt.Errorf("%s is on desk %s: take it off there first (mp desk --desk %s status clear --piece %s)", created.Name, old.Desk, old.Desk, created.Name)
		default:
			entry.StartedAt = old.StartedAt
		}
		return s.Put(entry)
	}); err != nil {
		return err
	}

	res := startResult{
		Desk: desk, PieceID: created.ID, Piece: created.Name, Project: projectName,
		WorktreePath: created.WorktreePath, Host: host,
	}
	launcher, launchErr := launch(ctx, cfg.Desks[desk], launchVars{
		desk: desk, worktree: created.WorktreePath, piece: created.Name, pieceID: created.ID,
		project: projectName, handover: in.handover, prompt: brief, host: host,
	}, in.extra)
	res.Launcher = launcher
	if launchErr != nil {
		res.LaunchError = launchErr.Error()
		// Keep the brief for a retry, but never leave a failed launch marked working.
		if err := withStore(func(s *Store) error {
			_, err := s.db.Exec("UPDATE pieces SET state='held', line=?, updated_at=? WHERE piece_id=? AND updated_at=? AND state='working' AND line='started by the desk'", "Launch failed. Retry with --piece "+created.Name, now().UnixMilli(), created.ID, t.UnixMilli())
			return err
		}); err != nil {
			return fmt.Errorf("launch failed: %w; recording status: %v", launchErr, err)
		}
	}
	if wantJSON(in.json) {
		if err := cli.PrintJSON(res); err != nil {
			return err
		}
	} else if launchErr == nil {
		fmt.Printf("Started %s/%s on desk %s\n", projectName, created.Name, desk)
	}
	if launchErr != nil {
		return fmt.Errorf("%s is on desk %s, but its launch failed: %w", created.Name, desk, launchErr)
	}
	return nil
}

func createPiece(ctx context.Context, in startInput) (mpCreated, error) {
	var args []string
	if in.project != "" {
		args = append(args, "--project", in.project)
	}
	args = append(args, "create", "--skip-switch", "--json")
	if in.name != "" {
		args = append(args, "--name", in.name)
	}
	if in.prompt != "" {
		args = append(args, "--prompt", in.prompt)
	}
	if in.parent != "" {
		args = append(args, "--parent", in.parent)
	}
	if in.remote != "" {
		args = append(args, "--remote", in.remote)
	}
	return decode[mpCreated](mp(ctx, "", nil, args...))
}

// existingPiece resolves a piece that already exists, giving it an id if it
// has none.
func existingPiece(ctx context.Context, project, piece string) (mpCreated, error) {
	var args []string
	if project != "" {
		args = append(args, "--project", project)
	}
	args = append(args, "status", "--ensure-id", "--json", "--piece", piece)
	show, err := decode[mpPieceShow](mp(ctx, "", nil, args...))
	if err != nil {
		return mpCreated{}, err
	}
	if !show.InPiece || show.ID == "" {
		return mpCreated{}, fmt.Errorf("no piece %q", piece)
	}
	return mpCreated{ID: show.ID, Name: show.PieceName, WorktreePath: show.WorktreePath}, nil
}

// locateByID finds a piece's project in mp's full listing.
func locateByID(ctx context.Context, id string) (project, root, host string, err error) {
	list, err := decode[mpListAll](mp(ctx, "", nil, "list", "--flat", "--all", "--json"))
	if err != nil {
		return "", "", "", err
	}
	for _, p := range list.Projects {
		for _, pc := range p.Pieces {
			if pc.ID == id {
				return p.Name, p.Path, pc.Host, nil
			}
		}
	}
	return "", "", "", fmt.Errorf("piece %s is not in mp list", id)
}

type launchVars struct {
	desk, worktree, piece, pieceID, project, handover, prompt, host string
}

// launch runs the desk's launcher, or the default one, and returns the
// command it ran.
func launch(ctx context.Context, dc DeskConfig, v launchVars, extra []string) ([]string, error) {
	if len(dc.Launcher) > 0 {
		return runDeskCommand(ctx, dc.Launcher, v, extra, v.prompt+"\n", os.Stderr, nil)
	}
	if v.host != "" {
		return nil, fmt.Errorf("%s is on %s: configure a launcher for desk %q, or start the agent on the box", v.piece, v.host, v.desk)
	}
	if len(extra) > 0 {
		return nil, errors.New("launcher args after -- need a configured launcher")
	}
	agent := dc.Agent
	if len(agent) == 0 {
		agent = []string{"claude"}
	}
	argv := append([]string{"agent", "start", "--json", "--"}, agent...)
	argv = append(argv, v.prompt)
	_, err := mp(ctx, v.worktree, nil, argv...)
	return append([]string{"mp"}, argv...), err
}

// runDeskCommand runs one of a desk's configured commands (the launcher, or a
// log command) for a piece: placeholders filled in, in the piece's worktree,
// with the MP_DESK_* variables set. It returns the command it ran.
func runDeskCommand(ctx context.Context, template []string, v launchVars, extra []string, stdin string, stdout io.Writer, env []string) ([]string, error) {
	argv := expandLauncher(template, map[string]string{
		"desk": v.desk, "worktree": v.worktree, "piece": v.piece, "piece_id": v.pieceID,
		"project": v.project, "handover": v.handover, "prompt": v.prompt,
	}, extra)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	if v.host == "" {
		cmd.Dir = v.worktree
	}
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Stdout, cmd.Stderr = stdout, os.Stderr
	cmd.Env = append(append(os.Environ(),
		"MP_DESK="+v.desk, "MP_DESK_PIECE="+v.piece, "MP_DESK_PIECE_ID="+v.pieceID,
		"MP_DESK_WORKTREE="+v.worktree, "MP_DESK_HANDOVER="+v.handover), env...)
	return argv, cmd.Run()
}

// --- status ------------------------------------------------------------------

func statusCmd() *cobra.Command {
	var piece string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Report or read a piece's own status line (run by the piece's agent)",
	}
	cmd.PersistentFlags().StringVar(&piece, "piece", "", "Piece name (default: the piece you're in)")
	cmd.PersistentFlags().BoolVar(&asJSON, "json", false, "Output JSON even on a terminal")

	set := &cobra.Command{
		Use:   "set <" + strings.Join(states, "|") + "> [line...]",
		Short: "Set the piece's status and one line saying what it waits on",
		Long: `Set the status the board shows for this piece. Keep it current whenever your
next move changes:

  working            you are on it; the line says what you are doing
  waiting_on_human   the next move is the human's; the line is the exact ask
  blocked_on         someone else's move; the line names them and what releases it
  held               parked on purpose; the line says what releases it
  done               finished; the line names the evidence (merged PR, ...)`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			state, line := args[0], strings.TrimSpace(strings.Join(args[1:], " "))
			if !validState(state) {
				return fmt.Errorf("unknown status %q (want %s)", state, strings.Join(states, ", "))
			}
			if line == "" && (state == "waiting_on_human" || state == "blocked_on" || state == "held") {
				return fmt.Errorf("%s needs a line saying what it waits on", state)
			}
			return runStatusSet(cmd.Context(), piece, state, line, asJSON)
		},
	}
	clear := &cobra.Command{
		Use:   "clear",
		Short: "Take the piece off the desk",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			show, err := currentPiece(cmd.Context(), piece)
			if err != nil {
				return err
			}
			return withStore(func(s *Store) error { return s.Delete(show.ID) })
		},
	}
	showCmd := &cobra.Command{
		Use:   "show",
		Short: "Print the piece's desk entry",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			show, err := currentPiece(cmd.Context(), piece)
			if err != nil {
				return err
			}
			return withStore(func(s *Store) error {
				e, err := s.Get(show.ID)
				if errors.Is(err, errNotFound) {
					return fmt.Errorf("%s is not on any desk", show.PieceName)
				}
				if err != nil {
					return err
				}
				if wantJSON(asJSON) {
					return cli.PrintJSON(e)
				}
				fmt.Printf("%s (desk %s): %s", e.Piece, e.Desk, e.State)
				if e.Line != "" {
					fmt.Printf(": %s", e.Line)
				}
				fmt.Printf(" (%s)\n", age(now().Sub(e.UpdatedAt)))
				return nil
			})
		},
	}
	cmd.AddCommand(set, clear, showCmd)
	return cmd
}

func currentPiece(ctx context.Context, piece string) (mpPieceShow, error) {
	args := []string{"status", "--ensure-id", "--json"}
	if piece != "" {
		args = append(args, "--piece", piece)
	}
	show, err := decode[mpPieceShow](mp(ctx, "", nil, args...))
	if err != nil {
		return show, err
	}
	if !show.InPiece || show.ID == "" {
		return show, errors.New("not in a piece: run this from the piece's worktree or pass --piece")
	}
	return show, nil
}

func runStatusSet(ctx context.Context, piece, state, line string, asJSON bool) error {
	show, err := currentPiece(ctx, piece)
	if err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	return withStore(func(s *Store) error {
		e, err := deskEntry(s, show, cfg)
		if err != nil {
			return err
		}
		e.State, e.Line, e.UpdatedAt = state, line, now()
		if err := s.Put(e); err != nil {
			return err
		}
		if wantJSON(asJSON) {
			return cli.PrintJSON(e)
		}
		fmt.Printf("%s: %s\n", e.Piece, state)
		return nil
	})
}

// deskEntry returns the piece's entry, adopting a piece that reports for the
// first time into the current desk. An explicit --desk or MP_DESK moves it.
func deskEntry(s *Store, show mpPieceShow, cfg Config) (Entry, error) {
	e, err := s.Get(show.ID)
	switch {
	case errors.Is(err, errNotFound):
		desk, derr := resolveDesk(flagDesk, cfg)
		if derr != nil {
			return e, derr
		}
		t := now()
		e = Entry{PieceID: show.ID, Desk: desk, StartedAt: t, UpdatedAt: t}
	case err != nil:
		return e, err
	case flagDesk != "" || os.Getenv("MP_DESK") != "":
		desk, derr := resolveDesk(flagDesk, cfg)
		if derr != nil {
			return e, derr
		}
		e.Desk = desk
	}
	e.ProjectRoot, e.Piece = show.RepoRoot, show.PieceName
	return e, nil
}

// --- board -------------------------------------------------------------------

func boardCmd() *cobra.Command {
	var asJSON, all, plain bool
	cmd := &cobra.Command{
		Use:   "board",
		Short: "One line per piece, the ones that need you first",
		Long: `List the desk's pieces, the ones that need you first: an agent at a
permission prompt or waiting on you, then pieces blocked on someone else or
held, then working, then pieces with no status, then done. A status line that
contradicts what mp sees is flagged. Pieces mp no longer lists drop off.

--all shows every piece mp knows, on any desk or none.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			desk := ""
			if !all {
				if desk, err = resolveDesk(flagDesk, cfg); err != nil {
					return err
				}
			}
			return withStore(func(s *Store) error {
				rows, err := readBoard(cmd.Context(), mp, s, desk)
				if err != nil {
					return err
				}
				if wantJSON(asJSON) {
					if rows == nil {
						rows = []Row{}
					}
					return cli.PrintJSON(map[string]any{"desk": desk, "pieces": rows})
				}
				return showBoard(cmd.Context(), s, desk, rows, plain)
			})
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON even on a terminal")
	cmd.Flags().BoolVar(&plain, "plain", false, "Print a snapshot without opening the interactive board")
	cmd.Flags().BoolVar(&all, "all", false, "Every piece mp knows, not just this desk's")
	return cmd
}

// --- go ----------------------------------------------------------------------

func goCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "go <piece | project/piece | piece-id>",
		Short: "Take the human to the piece: its agent's pane, else its session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGo(cmd.Context(), args[0])
		},
	}
}

func runGo(ctx context.Context, sel string) error {
	list, err := decode[mpListAll](mp(ctx, "", nil, "list", "--flat", "--all", "--json"))
	if err != nil {
		return err
	}
	type hit struct{ project, path, piece, host string }
	var hits []hit
	for _, p := range list.Projects {
		for _, pc := range p.Pieces {
			if pc.ID == sel || pc.Name == sel || p.Name+"/"+pc.Name == sel {
				hits = append(hits, hit{p.Name, p.Path, pc.Name, pc.Host})
			}
		}
	}
	switch len(hits) {
	case 0:
		return fmt.Errorf("no piece %q", sel)
	case 1:
	default:
		var names []string
		for _, h := range hits {
			names = append(names, h.project+"/"+h.piece)
		}
		return fmt.Errorf("%q is ambiguous: %s", sel, strings.Join(names, ", "))
	}
	h := hits[0]
	if h.host != "" {
		return fmt.Errorf("%s/%s is on %s: ssh there to reach it", h.project, h.piece, h.host)
	}
	cmd := exec.CommandContext(ctx, mpBinary(), "agent", "focus", h.piece)
	cmd.Dir = h.path
	cmd.Env = append(os.Environ(), "MP_MUX_PLUGIN=1")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
