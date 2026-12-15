package piece

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jewell-lgtm/monkeypuzzle/internal/config"
	initcmd "github.com/jewell-lgtm/monkeypuzzle/internal/core/init"
)

type handover struct {
	name, path string
	data       []byte
}

// Read before creating the branch. Never put the contents in metadata or output.
func readHandover(source string, stdin io.Reader) (*handover, error) {
	cfg, err := config.LoadUserConfig()
	if err != nil {
		return nil, err
	}
	b := &handover{path: cfg.HandoverLocation()}
	if err := config.ValidateHandoverPath(b.path); err != nil {
		return nil, err
	}
	if source == "-" {
		if stdin == nil {
			return nil, fmt.Errorf("missing handover input on stdin")
		}
		b.data, err = io.ReadAll(stdin)
	} else {
		base := filepath.Base(source)
		b.name = strings.TrimSuffix(base, filepath.Ext(base))
		b.data, err = os.ReadFile(source)
	}
	if err != nil {
		return nil, fmt.Errorf("read handover: %w", err)
	}
	if len(bytes.TrimSpace(b.data)) == 0 {
		return nil, fmt.Errorf("handover is empty")
	}
	if source == "-" {
		for line := range bytes.Lines(b.data) {
			if heading, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("# ")); ok {
				b.name = string(bytes.TrimSpace(heading))
				break
			}
		}
	}
	return b, nil
}

// Refuse links even within the worktree: a redirect could turn a private
// note into a file Git will stage under another name.
func checkParents(root *os.Root, path string) error {
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		info, err := root.Lstat(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s must be a directory, not a file or symlink", dir)
		}
	}
	return nil
}

func (h *Handler) installHandover(ctx context.Context, worktree string, b *handover) error {
	root, err := os.OpenRoot(worktree)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := checkParents(root, b.path); err != nil {
		return err
	}
	if _, err := root.Lstat(b.path); !os.IsNotExist(err) {
		if err != nil {
			return err
		}
		return fmt.Errorf("refusing to overwrite %s", b.path)
	}
	if err := initcmd.NewHandler(h.deps).EnsureLocalExcludes(ctx, worktree, []string{"/" + b.path}); err != nil {
		return err
	}
	if _, err := h.deps.Exec.RunWithDir(ctx, worktree, "git", "check-ignore", "-q", "--", b.path); err != nil {
		return fmt.Errorf("git does not ignore %s", b.path)
	}
	if err := root.MkdirAll(filepath.Dir(b.path), 0700); err != nil {
		return err
	}
	f, err := root.OpenFile(b.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(b.data)
	closeErr := f.Close()
	if writeErr != nil {
		_ = root.Remove(b.path)
		return writeErr
	}
	return closeErr
}

// A piece remembers its original location across config changes. For pieces
// created without a brief, discover a handover left manually by another agent.
func (h *Handler) findHandover(ctx context.Context, worktree, path string) string {
	if path == "" {
		cfg, err := config.LoadUserConfig()
		if err != nil {
			return ""
		}
		path = cfg.HandoverLocation()
	}
	if config.ValidateHandoverPath(path) != nil {
		return ""
	}
	root, err := os.OpenRoot(worktree)
	if err != nil {
		return ""
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || checkParents(root, path) != nil {
		return ""
	}
	if tracked, err := h.deps.Exec.RunWithDir(ctx, worktree, "git", "--literal-pathspecs", "ls-files", "--cached", "--", path); err != nil || len(tracked) != 0 {
		return ""
	}
	return filepath.Join(worktree, path)
}
